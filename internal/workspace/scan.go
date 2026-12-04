package workspace

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/parser"
)

const (
	IndexFileName = "INDEX.md"
	InboxFileName = "inbox.md"
	maxReadBytes  = 2 * 1024 * 1024
)

func ScanCanon(rootDir string, cfg config.Config) ([]domain.Document, []domain.Finding) {
	var (
		docs     []domain.Document
		findings []domain.Finding
		seenRel  = make(map[string]struct{})
	)

	kbAbs := filepath.Join(rootDir, cfg.KBDir)
	if info, err := os.Stat(kbAbs); err == nil && info.IsDir() {
		walkErr := filepath.WalkDir(kbAbs, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				rel, _ := filepath.Rel(rootDir, path)
				findings = append(findings, domain.Finding{
					Severity: enum.SeverityError,
					Code:     "scan-error",
					RelPath:  filepath.ToSlash(rel),
					Message:  err.Error(),
				})
				return nil
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") && path != kbAbs {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				return nil
			}
			rel, relErr := filepath.Rel(rootDir, path)
			if relErr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			base := filepath.Base(relSlash)
			if relSlash == filepath.ToSlash(filepath.Join(cfg.KBDir, IndexFileName)) ||
				relSlash == filepath.ToSlash(filepath.Join(cfg.KBDir, InboxFileName)) ||
				strings.EqualFold(base, "README.md") {
				return nil
			}
			if MatchesAnyGlob(relSlash, cfg.IgnoreGlobs) {
				return nil
			}

			doc, f := loadDocument(rootDir, relSlash, false, inferKindFromKBPath(cfg.KBDir, relSlash), "")
			if f != nil {
				findings = append(findings, *f)
				return nil
			}
			seenRel[relSlash] = struct{}{}
			docs = append(docs, doc)
			return nil
		})
		if walkErr != nil {
			findings = append(findings, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "scan-error",
				RelPath:  cfg.KBDir,
				Message:  walkErr.Error(),
			})
		}
	}

	for _, extra := range cfg.ExtraCanon {
		pattern := filepath.Join(rootDir, filepath.FromSlash(extra.Glob))
		matches, err := filepath.Glob(pattern)
		if err != nil {
			findings = append(findings, domain.Finding{
				Severity: enum.SeverityError,
				Code:     "invalid-glob",
				RelPath:  extra.Glob,
				Message:  err.Error(),
			})
			continue
		}
		sort.Strings(matches)
		for _, abs := range matches {
			if !isWithinRoot(rootDir, abs) {
				continue
			}
			info, statErr := os.Stat(abs)
			if statErr != nil || info.IsDir() {
				continue
			}
			rel, relErr := filepath.Rel(rootDir, abs)
			if relErr != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)
			if _, dup := seenRel[relSlash]; dup {
				continue
			}
			if MatchesAnyGlob(relSlash, cfg.IgnoreGlobs) {
				continue
			}
			fallbackDomain := extra.DefaultDomain
			if extra.DomainFromParent {
				parent := filepath.Base(filepath.Dir(abs))
				if extra.StripSuffix != "" {
					parent = strings.TrimSuffix(parent, extra.StripSuffix)
				}
				if cfg.HasDomain(parent) {
					fallbackDomain = parent
				} else if fallbackDomain == "" {
					fallbackDomain = parent
				}
			}
			doc, f := loadDocument(rootDir, relSlash, true, extra.Kind, fallbackDomain)
			if f != nil {
				findings = append(findings, *f)
				continue
			}
			seenRel[relSlash] = struct{}{}
			docs = append(docs, doc)
		}
	}

	sort.Slice(docs, func(i, j int) bool {
		return docs[i].RelPath < docs[j].RelPath
	})
	return docs, findings
}

func ScanArchive(rootDir string, cfg config.Config) ([]domain.Document, []domain.Finding) {
	var (
		docs     []domain.Document
		findings []domain.Finding
	)
	archAbs := filepath.Join(rootDir, cfg.ArchiveDir)
	info, err := os.Stat(archAbs)
	if err != nil || !info.IsDir() {
		return nil, nil
	}
	walkErr := filepath.WalkDir(archAbs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			rel, _ := filepath.Rel(rootDir, path)
			findings = append(findings, domain.Finding{
				Severity: enum.SeverityWarn,
				Code:     "archive-scan-error",
				RelPath:  filepath.ToSlash(rel),
				Message:  err.Error(),
			})
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, relErr := filepath.Rel(rootDir, path)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		doc, f := loadArchiveDocument(rootDir, relSlash)
		if f != nil {
			findings = append(findings, *f)
			return nil
		}
		docs = append(docs, doc)
		return nil
	})
	if walkErr != nil {
		findings = append(findings, domain.Finding{
			Severity: enum.SeverityWarn,
			Code:     "archive-scan-error",
			RelPath:  cfg.ArchiveDir,
			Message:  walkErr.Error(),
		})
	}
	sort.Slice(docs, func(i, j int) bool {
		return docs[i].RelPath < docs[j].RelPath
	})
	return docs, findings
}

