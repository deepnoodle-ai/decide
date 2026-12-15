package backend

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/deepnoodle-ai/decide"
)

const (
	mobiusBaseURL           = "https://api.mobiusops.com/decisions"
	mobiusMaxMediaFiles     = 4
	mobiusMaxMediaBytes     = 20 << 20 // 20 MiB total decoded bytes
	mobiusMaxResponseBytes  = 32 << 20
	mobiusRequestIDHeader   = "x-typesafe-request-id"
	mobiusMinRedactKeyBytes = 8
)

// mobiusTransport speaks Mobius Cloud's managed System One endpoint
// (POST /decisions/v1/systemone and GET /decisions/v1/models). It accepts all
// judgment and extraction question types as well as optional inline base64
// media (up to 4 files, 20 MiB decoded total; no URLs).
type mobiusTransport struct {
	*decide.HTTPTransport
	apiKey    string
	baseURL   string
	hc        *http.Client
	userAgent string
}

type mobiusWireMedia struct {
	MIMEType string `json:"mime_type"`
	Data     string `json:"data"`
}

func newMobiusTransport(cfg Config) (decide.Transport, error) {
	if cfg.AccountID != "" {
		return nil, fmt.Errorf("%w: backend AccountID is only for Cloudflare", decide.ErrInvalidRequest)
	}
	if cfg.APIKey == "" {
		return nil, decide.ErrNoAPIKey
	}
	rawBase := cmp.Or(cfg.BaseURL, mobiusBaseURL)
	u, err := url.Parse(rawBase)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("decide: base URL %q must be an absolute http or https URL", rawBase)
	}
	base := strings.TrimRight(rawBase, "/")

	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Transport: http.DefaultTransport}
	}
	ua := "decide-go/" + decide.Version
	if cfg.UserAgent != "" {
		ua = cfg.UserAgent + " " + ua
	}
	ht, err := decide.NewHTTPTransport(decide.HTTPTransportConfig{
		APIKey:     cfg.APIKey,
		BaseURL:    base,
		HTTPClient: hc,
		UserAgent:  cfg.UserAgent,
	})
	if err != nil {
		return nil, err
	}
	return &mobiusTransport{
		HTTPTransport: ht,
		apiKey:        cfg.APIKey,
		baseURL:       base,
		hc:            hc,
		userAgent:     ua,
	}, nil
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
	body, err := marshalMobiusRequest(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", decide.ErrInvalidRequest, err)
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL+"/v1/systemone", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Authorization", "Bearer "+t.apiKey)
	hreq.Header.Set("Accept", "application/json")
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("User-Agent", t.userAgent)
	hreq.Header.Set("X-TypeSafe-SDK", "decide-go/"+decide.Version)
	hreq.Header.Set("X-TypeSafe-Runtime", "go/"+runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH)
	if n := decide.Attempt(ctx); n > 0 {
		hreq.Header.Set("X-TypeSafe-Retry-Count", strconv.Itoa(n))
	}

	hresp, err := t.hc.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer hresp.Body.Close()

	rb, err := io.ReadAll(io.LimitReader(hresp.Body, mobiusMaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(rb) > mobiusMaxResponseBytes {
		return nil, fmt.Errorf("%w: body exceeds %d bytes", decide.ErrDecode, mobiusMaxResponseBytes)
	}
	rb = t.redact(rb)
	if hresp.StatusCode < 200 || hresp.StatusCode > 299 {
		return nil, parseMobiusAPIError(hresp.StatusCode, hresp.Header, rb)
	}
	resp, err := decide.DecodeResponse(rb, req)
	if err != nil {
		return nil, fmt.Errorf("%w: status %d: %v", decide.ErrDecode, hresp.StatusCode, err)
	}
	resp.RequestID = hresp.Header.Get(mobiusRequestIDHeader)
	resp.Header = hresp.Header
	resp.Raw = rb
	return resp, nil
}

func marshalMobiusRequest(req *decide.Request) ([]byte, error) {
	base, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	mediaWire := make([]mobiusWireMedia, len(req.Media))
	for i, m := range req.Media {
		mediaWire[i] = mobiusWireMedia{
			MIMEType: m.MIMEType,
			Data:     base64.StdEncoding.EncodeToString(m.Data),
		}
	}
	mb, err := json.Marshal(mediaWire)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(base)
	if len(trimmed) < 2 || trimmed[len(trimmed)-1] != '}' {
		return nil, errors.New("unexpected marshaled request object")
	}
	var out bytes.Buffer
	out.Grow(len(trimmed) + len(mb) + 12)
	out.Write(trimmed[:len(trimmed)-1])
	out.WriteString(`,"media":`)
	out.Write(mb)
	out.WriteByte('}')
	return out.Bytes(), nil
}

func (t *mobiusTransport) redact(b []byte) []byte {
	if len(t.apiKey) < mobiusMinRedactKeyBytes || !bytes.Contains(b, []byte(t.apiKey)) {
		return b
	}
	return bytes.ReplaceAll(b, []byte(t.apiKey), []byte("[REDACTED]"))
}

func parseMobiusAPIError(status int, header http.Header, body []byte) *decide.APIError {
	apiErr := &decide.APIError{
		StatusCode: status,
		RequestID:  header.Get(mobiusRequestIDHeader),
		Body:       body,
	}
	if d, ok := parseMobiusRetryAfter(header.Get("Retry-After"), time.Now()); ok {
		apiErr.RetryAfter = d
	}
	var envelope struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &envelope) == nil && len(envelope.Detail) > 0 {
		var obj struct {
			ErrorType string `json:"error_type"`
			Message   string `json:"message"`
		}
		if json.Unmarshal(envelope.Detail, &obj) == nil && (obj.ErrorType != "" || obj.Message != "") {
			apiErr.Type = obj.ErrorType
			apiErr.Message = obj.Message
		} else {
			var details []decide.ValidationDetail
			if json.Unmarshal(envelope.Detail, &details) == nil && len(details) > 0 {
				apiErr.Details = details
				apiErr.Type = details[0].Type
				apiErr.Message = details[0].Msg
			}
		}
	}
	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(status)
	}
	return apiErr
}

func parseMobiusRetryAfter(raw string, now time.Time) (time.Duration, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs < 0 {
			return 0, true
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(raw); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

var _ decide.MediaTransport = (*mobiusTransport)(nil)
