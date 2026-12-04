package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/mdwitr0/kb/internal/enum"
	"github.com/mdwitr0/kb/internal/workspace"
)

func runNote(args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("note", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	dom := fs.String("domain", "", "domain id")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true, "domain": true})); err != nil {
		return 2
	}
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" {
		_, _ = fmt.Fprintln(stderr, "usage: kb note [--domain <id>] <fact text>")
		return 2
	}
	rootDir, cfg, err := resolveProject(*dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	inboxPath, err := workspace.AppendNote(rootDir, cfg, *dom, text, time.Now())
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "recorded in %s\n", inboxPath)
	return 0
}

func runChange(args []string, stdout io.Writer, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: kb change <new|sync> ...")
		return 2
	}
	action := args[0]
	rest := args[1:]

	switch action {
	case "new":
		fs := flag.NewFlagSet("change new", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dir := fs.String("dir", ".", "working directory inside project")
		dom := fs.String("domain", "", "target domain id (required)")
		title := fs.String("title", "", "change title")
		if err := fs.Parse(reorderFlags(rest, map[string]bool{"dir": true, "domain": true, "title": true})); err != nil {
			return 2
		}
		if len(fs.Args()) != 1 || *dom == "" {
			_, _ = fmt.Fprintln(stderr, "usage: kb change new <slug> --domain <id> [--title <title>]")
			return 2
		}
		rootDir, cfg, err := resolveProject(*dir)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		deltaPath, err := workspace.CreateChange(rootDir, cfg, fs.Args()[0], *dom, *title, time.Now())
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "created delta spec %s\n", deltaPath)
		return 0

	case "sync", "archive":
		fs := flag.NewFlagSet("change sync", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dir := fs.String("dir", ".", "working directory inside project")
		if err := fs.Parse(reorderFlags(rest, map[string]bool{"dir": true})); err != nil {
			return 2
		}
		if len(fs.Args()) != 1 {
			_, _ = fmt.Fprintln(stderr, "usage: kb change sync <slug>")
			return 2
		}
		rootDir, cfg, err := resolveProject(*dir)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		archivedTo, err := workspace.ArchiveChange(rootDir, cfg, fs.Args()[0], time.Now())
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "archived change to %s and updated index\n", archivedTo)
		return 0

	default:
		_, _ = fmt.Fprintf(stderr, "unknown change action %q (expected new or sync)\n", action)
		return 2
	}
}

func runStatus(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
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
	rep := workspace.Check(ctx, rootDir, cfg)
	covered, uncovered := 0, 0
	for _, s := range rep.Subprojects {
		if s.Ignored {
			continue
		}
		if s.Covered {
			covered++
		} else {
			uncovered++
		}
	}
	_, _ = fmt.Fprintf(stdout, "project: %s (%s)\n", cfg.Project, rootDir)
	_, _ = fmt.Fprintf(stdout, "domains: %d | canon docs: %d | subprojects: %d covered, %d uncovered | errors: %d | suspect: %d | warnings: %d\n",
		len(cfg.Domains),
		rep.DocsCount,
		covered,
		uncovered,
		rep.CountBySeverity(enum.SeverityError),
		rep.CountBySeverity(enum.SeveritySuspect),
		rep.CountBySeverity(enum.SeverityWarn),
	)
	return 0
}

func runSubprojects(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("subprojects", flag.ContinueOnError)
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
	docs, scanFindings := workspace.ScanCanon(rootDir, cfg)
	subs, subFindings := workspace.DiscoverSubprojects(ctx, rootDir, cfg, docs)
	hasErr := false
	for _, f := range append(scanFindings, subFindings...) {
		if f.Severity == enum.SeverityError {
			_, _ = fmt.Fprintln(stderr, f.Format())
			hasErr = true
		}
	}
	if len(subs) == 0 {
		_, _ = fmt.Fprintln(stdout, "no nested git subprojects found")
		if hasErr {
			return 1
		}
		return 0
	}
	for _, s := range subs {
		state := "UNCOVERED"
		if s.Ignored {
			state = "IGNORED"
		} else if s.Covered {
			state = "COVERED"
		}
		if len(s.LocalDocs) > 0 {
			_, _ = fmt.Fprintf(stdout, "%-9s %s (local docs: %s)\n", state, s.RelPath, strings.Join(s.LocalDocs, ", "))
		} else {
			_, _ = fmt.Fprintf(stdout, "%-9s %s\n", state, s.RelPath)
		}
	}
	if hasErr {
		return 1
	}
	return 0
}

func runStamp(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("stamp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	all := fs.Bool("all", false, "stamp all active specs and runbooks inside kb/")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true})); err != nil {
		return 2
	}
	if !*all && len(fs.Args()) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: kb stamp [--all] [domain-or-spec-path...]")
		return 2
	}
	rootDir, cfg, err := resolveProject(*dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	updated, err := workspace.StampSpecs(ctx, rootDir, cfg, fs.Args(), *all, time.Now())
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	for _, rel := range updated {
		_, _ = fmt.Fprintf(stdout, "stamped %s\n", rel)
	}
	return 0
}

func runContext(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("context", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "working directory inside project")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true})); err != nil {
		return 2
	}
	startDir := *dir
	if startDir == "" || startDir == "." {
		if wd, werr := os.Getwd(); werr == nil {
			startDir = wd
		}
	}
	rootDir, cfg, err := resolveProject(startDir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	rep, err := workspace.InspectPathContext(ctx, rootDir, cfg, workspace.ContextOptions{
		StartDir: startDir,
		Paths:    fs.Args(),
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	_, _ = io.WriteString(stdout, workspace.FormatPathContext(rep, cfg.Language == enum.LangRU))
	return 0
}

func formatNoMatchHint(query string, canonLang enum.Lang, includeArchive bool) string {
	if includeArchive {
		return fmt.Sprintf("no matches for %q", query)
	}
	hasCyr := false
	hasLat := false
	for _, r := range query {
		if unicode.In(r, unicode.Cyrillic) {
			hasCyr = true
		} else if unicode.In(r, unicode.Latin) {
			hasLat = true
		}
	}
	if canonLang == enum.LangEN && hasCyr {
		return fmt.Sprintf("no matches in active canon for %q (canon language in kb.yaml is 'en' — retry 'kb find' with English keywords, or read kb/INDEX.md)", query)
	}
	if canonLang == enum.LangRU && hasLat && !hasCyr {
		return fmt.Sprintf("no matches in active canon for %q (canon language in kb.yaml is 'ru' — retry 'kb find' with Russian keywords, or read kb/INDEX.md)", query)
	}
	return fmt.Sprintf("no matches in active canon for %q (read kb/INDEX.md to browse domains)", query)
}