func loadArchiveDocument(rootDir, relSlash string) (domain.Document, *domain.Finding) {
	abs := filepath.Join(rootDir, filepath.FromSlash(relSlash))
	info, err := os.Stat(abs)
	if err != nil || info.Size() > maxReadBytes {
		return domain.Document{}, nil
	}
	rawBytes, err := os.ReadFile(abs)
	if err != nil {
		return domain.Document{}, nil
	}
	parsed := parser.ParseMarkdownLenient(relSlash, string(rawBytes))
	return domain.Document{
		RelPath:     relSlash,
		AbsPath:     abs,
		Title:       parsed.Title,
		Description: parsed.Description,
		Domain:      "archive",
		Kind:        enum.KindReference,
		Status:      enum.StatusActive,
		SizeBytes:   info.Size(),
		External:    true,
		Sections:    parsed.Sections,
	}, nil
}

func loadDocument(rootDir, relSlash string, external bool, fallbackKind enum.Kind, fallbackDomain string) (domain.Document, *domain.Finding) {
	abs := filepath.Join(rootDir, filepath.FromSlash(relSlash))
	info, err := os.Stat(abs)
	if err != nil {
		return domain.Document{}, &domain.Finding{
			Severity: enum.SeverityError,
			Code:     "read-error",
			RelPath:  relSlash,
			Message:  err.Error(),
		}
	}
	if info.Size() > maxReadBytes {
		return domain.Document{}, &domain.Finding{
			Severity: enum.SeverityError,
			Code:     "file-too-large",
			RelPath:  relSlash,
			Message:  fmt.Sprintf("file size %d exceeds reader safety cap %d", info.Size(), maxReadBytes),
		}
	}
	rawBytes, err := os.ReadFile(abs)
	if err != nil {
		return domain.Document{}, &domain.Finding{
			Severity: enum.SeverityError,
			Code:     "read-error",
			RelPath:  relSlash,
			Message:  err.Error(),
		}
	}
	parsed, parseErr := parser.ParseMarkdown(relSlash, string(rawBytes))
	if parseErr != nil {
		return domain.Document{}, &domain.Finding{
			Severity: enum.SeverityError,
			Code:     "frontmatter-invalid",
			RelPath:  relSlash,
			Message:  parseErr.Error(),
		}
	}
	if !external && !parsed.HasFrontmatter {
		return domain.Document{}, &domain.Finding{
			Severity: enum.SeverityError,
			Code:     "frontmatter-missing",
			RelPath:  relSlash,
			Message:  "documents inside kb/ must start with YAML frontmatter (---)",
		}
	}

	kind := parsed.Kind
	if kind == "" {
		kind = fallbackKind
	}
	if kind == "" {
		kind = enum.KindSpec
	}

	dom := parsed.Domain
	if dom == "" {
		dom = fallbackDomain
	}

	return domain.Document{
		RelPath:      relSlash,
		AbsPath:      abs,
		Title:        parsed.Title,
		Description:  parsed.Description,
		Domain:       dom,
		Kind:         kind,
		Status:       parsed.Status,
		SupersededBy: parsed.SupersededBy,
		Triggers:     parsed.Triggers,
		Anchors:        parsed.Anchors,
		VerifiedAt:     parsed.VerifiedAt,
		VerifiedCommit: parsed.VerifiedCommit,
		SizeBytes:      info.Size(),
		External:     external,
		Sections:     parsed.Sections,
	}, nil
}

func inferKindFromKBPath(kbDir, relSlash string) enum.Kind {
	trimmed := strings.TrimPrefix(relSlash, filepath.ToSlash(kbDir)+"/")
	parts := strings.Split(trimmed, "/")
	if len(parts) > 1 {
		switch parts[0] {
		case "specs":
			return enum.KindSpec
		case "decisions":
			return enum.KindDecision
		case "runbooks":
			return enum.KindRunbook
		case "references":
			return enum.KindReference
		}
	}
	return enum.KindSpec
}

func MatchesAnyGlob(relSlash string, globs []string) bool {
	for _, g := range globs {
		gSlash := filepath.ToSlash(strings.TrimSpace(g))
		if gSlash == "" {
			continue
		}
		if ok, err := filepath.Match(gSlash, relSlash); err == nil && ok {
			return true
		}
		if ok, err := filepath.Match(gSlash, filepath.Base(relSlash)); err == nil && ok {
			return true
		}
		if strings.HasSuffix(gSlash, "/**") {
			prefix := strings.TrimSuffix(gSlash, "/**")
			if relSlash == prefix || strings.HasPrefix(relSlash, prefix+"/") {
				return true
			}
		}
	}
	return false
}
