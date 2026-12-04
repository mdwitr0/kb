package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/domain"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/i18n"
)

type GrillOptions struct {
	StartDir string
	Target   string
	DomainID string
	Paths    []string
}

type GrillAudit struct {
	ProjectName   string
	RootDir       string
	StartRel      string
	TargetRequest string
	DomainID      string
	CanonDocs     []domain.Document
	Subprojects   []SubprojectStatus
	TopDirs       []string
	PinnedContext *PathContext
}

func (a GrillAudit) EstimatedStartTokens() int {
	// Compact map + protocol starts at ~1.5k-3k tokens; agent loads target code after resolving path
	base := 1800 + len(a.CanonDocs)*60 + len(a.Subprojects)*30
	if a.PinnedContext != nil {
		base += 1200
	}
	return base
}

func InspectForGrill(ctx context.Context, rootDir string, cfg config.Config, opts GrillOptions) (GrillAudit, error) {
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return GrillAudit{}, err
	}
	startAbs := rootAbs
	if strings.TrimSpace(opts.StartDir) != "" {
		if resolved, serr := filepath.Abs(opts.StartDir); serr == nil {
			startAbs = resolved
		}
	}

	domID := strings.ToLower(strings.TrimSpace(opts.DomainID))
	if domID != "" && !cfg.HasDomain(domID) {
		return GrillAudit{}, fmt.Errorf("domain %q not found in kb.yaml (available: %s)", domID, joinDomainIDsPlain(cfg))
	}

	var startRel string
	if startAbs != rootAbs && isWithinRoot(rootAbs, startAbs) {
		if rel, rerr := filepath.Rel(rootAbs, startAbs); rerr == nil && rel != "." {
			startRel = filepath.ToSlash(rel)
		}
	}

	target := strings.TrimSpace(opts.Target)
	if target == "" {
		switch {
		case domID != "":
			target = domID
		case len(opts.Paths) > 0:
			target = strings.Join(opts.Paths, ", ")
		case startRel != "":
			target = startRel
		default:
			target = cfg.Project
		}
	}

	docs, _ := ScanCanon(rootAbs, cfg)
	var nativeDocs []domain.Document
	for _, d := range docs {
		if d.Status == enum.StatusActive && !d.External {
			nativeDocs = append(nativeDocs, d)
		}
	}
	subs, _ := DiscoverSubprojects(ctx, rootAbs, cfg, docs)

	kbPrefix := filepath.ToSlash(cfg.KBDir)
	archPrefix := filepath.ToSlash(cfg.ArchiveDir)
	chgPrefix := filepath.ToSlash(cfg.ChangesDir)
	var topDirs []string
	if entries, rerr := os.ReadDir(rootAbs); rerr == nil {
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || skippedWalkDirs[name] || name == "artifacts" || name == "feature" || strings.HasPrefix(name, ".") {
				continue
			}
			if name == kbPrefix || name == archPrefix || name == chgPrefix {
				continue
			}
			topDirs = append(topDirs, name)
		}
	}
	sort.Strings(topDirs)

	audit := GrillAudit{
		ProjectName:   cfg.Project,
		RootDir:       rootAbs,
		StartRel:      startRel,
		TargetRequest: target,
		DomainID:      domID,
		CanonDocs:     nativeDocs,
		Subprojects:   subs,
		TopDirs:       topDirs,
	}

	if len(opts.Paths) > 0 {
		pinned, perr := InspectPathContext(ctx, rootAbs, cfg, ContextOptions{
			StartDir: startAbs,
			Paths:    opts.Paths,
		})
		if perr != nil {
			return GrillAudit{}, perr
		}
		audit.PinnedContext = &pinned
	}

	return audit, nil
}

