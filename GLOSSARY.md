# prosecheck

prosecheck reviews writing before it goes out, with one pinned offline tool per kind of check, and reports what it finds as problem records for other tools to chain on.

Words shared with other tools are in the [shared glossary](../chainkit/docs/glossary.md).

## Checking

The checks wrap rumdl, harper-cli, Vale and betterleaks, pinned by version and
SHA-256 in `versions`. Problems identify the check's rule and, when known, a
location in a document.

**Check**:
One kind of review prosecheck runs: `lint`, `spell`, `style` or `secrets`. Each is a subcommand and a package.
_Avoid_: linter, scanner, plugin (that is report's)

**Document**:
One text a check reads: a file, stdin, or the file an report finding or page record names. It is either Markdown or plain text.
_Avoid_: input, file (a document may have none), item

**Piece**:
Prose that belongs to a document but sits outside its body, which a Markdown check would skip: an report finding's title, an image caption.
_Avoid_: extra, fragment

**Rule**:
The backend's name for what a problem breaks, prefixed with the check: `lint/MD033`, `spell/SpellCheck`, `style/report.Terms`, `secrets/github-pat`. The grammar is `<surface>/<id>`, with two documented exceptions: `input` for a malformed input line, and `redact/<secret-rule|term|host>` for a dry-run change.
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
