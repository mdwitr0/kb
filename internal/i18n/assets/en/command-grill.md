---
description: "Diff-driven interactive interview to reconcile business intent, docs, and source code for a domain or service (e.g. /kb-grill billing)"
---

Run `kb grill --prompt $ARGUMENTS` in the current workspace (if `$ARGUMENTS` is empty and it is unclear which domain or service the user wants to clarify, run `kb status` first and ask which domain/directory to grill). Follow the generated 3-phase protocol strictly:
1. Perform silent recon comparing `kb/` specs, local docs, and actual source code in the target scope (do not dump a code summary).
2. Ask **one concrete evidence-backed question at a time** citing exact `path:line` behavior and 2–3 numbered options, waiting for the user's answer on each turn.
3. Separate outcomes cleanly: confirmed current behavior goes into `kb/specs/<domain>.md`, rationale/bans go into `kb/decisions/`, and places where current code violates business intent go into `changes/<slug>/delta.md` via `kb change new` (never write unimplemented wishful behavior into `kb/specs/`). Finish with `kb index && kb check --strict && kb status`.
