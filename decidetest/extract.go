package decidetest

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/deepnoodle-ai/decide"
)

// TextAnswer returns a text answer found with probability 1 at the first
// occurrence of text in state, the way Liquid sends one. It panics if text
// is not in state.
func TextAnswer(state, text string) *decide.TextAnswer {
	a := &decide.TextAnswer{}
	decodeFixture(a, map[string]any{"type": "text", "text": text, "span": locate(state, text), "found": 1})
	return a
}

// NumberAnswer returns a number answer read from asWritten, found with
// probability 1 at its first occurrence in state. unit may be "". It
// panics if asWritten is not in state.
func NumberAnswer(state, asWritten string, value float64, unit string) *decide.NumberAnswer {
	var u any
	if unit != "" {
		u = unit
	}
	a := &decide.NumberAnswer{}
	decodeFixture(a, map[string]any{"type": "number", "number": value, "unit": u, "text": asWritten,
		"span": locate(state, asWritten), "found": 1})
	return a
}

// DateAnswer returns a date answer read from asWritten, with the ISO 8601
// date iso, found with probability 1 at its first occurrence in state. It
// panics if asWritten is not in state.
func DateAnswer(state, asWritten, iso string) *decide.DateAnswer {
	a := &decide.DateAnswer{}
	decodeFixture(a, map[string]any{"type": "date", "date": iso, "text": asWritten,
		"span": locate(state, asWritten), "found": 1})
	return a
}

// SpansAnswer returns a spans answer with one passage per text, each found
// with probability 1 at its first occurrence in state. It panics if a text
// is not in state.
func SpansAnswer(state string, texts ...string) *decide.SpansAnswer {
	spans := make([]any, len(texts))
	for i, t := range texts {
		spans[i] = map[string]any{"text": t, "span": locate(state, t), "found": 1}
	}
	a := &decide.SpansAnswer{}
	decodeFixture(a, map[string]any{"type": "spans", "spans": spans, "count": len(texts), "at_least": false})
	return a
}

// MissingAnswer returns the answer to q when the value is not in the
// state: found 0 for a Text, Number, or Date question, and no passages for
// a Spans question. It returns nil for other question types.
func MissingAnswer(q decide.Question) decide.Answer {
	typ := q.QuestionType()
	v := map[string]any{"type": typ, "found": 0}
	var a decide.Answer
	switch q.(type) {
	case *decide.TextQuestion:
		a = &decide.TextAnswer{}
	case *decide.NumberQuestion:
		a = &decide.NumberAnswer{}
	case *decide.DateQuestion:
		a = &decide.DateAnswer{}
	case *decide.SpansQuestion:
		a = &decide.SpansAnswer{}
		v = map[string]any{"type": typ, "spans": []any{}, "count": 0, "at_least": false}
	default:
		return nil
	}
	decodeFixture(a, v)
	return a
}

// locate returns the span of the first occurrence of text in state, in
// code points, end excluded.
func locate(state, text string) [2]int {
	i := strings.Index(state, text)
	if i < 0 || text == "" {
		panic(fmt.Sprintf("decidetest: %q is not in the state", text))
	}
	start := utf8.RuneCountInString(state[:i])
	return [2]int{start, start + utf8.RuneCountInString(text)}
}

// decodeFixture decodes the wire form v into a, as a response would be.
func decodeFixture(a decide.Answer, v map[string]any) {
	b, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(b, a)
	}
	if err != nil {
		panic("decidetest: " + err.Error())
	}
}
