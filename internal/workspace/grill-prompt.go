package workspace

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/i18n"
)

func RenderGrillPrompt(cfg config.Config, audit GrillAudit, now time.Time) string {
	today := now.Format(time.DateOnly)
	var b strings.Builder

	targetDomain := audit.MatchedDomain
	if targetDomain == "" {
		targetDomain = audit.SuggestedSlug
	}

	ru := cfg.Language == enum.LangRU
	if ru {
		_, _ = fmt.Fprintf(&b, "Проведи точечный интерактивный допрос (`kb grill`) по зоне/домену %q проекта %q (%s), чтобы устранить расхождения между моими бизнес-ожиданиями, документацией и реальным кодом.\n\n", audit.TargetLabel, audit.ProjectName, audit.RootDir)
		b.WriteString("## Собранный прицел и сигналы расхождений\n\n")
	} else {
		_, _ = fmt.Fprintf(&b, "Run a focused, diff-driven interactive interview (`kb grill`) for target/domain %q in project %q (%s) to reconcile my business intent, documentation, and actual source code.\n\n", audit.TargetLabel, audit.ProjectName, audit.RootDir)
		b.WriteString("## Scoped Context & Pre-Detected Signals\n\n")
	}

	writeGrillInventory(&b, cfg, audit, ru)
	b.WriteString("\n")

	proto, _ := i18n.GrillProtocolMarkdown(cfg.Language)
	repl := strings.NewReplacer(
		"{{DOMAIN}}", targetDomain,
		"{{DOC_MAX_BYTES}}", strconv.FormatInt(cfg.Budgets.DocMaxBytes, 10),
		"{{TODAY}}", today,
	)
	b.WriteString(repl.Replace(proto))
	return b.String()
}

