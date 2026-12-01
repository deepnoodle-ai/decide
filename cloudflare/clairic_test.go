package cloudflare_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/cloudflare"
	"github.com/deepnoodle-ai/decide/internal/mediatest"
)

// raw builds a question of a type the root package does not model yet.
func raw(typ, body string) *decide.RawQuestion {
	return &decide.RawQuestion{Type: typ, JSON: json.RawMessage(`{"type":"` + typ + `",` + body + `}`)}
}

// envelope wraps a Clairic result, as Workers AI returns it over REST.
func envelope(t *testing.T, result []byte) []byte {
	t.Helper()
	out, err := json.Marshal(map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": json.RawMessage(result)})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// clairicCall sends req straight through the transport, which does not
// validate answers, to a fake Workers AI server that answers with result.
// It returns the decoded body the server received and the response.
func clairicCall(t *testing.T, req *decide.Request, result []byte) (map[string]json.RawMessage, *decide.Response) {
	t.Helper()
	var body map[string]json.RawMessage
	_, transport := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/accounts/account-1/ai/run/@cf/cloudflare/"+req.Model {
			t.Errorf("route = %s", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write(envelope(t, result))
	})
	resp, err := transport.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return body, resp
}

// answerJSON returns the wire JSON of resp's answer to key, decoded.
func answerJSON(t *testing.T, resp *decide.Response, key string) map[string]any {
	t.Helper()
	a, ok := resp.Answers[key]
	if !ok {
		t.Fatalf("no answer %q", key)
	}
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func decodeJSON(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return v
}

// exampleRequest asks the questions of Cloudflare's Clairic example that
// decide models: all but the estimate.
func exampleRequest(model string) *decide.Request {
	state := "Invoice INV-2291 from Northwind Supply, issued 2026-09-02, net 30. 4 pallets at $250.00 each, shipping $80.00. Contact: Dana Ruiz, Priya Shah."
	req := decide.NewRequest(state, decide.WithRequestModel(model))
	req.Questions["invoice_number"] = raw("text", `"instructions":"The invoice number"`)
	req.Questions["due_date"] = raw("date", `"instructions":"Issue date plus the net payment days"`)
	req.Questions["total"] = raw("number", `"instructions":"Amount due including shipping","unit":"USD"`)
	req.Questions["contacts"] = raw("spans", `"instructions":"Each contact person"`)
	req.Questions["po_number"] = raw("text", `"instructions":"Purchase order number"`)
	return req
}

func TestClairicExampleRequest(t *testing.T) {
	for _, model := range []string{"clairic", "clairic-flash"} {
		t.Run(model, func(t *testing.T) {
			req := exampleRequest(model)
			body, _ := clairicCall(t, req, readFile(t, "clairic-example-response.json"))
			if string(body["model"]) != `"`+model+`"` || body["questions"] != nil {
				t.Fatalf("body = %s", body)
			}
			var docs struct {
				State  string                    `json:"state"`
				Fields map[string]map[string]any `json:"fields"`
			}
			if err := json.Unmarshal(readFile(t, "clairic-example-request.json"), &docs); err != nil {
				t.Fatal(err)
			}
			var state string
			_ = json.Unmarshal(body["state"], &state)
			if state != docs.State {
				t.Errorf("state = %q", state)
			}
			var fields map[string]map[string]any
			if err := json.Unmarshal(body["fields"], &fields); err != nil {
				t.Fatal(err)
			}
			// Every field matches the docs' example, except that decide always
			// sends instructions and has no decimals option.
			delete(docs.Fields, "days_to_pay")
			delete(docs.Fields["total"], "decimals")
			docs.Fields["invoice_number"]["instructions"] = "The invoice number"
			docs.Fields["contacts"]["instructions"] = "Each contact person"
			if !reflect.DeepEqual(fields, docs.Fields) {
				t.Errorf("fields = %v\nwant %v", fields, docs.Fields)
			}
		})
	}
}

func TestClairicExampleResponse(t *testing.T) {
	recorded := readFile(t, "clairic-example-response.json")
	_, resp := clairicCall(t, exampleRequest("clairic"), recorded)
	want := map[string]string{
		// A text answer keeps its span; found is 1 - p_null.
		"invoice_number": `{"type":"text","text":"INV-2291","span":[8,16],"found":0.99999999962,
			"confidence":1,"guess":"INV-2291","p_null":3.8e-10}`,
		// Number and date answers have no span and no text as written.
		"due_date": `{"type":"date","date":"2026-10-02","span":null,"found":0.999999981,
			"confidence":0.9999,"guess":"2026-10-02","p_null":1.9e-08}`,
		// The unit is null: Clairic's answer has none, and decide does not
		// copy the question's.
		"total": `{"type":"number","number":1080,"unit":null,"span":null,"found":0.999999977,
			"confidence":0.9999,"guess":1080,"p_null":2.3e-08}`,
		// A list of text becomes passages. The example gives no p_nulls, so
		// passages have no found.
		"contacts": `{"type":"spans","spans":[{"text":"Dana Ruiz","span":[120,129]},{"text":"Priya Shah","span":[131,141]}],
			"count":2,"at_least":false,"confidence":0.9999}`,
		// A missing value: Clairic's span and guess are kept but not used.
		"po_number": `{"type":"text","text":null,"span":null,"found":0,
			"clairic_span":[8,16],"clairic_guess":"INV-2291","confidence":0.9995,"p_null":1}`,
	}
	for key, w := range want {
		if got := answerJSON(t, resp, key); !reflect.DeepEqual(got, decodeJSON(t, w)) {
			t.Errorf("%s = %v\nwant %s", key, got, w)
		}
	}
	// A field that was not asked is left as Clairic sent it.
	if got := answerJSON(t, resp, "days_to_pay"); got["type"] != "estimate" || got["value"] != 30.0 {
		t.Errorf("days_to_pay = %v", got)
	}
	if n, ok := cloudflare.Passes(resp); !ok || n != 3 {
		t.Errorf("Passes = %d, %v", n, ok)
	}
	if resp.Usage.InputTokens != 655 || string(resp.Usage.Extra["state_tokens"]) != "61" || string(resp.Extra["truncated"]) != "false" {
		t.Errorf("usage = %+v, extra = %s", resp.Usage, resp.Extra)
	}
	// Raw keeps Clairic's own answers.
	if !strings.Contains(string(resp.Raw), `"value":null`) {
		t.Error("raw envelope lost Clairic's answers")
	}
}

func TestClairicListProbabilitiesAndMax(t *testing.T) {
	req := decide.NewRequest("Late fee 2%. Penalty $50.", decide.WithRequestModel("clairic"))
	req.Questions["fees"] = raw("spans", `"instructions":"Each fee","max":2`)
	_, resp := clairicCall(t, req, []byte(`{"model":"clairic-27b","answers":{"fees":{"type":"list",
		"value":["Late fee 2%","Penalty $50", 7],"spans":[[0,11],null,[1,2]],"p_nulls":[0.25,0.5,0],"confidences":[0.9,0.8,0.1]}},
		"truncated":false,"usage":{"input_tokens":10,"output_tokens":0,"passes":1}}`))
	want := `{"type":"spans","spans":[{"text":"Late fee 2%","span":[0,11],"found":0.75},{"text":"Penalty $50","span":null,"found":0.5}],
		"count":2,"at_least":true,"clairic_value":["Late fee 2%","Penalty $50",7],"clairic_spans":[[0,11],null,[1,2]],
		"p_nulls":[0.25,0.5,0],"confidences":[0.9,0.8,0.1]}`
	if got := answerJSON(t, resp, "fees"); !reflect.DeepEqual(got, decodeJSON(t, want)) {
		t.Errorf("fees = %v\nwant %s", got, want)
	}
}

func TestClairicNonASCIIState(t *testing.T) {
	state := "Facture n° FA-2026/17 — échéance le 3 avril 2026. Total : 1 234,50 €. 🧾"
	req := decide.NewRequest(state, decide.WithRequestModel("clairic"))
	req.Questions["number"] = raw("text", `"instructions":"Le numéro de facture"`)
	// Spans are code points, end excluded: "FA-2026/17" is [11, 21).
	body, resp := clairicCall(t, req, []byte(`{"model":"clairic-27b","answers":{"number":{"type":"text",
		"value":"FA-2026/17","span":[11,21],"p_null":0.01}},"truncated":false,"usage":{"input_tokens":30,"output_tokens":0,"passes":1}}`))
	var sent string
	if err := json.Unmarshal(body["state"], &sent); err != nil || sent != state {
		t.Fatalf("state = %q, %v", sent, err)
	}
	if string([]rune(state)[11:21]) != "FA-2026/17" {
		t.Fatal("test span is wrong")
	}
	got := answerJSON(t, resp, "number")
	if got["text"] != "FA-2026/17" || !reflect.DeepEqual(got["span"], []any{11.0, 21.0}) || got["found"] != 0.99 {
		t.Errorf("answer = %v", got)
	}
}

func TestClairicUnreadableAndOddValues(t *testing.T) {
	req := decide.NewRequest("Total: about twelve hundred.", decide.WithRequestModel("clairic"))
	req.Questions["total"] = raw("number", `"instructions":"The total"`)
	req.Questions["code"] = raw("text", `"instructions":"The code"`)
	req.Questions["when"] = raw("date", `"instructions":"The date"`)
	_, resp := clairicCall(t, req, []byte(`{"model":"clairic-27b","answers":{
		"total":{"type":"number","value":null,"guess":1200,"p_null":0.2},
		"code":{"type":"text","value":"X1","span":null,"confidence":0.5},
		"when":{"type":"date","value":17,"p_null":0.1}},
		"truncated":false,"usage":{"input_tokens":10,"output_tokens":0}}`))
	want := map[string]string{
		// Found but not read: the guess stays a guess, and the value is null.
		"total": `{"type":"number","number":null,"unit":null,"span":null,"found":0.8,"guess":1200,"p_null":0.2}`,
		// No p_null: no found. A null span stays null.
		"code": `{"type":"text","text":"X1","span":null,"confidence":0.5}`,
		// A value of the wrong JSON type is kept but not used.
		"when": `{"type":"date","date":null,"span":null,"found":0.9,"clairic_value":17,"p_null":0.1}`,
	}
	for key, w := range want {
		if got := answerJSON(t, resp, key); !reflect.DeepEqual(got, decodeJSON(t, w)) {
			t.Errorf("%s = %v\nwant %s", key, got, w)
		}
	}
	if _, ok := cloudflare.Passes(resp); ok {
		t.Error("Passes reported a count the response does not have")
	}
}

func TestClairicImages(t *testing.T) {
	req := decide.NewRequest("", decide.WithRequestModel("clairic-flash"),
		decide.WithMedia(decide.Media{MIMEType: "image/png", Data: mediatest.PNG(2, 2)}))
	req.Questions["total"] = raw("number", `"instructions":"The total"`)
	body, _ := clairicCall(t, req, []byte(`{"model":"clairic-flash","answers":{"total":{"type":"number","value":5,"p_null":0}},
		"truncated":false,"usage":{"input_tokens":10,"output_tokens":0}}`))
	var images []map[string]string
	if err := json.Unmarshal(body["images"], &images); err != nil || len(images) != 1 || images[0]["content_type"] != "image/png" {
		t.Fatalf("images = %s", body["images"])
	}
	if body["fields"] == nil || body["questions"] != nil {
		t.Fatalf("body = %s", body)
	}
}

func TestClefAndClairicTypesBeforeNetwork(t *testing.T) {
	var attempts atomic.Int32
	client, _ := newClient(t, func(http.ResponseWriter, *http.Request) { attempts.Add(1) })
	cases := []struct {
		name, model string
		q           decide.Question
		key         string
		want        error
		says        []string
	}{
		{"clairic noul", "clairic", decide.Noul("Is this an invoice?"), "ok", errors.ErrUnsupported, []string{"clairic", `"noul"`}},
		{"clairic-flash choice", "clairic-flash", decide.Choice("Which?", decide.Option("a"), decide.Option("b")), "ok", errors.ErrUnsupported, []string{"clairic-flash", `"choice"`}},
		{"clef text", "clef", raw("text", `"instructions":"The number"`), "ok", errors.ErrUnsupported, []string{"clef", `"text"`}},
		{"clef-flash spans", "clef-flash", raw("spans", `"instructions":"Each fee"`), "ok", errors.ErrUnsupported, []string{"clef-flash", `"spans"`}},
		{"clairic estimate option", "clairic", raw("number", `"instructions":"The total","range":[0,10]`), "ok", errors.ErrUnsupported, []string{`"range"`}},
		{"clairic bad max", "clairic", raw("spans", `"instructions":"Each fee","max":0`), "ok", decide.ErrInvalidRequest, nil},
		{"clairic bad unit", "clairic", raw("number", `"instructions":"The total","unit":7`), "ok", decide.ErrInvalidRequest, nil},
		{"clairic field name", "clairic", raw("text", `"instructions":"The number"`), "1st", decide.ErrInvalidRequest, nil},
		{"clairic long field name", "clairic", raw("text", `"instructions":"The number"`), strings.Repeat("a", 65), decide.ErrInvalidRequest, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := decide.NewRequest("Invoice INV-1", decide.WithRequestModel(tc.model))
			req.Questions[tc.key] = tc.q
			_, err := client.SystemOne(context.Background(), req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			for _, s := range tc.says {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q does not name %s", err, s)
				}
			}
		})
	}
	t.Run("clairic object state", func(t *testing.T) {
		req := decide.NewRequest(map[string]any{"invoice": "INV-1"}, decide.WithRequestModel("clairic"))
		req.Questions["number"] = raw("text", `"instructions":"The number"`)
		if _, err := client.SystemOne(context.Background(), req); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("clairic fields extra", func(t *testing.T) {
		req := decide.NewRequest("Invoice INV-1", decide.WithRequestModel("clairic"), decide.WithRequestExtra("fields", map[string]any{}))
		req.Questions["number"] = raw("text", `"instructions":"The number"`)
		if _, err := client.SystemOne(context.Background(), req); !errors.Is(err, decide.ErrInvalidRequest) {
			t.Fatalf("err = %v", err)
		}
	})
	if attempts.Load() != 0 {
		t.Fatalf("rejected requests made %d calls", attempts.Load())
	}
}

func TestClairicObjectInstructionsAndExtra(t *testing.T) {
	req := decide.NewRequest("Invoice INV-1", decide.WithRequestModel("clairic"),
		decide.WithRequestExtra("options", map[string]any{"return_state_text": true}))
	req.Questions["number"] = raw("text", `"instructions":{"read":"the invoice number"}`)
	body, _ := clairicCall(t, req, []byte(`{"model":"clairic-27b","answers":{},"truncated":false,"usage":{"input_tokens":1,"output_tokens":0}}`))
	if string(body["options"]) != `{"return_state_text":true}` {
		t.Errorf("options = %s", body["options"])
	}
	var fields map[string]map[string]any
	_ = json.Unmarshal(body["fields"], &fields)
	if fields["number"]["instructions"] != `{"read":"the invoice number"}` {
		t.Errorf("fields = %v", fields)
	}
}

func TestPassesNil(t *testing.T) {
	if _, ok := cloudflare.Passes(nil); ok {
		t.Fatal("Passes(nil) reported a count")
	}
}

// TestClairicTypedAnswers sends typed questions through a client and checks
// that the translated answers decode with their positions checked.
func TestClairicTypedAnswers(t *testing.T) {
	var result map[string]json.RawMessage
	if err := json.Unmarshal(readFile(t, "clairic-example-response.json"), &result); err != nil {
		t.Fatal(err)
	}
	var answers map[string]json.RawMessage
	_ = json.Unmarshal(result["answers"], &answers)
	delete(answers, "days_to_pay") // not asked
	result["answers"], _ = json.Marshal(answers)
	recorded, _ := json.Marshal(result)

	client, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(envelope(t, recorded))
	}, decide.WithModel("clairic"))
	var docs struct{ State string }
	_ = json.Unmarshal(readFile(t, "clairic-example-request.json"), &docs)

	req := decide.NewRequest(docs.State)
	number := decide.Ask(req, "invoice_number", decide.Text("The invoice number"))
	due := decide.Ask(req, "due_date", decide.Date("Issue date plus the net payment days"))
	// The document's total is in dollars. Clairic gives no unit, so the
	// answer has none, and the question's EUR is not copied into it.
	total := decide.Ask(req, "total", decide.Number("Amount due including shipping", decide.Unit("EUR")))
	contacts := decide.Ask(req, "contacts", decide.Spans("Each contact person"))
	po := decide.Ask(req, "po_number", decide.Text("Purchase order number"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := number.From(resp); err != nil || *a.Value != "INV-2291" || !a.Position.Checked() ||
		docs.State[a.Position.Start:a.Position.End] != "INV-2291" {
		t.Errorf("invoice_number = %+v, %v", a, err)
	}
	if a, err := due.From(resp); err != nil || *a.Value != "2026-10-02" || a.Position != nil {
		t.Errorf("due_date = %+v, %v", a, err)
	}
	if a, err := total.From(resp); err != nil || *a.Value != 1080 || a.Unit != "" || a.Position != nil || a.Missing() {
		t.Errorf("total = %+v, %v", a, err)
	}
	if a, err := contacts.From(resp); err != nil || len(a.Passages) != 2 || !a.Passages[1].Position.Checked() {
		t.Errorf("contacts = %+v, %v", a, err)
	}
	if a, err := po.From(resp); err != nil || !a.Missing() || a.Value != nil || a.Position != nil {
		t.Errorf("po_number = %+v, %v", a, err)
	}
}
