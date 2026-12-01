package decide_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"math"
	"reflect"
	"testing"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/decidetest"
)

const invoice = "ACME SA\nInvoice 2026-117\nTotal due: 1 234,50 EUR\nPay before 03/04/2026 (day/month/year)"

func invoiceRequest() *decide.Request {
	req := decide.NewRequest(invoice)
	decide.Ask(req, "payee", decide.Text("Who issued the invoice?"))
	decide.Ask(req, "total", decide.Number("How much is due?"))
	decide.Ask(req, "due", decide.Date("By when must it be paid?"))
	decide.Ask(req, "vat", decide.Number("How much VAT is charged?"))
	return req
}

func decodeWith(t *testing.T, req *decide.Request, body []byte) *decide.Response {
	t.Helper()
	resp, err := decide.DecodeResponse(body, req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func checkedAt(t *testing.T, p *decide.Position, path string, start, end int) {
	t.Helper()
	if !p.Checked() || p.Failed() {
		t.Fatalf("position %+v: want checked", p)
	}
	if p.Path != path || p.Start != start || p.End != end {
		t.Fatalf("position %+v: want %q [%d, %d)", p, path, start, end)
	}
}

func failedAt(t *testing.T, p *decide.Position, path string) {
	t.Helper()
	if !p.Failed() || p.Checked() {
		t.Fatalf("position %+v: want failed", p)
	}
	if p.Path != path || p.Start != 0 || p.End != 0 {
		t.Fatalf("position %+v: want path %q and no offsets", p, path)
	}
}

func TestLiquidValueAnswers(t *testing.T) {
	resp := decodeWith(t, invoiceRequest(), decidetest.ReadFile(t, "liquid_values_response.json"))

	payee := resp.Answers["payee"].(*decide.TextAnswer)
	if *payee.Value != "ACME SA" || *payee.Found != 0.986 || payee.Missing() {
		t.Fatalf("payee: %+v", payee)
	}
	checkedAt(t, payee.Position, "", 0, 7)

	total := resp.Answers["total"].(*decide.NumberAnswer)
	if *total.Value != 1234.5 || total.Unit != "EUR" || total.AsWritten != "1 234,50 EUR" {
		t.Fatalf("total: %+v", total)
	}
	checkedAt(t, total.Position, "", 36, 48)

	due := resp.Answers["due"].(*decide.DateAnswer)
	if *due.Value != "2026-04-03" || due.AsWritten != "03/04/2026" {
		t.Fatalf("due: %+v", due)
	}
	checkedAt(t, due.Position, "", 60, 70)
	if invoice[due.Position.Start:due.Position.End] != "03/04/2026" {
		t.Fatal("due: offsets do not index the state")
	}

	vat := resp.Answers["vat"].(*decide.NumberAnswer)
	if !vat.Missing() || vat.Value != nil || vat.Position != nil || vat.AsWritten != "" || vat.Extra != nil {
		t.Fatalf("vat: %+v", vat)
	}
}

// A passage under 50% Found is not in the state, so decoding drops it, as
// a missing value has no value.
func TestSpansDropPassagesUnderHalf(t *testing.T) {
	state := "Call Rachel or Sam."
	req := decide.NewRequest(state)
	decide.Ask(req, "names", decide.Spans("Every name."))
	body := `{"answers":{"names":{"type":"spans","spans":[
		{"text":"Rachel","span":[5,11],"found":0.9},
		{"text":"Sam","span":[15,18],"found":0.1}],"count":2}}}`
	resp := decodeWith(t, req, []byte(body))
	a := resp.Answers["names"].(*decide.SpansAnswer)
	if len(a.Passages) != 1 || a.Passages[0].Text != "Rachel" || !a.Passages[0].Position.Checked() {
		t.Fatalf("passages = %+v, want only Rachel", a.Passages)
	}
	// The provider's count included the dropped passage; the JSON counts
	// the kept one.
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Count int }
	if err := json.Unmarshal(b, &out); err != nil || out.Count != 1 {
		t.Fatalf("count = %d, want 1: %s", out.Count, b)
	}
}

func TestLiquidSpansAnswer(t *testing.T) {
	state := "Patient Rachel Kim (DOB 1984-02-11) called from 415-555-0142 about her refill. Email: rkim@example.com."
	req := decide.NewRequest(state)
	decide.Ask(req, "pii", decide.Spans("Every piece of personal data."))
	resp := decodeWith(t, req, decidetest.ReadFile(t, "liquid_spans_response.json"))

	pii := resp.Answers["pii"].(*decide.SpansAnswer)
	if len(pii.Passages) != 4 || pii.AtLeast {
		t.Fatalf("pii: %+v", pii)
	}
	for _, p := range pii.Passages {
		if !p.Position.Checked() || state[p.Position.Start:p.Position.End] != p.Text {
			t.Errorf("passage %q: position %+v", p.Text, p.Position)
		}
	}
	if *pii.Passages[3].Found != 0.813 {
		t.Errorf("found: %v", *pii.Passages[3].Found)
	}
	if _, ok := pii.Extra["presence"]; !ok {
		t.Error("presence not kept in Extra")
	}
}

func TestPositionNonASCII(t *testing.T) {
	state := "🎉 Ünïcode: Zoë"
	req := decide.NewRequest(state)
	decide.Ask(req, "name", decide.Text("Whose name?"))
	decide.Ask(req, "bytes", decide.Text("Whose name, counted in bytes?"))
	resp := decodeWith(t, req, []byte(`{"answers": {
		"name":  {"type": "text", "text": "Zoë", "span": [11, 14], "found": 0.9},
		"bytes": {"type": "text", "text": "Zoë", "span": [16, 20], "found": 0.9}}}`))

	name := resp.Answers["name"].(*decide.TextAnswer)
	checkedAt(t, name.Position, "", 16, 20)
	if state[16:20] != "Zoë" {
		t.Fatal("bad test")
	}
	// Offsets in bytes hold other text, so the nearest occurrence is taken.
	checkedAt(t, resp.Answers["bytes"].(*decide.TextAnswer).Position, "", 16, 20)

	// MarshalJSON writes the provider's span in code points, not bytes.
	b, err := json.Marshal(name)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"text","text":"Zoë","span":[11,14],"found":0.9}`; string(b) != want {
		t.Fatalf("got %s, want %s", b, want)
	}
}

func TestPositionOutOfRange(t *testing.T) {
	req := decide.NewRequest("short")
	decide.Ask(req, "a", decide.Text("?"))
	// Offsets past the end fall back to the text's occurrence.
	for _, span := range []string{`[0, 6]`, `[9, 12]`} {
		resp := decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "short", "span": `+span+`, "found": 1}}}`))
		checkedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "", 0, 5)
	}
	for _, span := range []string{`[3, 1]`, `[0]`} {
		resp := decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "short", "span": `+span+`, "found": 1}}}`))
		failedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "")
	}
	resp := decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "long", "span": [0, 4], "found": 1}}}`))
	failedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "") // not in the state
	resp = decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "", "span": [5, 5], "found": 1}}}`))
	failedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "")
}

type customer struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

func TestPositionObjectState(t *testing.T) {
	// Sent as {"customer": {"name": ..., "id": ...}, "total": 12}, in field
	// order. Rendered with 2-space indentation:
	//
	//	{
	//	  "customer": {
	//	    "name": "Zoë Ñúñez",
	//	    "id": "INV-2291"
	//	  },
	//	  "total": 12
	//	}
	state := struct {
		Customer customer `json:"customer"`
		Total    int      `json:"total"`
	}{customer{Name: "Zoë Ñúñez", ID: "INV-2291"}, 12}
	req := decide.NewRequest(state)
	for _, k := range []string{"surname", "id", "fallback", "wrong", "number", "nopath", "badpath"} {
		decide.Ask(req, k, decide.Text(k))
	}
	resp := decodeWith(t, req, []byte(`{"answers": {
		"surname":  {"type": "text", "text": "Ñúñez",    "span": [35, 40], "found": 1, "path": "/customer/name"},
		"id":       {"type": "text", "text": "INV-2291", "span": [54, 62], "found": 1, "path": "/customer/id"},
		"fallback": {"type": "text", "text": "2291",     "span": [0, 4],   "found": 1, "path": "/customer/id"},
		"wrong":    {"type": "text", "text": "INV-9999", "span": [54, 62], "found": 1, "path": "/customer/id"},
		"number":   {"type": "text", "text": "12",       "span": [79, 81], "found": 1, "path": "/total"},
		"nopath":   {"type": "text", "text": "INV-2291", "span": [54, 62], "found": 1},
		"badpath":  {"type": "text", "text": "INV-2291", "span": [54, 62], "found": 1, "path": "/customer/nope"}}}`))
	text := func(k string) *decide.Position { return resp.Answers[k].(*decide.TextAnswer).Position }

	checkedAt(t, text("surname"), "/customer/name", 5, 13) // "Zoë " is 5 bytes
	checkedAt(t, text("id"), "/customer/id", 0, 8)
	checkedAt(t, text("fallback"), "/customer/id", 4, 8) // a unique occurrence in the leaf
	failedAt(t, text("wrong"), "/customer/id")
	failedAt(t, text("number"), "/total")
	failedAt(t, text("nopath"), "")
	failedAt(t, text("badpath"), "/customer/nope")
}

func TestPositionEscapedLeaf(t *testing.T) {
	// {"note": "ACME a\nb ACME"} renders the note as "ACME a\nb ACME" with
	// the newline escaped, starting at code point 13. The second ACME is at
	// [23, 27) in the rendering and [9, 13) in the decoded string; the text
	// occurs twice, so the rendering mapping places it, or else the
	// occurrence nearest the provider's offset.
	req := decide.NewRequest(map[string]any{"note": "ACME a\nb ACME"})
	decide.Ask(req, "a", decide.Text("?"))
	resp := decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "ACME", "span": [23, 27], "found": 1, "path": "/note"}}}`))
	checkedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "/note", 9, 13)

	// [22, 26) cuts the second ACME one code point early, as a rendering
	// that differs a little would.
	resp = decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "ACME", "span": [22, 26], "found": 1, "path": "/note"}}}`))
	checkedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "/note", 9, 13)
	resp = decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "ACME", "span": [13, 17], "found": 1, "path": "/note"}}}`))
	checkedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "/note", 0, 4)
	resp = decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "ACNE", "span": [23, 27], "found": 1, "path": "/note"}}}`))
	failedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "/note") // not in the leaf
}

func TestPositionArrayState(t *testing.T) {
	// [\n  "a~b",\n  {\n    "x/y": "café au lait"\n  }\n]
	req := decide.NewRequest(json.RawMessage(`["a~b", {"x/y": "café au lait"}]`))
	decide.Ask(req, "a", decide.Text("?"))
	resp := decodeWith(t, req, []byte(`{"answers": {"a": {"type": "text", "text": "au", "span": [32, 34], "found": 1, "path": "/1/x~1y"}}}`))
	checkedAt(t, resp.Answers["a"].(*decide.TextAnswer).Position, "/1/x~1y", 6, 8)
}

func TestMissingAndUnreadable(t *testing.T) {
	req := decide.NewRequest("Total: 12,5O EUR")
	decide.Ask(req, "missing", decide.Number("VAT?"))
	decide.Ask(req, "unreadable", decide.Number("Total?"))
	missingJSON := `{"type":"number","number":7,"unit":null,"text":"7","span":[0,1],"found":0.2,"guess":7}`
	resp := decodeWith(t, req, []byte(`{"answers": {
		"missing": `+missingJSON+`,
		"unreadable": {"type": "number", "number": null, "unit": "EUR", "text": "12,5O EUR", "span": [7, 16], "found": 0.9}}}`))

	m := resp.Answers["missing"].(*decide.NumberAnswer)
	if !m.Missing() || m.Value != nil || m.AsWritten != "" || m.Position != nil {
		t.Fatalf("missing: %+v", m)
	}
	if len(m.Extra) != 4 { // number, text, span, guess
		t.Fatalf("missing Extra: %v", m.Extra)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"number","number":7,"unit":null,"text":"7","span":[0,1],"found":0.2,"guess":7}`; string(b) != want {
		t.Fatalf("missing round trip: got %s, want %s", b, want)
	}

	u := resp.Answers["unreadable"].(*decide.NumberAnswer)
	if u.Missing() || u.Value != nil || u.AsWritten != "12,5O EUR" || u.Unit != "EUR" {
		t.Fatalf("unreadable: %+v", u)
	}
	checkedAt(t, u.Position, "", 7, 16)
}

