package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/mdwitr0/kb/internal/enum"
	kberrors "github.com/mdwitr0/kb/internal/errors"
	"github.com/mdwitr0/kb/internal/setup"
)

func runSetup(args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	yes := fs.Bool("yes", false, "non-interactive setup with defaults")
	yesShort := fs.Bool("y", false, "non-interactive setup with defaults")
	langRaw := fs.String("lang", "", "language for installed skill and rule (en or ru)")
	agentsRaw := fs.String("agents", "", "comma-separated agent targets (claude,codex,opencode,pi,agy,generic)")
	homeOverride := fs.String("home", "", "override home directory")
	binDir := fs.String("bin-dir", "", "directory to install kb binary (default ~/.local/bin)")
	noBin := fs.Bool("no-bin", false, "do not copy kb binary to bin-dir")
	initProj := fs.Bool("init-project", false, "also initialize kb in --dir")
	projDir := fs.String("dir", ".", "project directory when --init-project is used")

	valueFlags := map[string]bool{
		"lang":    true,
		"agents":  true,
		"home":    true,
		"bin-dir": true,
		"dir":     true,
	}
	if err := fs.Parse(reorderFlags(args, valueFlags)); err != nil {
		return 2
	}

	home := strings.TrimSpace(*homeOverride)
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: cannot resolve home directory: %v\n", err)
			return 1
		}
		home = h
	}

	targetBinDir := strings.TrimSpace(*binDir)
	if targetBinDir == "" {
		if envBin := strings.TrimSpace(os.Getenv("KB_BIN_DIR")); envBin != "" {
			targetBinDir = envBin
		} else {
			targetBinDir = filepath.Join(home, ".local", "bin")
		}
	}

	var lang enum.Lang
	if strings.TrimSpace(*langRaw) != "" {
		parsed, ok := enum.ParseLang(*langRaw)
		if !ok {
			_, _ = fmt.Fprintf(stderr, "error: unsupported language %q (use 'en' or 'ru')\n", *langRaw)
			return 2
		}
		lang = parsed
	}

	var agents []enum.AgentTarget
	if strings.TrimSpace(*agentsRaw) != "" {
		if strings.EqualFold(strings.TrimSpace(*agentsRaw), "all") {
			agents = enum.AllAgentTargets()
		} else {
			for _, part := range strings.Split(*agentsRaw, ",") {
				p := strings.TrimSpace(part)
				if p == "" {
					continue
				}
				target, ok := enum.ParseAgentTarget(p)
				if !ok {
					_, _ = fmt.Fprintf(stderr, "error: unknown agent target %q (expected claude, codex, opencode, pi, agy, generic, or all)\n", p)
					return 2
				}
				agents = append(agents, target)
			}
			if len(agents) == 0 {
				_, _ = fmt.Fprintln(stderr, "error: --agents flag cannot be empty")
				return 2
			}
		}
	}

	var exePath string
	if !*noBin {
		resolvedExe, err := os.Executable()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: cannot determine executable path: %v\n", err)
			return 1
		}
		exePath = resolvedExe
	}
	isTTY := isInteractiveStream(stdin) && isInteractiveStream(stdout)

	_, err := setup.RunWizard(stdin, stdout, setup.WizardInput{
		HomeDir:        home,
		BinDir:         targetBinDir,
		SourceBinPath:  exePath,
		ProjectDir:     *projDir,
		PathEnv:        os.Getenv("PATH"),
		PresetLang:     lang,
		PresetAgents:   agents,
		SkipBinary:     *noBin,
		InitProject:    *initProj,
		NonInteractive: *yes || *yesShort || !isTTY,
		InteractiveIO:  isTTY,
	})
	if err != nil {
		if errors.Is(err, kberrors.ErrCanceled) {
			_, _ = fmt.Fprintln(stderr, "setup canceled")
			return 130
		}
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func isInteractiveStream(v any) bool {
	f, ok := v.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}
