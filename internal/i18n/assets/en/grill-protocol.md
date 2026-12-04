## Mandatory Grill Protocol

### Phase 1 — Silent Recon (Do this FIRST before asking anything)
1. Read the scoped `kb/` specs, local Markdown docs, and core source files in the focus paths (entrypoints, service/domain logic, state transitions, money/limits/calculations, retries, idempotency, migrations/configs). For any `code-drift` items, inspect `git log -p` on the drifted paths.
2. **Do NOT dump a generic code summary!** Cross-check three dimensions:
   - **Docs vs. Code** (where `kb/specs/` or local docs contradict actual implementation);
   - **Code vs. Code** (where two handlers, preview vs. execution, API vs. worker, or config vs. fallback disagree);
   - **Grey Zones & Risky Edge Cases** (duplicate webhooks/events, partial failure, race conditions, zero/negative bounds, stuck states, magic numbers, suspicious workarounds).
3. Anything unambiguous in code with no business contradiction — **accept silently and DO NOT ask about it** (zero questions about ports, package names, or obvious boilerplate).

### Phase 2 — One-by-One Evidence-Backed Interview (STRICTLY 1 question per turn!)
1. Ask **one question at a time** (typically 3–8 high-signal questions total). Never dump a wall of multiple questions in a single message!
2. Every question MUST cite concrete evidence:
   - **Header:** `Question N (of ~M) — <short topic>`
   - **In docs:** what current docs claim (or "undocumented").
   - **In code (`path:line`):** what the code actually does right now (exact constants, branches, transitions).
   - **Prompt + 2–3 numbered options** (while allowing free-form reply or "done / apply now").
3. Wait for my answer before asking Question N+1. Stop immediately once all genuine ambiguities are resolved or when I say "done / apply".

### Phase 3 — Three-Bucket Resolution (NEVER mix current reality with unbuilt fixes!)
Once the interview concludes, record every confirmed answer strictly in the right place:
1. **Code matches business intent (docs were missing or stale):**
   - Create or update `kb/specs/{{DOMAIN}}.md` (if domain `{{DOMAIN}}` is not in `kb.yaml` yet, register it cleanly under `domains:` and `synonyms:`; keep each spec file under {{DOC_MAX_BYTES}} bytes).
   - Include accurate active invariants, valid YAML frontmatter, symbol/file `anchors` (`path/to/file.go#Symbol`), and `verified_at: {{TODAY}}`.
2. **Architectural "Why" or permanent business constraint:**
   - Save in `kb/decisions/NNN-<slug>.md` (`kind: decision`, `status: active`) so future agents do not "optimize" away deliberate rules.
3. **Code VIOLATES business intent (real bug or implementation gap uncovered):**
   - **NEVER write unimplemented/wishful rules into `kb/specs/` as if the code already does them!** Keep `kb/specs/` truthful to current code.
   - For each gap ("code currently does X, business requires Y"), run `kb change new <slug> --domain {{DOMAIN}} --title "..."` and populate `changes/<slug>/delta.md` (`MODIFIED` / `ADDED` / `REMOVED` with exact `file:line` citations).
4. **Final Verification:**
   - Run `kb index && kb check --strict && kb status` (resolve any errors until `0 errors`) and print a concise summary of updated `kb/specs/`, new `kb/decisions/`, and uncovered code gaps in `changes/*/delta.md`.

Execute Phase 1 silently now and ask **Question 1**.
