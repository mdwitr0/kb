package workspace

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/parser"
)

func resolveTargetRelPath(rootAbs string, startAbs string, rawPath string) (string, error) {
	cleaned := filepath.Clean(filepath.FromSlash(rawPath))
	if filepath.IsAbs(cleaned) {
		if !isWithinRoot(rootAbs, cleaned) {
			return "", fmt.Errorf("%w: path %q escapes project root", kberrors.ErrInvalidArguments, rawPath)
		}
		if _, err := os.Stat(cleaned); err != nil {
			return "", fmt.Errorf("%w: path %q does not exist", kberrors.ErrInvalidArguments, rawPath)
		}
		rel, err := filepath.Rel(rootAbs, cleaned)
		if err != nil {
			return "", err
		}
		if rel == "." {
			return ".", nil
		}
		return filepath.ToSlash(rel), nil
	}

	candStart := filepath.Join(startAbs, cleaned)
	if isWithinRoot(rootAbs, candStart) {
		if _, err := os.Stat(candStart); err == nil {
			if rel, rerr := filepath.Rel(rootAbs, candStart); rerr == nil {
				if rel == "." {
					return ".", nil
				}
				return filepath.ToSlash(rel), nil
			}
		}
	}

	candRoot := filepath.Join(rootAbs, cleaned)
	if !isWithinRoot(rootAbs, candRoot) {
		return "", fmt.Errorf("%w: path %q escapes project root", kberrors.ErrInvalidArguments, rawPath)
	}
	if _, err := os.Stat(candRoot); err != nil {
		return "", fmt.Errorf("%w: path %q does not exist", kberrors.ErrInvalidArguments, rawPath)
	}
	rel, err := filepath.Rel(rootAbs, candRoot)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return ".", nil
	}
	return filepath.ToSlash(rel), nil
}

func pathsOverlap(a string, b string) bool {
	if a == "." || b == "." {
		return true
	}
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func normalizeAnchorRel(ancPath string) string {
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(ancPath))))
	return strings.Trim(cleaned, "/")
}

func deduplicateRelPaths(set map[string]bool) []string {
	raw := make([]string, 0, len(set))
	for k := range set {
		raw = append(raw, k)
	}
	sort.Strings(raw)
	var out []string
	for _, p := range raw {
		covered := false
		for _, prev := range out {
			if prev == "." || p == prev || strings.HasPrefix(p, prev+"/") {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, p)
		}
	}
	return out
}

func findingOverlapsTargets(docs []domain.Document, f domain.Finding, targets []string) bool {
	for _, d := range docs {
		if d.RelPath != f.RelPath {
			continue
		}
		for _, anc := range d.Anchors {
			ancPath, _ := splitAnchor(anc)
			if ancPath == "" || !strings.Contains(f.Message, fmt.Sprintf("%q", ancPath)) {
				continue
			}
			normAnc := normalizeAnchorRel(ancPath)
			for _, tp := range targets {
				if pathsOverlap(tp, normAnc) {
					return true
				}
			}
		}
	}
	return false
}

func collectScopedDriftLogs(ctx context.Context, rootAbs string, docs []domain.Document, findings []domain.Finding, targets []string) []DriftLog {
	byPath := make(map[string]domain.Document, len(docs))
	for _, d := range docs {
		byPath[d.RelPath] = d
	}
	seen := make(map[string]bool)
	var logs []DriftLog

	for _, f := range findings {
		if f.Code != "code-drift" {
			continue
		}
		doc, ok := byPath[f.RelPath]
		if !ok || doc.VerifiedAt == "" {
			continue
		}
		for _, anc := range doc.Anchors {
			ancPath, _ := splitAnchor(anc)
			if ancPath == "" || !strings.Contains(f.Message, fmt.Sprintf("%q", ancPath)) {
				continue
			}
			normAnc := normalizeAnchorRel(ancPath)
			logRel := normAnc
			matched := false
			for _, tp := range targets {
				if pathsOverlap(tp, normAnc) {
					matched = true
					if len(tp) > len(normAnc) && tp != "." {
						logRel = tp
					}
					break
				}
			}
			if !matched {
				continue
			}
			key := f.RelPath + "::" + logRel
			if seen[key] {
				continue
			}
			seen[key] = true
			commits := gitCommitsSinceDate(ctx, filepath.Join(rootAbs, filepath.FromSlash(logRel)), doc.VerifiedAt)
			if len(commits) > 0 {
				logs = append(logs, DriftLog{
					SpecRelPath: f.RelPath,
					Anchor:      logRel,
					VerifiedAt:  doc.VerifiedAt,
					Commits:     commits,
				})
			}
		}
	}
	return logs
}

