---
title: "Canon, Search, Drift & Subprojects"
domain: "workspace"
kind: spec
status: active
description: "Markdown frontmatter parsing, canon/archive scanning, bilingual search scoring, git code-anchor drift checks, subproject aggregation, inbox locking, and delta specs."
triggers: ["canon", "frontmatter", "search", "stemming", "anchors", "code-drift", "subprojects", "inbox", "delta", "check"]
anchors:
  - "internal/parser/markdown.go#ParseMarkdown"
  - "internal/parser/terms.go#ExpandQueryTerms"
  - "internal/workspace/scan.go#ScanCanon"
  - "internal/workspace/search.go#Search"
  - "internal/workspace/anchors.go#checkDocsMetadataAndAnchors"
  - "internal/workspace/check.go#Check"
  - "internal/workspace/subprojects.go#DiscoverSubprojects"
  - "internal/workspace/index.go#RenderIndex"
  - "internal/workspace/inbox.go#AppendNote"
  - "internal/workspace/change.go#ArchiveChange"
  - "internal/workspace/init.go#Init"
verified_at: 2026-12-04
---

# Canon, Search, Drift & Subprojects

## Document Model & Frontmatter Parsing

- `ScanCanon` walks `kb_dir` recursively (skipping dotfiles, `INDEX.md`, `inbox.md`, `README.md`, and `ignore_globs`) plus `extra_canon` globs. Files over `2 MiB` (`maxReadBytes`) are rejected.
- Documents inside `kb_dir` **must** start with YAML frontmatter (`---` ... `---` or `...`); `extra_canon` files may omit frontmatter and inherit `kind` / `default_domain` (or parent directory name when `domain_from_parent: true`).
- Supported frontmatter fields: `title` (fallback: `name`, first `# H1`, or filename), `description`, `domain`, `kind` (`spec`, `decision`, `runbook`, `reference`), `status` (`active` default, `superseded`, `draft`), `superseded_by`, `triggers`, `anchors`, `verified_at` (`YYYY-MM-DD`).
- Default `kind` inside `kb_dir` is inferred from top folder (`specs/` -> `spec`, `decisions/` -> `decision`, `runbooks/` -> `runbook`, `references/` -> `reference`).
- `extractSections` splits Markdown body on `#` and `##` headings while respecting fenced code blocks (`` ``` `` and `~~~`).

## Index Generation (`kb/INDEX.md`)

- `RenderIndex` includes only `status: active` documents, grouped by `domains` order in `kb.yaml`, sorted by kind (`spec` < `runbook` < `decision` < `reference`) then `RelPath`.
- Each entry displays a compact summary (`description` truncated to 110 runes, or up to 5 `triggers`).
- `WriteIndex` writes atomically via temp file + `os.Rename`.

## Bilingual Search (`kb find`)

- Searches only `status: active` canon documents by default; `archive/` is included only with `--archive` (using lenient Markdown parsing).
- `parser.Tokenize` lowercases, normalizes `ё` -> `е`, splits compound identifiers (`-`, `_`, `.`), and adds both raw and stemmed forms.
- `parser.Stem` strips Russian and English suffixes for words of length >= 4 (keeping stems of >= 3 runes).
- `parser.ExpandQueryTerms` expands query tokens via single-token cliques from `kb.yaml` `synonyms` and `glossary_file` (`- **Term (Alias)** — ...` lines). Multi-word synonym phrases are ignored to avoid polluting stop-words.
- Section scoring combines metadata hits (`+3.5`), heading hits (`+3.0`), BM25-like body frequency (`* 2.5`), exact phrase bonus (`+4.0` for queries >= 3 runes), concept coverage multiplier (`0.5 + 0.5*coverage`), and active-canon boost (`* 1.15` over `archive`). Returns up to 2 best sections per document, capped by `--limit` (default `8`).

## Verification Gate (`kb check`)

- `Check` runs seven passes: `ScanCanon`, `checkRootInstruction`, `checkInbox`, `checkDocsMetadataAndAnchors`, `DiscoverSubprojects`, `checkStrayDatedReports`, and `checkIndexFreshness`.
- Default mode fails (`exit 1`) on `error`; `--strict` also fails on `suspect` and `warn`.
- Key finding codes:
  - **Errors:** `frontmatter-missing`, `frontmatter-invalid`, `domain-unknown`, `verified-at-missing` (required on active `spec`/`runbook` inside `kb/`), `budget-exceeded` (`doc_max_bytes`, `index_max_bytes`, root `max_bytes`), `superseded-target-missing`, `superseded-target-unknown`, `anchor-outside-root`, `anchor-missing`, `anchor-symbol-missing`, `git-check-failed`, `root-missing`, `mirror-missing`, `mirror-broken`, `mirror-drift`, `index-missing`, `index-stale`, `nested-kb-forbidden`.
  - **Suspect:** `code-drift` (nearest `.git` repo has a commit touching an anchored path newer than `verified_at`).
  - **Warnings:** `inbox-overflow` (bullet entries in `kb/inbox.md` exceed `inbox_max_lines`), `subproject-uncovered`, `dated-report-outside-archive` (filename matching `20YY-MM[-DD]` in `report_scan_dirs`).

## Git Code Anchors & Symbol Checks

- Anchor syntax: `path/to/file`, `path/to/dir`, or `path/to/file#Symbol`.
- Symbol lookup (`symbolExists`) checks identifier boundaries (`isIdentByte`) in the file or walks a directory up to `2000` files (`maxSymbolScanFiles`), skipping `.git`, `node_modules`, and `vendor`.
- For git drift, `latestGitDate` resolves the **nearest** `.git` root upward from the anchor target and runs `git -C <gitRoot> log -1 --format=%cs -- <rel>` with a 3-second timeout and `LC_ALL=C` (handling unborn branches gracefully).

## Multi-Repo Subproject Aggregation

- `DiscoverSubprojects` walks the root workspace (skipping hidden dirs, `kb_dir`, `archive_dir`, `changes_dir`, and `skippedWalkDirs` such as `node_modules`, `vendor`, `_wt`, `scratch`, `dist`, `build`, `target`).
- Any directory containing `.git` (folder or gitdir file) is recorded as a nested subproject.
- Any `kb.yaml` outside the root triggers `nested-kb-forbidden` (`error`). `kb init` also refuses to initialize inside an existing ancestor `kb.yaml` workspace.
- A subproject is `COVERED` if any active canon document has an anchor equal to `<subproject>` or starting with `<subproject>/`, or `IGNORED` if matched by `ignore_subprojects`.

## Workspace Initialization, Inbox & Delta Specs

- `kb init` is idempotent: creates `kb/{specs,decisions,runbooks,inbox.md}`, `changes/`, `archive/{reports,features}`, adds `archive/` to `.rgignore`, symlinks `AGENTS.md` and `GEMINI.md` to `CLAUDE.md` (backing up diverging mirror files to `archive/kb-backup-<unix>/`), optionally installs `# kb-pre-commit-gate` (`kb check --quiet`) in git hooks, and builds `kb/INDEX.md`.
- `kb note` normalizes whitespace and appends `- [YYYY-MM-DD HH:MM] [<domain|general>] <fact>` to `kb/inbox.md` under exclusive file lock (`flock` on Unix, `LockFileEx` on Windows) + `f.Sync()`.
- `kb change new <slug> --domain <id>` validates slug `^[a-z0-9][a-z0-9-]{1,62}$` and creates `changes/<slug>/delta.md` with `ADDED` / `MODIFIED` / `REMOVED` sections.
- `kb change sync <slug>` verifies at least one non-empty delta item (>= 3 runes), checks that the target spec's `verified_at` is present and `>= created_at`, scans canon for errors, moves `changes/<slug>` to `archive/features/YYYY-MM-DD-<slug>`, and rebuilds `kb/INDEX.md`.
