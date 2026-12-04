package workspace

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/parser"
)

const maxOnboardDocsListed = 80

type DiscoveredDoc struct {
	RelPath   string
	Title     string
	SizeBytes int64
	IsDated   bool
}

type OnboardAudit struct {
	ProjectName    string
	RootDir        string
	LivingDocs     []DiscoveredDoc
	DatedDocs      []DiscoveredDoc
	Subprojects    []SubprojectStatus
	TopCodeDirs    []string
	SubDocBytesSum int64
}

func (a OnboardAudit) TotalDocBytes() int64 {
	var sum int64
	for _, d := range a.LivingDocs {
		sum += d.SizeBytes
	}
	return sum + a.SubDocBytesSum
}

func (a OnboardAudit) EstimatedReadTokens() int {
	total := a.TotalDocBytes()
	if total <= 0 {
		return 1000
	}
	// ~3.5 bytes per token across mixed UTF-8 Markdown
	est := int(total*2/7) + 1500
	return est
}

func InspectForOnboarding(ctx context.Context, rootDir string, cfg config.Config) (OnboardAudit, error) {
	audit := OnboardAudit{
		ProjectName: cfg.Project,
		RootDir:     rootDir,
	}

	docs, _ := ScanCanon(rootDir, cfg)
	subs, _ := DiscoverSubprojects(ctx, rootDir, cfg, docs)
	audit.Subprojects = subs
	for _, s := range subs {
		for _, ld := range s.LocalDocs {
			if strings.Contains(ld, " ") {
				continue
			}
			if info, statErr := os.Stat(filepath.Join(rootDir, filepath.FromSlash(ld))); statErr == nil {
				audit.SubDocBytesSum += info.Size()
			}
		}
	}

	subPrefixList := make([]string, 0, len(subs))
	for _, s := range subs {
		subPrefixList = append(subPrefixList, s.RelPath)
	}

	kbPrefix := filepath.ToSlash(cfg.KBDir)
	archPrefix := filepath.ToSlash(cfg.ArchiveDir)
	changesPrefix := filepath.ToSlash(cfg.ChangesDir)

	topEntries, err := os.ReadDir(rootDir)
	if err != nil {
		return OnboardAudit{}, err
	}
	for _, e := range topEntries {
		name := e.Name()
		if !e.IsDir() || skippedWalkDirs[name] || strings.HasPrefix(name, ".") {
			continue
		}
		if name == kbPrefix || name == archPrefix || name == changesPrefix || name == "docs" {
			continue
		}
		audit.TopCodeDirs = append(audit.TopCodeDirs, name)
	}
	sort.Strings(audit.TopCodeDirs)

	_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if walkErr != nil || p == rootDir {
			return nil
		}
		rel, rerr := filepath.Rel(rootDir, p)
		if rerr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)

		if d.IsDir() {
			name := d.Name()
			if skippedWalkDirs[name] || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if relSlash == kbPrefix || strings.HasPrefix(relSlash, kbPrefix+"/") ||
				relSlash == archPrefix || strings.HasPrefix(relSlash, archPrefix+"/") ||
				relSlash == changesPrefix || strings.HasPrefix(relSlash, changesPrefix+"/") {
				return filepath.SkipDir
			}
			for _, sp := range subPrefixList {
				if relSlash == sp {
					return filepath.SkipDir
				}
			}
			return nil
		}

		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		if lstat, lerr := os.Lstat(p); lerr == nil && lstat.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		title := extractQuickHeading(p)
		item := DiscoveredDoc{
			RelPath:   relSlash,
			Title:     title,
			SizeBytes: info.Size(),
			IsDated:   datedReportRe.MatchString(strings.ToLower(d.Name())),
		}
		if item.IsDated {
			audit.DatedDocs = append(audit.DatedDocs, item)
		} else {
			audit.LivingDocs = append(audit.LivingDocs, item)
		}
		return nil
	})

	sort.Slice(audit.LivingDocs, func(i, j int) bool { return audit.LivingDocs[i].RelPath < audit.LivingDocs[j].RelPath })
	sort.Slice(audit.DatedDocs, func(i, j int) bool { return audit.DatedDocs[i].RelPath < audit.DatedDocs[j].RelPath })

	return audit, nil
}

