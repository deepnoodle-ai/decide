package decide

import (
	"encoding/json"
	"fmt"
)

// TextAnswer is the answer to a TextQuestion. Value is the text as written
// in the state.
//
// The value is missing when Found is under 0.5; Value and Position are then
// nil. A value that is not missing but has a nil Value is unreadable.
type TextAnswer struct {
	Value    *string   // nil when missing or unreadable
	Position *Position // nil when missing or not given; see Position
	Found    *float64  // the probability that the value is in the state; nil when the provider gave none
	Extra    map[string]json.RawMessage

	src wireSource
}

// NumberAnswer is the answer to a NumberQuestion. Value is read, not
// converted: "1 234,50 EUR" reads as 1234.5 with the unit "EUR".
type NumberAnswer struct {
	Value     *float64 // nil when missing or unreadable
	Unit      string   // such as "EUR"; "" when none
	AsWritten string   // the text the value was read from, such as "1 234,50 EUR"
	Position  *Position
	Found     *float64
	Extra     map[string]json.RawMessage

	src wireSource
}

// DateAnswer is the answer to a DateQuestion.
type DateAnswer struct {
	Value     *string // ISO 8601, as the provider returned it; nil when missing or unreadable
	AsWritten string  // the text the date was read from, such as "03/04/2026"
	Position  *Position
	Found     *float64
	Extra     map[string]json.RawMessage

	src wireSource
}

// SpansAnswer is the answer to a SpansQuestion: the passages found, in the
// order the provider returned them. A passage whose Found is under 0.5 is
// not in the state, so decoding drops it. Members such as "count" and
// "presence" stay in Extra.
type SpansAnswer struct {
	Passages []Passage
	AtLeast  bool // every slot was used; the state may hold more passages
	Extra    map[string]json.RawMessage
}

// Passage is one passage of a SpansAnswer.
type Passage struct {
	Text     string
	Position *Position
	Found    *float64
	Extra    map[string]json.RawMessage

	src wireSource
}

// wireSource is a value's position as the provider sent it: span counts
// code points of the state, end excluded, and path is the RFC 6901 pointer
// of the string it lies in. MarshalJSON writes them back unchanged.
type wireSource struct {
	span []int
	path *string
}

// AnswerType returns "text".
func (a *TextAnswer) AnswerType() string { return typeText }

// AnswerType returns "number".
func (a *NumberAnswer) AnswerType() string { return typeNumber }

// AnswerType returns "date".
func (a *DateAnswer) AnswerType() string { return typeDate }

// AnswerType returns "spans".
func (a *SpansAnswer) AnswerType() string { return typeSpans }

// Missing reports whether the value is not in the state: Found is set and
// under 0.5.
func (a *TextAnswer) Missing() bool { return isMissing(a.Found) }

// Missing reports whether the value is not in the state: Found is set and
// under 0.5.
func (a *NumberAnswer) Missing() bool { return isMissing(a.Found) }

// Missing reports whether the value is not in the state: Found is set and
// under 0.5.
func (a *DateAnswer) Missing() bool { return isMissing(a.Found) }

func isMissing(found *float64) bool { return found != nil && *found < 0.5 }

// Decoding. Every member may be absent or null. When found is under 0.5,
// the value, text, span, and path are not read into the fields, so a
// missing value has no value and no position on every provider; members
// that were not null stay in Extra.

// UnmarshalJSON decodes a text answer.
func (a *TextAnswer) UnmarshalJSON(data []byte) error {
	var v TextAnswer
	var err error
	v.Found, v.src, v.Extra, err = decodeValue(data, map[string]any{"text": &v.Value})
	if err != nil {
		return fmt.Errorf("decide: text answer: %w", err)
	}
	*a = v
	return nil
}

// UnmarshalJSON decodes a number answer.
func (a *NumberAnswer) UnmarshalJSON(data []byte) error {
	var v NumberAnswer
	var err error
	v.Found, v.src, v.Extra, err = decodeValue(data, map[string]any{
		"number": &v.Value,
		"unit":   &v.Unit,
		"text":   &v.AsWritten,
	})
	if err != nil {
		return fmt.Errorf("decide: number answer: %w", err)
	}
	*a = v
	return nil
}

// UnmarshalJSON decodes a date answer.
func (a *DateAnswer) UnmarshalJSON(data []byte) error {
	var v DateAnswer
	var err error
	v.Found, v.src, v.Extra, err = decodeValue(data, map[string]any{
		"date": &v.Value,
		"text": &v.AsWritten,
	})
	if err != nil {
		return fmt.Errorf("decide: date answer: %w", err)
	}
	*a = v
	return nil
}

