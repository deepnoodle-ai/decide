package decide_test

import (
	"context"
	"fmt"
	"log"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/decidetest"
)

// Read values from an invoice. Each value comes with Found, the
// probability that it is in the state, and a position checked against
// the state.
func ExampleText() {
	inv := "ACME SA\nInvoice 2026-117\nTotal due: 1 234,50 EUR\nPay before 03/04/2026"
	srv, err := decidetest.Start()
	if err != nil {
		log.Fatal(err)
	}
	defer srv.Close()
	srv.Answer("payee", decidetest.TextAnswer(inv, "ACME SA"))
	srv.Answer("total", decidetest.NumberAnswer(inv, "1 234,50 EUR", 1234.5, "EUR"))
	srv.Answer("due", decidetest.DateAnswer(inv, "03/04/2026", "2026-04-03"))
	client, err := srv.NewClient() // in production: backend.NewClient(backend.Liquid)
	if err != nil {
		log.Fatal(err)
	}

	req := decide.NewRequest(inv)
	payee := decide.Ask(req, "payee", decide.Text("Who issued the invoice?"))
	total := decide.Ask(req, "total", decide.Number("How much is due?"))
	due := decide.Ask(req, "due", decide.Date("By when must it be paid?"))
	vat := decide.Ask(req, "vat", decide.Number("How much VAT is charged?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}

	p, _ := payee.From(resp)
	t, _ := total.From(resp)
	d, _ := due.From(resp)
	v, _ := vat.From(resp)
	fmt.Printf("payee %q at %d:%d, checked %t\n", *p.Value, p.Position.Start, p.Position.End, p.Position.Checked())
	fmt.Printf("total %v %s, written %q\n", *t.Value, t.Unit, inv[t.Position.Start:t.Position.End])
	fmt.Printf("due %s, written %q\n", *d.Value, d.AsWritten)
	fmt.Println("vat missing:", v.Missing())
	// Output:
	// payee "ACME SA" at 0:7, checked true
	// total 1234.5 EUR, written "1 234,50 EUR"
	// due 2026-04-03, written "03/04/2026"
	// vat missing: true
}

// Find every passage of a kind, such as personal data to redact.
func ExampleSpans() {
	note := "Patient Rachel Kim called from 415-555-0142 about her refill."
	srv, err := decidetest.Start()
	if err != nil {
		log.Fatal(err)
	}
	defer srv.Close()
	srv.Answer("pii", decidetest.SpansAnswer(note, "Rachel Kim", "415-555-0142"))
	client, err := srv.NewClient()
	if err != nil {
		log.Fatal(err)
	}

	req := decide.NewRequest(note)
	pii := decide.Ask(req, "pii", decide.Spans("Every piece of personal data.", decide.MaxSpans(16)))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		log.Fatal(err)
	}
	a, _ := pii.From(resp)
	redacted := []byte(note)
	for _, p := range a.Passages {
		if p.Position.Checked() {
			for i := p.Position.Start; i < p.Position.End; i++ {
				redacted[i] = '#'
			}
		}
	}
	fmt.Println(string(redacted))
	// Output: Patient ########## called from ############ about her refill.
}

// For an object state, a position names the string it lies in with an
// RFC 6901 pointer, and its offsets are bytes into that string.
func ExamplePosition() {
	state := map[string]any{"customer": map[string]string{"note": "Call Zoë after 5pm"}}
	req := decide.NewRequest(state)
	decide.Ask(req, "name", decide.Text("Whom should we call?"))
	// Liquid counts code points of the state rendered with 2-space
	// indentation; decide converts them.
	body := `{"answers": {"name": {"type": "text", "text": "Zoë", "span": [36, 39], "found": 0.97, "path": "/customer/note"}}}`
	resp, err := decide.DecodeResponse([]byte(body), req)
	if err != nil {
		log.Fatal(err)
	}
	p := resp.Answers["name"].(*decide.TextAnswer).Position
	fmt.Println(p.Path, p.Start, p.End, p.Checked())
	// Output: /customer/note 5 9 true
}