func RenderOnboardPrompt(cfg config.Config, audit OnboardAudit, mode enum.OnboardMode, now time.Time) string {
	if mode == "" {
		mode = enum.OnboardDocs
	}
	today := now.Format(time.DateOnly)
	var b strings.Builder

	if cfg.Language == enum.LangRU {
		if mode == enum.OnboardDeep {
			_, _ = fmt.Fprintf(&b, "Проведи глубокий анализ документации и исходного кода проекта %q (%s) и перенеси живые знания в систему памяти `kb`.\n\n", audit.ProjectName, audit.RootDir)
		} else {
			_, _ = fmt.Fprintf(&b, "Структурируй существующую документацию проекта %q (%s) в систему памяти `kb` в экономном режиме (без сплошного чтения исходного кода).\n\n", audit.ProjectName, audit.RootDir)
		}
		b.WriteString("## Обнаруженная фактура проекта\n\n")
		writeAuditInventory(&b, audit, true)

		step1RU := `1. **Собери знания из найденных документов (ЭКОНОМНЫЙ РЕЖИМ — береги токены):**
   - Прочитай перечисленные выше корневые Markdown-файлы, ` + "`docs/`" + ` и локальные ` + "`CLAUDE.md` / `AGENTS.md` / `README.md`" + ` вложенных подпроектов.
   - **НЕ читай исходный код сервисов подряд!** Для заполнения ` + "`anchors`" + ` проверяй реальные пути только быстрыми ` + "`ls`" + ` / ` + "`git ls-files`" + `, а открывать конкретный файл кода разрешено **только** если два документа явно противоречат друг другу или доков нет совсем.
   - **Файлы внутри вложенных git-подпроектов не трогай и не коммить** — их знания агрегируются вверх в корневой ` + "`kb/specs/`" + `.`
		if mode == enum.OnboardDeep {
			step1RU = `1. **Прочитай найденные документы и сверь ключевые факты с кодом (ГЛУБОКИЙ РЕЖИМ):**
   - Изучи корневые Markdown-файлы, папку ` + "`docs/`" + ` и локальные ` + "`CLAUDE.md` / `AGENTS.md` / `README.md` / `docs/`" + ` внутри вложенных подпроектов.
   - Проверь ключевые инварианты, порты, схемы, лимиты и пути по точкам входа и конфигам в коде проекта; устаревшее отбрось.
   - **Файлы внутри вложенных git-подпроектов не трогай и не коммить** — их знания агрегируются вверх в корневой ` + "`kb/specs/`" + `.`
		}

		_, _ = fmt.Fprintf(&b, `
## Обязательный порядок работы

%s
2. **Спроектируй домены и синонимы в корневом `+"`kb.yaml`"+`:**
   - Замени дефолтный шаблон `+"`domains:`"+` на реальные домены этого проекта (обычно 2–9 доменов) с понятными `+"`triggers`"+`.
   - Добавь сленг, сокращения и алиасы сервисов проекта в `+"`synonyms`"+`.
   - Если в проекте есть пустые/тестовые вложенные репозитории, перечисли только их в `+"`ignore_subprojects`"+`.
3. **Заполни канон в `+"`kb/specs/<domain>.md`"+` и `+"`kb/decisions/`"+`:**
   - В `+"`kb/specs/`"+` пиши только **текущее устройство и инварианты** (лимит файла — до %d байт; крупные темы декомпозируй).
   - В шапке каждой спеки укажи валидный YAML frontmatter: `+"`title`, `domain`, `kind: spec`, `status: active`, `description`, `triggers`, `anchors`, `verified_at: %s`"+`.
   - В `+"`anchors`"+` привяжи реальные пути к коду/конфигам (`+"`path/to/dir`"+` или `+"`path/to/file.go#Symbol`"+`), покрыв **все** живые вложенные подпроекты.
   - Архитектурные решения «почему сделано так» и жёсткие запреты оформи в `+"`kb/decisions/`"+` (`+"`kind: decision`"+`).
   - Старые датированные отчёты и постмортемы (если они не являются живыми спеками и не затронуты незакоммиченной работой) аккуратно перенеси в `+"`archive/reports/`"+`.
4. **Приведи в порядок корневой `+"`%s`"+`:**
   - Оставь в корневом `+"`%s`"+` компактную входную карту проекта, команды сборки/деплоя и явное правило: корневой `+"`kb/`"+` (`+"`kb find`"+`, `+"`kb/INDEX.md`"+`) — единственный источник истины и перекрывает старые локальные доки подпроектов. Проверь, что зеркала (%s) остаются симлинками на `+"`%s`"+`.
5. **Финальная проверка (обязательный критерий готовности):**
   - Выполни `+"`kb index && kb check --strict && kb subprojects && kb status`"+`.
   - Исправь любые ошибки якорей, непокрытые подпроекты или предупреждения, пока `+"`kb check --strict`"+` не выдаст `+"`0 errors, 0 suspect, 0 warn`"+`.
`, step1RU, cfg.Budgets.DocMaxBytes, today, cfg.RootInstruction.Master, cfg.RootInstruction.Master, strings.Join(cfg.RootInstruction.Mirrors, ", "), cfg.RootInstruction.Master)
		return b.String()
	}

	if mode == enum.OnboardDeep {
		_, _ = fmt.Fprintf(&b, "Perform a deep analysis of existing documentation and source code in project %q (%s) and onboard its living knowledge into `kb`.\n\n", audit.ProjectName, audit.RootDir)
	} else {
		_, _ = fmt.Fprintf(&b, "Consolidate existing documentation of project %q (%s) into `kb` in token-efficient docs-first mode (without reading all source code).\n\n", audit.ProjectName, audit.RootDir)
	}
	b.WriteString("## Discovered Repository Inventory\n\n")
	writeAuditInventory(&b, audit, false)

	step1EN := `1. **Consolidate from discovered docs (DOCS-FIRST TOKEN-SAFE MODE):**
   - Read the discovered root Markdown docs, ` + "`docs/`" + `, and local ` + "`CLAUDE.md` / `AGENTS.md` / `README.md`" + ` inside nested subprojects.
   - **Do NOT read source code files wholesale!** Verify ` + "`anchors`" + ` paths with cheap ` + "`ls`" + ` / ` + "`git ls-files`" + ` checks, and only open a specific code file if two docs directly contradict each other or no docs exist.
   - **Do NOT modify files inside nested git subprojects** — aggregate their active knowledge upward into the root ` + "`kb/specs/`" + `.`
	if mode == enum.OnboardDeep {
		step1EN = `1. **Read existing docs & cross-check against source code (DEEP AUDIT MODE):**
   - Read all discovered root Markdown docs, ` + "`docs/`" + `, and local ` + "`CLAUDE.md` / `AGENTS.md` / `README.md` / `docs/`" + ` inside nested subprojects.
   - Verify key invariants, ports, configs, limits, and architecture against entrypoints and configs in source code; drop obsolete claims.
   - **Do NOT modify files inside nested git subprojects** — aggregate their active knowledge upward into the root ` + "`kb/specs/`" + `.`
	}

	_, _ = fmt.Fprintf(&b, `
## Required Onboarding Steps

%s
2. **Configure real domains & synonyms in root `+"`kb.yaml`"+`:**
   - Replace the placeholder `+"`domains:`"+` list with 2–9 clear domains matching this codebase and populate `+"`triggers`"+`.
   - Add project abbreviations, service aliases, and team slang under `+"`synonyms`"+`.
   - List only genuinely empty/stub nested repos under `+"`ignore_subprojects`"+`.
3. **Author living specs (`+"`kb/specs/<domain>.md`"+`) & decisions (`+"`kb/decisions/`"+`):**
   - `+"`kb/specs/`"+` holds **only current behavior and invariants** (keep each file under %d bytes).
   - Include valid YAML frontmatter on every spec: `+"`title`, `domain`, `kind: spec`, `status: active`, `description`, `triggers`, `anchors`, `verified_at: %s`"+`.
   - Add concrete code/file `+"`anchors`"+` (`+"`path/to/dir`"+` or `+"`path/to/file.go#Symbol`"+`), covering **all** active nested subprojects.
   - Put architectural rationale ("why") and permanent bans into `+"`kb/decisions/`"+` (`+"`kind: decision`"+`).
   - Move dated historical incident/audit reports into `+"`archive/reports/`"+` (preserving uncommitted work).
4. **Consolidate root `+"`%s`"+`:**
   - Keep root `+"`%s`"+` concise: build/deploy commands, safety rules, and explicit pointer that root `+"`kb/`"+` (`+"`kb find`"+`, `+"`kb/INDEX.md`"+`) is the single source of truth overriding stale subproject docs. Keep mirrors (%s) symlinked to `+"`%s`"+`.
5. **Verify strict gate (mandatory definition of done):**
   - Run `+"`kb index && kb check --strict && kb subprojects && kb status`"+`.
   - Resolve any missing anchors, uncovered subprojects, or warnings until `+"`kb check --strict`"+` reports `+"`0 errors, 0 suspect, 0 warn`"+`.
`, step1EN, cfg.Budgets.DocMaxBytes, today, cfg.RootInstruction.Master, cfg.RootInstruction.Master, strings.Join(cfg.RootInstruction.Mirrors, ", "), cfg.RootInstruction.Master)
	return b.String()
}

