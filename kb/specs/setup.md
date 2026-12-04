---
title: "Installer, Agent Targets & TUI"
domain: "setup"
kind: spec
status: active
description: "Binary installation, embedded bilingual skills/rules/commands, per-agent installation paths, marked rule-block upsert, and layout-independent raw terminal TUI."
triggers: ["setup", "install", "agents", "skills", "rules", "i18n", "tui", "keys", "embed"]
anchors:
  - "install.sh"
  - "cmd/kb/setup.go#runSetup"
  - "internal/setup/install.go#Install"
  - "internal/setup/install.go#DetectAgents"
  - "internal/setup/wizard.go#RunWizard"
  - "internal/setup/keys.go#readKey"
  - "internal/setup/tui.go#termUI"
  - "internal/i18n/assets.go#SkillMarkdown"
  - "internal/i18n/labels.go#For"
  - "skills/kb/SKILL.md"
  - "rules/kb.md"
verified_at: 2026-12-04
verified_commit: "288b19c884e8"
---

# Installer, Agent Targets & TUI

## Installation Flow (`install.sh` & `kb setup`)

- `install.sh` builds `./cmd/kb` from source when executed inside a local checkout with Go installed; otherwise (e.g. `curl ... | bash`) it resolves the latest GitHub Release tag via HTTP redirect, downloads and verifies the SHA-256 archive (`linux`/`darwin`/`windows`), falls back to `go install` on unsupported platforms, and runs `kb setup "$@"` (reconnecting `/dev/tty` when interactive).
- `kb setup` (`cmd/kb/setup.go`) supports interactive TUI or headless mode (`--yes`/`-y`, or automatically when stdin/stdout is not a TTY).
- Binary destination defaults to `$KB_BIN_DIR` or `~/.local/bin/kb` (override via `--bin-dir`, skip via `--no-bin`). Copies atomically (`copyBinaryAtomic`: temp file + `0o755` + `os.Rename`), skipping if source and destination resolve to the same file.
- `RunWizard` offers optional `kb init` in `--dir` when inside a git repo that does not yet have `kb.yaml` and is not the `kb` tool's own source repo (`isKBToolSourceRepo`).

## Embedded Bilingual Assets (`internal/i18n`)

- `internal/i18n/assets.go` embeds `assets/{en,ru}/{SKILL.md,rule.md,command-onboard.md,command-grill.md,grill-protocol.md}` via `//go:embed assets/*` so the static binary needs no runtime data files.
- `internal/i18n/labels.go` provides localized (`en` / `ru`) strings for default domains, `kb/inbox.md`, `kb/INDEX.md`, and `CLAUDE.md` stub generation.
- Root `skills/kb/SKILL.md` and `rules/kb.md` mirror the English embedded assets for direct repository inspection.

## Supported Agent Targets & File Locations

`DetectAgents(homeDir)` checks existing home directories (`.claude`, `.codex`, `.config/opencode` or `.opencode`, `.pi`, `.gemini`) and falls back to `[claude, generic]` if none exist.

| Target | Aliases | Installed Files |
|---|---|---|
| `claude` | `claude-code` | `~/.claude/skills/kb/SKILL.md`, `~/.claude/rules/kb.md`, `~/.claude/commands/{kb-onboard,kb-grill}.md` |
| `codex` | `openai-codex` | `~/.codex/skills/kb/SKILL.md`, marked block in `~/.codex/AGENTS.md` |
| `opencode` | `open-code` | `~/.config/opencode/skills/kb/SKILL.md`, `~/.config/opencode/commands/{kb-onboard,kb-grill}.md`, marked block in `~/.config/opencode/AGENTS.md` |
| `pi` | `pi-coding-agent` | `~/.pi/agent/skills/kb/SKILL.md`, `~/.pi/agent/prompts/{kb-onboard,kb-grill}.md`, marked block in `~/.pi/agent/APPEND_SYSTEM.md` |
| `agy` | `antigravity`, `gemini` | `~/.agents/skills/kb/SKILL.md`, `~/.gemini/config/rules/kb.md` (with `trigger: always_on` frontmatter) |
| `generic` | `agents` | `~/.agents/skills/kb/SKILL.md` (Cursor / Windsurf / Cline) |

- All text writes use `writeTextAtomic` (temp file + `0o644` + `os.Rename`).
- Shared instruction files (`AGENTS.md`, `APPEND_SYSTEM.md`) are updated idempotently via `upsertMarkedRuleBlock`, replacing only the section between `<!-- kb-rule:start -->` and `<!-- kb-rule:end -->` while preserving surrounding user content and resolving symlinks before writing.

## Raw Terminal TUI & Layout-Independent Keys

- `termUI` (`internal/setup/tui.go`) implements `selectOne`, `selectMulti`, `confirm`, and `readLine` using `golang.org/x/term` raw mode and ANSI escape sequences (colors disabled when `NO_COLOR` is set or non-interactive).
- `readKey` (`internal/setup/keys.go`) decodes UTF-8 runes and maps physical QWERTY positions identically across English and Russian (ЙЦУКЕН) keyboard layouts:
  - `Y`/`y`/`Н`/`н` -> Yes; `N`/`n`/`Т`/`т` -> No.
  - `A`/`a`/`Ф`/`ф` -> Toggle all in multi-select.
  - `Q`/`q`/`Й`/`й`, `Esc`, `Ctrl+C`, `Ctrl+D` -> Cancel (`ErrCanceled`).
  - `K`/`k`/`Л`/`л` and `↑` -> Up; `J`/`j`/`О`/`о` and `↓` -> Down.
