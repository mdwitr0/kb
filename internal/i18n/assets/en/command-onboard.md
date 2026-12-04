---
description: "Consolidate existing project documentation and nested subprojects into root kb/ (docs-first token-safe mode by default)"
---

Run `kb onboard --prompt` in the current repository (pass `--mode deep` only if the user explicitly asked for source-code cross-checking; if `kb.yaml` does not exist yet, run `kb init --lang en --hook` first), read the generated repository inventory and onboarding plan, and execute all 5 steps end-to-end until `kb index && kb check --strict && kb subprojects && kb status` passes with 0 errors, 0 suspect, and 0 warnings.
