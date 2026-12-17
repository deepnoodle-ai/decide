// Package backend selects a decision provider during decide.Client construction.
// Requests, typed handles, retries, and answer validation use the same decide
// API for every provider.
//
// Config supplies connection settings explicitly. NewClient reads no
// environment variables, so a TypeSafe environment cannot affect Cloudflare
// or vice versa. Applications can load configuration from their own source.
//
// # Media
//
// Attach an image, PDF, audio clip, or video with decide.WithMedia. The
// request code is the same for every provider. A provider that cannot take
// a file returns an error wrapping errors.ErrUnsupported before any network
// call; the message names the provider, the file, and the limit or what it
// takes. A file that is wrong on every provider, such as PNG bytes declared
// as image/jpeg or an http:// URL, returns decide.ErrInvalidRequest.
//
//	             TypeSafe, Liquid  Cloudflare        OpenAI              Gemini
//	image bytes  no                PNG, JPEG, WebP   PNG, JPEG, WebP     PNG, JPEG, WebP, HEIC, HEIF, GIF, BMP, TIFF
//	image URL    no                no                yes                 yes
//	PDF          no                no                no                  bytes or URL
//	audio        no                no                no                  bytes or URL
//	video        no                no                no                  bytes or URL, not YouTube
//	limits                         4 images; 4 MiB   1,500 images;       100 MB of inline base64,
//	                               and 16 MP each;   512 MB a request    50 MB when a PDF is inline
//	                               8 MiB in all
//
// Mobius takes up to four inline files totaling 20 MiB before base64
// encoding. For image extraction, use a string state and value questions
// with the auto or clairic model.
//
// TypeSafe's Jev reads images only as a preview, and decide does not send
// them yet. decide sends Liquid text only. A photo from a phone camera is
// often more than 4 MiB: resize it for Cloudflare.
//
// A request with media gets a 5-minute attempt timeout, unless
// decide.WithAttemptTimeout or decide.WithCallAttemptTimeout sets one, and
// an attempt that reaches it is not retried. Other failures, such as a 503
// or a reset connection, are retried as usual. So with the default two
// retries, the worst case for one call is three attempts of up to 5
// minutes each, plus the backoff between them: more than 15 minutes.
// Bound the whole call with a context deadline, and lower the retries
// with decide.WithMaxRetries or decide.WithCallMaxRetries:
//
//	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
//	defer cancel()
//	e, err := decide.Eval(ctx, client, "A photo of a store receipt.",
//		decide.Noul("Can you read the total?"),
//		decide.WithMedia(decide.Media{MIMEType: "image/jpeg", Data: photo}))
//
// # Question types
//
// TypeSafe, OpenAI, Gemini, and Cloudflare's Clef answer noul, choice, and
// score questions. Liquid answers those and the extraction types text,
// number, date, and spans. Cloudflare's Clairic answers only the
// extraction types, about a string state. A request
// with a type its provider does not answer returns an error wrapping
// errors.ErrUnsupported before any network call, and the message names the
// type and the question key. decide never splits a request across
// providers or calls.
//
// To test a provider's media rules, set Config.BaseURL to an
// httptest.Server: a file the provider cannot take never reaches it, and a
// file it takes arrives in the provider's wire form. To test code that
// attaches files, use decidetest.AcceptMedia.
package backend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/cloudflare"
	"github.com/deepnoodle-ai/decide/gemini"
	"github.com/deepnoodle-ai/decide/internal/media"
	"github.com/deepnoodle-ai/decide/openai"
)

// Provider identifies the service used by a client.
type Provider string

const (
	// TypeSafe uses the TypeSafe System One API. The default model is jev-1.16.0.
	TypeSafe Provider = "typesafe"
	// Liquid uses Liquid's decisions API, which implements the System One
	// API at https://api.liquid.ai/decisions. The default model is d1.2.
	Liquid Provider = "liquid"
	// Cloudflare uses Workers AI. The default model is clef.
	Cloudflare Provider = "cloudflare"
	// OpenAI uses the Decisions API, in beta. The default model is gpt-6-luna.
	OpenAI Provider = "openai"
	// Gemini uses the Gemini Decisions API, in beta. The default model is
	// gemini-decision-2.
	Gemini Provider = "gemini"
	// Mobius uses Mobius Cloud's managed System One endpoint at
	// https://api.mobiusops.com/decisions. The default model is auto, which
	// routes across configured providers with automatic failover.
	Mobius Provider = "mobius"
)

// Config selects a provider and its connection settings. APIKey is a
// TypeSafe API key, Liquid API key, Cloudflare Workers AI API token, OpenAI
// API key, or Gemini API key, depending on Provider.
// AccountID is required only for Cloudflare. Provider must be explicit.
type Config struct {
	Provider   Provider
	APIKey     string
	AccountID  string
	Model      string       // empty: the provider's default model
	BaseURL    string       // empty: provider default
	HTTPClient *http.Client // nil: provider default
	UserAgent  string
}

// String describes cfg with its API key redacted.
func (c Config) String() string {
	s := fmt.Sprintf("backend.Config{Provider:%q APIKey:[REDACTED] AccountID:%q Model:%q BaseURL:%q}", c.Provider, c.AccountID, c.Model, c.BaseURL)
	if c.APIKey != "" {
		s = strings.ReplaceAll(s, c.APIKey, "[REDACTED]")
	}
	return s
}

// GoString describes cfg with its API key redacted.
func (c Config) GoString() string { return c.String() }