func writeAuditInventory(b *strings.Builder, audit OnboardAudit, ru bool) {
	if len(audit.TopCodeDirs) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Верхнеуровневые директории проекта: `%s`\n", strings.Join(audit.TopCodeDirs, "`, `"))
		} else {
			_, _ = fmt.Fprintf(b, "- Top-level directories: `%s`\n", strings.Join(audit.TopCodeDirs, "`, `"))
		}
	}

	if len(audit.LivingDocs) == 0 {
		if ru {
			b.WriteString("- Существующие Markdown-документы в корне и `docs/`: не найдены (изучи сам код и конфиги).\n")
		} else {
			b.WriteString("- Existing Markdown docs in root & `docs/`: none found (inspect source code & configs directly).\n")
		}
	} else {
		if ru {
			_, _ = fmt.Fprintf(b, "- Найдено Markdown-документов для разбора (%d):\n", len(audit.LivingDocs))
		} else {
			_, _ = fmt.Fprintf(b, "- Markdown docs to analyze (%d):\n", len(audit.LivingDocs))
		}
		limit := len(audit.LivingDocs)
		if limit > maxOnboardDocsListed {
			limit = maxOnboardDocsListed
		}
		for _, d := range audit.LivingDocs[:limit] {
			if d.Title != "" {
				_, _ = fmt.Fprintf(b, "  - `%s` (%d B) — %s\n", d.RelPath, d.SizeBytes, d.Title)
			} else {
				_, _ = fmt.Fprintf(b, "  - `%s` (%d B)\n", d.RelPath, d.SizeBytes)
			}
		}
		if len(audit.LivingDocs) > limit {
			_, _ = fmt.Fprintf(b, "  - ... +%d more\n", len(audit.LivingDocs)-limit)
		}
	}

	if len(audit.DatedDocs) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Датированные отчёты вне `archive/` (%d — кандидаты на перенос в `archive/reports/`):\n", len(audit.DatedDocs))
		} else {
			_, _ = fmt.Fprintf(b, "- Dated reports outside `archive/` (%d — candidates for `archive/reports/`):\n", len(audit.DatedDocs))
		}
		for _, d := range audit.DatedDocs {
			_, _ = fmt.Fprintf(b, "  - `%s`\n", d.RelPath)
		}
	}

	if len(audit.Subprojects) > 0 {
		if ru {
			_, _ = fmt.Fprintf(b, "- Вложенные git-подпроекты (%d — агрегировать в корневой `kb/specs/` без правки файлов внутри них):\n", len(audit.Subprojects))
		} else {
			_, _ = fmt.Fprintf(b, "- Nested git subprojects (%d — aggregate into root `kb/specs/` without editing inside them):\n", len(audit.Subprojects))
		}
		for _, s := range audit.Subprojects {
			if len(s.LocalDocs) > 0 {
				_, _ = fmt.Fprintf(b, "  - `%s` (local docs: %s)\n", s.RelPath, strings.Join(s.LocalDocs, ", "))
			} else {
				_, _ = fmt.Fprintf(b, "  - `%s`\n", s.RelPath)
			}
		}
	}
}

func extractQuickHeading(absPath string) string {
	f, err := os.Open(absPath)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	const maxHeadBytes = 16384
	raw, err := io.ReadAll(io.LimitReader(f, maxHeadBytes))
	if err != nil {
		return ""
	}
	s := string(raw)
	if len(raw) == maxHeadBytes {
		if idx := strings.LastIndexByte(s, '\n'); idx > 0 {
			s = s[:idx]
		}
	}
	return parser.ParseMarkdownLenient(filepath.Base(absPath), s).Title
}
