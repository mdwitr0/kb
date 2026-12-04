package workspace

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
)

type SubprojectStatus struct {
	RelPath   string
	LocalDocs []string
	Covered   bool
	Ignored   bool
}

var skippedWalkDirs = map[string]bool{
	".git":         true,
	".claude":      true,
	".codex":       true,
	".agents":      true,
	".beads":       true,
	".venv":        true,
	"venv":         true,
	"node_modules": true,
	"vendor":       true,
	"_wt":          true,
	"scratch":      true,
	"scratchpad":   true,
	"tmp":          true,
	"dist":         true,
	"build":        true,
	"target":       true,
	"coverage":     true,
	"__pycache__":  true,
}

func DiscoverSubprojects(ctx context.Context, rootDir string, cfg config.Config, docs []domain.Document) ([]SubprojectStatus, []domain.Finding) {
	var (
		subPaths []string
		findings []domain.Finding
	)

	archPrefix := filepath.ToSlash(cfg.ArchiveDir)
	kbPrefix := filepath.ToSlash(cfg.KBDir)
	changesPrefix := filepath.ToSlash(cfg.ChangesDir)

	var activeAnchors []string
	for _, doc := range docs {
		if doc.Status != enum.StatusActive {
			continue
		}
		for _, rawAnchor := range doc.Anchors {
			p, _ := splitAnchor(rawAnchor)
			if p != "" {
				activeAnchors = append(activeAnchors, filepath.ToSlash(filepath.Clean(p)))
			}
		}
	}

	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			rel, relErr := filepath.Rel(rootDir, p)
			if relErr != nil {
				rel = p
			}
			findings = append(findings, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "subproject-walk-error",
				RelPath:  filepath.ToSlash(rel),
				Message:  err.Error(),
			})
			return nil
		}
		if p == rootDir {
			return nil
		}
		rel, relErr := filepath.Rel(rootDir, p)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)

		if !d.IsDir() {
			if d.Name() == config.FileName && relSlash != config.FileName {
				findings = append(findings, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "nested-kb-forbidden",
					RelPath:  relSlash,
					Message:  "nested kb.yaml found; aggregate all subproject knowledge into the root kb/",
				})
			}
			return nil
		}

		name := d.Name()
		if skippedWalkDirs[name] || (strings.HasPrefix(name, ".") && name != ".") {
			return filepath.SkipDir
		}
		if relSlash == archPrefix || strings.HasPrefix(relSlash, archPrefix+"/") ||
			relSlash == kbPrefix || strings.HasPrefix(relSlash, kbPrefix+"/") ||
			relSlash == changesPrefix || strings.HasPrefix(relSlash, changesPrefix+"/") {
			return filepath.SkipDir
		}

		// Detect nested git repository (.git directory or gitdir file)
		if _, gitErr := os.Stat(filepath.Join(p, ".git")); gitErr == nil {
			subPaths = append(subPaths, relSlash)
			// Check if someone placed a nested kb.yaml right inside this subrepo before skipping deep walk
			nestedKB := filepath.Join(p, config.FileName)
			if info, kbErr := os.Stat(nestedKB); kbErr == nil && !info.IsDir() {
				findings = append(findings, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "nested-kb-forbidden",
					RelPath:  relSlash + "/" + config.FileName,
					Message:  "nested kb.yaml found inside subproject; aggregate all subproject knowledge into the root kb/",
				})
			}
			return filepath.SkipDir
		}
		return nil
	})

	sort.Strings(subPaths)
	out := make([]SubprojectStatus, 0, len(subPaths))

	for _, sp := range subPaths {
		ignored := matchesExactRelGlobs(sp, cfg.IgnoreSubprojects)
		covered := isSubprojectCovered(sp, activeAnchors)
		localDocs := findLocalSubprojectDocs(filepath.Join(rootDir, filepath.FromSlash(sp)), sp)

		out = append(out, SubprojectStatus{
			RelPath:   sp,
			LocalDocs: localDocs,
			Covered:   covered,
			Ignored:   ignored,
		})

		if !ignored && !covered {
			hint := "add its key invariants and an anchor to root kb/specs/ (or list in ignore_subprojects)"
			if len(localDocs) > 0 {
				hint = fmt.Sprintf("has local docs (%s) not aggregated into root kb/; extract active rules & add anchor in root kb/specs/ (or list in ignore_subprojects)", strings.Join(localDocs, ", "))
			}
			findings = append(findings, domain.Finding{
				Severity: enum.SeverityWarn,
				Code:     "subproject-uncovered",
				RelPath:  sp,
				Message:  hint,
			})
		}
	}

	return out, findings
}

func isSubprojectCovered(subRel string, anchors []string) bool {
	prefix := subRel + "/"
	for _, a := range anchors {
		if a == subRel || strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

func matchesExactRelGlobs(relSlash string, globs []string) bool {
	for _, g := range globs {
		if ok, err := path.Match(filepath.ToSlash(g), relSlash); err == nil && ok {
			return true
		}
	}
	return false
}

func findLocalSubprojectDocs(subAbs string, subRel string) []string {
	var found []string
	for _, name := range []string{"CLAUDE.md", "AGENTS.md", "README.md"} {
		p := filepath.Join(subAbs, name)
		if info, err := os.Lstat(p); err == nil && !info.IsDir() {
			found = append(found, subRel+"/"+name)
		}
	}
	docsDir := filepath.Join(subAbs, "docs")
	if entries, err := os.ReadDir(docsDir); err == nil {
		mdCount := 0
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				mdCount++
			}
		}
		if mdCount > 0 {
			found = append(found, fmt.Sprintf("%s/docs/ (%d md)", subRel, mdCount))
		}
	}
	return found
}