// LogValue describes cfg with its API key redacted.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// NewClient builds a client for cfg.Provider. Changing Config selects the
// backend without changing request code. It reads no environment variables.
// opts configure shared client behavior, such as logging, retries, timeouts,
// and validation. Set connection settings through cfg, not through opts.
// WithModel can override cfg.Model. The selected transport cannot be replaced
// through opts; options that configure native HTTP settings return an error.
func NewClient(cfg Config, opts ...decide.ClientOption) (*decide.Client, error) {
	var transport decide.Transport
	var err error
	model := cfg.Model
	switch cfg.Provider {
	case TypeSafe:
		if cfg.AccountID != "" {
			return nil, fmt.Errorf("%w: backend AccountID is only for Cloudflare", decide.ErrInvalidRequest)
		}
		transport, err = newSystemOne(cfg, TypeSafe, "")
		if model == "" {
			model = "jev-1.16.0"
		}
	case Liquid:
		if cfg.AccountID != "" {
			return nil, fmt.Errorf("%w: backend AccountID is only for Cloudflare", decide.ErrInvalidRequest)
		}
		transport, err = newSystemOne(cfg, Liquid, liquidBaseURL)
		if model == "" {
			model = "d1.2"
		}
	case Cloudflare:
		transport, err = cloudflare.NewTransport(cloudflare.Config{
			APIToken: cfg.APIKey, AccountID: cfg.AccountID, BaseURL: cfg.BaseURL,
			HTTPClient: cfg.HTTPClient, UserAgent: cfg.UserAgent,
		})
		if model == "" {
			model = "clef"
		}
	case OpenAI:
		if cfg.AccountID != "" {
			return nil, fmt.Errorf("%w: backend AccountID is only for Cloudflare", decide.ErrInvalidRequest)
		}
		transport, err = openai.NewTransport(openai.Config{
			APIKey: cfg.APIKey, BaseURL: cfg.BaseURL, HTTPClient: cfg.HTTPClient, UserAgent: cfg.UserAgent,
		})
		if model == "" {
			model = "gpt-6-luna"
		}
	case Gemini:
		if cfg.AccountID != "" {
			return nil, fmt.Errorf("%w: backend AccountID is only for Cloudflare", decide.ErrInvalidRequest)
		}
		transport, err = gemini.NewTransport(gemini.Config{
			APIKey: cfg.APIKey, BaseURL: cfg.BaseURL, HTTPClient: cfg.HTTPClient, UserAgent: cfg.UserAgent,
		})
		if model == "" {
			model = "gemini-decision-2"
		}
	case Mobius:
		transport, err = newMobiusTransport(cfg)
		if model == "" {
			model = "auto"
		}
	default:
		return nil, fmt.Errorf("%w: backend Provider must be typesafe, liquid, cloudflare, openai, gemini, or mobius", decide.ErrInvalidRequest)
	}
	if err != nil {
		return nil, err
	}
	all := []decide.ClientOption{decide.WithModel(model)}
	all = append(all, opts...)
	all = append(all, decide.WithoutEnvironment(), decide.WithTransport(transport))
	return decide.NewClient(all...)
}

const liquidBaseURL = "https://api.liquid.ai/decisions"

// extractionTypes are the question types Liquid answers and TypeSafe does
// not. They are wire strings, so the check needs no Go types for them.
var extractionTypes = map[string]bool{"text": true, "number": true, "date": true, "spans": true}

// systemOne is the root HTTP transport for a provider that speaks the
// System One API. TypeSafe and Liquid take the same request, so it checks
// question types and media itself, before any network call, and names the
// provider in its errors.
type systemOne struct {
	*decide.HTTPTransport
	provider Provider
}

func newSystemOne(cfg Config, p Provider, defaultBaseURL string) (decide.Transport, error) {
	base := cfg.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	t, err := decide.NewHTTPTransport(decide.HTTPTransportConfig{
		APIKey: cfg.APIKey, BaseURL: base, HTTPClient: cfg.HTTPClient, UserAgent: cfg.UserAgent,
	})
	if err != nil {
		return nil, err
	}
	return &systemOne{HTTPTransport: t, provider: p}, nil
}

// CheckMedia rejects every file: decide sends neither provider media yet.
func (t *systemOne) CheckMedia(req *decide.Request) error {
	if t.provider == TypeSafe || len(req.Media) == 0 {
		return t.HTTPTransport.CheckMedia(req)
	}
	m := req.Media[0]
	what := "files"
	if k := m.Kind(); k != "" {
		what = media.Plural(string(k))
	}
	return fmt.Errorf("%w: %s reads text only in decide (media[0], %s); choose a provider that reads %s, such as backend.Gemini",
		errors.ErrUnsupported, t.provider, m.MIMEType, what)
}

// SystemOne rejects a question type the provider does not answer, then
// sends one attempt.
func (t *systemOne) SystemOne(ctx context.Context, req *decide.Request) (*decide.Response, error) {
	if t.provider == TypeSafe {
		for _, key := range slices.Sorted(maps.Keys(req.Questions)) {
			q := req.Questions[key]
			if q == nil {
				continue
			}
			if typ := q.QuestionType(); extractionTypes[typ] {
				return nil, fmt.Errorf("%w: typesafe does not answer %q questions (questions[%q]); backend.Liquid answers text, number, date, and spans",
					errors.ErrUnsupported, typ, key)
			}
		}
	}
	if err := t.CheckMedia(req); err != nil {
		return nil, err
	}
	return t.HTTPTransport.SystemOne(ctx, req)
}
