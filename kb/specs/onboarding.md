---
title: "Onboarding & E2E Verification"
domain: "onboarding"
kind: spec
status: active
description: "Repository inventory, token estimation, docs-first vs deep onboarding modes, per-agent permission tiers, CLI invocation mapping, and live E2E test harness."
triggers: ["onboard", "grill", "clarify", "prompt", "tokens", "docs", "deep", "scoped", "yolo", "e2e", "test"]
anchors:
  - "cmd/kb/onboard.go#runOnboard"
  - "cmd/kb/onboard.go#buildAgentCommand"
  - "cmd/kb/grill.go#runGrill"
  - "internal/workspace/onboard.go#InspectForOnboarding"
  - "internal/workspace/onboard.go#RenderOnboardPrompt"
  - "internal/workspace/grill.go#InspectForGrill"
  - "internal/workspace/grill-prompt.go#RenderGrillPrompt"
  - "internal/setup/onboard.go#RunOnboardWizard"
  - "internal/setup/grill.go#RunGrillWizard"
  - "test/e2e_test.go"
  - "Makefile"
verified_at: 2026-12-04
---

# Onboarding & E2E Verification

## Repository Inspection & Token Estimate (`InspectForOnboarding`)

- Scans the project root for top-level code directories, living Markdown docs (excluding symlinks, `kb/`, `archive/`, `changes/`, and `skippedWalkDirs`), dated reports outside `archive/`, and nested `.git` subprojects (plus their local `CLAUDE.md`/`AGENTS.md`/`README.md`/`docs/`).
- Lists up to `80` living docs (`maxOnboardDocsListed`) in the rendered prompt; extracts each doc's quick title from the first `16 KiB` (`extractQuickHeading`).
- Estimates input tokens as `totalBytes * 2 / 7 + 1500` (~3.5 bytes/token across mixed UTF-8 Markdown, minimum `1000`) and displays doc count, KB size, estimated tokens, and subproject count before launching any agent.

## Onboarding Modes & Prompt Generation

- **`docs` (default):** token-safe docs-first mode — consolidates existing `.md` docs, verifies `anchors` via cheap `ls`/`git ls-files`, and reads code only on direct doc contradictions or missing docs.
- **`deep` (`--mode deep`):** cross-checks invariants, ports, configs, limits, and architecture against source code entrypoints.
- `--prompt` (or non-TTY without `--agent`) prints the tailored bilingual (`en`/`ru`) prompt to stdout with 0 tokens spent.
- `--non-interactive` requires `--agent <claude|codex|opencode|pi|agy>` and runs single-shot print/exec mode; after the agent exits, `runOnboard` automatically prints `kb status`.

## Permission Tiers & Agent CLI Mapping (`buildAgentCommand`)

- Three permission modes (`--permissions scoped|yolo|prompt`, `--yolo` shortcut, cannot combine `--yolo` with `--permissions`):
  - `scoped` (default): auto-approves doc/kb edits while keeping dangerous shell commands guarded.
  - `yolo`: skips all permission prompts (trusted repos only).
  - `prompt`: standard interactive approvals on every step.
- Exact CLI flag mapping per agent:
  - **Claude (`claude`):** `scoped` -> `--permission-mode acceptEdits --allowedTools "Read,Glob,Grep,Write,Edit,Bash(kb *),Bash(ls *),Bash(git status*),Bash(git ls-files*),Bash(git log*),Bash(git diff*),Bash(git show*)"`; `yolo` -> `--dangerously-skip-permissions`; supports `--model`, `--effort`, and `-p` for non-interactive.
  - **Codex (`codex`):** `scoped` -> `-s workspace-write --approve-for-me`; `yolo` -> `--dangerously-bypass-approvals-and-sandbox`; prepends `exec` for non-interactive; supports `--model`.
  - **OpenCode (`opencode`):** interactive uses `--auto` (for `scoped`/`yolo`) and `--prompt <prompt>`; non-interactive uses `run [--model <m>] <prompt>`.
  - **Pi (`pi`):** supports `--model` and `-p` for non-interactive (no extra permission flags).
  - **AGY (`agy`):** `scoped` -> `--mode accept-edits`; `yolo` -> `--dangerously-skip-permissions`; supports `--model`, `--effort`, `-p` (non-interactive) vs `-i` (interactive).

## Diff-Driven Domain Reconciliation (`kb grill`)

- `InspectForGrill` (`internal/workspace/grill.go`) scopes inspection to a single domain, subdirectory (`--path`), or topic keyword without scanning unrelated services:
  - Resolves `--domain`, exact domain IDs, synonym/trigger matches (`parser.ExpandQueryTerms`), and safe root-bounded focus paths (`resolveSafeFocusRel` rejects traversal outside root).
  - Collects active `kb/` docs, `code-drift` and `anchor-*` findings (`checkDocsMetadataAndAnchors`), recent `git log` commits since `verified_at` (`collectDriftLogs`), unmerged `kb/inbox.md` notes, open `changes/*/delta.md` files, local `.md` docs, and up to `250` source files (`maxGrillCodeFiles`).
- `RenderGrillPrompt` (`internal/workspace/grill-prompt.go`) renders the 3-phase protocol from `internal/i18n/assets/{en,ru}/grill-protocol.md`:
  1. Silent recon across `Docs vs. Code`, `Code vs. Code`, and risky edge cases.
  2. Strictly **one evidence-backed question per turn** with `path:line` citations and numbered options.
  3. Three-bucket resolution: verified current code -> `kb/specs/<domain>.md`; rationale/bans -> `kb/decisions/`; code-vs-intent gaps -> `changes/<slug>/delta.md` via `kb change new` (never writing unimplemented rules into `kb/specs/`).

## Build, Lint & E2E Test Harness

- `Makefile` targets:
  - `make build` -> `go build -o bin/kb ./cmd/kb`
  - `make test` -> `go test -race -short ./...`
  - `make lint` -> `go vet ./... && golangci-lint run ./...`
  - `make test-e2e` -> `go test -v -tags=e2e -timeout=12m ./test/...`
- `test/e2e_test.go` (`//go:build e2e`) exercises real low-tier agent CLIs (`agy` with `gemini-4-hydrogen-low` and `claude` with `haiku`, filterable via `KB_E2E_RUNNER=agy|claude`) in temporary sandboxes to verify agents actually query `kb` and avoid reading `archive/` for current-behavior questions.
