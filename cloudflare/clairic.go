package cloudflare

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/deepnoodle-ai/decide"
)

// Clairic takes a fields map instead of questions and answers in its own
// shape. This file translates both ways, so that the root package decodes
// Clairic's answers as the text, number, date, and spans answers of the
// System One wire format.

func isClairic(model string) bool { return model == "clairic" || model == "clairic-flash" }

// clairicField returns the Clairic field spec for one question's wire form.
// It rejects question members Clairic has no field option for, so that a
// question is never sent with part of its meaning dropped.
func clairicField(key string, raw []byte) (json.RawMessage, error) {
	var q map[string]json.RawMessage
	if err := json.Unmarshal(raw, &q); err != nil {
		return nil, invalid("question has an invalid wire form")
	}
	var typ string
	_ = json.Unmarshal(q["type"], &typ) // validate checked the type
	instructions := q["instructions"]
	var s string
	if json.Unmarshal(instructions, &s) != nil {
		// Clairic's instructions are a string: send other JSON as its text.
		var compact bytes.Buffer
		if err := json.Compact(&compact, instructions); err != nil {
			return nil, invalid("question instructions must be valid JSON")
		}
		s = compact.String()
	}
	field := []member{{"type", typ}, {"instructions", s}}
	allowed := map[string]bool{"type": true, "instructions": true}
	switch typ {
	case "number":
		allowed["unit"] = true
		if u, ok := q["unit"]; ok && !isNull(u) {
			var unit string
			if json.Unmarshal(u, &unit) != nil || unit == "" {
				return nil, invalid(fmt.Sprintf("question %q unit must be a non-empty string", key))
			}
			field = append(field, member{"unit", unit})
		}
	case "spans":
		allowed["max"] = true
		field[0] = member{"type", "list"}
		field = append(field, member{"items", "text"})
		if m, ok := q["max"]; ok && !isNull(m) {
			var n int
			if json.Unmarshal(m, &n) != nil || n < 1 {
				return nil, invalid(fmt.Sprintf("question %q max must be a positive integer", key))
			}
			field = append(field, member{"max_items", n})
		}
	}
	for _, k := range slices.Sorted(maps.Keys(q)) {
		if !allowed[k] {
			return nil, fmt.Errorf("%w: cloudflare: clairic has no option for %s question member %q (question %q)", errors.ErrUnsupported, typ, k, key)
		}
	}
	return writeObject(field, nil)
}

// clairicJSON writes Clairic's request body without media: model, state,
// fields sorted by key, then the request's Extra sorted by key.
func clairicJSON(req *decide.Request) ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(req.Questions))
	for key, q := range req.Questions {
		raw, err := marshalQuestion(q)
		if err != nil {
			return nil, err
		}
		if fields[key], err = clairicField(key, raw); err != nil {
			return nil, err
		}
	}
	fieldsJSON, err := writeObject(nil, fields)
	if err != nil {
		return nil, err
	}
	extra := make(map[string]json.RawMessage, len(req.Extra))
	for k, v := range req.Extra {
		if extra[k], err = json.Marshal(v); err != nil {
			return nil, err
		}
	}
	return writeObject([]member{{"model", req.Model}, {"state", req.State}, {"fields", fieldsJSON}}, extra)
}

