---
title: "Zero-DB Storage and Root-Aggregated Multi-Repo Memory"
domain: "workspace"
kind: decision
status: active
description: "Why kb stores all canon in plain Git-tracked Markdown with no daemon/DB and forbids nested kb.yaml files inside subprojects."
triggers: ["zero-db", "markdown", "nested-kb-forbidden", "subprojects", "archive", "architecture"]
anchors:
  - "internal/config/config.go#FindRoot"
  - "internal/workspace/subprojects.go#DiscoverSubprojects"
  - "internal/workspace/init.go#Init"
verified_at: 2026-12-04
verified_commit: "6698ea96591b"
---

# Zero-DB Storage and Root-Aggregated Multi-Repo Memory

## Context

AI coding agents frequently drift when project knowledge is scattered across stale local `CLAUDE.md`/`README.md` files in nested microservices, historical postmortems in the repo root, or external vector databases that go out of sync with Git.

## Decision

1. **Plain Git-tracked Markdown only:** No databases, background daemons, embeddings, or API keys. All active canon lives in `kb/{specs,decisions,runbooks}` so changes are reviewable via `git diff` and searchable in milliseconds without indexing infrastructure.
2. **Single root `kb/` across multi-repo workspaces (permanent ban on nested `kb.yaml`):**
   - `config.FindRoot` walks upward across nested `.git` boundaries.
   - `kb init` refuses to create a `kb.yaml` inside an ancestor workspace that already has `kb.yaml`.
   - `kb check` fails with `nested-kb-forbidden` (`error`) if any nested `kb.yaml` exists.
   - All subproject invariants and code `anchors` are aggregated upward into root `kb/specs/` without modifying files inside nested subproject git trees.
3. **Cold archive isolation:** Historical reports and synced delta specs live in `archive/` (automatically added to `.rgignore`) and are excluded from `kb find` unless `--archive` is passed explicitly.

## Consequences

- Agents working inside any nested subproject automatically resolve the umbrella canon via `kb find`.
- Root `kb/` overrides conflicting local subproject docs; local files are used only for local build/test commands.
- Drift detection (`code-drift`) works per-subrepo by resolving the nearest `.git` root for each anchor path.
