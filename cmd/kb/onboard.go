package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/setup"
	"github.com/mdwitr0/kb/internal/workspace"
)

const claudeScopedTools = "Read,Glob,Grep,Write,Edit,Bash(kb *),Bash(ls *),Bash(git status*),Bash(git ls-files*),Bash(git log*),Bash(git diff*),Bash(git show*)"

func runOnboard(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("onboard", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	promptOnly := fs.Bool("prompt", false, "print tailored onboarding prompt to stdout without launching an agent")
	modeRaw := fs.String("mode", "", "analysis depth: 'docs' (default, low token cost) or 'deep' (cross-checks source code)")
	permsRaw := fs.String("permissions", "", "permission mode: 'scoped' (default), 'yolo', or 'prompt'")
	yolo := fs.Bool("yolo", false, "shortcut for --permissions yolo (skip all agent permission prompts)")
	agentRaw := fs.String("agent", "", "agent CLI to launch (claude, codex, opencode, pi, or agy)")
	modelRaw := fs.String("model", "", "explicit model ID/pattern passed to the agent CLI")
	effortRaw := fs.String("effort", "", "reasoning effort passed to claude/agy (low, medium, high)")
	nonInteractive := fs.Bool("non-interactive", false, "run selected agent in single-shot print/exec mode instead of interactive TUI")

	valueFlags := map[string]bool{
		"dir":         true,
		"mode":        true,
		"permissions": true,
		"agent":       true,
		"model":       true,
		"effort":      true,
	}
	if err := fs.Parse(reorderFlags(args, valueFlags)); err != nil {
		return 2
	}

	var presetMode enum.OnboardMode
	if strings.TrimSpace(*modeRaw) != "" {
		parsedMode, ok := enum.ParseOnboardMode(*modeRaw)
		if !ok {
			_, _ = fmt.Fprintf(stderr, "error: invalid --mode %q (expected 'docs' or 'deep')\n", *modeRaw)
			return 2
		}
		presetMode = parsedMode
	}

	var presetPerms enum.PermMode
	if *yolo && strings.TrimSpace(*permsRaw) != "" {
		_, _ = fmt.Fprintln(stderr, "error: --yolo and --permissions cannot be used together")
		return 2
	}
	if *yolo {
		presetPerms = enum.PermYolo
	} else if strings.TrimSpace(*permsRaw) != "" {
		parsedPerms, ok := enum.ParsePermMode(*permsRaw)
		if !ok {
			_, _ = fmt.Fprintf(stderr, "error: invalid --permissions %q (expected 'scoped', 'yolo', or 'prompt')\n", *permsRaw)
			return 2
		}
		presetPerms = parsedPerms
	}

	var presetAgent enum.AgentTarget
	if strings.TrimSpace(*agentRaw) != "" {
		parsedAgent, ok := enum.ParseAgentTarget(*agentRaw)
		if !ok || parsedAgent == enum.AgentGeneric {
			_, _ = fmt.Fprintf(stderr, "error: unsupported --agent %q (expected claude, codex, opencode, pi, or agy)\n", *agentRaw)
			return 2
		}
		presetAgent = parsedAgent
	}

	rootDir, cfg, err := resolveProject(*dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v (run 'kb init' in the project root first)\n", err)
		return 1
	}

	audit, err := workspace.InspectForOnboarding(ctx, rootDir, cfg)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *nonInteractive && presetAgent == "" {
		_, _ = fmt.Fprintln(stderr, "error: --non-interactive requires --agent <claude|codex|opencode|pi|agy> (or use --prompt)")
		return 2
	}

	if *promptOnly {
		effectiveMode := presetMode
		if effectiveMode == "" {
			effectiveMode = enum.OnboardDocs
		}
		_, _ = io.WriteString(stdout, workspace.RenderOnboardPrompt(cfg, audit, effectiveMode, time.Now()))
		return 0
	}

	isTTY := isInteractiveStream(stdin) && isInteractiveStream(stdout)
	if !isTTY && presetAgent == "" {
		effectiveMode := presetMode
		if effectiveMode == "" {
			effectiveMode = enum.OnboardDocs
		}
		_, _ = io.WriteString(stdout, workspace.RenderOnboardPrompt(cfg, audit, effectiveMode, time.Now()))
		return 0
	}

	var plan setup.OnboardPlan
	if isTTY && !*nonInteractive {
		wPlan, wErr := setup.RunOnboardWizard(stdin, stdout, setup.OnboardWizardOpts{
			Language:      cfg.Language,
			AvailableCLIs: detectInstalledAgentCLIs(),
			PresetAgent:   presetAgent,
			PresetMode:    presetMode,
			PresetPerms:   presetPerms,
			PresetModel:   strings.TrimSpace(*modelRaw),
			PresetEffort:  strings.TrimSpace(*effortRaw),
			DocCount:      len(audit.LivingDocs),
			SubCount:      len(audit.Subprojects),
			TotalBytes:    audit.TotalDocBytes(),
			EstTokens:     audit.EstimatedReadTokens(),
		})
		if wErr != nil {
			if errors.Is(wErr, kberrors.ErrCanceled) {
				_, _ = fmt.Fprintln(stderr, "onboarding canceled")
				return 130
			}
			_, _ = fmt.Fprintf(stderr, "error: %v\n", wErr)
			return 1
		}
		plan = wPlan
	} else {
		effMode := presetMode
		if effMode == "" {
			effMode = enum.OnboardDocs
		}
		effPerms := presetPerms
		if effPerms == "" {
			effPerms = enum.PermScoped
		}
		plan = setup.OnboardPlan{
			Agent:  presetAgent,
			Mode:   effMode,
			Perms:  effPerms,
			Model:  strings.TrimSpace(*modelRaw),
			Effort: strings.TrimSpace(*effortRaw),
		}
	}

	prompt := workspace.RenderOnboardPrompt(cfg, audit, plan.Mode, time.Now())
	if plan.PrintOnly {
		_, _ = fmt.Fprintln(stdout)
		_, _ = io.WriteString(stdout, prompt)
		return 0
	}

	binName, cmdArgs, err := buildAgentCommand(plan.Agent, prompt, plan.Model, plan.Effort, plan.Perms, *nonInteractive)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if _, lookErr := exec.LookPath(binName); lookErr != nil {
		_, _ = fmt.Fprintf(stderr, "error: CLI %q not found in PATH (use 'kb onboard --prompt' to print the prompt instead)\n", binName)
		return 1
	}

	cmd := exec.CommandContext(ctx, binName, cmdArgs...)
	cmd.Dir = rootDir
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if runErr := cmd.Run(); runErr != nil {
		_, _ = fmt.Fprintf(stderr, "error: %s exited with error: %v\n", binName, runErr)
		return 1
	}

	_, _ = fmt.Fprintln(stdout)
	return runStatus(ctx, []string{"--dir", rootDir}, stdout, stderr)
}

func detectInstalledAgentCLIs() []enum.AgentTarget {
	var out []enum.AgentTarget
	for _, item := range []struct {
		bin    string
		target enum.AgentTarget
	}{
		{"claude", enum.AgentClaude},
		{"codex", enum.AgentCodex},
		{"opencode", enum.AgentOpenCode},
		{"pi", enum.AgentPi},
		{"agy", enum.AgentAGY},
	} {
		if _, err := exec.LookPath(item.bin); err == nil {
			out = append(out, item.target)
		}
	}
	return out
}

func buildAgentCommand(agent enum.AgentTarget, prompt string, model string, effort string, perms enum.PermMode, nonInteractive bool) (string, []string, error) {
	var args []string
	switch agent {
	case enum.AgentClaude:
		if model != "" {
			args = append(args, "--model", model)
		}
		if effort != "" {
			args = append(args, "--effort", effort)
		}
		switch perms {
		case enum.PermScoped:
			args = append(args, "--permission-mode", "acceptEdits", "--allowedTools", claudeScopedTools)
		case enum.PermYolo:
			args = append(args, "--dangerously-skip-permissions")
		}
		if nonInteractive {
			args = append(args, "-p", prompt)
		} else {
			args = append(args, prompt)
		}
		return "claude", args, nil

	case enum.AgentCodex:
		if nonInteractive {
			args = append(args, "exec")
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		switch perms {
		case enum.PermScoped:
			args = append(args, "-s", "workspace-write", "--approve-for-me")
		case enum.PermYolo:
			args = append(args, "--dangerously-bypass-approvals-and-sandbox")
		}
		args = append(args, prompt)
		return "codex", args, nil

	case enum.AgentOpenCode:
		if nonInteractive {
			args = append(args, "run")
			if model != "" {
				args = append(args, "--model", model)
			}
			args = append(args, prompt)
			return "opencode", args, nil
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		if perms == enum.PermScoped || perms == enum.PermYolo {
			args = append(args, "--auto")
		}
		args = append(args, "--prompt", prompt)
		return "opencode", args, nil

	case enum.AgentPi:
		if model != "" {
			args = append(args, "--model", model)
		}
		if nonInteractive {
			args = append(args, "-p", prompt)
		} else {
			args = append(args, prompt)
		}
		return "pi", args, nil

	case enum.AgentAGY:
		if model != "" {
			args = append(args, "--model", model)
		}
		if effort != "" {
			args = append(args, "--effort", effort)
		}
		switch perms {
		case enum.PermScoped:
			args = append(args, "--mode", "accept-edits")
		case enum.PermYolo:
			args = append(args, "--dangerously-skip-permissions")
		}
		if nonInteractive {
			args = append(args, "-p", prompt)
		} else {
			args = append(args, "-i", prompt)
		}
		return "agy", args, nil

	default:
		return "", nil, kberrors.ErrInvalidArguments
	}
}
