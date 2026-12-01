# Extraction questions

**Status:** Proposed
**Date:** 2026-12-01
**Workflow:** Size L (public API, new concept, several components, hard to
reverse wire format). The PRD, this spec, and the implementation go in one
pull request, at the maintainer's request.
**PRD:** [docs/prds/extraction.md](../prds/extraction.md)

Decide asks judgment questions: yes or no, choice, and score. Decision-model
vendors now also read values from the state and find passages. This spec
adds those answers to Decide without giving up what makes it useful: every
value has a probability, and every position Decide reports has been checked
against the source.

The vendor facts and their links are in the PRD's Context. This spec covers
how Decide implements them. The first release has four types: `text`,
`number`, `date`, and `spans`. Estimates, boxes, and Perplexity are roadmap
items that wait for a user.

## Findings that shape the design

1. **Liquid implements the API Decide speaks.** `POST
   https://api.liquid.ai/decisions/v1/systemone` with `Authorization:
   Bearer`. The default `HTTPTransport` reaches it with a base URL change,
   and one request can mix judgment and value questions.
2. **Positions are code points, end excluded**, on Liquid ("counts Unicode
   code points of the state") and Clairic (per OpenRouter's docs;
   Cloudflare says "character offsets"). Liquid returns the quoted text.
   Clairic gives a span only for text answers, whose value is the quoted
   text; its number and date answers have no span, and their `guess` is
   the parsed value.
3. **Liquid positions on an object state count a rendering** "with 2-space
   indentation", plus a `path` naming the leaf string. Key order, escaping,
   and separators are not documented.
4. **Not found differs.** Liquid: `found` under 0.5 nulls the value, text,
   and span; a found value it cannot parse keeps text and span with a null
   value. Clairic: `p_null`, and the docs' example returns `span` and
   `guess` for a null `value`.
5. **Billing.** Liquid bills the state once per request. Clairic bills it
   once per pass; each `text` field takes its own pass; `usage.passes`
   counts them.
6. **Clairic is a different request.** `fields` instead of `questions`;
   no judgment types; `options.return_state_text` returns "the text that
   spans index into", which may not be the raw state. Its docs contradict
   themselves on truncation.
7. **Liquid warns that `spans` mixed with other questions** "can return
   fewer passages".

## Go API

Working names, matching Liquid's wire names; they get a naming review in
the PRD review.

```go
func Text(instructions any) *TextQuestion
func Number(instructions any, opts ...NumberOption) *NumberQuestion // Unit(s)
func Date(instructions any) *DateQuestion
func Spans(instructions any, opts ...SpansOption) *SpansQuestion   // MaxSpans(n)
```

```go
// Position is where a value or passage lies in the state.
type Position struct {
    Path  string // RFC 6901 pointer to the string holding it; "" for a string state
    Start int    // byte offsets into the state string, or into the string at Path;
    End   int    // set only when Checked reports true
    state positionState // checked, failed, or none
}

func (p *Position) Checked() bool // false for a nil Position
func (p *Position) Failed() bool  // the provider gave one and the check failed

type TextAnswer struct {
    Value    *string   // nil when missing
    Position *Position // nil when missing or not given
    Found    *float64  // nil when the provider gave none
    Extra    map[string]json.RawMessage
}

type NumberAnswer struct {
    Value     *float64 // nil when missing or unreadable
    Unit      string
    AsWritten string   // such as "1 234,50 EUR"
    Position  *Position
    Found     *float64
    Extra     map[string]json.RawMessage
}

type DateAnswer struct {
    Value     *string // ISO 8601, as the provider returned it
    AsWritten string
    Position  *Position
    Found     *float64
    Extra     map[string]json.RawMessage
}

// Passages under 0.5 Found are dropped when decoding.
type SpansAnswer struct {
    Passages []Passage
    AtLeast  bool // every slot was used; there may be more
    Extra    map[string]json.RawMessage
}

type Passage struct {
    Text     string
    Position *Position
    Found    *float64
}
```

Each value answer has `Missing() bool`: Found is set and under 0.5. A
value that is not missing but has a nil `Value` is unreadable. The quoted
text a position is checked against is `AsWritten`, or `Value` for a text
answer, or `Passage.Text`. `MarshalJSON` writes the wire form as received.

## The source rule

Runs in response decoding when the request is known, before validation,
so it runs with validation off too. For each answer with a span:

1. **Media.** If the request has media, every position is "not given".
2. **No span.** If the provider gave none, the position is "not given".
3. **String state.** Convert `[start, end)` from code points to byte
   offsets in the state string. Checked when `state[s:e]` equals the
   quoted text. Else, checked at the quoted text's occurrence nearest the
   vendor's start offset. Else failed.
