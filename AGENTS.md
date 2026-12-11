## Agent skills

### Issue tracker

Issues are local markdown files under `.scratch/<feature>/`. See `docs/agents/issue-tracker.md`.

### Context

`prosecheck` checks writing before it goes out: lint, spelling and grammar, style, and secrets, each by a pinned offline backend. It follows `../../conventions/chainable-tools.md` (records in and out, `--describe`, exit codes). Terms are in `GLOSSARY.md`.

Its users so far are report's stock plugins (`../report-plugins`: report-lint, report-spag, report-style and report-secrets are thin adapters over the `lint`, `spell`, `style` and `secrets` packages) and, planned, the kb server's submission checks (`../knowledge-base`). A change to a check's output shows up in report-plugins' golden files: run its `scripts/check.sh` too.

### Rules

- The packages never read a document's file for a backend: they stage its text in the backend's throwaway folder (lint passes a real file, so relative-link checks work), and run the backend with a scrubbed environment (`backend.Run`).
- Never print a secret. Use `secrets.Preview` and `secrets.Hash`.
- Run checks through `runner` so pin warnings (`<check>/backendVersion`) and
  rule prefixes are the same as the command and host plugins.
- Read whole input through `runner.Limit`: over `limits.max_input` is a clean
  exit 3, never truncation. Backend temporary folders are 0700, staged files
  0600, and removed on return; document, don't sweep, leftovers.
- Provider-style tokens (GitHub, AWS) are built at run time in tests, never committed as literals.