func TestExtractionRoundTrip(t *testing.T) {
	for _, name := range []string{"liquid_values_response.json", "liquid_spans_response.json"} {
		t.Run(name, func(t *testing.T) {
			in := decidetest.ReadFile(t, name)
			resp, err := decide.DecodeResponse(in, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := json.Marshal(resp)
			if err != nil {
				t.Fatal(err)
			}
			var want, got any
			if err := json.Unmarshal(in, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("round trip:\n got %s\nwant %s", out, in)
			}
		})
	}
}

func TestExtractionAbsentMembers(t *testing.T) {
	a, err := decide.DecodeAnswer([]byte(`{"type": "text", "text": "x", "confidence": 0.4}`))
	if err != nil {
		t.Fatal(err)
	}
	ta := a.(*decide.TextAnswer)
	if *ta.Value != "x" || ta.Found != nil || ta.Missing() || ta.Position != nil || string(ta.Extra["confidence"]) != "0.4" {
		t.Fatalf("%+v", ta)
	}
	if _, err := decide.DecodeAnswer([]byte(`{"type": "text", "found": "high"}`)); err == nil {
		t.Fatal("want a decode error for a string found")
	}
}

func TestExtractionQuestions(t *testing.T) {
	for _, tc := range []struct {
		q    decide.Question
		want string
	}{
		{decide.Text("Invoice number?"), `{"type":"text","instructions":"Invoice number?"}`},
		{decide.Number("Total?", decide.Unit("EUR")), `{"type":"number","instructions":"Total?","unit":"EUR"}`},
		{decide.Number("Total?"), `{"type":"number","instructions":"Total?"}`},
		{decide.Date("Due?"), `{"type":"date","instructions":"Due?"}`},
		{decide.Spans("PII?", decide.MaxSpans(16)), `{"type":"spans","instructions":"PII?","max":16}`},
	} {
		b, err := json.Marshal(tc.q)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Errorf("got %s, want %s", b, tc.want)
		}
		back, err := decide.DecodeQuestion(b)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(back, tc.q) {
			t.Errorf("decoded %#v, want %#v", back, tc.q)
		}
	}
	for _, n := range []int{-1, 65} {
		req := decide.NewRequest("x")
		decide.Ask(req, "s", decide.Spans("?", decide.MaxSpans(n)))
		if err := req.Validate(); !errors.Is(err, decide.ErrInvalidRequest) {
			t.Errorf("max %d: %v", n, err)
		}
	}
}