4. **Object or array state.** Find the string at `path` in the state
   Decide sent (decoded from its marshaled JSON, so structs and maps
   work). Then:
   - Render the state with `json.MarshalIndent(v, "", "  ")` without HTML
     escaping, find the leaf's opening quote, and map the vendor offset to
     an offset in the leaf's decoded value. Checked when the substring
     equals the quoted text.
   - Else, checked at the quoted text's occurrence in the leaf nearest
     the vendor's offset, mapped through decide's rendering. When the
     vendor renders differently, as Python's `json.dumps` escapes
     non-ASCII, a text that occurs more than once may land on another
     occurrence.
   - Else failed. A `path` naming a number or boolean is failed.
5. A failed position keeps `Path` and has `Start` and `End` 0.

The spike (step 1) decides whether the rendering mapping in 4 is worth
keeping. It did not run in the first PR and is a follow-up.

## Providers

- **Liquid.** `backend.Liquid`, base URL `https://api.liquid.ai/decisions`,
  default model `d1.2`, CLI key `LIQUID_API_KEY`. No new package: the root
  transport sends the request unchanged. `decide models` uses
  `GET /v1/models`.
- **Clairic on Cloudflare.** `validate` accepts `clairic` and
  `clairic-flash`, rejects judgment types for them and extraction types
  for Clef. A translator maps `text`→`text`, `number`→`number` with
  `unit`, `date`→`date`, `spans`→`list` of `text` with `max_items`.
  Answers map back into Liquid's wire shape so the root types decode
  them: `found = 1 - p_null`; a text answer's value is its quoted text;
  number and date answers get no span; when `p_null` ≥ 0.5 the span and
  `guess` move to `Extra`. Original fields stay in `Extra`. `usage.passes`
  stays in `Usage.Extra`; `cloudflare.Passes(resp)` reads it.
- **OpenAI and Gemini** reject the new types in their translators with
  `errors.ErrUnsupported`. TypeSafe and Liquid share the root transport,
  and the root package knows no models, so `backend.NewClient` wraps the
  TypeSafe transport with the same check. A client built with
  `decide.NewClient` against TypeSafe gets the API's own error.

## CLI

- `internal/template` accepts the four types and their options (`unit`,
  `max`).
- A capability table beside the media one lists the question types each
  provider and model answers. It drives provider choice (PRD R-12), the
  UC-3 error, and the docs.
- A template with any value type sends a file's text, or a part's, as a
  string state, as decide already does for Clairic. Positions then count
  in the text alone, not in Liquid's undocumented rendering. Records go
  as objects. On Clairic, a record goes as decide's indented JSON, and
  its positions are "not given".
- `--model clairic` and `clairic-flash` select Cloudflare even when
  `LIQUID_API_KEY` is set. A model the table lists under one provider
  takes none of another provider's types.
- `combine` keeps value answers as raw JSON instead of decoding them into
  the judgment struct: the part with the highest Found wins, and `Spans`
  joins passages in file order. Positions are shifted by the part's
  start offset, which the splitter already knows.
- The item JSON gains `positions`: per question, `{state, start, end,
  line}` for a value, or a list for passages, in file byte offsets. A
  CRLF file's offsets count its `\r` bytes, from the line breaks each
  item's origin records. Runs store it, so `runs view` and flags read it
  without the request.
- Flag conditions: `missing`, `found < N%`, `unreadable`, `unchecked`,
  and comparisons on a number value. `judge` in `render.go` learns the
  new answers.
- Output: see PRD R-16.

## Steps

The steps are commits in one pull request.

0. **PRD and this spec.** Then a PRD review.
1. **Spike: positions on real responses.** `spikes/extraction-spans`:
   record Liquid and Clairic responses for non-ASCII strings, object
   states (including a number field), missing and unreadable values, and
   long states, and check the source rule against them. Needs a Liquid
   key and a Workers AI token. The recordings become `decidetest`
   fixtures. Not run in the first PR; a follow-up.
2. **Root types and the source rule.** Question and answer types,
   decoding, `Missing`, positions, `decidetest` fixtures, and `Example`
   tests.
3. **Liquid backend.** `backend.Liquid`, `--provider liquid`, `decide
   models`.
4. **Clairic on Cloudflare.** Validation, translation, `Passes`.
5. **CLI and templates.** Types in `template.json`, the capability table,
   parts, item positions, flags, output, `invoice-fields`, the demo, and a
   tape.

## Risks

- Liquid's rendering rules are undocumented. Files avoid them as string
  states; record positions may land on the nearest occurrence, not the
  vendor's.
- Clairic's span unit, `state_text`, and truncation are undefined or
  contradictory; the spike decides how much Decide trusts its spans.
- The TypeSafe SDKs drop Liquid's new answer types. Decide decodes answers
  itself, so it is not affected, but users comparing SDKs may be confused.
- Vendor names and fields are weeks old and moving. Keep translators thin
  and covered by recorded responses.
