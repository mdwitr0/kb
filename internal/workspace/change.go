package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/parser"
)

const deltaFileName = "delta.md"

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

func CreateChange(rootDir string, cfg config.Config, slug string, domainID string, title string, now time.Time) (string, error) {
	cleanSlug := strings.TrimSpace(slug)
	if !slugRe.MatchString(cleanSlug) {
		return "", kberrors.ErrInvalidArguments
	}
	dom := strings.TrimSpace(domainID)
	if !cfg.HasDomain(dom) {
		return "", kberrors.ErrDomainNotFound
	}
	heading := strings.TrimSpace(title)
	if heading == "" {
		heading = cleanSlug
	}

	changeDir := filepath.Join(rootDir, cfg.ChangesDir, cleanSlug)
	if !isWithinRoot(rootDir, changeDir) {
		return "", kberrors.ErrInvalidArguments
	}
	if _, err := os.Lstat(changeDir); err == nil {
		return "", kberrors.ErrChangeExists
	}
	if err := os.MkdirAll(changeDir, 0o755); err != nil {
		return "", err
	}

	targetSpec := filepath.ToSlash(filepath.Join(cfg.KBDir, "specs", dom+".md"))
	dateStr := now.Format(time.DateOnly)

	content := fmt.Sprintf(`---
slug: %q
domain: %q
target_spec: %q
created_at: %s
---

# %s

## ADDED

- 

## MODIFIED

- 

## REMOVED

- 
`, cleanSlug, dom, targetSpec, dateStr, heading)

	deltaPath := filepath.Join(changeDir, deltaFileName)
	if err := os.WriteFile(deltaPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	return deltaPath, nil
}

func ArchiveChange(rootDir string, cfg config.Config, slug string, now time.Time) (string, error) {
	cleanSlug := strings.TrimSpace(slug)
	if !slugRe.MatchString(cleanSlug) {
		return "", kberrors.ErrInvalidArguments
	}
	changeDir := filepath.Join(rootDir, cfg.ChangesDir, cleanSlug)
	if !isWithinRoot(rootDir, changeDir) {
		return "", kberrors.ErrInvalidArguments
	}
	deltaPath := filepath.Join(changeDir, deltaFileName)
	rawBytes, err := os.ReadFile(deltaPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", errors.Join(kberrors.ErrChangeNotFound, err)
		}
		return "", err
	}

	raw := strings.ReplaceAll(string(rawBytes), "\r\n", "\n")
	meta, err := parser.ParseDeltaMeta(raw)
	if err != nil {
		return "", err
	}
	if meta.Domain != "" && !cfg.HasDomain(meta.Domain) {
		return "", kberrors.ErrDomainNotFound
	}
	if !hasMeaningfulDeltaItems(raw) {
		return "", kberrors.ErrDeltaIncomplete
	}

	specRel := strings.TrimSpace(meta.TargetSpec)
	if specRel == "" && meta.Domain != "" {
		specRel = filepath.ToSlash(filepath.Join(cfg.KBDir, "specs", meta.Domain+".md"))
	}
	if specRel == "" {
		return "", kberrors.ErrFrontmatter
	}
	specAbs := filepath.Join(rootDir, filepath.FromSlash(specRel))
	if !isWithinRoot(rootDir, specAbs) {
		return "", kberrors.ErrInvalidArguments
	}

	specBytes, err := os.ReadFile(specAbs)
	if err != nil {
		return "", errors.Join(kberrors.ErrSpecNotUpdated, err)
	}
	parsedSpec, err := parser.ParseMarkdown(specRel, string(specBytes))
	if err != nil {
		return "", err
	}
	if parsedSpec.VerifiedAt == "" || (meta.CreatedAt != "" && parsedSpec.VerifiedAt < meta.CreatedAt) {
		return "", kberrors.ErrSpecNotUpdated
	}

	// Always stamp fresh verified_commit SHA cursor on the synced spec if git HEAD exists
	rootAbs, absErr := filepath.Abs(rootDir)
	if absErr != nil {
		rootAbs = rootDir
	}
	specDoc := domain.Document{
		RelPath: specRel,
		AbsPath: specAbs,
		Anchors: parsedSpec.Anchors,
	}
	commits := resolveAnchorHeadCommits(context.Background(), rootAbs, specDoc, make(map[string]string))
	if len(commits) > 0 {
		if err := rewriteFrontmatterVerification(specAbs, parsedSpec.VerifiedAt, commits); err != nil {
			return "", err
		}
	}

	docs, findings := ScanCanon(rootDir, cfg)
	for _, f := range findings {
		if f.Severity == enum.SeverityError {
			return "", fmt.Errorf("%s", f.Format())
		}
	}

	destBase := fmt.Sprintf("%s-%s", now.Format(time.DateOnly), cleanSlug)
	destDir := filepath.Join(rootDir, cfg.ArchiveDir, "features", destBase)
	if !isWithinRoot(rootDir, destDir) {
		return "", kberrors.ErrInvalidArguments
	}
	if err := os.MkdirAll(filepath.Dir(destDir), 0o755); err != nil {
		return "", err
	}
	if _, err := os.Lstat(destDir); err == nil {
		destDir = fmt.Sprintf("%s-%d", destDir, now.Unix())
	}
	if err := os.Rename(changeDir, destDir); err != nil {
		return "", err
	}

	if _, err := WriteIndex(rootDir, cfg, docs); err != nil {
		return "", err
	}
	return destDir, nil
}

func hasMeaningfulDeltaItems(raw string) bool {
	inDeltaSection := false
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			sec := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")))
			inDeltaSection = sec == "ADDED" || sec == "MODIFIED" || sec == "REMOVED"
			continue
		}
		if !inDeltaSection || trimmed == "" {
			continue
		}
		cleaned := strings.TrimSpace(strings.TrimLeft(trimmed, "-* "))
		if len([]rune(cleaned)) >= 3 {
			return true
		}
	}
	return false
}

func isWithinRoot(rootDir string, targetPath string) bool {
	rootClean, err1 := filepath.Abs(rootDir)
	targetClean, err2 := filepath.Abs(targetPath)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(rootClean, targetClean)
	if err != nil {
		return false
	}
	relSlash := filepath.ToSlash(rel)
	return relSlash != ".." && !strings.HasPrefix(relSlash, "../")
}
