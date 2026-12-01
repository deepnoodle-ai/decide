# Read values from the state, and show where each one came from

Status: Shipped in #127 (v0.6.0)
PR: #127  Updated: 2026-12-01
Tech spec: [docs/design/extraction.md](../design/extraction.md)

## Problem

decide asks judgment questions: is this invoice complete, which team owns
this ticket, how risky is this diff. The next question is usually a fact
from the same document: what is the invoice number, when is it due, which
clause sets the late fee. Today a decide user has two bad ways to get it.

- They ask a judgment question that names the fact ("Can the invoice
  number be read?") and then run a second tool to read it. The judgment
  and the value come from different models and can disagree.
- They build a `choice` from candidates that a regex found, as TypeSafe's
  "pre-parsed value extraction" cookbook does. That only works when a
  regex can find the candidates.

Decision-model vendors now read values directly. Liquid, Cloudflare's
Clairic, and Perplexity return the value and its position in the state.
They differ on everything else: request shape, offset units, how "not
found" looks, and billing. A Go developer who wants an invoice's due date
has to learn each vendor's shape, and nothing checks that a returned
position really holds the quoted text. A wrong position looks exactly like
a right one.

If we do nothing, decide stays judgment-only, and users who need values go
to a general LLM with structured outputs. That gives values with no
probability and no checked source.

## Context

**Our code.** Questions and answers are open types: `Question`,
`QuestionFor`, and `AnswerMaker` let a new type work with `Ask`, `Eval`,
and `Response` decoding without changes. `AnswerValidator.ValidateAnswer`
sees only the answer, not the state, so a check against the state must run
where the request is in hand (`validateResponse(req, resp)`). The default
`HTTPTransport` already speaks Liquid's API: `POST {base}/v1/systemone`
with `Authorization: Bearer`. The Cloudflare transport accepts only `clef`
and `clef-flash` and only `noul`, `choice`, and `score`. Templates allow
only those three types (`internal/template/template.go`), and flag
conditions are written for them (`internal/template/flag.go`).

The CLI splits a long file into parts and sends each part as its own
request. `combine` in `internal/cli/rollup.go` joins the parts' answers:
it decodes each into a struct with judgment fields only, then keeps the
part closest to a flag or averages them. Runs, the cache, and `--json`
store each answer as the provider returned it; the Claude Code plugin
reads `--json`. `invoice-check` judges invoice PDFs. `decide eval` is
designed (docs/design/eval.md) but not built.

**What the vendors offer** (primary docs, read 2026-12-01):

- **Liquid** ([d1](https://docs.liquid.ai/lfm/models/d1),
  [guide](https://docs.liquid.ai/api/guides/decisions)). `d1.2` and
  `d1.2-ultra` at `https://api.liquid.ai/decisions/v1/systemone`, which
  "implements TypeSafe's System One API". Adds `text`, `number` (optional
  `unit`), `date`, `spans` (optional `max`, 1–64), `number` with `range`,
  `box`, `boxes`, and multi-select `choice`. A value answers with the
  value, `text` as written, `span` `[start, end)` in Unicode code points,
  and `found`, a probability. Under 0.5 the value, text, and span are
  null. A value that is found but cannot be parsed keeps its text and
  span, with a null value. For an object state, positions count "the
  state as rendered with 2-space indentation", and each value has a
  `path`, the RFC 6901 pointer of the string it lies in. The rendering
  rules beyond indentation (key order, escaping) are not documented.
  Values only in an image are not found. State and media are billed once
  per request. A `spans` question mixed with others "can return fewer
  passages". The TypeSafe SDKs drop these answers.
- **Clairic** on Cloudflare Workers AI
  ([clairic](https://developers.cloudflare.com/workers-ai/models/clairic/)),
  in preview; `clairic-flash` is in early research preview. A `fields` map
  instead of `questions`, with 13 field types, and up to 4 images and 4
  PDFs. Text answers carry a `span` ("character offsets into state";
  OpenRouter's docs say code points). Number and date answers carry no
  span: their `guess` is the parsed value (`1080`, `2026-10-02`). `p_null`
  is the probability the value is absent. The docs' example returns a
  span for a null value. "Clairic answers each `text` field in its own
  pass... Every pass includes the full `state` and all images, so Clairic
  bills their tokens once per pass." The prose says the state is
  truncated to fit; the schema says "input is never truncated". It
  answers no judgment questions.
- **Perplexity**
  ([decisions](https://docs.perplexity.ai/docs/decisions/decisions.md)).
  `noul`, `choice`, `score`, and `locate`, which returns passages with
  "Unicode character offsets" and a `score` that is not described as a
  probability. `locate` needs a string state.
- **TypeSafe Jev 1.14**
  ([box](https://docs.typesafe.ai/primitives/box.md)). A `box` type that
  "is always a box", in a "Dreamer-ready" preview. No value or span types.
- **OpenAI and Gemini.** Judgment types only. Both send extraction to
  structured outputs.
- **OpenRouter** ([extractions](https://openrouter.ai/docs/guides/community/extractions.md)).
  `/api/alpha/extractions` takes Clairic's `fields` shape (9 of its types)
  for Clairic, Liquid, Perplexity, and others.

Reading a value and finding passages each have two or more vendors that
give a position and a probability of presence: Liquid and Clairic.

## Users and job

A Go developer or CLI user who already runs decide over documents, such as
invoices, tickets, contracts, and support emails. When a document passes a
check, they need its facts: the invoice number, the due date, the clause
behind a flag. They want each fact with how likely it is to be there and
where it is, so a person or a program can check it and so missing facts
can stop a pipeline.

The CLI user is often new to decide (see AGENTS.md). They run a built-in
template, read a table, and maybe add `--fail-on flagged` to CI.

## Concepts

- **Value.** One text, number, or date read from the state. It may be
  written differently from the value: `1 234,50 EUR` is the number 1234.5.
- **Passage.** One stretch of the state that matches a description, such
  as each penalty clause in a contract.
- **Position.** Where a value or passage lies in the state.
- **Checked position.** A position where decide found the quoted text in
  the state. A position is one of three things: checked, failed the check,
  or not given by the provider.
- **Found.** The probability that the value is in the state at all.
- **Missing.** Found is under 50%: there is no value and no position.
- **Unreadable.** The provider found the value but could not read it as a
  number or date. The text as written and its position are kept.

## Proposed API

Names follow Liquid's wire types. They are working names until the PRD
review.

```go
req := decide.NewRequest(invoiceText)
invoice := decide.Ask(req, "invoice", decide.Noul("Is this an invoice?"))
number := decide.Ask(req, "number", decide.Text("The invoice number"))
due := decide.Ask(req, "due", decide.Date("The payment due date"))
total := decide.Ask(req, "total", decide.Number("The total due", decide.Unit("EUR")))
fees := decide.Ask(req, "fees", decide.Spans("Each late fee or penalty clause"))

resp, err := client.SystemOne(ctx, req)
a, err := due.From(resp)
switch {
case a.Missing():
	// no value, no position
case a.Value == nil:
	fmt.Println("unreadable:", a.AsWritten)
default:
	fmt.Println(*a.Value, a.AsWritten) // "2026-04-03" "03/04/2026"
}
if p := a.Position; p.Checked() {
	fmt.Println(invoiceText[p.Start:p.End]) // "03/04/2026"
}
```

`Text`, `Number`, `Date`, and `Spans` each return their own question type
with their own answer type, so `Ask` infers a typed handle. The answer
fields are in the tech spec.

## Use cases

### UC-1: Read three values from an invoice email, in Go

A developer sends the text of an invoice email with a `Noul`, a `Text`, a
`Date`, and a `Number` question to Liquid in one request. Each value has
Found, the text as written, and a checked position. They slice the email
at each position to show the source next to the value. The total is
missing, so `Missing()` is true, the value is nil, and there is no
position.

### UC-2: Run the invoice-fields template from the CLI

```sh
export LIQUID_API_KEY=...
decide run invoice-fields invoices/*.txt
```

decide picks Liquid: it is the only provider that answers the template's
judgment and value questions in one request. One line per invoice shows
whether it is an invoice and each value with Found and its line, such as
`INV-2291  99%  line 3`. An invoice with no total is flagged `missing`.
`--fail-on flagged` exits 2 in CI. `--details` shows the quoted text when
it differs from the value.

### UC-3: The provider cannot answer extraction

```sh
decide run invoice-fields invoices/a.txt --provider openai
```

decide stops before any request: `invoice-fields reads values, and OpenAI
answers only yes-or-no, choice, and score questions`, with the hint
`Run it with --provider liquid, and set LIQUID_API_KEY`. Go code that
builds its client with `backend.NewClient` gets an error matching
`errors.ErrUnsupported`, before any network call.

### UC-4: Find every penalty clause in a contract

`Spans("Each late fee or penalty clause")` on Liquid returns each passage
with Found and a checked position. A user's template with only that
question shows the count and the first passage in the table, and every
passage in `--details`.

### UC-5: A long contract split into parts

A 900-line contract is sent in three parts. The late-fee clause is in the
second. The combined result keeps the second part's value, with its
position counted from the start of the file and its line in the file. The
value is missing only if every part misses it.

### UC-6: Read a value from a JSON record

The state is a JSON object, a CRM record. A `Text` answer has a position
with `Path` `/customer/phone`, counted in that string's value, so
`record.Customer.Phone[p.Start:p.End]` is the quoted text.

### UC-7: Text values on Clairic

A user runs their own template of `Text` and `Number` questions only
with `--model clairic`, which always means Cloudflare. Text values have checked
positions. Number values come back with Found and no position, and the
table says `no position` instead of a line. `--details` shows the number
of passes Clairic billed.

### UC-8: An image on Clairic

The user names a scanned invoice image and runs the template from UC-7.
Values come back with Found. No position is checked, because decide
holds no text to check it against. Before the run, decide says once
`Positions are not checked for image input.`

## Requirements

**Types and wire format**

- R-1: The root package adds question and answer types for `text`,
  `number`, `date`, and `spans`, with Liquid's wire names and fields.
  `MarshalJSON` on an answer writes the wire form as received.
- R-2: Each new question implements `QuestionFor` and `AnswerMaker`, so
  `Ask`, `Eval`, and decoding work unchanged.
- R-3: A value is missing when Found is under 0.5. It then has a nil
  value and no position on every provider. A vendor's span or guess for a
  missing value stays in `Extra`. A passage whose Found is under 0.5 is
  dropped, so a spans answer holds only passages that are in the state.
- R-4: A value that is not missing but has a null value is unreadable. It
  keeps the text as written and its position.
- R-5: Found is set only from a probability that the value is present:
  `found` on Liquid, `1 - p_null` on Clairic.

**Positions (the source rule)**

- R-6: A position is checked only when the quoted text equals the state
  there. For a string state, a position is byte offsets into that string.
  For an object or array state, it is a `Path` and byte offsets into the
  string at that path. decide converts vendor positions to these. When
  the vendor's offsets hold other text, decide takes the occurrence of
  the quoted text nearest to them. A position fails only when the text
  does not occur.
- R-7: A position is in one of three states: checked; failed the check;
  or not given, because the provider gave none, the input was media, or
  the state was a record that Clairic read as decide's JSON. A
  position that failed keeps its quoted text and has no offsets. Neither
  state fails the answer.
- R-8: decide checks positions whenever it decodes a response together
  with its request, including when validation is off.

**Providers**

- R-9: `backend.Liquid` and `--provider liquid` use
  `https://api.liquid.ai/decisions` with `LIQUID_API_KEY`. The default
  model is `d1.2`.
- R-10: The Cloudflare backend accepts `clairic` and `clairic-flash`,
  translates `text`, `number`, `date`, and `spans` to `fields` and the
  answers back, and keeps `usage.passes`.
- R-11: Through `backend.NewClient` and the CLI, a request with a type
  the provider does not answer fails before any network call, with an
  error matching `errors.ErrUnsupported` that names the type. decide
  never splits a request across calls.

**CLI and templates**

- R-12: `template.json` accepts the new types. For a template with any
  of them, the provider is `--provider`, then `DECIDE_PROVIDER`, then the
  first provider with a key set that answers every question type in it:
  Liquid, then Cloudflare's Clairic when every question reads a value.
  `--model clairic` or `clairic-flash` always means Cloudflare. With no
  such key, decide stops with the UC-3 error. Templates without them
  choose as today. Such a template sends a file's text as a string
  state, so positions count in the text alone. Records go as objects.
- R-13: decide writes each position's state, its offsets in the file, and
  its line beside the answers in its own item JSON (runs, `--json`), not
  inside the provider's answer, which stays as received.
- R-14: When a file is split into parts, a value takes the answer of the
  part with the highest Found, with positions counted from the start of
  the file; it is missing only when every part misses it. A `Spans`
  answer joins the passages of all parts in file order.
- R-15: Flag conditions add `missing`, `found < 80%` (any threshold),
  `unreadable`, and `unchecked` (a position that failed the check, not
  one never given), and numeric comparisons on a number value, such as
  `> 10000`.
- R-16: The table shows a value with its Found and line, such as
  `INV-2291  99%  line 3`; a missing value as `missing`; a value with no
  position with `no position`; passages as a count and the first
  passage. `--details` shows the quoted text when it differs from the
  value, every passage, and Clairic's passes. CSV has columns per
  question for the value, Found, and line.
- R-17: A built-in `invoice-fields` template, `each: file`, asks whether
  the text is an invoice and reads the invoice number, seller, total,
  currency, and due date, and flags a missing total or due date. It has
  no `Spans` question. The demo fixture and a tape show it.

## Not in scope

These wait on a user who needs them. Each is a roadmap item.

- `Estimate` (Liquid's `number` with `range`, Clairic's `estimate`). It
  predicts rather than reads, and Liquid says it is less reliable on free
  quantities.
- `Box` on Liquid and Jev. It needs a use case and images on Jev (#106).
- A Perplexity backend. `locate` gives positions but no probability of
  presence.
- Clairic-only types (`compute`, `forecast`, `duration`, `time`,
  `datetime`, `boolean`, `enum`, `object`, tables), Liquid's `boxes` and
  multi-select `choice`.
- Extraction on OpenAI and Gemini through structured outputs.
- Splitting a mixed request across calls or models.
- OpenRouter's extractions endpoint (roadmap: Gateways).
- Grading extraction in `decide eval`. It waits for eval itself.
- PDFs on Clairic. Clairic takes up to four PDFs, but the Cloudflare
  transport sends images only. A follow-up adds them.

## Decisions

- **Adopt Liquid's wire names.** Liquid extends the API decide already
  speaks, the default transport reaches it unchanged, and it answers
  judgment and value questions in one request. Rejected: Clairic's
  `fields` shape (a different request, and it answers no judgment
  questions); new decide-only names.
- **One Go type per answer shape.** Rejected: `Value(kind)` returning
  `any`, which loses the typed handle `Ask` exists for.
- **Byte offsets in Go, code points on the wire.** Go slices strings by
  byte. `MarshalJSON` and the stored answers keep the vendor's code
  points, because decide does not change provider output; decide's own
  item JSON adds file offsets and lines. Rejected: code points in Go
  (every caller converts), UTF-16 (no vendor uses it).
- **Object-state positions are relative to the string at `Path`.** The
  vendor's position counts a rendering whose rules are not documented; a
  position in the user's own value can be checked and used without it.
  When decide's rendering does not match the vendor's, it takes the
  quoted text's occurrence nearest the vendor's offset. Rejected:
  positions into a rendering decide would have to reproduce byte for
  byte.
- **The CLI sends a file's text as a string.** Positions in a string
  state are plain code points, so they need no rendering. The template's
  judgment questions no longer see the file's path. Rejected: an object
  state with `path` and `content`, whose positions depend on Liquid's
  rendering.
- **A failed check drops the offsets, not the answer.** The value may be
  right when the position is not. Templates can flag `unchecked`.
  Rejected: failing the answer.
- **Missing means Found under 50%, not a null value.** A found value that
  cannot be parsed is in the document; calling it missing sends the user
  looking for nothing. Rejected: `Missing` when the value is null.
- **`Found` is the Go name.** It is the wire field, and like `Noul` it
  names the probability after its event. Rejected: `PFound`, `Presence`.
- **`invoice-fields` asks the judgment and the values in one request.**
  That is the problem this PRD solves, so the flagship template shows
  it. It runs on Liquid only; Clairic users write a value-only template.
  Rejected: a value-only template beside `invoice-check`, which a user
  with two keys would run on two models.
- **No mixed-request splitting.** Splitting doubles cost on Clairic and
  hides which model answered what. The error names a provider that does
  answer.

## Success

- A Go program and `decide run invoice-fields` read five values from the
  demo invoices on Liquid, with every present value's position checked.
  In this PR, CI checks this against a fake Liquid server, not recorded
  responses.
- On Clairic, every present text value's position is checked, and number
  and date values show `no position`.
- Positions on non-ASCII and object states check on both vendors in a
  recorded spike. The spike did not run in this PR. It is a follow-up
  (see the [roadmap](../roadmap.md#extraction)), and its result may
  change R-6.
- No table or flag shows a missing value as present, or an unreadable
  value as missing.

## Risks and open questions

- **The spike did not run in this PR.** It needs a Liquid key and a
  Workers AI token. It is a follow-up, so the source rule has not been
  checked against real responses.
- **Liquid's rendering of object states is undocumented.** The CLI
  avoids it for files by sending text as a string. For records, decide
  maps offsets through its own rendering, then takes the nearest
  occurrence. When the text occurs more than once, that can be the wrong
  occurrence. The spike settles it, and records a value in a number
  field, which has no string to point into.
- **Clairic's span unit and `state_text` are undefined, and its docs
  contradict themselves on truncation.** The spike records non-ASCII and
  long requests with `return_state_text`.
- **Vendor shapes are weeks old.** Clairic is in preview. Translators stay
  thin and are tested against recorded responses.
- **The default provider, TypeSafe, answers no extraction.** A first-time
  user without a Liquid key gets the UC-3 error on `invoice-fields`. The
  hint names the key to set.
- **`invoice-fields` takes text.** any-input lets a user name a PDF, but
  Liquid does not read PDFs, and the Cloudflare transport does not send
  them to Clairic yet. A scanned image runs on Clairic with a value-only
  template (UC-8).
