# Project Memory (`kb`)

- Before answering or editing code involving domain rules, limits, contracts, external APIs, or production setup, run `kb find "<query>"` (use keywords in the project's canon `language` from `kb.yaml` / `kb/INDEX.md`, or pass both EN and local terms) — the CLI automatically locates the root `kb.yaml` up the directory tree across nested git repositories (and exits immediately with `not found` in projects that do not use `kb`).
- Whenever `kb.yaml` exists in the current or an ancestor directory, the root `kb/` is the **single source of truth** for domain rules and **overrides** stale local `CLAUDE.md` / `AGENTS.md` / `README.md` / `docs/` inside nested subprojects (use local subproject docs only for build and test commands).
- Never create nested `kb.yaml` files inside subprojects: aggregate all subproject knowledge upward into the root `kb/specs/` with `anchors` pointing into subproject code (`kb subprojects`, `kb check`).
- Do not call `kb find --archive` for questions about current behavior — use `--archive` only when explicitly asked for historical reports or past incidents.
