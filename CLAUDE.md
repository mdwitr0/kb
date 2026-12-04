# kb

Single static Go CLI for zero-DB, git-anchored project memory.

## Source of Truth (`kb/`)

- **Root `kb/` (`kb/INDEX.md`) is the single source of truth** for architecture, CLI contracts, invariants, and decisions, overriding stale local docs in any nested subproject.
- Search active canon: `kb find "<query>"` (do not pass `--archive` for current behavior).
- Capture verified facts quickly: `kb note --domain <id> "<fact>"`.
- Audit anchors, budgets, and subprojects: `kb index && kb check --strict && kb subprojects`.

## Build, Test & Verify

- `make build` — build `bin/kb` (`go build -o bin/kb ./cmd/kb`)
- `make test` — unit tests with race detector (`go test -race -short ./...`)
- `make lint` — `go vet ./... && golangci-lint run ./...`
- `make test-e2e` — live E2E suite in temp sandboxes (`go test -v -tags=e2e -timeout=12m ./test/...`)
- `make install` — build and run interactive `./install.sh` (`kb setup`)

## Safety & Canon Rules

- Never create nested `kb.yaml` files inside subprojects (`nested-kb-forbidden`).
- Keep `AGENTS.md` and `GEMINI.md` symlinked to `CLAUDE.md` (within `20480` bytes).
- When editing embedded assets (`internal/i18n/assets/en/{SKILL.md,rule.md}`), keep `skills/kb/SKILL.md` and `rules/kb.md` in sync.
- Run `kb index && kb check --strict` after modifying `kb/` or `kb.yaml`.
