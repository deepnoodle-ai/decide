---
title: Output formats
description: Print results as text, JSON, CSV, a Markdown report, or GitHub annotations.
---

`--format` chooses how `run`, `runs view`, and `runs resume` print results
on stdout. The summary still goes to stderr.

| `--format` | Prints |
| --- | --- |
| `text` (the default) | answers for people to read, as in [Reading the output](/reference/#reading-the-output) |
| `json` | one JSON line per item, with every probability; `--json` is short for this |
| `csv` | one row per item, for a spreadsheet |
| `md` | a Markdown report, for a pull request comment |
| `github` | an annotation for each flagged or matched item, for GitHub Actions |

```sh
decide runs view --format csv > results.csv
git diff main | decide run code-risk --each function --format md > report.md
```

A CSV row has the item's `source` and `status`, whether it was `flagged`
or `matched`, a column for each question, and any `error`. A question
that reads a value has three columns: the value, `_found`, and `_line`,
such as `total`, `total_found`, and `total_line`. Passages are joined with
` | `.

The Markdown report lists flagged, matched, and failed items first, and
collapses the rest.

With `--format github`, each flagged item becomes a warning on its file
and line in the pull request, or an error when `--fail-on` names it. The
job's summary page has the full report.
[Review pull requests](/tutorials/review-pull-requests/) has a workflow to
copy.

## Values

A question of type `text`, `number`, `date`, or `spans` reads from the
item. In the text output, each value is one line:

```text
invoices/northwind-0042.txt
  invoice   yes     97%
  number    NW-0042  99%  line 2
! total     missing
  due       2026-12-15  99%  line 15
```

| Shown as | Means |
| --- | --- |
| `INV-2291  99%  line 2` | the value, Found, and the line it starts on, checked against the file |
| `missing` | Found is under 50%: there is no value and no position |
| `unreadable "12O0,00"  95%  line 7` | found, but not readable as a number or date |
| `1080  98%  no position` | the provider gave no position, as Clairic does for numbers and dates |
| `position not in the text` | the provider gave a position, and the file holds other text there |
| `3 passages  "Late payments incur…"  line 12` | how many passages, and the first |

`--details` adds the text a number or date was read from, when it
differs from the value, such as `as written "1 234,50 EUR"`, every
passage with its Found and line, and on Clairic, how many passes it
billed. Positions in images and PDFs are not checked, since decide holds
no text to check them against; the run says so once.

In JSON, each answer stays as the provider sent it, with its offsets in
characters of the request. decide adds `positions` beside the answers:
for each value, an object, and for passages, a list of them.

```json
"positions": {
  "number": {"state": "checked", "start": 62, "end": 69, "line": 2},
  "total": {"state": "none"},
  "fees": [{"state": "checked", "start": 410, "end": 452, "line": 12}]
}
```

`state` is `checked`, `failed` (the file holds other text there), or
`none`. `start` and `end` are byte offsets in the file, end excluded, so
the file's bytes between them are the text as written; `line` counts
from 1. For a
record, `path` names the field the value is in, such as `/body`, and the
offsets count in that field. A file judged in parts gives the value of
the part with the highest Found, and joins the passages of every part.
