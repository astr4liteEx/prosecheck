<div align="center">

# themis

**Offline review for writing before it goes out: Markdown lint, spelling and grammar, house style and secrets**

[![CI](https://github.com/astr4liteEx/themis/actions/workflows/ci.yml/badge.svg)](https://github.com/astr4liteEx/themis/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/astr4liteEx/themis.svg)](https://pkg.go.dev/github.com/astr4liteEx/themis)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)
![Linux](https://img.shields.io/badge/platform-linux-lightgrey)
[![License: MIT](https://img.shields.io/badge/license-MIT-yellow.svg)](LICENSE)

[Overview](#overview) • [Checks](#checks) • [Install](#install) • [Usage](#usage) • [Input](#input) • [Output](#output) • [Settings](#settings) • [Use it from Go](#use-it-from-go)

</div>

## Overview

`themis` reviews writing before it goes out. Each check wraps one pinned, offline tool, reads plain text, Markdown or [rpt](https://github.com/astr4liteEx/rpt) records, and writes problem records as JSON Lines, so it sits in a shell pipeline like any filter. On a terminal it shows the problems with their source lines instead.

```sh
themis all notes.md                    # every check at once
themis spell notes.txt
themis secrets < capture.log
themis lint --diff README.md           # the fixes rumdl would make, as a diff
themis redact < capture.log > shareable.log
{ rpt finding get --json --lines; rpt evidence get --json; } | themis secrets | jq 'select(.kind == "problem")'
```

- **Built for pentest write-ups.** A word list of tools and protocols, a house style for findings, secret rules for NTLM, NetNTLM and Kerberos hashes, and no spelling hits inside hostnames or on tokens such as keys and hashes.
- **Never echoes a secret.** Messages give a masked preview (`q7Rz…(31 chars)`), and `spell` doesn't check token-shaped words (12 or more characters mixing letters and digits).
- **Offline and isolated.** Nothing leaves the machine except `themis setup`'s downloads. Each backend runs in a throwaway folder with a scrubbed environment, so no `.vale.ini`, `.rumdl.toml`, `.gitleaksignore` or `GITLEAKS_*` variable changes what it reports.
- **A library too.** The checks are Go packages; rpt's stock plugins ([rpt-plugins](https://github.com/astr4liteEx/rpt-plugins)) are thin adapters over them.

## Checks

| Check | Backend | Finds | Level |
| --- | --- | --- | --- |
| `lint` | [rumdl](https://github.com/rvben/rumdl) 0.3.5 | Markdown problems (MD rules), with MD013, MD014, MD036, MD040, MD041 and MD043 off | warning |
| `spell` | [Harper](https://github.com/Automattic/harper) 3.3.0 | Spelling and grammar, en-GB by default, with a shipped pentest word list | warning |
| `style` | [Vale](https://vale.sh) 3.27.0 | Wording and house style: the shipped `rpt` style, or your own Vale styles | Vale's (error or warning) |
| `secrets` | [betterleaks](https://github.com/betterleaks/betterleaks) 1.10.1 | Keys, tokens, passwords in URLs, password hashes | error |

`lint` treats every document as Markdown. `spell` and `style` skip code and frontmatter in Markdown (but check the `title`), and check plain text whole. `secrets` scans everything, code included, since that is where pasted output hides credentials. A `gitleaks:allow` comment hides nothing; `secrets` warns about it (`secrets/inlineAllow`).

## Install

**From a release:** download `themis_<version>_linux_<arch>.tar.gz` (`amd64` or `arm64`) from the [releases page](https://github.com/astr4liteEx/themis/releases), check it against `SHA256SUMS`, and put `themis` on your `PATH`.

**From source** (Go 1.27):

```sh
go install github.com/astr4liteEx/themis/cmd/themis@latest
```

**Then fetch the backends:**

```sh
themis setup
```

`themis setup` downloads each backend for your OS and arch, checks its sha256 against the [`versions`](versions) file, and installs it in `~/.local/share/themis/backends/<name>-<version>/`. themis looks for a backend in `$THEMIS_BACKENDS`, then that folder, then `PATH`; one from `PATH` whose version differs from the pin gives a warning.

> [!IMPORTANT]
> themis is developed, tested and packaged for Linux.

## Usage

```text
themis all     [<file>...] [--only <check>,...] [--skip <check>,...]
themis lint    [<file>...] [--diff]
themis spell   [<file>...] [--dialect gb|us|au|ca|in] [--word <w>]... [--words <file>]...
themis style   [<file>...] [--style <name>]... [--all]
themis secrets [<file>...] [--hash] [--no-evidence]
themis redact  [<file>] [--term <t>]... [--terms <file>]... [--host <h>]... [--dry-run]
themis setup
themis version [--json]
```

Every check also takes:

| Flag | Meaning |
| --- | --- |
| `--input auto\|text\|markdown\|records` | How to read the input. `auto` (the default) reads `.md` files as Markdown, `.jsonl` as records, other files as text, and stdin as records when it starts with `{`, else by `--name`'s extension, else as text. |
| `--name <path>` | The path problems give for stdin (default `-`). |
| `--config <file>` | A settings file laid over the user's. |
| `--disable <rule>`, `--enable <rule>` | Turn a rule off, or a shipped-off rule back on. Repeatable. |
| `--strict` | Warnings make the exit code 1 too. |

`themis all` runs every check on one read of the input, in parallel, and reports them together in the order lint, spell, style, secrets. It takes the common flags and those of spell and style, plus `--no-evidence`; `--diff`, `--hash` and style's `--all` stay with their own checks. Rule flags name the check: `--disable spell/SpellCheck`. `--only` and `--skip` take check names. A check that can't run (its backend missing, say) doesn't stop the others; the run then exits 3 after reporting theirs. A spelling or style problem on a secret the secrets check found is left out, since the secrets problem covers it and Harper would echo the secret in its message.

`themis redact` isn't a check: it writes its input (one file or stdin, read as text) to stdout with every secret the secrets rules find masked as `[REDACTED:<rule>]`, for sharing a log or a capture: `themis redact < capture.log > shareable.log`. Only the secret is replaced, not the text around it, and allowed values are masked too. `--term` and `--terms` (one per line) replace client names, matched as whole words in any case, with `[CLIENT]`; `--host` renames a host, IP or range (`host-1`, `ip-1`, `net-1`), its subdomains and the IPs in a range included. `--dry-run` reports each change as a problem instead, with a secret shown only as a masked preview. Settings: `redact.terms` (a string, or `{term, label}`) and `redact.hosts`. rpt-redact does the same to an assembled rpt report and its evidence.

`lint --diff` prints the fixes rumdl would make as one unified diff and changes nothing. `spell --word` and `--words` accept words for this run. `style --style` replaces the list of styles, and `--all` adds Vale's suggestions. `secrets --hash` prints each secret's SHA-256, place, rule and preview instead of problems, for the allow list.

Each check, given `--describe` alone, prints one line of JSON describing itself (summary, usage, version), so tools that chain programs can discover it.

## Input

- **Text and Markdown**: the files given, else stdin. Problems name the path as given.
- **Chaining**: each check passes rpt records through, so `rpt finding get --json --lines | themis spell | themis style` checks the findings twice over. A chain of plain files doesn't work: `themis lint a.md | themis spell` hands spell only lint's problem records, and it says there is nothing to check. Use `themis all a.md`.
- **rpt records**: a stream from `rpt finding get --json --lines` and `rpt page get --json --lines` (the files they name are checked, with their titles), plus `rpt evidence get --json` (image captions for `spell`; text evidence for `secrets`, up to 10 MiB each, images skipped). Problems carry the record's report-relative `path` and `rev`, so rpt and rpt-tui can act on them. A finding read without `--lines` names no file and is skipped with a notice. Every record passes through to stdout unchanged, before the problems; a line that isn't a record is reported and dropped, and the run exits 1.

## Output

Output follows rpt's. Each problem is a JSON Lines [`problem` record](https://github.com/astr4liteEx/rpt/blob/main/schema/problem.schema.json) (rpt's kind) on stdout, unless stdout is a terminal, and one line on stderr:

```text
{"kind":"problem","path":"-","line":1,"column":12,"rule":"spell/SpellCheck","level":"warning","message":"Did you mean to spell `recieved` this way?","command":"themis","suggestions":["received","receive","relieved"],"end_column":19}
themis: -:1:12: warning: Did you mean to spell `recieved` this way? [spell/SpellCheck]
```

When stderr is a terminal, the problems are shown instead as rpt shows them, sorted by place, in the terminal's own colours (none under `NO_COLOR`), with totals:

```text
warning[spell/SpellCheck] Did you mean to spell `recieved` this way?
  --> notes.md:3:24
   |
 3 | During the pen test we recieved creds for acme-web01.acme.local.
   |                        ^^^^^^^^

error[secrets/generic-api-key] possible secret (generic-api-key): q7Rz…(31 chars)
  --> notes.md:4:25
   |
 4 | The log held api_key = "*******************************".
   |                         ^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^

1 error, 1 warning
```

A secret the secrets check found is masked in every line shown. Control characters in documents and messages are shown as escapes, so a document can't drive the terminal.

Rules are the backend's own names prefixed with the check: `lint/MD033`, `spell/SpellCheck`, `style/rpt.Terms`, `secrets/generic-api-key`, plus `secrets/inlineAllow` and `secrets/evidenceTooLarge`. Columns are 1-based bytes.

## Settings

`~/.config/themis/config.yaml` (`$XDG_CONFIG_HOME/themis/`), then a `--config` file over it, then flags. An unknown key is an error, so a typo never passes silently.

```yaml
strict: false
lint:
  disable: [MD033]
  enable: [MD040]
  options:
    MD044: {names: [Burp Suite, Nmap]}
spell:
  dialect: gb
  disable: [AnA]
  words: [acme, web01]
style:
  styles: [rpt, Acme]      # folders in ~/.config/themis/styles/
  disable: [rpt.Absolutes]
  suggestions: false
redact:
  terms: [Acme, {term: web01, label: SERVER}]
  hosts: [acme.local, 10.0.0.0/24]
secrets:
  disable: [generic-api-key]
  evidence: true
  allow:
    - {sha256: 9ef15db3b42472e0bce408e6b21ca21946f67a297c0da7fa815dade125b208ac, note: rotated 2026-11-20}
```

A team style is a plain Vale style folder in `~/.config/themis/styles/<Name>/`. One named `rpt` is ignored with a notice, since the shipped style always wins.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | No errors (warnings don't count unless strict) |
| 1 | An error-level problem, a warning under `--strict`, or a malformed input line |
| 2 | Usage error |
| 3 | Couldn't check: a backend missing or failing, an unusable setting, unreadable input |

## Use it from Go

The checks are packages (`lint`, `spell`, `style`, `secrets`) taking `[]*doc.Doc` and returning rpt `sdk.Problem`s with short rule names; `backend` finds and runs the pinned backends. rpt's stock plugins (rpt-lint, rpt-spag, rpt-style, rpt-secrets) are built on them.

## Development

```sh
scripts/check.sh               # what CI runs: fetches the backends into .cache/data, then gofmt, vet and the tests
scripts/release.sh --snapshot  # builds Linux archives into dist/
scripts/install.sh --bin-dir ~/bin
```

The release and install scripts use a sibling `chainkit` checkout, or the
directory named by `CHAINKIT_DIR`. The install script builds from this tree;
the archive's `bash install.sh --bin-dir DIR` installs its prebuilt binary.

The tests fail rather than skip without a backend under `CI=true`. A change to what a check finds shows in [rpt-plugins](https://github.com/astr4liteEx/rpt-plugins)' golden files too.
