package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/setup"
	"github.com/mdwitr0/kb/internal/workspace"
)

type multiStringFlag []string

func (m *multiStringFlag) String() string {
	return strings.Join(*m, ",")
}

func (m *multiStringFlag) Set(val string) error {
	*m = append(*m, val)
	return nil
}

func runGrill(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("grill", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	domRaw := fs.String("domain", "", "domain ID in kb.yaml")
	var paths multiStringFlag
	fs.Var(&paths, "path", "focus subdirectory or file path (repeatable or comma-separated)")
	promptOnly := fs.Bool("prompt", false, "print diff-driven grill prompt to stdout without launching an agent")
	permsRaw := fs.String("permissions", "", "permission mode: 'scoped' (default), 'yolo', or 'prompt'")
	yolo := fs.Bool("yolo", false, "shortcut for --permissions yolo")
	agentRaw := fs.String("agent", "", "agent CLI to launch (claude, codex, opencode, pi, or agy)")
	modelRaw := fs.String("model", "", "explicit model ID/pattern passed to the agent CLI")
	effortRaw := fs.String("effort", "", "reasoning effort passed to claude/agy (low, medium, high)")

	valueFlags := map[string]bool{
		"dir":         true,
		"domain":      true,
		"path":        true,
		"permissions": true,
		"agent":       true,
		"model":       true,
		"effort":      true,
	}
	if err := fs.Parse(reorderFlags(args, valueFlags)); err != nil {
		return 2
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

	startDir := *dir
	if startDir == "" || startDir == "." {
		if wd, werr := os.Getwd(); werr == nil {
			startDir = wd
		}
	}
	if absStart, aerr := filepath.Abs(startDir); aerr == nil {
		startDir = absStart
	}

	rootDir, cfg, err := resolveProject(startDir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v (run 'kb init' in the project root first)\n", err)
		return 1
	}

	target := strings.TrimSpace(strings.Join(fs.Args(), " "))
	domID := strings.TrimSpace(*domRaw)
	isTTY := isInteractiveStream(stdin) && isInteractiveStream(stdout)

	// If interactive at root and no target/domain/path was passed, let the user pick from kb.yaml domains or enter custom
	if isTTY && !*promptOnly && target == "" && domID == "" && len(paths) == 0 && startDir == rootDir {
		picked, perr := setup.SelectGrillTarget(stdin, stdout, cfg.Language, cfg.Domains)
		if perr != nil {
			if errors.Is(perr, kberrors.ErrCanceled) {
				_, _ = fmt.Fprintln(stderr, "grill canceled")
				return 130
			}
			_, _ = fmt.Fprintf(stderr, "error: %v\n", perr)
			return 1
		}
		if picked.DomainID != "" {
			domID = picked.DomainID
			target = picked.DomainID
		} else {
			target = picked.Custom
		}
	}

	audit, err := workspace.InspectForGrill(ctx, rootDir, cfg, workspace.GrillOptions{
		StartDir: startDir,
		Target:   target,
		DomainID: domID,
		Paths:    paths,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *promptOnly || (!isTTY && presetAgent == "") {
		_, _ = io.WriteString(stdout, workspace.RenderGrillPrompt(cfg, audit, time.Now()))
		return 0
	}

	var plan setup.GrillPlan
	if isTTY {
		wPlan, wErr := setup.RunGrillWizard(stdin, stdout, setup.GrillWizardOpts{
			Language:      cfg.Language,
			TargetLabel:   audit.TargetLabel,
			AvailableCLIs: detectInstalledAgentCLIs(),
			PresetAgent:   presetAgent,
			PresetPerms:   presetPerms,
			PresetModel:   strings.TrimSpace(*modelRaw),
			PresetEffort:  strings.TrimSpace(*effortRaw),
			CanonCount:    len(audit.CanonDocs),
			CodeCount:     len(audit.CodeFiles),
			DriftCount:    len(audit.DriftFindings),
			CodeBytes:     audit.CodeBytes,
			EstTokens:     audit.EstimatedReadTokens(),
		})
		if wErr != nil {
			if errors.Is(wErr, kberrors.ErrCanceled) {
				_, _ = fmt.Fprintln(stderr, "grill canceled")
				return 130
			}
			_, _ = fmt.Fprintf(stderr, "error: %v\n", wErr)
			return 1
		}
		plan = wPlan
	} else {
		effPerms := presetPerms
		if effPerms == "" {
			effPerms = enum.PermScoped
		}
		plan = setup.GrillPlan{
			Agent:  presetAgent,
			Perms:  effPerms,
			Model:  strings.TrimSpace(*modelRaw),
			Effort: strings.TrimSpace(*effortRaw),
		}
	}

	prompt := workspace.RenderGrillPrompt(cfg, audit, time.Now())
	if plan.PrintOnly {
		_, _ = fmt.Fprintln(stdout)
		_, _ = io.WriteString(stdout, prompt)
		return 0
	}

	binName, cmdArgs, err := buildAgentCommand(plan.Agent, prompt, plan.Model, plan.Effort, plan.Perms, false)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if _, lookErr := exec.LookPath(binName); lookErr != nil {
		_, _ = fmt.Fprintf(stderr, "error: CLI %q not found in PATH (use 'kb grill --prompt %s' instead)\n", binName, audit.TargetLabel)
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
