package setup

import (
	"fmt"
	"io"
	"strings"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
)

type GrillTargetChoice struct {
	DomainID string
	Custom   string
}

type GrillPlan struct {
	Agent     enum.AgentTarget
	Perms     enum.PermMode
	Model     string
	Effort    string
	PrintOnly bool
}

type GrillWizardOpts struct {
	Language      enum.Lang
	TargetLabel   string
	AvailableCLIs []enum.AgentTarget
	PresetAgent   enum.AgentTarget
	PresetPerms   enum.PermMode
	PresetModel   string
	PresetEffort  string
	CanonCount    int
	SubCount      int
	EstTokens     int
}

func SelectGrillTarget(in io.Reader, out io.Writer, lang enum.Lang, domains []config.DomainConfig) (GrillTargetChoice, error) {
	ui := newTermUI(in, out, true)
	ru := lang == enum.LangRU

	title := "What do you want to grill / reconcile?"
	customLabel := "Describe in your own words (service, topic, or path)..."
	customDetail := "Agent resolves exact path via project map & runs kb context <path>"
	customPrompt := "Service, topic, or directory (e.g. billing, wallet in partners)"
	if ru {
		title = "Что хочешь уточнить и сверить с кодом (kb grill)?"
		customLabel = "Описать своими словами (сервис, тема или путь)..."
		customDetail = "Агент сам найдёт точную папку по карте и снимет срез через kb context"
		customPrompt = "Сервис, тема или папка (например: биллинг, выплаты, wallet)"
	}

	var choices []Choice
	for _, d := range domains {
		detail := d.Title
		if len(d.Triggers) > 0 {
			detail += " · " + strings.Join(d.Triggers, ", ")
		}
		choices = append(choices, Choice{
			Label:  d.ID,
			Detail: detail,
		})
	}
	choices = append(choices, Choice{
		Label:  customLabel,
		Detail: customDetail,
	})

	idx, err := ui.selectOne(title, "(↑/↓, Enter)", choices, 0)
	if err != nil {
		return GrillTargetChoice{}, err
	}
	if idx < len(domains) {
		return GrillTargetChoice{DomainID: domains[idx].ID}, nil
	}
	val, err := ui.readLine(customPrompt)
	if err != nil {
		return GrillTargetChoice{}, err
	}
	if strings.TrimSpace(val) == "" {
		return GrillTargetChoice{}, kberrors.ErrInvalidArguments
	}
	return GrillTargetChoice{Custom: strings.TrimSpace(val)}, nil
}

func RunGrillWizard(in io.Reader, out io.Writer, opts GrillWizardOpts) (GrillPlan, error) {
	ui := newTermUI(in, out, true)
	ru := opts.Language == enum.LangRU

	if ru {
		_, _ = fmt.Fprintf(out, "\n%s %q · карта: %d спек, %d подпроектов (старт ~%dk токенов; точный срез агент снимет сам через kb context)\n\n",
			ui.bold("Запрос kb grill:"), opts.TargetLabel, opts.CanonCount, opts.SubCount, (opts.EstTokens+999)/1000)
	} else {
		_, _ = fmt.Fprintf(out, "\n%s %q · map: %d specs, %d subprojects (~%dk start tokens; agent pulls exact slice via kb context)\n\n",
			ui.bold("kb grill request:"), opts.TargetLabel, opts.CanonCount, opts.SubCount, (opts.EstTokens+999)/1000)
	}

	var plan GrillPlan

	if opts.PresetAgent != "" {
		plan.Agent = opts.PresetAgent
	} else {
		choice, err := SelectOnboardAction(in, out, opts.Language, opts.AvailableCLIs)
		if err != nil {
			return GrillPlan{}, err
		}
		if choice.PrintOnly {
			plan.PrintOnly = true
			return plan, nil
		}
		plan.Agent = choice.Agent
	}

	if opts.PresetModel != "" || opts.PresetEffort != "" {
		plan.Model = opts.PresetModel
		plan.Effort = opts.PresetEffort
	} else {
		model, effort, err := selectModelForAgent(ui, opts.Language, plan.Agent)
		if err != nil {
			return GrillPlan{}, err
		}
		plan.Model = model
		plan.Effort = effort
	}

	if opts.PresetPerms != "" {
		plan.Perms = opts.PresetPerms
	} else if plan.Agent == enum.AgentPi {
		plan.Perms = enum.PermScoped
	} else {
		perms, perr := selectPermMode(ui, ru)
		if perr != nil {
			return GrillPlan{}, perr
		}
		plan.Perms = perms
	}

	summary := string(plan.Agent)
	if plan.Model != "" {
		summary += " --model " + plan.Model
	}
	if plan.Effort != "" {
		summary += " --effort " + plan.Effort
	}
	confirmTitle := fmt.Sprintf("Start interactive grill (%s) via %s (perms: %s)?", opts.TargetLabel, summary, plan.Perms)
	if ru {
		confirmTitle = fmt.Sprintf("Начать допрос (%s) через %s (права: %s)?", opts.TargetLabel, summary, plan.Perms)
	}
	ok, err := ui.confirm(confirmTitle, true, ru)
	if err != nil {
		return GrillPlan{}, err
	}
	if !ok {
		return GrillPlan{}, kberrors.ErrCanceled
	}

	return plan, nil
}
