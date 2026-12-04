package setup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/workspace"
)

type WizardInput struct {
	HomeDir       string
	BinDir        string
	SourceBinPath string
	ProjectDir    string
	PathEnv       string
	PresetLang    enum.Lang
	PresetAgents  []enum.AgentTarget
	SkipBinary    bool
	InitProject   bool
	NonInteractive bool
	InteractiveIO bool
}

type wizardCopy struct {
	AgentsTitle      string
	AgentsHint       string
	AgentsWarn       string
	BinPromptFmt     string
	InitPromptFmt    string
	DoneHeader       string
	BinSavedFmt      string
	PathWarnFmt      string
	HowHeader        string
	HowBullets       []string
	OnboardHeader    string
	OnboardTermHint  string
	OnboardChatHint  string
	OnboardChatQuote string
	NewRepoHeader    string
	NewRepoInitFmt   string
	NewRepoOnboard   string
}

func copyForLang(lang enum.Lang) wizardCopy {
	if lang == enum.LangRU {
		return wizardCopy{
			AgentsTitle:   "В какие агентские среды поставить навык и правило приоритета kb?",
			AgentsHint:    "(↑/↓ выбор, Пробел — отметить, A — все, Enter — далее)",
			AgentsWarn:    "Выбери хотя бы одну среду (Пробел).",
			BinPromptFmt:  "Установить бинарник kb в %s?",
			InitPromptFmt: "Инициализировать kb прямо сейчас в текущем каталоге (%s)?",
			DoneHeader:    "Готово! Установленные файлы:",
			BinSavedFmt:   "Бинарник CLI: %s",
			PathWarnFmt:   "Папка %s не найдена в PATH. Добавь в ~/.bashrc или ~/.zshrc:\n  export PATH=\"%s:$PATH\"",
			HowHeader:     "Как устроена работа с kb:",
			HowBullets: []string{
				"kb/specs/ хранит живые правила доменов с якорями на код (anchors), а старые разборы и отчёты лежат отдельно в archive/.",
				"В ходе обычных задач агенты сами вызывают kb find (поиск канона), kb note (запись фактов) и kb check (проверка дрейфа кода).",
			},
			OnboardHeader:    "Следующий шаг — перенос текущей документации проекта в kb:",
			OnboardTermHint:  "Из терминала (покажет объём в токенах, даст выбрать модель и режим docs/deep):",
			OnboardChatHint:  "Или отправь в уже открытый чат с выбранной моделью (/kb-onboard):",
			OnboardChatQuote: "Выполни kb onboard --prompt и собери память проекта в kb",
			NewRepoHeader:    "Как развернуть kb в любом существующем проекте:",
			NewRepoInitFmt:   "1) В корне проекта создай каркас:  kb init --lang %s --hook",
			NewRepoOnboard:   "2) Перенеси текущую доку (с выбором модели и режима):  kb onboard",
		}
	}
	return wizardCopy{
		AgentsTitle:   "Select AI coding agents to configure with kb skill & priority rule",
		AgentsHint:    "(↑/↓ move, Space toggle, A toggle all, Enter confirm)",
		AgentsWarn:    "Select at least one target (press Space).",
		BinPromptFmt:  "Install kb binary to %s?",
		InitPromptFmt: "Initialize kb right now in %s?",
		DoneHeader:    "Setup complete! Configured files:",
		BinSavedFmt:   "CLI binary: %s",
		PathWarnFmt:   "%s is not in your PATH. Add this to ~/.bashrc or ~/.zshrc:\n  export PATH=\"%s:$PATH\"",
		HowHeader:     "How kb works day-to-day:",
		HowBullets: []string{
			"kb/specs/ holds living domain specs with git code anchors, while historical postmortems stay isolated in archive/.",
			"During normal tasks, agents automatically run kb find (canon lookup), kb note (quick facts), and kb check (drift gate).",
		},
		OnboardHeader:    "Next step — onboard existing project docs into kb:",
		OnboardTermHint:  "From terminal (shows token estimate, lets you choose model & docs/deep mode):",
		OnboardChatHint:  "Or send in an already open chat on your chosen model (/kb-onboard):",
		OnboardChatQuote: "Run kb onboard --prompt and populate kb",
		NewRepoHeader:    "Roll out kb in any existing repository:",
		NewRepoInitFmt:   "1) Create workspace skeleton:      kb init --lang %s --hook",
		NewRepoOnboard:   "2) Populate from existing docs (with model & cost control):  kb onboard",
	}
}

