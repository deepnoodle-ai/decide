package backend

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/deepnoodle-ai/decide"
)

const (
	mobiusBaseURL       = "https://api.mobiusops.com/decisions"
	mobiusMaxMediaFiles = 4
	mobiusMaxMediaBytes = 20 << 20 // 20 MiB total decoded bytes
)

// mobiusTransport speaks Mobius Cloud's managed System One endpoint
// (POST /decisions/v1/systemone and GET /decisions/v1/models). It accepts all
// judgment and extraction question types as well as optional inline base64
// media (up to 4 files, 20 MiB decoded total; no URLs).
type mobiusTransport struct {
	*decide.HTTPTransport
}

type mobiusWireMedia struct {
	MIMEType string `json:"mime_type"`
	Data     []byte `json:"data"`
}

func newMobiusTransport(cfg Config) (decide.Transport, error) {
	if cfg.AccountID != "" {
		return nil, fmt.Errorf("%w: backend AccountID is only for Cloudflare", decide.ErrInvalidRequest)
	}
	ht, err := decide.NewHTTPTransport(decide.HTTPTransportConfig{
		APIKey:     cfg.APIKey,
		BaseURL:    cmp.Or(cfg.BaseURL, mobiusBaseURL),
		HTTPClient: cfg.HTTPClient,
		UserAgent:  cfg.UserAgent,
	})
	if err != nil {
		return nil, err
	}
	return &mobiusTransport{ht}, nil
}

// CheckMedia validates inline media attachments against Mobius Cloud's
// System One limits before any network call: at most 4 files, at most 20 MiB
// total decoded bytes, and inline bytes only (URLs are rejected).
func (t *mobiusTransport) CheckMedia(req *decide.Request) error {
	if len(req.Media) == 0 {
		return nil
	}
	if len(req.Media) > mobiusMaxMediaFiles {
		return fmt.Errorf("%w: mobius accepts at most %d media files per request (got %d)",
			errors.ErrUnsupported, mobiusMaxMediaFiles, len(req.Media))
	}
	var total int64
	for i, m := range req.Media {
		if m.URL != "" {
			return fmt.Errorf("%w: mobius takes inline media bytes only, not URLs (media[%d])",
				errors.ErrUnsupported, i)
		}
		total += int64(len(m.Data))
		if total > mobiusMaxMediaBytes {
			return fmt.Errorf("%w: mobius accepts at most 20 MiB of decoded media per request (media[%d] exceeds limit)",
				errors.ErrUnsupported, i)
		}
	}
	return nil
}

// SystemOne sends one POST /v1/systemone attempt to Mobius Cloud. Requests
// without media delegate directly to HTTPTransport; requests with media
// include the inline base64 media array.
func (t *mobiusTransport) SystemOne(ctx context.Context, req *decide.Request) (*decide.Response, error) {
	if err := t.CheckMedia(req); err != nil {
		return nil, err
	}
	if len(req.Media) == 0 {
		return t.HTTPTransport.SystemOne(ctx, req)
	}
	// Request.Validate reserves "media" for transports. Add it only to
	// the wire copy. encoding/json encodes the byte slices as base64.
	files := make([]mobiusWireMedia, len(req.Media))
	for i, m := range req.Media {
		files[i] = mobiusWireMedia{MIMEType: m.MIMEType, Data: m.Data}
	}
	wire := *req
	wire.Media = nil
	wire.Extra = make(map[string]any, len(req.Extra)+1)
	maps.Copy(wire.Extra, req.Extra)
	wire.Extra["media"] = files
	return t.HTTPTransport.SystemOne(ctx, &wire)
}

var _ decide.MediaTransport = (*mobiusTransport)(nil)
