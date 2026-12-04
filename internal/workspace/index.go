package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/i18n"
)

func RenderIndex(cfg config.Config, docs []domain.Document) string {
	lbl := i18n.For(cfg.Language)
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, lbl.IndexTitleFmt, cfg.Project)
	b.WriteString(lbl.IndexAutoNote)
	b.WriteString(lbl.IndexSearchHint)

	byDomain := make(map[string][]domain.Document)
	var unknownDomain []domain.Document

	for _, doc := range docs {
		if doc.Status != enum.StatusActive {
			continue
		}
		if cfg.HasDomain(doc.Domain) {
			byDomain[doc.Domain] = append(byDomain[doc.Domain], doc)
		} else {
			unknownDomain = append(unknownDomain, doc)
		}
	}

	kindOrder := func(k enum.Kind) int {
		switch k {
		case enum.KindSpec:
			return 1
		case enum.KindRunbook:
			return 2
		case enum.KindDecision:
			return 3
		case enum.KindReference:
			return 4
		default:
			return 5
		}
	}

	sortDocs := func(list []domain.Document) {
		sort.Slice(list, func(i, j int) bool {
			ki, kj := kindOrder(list[i].Kind), kindOrder(list[j].Kind)
			if ki != kj {
				return ki < kj
			}
			return list[i].RelPath < list[j].RelPath
		})
	}

	for _, dom := range cfg.Domains {
		list := byDomain[dom.ID]
		_, _ = fmt.Fprintf(&b, "\n## %s (`%s`)\n", dom.Title, dom.ID)
		if len(dom.Triggers) > 0 {
			_, _ = fmt.Fprintf(&b, "%s%s\n\n", lbl.IndexTriggersPrefix, strings.Join(dom.Triggers, ", "))
		} else {
			b.WriteString("\n")
		}
		if len(list) == 0 {
			b.WriteString(lbl.IndexEmptyDomain)
			continue
		}
		sortDocs(list)
		for _, doc := range list {
			summary := compactSummary(doc)
			if summary != "" {
				_, _ = fmt.Fprintf(&b, "- [%s] `%s` — %s (%s)\n", doc.Kind, doc.RelPath, doc.Title, summary)
			} else {
				_, _ = fmt.Fprintf(&b, "- [%s] `%s` — %s\n", doc.Kind, doc.RelPath, doc.Title)
			}
		}
	}

	if len(unknownDomain) > 0 {
		sortDocs(unknownDomain)
		b.WriteString(lbl.IndexUncategorized)
		for _, doc := range unknownDomain {
			_, _ = fmt.Fprintf(&b, "- [%s] `%s` — %s\n", doc.Kind, doc.RelPath, doc.Title)
		}
	}

	return b.String()
}

func WriteIndex(rootDir string, cfg config.Config, docs []domain.Document) (string, error) {
	content := RenderIndex(cfg, docs)
	kbAbs := filepath.Join(rootDir, cfg.KBDir)
	if err := os.MkdirAll(kbAbs, 0o755); err != nil {
		return "", err
	}
	tmpFile, err := os.CreateTemp(kbAbs, ".kb-index-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmpFile.Name()
	if _, err := tmpFile.WriteString(content); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmpFile.Chmod(0o644); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	indexPath := filepath.Join(kbAbs, IndexFileName)
	if err := os.Rename(tmpName, indexPath); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return indexPath, nil
}

func compactSummary(doc domain.Document) string {
	if doc.Description != "" {
		desc := doc.Description
		runes := []rune(desc)
		if len(runes) > 110 {
			desc = string(runes[:107]) + "..."
		}
		return desc
	}
	if len(doc.Triggers) > 0 {
		limit := len(doc.Triggers)
		if limit > 5 {
			limit = 5
		}
		return strings.Join(doc.Triggers[:limit], ", ")
	}
	return ""
}
