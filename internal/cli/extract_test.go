package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/backend"
	"github.com/deepnoodle-ai/decide/decidetest"
	"github.com/deepnoodle-ai/decide/internal/runs"
	"github.com/deepnoodle-ai/decide/internal/source"
	"github.com/deepnoodle-ai/decide/internal/template"
)

// fakeValue is a value a fake provider reads: the text as written, and
// for a number or date, the value read from it.
type fakeValue struct {
	text  string
	value any
	unit  string
	found float64 // 0 means 0.99
}

// demoInvoices are the values in demo/invoices, by a text that names each
// invoice. northwind-0042.txt has no total and no currency.
var demoInvoices = map[string]map[string]fakeValue{
	"Invoice number: INV-2291": {
		"number": {text: "INV-2291"}, "seller": {text: "Acme Supplies Ltd"},
		"total":    {text: "288.00 GBP", value: 288.0, unit: "GBP"},
		"currency": {text: "GBP"}, "due": {text: "14 November 2026", value: "2026-11-14"},
	},
	"invoice NW-0042": {
		"number": {text: "NW-0042"}, "seller": {text: "Northwind Print"},
		"due": {text: "2026-12-15", value: "2026-12-15"},
	},
	"Rechnungsnummer: 2026-117": {
		"number": {text: "2026-117"}, "seller": {text: "Müller & Söhne Bürobedarf GmbH"},
		"total":    {text: "1.232,84 €", value: 1232.84, unit: "EUR"},
		"currency": {text: "€"}, "due": {text: "03.12.2026", value: "2026-12-03"},
	},
}

// asciiQuote quotes s as Python's json.dumps does by default: every
// character past ASCII as a \u escape.
func asciiQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r < 0x20 || r > 0x7f:
			for _, u := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, `\u%04x`, u)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// liquidAnswer answers a question the way Liquid might: the value with its
// span in code points of the state. A string state is counted as it is.
// An object state, a flat record of strings, is counted in a rendering
// unlike decide's, as Python's json.dumps(state, indent=2) writes it, and
// the span is of the text's last occurrence in the member that holds it.
func liquidAnswer(t *testing.T, state any, q decide.Question, v fakeValue, ok bool) decide.Answer {
	t.Helper()
	typ := q.QuestionType()
	if !ok {
		return decidetest.MissingAnswer(q)
	}
	found := v.found
	if found == 0 {
		found = 0.99
	}
	wire := map[string]any{"type": typ, "text": v.text, "found": found}
	if s, isString := state.(string); isString {
		i := strings.Index(s, v.text)
		if i >= 0 {
			start := utf8.RuneCountInString(s[:i])
			wire["span"] = []int{start, start + utf8.RuneCountInString(v.text)}
		}
	} else {
		dec := json.NewDecoder(bytes.NewReader(state.(json.RawMessage)))
		if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
			t.Fatalf("state is not an object: %s", state)
		}
		rendered := "{"
		encoded := strings.Trim(asciiQuote(v.text), `"`)
		for i := 0; dec.More(); i++ {
			k, _ := dec.Token()
			val, _ := dec.Token()
			str, _ := val.(string)
			if i > 0 {
				rendered += ","
			}
			rendered += "\n  " + asciiQuote(k.(string)) + ": "
			if j := strings.LastIndex(asciiQuote(str), encoded); j >= 0 && strings.Contains(str, v.text) {
				start := len(rendered) + j // the rendering is ASCII, so bytes are code points
				wire["span"] = []int{start, start + len(encoded)}
				wire["path"] = "/" + k.(string)
			}
			rendered += asciiQuote(str)
		}
	}
	switch typ {
	case "number":
		wire["number"], wire["unit"] = v.value, v.unit
	case "date":
		wire["date"] = v.value
	}
	b, _ := json.Marshal(wire)
	a, err := decide.DecodeAnswer(b)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// fakeLiquid starts a fake Liquid server that reads the demo invoices, and
// points LIQUID_BASE_URL at it.
func fakeLiquid(t *testing.T, values map[string]map[string]fakeValue) *decidetest.Server {
	t.Helper()
	server := decidetest.NewServer(t, decidetest.WithAPIKey("liquid-test-key"), decidetest.WithResolvedModel("d1.2"))
	server.Respond(func(req *decide.Request) (*decide.Response, error) {
		text := ""
		switch s := req.State.(type) {
		case string:
			text = s
		case json.RawMessage:
			var obj struct {
				Content string `json:"content"`
			}
			json.Unmarshal(s, &obj)
			text = obj.Content
		}
		var vals map[string]fakeValue
		for name, v := range values {
			if strings.Contains(text, name) {
				vals = v
			}
		}
		answers := map[string]decide.Answer{}
		for key, q := range req.Questions {
			if q.QuestionType() == "noul" {
				p := 0.05
				if vals != nil {
					p = 0.97
				}
				answers[key] = decidetest.NoulAnswer(p)
				continue
			}
			v, ok := vals[key]
			answers[key] = liquidAnswer(t, req.State, q, v, ok)
		}
		return &decide.Response{Model: "d1.2", Answers: answers}, nil
	})
	t.Setenv("LIQUID_API_KEY", "liquid-test-key")
	t.Setenv("LIQUID_BASE_URL", server.URL)
	return server
}

