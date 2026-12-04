package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
)

const maxSymbolScanFiles = 2000

func checkDocsMetadataAndAnchors(ctx context.Context, rootDir string, cfg config.Config, docs []domain.Document) []domain.Finding {
	var out []domain.Finding
	gitDateCache := make(map[string]string)

	docPaths := make(map[string]struct{}, len(docs))
	docBaseIDs := make(map[string]struct{}, len(docs))
	for _, d := range docs {
		docPaths[d.RelPath] = struct{}{}
		base := strings.TrimSuffix(filepath.Base(d.RelPath), filepath.Ext(d.RelPath))
		docBaseIDs[base] = struct{}{}
	}

	for _, doc := range docs {
		if !doc.External && doc.SizeBytes > cfg.Budgets.DocMaxBytes {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "budget-exceeded",
				RelPath:  doc.RelPath,
				Message:  fmt.Sprintf("size %d bytes exceeds doc_max_bytes %d; split by subtopic", doc.SizeBytes, cfg.Budgets.DocMaxBytes),
			})
		}
		if doc.Domain == "" || !cfg.HasDomain(doc.Domain) {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "domain-unknown",
				RelPath:  doc.RelPath,
				Message:  fmt.Sprintf("domain %q is not declared in kb.yaml", doc.Domain),
			})
		}
		if doc.Status == enum.StatusSuperseded {
			if doc.SupersededBy == "" {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "superseded-target-missing",
					RelPath:  doc.RelPath,
					Message:  "status is superseded, but superseded_by is empty",
				})
			} else if _, okPath := docPaths[doc.SupersededBy]; !okPath {
				if _, okID := docBaseIDs[doc.SupersededBy]; !okID {
					out = append(out, domain.Finding{
						Severity: enum.SeverityError,
						Code:     "superseded-target-unknown",
						RelPath:  doc.RelPath,
						Message:  fmt.Sprintf("superseded_by target %q not found in kb", doc.SupersededBy),
					})
				}
			}
			continue
		}
		if doc.Status == enum.StatusDraft {
			continue
		}

		if !doc.External && (doc.Kind == enum.KindSpec || doc.Kind == enum.KindRunbook) && doc.VerifiedAt == "" {
			out = append(out, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "verified-at-missing",
				RelPath:  doc.RelPath,
				Message:  "active spec/runbook inside kb/ must have verified_at: YYYY-MM-DD",
			})
		}

		for _, anchor := range doc.Anchors {
			targetPath, symbol := splitAnchor(anchor)
			if targetPath == "" {
				continue
			}
			targetAbs := filepath.Join(rootDir, filepath.FromSlash(targetPath))
			if !isWithinRoot(rootDir, targetAbs) {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "anchor-outside-root",
					RelPath:  doc.RelPath,
					Message:  fmt.Sprintf("anchor path %q escapes project root", targetPath),
				})
				continue
			}
			info, err := os.Stat(targetAbs)
			if err != nil {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "anchor-missing",
					RelPath:  doc.RelPath,
					Message:  fmt.Sprintf("anchor path %q does not exist", targetPath),
				})
				continue
			}
			if symbol != "" && !symbolExists(ctx, targetAbs, info.IsDir(), symbol) {
				out = append(out, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "anchor-symbol-missing",
					RelPath:  doc.RelPath,
					Message:  fmt.Sprintf("symbol %q not found in %q", symbol, targetPath),
				})
				continue
			}
			if doc.VerifiedAt != "" {
				lastCommitDate, gitErr := latestGitDate(ctx, targetAbs, info.IsDir(), gitDateCache)
				if gitErr != nil {
					out = append(out, domain.Finding{
						Severity: enum.SeverityError,
						Code:     "git-check-failed",
						RelPath:  doc.RelPath,
						Message:  fmt.Sprintf("failed to inspect git history for %q: %v", targetPath, gitErr),
					})
					continue
				}
				if lastCommitDate != "" && lastCommitDate > doc.VerifiedAt {
					out = append(out, domain.Finding{
						Severity: enum.SeveritySuspect,
						Code:     "code-drift",
						RelPath:  doc.RelPath,
						Message:  fmt.Sprintf("anchor %q changed in git on %s (after verified_at %s)", targetPath, lastCommitDate, doc.VerifiedAt),
					})
				}
			}
		}
	}
	return out
}

func splitAnchor(anchor string) (string, string) {
	trimmed := strings.TrimSpace(anchor)
	if trimmed == "" {
		return "", ""
	}
	idx := strings.IndexByte(trimmed, '#')
	if idx < 0 {
		return trimmed, ""
	}
	return strings.TrimSpace(trimmed[:idx]), strings.TrimSpace(trimmed[idx+1:])
}

func symbolExists(ctx context.Context, targetAbs string, isDir bool, symbol string) bool {
	if !isDir {
		raw, err := os.ReadFile(targetAbs)
		if err != nil {
			return false
		}
		return containsIdentifier(string(raw), symbol)
	}
	found := false
	scanned := 0
	_ = filepath.WalkDir(targetAbs, func(path string, d fs.DirEntry, err error) error {
		if found || ctx.Err() != nil || scanned >= maxSymbolScanFiles {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || info.Size() > maxReadBytes {
			return nil
		}
		scanned++
		raw, rerr := os.ReadFile(path)
		if rerr == nil && containsIdentifier(string(raw), symbol) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func containsIdentifier(content string, symbol string) bool {
	if symbol == "" {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(content[offset:], symbol)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		end := pos + len(symbol)
		leftOK := pos == 0 || !isIdentByte(content[pos-1])
		rightOK := end == len(content) || !isIdentByte(content[end])
		if leftOK && rightOK {
			return true
		}
		offset = pos + 1
	}
}

func isIdentByte(b byte) bool {
	return unicode.IsLetter(rune(b)) || unicode.IsDigit(rune(b)) || b == '_'
}

func latestGitDate(ctx context.Context, targetAbs string, isDir bool, cache map[string]string) (string, error) {
	if v, ok := cache[targetAbs]; ok {
		return v, nil
	}
	searchDir := targetAbs
	if !isDir {
		searchDir = filepath.Dir(targetAbs)
	}
	gitRoot := findNearestGitRoot(searchDir)
	if gitRoot == "" {
		cache[targetAbs] = ""
		return "", nil
	}
	rel, err := filepath.Rel(gitRoot, targetAbs)
	if err != nil {
		return "", err
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	args := []string{"-C", gitRoot, "log", "-1", "--format=%cs", "--", rel}
	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		// An initialized git repo with zero commits yet exits 128 ("does not have any commits yet").
		if isUnbornGitBranch(err) {
			cache[targetAbs] = ""
			return "", nil
		}
		return "", err
	}
	dateStr := strings.TrimSpace(string(out))
	cache[targetAbs] = dateStr
	return dateStr, nil
}

func isUnbornGitBranch(err error) bool {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		msg := strings.ToLower(string(exitErr.Stderr))
		return strings.Contains(msg, "does not have any commits yet") || strings.Contains(msg, "your current branch")
	}
	return false
}

func findNearestGitRoot(startDir string) string {
	cur := startDir
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}
