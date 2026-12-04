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
	"github.com/mdwitr0/kb/internal/parser"
)

var grillSourceExts = map[string]bool{
	".go":      true,
	".ts":      true,
	".tsx":     true,
	".js":      true,
	".jsx":     true,
	".py":      true,
	".rs":      true,
	".java":    true,
	".kt":      true,
	".rb":      true,
	".php":     true,
	".cs":      true,
	".sql":     true,
	".proto":   true,
	".graphql": true,
}

func collectDriftLogs(ctx context.Context, rootAbs string, docs []domain.Document, findings []domain.Finding) []DriftLog {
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
			key := f.RelPath + "::" + ancPath
			if seen[key] {
				continue
			}
			seen[key] = true
			commits := recentGitCommitsSince(ctx, filepath.Join(rootAbs, filepath.FromSlash(ancPath)), doc.VerifiedAt)
			if len(commits) > 0 {
				logs = append(logs, DriftLog{
					SpecRelPath: f.RelPath,
					Anchor:      ancPath,
					VerifiedAt:  doc.VerifiedAt,
					Commits:     commits,
				})
			}
		}
	}
	return logs
}

func recentGitCommitsSince(ctx context.Context, targetAbs string, verifiedAt string) []string {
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

	args := []string{
		"-C", gitRoot,
		"log",
		fmt.Sprintf("-%d", maxGrillGitCommits),
		"--since=" + verifiedAt,
		"--format=%cs %h %s",
		"--", rel,
	}
	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var lines []string
	for _, ln := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	return lines
}

func collectScopedFiles(ctx context.Context, rootAbs string, cfg config.Config, query string, audit *GrillAudit) {
	seenDoc := make(map[string]bool)
	seenCode := make(map[string]bool)

	for _, fp := range audit.FocusPaths {
		abs := filepath.Join(rootAbs, filepath.FromSlash(fp))
		info, err := os.Stat(abs)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			ext := strings.ToLower(filepath.Ext(abs))
			if ext == ".md" {
				if !seenDoc[fp] {
					seenDoc[fp] = true
					audit.LocalDocs = append(audit.LocalDocs, DiscoveredDoc{
						RelPath:   fp,
						Title:     extractQuickHeading(abs),
						SizeBytes: info.Size(),
					})
					audit.DocBytes += info.Size()
				}
			} else if !seenCode[fp] {
				seenCode[fp] = true
				audit.CodeFiles = append(audit.CodeFiles, fp)
				audit.CodeBytes += info.Size()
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
			if d.IsDir() {
				if p != abs && (skippedWalkDirs[d.Name()] || d.Name() == "artifacts" || d.Name() == "feature" || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if lstat, lerr := os.Lstat(p); lerr == nil && lstat.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			finfo, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			rel, rerr := filepath.Rel(rootAbs, p)
			if rerr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext == ".md" {
				if !seenDoc[relSlash] {
					seenDoc[relSlash] = true
					audit.LocalDocs = append(audit.LocalDocs, DiscoveredDoc{
						RelPath:   relSlash,
						Title:     extractQuickHeading(p),
						SizeBytes: finfo.Size(),
					})
					audit.DocBytes += finfo.Size()
				}
				return nil
			}
			if len(audit.CodeFiles) < maxGrillCodeFiles && grillSourceExts[ext] && !isTestSourceFile(d.Name()) && !seenCode[relSlash] {
				seenCode[relSlash] = true
				audit.CodeFiles = append(audit.CodeFiles, relSlash)
				audit.CodeBytes += finfo.Size()
			}
			return nil
		})
	}

	qTerms := expandedTermSet(rootAbs, cfg, query)
	if len(qTerms) > 0 {
		docsDir := filepath.Join(rootAbs, "docs")
		if entries, err := os.ReadDir(docsDir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
					continue
				}
				relSlash := "docs/" + e.Name()
				if seenDoc[relSlash] {
					continue
				}
				p := filepath.Join(docsDir, e.Name())
				title := extractQuickHeading(p)
				docTerms := tokenSet(e.Name() + " " + title)
				for qt := range qTerms {
					if _, ok := docTerms[qt]; ok {
						if finfo, ierr := e.Info(); ierr == nil {
							seenDoc[relSlash] = true
							audit.LocalDocs = append(audit.LocalDocs, DiscoveredDoc{
								RelPath:   relSlash,
								Title:     title,
								SizeBytes: finfo.Size(),
							})
							audit.DocBytes += finfo.Size()
						}
						break
					}
				}
			}
		}
	}

	sort.Slice(audit.LocalDocs, func(i, j int) bool { return audit.LocalDocs[i].RelPath < audit.LocalDocs[j].RelPath })
	sort.Strings(audit.CodeFiles)
}

