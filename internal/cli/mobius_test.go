package cli

import (
	"testing"

	"github.com/deepnoodle-ai/decide/internal/template"
)

func TestMobiusMediaProviderAccepted(t *testing.T) {
	tpl, err := template.LoadBuiltin("receipt-quality")
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	if err := checkMediaProvider(tpl, "mobius"); err != nil {
		t.Fatalf("checkMediaProvider(receipt-quality, mobius) = %v, want nil", err)
	}
	if got := mediaLimit("mobius", template.PDF); got != 20<<20 {
		t.Fatalf("mediaLimit(mobius, pdf) = %d, want 20 MiB", got)
	}
	opts := mediaOptions("mobius")
	for _, kind := range mediaKinds {
		if _, ok := opts[kind]; !ok {
			t.Errorf("mediaOptions(mobius) missing %s", kind)
		}
	}
}
