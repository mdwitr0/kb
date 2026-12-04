---
title: "Token-Safe Onboarding Defaults and Layout-Independent TUI"
domain: "onboarding"
kind: decision
status: active
description: "Why kb onboard defaults to docs-first + scoped permissions with upfront token estimates, and why TUI maps physical QWERTY/Russian keys."
triggers: ["onboard", "tokens", "quota", "scoped", "yolo", "tui", "keyboard", "layout"]
anchors:
  - "internal/setup/onboard.go#RunOnboardWizard"
  - "internal/setup/keys.go#readKey"
  - "internal/workspace/onboard.go#EstimatedReadTokens"
verified_at: 2026-12-04
verified_commit: "6698ea96591b"
---

# Token-Safe Onboarding Defaults and Layout-Independent TUI

## Context

Running an autonomous agent over an entire repository during onboarding can silently burn expensive model quotas (Opus/Neon) or trigger unexpected shell commands. Meanwhile, bilingual developers switching between English and Russian keyboard layouts routinely hit broken interactive CLI prompts when hotkeys only match Latin characters.

## Decision

1. **Docs-first default (`--mode docs`):** `kb onboard` defaults to consolidating existing `.md` files and verifying anchors via cheap file listings instead of reading source code wholesale. Deep code cross-checking requires explicit opt-in (`--mode deep`).
2. **Upfront cost visibility & model control:** The onboarding wizard calculates and prints doc count, KB size, and estimated input tokens before launching any CLI, offers lower-cost model presets (e.g., `sonnet`/`haiku`, `low` effort), and includes a `Print prompt (0 tokens)` option.
3. **Scoped permissions default (`--permissions scoped`):** Auto-approves doc/kb edits and read-only git checks while keeping destructive shell commands guarded; full `--yolo` is opt-in only.
4. **Physical-key TUI mapping:** `setup.readKey` decodes UTF-8 input in raw mode and maps physical QWERTY keys identically for EN and RU (ЙЦУКЕН) layouts (`Y`/`Н`, `N`/`Т`, `A`/`Ф`, `Q`/`Й`, `J`/`О`, `K`/`Л`).

## Consequences

- Safe onboarding out of the box with predictable token spend and no accidental full-repo scans.
- Bilingual users never get stuck on interactive confirmation or multi-select screens due to active Cyrillic layout.
