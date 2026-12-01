package backend_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/backend"
	"github.com/deepnoodle-ai/decide/decidetest"
)

const testKey = "backend-test-key-00000000"

// fakeBoth uses the two actual HTTP dialects with the same canned answer.
func fakeBoth() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req decide.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			http.Error(w, "invalid key", 401)
			return
		}
		response := &decide.Response{Model: req.Model, Answers: map[string]decide.Answer{"billing": decidetest.NoulAnswer(0.93)}}
		switch r.URL.Path {
		case "/v1/systemone":
			_ = json.NewEncoder(w).Encode(response)
		case "/accounts/account-1/ai/run/@cf/cloudflare/clef", "/accounts/account-1/ai/run/@cf/cloudflare/clef-flash":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": response})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestSwitchProviders(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "wrong-environment-key")
	t.Setenv("TYPESAFE_DEFAULT_MODEL", "wrong-environment-model")
	t.Setenv("TYPESAFE_BASE_URL", "invalid-environment-url")
	t.Setenv("TYPESAFE_LOG_LEVEL", "invalid-environment-level")
	srv := fakeBoth()
	defer srv.Close()
	req := decide.NewRequest("I was charged twice.")
	billing := decide.Ask(req, "billing", decide.Noul("Is this about billing?"))
	for _, tc := range []struct {
		provider backend.Provider
		model    string
		want     string
	}{
		{backend.TypeSafe, "", "jev-latest"}, {backend.TypeSafe, "jev-pinned", "jev-pinned"},
		{backend.Cloudflare, "", "clef"}, {backend.Cloudflare, "clef-flash", "clef-flash"},
	} {
		cfg := backend.Config{Provider: tc.provider, APIKey: testKey, BaseURL: srv.URL, Model: tc.model}
		if tc.provider == backend.Cloudflare {
			cfg.AccountID = "account-1"
		}
		client, err := backend.NewClient(cfg, decide.WithMaxRetries(0), decide.WithAttemptTimeout(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.SystemOne(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		a, err := billing.From(resp)
		if err != nil || a.Noul != 0.93 || resp.Model != tc.want || req.Model != "" {
			t.Fatalf("backend %s: %+v %+v %v", tc.provider, resp, a, err)
		}
	}
}

func TestOpenAIProvider(t *testing.T) {
	var path, model string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		path, model = r.URL.Path, body.Model
		fmt.Fprintf(w, `{"model":%q,"answers":[{"type":"predicate","name":"billing","probability":0.93}]}`, body.Model)
	}))
	defer srv.Close()
	client, err := backend.NewClient(backend.Config{Provider: backend.OpenAI, APIKey: testKey, BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	req := decide.NewRequest("Where is my refund?")
	billing := decide.Ask(req, "billing", decide.Noul("Is this about billing?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := billing.From(resp); err != nil || a.Noul != 0.93 || path != "/v1/decisions" || model != "gpt-6-luna" {
		t.Fatalf("openai backend: path %q model %q answer %+v %v", path, model, a, err)
	}
}

func TestGeminiProvider(t *testing.T) {
	var path, model, apiKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		path, model, apiKey = r.URL.Path, body.Model, r.Header.Get("x-goog-api-key")
		fmt.Fprint(w, `{"answers":{"billing":{"type":"noul","noul":0.93,"confidence":0.93}}}`)
	}))
	defer srv.Close()
	client, err := backend.NewClient(backend.Config{Provider: backend.Gemini, APIKey: testKey, BaseURL: srv.URL + "/v1beta"})
	if err != nil {
		t.Fatal(err)
	}
	req := decide.NewRequest("Where is my refund?")
	billing := decide.Ask(req, "billing", decide.Noul("Is this about billing?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := billing.From(resp); err != nil || a.Noul != 0.93 || path != "/v1beta/decisions" || model != "gemini-decision-1" || apiKey != testKey {
		t.Fatalf("gemini backend: path %q model %q answer %+v %v", path, model, a, err)
	}
}

func TestRequestModelOverridesBackendDefault(t *testing.T) {
	srv := fakeBoth()
	defer srv.Close()
	c, err := backend.NewClient(backend.Config{Provider: backend.Cloudflare, APIKey: testKey, AccountID: "account-1", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	req := decide.NewRequest("state", decide.WithRequestModel("clef-flash"))
	decide.Ask(req, "billing", decide.Noul("Billing?"))
	resp, err := c.SystemOne(context.Background(), req)
	if err != nil || resp.Model != "clef-flash" {
		t.Fatalf("per-request selector failed: %+v %v", resp, err)
	}
}

func TestInvalidConfigAndConnectionOptions(t *testing.T) {
	for _, cfg := range []backend.Config{
		{}, {Provider: "other", APIKey: testKey}, {Provider: backend.TypeSafe},
		{Provider: backend.Cloudflare, APIKey: testKey}, {Provider: backend.OpenAI},
		{Provider: backend.TypeSafe, APIKey: testKey, AccountID: "account-1"},
		{Provider: backend.OpenAI, APIKey: testKey, AccountID: "account-1"},
		{Provider: backend.Gemini}, {Provider: backend.Gemini, APIKey: testKey, AccountID: "account-1"},
		{Provider: backend.Liquid}, {Provider: backend.Liquid, APIKey: testKey, AccountID: "account-1"},
	} {
		if _, err := backend.NewClient(cfg); err == nil {
			t.Fatalf("invalid config accepted: %v", cfg)
		}
	}
	cfg := backend.Config{Provider: backend.TypeSafe, APIKey: testKey}
	for _, opt := range []decide.ClientOption{decide.WithAPIKey("other-key"), decide.WithBaseURL("https://example.com"), decide.WithHTTPClient(http.DefaultClient), decide.WithUserAgent("custom")} {
		if _, err := backend.NewClient(cfg, opt); err == nil {
			t.Fatal("native connection option accepted")
		}
	}
	if _, err := backend.NewClient(cfg, decide.WithMaxRetries(-1)); err == nil {
		t.Fatal("invalid shared option accepted")
	}
	if _, err := backend.NewClient(backend.Config{Provider: backend.Cloudflare, AccountID: "account-1"}); !errors.Is(err, decide.ErrNoAPIKey) {
		t.Fatalf("credential sentinel lost: %v", err)
	}
	if strings.Contains(fmt.Sprintf("%v %+v %#v", cfg, cfg, cfg), testKey) {
		t.Fatal("configuration leaked key")
	}
}

// One request and typed handle work with either backend. The server supplies
// canned answers, so this example runs without provider credentials.
func ExampleNewClient() {
	srv := fakeBoth()
	defer srv.Close()
	req := decide.NewRequest("I was charged twice.")
	billing := decide.Ask(req, "billing", decide.Noul("Is this about billing?"))
	for _, provider := range []backend.Provider{backend.TypeSafe, backend.Cloudflare} {
		cfg := backend.Config{Provider: provider, APIKey: testKey, BaseURL: srv.URL}
		if provider == backend.Cloudflare {
			cfg.AccountID = "account-1"
		}
		client, err := backend.NewClient(cfg)
		if err != nil {
			panic(err)
		}
		resp, err := client.SystemOne(context.Background(), req)
		if err != nil {
			panic(err)
		}
		answer, err := billing.From(resp)
		if err != nil {
			panic(err)
		}
		fmt.Println(provider, resp.Model, answer.Noul)
	}
	// Output:
	// typesafe jev-latest 0.93
	// cloudflare clef 0.93
}

func TestLiquidProvider(t *testing.T) {
	var path, auth, model string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"models":[{"name":"d1.2"},{"name":"d1.2-ultra"}]}`)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		model = body.Model
		fmt.Fprintf(w, `{"model":%q,"answers":{"billing":{"type":"noul","noul":0.93}}}`, body.Model)
	}))
	defer srv.Close()
	client, err := backend.NewClient(backend.Config{Provider: backend.Liquid, APIKey: "liquid_" + testKey, BaseURL: srv.URL + "/decisions"})
	if err != nil {
		t.Fatal(err)
	}
	req := decide.NewRequest("Where is my refund?")
	billing := decide.Ask(req, "billing", decide.Noul("Is this about billing?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := billing.From(resp); err != nil || a.Noul != 0.93 || path != "/decisions/v1/systemone" || model != "d1.2" || auth != "Bearer liquid_"+testKey {
		t.Fatalf("liquid backend: path %q model %q auth %q answer %+v %v", path, model, auth, a, err)
	}
	if list, err := client.Models.List(context.Background()); err != nil || path != "/decisions/v1/models" || len(list.Models) != 2 {
		t.Fatalf("liquid models: path %q %v", path, err)
	}
}

// TypeSafe and Liquid share the root transport. backend.NewClient stops a
// question type TypeSafe does not answer before any network call, and lets
// Liquid send it.
func TestQuestionTypesTheProviderDoesNotAnswer(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"answers":{"ok":{"type":"noul","noul":0.9},"vendor":{"type":"text","value":"Acme"}}}`)
	}))
	defer srv.Close()
	ask := func(p backend.Provider, typ string) error {
		client, err := backend.NewClient(backend.Config{Provider: p, APIKey: testKey, BaseURL: srv.URL}, decide.WithMaxRetries(0))
		if err != nil {
			t.Fatal(err)
		}
		req := decide.NewRequest("Invoice from Acme, total $1,200.")
		req.Questions["ok"] = decide.Noul("Is this an invoice?")
		req.Questions["vendor"] = &decide.RawQuestion{Type: typ, JSON: json.RawMessage(`{"type":"` + typ + `","instructions":"Who sent it?"}`)}
		_, err = client.SystemOne(context.Background(), req, decide.WithCallValidation(false))
		return err
	}
	for _, typ := range []string{"text", "number", "date", "spans"} {
		err := ask(backend.TypeSafe, typ)
		if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), fmt.Sprintf(`%q questions (questions["vendor"])`, typ)) {
			t.Fatalf("typesafe %s: %v", typ, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("typesafe sent %d requests it cannot answer", n)
	}
	if err := ask(backend.Liquid, "text"); err != nil || hits.Load() != 1 {
		t.Fatalf("liquid text: %v, %d requests", err, hits.Load())
	}
	if err := ask(backend.TypeSafe, "future-type"); err != nil {
		t.Fatalf("typesafe sends types decide does not know: %v", err)
	}
}
