package cloudflare

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/deepnoodle-ai/decide"
)

func validate(req *decide.Request) error {
	if err := req.Validate(); err != nil {
		return err
	}
	clairic := isClairic(req.Model)
	if !clairic && req.Model != "clef" && req.Model != "clef-flash" {
		return invalid("model must be clef, clef-flash, clairic, or clairic-flash")
	}
	state, _ := json.Marshal(req.State) // req.Validate already checked encoding
	var stateString string
	isString := json.Unmarshal(state, &stateString) == nil
	if !isString && !object(state) && !strings.HasPrefix(strings.TrimSpace(string(state)), "[") {
		return invalid("state must be a string, object, or array")
	}
	if clairic && !isString {
		return fmt.Errorf("%w: cloudflare: %s reads only a string state, not an object or array", errors.ErrUnsupported, req.Model)
	}
	if clairic {
		if _, ok := req.Extra["fields"]; ok {
			return invalid(`Extra key "fields" collides with the questions sent to ` + req.Model)
		}
	} else if len(req.Questions) > 64 {
		return invalid("at most 64 questions are supported")
	}
	for key, q := range req.Questions {
		if clairic {
			if !fieldName(key) {
				return invalid("question IDs for " + req.Model + " must start with an ASCII letter or '_', then use ASCII letters, digits, '_', '.', '-', and contain at most 64 characters")
			}
		} else if len(key) > 100 || !identifier(key, true) {
			return invalid("question IDs must use ASCII letters, digits, '_', '.', '-' and contain at most 100 characters")
		}
		// Check the wire form, so external implementations of a supported
		// question type remain usable. Root validation already checks encoding.
		raw, err := marshalQuestion(q)
		if err != nil {
			return fmt.Errorf("%w: cloudflare question: %w", decide.ErrInvalidRequest, err)
		}
		var wire struct {
			Type         string          `json:"type"`
			Instructions json.RawMessage `json:"instructions"`
			Criteria     json.RawMessage `json:"criteria"`
		}
		if json.Unmarshal(raw, &wire) != nil || wire.Type != q.QuestionType() {
			return invalid("question has an invalid wire type")
		}
		if err := answers(req.Model, key, wire.Type); err != nil {
			return err
		}
		if !content(wire.Instructions) {
			return invalid("question instructions must be a non-empty string, object, or array")
		}
		if clairic {
			if _, err := clairicField(key, raw); err != nil {
				return err
			}
			continue
		}
		switch wire.Type {
		case "choice":
			var options map[string]json.RawMessage
			if json.Unmarshal(wire.Criteria, &options) != nil || len(options) < 2 || len(options) > 255 {
				return invalid("choice requires 2 to 255 options")
			}
			if _, empty := options[""]; empty {
				return invalid("choice option IDs must not be empty")
			}
		case "score":
			var levels []json.RawMessage
			if json.Unmarshal(wire.Criteria, &levels) != nil || len(levels) < 2 || len(levels) > 10 {
				return invalid("score requires 2 to 10 levels")
			}
		}
	}
	return nil
}

// answers reports whether model answers questions of type typ. A type it
// does not answer wraps errors.ErrUnsupported and names the type and model.
func answers(model, key, typ string) error {
	if isClairic(model) {
		switch typ {
		case "text", "number", "date", "spans":
			return nil
		}
		return fmt.Errorf("%w: cloudflare: %s answers only text, number, date, and spans questions, not %q (question %q)", errors.ErrUnsupported, model, typ, key)
	}
	switch typ {
	case "noul", "choice", "score":
		return nil
	}
	return fmt.Errorf("%w: cloudflare: %s answers only noul, choice, and score questions, not %q (question %q)", errors.ErrUnsupported, model, typ, key)
}

// fieldName reports whether s is a Clairic field name:
// ^[A-Za-z_][A-Za-z0-9_.\-]{0,63}$.
func fieldName(s string) bool {
	if len(s) > 64 || !identifier(s, true) {
		return false
	}
	c := s[0]
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func marshalQuestion(q decide.Question) (raw []byte, err error) {
	defer func() {
		if recover() != nil {
			err = invalid("question JSON encoding panicked")
		}
	}()
	return q.MarshalJSON()
}

func identifier(s string, dots bool) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-' || (dots && c == '.')) {
			return false
		}
	}
	return true
}

func content(raw json.RawMessage) bool {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s) != ""
	}
	trim := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[")
}

func invalid(message string) error {
	return fmt.Errorf("%w: cloudflare: %s", decide.ErrInvalidRequest, message)
}
