---
description: "Diff-driven interactive interview to reconcile business intent, docs, and source code for a service or topic (e.g. /kb-grill billing)"
---

Run `kb grill --prompt "$ARGUMENTS"` in the current workspace (if `$ARGUMENTS` is empty and the target topic is unclear, run `kb status` and ask what service or topic to grill). Follow all 4 phases from the generated prompt strictly:
1. Map the user's words to the exact service directory via the project map, then run `kb context <resolved-path>` to pull governing `kb/` specs, `code-drift` git commits since `verified_at`, inbox notes, and local docs for **only that path**.
2. Perform silent recon comparing docs vs. actual source code inside `<resolved-path>` (do not dump a code summary).
3. Ask **strictly one evidence-backed question per turn** citing exact `path:line` behavior and 2–3 numbered options, waiting for the user's answer on each turn.
4. Separate outcomes cleanly: confirmed current behavior -> `kb/specs/<domain>.md`; rationale/bans -> `kb/decisions/`; code bugs/gaps violating business intent -> `changes/<slug>/delta.md` via `kb change new` (never write unimplemented wishful rules into `kb/specs/`). Finish with `kb index && kb check --strict && kb status`.
