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