func TestExtractionValidation(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	nan := math.NaN()
	for _, tc := range []struct {
		name   string
		q      decide.Question
		answer string
		a      decide.Answer
		reason string
	}{
		{name: "found above 1", q: decide.Text("?"), answer: `{"type":"text","text":"x","found":1.5}`, reason: decide.ReasonOutOfRange},
		{name: "found below 0", q: decide.Date("?"), answer: `{"type":"date","found":-0.5}`, reason: decide.ReasonOutOfRange},
		{name: "span reversed", q: decide.Text("?"), answer: `{"type":"text","text":"x","span":[5,2],"found":1}`, reason: decide.ReasonOutOfRange},
		{name: "span length", q: decide.Text("?"), answer: `{"type":"text","text":"x","span":[1,2,3],"found":1}`, reason: decide.ReasonOutOfRange},
		{name: "number not finite", q: decide.Number("?"), a: &decide.NumberAnswer{Value: &nan, Found: f(1)}, reason: decide.ReasonNotFinite},
		{name: "too many passages", q: decide.Spans("?", decide.MaxSpans(1)),
			answer: `{"type":"spans","spans":[{"text":"a","found":1},{"text":"b","found":1}]}`, reason: decide.ReasonOutOfRange},
		{name: "passage found", q: decide.Spans("?"),
			answer: `{"type":"spans","spans":[{"text":"a","found":2}]}`, reason: decide.ReasonOutOfRange},
		{name: "valid", q: decide.Spans("?"), answer: `{"type":"spans","spans":[{"text":"a","span":[0,1],"found":1}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := tc.a
			if a == nil {
				var err error
				if a, err = decide.DecodeAnswer([]byte(tc.answer)); err != nil {
					t.Fatal(err)
				}
			}
			err := tc.q.(decide.AnswerValidator).ValidateAnswer(a)
			if tc.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			ae, ok := errors.AsType[*decide.AnswerError](err)
			if !ok || ae.Reason != tc.reason {
				t.Fatalf("got %v, want %s", err, tc.reason)
			}
		})
	}
}

// The source rule runs in SystemOne even when validation is off, and even
// when the transport decoded the response without its request.
func TestPositionsCheckedWithValidationOff(t *testing.T) {
	a, err := decide.DecodeAnswer([]byte(`{"type":"text","text":"ACME SA","span":[0,7],"found":0.99}`))
	if err != nil {
		t.Fatal(err)
	}
	if a.(*decide.TextAnswer).Position != nil {
		t.Fatal("a position without the request")
	}
	client, err := decide.NewClient(decide.WithValidation(false),
		decide.WithTransport(answering(map[string]decide.Answer{"payee": a})))
	if err != nil {
		t.Fatal(err)
	}
	req := decide.NewRequest(invoice)
	payee := decide.Ask(req, "payee", decide.Text("Who issued the invoice?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := payee.From(resp)
	if err != nil {
		t.Fatal(err)
	}
	checkedAt(t, got.Position, "", 0, 7)
}

func TestPositionsWithMediaAreNotGiven(t *testing.T) {
	srv := decidetest.NewServer(t, decidetest.AcceptMedia())
	client := srv.Client(t)
	srv.Answer("payee", decidetest.TextAnswer(invoice, "ACME SA"))
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}

	req := decide.NewRequest(invoice, decide.WithMedia(decide.Media{MIMEType: "image/png", Data: photo.Bytes()}))
	payee := decide.Ask(req, "payee", decide.Text("Who issued the invoice?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := payee.From(resp)
	if err != nil {
		t.Fatal(err)
	}
	if *got.Value != "ACME SA" || got.Position != nil {
		t.Fatalf("got %+v, want a value with no position", got)
	}
}

func TestDecidetestExtractionDefaults(t *testing.T) {
	srv := decidetest.NewServer(t)
	client := srv.Client(t)
	req := decide.NewRequest(invoice)
	total := decide.Ask(req, "total", decide.Number("Total?"))
	pii := decide.Ask(req, "pii", decide.Spans("PII?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := total.From(resp); err != nil || !a.Missing() {
		t.Fatalf("total: %+v, %v", a, err)
	}
	if a, err := pii.From(resp); err != nil || len(a.Passages) != 0 {
		t.Fatalf("pii: %+v, %v", a, err)
	}
}

func TestPositionNil(t *testing.T) {
	var p *decide.Position
	if p.Checked() || p.Failed() {
		t.Fatal("nil position is checked or failed")
	}
}
