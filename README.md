<div align="center">

# prosecheck

**Offline review for writing before it goes out: Markdown lint, spelling and grammar, house style and secrets**

[![CI](https://github.com/astr4liteEx/prosecheck/actions/workflows/ci.yml/badge.svg)](https://github.com/astr4liteEx/prosecheck/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/astr4liteEx/prosecheck.svg)](https://pkg.go.dev/github.com/astr4liteEx/prosecheck)
![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)
![Linux](https://img.shields.io/badge/platform-linux-lightgrey)
[![License: MIT](https://img.shields.io/badge/license-MIT-yellow.svg)](LICENSE)

[Overview](#overview) • [Checks](#checks) • [Install](#install) • [Usage](#usage) • [Input](#input) • [Output](#output) • [Settings](#settings) • [Use it from Go](#use-it-from-go)

</div>

## Overview

`prosecheck` reviews writing before it goes out. Each check wraps one pinned, offline tool, reads plain text, Markdown or [report](https://github.com/astr4liteEx/report) records, and writes problem records as JSON Lines, so it sits in a shell pipeline like any filter. On a terminal it shows the problems with their source lines instead.

```sh
prosecheck all notes.md                    # every check at once
prosecheck spell notes.txt
prosecheck secrets < capture.log
prosecheck lint --diff README.md           # the fixes rumdl would make, as a diff
prosecheck redact < capture.log > shareable.log
{ report finding get --json --lines; report evidence get --json; } | prosecheck secrets | jq 'select(.kind == "problem")'
```

- **Built for pentest write-ups.** A word list of tools and protocols, a house style for findings, secret rules for NTLM, NetNTLM and Kerberos hashes, and no spelling hits inside hostnames or on tokens such as keys and hashes.
- **Never echoes a secret.** Messages give a masked preview (`q7Rz…(31 chars)`), and `spell` doesn't check token-shaped words (12 or more characters mixing letters and digits).
- **Offline and isolated.** Nothing leaves the machine except `prosecheck setup`'s downloads. Each backend runs in a throwaway folder with a scrubbed environment, so no `.vale.ini`, `.rumdl.toml`, `.gitleaksignore` or `GITLEAKS_*` variable changes what it reports.
- **A library too.** The checks are Go packages; report's stock plugins ([report-plugins](https://github.com/astr4liteEx/report-plugins)) are thin adapters over them.

## Checks

| Check | Backend | Finds | Level |
| --- | --- | --- | --- |
| `lint` | [rumdl](https://github.com/rvben/rumdl) 0.3.5 | Markdown problems (MD rules), with MD013, MD014, MD036, MD040, MD041 and MD043 off | warning |
| `spell` | [Harper](https://github.com/Automattic/harper) 3.3.0 | Spelling and grammar, en-GB by default, with a shipped pentest word list | warning |
| `style` | [Vale](https://vale.sh) 3.27.0 | Wording and house style: the shipped `report` style, or your own Vale styles | Vale's (error or warning) |
| `secrets` | [betterleaks](https://github.com/betterleaks/betterleaks) 1.10.1 | Keys, tokens, passwords in URLs, password hashes | error |

`lint` treats every document as Markdown. `spell` and `style` skip code and frontmatter in Markdown (but check the `title`), and check plain text whole. `secrets` scans everything, code included, since that is where pasted output hides credentials. A `gitleaks:allow` comment hides nothing; `secrets` warns about it (`secrets/inlineAllow`).

## Install

**From a release:** download `prosecheck_<version>_linux_<arch>.tar.gz` (`amd64` or `arm64`) from the [releases page](https://github.com/astr4liteEx/prosecheck/releases), check it against `SHA256SUMS`, and put `prosecheck` on your `PATH`.

**From source** (Go 1.27):

```sh
go install github.com/astr4liteEx/prosecheck/cmd/prosecheck@latest
```

**Then fetch the backends:**

```sh
prosecheck setup
```

`prosecheck setup` downloads each backend for your OS and arch, checks its sha256 against the [`versions`](versions) file, and installs it in `~/.local/share/prosecheck/backends/<name>-<version>/`. prosecheck looks for a backend in `$PROSECHECK_BACKENDS`, then that folder, then `PATH`.

A backend from `$PROSECHECK_BACKENDS` or `PATH` whose version differs from the pin is warning-only by default: it still runs, a warning problem named `<check>/backendVersion` is reported with the actual path and version, and `--strict` makes that warning exit 1. The pinned copy installed by `setup` never warns. `prosecheck version --json` reports each pin and, under `backend_status`, the actual path, found version and any error, so a run can be reproduced.

> [!IMPORTANT]
> prosecheck is developed, tested and packaged for Linux.

## Usage

```text
prosecheck all     [<file>...] [--only <check>,...] [--skip <check>,...]
prosecheck lint    [<file>...] [--diff]
prosecheck spell   [<file>...] [--dialect gb|us|au|ca|in] [--word <w>]... [--words <file>]...
prosecheck style   [<file>...] [--style <name>]... [--all]
prosecheck secrets [<file>...] [--hash] [--no-evidence]
prosecheck redact  [<file>] [--term <t>]... [--terms <file>]... [--host <h>]... [--dry-run]
prosecheck setup
prosecheck version [--json]
```

Every check also takes:

| Flag | Meaning |
| --- | --- |
| `--input auto\|text\|markdown\|records` | How to read the input. `auto` (the default) reads `.md` files as Markdown, `.jsonl` as records, other files as text, and stdin as records when it starts with `{`, else by `--name`'s extension, else as text. |
| `--name <path>` | The path problems give for stdin (default `-`). |
| `--config <file>` | A settings file laid over the user's. |
| `--disable <rule>`, `--enable <rule>` | Turn a rule off, or a shipped-off rule back on. Repeatable. |
| `--strict` | Warnings make the exit code 1 too, including a backend-version warning. |

`prosecheck all` runs every check on one read of the input, in parallel, and reports them together in the order lint, spell, style, secrets. It takes the common flags and those of spell and style, plus `--no-evidence`; `--diff`, `--hash` and style's `--all` stay with their own checks. Rule flags name the check: `--disable spell/SpellCheck`. `--only` and `--skip` take check names. A check that can't run (its backend missing, say) doesn't stop the others; the run then exits 3 after reporting theirs. A spelling or style problem on a secret the secrets check found is left out, since the secrets problem covers it and Harper would echo the secret in its message.

`prosecheck redact` isn't a check: it writes its input (one file or stdin, read as text) to stdout with every secret the secrets rules find masked as `[REDACTED:<rule>]`, for sharing a log or a capture: `prosecheck redact < capture.log > shareable.log`. Only the secret is replaced, not the text around it, and allowed values are masked too. `--term` and `--terms` (one per line) replace client names, matched as whole words in any case, with `[CLIENT]`; `--host` renames a host, IP or range (`host-1`, `ip-1`, `net-1`), its subdomains and the IPs in a range included. `--dry-run` reports each change as a problem instead, with a secret shown only as a masked preview. Settings: `redact.terms` (a string, or `{term, label}`) and `redact.hosts`. report-redact does the same to an assembled report report and its evidence.

`lint --diff` prints the fixes rumdl would make as one unified diff and changes nothing. `spell --word` and `--words` accept words for this run. `style --style` replaces the list of styles, and `--all` adds Vale's suggestions. `secrets --hash` prints each secret's SHA-256, place, rule and preview instead of problems, for the allow list.

Each check, given `--describe` alone, prints one line of JSON describing itself (summary, usage, version), so tools that chain programs can discover it.

## Input

- **Text and Markdown**: the files given, else stdin. Problems name the path as given.
- **Chaining**: each check passes report records through, so `report finding get --json --lines | prosecheck spell | prosecheck style` checks the findings twice over. A chain of plain files doesn't work: `prosecheck lint a.md | prosecheck spell` hands spell only lint's problem records, and it says there is nothing to check. Use `prosecheck all a.md`.
- **report records**: a stream from `report finding get --json --lines` and `report page get --json --lines` (the files they name are checked, with their titles), plus `report evidence get --json` (image captions for `spell`; text evidence for `secrets`, up to 10 MiB each, images skipped). Problems carry the record's report-relative `path` and `rev`, so report and report-tui can act on them. A finding read without `--lines` names no file and is skipped with a notice. Every record passes through to stdout unchanged, before the problems; a line that isn't a record is reported and dropped, and the run exits 1.

## Memory and limits

prosecheck reads every file and stdin whole: there is no streaming or per-line truncation. The whole run (all files and stdin together, plus the files a finding or page record names) is limited by `limits.max_input`, 64 MiB by default; a larger input exits 3 with its size and the limit, not an out-of-memory kill and not a shortened document. Text evidence files are separately capped at 10 MiB each (`secrets.MaxEvidence`) and are not counted against `limits.max_input`; images are not read.

The terminal view holds every problem until `Flush`, and `all` holds each check's result before merging them in the fixed lint, spell, style, secrets order, so peak memory is the input plus each backend's staged copy. The backend processes are the large cost; `all` runs four of them in parallel over one read of the input.

## Output

Output follows report's. Each problem is a JSON Lines [`problem` record](https://github.com/astr4liteEx/report/blob/main/schema/problem.schema.json) (report's kind) on stdout, unless stdout is a terminal, and one line on stderr:

```text
{"kind":"problem","path":"-","line":1,"column":12,"rule":"spell/SpellCheck","level":"warning","message":"Did you mean to spell `recieved` this way?","command":"prosecheck","suggestions":["received","receive","relieved"],"end_column":19}
prosecheck: -:1:12: warning: Did you mean to spell `recieved` this way? [spell/SpellCheck]
```

When stderr is a terminal, the problems are shown instead as report shows them, sorted by place, in the terminal's own colours (none under `NO_COLOR`), with totals:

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

Rules are the backend's own names prefixed with the check: `lint/MD033`, `spell/SpellCheck`, `style/report.Terms`, `secrets/generic-api-key`, plus `secrets/inlineAllow` and `secrets/evidenceTooLarge`. The public grammar is `<surface>/<id>`; the two documented exceptions are `input` (a malformed input line, where no check ran) and `redact/<secret-rule|term|host>` (a `redact --dry-run` change). Settings and filters may keep using the full name or the short id, so existing filters do not change. The `secrets` package exports its own rule IDs with `secrets.OwnRules()`; hosts should take the set from there instead of copying `inlineAllow` and `evidenceTooLarge`. Columns are 1-based bytes.

## Settings

`~/.config/prosecheck/config.yaml` (`$XDG_CONFIG_HOME/prosecheck/`), then a `--config` file over it, then flags. An unknown key is an error, so a typo never passes silently.

```yaml
strict: false
limits:
  max_input: 67108864       # bytes; raise for a larger whole input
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
  styles: [report, Acme]      # folders in ~/.config/prosecheck/styles/
  disable: [report.Absolutes]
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

A team style is a plain Vale style folder in `~/.config/prosecheck/styles/<Name>/`. One named `report` is ignored with a notice, since the shipped style always wins.

`limits.max_input` is the whole-input guard in bytes (default 67108864, 64 MiB); raise it for a larger legitimate report, or split the input. The default is written in `runner.DefaultMaxInput`.

## Privacy and temporary files

Each backend call gets a throwaway folder under `$TMPDIR` (or the system temporary folder), named `prosecheck-<backend>-*` with mode `0700`. The check's staged text lives under `work/in/<n>.md` or `work/in/<n>.txt` with mode `0600`, and the backend's `HOME`, XDG folders and `TMPDIR` are inside the same folder. A check that needs a real path for its rules (lint's relative-link check) passes the original file instead of a staged copy.

The folder is removed when the call returns, including after a backend error, a timeout or a backend killed by a signal, because cleanup is deferred. A `SIGKILL` of prosecheck itself, or a power loss, cannot run that cleanup and can leave the folder behind. prosecheck does not sweep old `prosecheck-*` folders at startup: a sweep could delete a live run of another process. Remove stale folders yourself when you know no run is active.

`redact --dry-run` is not a sanitized artifact: it prints each host name in full (that is what makes the mapping reviewable) and a term only as its length, while a secret stays a masked preview. Treat dry-run output as sensitive and do not share it as if it were redacted text.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | No errors (warnings don't count unless strict) |
| 1 | An error-level problem, a warning under `--strict`, or a malformed input line |
| 2 | Usage error |
| 3 | Couldn't check: a backend missing or failing, an unusable setting, unreadable input |

## Use it from Go

The checks are packages (`lint`, `spell`, `style`, `secrets`) taking `[]*doc.Doc` and returning report `sdk.Problem`s with short rule names; `backend` finds and runs the pinned backends. `runner` is the shared execution path: it finds the backend, turns a pin mismatch into `<check>/backendVersion`, runs a check and prefixes its rules, so the command and a host plugin report the same problems. `rules` defines the public `<surface>/<id>` grammar and its `input` and `redact/...` exceptions, and `secrets.OwnRules()` exports the two secret rules prosecheck owns. report's stock plugins (report-lint, report-spag, report-style, report-secrets) are built on them.

## Development

```sh
scripts/check.sh               # what CI runs: fetches the backends into .cache/data, then gofmt, vet and the tests
scripts/release.sh --snapshot  # builds Linux archives into dist/
scripts/install.sh --bin-dir ~/bin
```

The release and install scripts use a sibling `chainkit` checkout, or the
directory named by `CHAINKIT_DIR`. The install script builds from this tree;
the archive's `bash install.sh --bin-dir DIR` installs its prebuilt binary.

The tests fail rather than skip without a backend under `CI=true`. A change to what a check finds shows in [report-plugins](https://github.com/astr4liteEx/report-plugins)' golden files too.
