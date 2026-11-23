# themis

themis reviews writing before it goes out, with one pinned offline tool per kind of check, and reports what it finds as problem records for other tools to chain on.

## Checking

**Check**:
One kind of review themis runs: `lint`, `spell`, `style` or `secrets`. Each is a subcommand and a package.
_Avoid_: linter, scanner, plugin (that is rpt's)

**Backend**:
The external program a check wraps: rumdl, harper-cli, Vale or betterleaks, pinned by version and sha256 in `versions`.
_Avoid_: engine, tool (alone), dependency

**Document**:
One text a check reads: a file, stdin, or the file an rpt finding or page record names. It is either Markdown or plain text.
_Avoid_: input, file (a document may have none), item

**Piece**:
Prose that belongs to a document but sits outside its body, which a Markdown check would skip: an rpt finding's title, an image caption.
_Avoid_: extra, fragment

**Problem**:
One thing a check found, at a place in a document, under a rule. It is rpt's `problem` record kind, which themis emits but doesn't own.
_Avoid_: issue, finding (that is rpt's), alert, lint

**Rule**:
The backend's name for what a problem breaks, prefixed with the check: `lint/MD033`, `spell/SpellCheck`, `style/rpt.Terms`, `secrets/github-pat`.
_Avoid_: check (that is the subcommand), test

## Secrets

**Secret**:
A credential a backend matched: a key, token, password or hash. Never printed; shown only as a preview or its hash.
_Avoid_: leak (the package's word for a match), credential (alone)

**Preview**:
A secret shown without giving it away: its first four characters and its length, or only the length when it is short.
_Avoid_: mask, redacted value

**Allow list**:
The SHA-256 hashes of secrets accepted on purpose, such as a documented test key. Matching is by value, wherever it appears.
_Avoid_: ignore list, allowlist entry by line
