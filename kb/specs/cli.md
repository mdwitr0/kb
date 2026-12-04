---
title: "CLI Commands & Configuration"
domain: "cli"
kind: spec
status: active
description: "Entrypoint, subcommand dispatch, flag parsing, exit codes, kb.yaml schema, defaults, and ancestor root resolution."
triggers: ["cli", "commands", "flags", "kb.yaml", "config", "FindRoot", "exit-code"]
anchors:
  - "cmd/kb/main.go"
  - "cmd/kb/cli.go#RunWithStdin"
  - "cmd/kb/grill.go#runGrill"
  - "cmd/kb/commands.go#runContext"
  - "cmd/kb/commands.go#runStamp"
  - "cmd/kb/commands.go#runNote"
  - "internal/config/config.go#FindRoot"
  - "internal/config/config.go#Load"
  - "internal/errors/errors.go"
verified_at: 2026-12-04
verified_commit: "6698ea96591b"
---

# CLI Commands & Configuration

## Entrypoint & Subcommand Dispatch

- Binary entrypoint `cmd/kb/main.go` delegates to `RunWithStdin(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)` and exits with its return code.
- Supported subcommands and aliases:
  - `help`, `-h`, `--help` (also empty args) — prints usage and returns `0`.
  - `version`, `-v`, `--version` — prints `kb <version>` (default `"0.4.0"`, overridable via `-ldflags "-X main.version=..."`) and returns `0`.
  - `setup`, `install` — interactive TUI or headless installer (`--yes`/`-y`, `--lang`, `--agents`, `--home`, `--bin-dir`, `--no-bin`, `--init-project`, `--dir`).
  - `onboard` — project inventory, token estimate, and agent launcher or prompt generator (`--dir`, `--prompt`, `--mode`, `--permissions`, `--yolo`, `--agent`, `--model`, `--effort`, `--non-interactive`).
  - `grill`, `clarify`, `interview` — diff-driven interactive domain/service reconciliation (`--dir`, `--domain`, `--path`, `--prompt`, `--permissions`, `--yolo`, `--agent`, `--model`, `--effort`, `[request]`).
  - `context`, `ctx` — deterministic path-scoped context (`--dir`, `<path...>`): governing `kb/` specs, SHA-anchored `code-drift` git commits, unmerged `kb/inbox.md` notes, open `changes/` deltas, and local `.md` docs.
  - `stamp` — update `verified_at` and lock `verified_commit` HEAD SHA cursors (`--dir`, `--all` or `<domain-or-spec...>`), then rebuild `kb/INDEX.md`.
  - `init` — idempotent workspace skeleton creation (`--dir`, `--name`, `--lang`, `--no-mirrors`, `--hook`).
  - `index` — rebuild `kb/INDEX.md` from active canon frontmatter (`--dir`).
  - `check` — validate budgets, mirrors, anchors, git drift, subprojects, stray reports, and index freshness (`--dir`, `--strict`, `--quiet`).
  - `find`, `search` — section search across active canon (`--dir`, `--domain`, `--archive`, `--limit`, default limit `8`).
  - `note` — concurrency-safe append to `kb/inbox.md` (`--dir`, `--domain`).
  - `change new` — scaffold `changes/<slug>/delta.md` (`--dir`, `--domain` required, `--title`).
  - `change sync`, `change archive` — verify target spec `verified_at`, auto-stamp `verified_commit`, archive delta to `archive/features/`, and rebuild index (`--dir`).
  - `subprojects` — audit nested `.git` subproject coverage (`--dir`).
  - `status` — one-screen summary of domains, canon docs, subproject coverage, errors, suspect, and warnings (`--dir`).

## Flag Parsing & Exit Codes

- `reorderFlags` allows flags to appear before or after positional arguments while preserving `--` as end-of-flags.
- Exit codes:
  - `0` — success (including `kb find` with zero matches).
  - `1` — runtime/validation error (missing `kb.yaml`, `kb check` failure, I/O or git error).
  - `2` — CLI usage/argument error (unknown subcommand, invalid flag value, missing required args).
  - `130` — interactive TUI canceled by user (`ErrCanceled`: `Esc`, `Q`/`Й`, `Ctrl+C`, `Ctrl+D`).

## Workspace Root Resolution (`config.FindRoot`)

- `config.FindRoot(startDir)` resolves `startDir` to an absolute path and walks upward until it finds a regular file named `kb.yaml`.
- Walking intentionally crosses nested `.git` boundaries so running `kb find` or `kb check` inside any nested subproject resolves the umbrella root `kb.yaml`.
- Returns `ErrConfigNotFound` when reaching filesystem root without finding `kb.yaml`.

## Configuration Schema (`kb.yaml`)

- Loaded with `yaml.Decoder` and `KnownFields(true)` — unknown keys fail with `ErrInvalidConfig`.
- Written atomically via temp file + `0o644` chmod + `os.Rename` (`config.Save`).
- Defaults applied on `DefaultForLang` / `Load`:
  - `language`: `en` (`en` or `ru`).
  - `kb_dir`: `kb`, `archive_dir`: `archive`, `changes_dir`: `changes`, `glossary_file`: `glossary.md`.
  - `root_instruction`: `master: CLAUDE.md`, `mirrors: [AGENTS.md, GEMINI.md]`, `max_bytes: 20480`.
  - `budgets`: `index_max_bytes: 12288`, `doc_max_bytes: 24576`, `inbox_max_lines: 50`.
  - `report_scan_dirs`: `[".", "docs"]`.
- Validation invariants (`Config.Validate`):
  - `project` non-empty, `language` in `{en, ru}`, at least one domain declared.
  - Domain IDs must be unique and match `^[a-z0-9][a-z0-9-]{0,62}$`, with non-empty `title`.
  - All relative paths (`kb_dir`, `archive_dir`, `changes_dir`, `glossary_file`, `root_instruction.*`, `extra_canon[].glob`, `ignore_subprojects[]`) must be safe relative paths (`isSafeRelPath`: non-empty, non-absolute, no `..` traversal).
  - `extra_canon[].glob` rejects `**`, must be a valid `filepath.Match` pattern, and `kind` must be one of `spec`, `decision`, `runbook`, `reference`.
