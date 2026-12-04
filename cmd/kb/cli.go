package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mdwitr0/kb/internal/config"
	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/workspace"
)

var version = "0.4.0"

func Run(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) int {
	return RunWithStdin(ctx, args, strings.NewReader(""), stdout, stderr)
}

func RunWithStdin(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	case "version", "-v", "--version":
		_, _ = fmt.Fprintf(stdout, "kb %s\n", version)
		return 0
	case "setup", "install":
		return runSetup(rest, stdin, stdout, stderr)
	case "onboard":
		return runOnboard(ctx, rest, stdin, stdout, stderr)
	case "grill", "clarify", "interview":
		return runGrill(ctx, rest, stdin, stdout, stderr)
	case "context", "ctx":
		return runContext(ctx, rest, stdout, stderr)
	case "stamp":
		return runStamp(ctx, rest, stdout, stderr)
	case "init":
		return runInit(rest, stdout, stderr)
	case "index":
		return runIndex(rest, stdout, stderr)
	case "check":
		return runCheck(ctx, rest, stdout, stderr)
	case "find", "search":
		return runFind(rest, stdout, stderr)
	case "note":
		return runNote(rest, stdout, stderr)
	case "change":
		return runChange(rest, stdout, stderr)
	case "status":
		return runStatus(ctx, rest, stdout, stderr)
	case "subprojects":
		return runSubprojects(ctx, rest, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown subcommand %q\n\n", sub)
		printUsage(stderr)
		return 2
	}
}

func runInit(args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "target project directory")
	name := fs.String("name", "", "project name")
	langRaw := fs.String("lang", "", "language for templates and index (en or ru)")
	noMirrors := fs.Bool("no-mirrors", false, "do not create AGENTS.md/GEMINI.md symlinks")
	hook := fs.Bool("hook", false, "install git pre-commit hook")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true, "name": true, "lang": true})); err != nil {
		return 2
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

	res, err := workspace.Init(*dir, workspace.InitOptions{
		ProjectName: *name,
		Language:    lang,
		SyncMirrors: !*noMirrors,
		InstallHook: *hook,
		Now:         time.Now(),
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "kb initialized: index=%s config_created=%t hook=%t\n", res.IndexPath, res.ConfigCreated, res.HookInstalled)
	if res.BackupDir != "" {
		_, _ = fmt.Fprintf(stdout, "backed up previous mirror files to %s\n", res.BackupDir)
	}
	if res.SubprojectsCount > 0 {
		_, _ = fmt.Fprintf(stdout, "nested subprojects discovered: %d (run 'kb subprojects' to aggregate them into root kb/specs/)\n", res.SubprojectsCount)
	}
	if res.Language == enum.LangRU {
		_, _ = fmt.Fprintln(stdout, "next: запусти 'kb onboard' (или отправь агенту 'Выполни kb onboard --prompt и заполни kb') для глубокого переноса текущей документации в kb/")
	} else {
		_, _ = fmt.Fprintln(stdout, "next: run 'kb onboard' (or ask your agent to 'Run kb onboard --prompt and populate kb') to analyze existing docs & code")
	}
	return 0
}

func runIndex(args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("index", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true})); err != nil {
		return 2
	}

	rootDir, cfg, err := resolveProject(*dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	docs, findings := workspace.ScanCanon(rootDir, cfg)
	hasErr := false
	for _, f := range findings {
		if f.Severity == enum.SeverityError {
			_, _ = fmt.Fprintln(stderr, f.Format())
			hasErr = true
		}
	}
	if hasErr {
		return 1
	}
	indexPath, err := workspace.WriteIndex(rootDir, cfg, docs)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "updated %s (%d active/canon docs)\n", indexPath, len(docs))
	return 0
}

func runCheck(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	strict := fs.Bool("strict", false, "treat suspect and warn findings as non-zero exit")
	quiet := fs.Bool("quiet", false, "only print findings on failure")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true})); err != nil {
		return 2
	}

	rootDir, cfg, err := resolveProject(*dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	rep := workspace.Check(ctx, rootDir, cfg)
	failed := rep.HasErrors(*strict)
	if !*quiet || failed {
		for _, f := range rep.Findings {
			_, _ = fmt.Fprintln(stdout, f.Format())
		}
	}
	if failed {
		_, _ = fmt.Fprintf(stderr, "FAIL kb check: %d error(s), %d suspect, %d warn across %d docs\n",
			rep.CountBySeverity(enum.SeverityError),
			rep.CountBySeverity(enum.SeveritySuspect),
			rep.CountBySeverity(enum.SeverityWarn),
			rep.DocsCount,
		)
		return 1
	}
	if !*quiet {
		_, _ = fmt.Fprintf(stdout, "OK kb check (%s): %d docs, 0 errors, %d suspect, %d warn\n",
			cfg.Project,
			rep.DocsCount,
			rep.CountBySeverity(enum.SeveritySuspect),
			rep.CountBySeverity(enum.SeverityWarn),
		)
	}
	return 0
}