// demoDir is the demo folder of the repository.
func demoDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../demo")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// R-12, R-13, R-16, R-17, UC-2: invoice-fields on the demo invoices, on a
// fake Liquid server reached through the real Liquid transport.
func TestInvoiceFieldsOnTheDemo(t *testing.T) {
	clearProviderEnv(t)
	t.Setenv("DECIDE_HOME", t.TempDir())
	invoices := filepath.Join(demoDir(t), "invoices")
	server := fakeLiquid(t, demoInvoices)

	out := runReal("run", "invoice-fields", invoices, "--fail-on", "flagged")
	if out.code != 2 {
		t.Fatalf("exit %d: %s", out.code, out.stderr)
	}
	contains(t, out.stderr, "Running invoice-fields on 3 files · liquid d1.2", "✓ 3 answered  ! 1 flagged",
		"Flagged: ", "northwind-0042.txt")
	lacks(t, out.stderr, "Positions are not checked")
	contains(t, out.stdout,
		"  invoice   yes     97%\n",
		"  number    INV-2291  99%  line 2\n",
		"  seller    Acme Supplies Ltd  99%  line 5\n",
		"  total     288 GBP  99%  line 15\n",
		"  currency  GBP     99%  line 15\n",
		"  due       2026-11-14  99%  line 17\n",
		"! total     missing\n",
		"  currency  missing\n",
		"  due       2026-12-15  99%  line 15\n",
		"  seller    Müller & Söhne Bürobedarf GmbH  99%  line 5\n",
		"  total     1232.84 EUR  99%  line 14\n",
		"  currency  €       99%  line 9\n",
		"  due       2026-12-03  99%  line 16\n")
	if n := len(server.Requests()); n != 3 {
		t.Fatalf("%d requests, want 3: one per invoice, judgment and values together", n)
	}
	// A template that reads values sends a file's text as a string, so
	// positions count in the text alone.
	for _, req := range server.Requests() {
		if _, ok := req.Request.State.(string); !ok {
			t.Fatalf("state %T, want the file's text", req.Request.State)
		}
	}

	// Answers from the cache get their positions as fresh ones do.
	out = runReal("run", "invoice-fields", invoices)
	contains(t, out.stderr, "18 answers from cache · 0 asked")
	contains(t, out.stdout, "  number    INV-2291  99%  line 2\n", "  currency  €       99%  line 9\n", "! total     missing\n")
	if n := len(server.Requests()); n != 3 {
		t.Fatalf("%d requests, want none from the second run", n-3)
	}

	// --details shows a value as written when it differs.
	out = runReal("runs", "view", "--details")
	contains(t, out.stdout, `as written "288.00 GBP"`, `as written "1.232,84 €"`, `as written "14 November 2026"`)
	lacks(t, out.stdout, `as written "INV-2291"`)

	// --json keeps each answer as the provider sent it, in code points of
	// the request, and adds positions in the file beside it.
	out = runReal("runs", "view", "--json")
	var checked int
	for _, line := range strings.Split(strings.TrimSpace(out.stdout), "\n") {
		var it struct {
			Source    string                     `json:"source"`
			Answers   map[string]json.RawMessage `json:"answers"`
			Positions map[string]runs.Positions  `json:"positions"`
		}
		if err := json.Unmarshal([]byte(line), &it); err != nil {
			t.Fatal(err)
		}
		file, err := os.ReadFile(filepath.Join(demoDir(t), it.Source))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := it.Positions["invoice"]; ok {
			t.Errorf("%s: a yes-or-no answer has a position", it.Source)
		}
		for key, pos := range it.Positions {
			var a struct {
				Text  *string `json:"text"`
				Span  []int   `json:"span"`
				Path  string  `json:"path"`
				Found float64 `json:"found"`
			}
			json.Unmarshal(it.Answers[key], &a)
			p := pos.Value
			if a.Found < 0.5 {
				if p == nil || p.State != runs.None || p.Start != nil {
					t.Errorf("%s %s: a missing value has position %+v", it.Source, key, p)
				}
				continue
			}
			if p == nil || p.State != runs.Checked || p.Start == nil || p.Path != "" || a.Path != "" || len(a.Span) != 2 {
				t.Fatalf("%s %s: position %+v, answer %s", it.Source, key, p, it.Answers[key])
			}
			if got := string(file[*p.Start:*p.End]); got != *a.Text {
				t.Errorf("%s %s: the file at %d:%d is %q, want %q", it.Source, key, *p.Start, *p.End, got, *a.Text)
			}
			if line := bytes.Count(file[:*p.Start], []byte("\n")) + 1; line != p.Line {
				t.Errorf("%s %s: line %d, want %d", it.Source, key, p.Line, line)
			}
			checked++
		}
	}
	if checked != 13 {
		t.Fatalf("%d checked positions, want 13", checked)
	}

	// CSV has the value, Found, and line of each value.
	out = runReal("runs", "view", "--format", "csv")
	rows, err := csv.NewReader(strings.NewReader(out.stdout)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	header := strings.Join(rows[0], ",")
	if !strings.Contains(header, "invoice,number,number_found,number_line,seller,seller_found,seller_line,total,total_found,total_line") {
		t.Fatalf("header = %s", header)
	}
	col := func(row []string, name string) string { return row[slices.Index(rows[0], name)] }
	for _, row := range rows[1:] {
		switch {
		case strings.HasSuffix(col(row, "source"), "acme-inv-2291.txt"):
			if col(row, "total") != "288" || col(row, "total_found") != "0.9900" || col(row, "total_line") != "15" || col(row, "flagged") != "false" {
				t.Errorf("acme row = %v", row)
			}
		case strings.HasSuffix(col(row, "source"), "northwind-0042.txt"):
			if col(row, "total") != "" || col(row, "total_found") != "0.0000" || col(row, "total_line") != "" || col(row, "flagged") != "true" {
				t.Errorf("northwind row = %v", row)
			}
		}
	}

	// Markdown names the missing total, in bold.
	out = runReal("runs", "view", "--format", "md")
	contains(t, out.stdout, "**missing**", "INV-2291 99% line 2", "**1 flagged**")
}

// UC-3 and R-12: a template that reads values picks a provider that
// answers it, or stops before any request and names the key to set.
func TestValueProviderChoice(t *testing.T) {
	values := `{"name":"fields","description":"d","each":"file","questions":{"total":{"type":"number","instructions":"The total"}}}`
	setupKeys := func(t *testing.T, keys ...string) *harness {
		clearProviderEnv(t)
		h := setup(t)
		h.write("invoice.txt", "Total: 10 EUR\n")
		h.write(".decide/templates/fields/template.json", values)
		for _, k := range keys {
			t.Setenv(k, "test-key")
		}
		return h
	}
	t.Run("no key", func(t *testing.T) {
		h := setupKeys(t)
		out := h.run("", "run", "invoice-fields", "invoice.txt")
		if out.code != 1 {
			t.Fatalf("exit %d", out.code)
		}
		contains(t, out.stderr, "invoice-fields reads values, which TypeSafe does not answer",
			"Set a key for Liquid, which does:", "export LIQUID_API_KEY=...", "add --dry-run")
		out = h.run("", "run", "fields", "invoice.txt")
		contains(t, out.stderr, "fields reads values, which TypeSafe does not answer", "Liquid", "export LIQUID_API_KEY=...",
			"Cloudflare", "export CLOUDFLARE_AUTH_TOKEN=... CLOUDFLARE_ACCOUNT_ID=...")
		if n := len(h.server.Requests()); n != 0 {
			t.Fatalf("%d requests sent", n)
		}
		// A dry run needs no key.
		out = h.run("", "run", "invoice-fields", "invoice.txt", "--dry-run")
		if out.code != 0 {
			t.Fatalf("dry run: exit %d: %s", out.code, out.stderr)
		}
		contains(t, out.stdout, "total  (with a number read from the item)", "flagged when the value is missing")
	})
	t.Run("a provider that does not read values", func(t *testing.T) {
		h := setupKeys(t, "OPENAI_API_KEY")
		for _, args := range [][]string{{"--provider", "openai"}, {"--provider", "openai", "--dry-run"}} {
			out := h.run("", append([]string{"run", "invoice-fields", "invoice.txt"}, args...)...)
			if out.code != 1 {
				t.Fatalf("%v: exit %d", args, out.code)
			}
			contains(t, out.stderr, "invoice-fields reads values, and OpenAI answers only yes-or-no, choice, and score questions",
				"Run it with --provider liquid, and set LIQUID_API_KEY")
		}
		t.Setenv("DECIDE_PROVIDER", "openai")
		out := h.run("", "run", "invoice-fields", "invoice.txt")
		contains(t, out.stderr, "and OpenAI answers only yes-or-no")
		t.Setenv("DECIDE_PROVIDER", "")
		out = h.run("", "run", "fields", "invoice.txt", "--provider", "typesafe")
		contains(t, out.stderr, "fields reads values, and TypeSafe answers only",
			"Run it with --provider liquid, and set LIQUID_API_KEY.\nOr run it with --provider cloudflare --model clairic")
		if n := len(h.server.Requests()); n != 0 {
			t.Fatalf("%d requests sent", n)
		}
	})
	t.Run("cloudflare", func(t *testing.T) {
		h := setupKeys(t, "CLOUDFLARE_AUTH_TOKEN", "CLOUDFLARE_ACCOUNT_ID")
		// Clairic answers no yes-or-no question, so invoice-fields needs Liquid.
		out := h.run("", "run", "invoice-fields", "invoice.txt")
		contains(t, out.stderr, "invoice-fields reads values, which TypeSafe does not answer", "Set a key for Liquid")
		out = h.run("", "run", "invoice-fields", "invoice.txt", "--provider", "cloudflare")
		contains(t, out.stderr, "invoice-fields reads values, and Cloudflare's clef answers only yes-or-no",
			"Run it with --provider liquid, and set LIQUID_API_KEY")
		out = h.run("", "run", "invoice-fields", "invoice.txt", "--provider", "cloudflare", "--model", "clairic")
		contains(t, out.stderr, "invoice-fields asks yes-or-no, choice, or score questions too, and Cloudflare's clairic answers only text, number, date, and spans questions")
		out = h.run("", "run", "fields", "invoice.txt", "--provider", "cloudflare", "--model", "clef")
		contains(t, out.stderr, "Run it with --model clairic, or --provider liquid, and set LIQUID_API_KEY")
		// A template of values only runs on Clairic.
		out = h.run("", "run", "fields", "invoice.txt")
		if out.code != 0 {
			t.Fatalf("exit %d: %s", out.code, out.stderr)
		}
		contains(t, out.stderr, "Running fields on 1 file · cloudflare clairic")
		out = h.run("", "run", "fields", "invoice.txt", "--provider", "cloudflare")
		contains(t, out.stderr, "· cloudflare clairic")
	})
	t.Run("liquid first", func(t *testing.T) {
		h := setupKeys(t, "CLOUDFLARE_AUTH_TOKEN", "CLOUDFLARE_ACCOUNT_ID", "LIQUID_API_KEY")
		for _, name := range []string{"fields", "invoice-fields"} {
			out := h.run("", "run", name, "invoice.txt")
			if out.code != 0 {
				t.Fatalf("%s: exit %d: %s", name, out.code, out.stderr)
			}
			contains(t, out.stderr, "· liquid d1.2")
		}
		// A judgment template chooses as before.
		out := h.run("", "run", "sentiment", "invoice.txt")
		contains(t, out.stderr, "· typesafe jev-1.16.0")
		// --model clairic means Cloudflare, even with a Liquid key set.
		for _, m := range []string{"clairic", "clairic-flash"} {
			out = h.run("", "run", "fields", "invoice.txt", "--model", m)
			if out.code != 0 {
				t.Fatalf("%s: exit %d: %s", m, out.code, out.stderr)
			}
			contains(t, out.stderr, "· cloudflare "+m)
		}
		// Liquid has no Clairic model, and borrows none of its types.
		out = h.run("", "run", "fields", "invoice.txt", "--provider", "liquid", "--model", "clairic")
		if out.code != 1 {
			t.Fatalf("exit %d", out.code)
		}
		contains(t, out.stderr, "clairic is a model of Cloudflare, not Liquid", "Run it with --provider cloudflare --model clairic")
	})
}

// The table of which question types each provider answers agrees with the
// transports: a type the table says a provider does not answer is
// rejected before anything is sent, and one it answers is sent.
func TestTypesTableMatchesTransports(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"test server"}`, http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	questions := map[string]decide.Question{
		"noul":   decide.Noul("q"),
		"choice": decide.Choice("q", decide.Option("a", "A"), decide.Option("b", "B")),
		"score":  decide.Score("q", "low", "high"),
		"text":   decide.Text("q"),
		"number": decide.Number("q"),
		"date":   decide.Date("q"),
		"spans":  decide.Spans("q"),
	}
	for _, pm := range [][2]string{{"typesafe", ""}, {"liquid", ""}, {"cloudflare", "clef"}, {"cloudflare", "clef-flash"},
		{"cloudflare", "clairic"}, {"cloudflare", "clairic-flash"}, {"openai", ""}, {"gemini", ""}} {
		provider, model := pm[0], pm[1]
		cfg := backend.Config{Provider: backend.Provider(provider), APIKey: "test-key", BaseURL: srv.URL, Model: model}
		if provider == "cloudflare" {
			cfg.AccountID = "acct"
		}
		client, err := backend.NewClient(cfg, decide.WithMaxRetries(0))
		if err != nil {
			t.Fatal(err)
		}
		for typ, q := range questions {
			req := decide.NewRequest("state")
			req.Questions["q"] = q
			_, err := client.SystemOne(context.Background(), req)
			want := answersAll(provider, cmpOr(model, defaultModels[provider]), []string{typ})
			if got := !errors.Is(err, errors.ErrUnsupported); got != want {
				t.Errorf("%s %s, %s: answers = %v, table says %v (%v)", provider, model, typ, got, want, err)
			}
		}
	}
}

// R-14 and UC-5: a file judged in parts keeps the value of the part with
// the highest Found, counted from the start of the file, joins passages in
// file order, and is missing only when every part misses.
func TestValuesInParts(t *testing.T) {
	clearProviderEnv(t)
	h := setup(t)
	t.Setenv("LIQUID_API_KEY", "test-key")
	defer func(n int) { source.MaxItemBytes = n }(source.MaxItemBytes)
	source.MaxItemBytes = source.StateRoom + len("contract.txt") + 40
	contract := "Clause 1. Delivery.\n\nClause 2. Late fee: 5%.\n\nClause 3. Penalty: 2%.\n\nClause 4. Law.\n"
	h.write("contract.txt", contract)
	h.write(".decide/templates/clauses/template.json", `{"name":"clauses","description":"d","each":"file","questions":{
		"fee": {"type":"text","instructions":"The late fee"},
		"court": {"type":"text","instructions":"The court"},
		"rate": {"type":"number","instructions":"The penalty rate"},
		"penalties": {"type":"spans","instructions":"Each fee or penalty clause"}},
		"flags": {"court": "missing"}}`)
	h.server.Respond(func(req *decide.Request) (*decide.Response, error) {
		state := req.State.(string)
		answers := map[string]decide.Answer{
			"court":     liquidAnswer(t, state, req.Questions["court"], fakeValue{}, false),
			"fee":       liquidAnswer(t, state, req.Questions["fee"], fakeValue{text: "Late fee: 5%", found: 0.3}, true),
			"rate":      liquidAnswer(t, state, req.Questions["rate"], fakeValue{}, false),
			"penalties": decidetest.MissingAnswer(req.Questions["penalties"]),
		}
		for _, clause := range []string{"Late fee: 5%", "Penalty: 2%"} {
			if strings.Contains(state, clause) {
				// A passage is placed like a text value.
				var p map[string]any
				located, _ := json.Marshal(liquidAnswer(t, state, decide.Text("?"), fakeValue{text: clause, found: 0.95}, true))
				json.Unmarshal(located, &p)
				delete(p, "type")
				b, _ := json.Marshal(map[string]any{"type": "spans", "spans": []any{p}, "count": 1, "at_least": false})
				answers["penalties"], _ = decide.DecodeAnswer(b)
			}
		}
		if strings.Contains(state, "Late fee: 5%") {
			answers["fee"] = liquidAnswer(t, state, req.Questions["fee"], fakeValue{text: "Late fee: 5%", found: 0.9}, true)
		}
		if strings.Contains(state, "Penalty: 2%") {
			answers["rate"] = liquidAnswer(t, state, req.Questions["rate"], fakeValue{text: "2%", value: 2.0}, true)
		}
		return &decide.Response{Answers: answers}, nil
	})
	out := h.run("", "run", "clauses", "contract.txt", "--json")
	if out.code != 0 {
		t.Fatalf("exit %d: %s", out.code, out.stderr)
	}
	contains(t, out.stderr, "1 judged in parts")
	var it struct {
		Parts     int                        `json:"parts"`
		Answers   map[string]json.RawMessage `json:"answers"`
		Positions map[string]runs.Positions  `json:"positions"`
		Where     map[string]string          `json:"where"`
	}
	if err := json.Unmarshal([]byte(out.stdout), &it); err != nil || it.Parts < 3 {
		t.Fatalf("item = %s (%v)", out.stdout, err)
	}
	at := func(p *runs.Position) string {
		if p == nil || p.Start == nil {
			return ""
		}
		return contract[*p.Start:*p.End]
	}
	fee := it.Positions["fee"].Value
	if at(fee) != "Late fee: 5%" || fee.Line != 3 || !strings.Contains(string(it.Answers["fee"]), `"found":0.9`) {
		t.Errorf("fee = %s at %+v", it.Answers["fee"], fee)
	}
	if rate := it.Positions["rate"].Value; at(rate) != "2%" || rate.Line != 5 {
		t.Errorf("rate at %+v", rate)
	}
	if court := it.Positions["court"].Value; court.State != runs.None || !strings.Contains(string(it.Answers["court"]), `"found":0`) {
		t.Errorf("court = %s at %+v", it.Answers["court"], court)
	}
	ps := it.Positions["penalties"].Passages
	var spans struct {
		Spans []struct {
			Text string `json:"text"`
		} `json:"spans"`
		Count int `json:"count"`
	}
	json.Unmarshal(it.Answers["penalties"], &spans)
	if spans.Count != 2 || len(ps) != 2 || spans.Spans[0].Text != "Late fee: 5%" || at(&ps[0]) != "Late fee: 5%" ||
		at(&ps[1]) != "Penalty: 2%" || ps[0].Line != 3 || ps[1].Line != 5 {
		t.Errorf("penalties = %s at %+v", it.Answers["penalties"], ps)
	}
	if !strings.HasPrefix(it.Where["fee"], "lines 3") {
		t.Errorf("where = %v", it.Where)
	}

	// The table shows the court missing and flagged, the passages counted,
	// and each line counted in the file.
	out = h.run("", "runs", "view", "--details")
	contains(t, out.stdout, "contract.txt  judged in", "! court      missing\n", "  fee        Late fee: 5%  90%  line 3\n",
		`  penalties  2 passages  "Late fee: 5%"  line 3`, `1. "Late fee: 5%"  95%  line 3`, `2. "Penalty: 2%"  95%  line 5`)
}

// R-15: each flag condition on values, read from the answers and the
// positions a run stores.
func TestValueFlags(t *testing.T) {
	clearProviderEnv(t)
	h := setup(t)
	t.Setenv("LIQUID_API_KEY", "test-key")
	h.write("a.txt", "Ref A-1\nTotal: 12O0,00\nDue soon\n")
	h.write(".decide/templates/checks/template.json", `{"name":"checks","description":"d","each":"file","questions":{
		"ref": {"type":"text","instructions":"?"},
		"ghost": {"type":"text","instructions":"?"},
		"total": {"type":"number","instructions":"?"},
		"big": {"type":"number","instructions":"?"},
		"small": {"type":"number","instructions":"?"},
		"due": {"type":"date","instructions":"?"},
		"none": {"type":"spans","instructions":"?"}},
		"flags": {"ref": "found < 80%", "ghost": "unchecked", "total": "unreadable", "big": "> 10000", "small": "> 10000", "due": "missing", "none": "missing"}}`)
	h.server.Respond(func(req *decide.Request) (*decide.Response, error) {
		state := req.State.(string)
		answers := map[string]decide.Answer{
			"ref":   liquidAnswer(t, state, req.Questions["ref"], fakeValue{text: "A-1", found: 0.7}, true),
			"big":   liquidAnswer(t, state, req.Questions["big"], fakeValue{text: "Ref", value: 12000.0}, true),
			"small": liquidAnswer(t, state, req.Questions["small"], fakeValue{text: "Ref", value: 9000.0}, true),
			"due":   liquidAnswer(t, state, req.Questions["due"], fakeValue{}, false),
			"none":  decidetest.MissingAnswer(req.Questions["none"]),
		}
		// The quoted text is nowhere in the file, so its position fails.
		ghost, _ := json.Marshal(map[string]any{"type": "text", "text": "Ghost", "span": []int{1, 6}, "found": 0.9})
		answers["ghost"], _ = decide.DecodeAnswer(ghost)
		total := liquidAnswer(t, state, req.Questions["total"], fakeValue{text: "12O0,00", value: nil}, true)
		answers["total"] = total
		return &decide.Response{Answers: answers}, nil
	})
	out := h.run("", "run", "checks", "a.txt")
	if out.code != 0 {
		t.Fatalf("exit %d: %s", out.code, out.stderr)
	}
	contains(t, out.stdout,
		"! ref    A-1     70%  line 1\n",
		"! ghost  Ghost   90%  position not in the text\n",
		`! total  unreadable "12O0,00"  99%  line 2`+"\n",
		"! big    12000   99%  line 1\n",
		"  small  9000    99%  line 1\n",
		"! due    missing\n",
		"! none   none found\n")
	// The flags read the stored positions, so runs view agrees.
	out = h.run("", "runs", "view", "--format", "csv")
	contains(t, out.stdout, ",true,", "Ghost,0.9000,")

	// templates show and the dry run describe the conditions in words.
	out = h.run("", "templates", "show", "checks")
	contains(t, out.stdout, "found is under 80%", "its position does not hold the text", "the value is found but unreadable",
		"the number is above 10000", "the value is missing")
}

// A record goes as an object, and a provider may count in a rendering
// unlike decide's. A text that occurs more than once is then placed at the
// occurrence nearest the provider's offset. A CRLF file's positions are
// byte offsets in the file as it is.
func TestPositionsInRecordsAndCRLFFiles(t *testing.T) {
	clearProviderEnv(t)
	h := setup(t)
	t.Setenv("LIQUID_API_KEY", "test-key")
	body := "Preis 5 € für Müller, Straße 4 — Summe 10 €"
	line, _ := json.Marshal(map[string]string{"id": "r1", "body": body})
	h.write("rows.jsonl", string(line)+"\n")
	h.write("bill.txt", "Ref A-1\r\nTotal: 12\r\nDue X-9\r\n")
	h.write(".decide/templates/sign/template.json", `{"name":"sign","description":"d","questions":{
		"currency": {"type":"text","instructions":"The currency of the sum"}}}`)
	h.server.Respond(func(req *decide.Request) (*decide.Response, error) {
		text := "€"
		if s, ok := req.State.(string); ok && strings.Contains(s, "X-9") {
			text = "X-9"
		}
		a := liquidAnswer(t, req.State, req.Questions["currency"], fakeValue{text: text}, true)
		return &decide.Response{Answers: map[string]decide.Answer{"currency": a}}, nil
	})
	type item struct {
		Answers   map[string]json.RawMessage `json:"answers"`
		Positions map[string]runs.Positions  `json:"positions"`
	}
	out := h.run("", "run", "sign", "rows.jsonl", "--json")
	if out.code != 0 {
		t.Fatalf("exit %d: %s", out.code, out.stderr)
	}
	var rec item
	if err := json.Unmarshal([]byte(out.stdout), &rec); err != nil {
		t.Fatalf("%s: %v", out.stdout, err)
	}
	p := rec.Positions["currency"].Value
	if want := strings.LastIndex(body, "€"); p == nil || p.State != runs.Checked || p.Path != "/body" || p.Start == nil || *p.Start != want {
		t.Fatalf("position %+v, want the last € at byte %d of /body; answer %s", p, want, rec.Answers["currency"])
	}

	out = h.run("", "run", "sign", "bill.txt", "--each", "file", "--json")
	if out.code != 0 {
		t.Fatalf("exit %d: %s", out.code, out.stderr)
	}
	var bill item
	if err := json.Unmarshal([]byte(out.stdout), &bill); err != nil {
		t.Fatalf("%s: %v", out.stdout, err)
	}
	p = bill.Positions["currency"].Value
	file := "Ref A-1\r\nTotal: 12\r\nDue X-9\r\n"
	if p == nil || p.Start == nil || file[*p.Start:*p.End] != "X-9" || p.Line != 3 {
		t.Fatalf("position %+v in a CRLF file", p)
	}
}

// UC-7 and UC-8: a value template on Clairic, through the real Cloudflare
// transport. Text values have checked positions; numbers have none; the
// state is the file's text; --details shows the passes Clairic billed. An
// image is sent with a note that positions are not checked.
func TestValuesOnClairic(t *testing.T) {
	clearProviderEnv(t)
	t.Setenv("DECIDE_HOME", t.TempDir())
	dir := t.TempDir()
	t.Chdir(dir)
	var states []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State any `json:"state"`
		}
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &body)
		states = append(states, body.State)
		text, _ := body.State.(string)
		start := utf8.RuneCountInString(text[:max(strings.Index(text, "INV-7"), 0)])
		answers := map[string]any{
			"number": map[string]any{"type": "text", "p_null": 0.01, "span": []int{start, start + 5}, "guess": "INV-7", "value": "INV-7"},
			"total":  map[string]any{"type": "number", "p_null": 0.02, "guess": 1080, "value": 1080},
		}
		result := map[string]any{"model": "clairic", "answers": answers, "usage": map[string]any{"input_tokens": 10, "output_tokens": 0, "passes": 2}}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": result})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CLOUDFLARE_AUTH_TOKEN", "cf-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "acct")
	t.Setenv("CLOUDFLARE_BASE_URL", srv.URL)
	os.MkdirAll(".decide/templates/fields", 0o755)
	os.WriteFile(".decide/templates/fields/template.json", []byte(`{"name":"fields","description":"d","each":"file","questions":{
		"number": {"type":"text","instructions":"The invoice number"},
		"total": {"type":"number","instructions":"The total"}}}`), 0o644)
	os.WriteFile("bill.txt", []byte("Grüße\nInvoice INV-7\nTotal 1080\n"), 0o644)

	out := runReal("run", "fields", "bill.txt", "--provider", "cloudflare", "--model", "clairic", "--details")
	if out.code != 0 {
		t.Fatalf("exit %d: %s", out.code, out.stderr)
	}
	if len(states) != 1 || states[0] != "Grüße\nInvoice INV-7\nTotal 1080\n" {
		t.Fatalf("Clairic got state %#v, want the file's text", states)
	}
	contains(t, out.stdout, "  number  INV-7   99%  line 2\n", "  total   1080    98%  no position\n", "Clairic billed 2 passes")

	os.WriteFile("scan.png", []byte(pngOf(t, 2, 2)), 0o644)
	out = runReal("run", "fields", "scan.png", "--provider", "cloudflare", "--model", "clairic")
	if out.code != 0 {
		t.Fatalf("image: exit %d: %s", out.code, out.stderr)
	}
	contains(t, out.stderr, "Positions are not checked for image input.")
	contains(t, out.stdout, "  number  INV-7   99%  no position\n")

	// A record goes as decide's indented JSON, which the user never sees,
	// so its positions are not given.
	os.MkdirAll(".decide/templates/rows", 0o755)
	os.WriteFile(".decide/templates/rows/template.json", []byte(`{"name":"rows","description":"d","questions":{
		"number": {"type":"text","instructions":"The invoice number"},
		"total": {"type":"number","instructions":"The total"}}}`), 0o644)
	os.WriteFile("bills.jsonl", []byte(`{"body":"Invoice INV-7"}`+"\n"), 0o644)
	out = runReal("run", "rows", "bills.jsonl", "--provider", "cloudflare", "--model", "clairic", "--json")
	if out.code != 0 {
		t.Fatalf("record: exit %d: %s", out.code, out.stderr)
	}
	if s, _ := states[len(states)-1].(string); !strings.Contains(s, `"body": "Invoice INV-7"`) {
		t.Fatalf("Clairic got state %#v, want the record as indented JSON", states[len(states)-1])
	}
	var rec struct {
		Positions map[string]runs.Positions `json:"positions"`
	}
	if err := json.Unmarshal([]byte(out.stdout), &rec); err != nil {
		t.Fatal(err)
	}
	if p := rec.Positions["number"].Value; p == nil || p.State != runs.None || p.Start != nil {
		t.Fatalf("record position %+v, want none", p)
	}
}

// A Clairic list item whose p_null is 0.9 is not a passage, so the CLI
// says none were found.
func TestSpansUnderHalfAreNotFoundOnClairic(t *testing.T) {
	clearProviderEnv(t)
	t.Setenv("DECIDE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answers := map[string]any{
			"fees": map[string]any{"type": "list", "value": []string{"Late fee"}, "spans": [][]int{{0, 8}}, "p_nulls": []float64{0.9}},
		}
		result := map[string]any{"model": "clairic", "answers": answers, "usage": map[string]any{"input_tokens": 10, "output_tokens": 0, "passes": 1}}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": result})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("CLOUDFLARE_AUTH_TOKEN", "cf-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "acct")
	t.Setenv("CLOUDFLARE_BASE_URL", srv.URL)
	os.MkdirAll(".decide/templates/fees", 0o755)
	os.WriteFile(".decide/templates/fees/template.json", []byte(`{"name":"fees","description":"d","each":"file","questions":{
		"fees": {"type":"spans","instructions":"Every fee"}}}`), 0o644)
	os.WriteFile("bill.txt", []byte("Late fee waived.\n"), 0o644)

	out := runReal("run", "fees", "bill.txt", "--provider", "cloudflare", "--model", "clairic", "--details")
	if out.code != 0 {
		t.Fatalf("exit %d: %s", out.code, out.stderr)
	}
	contains(t, out.stdout, "fees  none found")
	if strings.Contains(out.stdout, "Late fee") || strings.Contains(out.stdout, "passage") {
		t.Fatalf("output shows a passage under 50%%:\n%s", out.stdout)
	}
}

// The note about media names only the kinds the provider takes: Clairic
// reads images, and the Cloudflare transport rejects PDFs.
func TestMediaNoteNamesKindsTheProviderTakes(t *testing.T) {
	s, err := template.LoadBuiltin("invoice-fields")
	if err != nil {
		t.Fatal(err)
	}
	found := newTally()
	found.units[source.UnitPDF], found.units[source.UnitImage] = 1, 1
	if got := mediaNote(s, found, "cloudflare"); got != "Positions are not checked for image input." {
		t.Errorf("cloudflare: %q", got)
	}
	if got := mediaNote(s, found, "liquid"); got != "" {
		t.Errorf("liquid: %q", got)
	}
}

// A template that reads values from media files runs only on a provider
// that takes the files and answers every question: Cloudflare's Clairic
// for images with only value questions, and none otherwise. Hints name
// only such providers, and Liquid, which reads text only, is not chosen.
func TestValueTemplatesOnMedia(t *testing.T) {
	clearProviderEnv(t)
	t.Setenv("DECIDE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	write := func(name, input, questions string) {
		os.MkdirAll(".decide/templates/"+name, 0o755)
		os.WriteFile(".decide/templates/"+name+"/template.json", []byte(`{"name":"`+name+`","description":"d",`+input+`"questions":{`+questions+`}}`), 0o644)
	}
	write("img-values", `"input":"image",`, `"who":{"type":"text","instructions":"Who?"}`)
	write("img-mixed", `"input":"image",`, `"ok":{"type":"noul","instructions":"Readable?"},"who":{"type":"text","instructions":"Who?"}`)
	write("img-spans", `"input":"image",`, `"pii":{"type":"spans","instructions":"Names"}`)
	write("img-judge", `"input":"image",`, `"ok":{"type":"noul","instructions":"Is this a receipt?"}`)
	write("pdf-values", `"input":"pdf",`, `"who":{"type":"text","instructions":"Who?"}`)
	write("text-values", ``, `"who":{"type":"text","instructions":"Who?"}`)
	os.WriteFile("scan.png", []byte(pngOf(t, 2, 2)), 0o644)
	os.WriteFile("doc.pdf", []byte("%PDF-1.4\n"), 0o644)

	tests := []struct {
		name, liquid string
		cloudflare   bool
		openai       bool
		args         []string
		want         []string
		not          []string
	}{
		{name: "image values, no key", args: []string{"img-values", "scan.png"},
			want: []string{"Set a key for Cloudflare, which does:"}, not: []string{"OpenAI", "Gemini"}},
		{name: "image values, a Liquid key", liquid: "lq", args: []string{"img-values", "scan.png"},
			want: []string{"img-values reads values from images, which Clairic can do through Cloudflare or Mobius", "Set a key for Cloudflare, which does:"},
			not:  []string{"TypeSafe"}},
		{name: "image values on OpenAI", args: []string{"img-values", "scan.png", "--provider", "openai"},
			want: []string{"Run it with --provider cloudflare --model clairic"}, not: []string{"liquid", "Liquid"}},
		{name: "image values on Liquid", args: []string{"img-values", "scan.png", "--provider", "liquid"},
			want: []string{"img-values reads values from images, which Clairic can do through Cloudflare or Mobius"}, not: []string{"LIQUID_API_KEY"}},
		{name: "image values on another Cloudflare model", cloudflare: true, args: []string{"img-values", "scan.png", "--model", "llava"},
			want: []string{"Run it with --model clairic"}, not: []string{"liquid", "LIQUID", "set"}},
		{name: "image passages", args: []string{"img-spans", "scan.png"},
			want: []string{"img-spans finds passages in images, which Clairic can do through Cloudflare or Mobius"}},
		{name: "image, mixed questions", args: []string{"img-mixed", "scan.png"},
			want: []string{"img-mixed asks yes-or-no, choice, or score questions and reads values from images, and no provider does both", "Split the template"}},
		{name: "image mixed, dry run", args: []string{"img-mixed", "scan.png", "--dry-run"},
			want: []string{"img-mixed asks yes-or-no, choice, or score questions and reads values from images, and no provider does both"}},
		{name: "image judgments on Clairic", args: []string{"img-judge", "scan.png", "--provider", "cloudflare", "--model", "clairic"},
			want: []string{"img-judge asks yes-or-no, choice, or score questions, and Cloudflare's clairic answers only text, number, date, and spans questions",
				"Run it with --model clef, or without --model"},
			not: []string{"liquid", "Liquid", "passages"}},
		{name: "image judgments on Clairic, no --provider", cloudflare: true, args: []string{"img-judge", "scan.png", "--model", "clairic"},
			want: []string{"Run it with --model clef, or without --model"}, not: []string{"liquid", "Liquid", "passages"}},
		{name: "image judgments, clairic on OpenAI", args: []string{"img-judge", "scan.png", "--provider", "openai", "--model", "clairic"},
			want: []string{"clairic is a model of Cloudflare, not OpenAI", "Run it with --provider cloudflare --model clairic"},
			not:  []string{"answers only text"}},
		{name: "image judgments, clairic with an OpenAI key", openai: true, args: []string{"img-judge", "scan.png", "--model", "clairic"},
			want: []string{"clairic is a model of Cloudflare, not OpenAI", "Run it with --provider cloudflare --model clairic"},
			not:  []string{"answers only text"}},
		{name: "PDF values", args: []string{"pdf-values", "doc.pdf"},
			want: []string{"pdf-values reads values from PDFs, and no provider does that yet"}},
		{name: "text values on a named image", liquid: "lq", args: []string{"text-values", "scan.png"},
			want: []string{"Run it with --provider cloudflare --model clairic"}, not: []string{"OpenAI", "Gemini"}},
		{name: "invoice-fields on a named image, no key", args: []string{"invoice-fields", "scan.png"},
			want: []string{"scan.png is an image, and no provider can answer invoice-fields about it", "Run invoice-fields on text instead."},
			not:  []string{"LIQUID_API_KEY"}},
		{name: "text values on a named PDF, no key", args: []string{"text-values", "doc.pdf"},
			want: []string{"doc.pdf is a PDF, and no provider can answer text-values about it", "No provider reads values from PDFs yet."},
			not:  []string{"export"}},
		{name: "invoice-fields on a named image", liquid: "lq", args: []string{"invoice-fields", "scan.png"},
			want: []string{"No provider reads values from images and answers yes-or-no"}, not: []string{"--provider"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LIQUID_API_KEY", tt.liquid)
			if tt.cloudflare {
				t.Setenv("CLOUDFLARE_AUTH_TOKEN", "cf")
				t.Setenv("CLOUDFLARE_ACCOUNT_ID", "acct")
			}
			if tt.openai {
				t.Setenv("OPENAI_API_KEY", "sk")
			}
			out := runReal(append([]string{"run"}, tt.args...)...)
			if out.code != 1 {
				t.Fatalf("exit %d, want 1: %s%s", out.code, out.stdout, out.stderr)
			}
			contains(t, out.stderr, tt.want...)
			for _, s := range tt.not {
				if strings.Contains(out.stderr, s) {
					t.Errorf("stderr mentions %q:\n%s", s, out.stderr)
				}
			}
		})
	}
}

func TestMobiusImageValues(t *testing.T) {
	clearProviderEnv(t)
	h := setup(t)
	h.write(".decide/templates/read-name/template.json", `{"name":"read-name","description":"Read a name","input":"image","questions":{"name":{"type":"text","instructions":"Who?"}}}`)
	h.write("scan.png", pngOf(t, 2, 2))
	var models []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string
			State *string
			Media []struct{ Data []byte }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.State == nil || len(body.Media) != 1 || len(body.Media[0].Data) == 0 {
			t.Errorf("expected a string state and one inline image: %v", err)
		}
		models = append(models, body.Model)
		fmt.Fprint(w, `{"model":"clairic","answers":{"name":{"type":"text","text":"Ada","found":1}}}`)
	}))
	defer srv.Close()
	t.Setenv("MOBIUS_BASE_URL", srv.URL)
	t.Setenv("MOBIUS_API_KEY", "test-key")
	for _, flags := range [][]string{nil, {"--model", "clairic"}} {
		args := []string{"run", "read-name", "scan.png", "--provider", "mobius", "--json"}
		out := runReal(append(args, flags...)...)
		if out.code != 0 || !strings.Contains(out.stdout, "Ada") {
			t.Fatalf("%v: exit %d: %s%s", flags, out.code, out.stderr, out.stdout)
		}
	}
	if !slices.Equal(models, []string{"auto", "clairic"}) {
		t.Fatalf("models = %v, want auto then clairic", models)
	}
}