func RenderGrillPrompt(cfg config.Config, audit GrillAudit, now time.Time) string {
	today := now.Format(time.DateOnly)
	ru := cfg.Language == enum.LangRU
	var b strings.Builder

	if ru {
		_, _ = fmt.Fprintf(&b, "Проведи точечный интерактивный допрос (`kb grill`) по запросу пользователя: **%q**\nПроект: `%s` (`%s`)\n\n", audit.TargetRequest, audit.ProjectName, audit.RootDir)
		if audit.StartRel != "" {
			_, _ = fmt.Fprintf(&b, "- Текущая рабочая подпапка пользователя: `%s`\n", audit.StartRel)
		}
		if audit.DomainID != "" {
			_, _ = fmt.Fprintf(&b, "- Явно указанный домен: `%s`\n", audit.DomainID)
		}
		if audit.PinnedContext == nil {
			b.WriteString("\n## Компактная карта проекта (для точного определения сервиса/пути)\n\n")
		}
	} else {
		_, _ = fmt.Fprintf(&b, "Run a focused, diff-driven interactive interview (`kb grill`) for user request: **%q**\nProject: `%s` (`%s`)\n\n", audit.TargetRequest, audit.ProjectName, audit.RootDir)
		if audit.StartRel != "" {
			_, _ = fmt.Fprintf(&b, "- User's current working subdirectory: `%s`\n", audit.StartRel)
		}
		if audit.DomainID != "" {
			_, _ = fmt.Fprintf(&b, "- Explicitly requested domain: `%s`\n", audit.DomainID)
		}
		if audit.PinnedContext == nil {
			b.WriteString("\n## Compact Project Map (use this to resolve the exact service/path)\n\n")
		}
	}

	if audit.PinnedContext != nil {
		b.WriteString("\n")
		b.WriteString(FormatPathContext(*audit.PinnedContext, ru))
	} else {
		writeCompactProjectMap(&b, cfg, audit, ru)
	}
	b.WriteString("\n")

	proto, _ := i18n.GrillProtocolMarkdown(cfg.Language)
	domPlaceholder := audit.DomainID
	if domPlaceholder == "" {
		domPlaceholder = "<domain>"
	}
	repl := strings.NewReplacer(
		"{{DOMAIN}}", domPlaceholder,
		"{{DOC_MAX_BYTES}}", strconv.FormatInt(cfg.Budgets.DocMaxBytes, 10),
		"{{TODAY}}", today,
	)
	b.WriteString(repl.Replace(proto))
	return b.String()
}

func writeCompactProjectMap(b *strings.Builder, cfg config.Config, audit GrillAudit, ru bool) {
	if ru {
		b.WriteString("- Домены в `kb.yaml`:\n")
	} else {
		b.WriteString("- Domains in `kb.yaml`:\n")
	}
	for _, d := range cfg.Domains {
		if len(d.Triggers) > 0 {
			_, _ = fmt.Fprintf(b, "  - `%s` — %s (triggers: %s)\n", d.ID, d.Title, strings.Join(d.Triggers, ", "))
		} else {
			_, _ = fmt.Fprintf(b, "  - `%s` — %s\n", d.ID, d.Title)
		}
	}

	if len(audit.CanonDocs) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Действующие спеки и решения в `kb/` (%d):\n", len(audit.CanonDocs))
		} else {
			_, _ = fmt.Fprintf(b, "- Active specs & decisions in `kb/` (%d):\n", len(audit.CanonDocs))
		}
		for _, d := range audit.CanonDocs {
			ver := d.VerifiedAt
			if ver == "" {
				ver = "n/a"
			}
			_, _ = fmt.Fprintf(b, "  - `%s` (%s/%s, verified_at: %s) — %s\n", d.RelPath, d.Domain, d.Kind, ver, d.Title)
		}
	}

	if len(audit.Subprojects) > 0 {
		var paths []string
		for _, s := range audit.Subprojects {
			if !s.Ignored {
				paths = append(paths, s.RelPath)
			}
		}
		if len(paths) > 0 {
			if ru {
				_, _ = fmt.Fprintf(b, "- Вложенные git-репозитории сервисов (%d): `%s`\n", len(paths), strings.Join(paths, "`, `"))
			} else {
				_, _ = fmt.Fprintf(b, "- Nested git service repositories (%d): `%s`\n", len(paths), strings.Join(paths, "`, `"))
			}
		}
	}
	if len(audit.TopDirs) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Верхнеуровневые директории проекта: `%s`\n", strings.Join(audit.TopDirs, "`, `"))
		} else {
			_, _ = fmt.Fprintf(b, "- Top-level directories: `%s`\n", strings.Join(audit.TopDirs, "`, `"))
		}
	}
}

func joinDomainIDsPlain(cfg config.Config) string {
	ids := make([]string, 0, len(cfg.Domains))
	for _, d := range cfg.Domains {
		ids = append(ids, d.ID)
	}
	return strings.Join(ids, ", ")
}