// UnmarshalJSON decodes a spans answer.
func (a *SpansAnswer) UnmarshalJSON(data []byte) error {
	var v SpansAnswer
	var spans []json.RawMessage
	_, extra, err := decodeFields(data, map[string]any{"spans": &spans, "at_least": &v.AtLeast})
	if err != nil {
		return fmt.Errorf("decide: spans answer: %w", err)
	}
	v.Extra = extra
	for i, raw := range spans {
		var p Passage
		p.Found, p.src, p.Extra, err = decodeValue(raw, map[string]any{"text": &p.Text})
		if err != nil {
			return fmt.Errorf("decide: spans answer: passage %d: %w", i, err)
		}
		if isMissing(p.Found) {
			// Not in the state, as a missing value. The provider's count
			// included it, so MarshalJSON counts the kept passages.
			delete(v.Extra, "count")
			continue
		}
		v.Passages = append(v.Passages, p)
	}
	*a = v
	return nil
}

// decodeValue decodes found, span, path, and the members named in fields
// into their targets. Absent and null members leave their targets zero.
// It returns the members it did not read, other than "type".
func decodeValue(data []byte, fields map[string]any) (found *float64, src wireSource, extra map[string]json.RawMessage, err error) {
	m, err := decodeObject(data)
	if err != nil {
		return nil, src, nil, err
	}
	if err := decodeOptional(m, "found", &found); err != nil {
		return nil, src, nil, err
	}
	missing := isMissing(found)
	targets := map[string]any{"span": &src.span, "path": &src.path}
	for k, t := range fields {
		targets[k] = t
	}
	for k, raw := range m {
		if k == "type" || k == "found" || isNull(raw) {
			continue
		}
		t, ok := targets[k]
		if !ok || missing {
			if extra == nil {
				extra = make(map[string]json.RawMessage)
			}
			extra[k] = raw
			continue
		}
		if err := json.Unmarshal(raw, t); err != nil {
			return nil, wireSource{}, nil, fmt.Errorf("%q: %w", k, err)
		}
	}
	return found, src, extra, nil
}

// decodeOptional decodes m[name] into target when it is present and not
// null.
func decodeOptional(m map[string]json.RawMessage, name string, target any) error {
	raw, ok := m[name]
	if !ok || isNull(raw) {
		return nil
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("%q: %w", name, err)
	}
	return nil
}

// Encoding. MarshalJSON writes the wire form: "type" first, then every
// modeled member (null when unset, or the member kept in Extra for a
// missing value), then the rest of Extra sorted by key. The span and path
// are the provider's, in code points, not Position's byte offsets.

// MarshalJSON writes the wire form of a text answer.
func (a *TextAnswer) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeText)
	member(w, "text", a.Value, a.Extra)
	w.source(a.src, a.Found, a.Extra)
	w.rawExtra(a.Extra, "type", "text", "span", "found", "path")
	return w.bytes()
}

// MarshalJSON writes the wire form of a number answer.
func (a *NumberAnswer) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeNumber)
	member(w, "number", a.Value, a.Extra)
	member(w, "unit", nonEmpty(a.Unit), a.Extra)
	member(w, "text", nonEmpty(a.AsWritten), a.Extra)
	w.source(a.src, a.Found, a.Extra)
	w.rawExtra(a.Extra, "type", "number", "unit", "text", "span", "found", "path")
	return w.bytes()
}

// MarshalJSON writes the wire form of a date answer.
func (a *DateAnswer) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeDate)
	member(w, "date", a.Value, a.Extra)
	member(w, "text", nonEmpty(a.AsWritten), a.Extra)
	w.source(a.src, a.Found, a.Extra)
	w.rawExtra(a.Extra, "type", "date", "text", "span", "found", "path")
	return w.bytes()
}

// MarshalJSON writes the wire form of a spans answer. "count" is taken
// from Extra, or is the number of passages. Decoding removes the
// provider's count when it drops a passage.
func (a *SpansAnswer) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeSpans)
	passages := a.Passages
	if passages == nil {
		passages = []Passage{}
	}
	w.field("spans", passages)
	if raw, ok := a.Extra["count"]; ok {
		w.rawField("count", raw)
	} else {
		w.field("count", len(a.Passages))
	}
	w.field("at_least", a.AtLeast)
	w.rawExtra(a.Extra, "type", "spans", "count", "at_least")
	return w.bytes()
}

// MarshalJSON writes the wire form of one passage.
func (p Passage) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	member(w, "text", nonEmpty(p.Text), p.Extra)
	w.source(p.src, p.Found, p.Extra)
	w.rawExtra(p.Extra, "text", "span", "found", "path")
	return w.bytes()
}

// member writes v, or extra[key] when v is nil, or null.
func member[T any](w *objectWriter, key string, v *T, extra map[string]json.RawMessage) {
	if v != nil {
		w.field(key, *v)
	} else if raw, ok := extra[key]; ok {
		w.rawField(key, raw)
	} else {
		w.rawField(key, []byte("null"))
	}
}

// source writes span, found, and path (path only when there is one).
func (w *objectWriter) source(src wireSource, found *float64, extra map[string]json.RawMessage) {
	member(w, "span", spanPtr(src.span), extra)
	w.field("found", found)
	if src.path != nil {
		w.field("path", *src.path)
	} else if raw, ok := extra["path"]; ok {
		w.rawField("path", raw)
	}
}

func spanPtr(s []int) *[]int {
	if s == nil {
		return nil
	}
	return &s
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
