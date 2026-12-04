package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
)

func StampSpecs(ctx context.Context, rootDir string, cfg config.Config, targets []string, all bool, now time.Time) ([]string, error) {
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}
	if !all && len(targets) == 0 {
		return nil, kberrors.ErrInvalidArguments
	}

	docs, findings := ScanCanon(rootAbs, cfg)
	for _, f := range findings {
		if f.Severity == enum.SeverityError {
			return nil, fmt.Errorf("%s", f.Format())
		}
	}

	selected := selectDocsToStamp(rootAbs, docs, targets, all)
	if len(selected) == 0 {
		return nil, fmt.Errorf("%w: no matching active specs found to stamp", kberrors.ErrInvalidArguments)
	}

	dateStr := now.Format(time.DateOnly)
	headCache := make(map[string]string)
	var updated []string

	for _, doc := range selected {
		commits := resolveAnchorHeadCommits(ctx, rootAbs, doc, headCache)
		if err := rewriteFrontmatterVerification(doc.AbsPath, dateStr, commits); err != nil {
			return nil, err
		}
		updated = append(updated, doc.RelPath)
	}
	return updated, nil
}

func selectDocsToStamp(rootAbs string, docs []domain.Document, targets []string, all bool) []domain.Document {
	var out []domain.Document
	for _, d := range docs {
		if d.External || d.Status != enum.StatusActive || (d.Kind != enum.KindSpec && d.Kind != enum.KindRunbook && len(d.Anchors) == 0) {
			continue
		}
		if all {
			out = append(out, d)
			continue
		}
		for _, rawT := range targets {
			t := strings.TrimSpace(rawT)
			if t == "" {
				continue
			}
			normT := strings.Trim(filepath.ToSlash(filepath.Clean(filepath.FromSlash(t))), "/")
			if d.Domain == t || d.RelPath == normT || filepath.Base(d.RelPath) == t || strings.TrimSuffix(filepath.Base(d.RelPath), ".md") == t {
				out = append(out, d)
				break
			}
			if absT, err := filepath.Abs(t); err == nil && absT == filepath.Clean(filepath.Join(rootAbs, filepath.FromSlash(d.RelPath))) {
				out = append(out, d)
				break
			}
		}
	}
	return out
}

func resolveAnchorHeadCommits(ctx context.Context, rootAbs string, doc domain.Document, headCache map[string]string) map[string]string {
	commits := make(map[string]string)
	addGitRoot := func(dir string) {
		gitRoot := findNearestGitRoot(dir)
		if gitRoot == "" {
			return
		}
		sha, cached := headCache[gitRoot]
		if !cached {
			out, err := runGitCmd(ctx, gitRoot, "rev-parse", "--short=12", "HEAD")
			if err == nil {
				sha = strings.ToLower(strings.TrimSpace(out))
			}
			headCache[gitRoot] = sha
		}
		if sha == "" {
			return
		}
		rel, rerr := filepath.Rel(rootAbs, gitRoot)
		if rerr != nil {
			return
		}
		key := strings.Trim(filepath.ToSlash(rel), "/")
		if key == "" {
			key = "."
		}
		commits[key] = sha
	}

	for _, anc := range doc.Anchors {
		ancPath, _ := splitAnchor(anc)
		if ancPath == "" {
			continue
		}
		abs := filepath.Join(rootAbs, filepath.FromSlash(normalizeAnchorRel(ancPath)))
		if !isWithinRoot(rootAbs, abs) {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil {
			continue
		}
		if info.IsDir() {
			addGitRoot(abs)
		} else {
			addGitRoot(filepath.Dir(abs))
		}
	}
	if len(commits) == 0 {
		addGitRoot(filepath.Dir(doc.AbsPath))
	}
	return commits
}

func rewriteFrontmatterVerification(absPath string, dateStr string, commits map[string]string) error {
	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		return err
	}
	normalized := strings.ReplaceAll(string(rawBytes), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return kberrors.ErrFrontmatter
	}
	endIdx := -1
	for i := 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" || t == "..." {
			endIdx = i
			break
		}
	}
	if endIdx == -1 {
		return kberrors.ErrFrontmatter
	}

	// Filter existing verified_at and verified_commit (including indented map lines) out of frontmatter
	var fmKept []string
	skipCommitBlock := false
	for _, ln := range lines[1:endIdx] {
		trimmed := strings.TrimSpace(ln)
		if skipCommitBlock {
			if strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t") {
				continue
			}
			skipCommitBlock = false
		}
		if strings.HasPrefix(trimmed, "verified_at:") {
			continue
		}
		if strings.HasPrefix(trimmed, "verified_commit:") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "verified_commit:"))
			if rest == "" || strings.HasPrefix(rest, "#") {
				skipCommitBlock = true
			}
			continue
		}
		fmKept = append(fmKept, ln)
	}

	fmKept = append(fmKept, "verified_at: "+dateStr)
	if len(commits) == 1 {
		for _, sha := range commits {
			fmKept = append(fmKept, fmt.Sprintf("verified_commit: %q", sha))
		}
	} else if len(commits) > 1 {
		fmKept = append(fmKept, "verified_commit:")
		keys := make([]string, 0, len(commits))
		for k := range commits {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmKept = append(fmKept, fmt.Sprintf("  %q: %q", k, commits[k]))
		}
	}

	var outLines []string
	outLines = append(outLines, "---")
	outLines = append(outLines, fmKept...)
	outLines = append(outLines, lines[endIdx:]...)

	tmp, err := os.CreateTemp(filepath.Dir(absPath), ".kb-stamp-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(strings.Join(outLines, "\n")); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, absPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