func writeGrillInventory(b *strings.Builder, cfg config.Config, audit GrillAudit, ru bool) {
	if audit.MatchedDomain != "" {
		if ru {
			_, _ = fmt.Fprintf(b, "- Домен в `kb.yaml`: `%s`\n", audit.MatchedDomain)
		} else {
			_, _ = fmt.Fprintf(b, "- Matched domain in `kb.yaml`: `%s`\n", audit.MatchedDomain)
		}
	} else if audit.IsNewDomain {
		if ru {
			_, _ = fmt.Fprintf(b, "- Домен: `%s` (пока не объявлен в `kb.yaml`; существующие домены: `%s`)\n", audit.SuggestedSlug, joinDomainIDs(cfg))
		} else {
			_, _ = fmt.Fprintf(b, "- Target domain: `%s` (not declared in `kb.yaml` yet; existing domains: `%s`)\n", audit.SuggestedSlug, joinDomainIDs(cfg))
		}
	}

	if len(audit.FocusPaths) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Зона фокуса в коде: `%s`\n", strings.Join(audit.FocusPaths, "`, `"))
		} else {
			_, _ = fmt.Fprintf(b, "- Focus paths in repository: `%s`\n", strings.Join(audit.FocusPaths, "`, `"))
		}
	} else {
		if ru {
			b.WriteString("- Зона фокуса в коде: автопоиск не нашёл отдельную подпапку — найди пакеты/хендлеры этой темы через быстрый `rg` / `git ls-files`.\n")
		} else {
			b.WriteString("- Focus paths in repository: no dedicated subfolder auto-matched — locate relevant packages/handlers first via fast `rg` / `git ls-files`.\n")
		}
	}

	if len(audit.CanonDocs) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Действующие документы в `kb/` (%d):\n", len(audit.CanonDocs))
		} else {
			_, _ = fmt.Fprintf(b, "- Relevant active docs in `kb/` (%d):\n", len(audit.CanonDocs))
		}
		for _, d := range audit.CanonDocs {
			ver := d.VerifiedAt
			if ver == "" {
				ver = "n/a"
			}
			_, _ = fmt.Fprintf(b, "  - `%s` (%s/%s, verified_at: %s) — %s\n", d.RelPath, d.Domain, d.Kind, ver, d.Title)
		}
	} else {
		if ru {
			b.WriteString("- Действующие спеки в `kb/`: по этой теме пока нет.\n")
		} else {
			b.WriteString("- Active specs in `kb/`: none yet for this topic.\n")
		}
	}

	if len(audit.DriftFindings) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Обнаружен дрейф кода / битые якоря (%d — ОБЯЗАТЕЛЬНО проверить!):\n", len(audit.DriftFindings))
		} else {
			_, _ = fmt.Fprintf(b, "- Detected code drift / anchor issues (%d — MUST inspect!):\n", len(audit.DriftFindings))
		}
		for _, f := range audit.DriftFindings {
			_, _ = fmt.Fprintf(b, "  - `[%s] %s` %s: %s\n", f.Severity, f.Code, f.RelPath, f.Message)
		}
		for _, dl := range audit.DriftLogs {
			_, _ = fmt.Fprintf(b, "  - Commits in `%s` since `%s`:\n", dl.Anchor, dl.VerifiedAt)
			for _, c := range dl.Commits {
				_, _ = fmt.Fprintf(b, "    - `%s`\n", c)
			}
		}
	}

	if len(audit.InboxMatches) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Неразобранные заметки из `kb/inbox.md` (%d):\n", len(audit.InboxMatches))
		} else {
			_, _ = fmt.Fprintf(b, "- Unmerged notes from `kb/inbox.md` (%d):\n", len(audit.InboxMatches))
		}
		for _, line := range audit.InboxMatches {
			_, _ = fmt.Fprintf(b, "  - %s\n", line)
		}
	}

	if len(audit.ActiveDeltas) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Открытые дельта-спеки в `changes/` (%d): `%s`\n", len(audit.ActiveDeltas), strings.Join(audit.ActiveDeltas, "`, `"))
		} else {
			_, _ = fmt.Fprintf(b, "- Open delta specs in `changes/` (%d): `%s`\n", len(audit.ActiveDeltas), strings.Join(audit.ActiveDeltas, "`, `"))
		}
	}

	if len(audit.LocalDocs) > 0 {
		docLimit := len(audit.LocalDocs)
		if docLimit > maxGrillListedDocs {
			docLimit = maxGrillListedDocs
		}
		if ru {
			_, _ = fmt.Fprintf(b, "- Локальные Markdown-доки вне `kb/` для сверки (%d):\n", len(audit.LocalDocs))
		} else {
			_, _ = fmt.Fprintf(b, "- Local Markdown docs outside `kb/` to cross-check (%d):\n", len(audit.LocalDocs))
		}
		for _, d := range audit.LocalDocs[:docLimit] {
			if d.Title != "" {
				_, _ = fmt.Fprintf(b, "  - `%s` (%d B) — %s\n", d.RelPath, d.SizeBytes, d.Title)
			} else {
				_, _ = fmt.Fprintf(b, "  - `%s` (%d B)\n", d.RelPath, d.SizeBytes)
			}
		}
		if len(audit.LocalDocs) > docLimit {
			_, _ = fmt.Fprintf(b, "  - ... +%d more\n", len(audit.LocalDocs)-docLimit)
		}
	}

	if len(audit.CodeFiles) > 0 {
		limit := len(audit.CodeFiles)
		if limit > maxGrillListedFiles {
			limit = maxGrillListedFiles
		}
		if ru {
			_, _ = fmt.Fprintf(b, "- Исходные файлы в зоне фокуса (%d файлов, ~%.1f КБ):\n", len(audit.CodeFiles), float64(audit.CodeBytes)/1024.0)
		} else {
			_, _ = fmt.Fprintf(b, "- Source files in focus scope (%d files, ~%.1f KB):\n", len(audit.CodeFiles), float64(audit.CodeBytes)/1024.0)
		}
		for _, cf := range audit.CodeFiles[:limit] {
			_, _ = fmt.Fprintf(b, "  - `%s`\n", cf)
		}
		if len(audit.CodeFiles) > limit {
			_, _ = fmt.Fprintf(b, "  - ... +%d more\n", len(audit.CodeFiles)-limit)
		}
	}
}

func joinDomainIDs(cfg config.Config) string {
	ids := make([]string, 0, len(cfg.Domains))
	for _, d := range cfg.Domains {
		ids = append(ids, d.ID)
	}
	return strings.Join(ids, "`, `")
}

func deduplicateFocusPaths(set map[string]bool) []string {
	raw := make([]string, 0, len(set))
	for k := range set {
		raw = append(raw, k)
	}
	sort.Strings(raw)
	var out []string
	for _, p := range raw {
		covered := false
		for _, prev := range out {
			if p == prev || strings.HasPrefix(p, prev+"/") {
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

func sanitizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	var b strings.Builder
	prevDash := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
			prevDash = false
			continue
		}
		if b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	res := strings.Trim(b.String(), "-")
	if len(res) > 62 {
		res = strings.TrimRight(res[:62], "-")
	}
	return res
}
