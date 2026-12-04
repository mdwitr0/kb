package setup

import (
	"fmt"
	"io"

	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
)

type OnboardPlan struct {
	Agent     enum.AgentTarget
	Mode      enum.OnboardMode
	Perms     enum.PermMode
	Model     string
	Effort    string
	PrintOnly bool
}

type OnboardWizardOpts struct {
	Language      enum.Lang
	AvailableCLIs []enum.AgentTarget
	PresetAgent   enum.AgentTarget
	PresetMode    enum.OnboardMode
	PresetPerms   enum.PermMode
	PresetModel   string
	PresetEffort  string
	DocCount      int
	SubCount      int
	TotalBytes    int64
	EstTokens     int
}

func RunOnboardWizard(in io.Reader, out io.Writer, opts OnboardWizardOpts) (OnboardPlan, error) {
	ui := newTermUI(in, out, true)
	ru := opts.Language == enum.LangRU

	kbSize := float64(opts.TotalBytes) / 1024.0
	if ru {
		_, _ = fmt.Fprintf(out, "\n%s %d доков (~%.1f КБ, ~%dk входных токенов) · %d вложенных подпроектов\n\n",
			ui.bold("Оценка объёма:"), opts.DocCount, kbSize, (opts.EstTokens+999)/1000, opts.SubCount)
	} else {
		_, _ = fmt.Fprintf(out, "\n%s %d docs (~%.1f KB, ~%dk input tokens) · %d nested subprojects\n\n",
			ui.bold("Estimated scope:"), opts.DocCount, kbSize, (opts.EstTokens+999)/1000, opts.SubCount)
	}

	var plan OnboardPlan

	// 1. Mode selection (docs-first safe default vs deep code audit)
	if opts.PresetMode != "" {
		plan.Mode = opts.PresetMode
	} else {
		modeTitle := "Choose analysis depth (protects your token quota)"
		docsItem := Choice{Label: "Docs-first (recommended)", Detail: "Consolidates existing .md docs without reading all code — fast & low cost"}
		deepItem := Choice{Label: "Deep + Code audit", Detail: "Cross-checks claims against source code — slower, higher token/quota spend"}
		if ru {
			modeTitle = "Выбери глубину разбора (защита лимитов и бюджета)"
			docsItem = Choice{Label: "Экономный: по готовым .md (рекомендуется)", Detail: "Собирает канон из текущих доков без чтения всего кода — быстро и дёшево"}
			deepItem = Choice{Label: "Глубокий: доки + сверка с кодом", Detail: "Дополнительно читает код сервисов — дольше, заметно больший расход лимита"}
		}
		mIdx, err := ui.selectOne(modeTitle, "(↑/↓, Enter)", []Choice{docsItem, deepItem}, 0)
		if err != nil {
			return OnboardPlan{}, err
		}
		if mIdx == 1 {
			plan.Mode = enum.OnboardDeep
		} else {
			plan.Mode = enum.OnboardDocs
		}
	}

	// 2. Agent CLI or Print-only selection
	if opts.PresetAgent != "" {
		plan.Agent = opts.PresetAgent
	} else {
		choice, err := SelectOnboardAction(in, out, opts.Language, opts.AvailableCLIs)
		if err != nil {
			return OnboardPlan{}, err
		}
		if choice.PrintOnly {
			plan.PrintOnly = true
			return plan, nil
		}
		plan.Agent = choice.Agent
	}

	// 3. Model & effort selection to avoid accidentally burning Opus/Neon/API credits
	if opts.PresetModel != "" || opts.PresetEffort != "" {
		plan.Model = opts.PresetModel
		plan.Effort = opts.PresetEffort
	} else {
		model, effort, err := selectModelForAgent(ui, opts.Language, plan.Agent)
		if err != nil {
			return OnboardPlan{}, err
		}
		plan.Model = model
		plan.Effort = effort
	}

	// 4. Permission mode selection (scoped safe auto vs full YOLO vs manual prompts)
	if opts.PresetPerms != "" {
		plan.Perms = opts.PresetPerms
	} else if plan.Agent == enum.AgentPi {
		plan.Perms = enum.PermScoped
	} else {
		perms, perr := selectPermMode(ui, ru)
		if perr != nil {
			return OnboardPlan{}, perr
		}
		plan.Perms = perms
	}

	// 5. Final explicit confirmation before spawning the agent CLI
	summary := string(plan.Agent)
	if plan.Model != "" {
		summary += " --model " + plan.Model
	}
	if plan.Effort != "" {
		summary += " --effort " + plan.Effort
	}
	confirmTitle := fmt.Sprintf("Launch %s (%s, perms: %s)?", summary, plan.Mode, plan.Perms)
	if ru {
		confirmTitle = fmt.Sprintf("Запустить %s (режим: %s, права: %s)?", summary, plan.Mode, plan.Perms)
	}
	ok, err := ui.confirm(confirmTitle, true, ru)
	if err != nil {
		return OnboardPlan{}, err
	}
	if !ok {
		return OnboardPlan{}, kberrors.ErrCanceled
	}

	return plan, nil
}