func runFind(args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("find", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	dom := fs.String("domain", "", "filter by domain id")
	arch := fs.Bool("archive", false, "include archive/ documents in search")
	limit := fs.Int("limit", workspace.DefaultSearchLimit, "maximum matches to return")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true, "domain": true, "limit": true})); err != nil {
		return 2
	}

	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		_, _ = fmt.Fprintln(stderr, "usage: kb find [--domain <id>] [--archive] [--limit <n>] <query>")
		return 2
	}

	rootDir, cfg, err := resolveProject(*dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	matches, findings := workspace.Search(rootDir, cfg, workspace.SearchOptions{
		Query:          query,
		Domain:         *dom,
		IncludeArchive: *arch,
		Limit:          *limit,
	})
	for _, f := range findings {
		_, _ = fmt.Fprintln(stderr, f.Format())
	}
	if len(matches) == 0 {
		_, _ = fmt.Fprintln(stdout, formatNoMatchHint(query, cfg.Language, *arch))
		return 0
	}
	for _, m := range matches {
		_, _ = fmt.Fprintf(stdout, "[%.2f] %s:%d-%d (%s/%s) — %s > %s\n",
			m.Score, m.RelPath, m.StartLine, m.EndLine, m.Domain, m.Kind, m.Title, m.Heading)
		if m.Snippet != "" {
			_, _ = fmt.Fprintf(stdout, "       %s\n", m.Snippet)
		}
	}
	return 0
}

func resolveProject(startDir string) (string, config.Config, error) {
	target := startDir
	if target == "" || target == "." {
		wd, err := os.Getwd()
		if err == nil {
			target = wd
		}
	}
	rootDir, err := config.FindRoot(target)
	if err != nil {
		return "", config.Config{}, err
	}
	cfg, err := config.Load(rootDir)
	if err != nil {
		return "", config.Config{}, err
	}
	return rootDir, cfg, nil
}

func reorderFlags(args []string, valueFlags map[string]bool) []string {
	var flagsPart []string
	var posPart []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posPart = append(posPart, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flagsPart = append(flagsPart, a)
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") && valueFlags[name] && i+1 < len(args) {
				i++
				flagsPart = append(flagsPart, args[i])
			}
			continue
		}
		posPart = append(posPart, a)
	}
	if len(posPart) > 0 {
		flagsPart = append(flagsPart, "--")
		flagsPart = append(flagsPart, posPart...)
	}
	return flagsPart
}

func printUsage(w io.Writer) {
	_, _ = io.WriteString(w, `kb — fast, drift-aware project knowledge base

Usage:
  kb setup [--yes] [--lang en|ru] [--agents list]      Interactive TUI installer for agent skills & rules
  kb init [--lang en|ru] [--name <proj>] [--hook]      Initialize kb skeleton in a project
  kb onboard [--mode docs|deep] [--yolo] [--prompt]    Analyze existing project docs & code and populate kb/
  kb grill [--domain <id>] [--path <dir>] [request]    Diff-driven interview to reconcile specs, code & intent
  kb context <path...>                                 Exact governing specs, git drift & notes for path(s)
  kb stamp [--all] [domain-or-spec...]                 Stamp verified_at & verified_commit SHA cursor on spec(s)
  kb index                                             Rebuild kb/INDEX.md from canon headers
  kb check [--strict] [--quiet]                        Verify budgets, mirrors, code anchors, and drift
  kb find [--domain <id>] [--archive] <query>          Search active canon (or archive with --archive)
  kb note [--domain <id>] <fact>                       Append a quick observation to kb/inbox.md
  kb change new <slug> --domain <id> [--title <text>]  Create a delta spec (ADDED/MODIFIED/REMOVED)
  kb change sync <slug>                                Verify spec update and archive completed delta
  kb subprojects                                       Audit nested git subprojects coverage in root kb/
  kb status                                            Print project memory summary
  kb version                                           Print kb CLI version
`)
}