func isTestSourceFile(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, "_test.go") ||
		strings.HasSuffix(lower, ".test.ts") ||
		strings.HasSuffix(lower, ".spec.ts") ||
		strings.HasSuffix(lower, ".test.tsx") ||
		strings.HasSuffix(lower, ".spec.tsx") ||
		strings.HasSuffix(lower, ".test.js") ||
		strings.HasSuffix(lower, "_test.py")
}

func collectInboxMatches(rootAbs string, cfg config.Config, domainID string, query string) []string {
	inboxAbs := filepath.Join(rootAbs, filepath.FromSlash(cfg.KBDir), InboxFileName)
	raw, err := os.ReadFile(inboxAbs)
	if err != nil {
		return nil
	}
	qTerms := expandedTermSet(rootAbs, cfg, query)
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "- ") && !strings.HasPrefix(trimmed, "* ") {
			continue
		}
		if domainID != "" && strings.Contains(trimmed, "["+domainID+"]") {
			out = append(out, trimmed)
			continue
		}
		lineTerms := tokenSet(trimmed)
		for qt := range qTerms {
			if _, ok := lineTerms[qt]; ok {
				out = append(out, trimmed)
				break
			}
		}
	}
	return out
}

func collectActiveDeltas(rootAbs string, cfg config.Config, domainID string, query string) []string {
	chgAbs := filepath.Join(rootAbs, filepath.FromSlash(cfg.ChangesDir))
	entries, err := os.ReadDir(chgAbs)
	if err != nil {
		return nil
	}
	qTerms := expandedTermSet(rootAbs, cfg, query)
	var out []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		deltaRel := filepath.ToSlash(filepath.Join(cfg.ChangesDir, e.Name(), "delta.md"))
		deltaAbs := filepath.Join(rootAbs, filepath.FromSlash(deltaRel))
		raw, rerr := os.ReadFile(deltaAbs)
		if rerr != nil {
			continue
		}
		doc, perr := parser.ParseMarkdown(deltaRel, string(raw))
		if perr == nil && domainID != "" && doc.Domain == domainID {
			out = append(out, deltaRel)
			continue
		}
		terms := tokenSet(e.Name() + " " + string(raw))
		for qt := range qTerms {
			if _, ok := terms[qt]; ok {
				out = append(out, deltaRel)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

func discoverKeywordDirs(ctx context.Context, rootAbs string, cfg config.Config, query string) []string {
	qTerms := expandedTermSet(rootAbs, cfg, query)
	if len(qTerms) == 0 {
		return nil
	}
	kbPrefix := filepath.ToSlash(cfg.KBDir)
	archPrefix := filepath.ToSlash(cfg.ArchiveDir)
	chgPrefix := filepath.ToSlash(cfg.ChangesDir)

	var matches []string
	_ = filepath.WalkDir(rootAbs, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil || !d.IsDir() || p == rootAbs {
			return nil
		}
		name := d.Name()
		if skippedWalkDirs[name] || name == "artifacts" || name == "feature" || strings.HasPrefix(name, ".") {
			return filepath.SkipDir
		}
		rel, rerr := filepath.Rel(rootAbs, p)
		if rerr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == kbPrefix || strings.HasPrefix(relSlash, kbPrefix+"/") ||
			relSlash == archPrefix || strings.HasPrefix(relSlash, archPrefix+"/") ||
			relSlash == chgPrefix || strings.HasPrefix(relSlash, chgPrefix+"/") {
			return filepath.SkipDir
		}
		dirTerms := tokenSet(name)
		for qt := range qTerms {
			if len([]rune(qt)) >= 2 {
				if _, ok := dirTerms[qt]; ok {
					matches = append(matches, relSlash)
					return filepath.SkipDir
				}
			}
		}
		if strings.Count(relSlash, "/")+1 >= maxGrillWalkDepth {
			return filepath.SkipDir
		}
		return nil
	})
	sort.Strings(matches)
	return matches
}