type modelPreset struct {
	label  string
	detail string
	model  string
	effort string
	custom bool
}

func selectModelForAgent(ui *termUI, lang enum.Lang, agent enum.AgentTarget) (string, string, error) {
	ru := lang == enum.LangRU
	title := "Select model / quota tier"
	customPrompt := "Enter model identifier (e.g. sonnet, gpt-5.4-mini, provider/model)"
	if ru {
		title = "Выбери модель (чтобы не сжечь дорогой лимит)"
		customPrompt = "Введи имя модели (например: sonnet, gpt-5.4-mini, provider/model)"
	}

	presets := presetsForAgent(agent, ru)
	choices := make([]Choice, len(presets))
	for i, p := range presets {
		choices[i] = Choice{Label: p.label, Detail: p.detail}
	}

	idx, err := ui.selectOne(title, "(↑/↓, Enter)", choices, 0)
	if err != nil {
		return "", "", err
	}
	picked := presets[idx]
	if picked.custom {
		customModel, lerr := ui.readLine(customPrompt)
		if lerr != nil {
			return "", "", lerr
		}
		return customModel, "", nil
	}
	return picked.model, picked.effort, nil
}

func presetsForAgent(agent enum.AgentTarget, ru bool) []modelPreset {
	switch agent {
	case enum.AgentClaude:
		if ru {
			return []modelPreset{
				{label: "sonnet (medium)", detail: "Рекомендуется: высокое качество без сжигания лимита Opus", model: "sonnet", effort: "medium"},
				{label: "haiku (low)", detail: "Максимальная экономия токенов и скорости", model: "haiku", effort: "low"},
				{label: "opus", detail: "Максимальная глубина (внимание: быстро расходует лимит!)", model: "opus"},
				{label: "Дефолт профиля Claude", detail: "Использовать текущую настройку Claude Code без флага --model"},
				{label: "Ввести модель вручную...", custom: true},
			}
		}
		return []modelPreset{
			{label: "sonnet (medium)", detail: "Recommended: strong quality without burning Opus quota", model: "sonnet", effort: "medium"},
			{label: "haiku (low)", detail: "Lowest cost and fastest execution", model: "haiku", effort: "low"},
			{label: "opus", detail: "Maximum depth (warning: high quota/token usage)", model: "opus"},
			{label: "Claude profile default", detail: "Use your current Claude Code default without --model"},
			{label: "Enter custom model ID...", custom: true},
		}

	case enum.AgentAGY:
		if ru {
			return []modelPreset{
				{label: "Экономный effort (low)", detail: "Бережёт лимит текущей модели AGY", effort: "low"},
				{label: "Средний effort (medium)", detail: "Баланс скорости и глубины", effort: "medium"},
				{label: "Дефолт профиля AGY", detail: "Без переопределения --model / --effort"},
				{label: "Ввести --model вручную...", detail: "Например: gemini-4-hydrogen-low", custom: true},
			}
		}
		return []modelPreset{
			{label: "Low effort", detail: "Saves quota on your active AGY model", effort: "low"},
			{label: "Medium effort", detail: "Balanced reasoning depth and quota", effort: "medium"},
			{label: "AGY profile default", detail: "Do not pass --model / --effort"},
			{label: "Enter custom --model...", custom: true},
		}

	case enum.AgentPi:
		if ru {
			return []modelPreset{
				{label: "Дефолт профиля Pi", detail: "Модель по умолчанию из ~/.pi/agent/settings.json"},
				{label: "*flash* / быстрая", detail: "Передать паттерн --model *flash*", model: "*flash*"},
				{label: "*sonnet*", detail: "Передать паттерн --model *sonnet*", model: "*sonnet*"},
				{label: "Ввести provider/model вручную...", custom: true},
			}
		}
		return []modelPreset{
			{label: "Pi profile default", detail: "Use default model from ~/.pi/agent/settings.json"},
			{label: "*flash*", detail: "Pass --model *flash* pattern", model: "*flash*"},
			{label: "*sonnet*", detail: "Pass --model *sonnet* pattern", model: "*sonnet*"},
			{label: "Enter custom provider/model...", custom: true},
		}

	default: // Codex, OpenCode
		if ru {
			return []modelPreset{
				{label: "Дефолт профиля", detail: "Использовать модель, настроенную в CLI по умолчанию"},
				{label: "Ввести --model вручную...", detail: "Указать точный ID модели (например, gpt-5.4-mini или provider/model)", custom: true},
			}
		}
		return []modelPreset{
			{label: "Profile default", detail: "Use the default model configured in your CLI"},
			{label: "Enter custom --model...", detail: "Specify an explicit model ID (e.g. gpt-5.4-mini or provider/model)", custom: true},
		}
	}
}