func gitCommitsSinceDate(ctx context.Context, targetAbs string, verifiedAt string) []string {
	info, err := os.Stat(targetAbs)
	if err != nil {
		return nil
	}
	searchDir := targetAbs
	if !info.IsDir() {
		searchDir = filepath.Dir(targetAbs)
	}
	gitRoot := findNearestGitRoot(searchDir)
	if gitRoot == "" {
		return nil
	}
	rel, err := filepath.Rel(gitRoot, targetAbs)
	if err != nil {
		return nil
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	args := []string{"-C", gitRoot, "log", fmt.Sprintf("-%d", maxContextGitCommits), "--since=" + verifiedAt, "--format=%cs %h %s", "--", rel}
	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var lines []string
	for _, ln := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if trimmed := strings.TrimSpace(ln); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func collectPathInboxNotes(rootAbs string, cfg config.Config, domains map[string]bool, targets []string) []string {
	raw, err := os.ReadFile(filepath.Join(rootAbs, filepath.FromSlash(cfg.KBDir), InboxFileName))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "- ") && !strings.HasPrefix(trimmed, "* ") {
			continue
		}
		matched := false
		for dom := range domains {
			if strings.Contains(trimmed, "["+dom+"]") {
				matched = true
				break
			}
		}
		if !matched {
			lower := strings.ToLower(trimmed)
			for _, tp := range targets {
				base := strings.ToLower(filepath.Base(tp))
				if tp != "." && (strings.Contains(lower, strings.ToLower(tp)) || (len(base) >= 3 && strings.Contains(lower, base))) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, trimmed)
		}
	}
	return out
}

func collectPathActiveDeltas(rootAbs string, cfg config.Config, domains map[string]bool, targets []string) []string {
	chgAbs := filepath.Join(rootAbs, filepath.FromSlash(cfg.ChangesDir))
	entries, err := os.ReadDir(chgAbs)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		deltaRel := filepath.ToSlash(filepath.Join(cfg.ChangesDir, e.Name(), "delta.md"))
		raw, rerr := os.ReadFile(filepath.Join(rootAbs, filepath.FromSlash(deltaRel)))
		if rerr != nil {
			continue
		}
		doc, perr := parser.ParseMarkdown(deltaRel, string(raw))
		if perr == nil && domains[doc.Domain] {
			out = append(out, deltaRel)
			continue
		}
		lower := strings.ToLower(string(raw))
		for _, tp := range targets {
			if tp != "." && strings.Contains(lower, strings.ToLower(tp)) {
				out = append(out, deltaRel)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

func collectPathLocalDocs(ctx context.Context, rootAbs string, cfg config.Config, targets []string) []DiscoveredDoc {
	kbPrefix := filepath.ToSlash(cfg.KBDir)
	archPrefix := filepath.ToSlash(cfg.ArchiveDir)
	chgPrefix := filepath.ToSlash(cfg.ChangesDir)
	seen := make(map[string]bool)
	var docs []DiscoveredDoc

	for _, tp := range targets {
		abs := filepath.Join(rootAbs, filepath.FromSlash(tp))
		info, err := os.Stat(abs)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if strings.HasSuffix(strings.ToLower(tp), ".md") && !seen[tp] {
				seen[tp] = true
				docs = append(docs, DiscoveredDoc{RelPath: tp, Title: extractQuickHeading(abs), SizeBytes: info.Size()})
			}
			continue
		}
		_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, werr error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if werr != nil {
				return nil
			}
			rel, rerr := filepath.Rel(rootAbs, p)
			if rerr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if d.IsDir() {
				name := d.Name()
				if p != abs && (skippedWalkDirs[name] || name == "artifacts" || name == "feature" || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				if relSlash == kbPrefix || strings.HasPrefix(relSlash, kbPrefix+"/") ||
					relSlash == archPrefix || strings.HasPrefix(relSlash, archPrefix+"/") ||
					relSlash == chgPrefix || strings.HasPrefix(relSlash, chgPrefix+"/") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				return nil
			}
			if lstat, lerr := os.Lstat(p); lerr == nil && lstat.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			finfo, ierr := d.Info()
			if ierr != nil || seen[relSlash] {
				return nil
			}
			seen[relSlash] = true
			docs = append(docs, DiscoveredDoc{RelPath: relSlash, Title: extractQuickHeading(p), SizeBytes: finfo.Size()})
			return nil
		})
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].RelPath < docs[j].RelPath })
	return docs
}