// clairicResult rewrites a Clairic result so its answers have the System
// One wire shape. Answers to fields that were not asked, and answers whose
// type does not match the question, are left as they are.
func clairicResult(result json.RawMessage, req *decide.Request) (json.RawMessage, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(result, &top); err != nil {
		return nil, err
	}
	var answersIn map[string]json.RawMessage
	if err := json.Unmarshal(top["answers"], &answersIn); err != nil {
		return nil, err
	}
	for key, raw := range answersIn {
		q, ok := req.Questions[key]
		if !ok {
			continue
		}
		wire, err := marshalQuestion(q)
		if err != nil {
			continue
		}
		var spec map[string]json.RawMessage
		if json.Unmarshal(wire, &spec) != nil {
			continue
		}
		var a map[string]json.RawMessage
		if json.Unmarshal(raw, &a) != nil || a == nil {
			continue
		}
		var got string
		_ = json.Unmarshal(a["type"], &got)
		var out json.RawMessage
		switch typ := q.QuestionType(); {
		case typ == "spans" && got == "list":
			out, err = clairicList(a, spec["max"])
		case (typ == "text" || typ == "number" || typ == "date") && got == typ:
			out, err = clairicValue(typ, a)
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		answersIn[key] = out
	}
	var err error
	if top["answers"], err = writeObject(nil, answersIn); err != nil {
		return nil, err
	}
	return writeObject(nil, top)
}

// clairicValue translates a text, number, or date answer. Found is
// 1 - p_null. A value whose Found is under 0.5 is missing: its value and
// span are null, and Clairic's span and guess move to clairic_span and
// clairic_guess. Clairic gives number and date answers no span, and no
// text as written. A number's unit is Clairic's, never the question's,
// so it is null when Clairic gives none. Other members are kept, except
// value.
func clairicValue(typ string, a map[string]json.RawMessage) (json.RawMessage, error) {
	found, hasFound := probability(a["p_null"])
	missing := hasFound && found < 0.5
	value, ok := a["value"]
	if !ok {
		value = null
	}
	var want byte = '"' // text and date values are strings
	if typ == "number" {
		want = '0'
	}
	usable := !missing && kind(value) == want
	if !usable {
		if !isNull(value) {
			a["clairic_value"] = value // kept, but not used
		}
		value = null
	}
	modeled := []member{{"type", typ}, {typ, value}}
	if typ == "number" {
		unit, ok := a["unit"]
		if ok && kind(unit) == '"' {
			delete(a, "unit")
		} else {
			unit = null
		}
		modeled = append(modeled, member{"unit", unit})
	}
	span := json.RawMessage(null)
	if typ == "text" && usable && validSpan(a["span"]) {
		span = a["span"]
		delete(a, "span")
	}
	if isNull(a["span"]) {
		delete(a, "span")
	}
	modeled = append(modeled, member{"span", span})
	if hasFound {
		modeled = append(modeled, member{"found", found})
	}
	if missing {
		if g, ok := a["guess"]; ok {
			a["clairic_guess"] = g
			delete(a, "guess")
		}
	}
	return writeObject(modeled, rest(a, modeled))
}

// clairicList translates a list of text into a spans answer: one passage
// per string in value, with its span and, when Clairic gives p_nulls, its
// Found. at_least reports that the list filled max.
func clairicList(a map[string]json.RawMessage, max json.RawMessage) (json.RawMessage, error) {
	var values []json.RawMessage
	var spans []json.RawMessage
	var pNulls []json.RawMessage
	_ = json.Unmarshal(a["value"], &values)
	_ = json.Unmarshal(a["spans"], &spans)
	_ = json.Unmarshal(a["p_nulls"], &pNulls)
	passages := make([]json.RawMessage, 0, len(values))
	for i, v := range values {
		if kind(v) != '"' {
			continue
		}
		p := []member{{"text", v}, {"span", json.RawMessage(null)}}
		if i < len(spans) && validSpan(spans[i]) {
			p[1].value = spans[i]
		}
		if i < len(pNulls) {
			if found, ok := probability(pNulls[i]); ok {
				p = append(p, member{"found", found})
			}
		}
		raw, err := writeObject(p, nil)
		if err != nil {
			return nil, err
		}
		passages = append(passages, raw)
	}
	n := 0
	atLeast := max != nil && json.Unmarshal(max, &n) == nil && n > 0 && len(passages) >= n
	if len(passages) == len(values) {
		// value and spans are now redundant with the passages.
		delete(a, "value")
		delete(a, "spans")
	} else {
		a["clairic_value"] = a["value"]
	}
	modeled := []member{{"type", "spans"}, {"spans", passages}, {"count", len(passages)}, {"at_least", atLeast}}
	return writeObject(modeled, rest(a, modeled))
}

// rest returns a's members other than type and value. A member whose name
// a modeled member takes is kept with a clairic_ prefix.
func rest(a map[string]json.RawMessage, modeled []member) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(a))
	for k, v := range a {
		if k == "type" || k == "value" {
			continue
		}
		if slices.ContainsFunc(modeled, func(m member) bool { return m.name == k }) {
			k = "clairic_" + k
		}
		if _, taken := out[k]; !taken {
			out[k] = v
		}
	}
	return out
}

// Passes returns the number of passes Clairic billed for resp, from
// usage.passes. Clairic bills the state and images once per pass, and
// answers each text question in its own pass. It reports false when the
// response has no integral passes count, as for Clef.
func Passes(resp *decide.Response) (int, bool) {
	if resp == nil {
		return 0, false
	}
	raw, ok := resp.Usage.Extra["passes"]
	if !ok {
		return 0, false
	}
	var n int
	if json.Unmarshal(raw, &n) != nil {
		return 0, false
	}
	return n, true
}

var null = json.RawMessage("null")

type member struct {
	name  string
	value any
}

// writeObject writes first in order, then rest sorted by key.
func writeObject(first []member, rest map[string]json.RawMessage) (json.RawMessage, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	write := func(k string, v any) error {
		if buf.Len() > 1 {
			buf.WriteByte(',')
		}
		key, _ := json.Marshal(k)
		buf.Write(key)
		buf.WriteByte(':')
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
		return nil
	}
	for _, m := range first {
		if err := write(m.name, m.value); err != nil {
			return nil, err
		}
	}
	for _, k := range slices.Sorted(maps.Keys(rest)) {
		if err := write(k, rest[k]); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// probability returns 1 - p for a JSON number p.
func probability(raw json.RawMessage) (float64, bool) {
	if kind(raw) != '0' {
		return 0, false
	}
	var p float64
	if json.Unmarshal(raw, &p) != nil {
		return 0, false
	}
	return 1 - p, true
}

// validSpan reports whether raw is [start, end] with 0 <= start <= end.
func validSpan(raw json.RawMessage) bool {
	var s []int
	return json.Unmarshal(raw, &s) == nil && len(s) == 2 && s[0] >= 0 && s[0] <= s[1]
}

// kind returns '"' for a string, '0' for a number, and the first byte of
// other JSON values.
func kind(raw json.RawMessage) byte {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0
	}
	if c := raw[0]; c == '-' || (c >= '0' && c <= '9') {
		return '0'
	}
	return raw[0]
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), null) }