type OnboardChoice struct {
	Agent     enum.AgentTarget
	PrintOnly bool
}

func SelectOnboardAction(in io.Reader, out io.Writer, lang enum.Lang, availableCLIs []enum.AgentTarget) (OnboardChoice, error) {
	ui := newTermUI(in, out, true)

	title := "Choose which agent CLI to run (or print prompt)"
	hint := "(↑/↓, Enter)"
	printLabel := "Print prompt to terminal (0 tokens)"
	printDetail := "Copy & paste into an already open chat where you control the model"
	if lang == enum.LangRU {
		title = "Выбери агентский CLI (или просто выведи промпт)"
		printLabel = "Только вывести готовый промпт (0 токенов)"
		printDetail = "Скопировать в открытый чат, где ты сам выбираешь модель"
	}

	var choices []Choice
	var mapping []OnboardChoice

	for _, a := range availableCLIs {
		switch a {
		case enum.AgentClaude:
			choices = append(choices, Choice{Label: "Claude Code (claude)", Detail: detailStr(lang, "Interactive session in project root", "Интерактивная сессия в корне проекта")})
			mapping = append(mapping, OnboardChoice{Agent: enum.AgentClaude})
		case enum.AgentCodex:
			choices = append(choices, Choice{Label: "OpenAI Codex (codex)", Detail: detailStr(lang, "Interactive session in project root", "Интерактивная сессия в корне проекта")})
			mapping = append(mapping, OnboardChoice{Agent: enum.AgentCodex})
		case enum.AgentOpenCode:
			choices = append(choices, Choice{Label: "OpenCode (opencode)", Detail: detailStr(lang, "Interactive session in project root", "Интерактивная сессия в корне проекта")})
			mapping = append(mapping, OnboardChoice{Agent: enum.AgentOpenCode})
		case enum.AgentPi:
			choices = append(choices, Choice{Label: "Pi Agent (pi)", Detail: detailStr(lang, "Interactive session in project root", "Интерактивная сессия в корне проекта")})
			mapping = append(mapping, OnboardChoice{Agent: enum.AgentPi})
		case enum.AgentAGY:
			choices = append(choices, Choice{Label: "Antigravity (agy)", Detail: detailStr(lang, "Interactive session in project root", "Интерактивная сессия в корне проекта")})
			mapping = append(mapping, OnboardChoice{Agent: enum.AgentAGY})
		}
	}

	choices = append(choices, Choice{Label: printLabel, Detail: printDetail})
	mapping = append(mapping, OnboardChoice{PrintOnly: true})

	idx, err := ui.selectOne(title, hint, choices, 0)
	if err != nil {
		return OnboardChoice{}, err
	}
	return mapping[idx], nil
}

func selectPermMode(ui *termUI, ru bool) (enum.PermMode, error) {
	title := "Select permission mode"
	items := []Choice{
		{Label: "Scoped auto for docs & kb (recommended)", Detail: "Auto-approves file edits & kb checks; dangerous shell still asks"},
		{Label: "Full auto / YOLO (trusted repos only)", Detail: "Skips all permission prompts (--dangerously-skip-permissions)"},
		{Label: "Ask on every step", Detail: "Standard interactive approval prompts (best for untrusted repos)"},
	}
	if ru {
		title = "Режим разрешений для агента"
		items = []Choice{
			{Label: "Авто для доки и kb (рекомендуется)", Detail: "Правки файлов и вызовы kb без вопросов; опасный шелл под защитой"},
			{Label: "Полные права без вопросов (для своих репо)", Detail: "Отключает все апрувы (--dangerously-skip-permissions)"},
			{Label: "Спрашивать каждый шаг", Detail: "Стандартные подтверждения (для чужих или недоверенных репо)"},
		}
	}
	idx, err := ui.selectOne(title, "(↑/↓, Enter)", items, 0)
	if err != nil {
		return "", err
	}
	switch idx {
	case 1:
		return enum.PermYolo, nil
	case 2:
		return enum.PermPrompt, nil
	default:
		return enum.PermScoped, nil
	}
}

func detailStr(lang enum.Lang, en string, ru string) string {
	if lang == enum.LangRU {
		return ru
	}
	return en
}
