package backend_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/backend"
)

func TestMobiusProvider(t *testing.T) {
	var gotPath, gotAuth, gotModel string
	var gotMedia []struct {
		MIMEType string `json:"mime_type"`
		Data     string `json:"data"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-typesafe-request-id", "dec_test_123")
		switch r.URL.Path {
		case "/decisions/v1/models":
			_, _ = w.Write([]byte(`{"models":[{"name":"auto"},{"name":"gemini-decision-1"}]}`))
		case "/decisions/v1/systemone":
			var body struct {
				Model string `json:"model"`
				Media []struct {
					MIMEType string `json:"mime_type"`
					Data     string `json:"data"`
				} `json:"media"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotModel = body.Model
			gotMedia = body.Media
			_, _ = w.Write([]byte(`{"model":"gemini-decision-1","answers":{"safe":{"type":"noul","noul":0.94}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := backend.NewClient(backend.Config{
		Provider: backend.Mobius,
		APIKey:   "mbx_secret_token_123",
		BaseURL:  srv.URL + "/decisions",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if client.DefaultModel() != "auto" {
		t.Fatalf("DefaultModel = %q, want auto", client.DefaultModel())
	}

	// Text judgment
	req := decide.NewRequest("func main() {}")
	safe := decide.Ask(req, "safe", decide.Noul("Is this safe?"))
	resp, err := client.SystemOne(context.Background(), req)
	if err != nil {
		t.Fatalf("SystemOne text: %v", err)
	}
	a, err := safe.From(resp)
	if err != nil || a.Noul != 0.94 {
		t.Fatalf("answer = %+v, err = %v", a, err)
	}
	if gotPath != "/decisions/v1/systemone" || gotModel != "auto" || gotAuth != "Bearer mbx_secret_token_123" || resp.Model != "gemini-decision-1" {
		t.Fatalf("unexpected request/response: path=%q model=%q auth=%q resolved=%q", gotPath, gotModel, gotAuth, resp.Model)
	}

	// Inline media (1x1 valid PNG)
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	mediaReq := decide.NewRequest("Receipt photo", decide.WithMedia(decide.Media{
		MIMEType: "image/png",
		Data:     pngBytes,
	}))
	_ = decide.Ask(mediaReq, "safe", decide.Noul("Is this readable?"))
	if _, err := client.SystemOne(context.Background(), mediaReq); err != nil {
		t.Fatalf("SystemOne media: %v", err)
	}
	if len(gotMedia) != 1 || gotMedia[0].MIMEType != "image/png" || gotMedia[0].Data != base64.StdEncoding.EncodeToString(pngBytes) {
		t.Fatalf("unexpected wire media: %+v", gotMedia)
	}

	// URL media rejected before network call
	urlReq := decide.NewRequest("Receipt", decide.WithMedia(decide.Media{
		MIMEType: "image/png",
		URL:      "https://example.com/a.png",
	}))
	_ = decide.Ask(urlReq, "safe", decide.Noul("Is this readable?"))
	if _, err := client.SystemOne(context.Background(), urlReq); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("URL media err = %v, want ErrUnsupported", err)
	}

	// ListModels
	models, err := client.Models.List(context.Background())
	if err != nil || gotPath != "/decisions/v1/models" || len(models.Models) != 2 {
		t.Fatalf("ListModels: path=%q models=%+v err=%v", gotPath, models, err)
	}

	// Rejects AccountID
	if _, err := backend.NewClient(backend.Config{
		Provider:  backend.Mobius,
		APIKey:    "mbx_test",
		AccountID: "acct_1",
	}); !errors.Is(err, decide.ErrInvalidRequest) || !strings.Contains(err.Error(), "AccountID") {
		t.Fatalf("AccountID err = %v, want ErrInvalidRequest", err)
	}
}

func TestMobiusMediaLimitsAndErrors(t *testing.T) {
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	// Oversized PDF (> 20 MiB decoded) with valid %PDF- magic header.
	bigPDF := make([]byte, (20<<20)+1)
	copy(bigPDF, "%PDF-1.4\n")

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "7")
		w.Header().Set("x-typesafe-request-id", "dec_rate_1")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"detail":{"error_type":"rate_limited","message":"too many requests"}}`))
	}))
	defer srv.Close()

	client, err := backend.NewClient(backend.Config{
		Provider: backend.Mobius,
		APIKey:   "mbx_test_limits",
		BaseURL:  srv.URL + "/decisions",
	}, decide.WithMaxRetries(0))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	limitCases := []struct {
		name  string
		media []decide.Media
		want  string
	}{
		{
			name: "more than 4 files",
			media: []decide.Media{
				{MIMEType: "image/png", Data: pngBytes},
				{MIMEType: "image/png", Data: pngBytes},
				{MIMEType: "image/png", Data: pngBytes},
				{MIMEType: "image/png", Data: pngBytes},
				{MIMEType: "image/png", Data: pngBytes},
			},
			want: "at most 4",
		},
		{
			name:  "exceeds 20 MiB total",
			media: []decide.Media{{MIMEType: "application/pdf", Data: bigPDF}},
			want:  "20 MiB",
		},
		{
			name:  "URL rejected",
			media: []decide.Media{{MIMEType: "image/png", URL: "https://example.com/a.png"}},
			want:  "inline media bytes only",
		},
	}

	for _, tc := range limitCases {
		t.Run(tc.name, func(t *testing.T) {
			req := decide.NewRequest("state", decide.WithMedia(tc.media...))
			_ = decide.Ask(req, "ok", decide.Noul("ok?"))
			_, err := client.SystemOne(context.Background(), req)
			if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want ErrUnsupported containing %q", err, tc.want)
			}
			if hits != 0 {
				t.Fatalf("expected 0 HTTP calls for invalid media, got %d", hits)
			}
		})
	}

	// Media error response preserves Type and RetryAfter for retries.
	req := decide.NewRequest("state", decide.WithMedia(decide.Media{MIMEType: "image/png", Data: pngBytes}))
	_ = decide.Ask(req, "ok", decide.Noul("ok?"))
	_, err = client.SystemOne(context.Background(), req)
	var apiErr *decide.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *decide.APIError, got %v", err)
	}
	if apiErr.StatusCode != http.StatusTooManyRequests || apiErr.Type != "rate_limited" || apiErr.RetryAfter.Seconds() != 7 || apiErr.RequestID != "dec_rate_1" {
		t.Fatalf("unexpected APIError: status=%d type=%q retryAfter=%v reqID=%q", apiErr.StatusCode, apiErr.Type, apiErr.RetryAfter, apiErr.RequestID)
	}
}

func TestMobiusImagePositions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"clairic","answers":{"name":{"type":"text","text":"Ada","span":[0,3],"found":1}}}`))
	}))
	defer srv.Close()
	client, err := backend.NewClient(backend.Config{Provider: backend.Mobius, APIKey: "test-key", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	req := decide.NewRequest("Ada", decide.WithMedia(decide.Media{MIMEType: "image/png", Data: data}))
	req.Extra = map[string]any{}
	name := decide.Ask(req, "name", decide.Text("Who?"))
	resp, err := client.SystemOne(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := name.From(resp)
	if err != nil || answer.Position != nil {
		t.Fatalf("image answer must have no position: %+v, %v", answer, err)
	}
	if len(req.Media) != 1 || len(req.Extra) != 0 {
		t.Fatal("transport changed the caller's request")
	}
}