func RunWizard(in io.Reader, out io.Writer, cfg WizardInput) (Result, error) {
	interactive := cfg.InteractiveIO && !cfg.NonInteractive
	ui := newTermUI(in, out, interactive)

	if interactive {
		_, _ = fmt.Fprintf(out, "\n%s\n", ui.bold(ui.cyan("╭─ kb setup ──────────────────────────────────────────────────╮")))
		_, _ = fmt.Fprintf(out, "%s\n\n", ui.dim("│  Fast, git-anchored project memory for AI coding agents     │\n╰─────────────────────────────────────────────────────────────╯"))
	}

	lang := cfg.PresetLang
	if !lang.Valid() {
		if interactive {
			idx, err := ui.selectOne(
				"Language / Язык",
				"(↑/↓, Enter)",
				[]Choice{
					{Label: "English (en)", Detail: "English templates, index & agent instructions"},
					{Label: "Русский (ru)", Detail: "Шаблоны, индекс и инструкции агентам на русском"},
				},
				0,
			)
			if err != nil {
				return Result{}, err
			}
			if idx == 1 {
				lang = enum.LangRU
			} else {
				lang = enum.LangEN
			}
		} else {
			lang = enum.LangEN
		}
	}

	txt := copyForLang(lang)

	agents := cfg.PresetAgents
	if len(agents) == 0 {
		detected := DetectAgents(cfg.HomeDir)
		if interactive {
			detectedSet := make(map[enum.AgentTarget]bool, len(detected))
			for _, a := range detected {
				detectedSet[a] = true
			}
			targets := []struct {
				id     enum.AgentTarget
				label  string
				detail string
			}{
				{enum.AgentClaude, "Claude Code", "~/.claude/skills/kb + ~/.claude/rules/kb.md"},
				{enum.AgentCodex, "OpenAI Codex", "~/.codex/skills/kb + ~/.codex/AGENTS.md"},
				{enum.AgentOpenCode, "OpenCode", "~/.config/opencode/skills/kb + AGENTS.md"},
				{enum.AgentPi, "Pi Agent (pi)", "~/.pi/agent/skills/kb + APPEND_SYSTEM.md"},
				{enum.AgentAGY, "Antigravity (AGY)", "~/.agents/skills/kb + ~/.gemini/config/rules/kb.md"},
				{enum.AgentGeneric, "Generic (.agents)", "~/.agents/skills/kb (Cursor / Windsurf / Cline)"},
			}
			choices := make([]Choice, len(targets))
			for i, t := range targets {
				det := t.detail
				if detectedSet[t.id] && t.id != enum.AgentGeneric {
					if lang == enum.LangRU {
						det += " · обнаружен"
					} else {
						det += " · detected"
					}
				}
				choices[i] = Choice{
					Label:   t.label,
					Detail:  det,
					Checked: false,
				}
			}
			idxs, err := ui.selectMulti(txt.AgentsTitle, txt.AgentsHint, txt.AgentsWarn, choices)
			if err != nil {
				return Result{}, err
			}
			for _, idx := range idxs {
				agents = append(agents, targets[idx].id)
			}
		} else {
			agents = detected
		}
	}

	installBin := !cfg.SkipBinary && strings.TrimSpace(cfg.SourceBinPath) != "" && strings.TrimSpace(cfg.BinDir) != ""
	if installBin && interactive {
		destBin := filepath.Join(cfg.BinDir, "kb")
		if filepath.Clean(cfg.SourceBinPath) != filepath.Clean(destBin) {
			ok, err := ui.confirm(fmt.Sprintf(txt.BinPromptFmt, shortenHome(destBin, cfg.HomeDir)), true, lang == enum.LangRU)
			if err != nil {
				return Result{}, err
			}
			installBin = ok
		}
	}

	res, err := Install(Options{
		HomeDir:       cfg.HomeDir,
		BinDir:        cfg.BinDir,
		SourceBinPath: cfg.SourceBinPath,
		InstallBinary: installBin,
		Language:      lang,
		Agents:        agents,
		PathEnv:       cfg.PathEnv,
	})
	if err != nil {
		return Result{}, err
	}

	doInitProject := cfg.InitProject
	if !doInitProject && interactive && canOfferProjectInit(cfg.ProjectDir) {
		ok, err := ui.confirm(fmt.Sprintf(txt.InitPromptFmt, cfg.ProjectDir), false, lang == enum.LangRU)
		if err != nil {
			return Result{}, err
		}
		doInitProject = ok
	}

	var initRes *workspace.InitResult
	if doInitProject && strings.TrimSpace(cfg.ProjectDir) != "" {
		ir, ierr := workspace.Init(cfg.ProjectDir, workspace.InitOptions{
			Language:    lang,
			SyncMirrors: true,
			InstallHook: true,
			Now:         time.Now(),
		})
		if ierr != nil {
			return res, ierr
		}
		initRes = &ir
	}

	_, _ = fmt.Fprintf(out, "\n%s\n", ui.bold(ui.green("✓ "+txt.DoneHeader)))
	if res.BinaryPath != "" {
		_, _ = fmt.Fprintf(out, "  • %s\n", fmt.Sprintf(txt.BinSavedFmt, shortenHome(res.BinaryPath, cfg.HomeDir)))
	}
	for _, f := range res.InstalledFiles {
		_, _ = fmt.Fprintf(out, "  • %s\n", shortenHome(f, cfg.HomeDir))
	}
	if initRes != nil {
		_, _ = fmt.Fprintf(out, "  • %s\n", shortenHome(initRes.IndexPath, cfg.HomeDir))
	}

	if res.BinaryPath != "" && !res.BinInPath {
		_, _ = fmt.Fprintf(out, "\n%s\n", ui.yellow("! "+fmt.Sprintf(txt.PathWarnFmt, shortenHome(cfg.BinDir, cfg.HomeDir), cfg.BinDir)))
	}

	_, _ = fmt.Fprintf(out, "\n%s\n", ui.bold(txt.HowHeader))
	for _, bullet := range txt.HowBullets {
		_, _ = fmt.Fprintf(out, "  • %s\n", ui.dim(bullet))
	}

	inKBProject := initRes != nil
	if !inKBProject && strings.TrimSpace(cfg.ProjectDir) != "" && !isKBToolSourceRepo(cfg.ProjectDir) {
		if _, findErr := config.FindRoot(cfg.ProjectDir); findErr == nil {
			inKBProject = true
		}
	}

	if inKBProject {
		_, _ = fmt.Fprintf(out, "\n%s\n", ui.bold(txt.OnboardHeader))
		_, _ = fmt.Fprintf(out, "  1) %s\n     %s\n", txt.OnboardTermHint, ui.cyan(ui.bold("kb onboard")))
		_, _ = fmt.Fprintf(out, "  2) %s\n     %s\n", txt.OnboardChatHint, ui.cyan(txt.OnboardChatQuote))
	} else {
		_, _ = fmt.Fprintf(out, "\n%s\n", ui.bold(txt.NewRepoHeader))
		_, _ = fmt.Fprintf(out, "  %s\n  %s\n",
			ui.cyan(fmt.Sprintf(txt.NewRepoInitFmt, lang)),
			ui.cyan(txt.NewRepoOnboard),
		)
	}
	return res, nil
}

func canOfferProjectInit(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if _, err := config.FindRoot(dir); err == nil {
		return false
	}
	if isKBToolSourceRepo(dir) {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func isKBToolSourceRepo(dir string) bool {
	return dirExists(filepath.Join(dir, "cmd", "kb")) && dirExists(filepath.Join(dir, "internal", "workspace"))
}

func shortenHome(p string, home string) string {
	if home == "" {
		return p
	}
	cleanHome := filepath.Clean(home)
	cleanP := filepath.Clean(p)
	if cleanP == cleanHome {
		return "~"
	}
	if strings.HasPrefix(cleanP, cleanHome+string(filepath.Separator)) {
		return "~" + strings.TrimPrefix(cleanP, cleanHome)
	}
	return p
}
