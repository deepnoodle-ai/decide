package cli

import (
	"strings"
	"testing"
)

func TestConnectOpenAI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	if _, err := connect("openai", ""); err == nil || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Fatalf("missing key: %v", err)
	}
	t.Setenv("OPENAI_API_KEY", "sk-test")
	t.Setenv("OPENAI_BASE_URL", "https://gateway.example.com/v1/")
	if _, err := connect("openai", ""); err != nil {
		t.Fatal(err)
	}
	if got := address("openai"); got != "https://gateway.example.com/v1" {
		t.Fatalf("cache address %q", got)
	}
	if defaultModels["openai"] != "gpt-6-luna" {
		t.Fatalf("default model %q", defaultModels["openai"])
	}
}

func TestKnownModels(t *testing.T) {
	for _, p := range []string{"cloudflare", "openai", "gemini"} {
		if len(knownModels[p]) == 0 || knownModels[p][0] != defaultModels[p] {
			t.Errorf("%s: knownModels %v should start with the default %q", p, knownModels[p], defaultModels[p])
		}
	}
}

func TestConnectGemini(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	if _, err := connect("gemini", ""); err == nil || !strings.Contains(err.Error(), "GEMINI_API_KEY") {
		t.Fatalf("missing key: %v", err)
	}
	t.Setenv("GEMINI_API_KEY", "gm-test")
	t.Setenv("GEMINI_BASE_URL", "https://gateway.example.com/v1beta/")
	if _, err := connect("gemini", ""); err != nil {
		t.Fatal(err)
	}
	if got := address("gemini"); got != "https://gateway.example.com/v1beta" {
		t.Fatalf("cache address %q", got)
	}
}

func TestConnectLiquid(t *testing.T) {
	t.Setenv("LIQUID_API_KEY", "")
	if _, err := connect("liquid", ""); err == nil || !strings.Contains(err.Error(), "LIQUID_API_KEY") {
		t.Fatalf("missing key: %v", err)
	}
	t.Setenv("LIQUID_API_KEY", "liquid_test")
	t.Setenv("LIQUID_BASE_URL", "https://gateway.example.com/decisions/")
	c, err := connect("liquid", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultModel() != "d1.2" || defaultModels["liquid"] != "d1.2" {
		t.Fatalf("default model %q, %q", c.DefaultModel(), defaultModels["liquid"])
	}
	if got := address("liquid"); got != "https://gateway.example.com/decisions" {
		t.Fatalf("cache address %q", got)
	}
}
