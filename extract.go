package decide

import (
	"fmt"
	"math"
)

// Wire names of the extraction question and answer types.
const (
	typeText   = "text"
	typeNumber = "number"
	typeDate   = "date"
	typeSpans  = "spans"
)

// maxSpansLimit is the most passages a Spans question may ask for.
const maxSpansLimit = 64

// TextQuestion reads one value from the state as text, such as an invoice
// number or a name. Its answer is the text as written, with its position.
type TextQuestion struct {
	Instructions any
	Extra        map[string]any
}

// NumberQuestion reads one number from the state, such as a total. The
// answer is the parsed number, its unit, and the text as written.
type NumberQuestion struct {
	Instructions any
	Unit         string // the unit to read the number in, such as "EUR"; "" omits "unit"
	Extra        map[string]any
}

// DateQuestion reads one date from the state. The answer is the date in
// ISO 8601 and the text as written.
type DateQuestion struct {
	Instructions any
	Extra        map[string]any
}

// SpansQuestion finds every passage of a kind in the state, such as every
// piece of personal data.
type SpansQuestion struct {
	Instructions any
	Max          int // the most passages to read, 1 to 64; 0 omits "max" (the provider's default)
	Extra        map[string]any
}

// QuestionType returns "text".
func (q *TextQuestion) QuestionType() string { return typeText }

// QuestionType returns "number".
func (q *NumberQuestion) QuestionType() string { return typeNumber }

// QuestionType returns "date".
func (q *DateQuestion) QuestionType() string { return typeDate }

// QuestionType returns "spans".
func (q *SpansQuestion) QuestionType() string { return typeSpans }

// NewAnswer returns a new *TextAnswer.
func (q *TextQuestion) NewAnswer() *TextAnswer { return &TextAnswer{} }

// NewAnswer returns a new *NumberAnswer.
func (q *NumberQuestion) NewAnswer() *NumberAnswer { return &NumberAnswer{} }

// NewAnswer returns a new *DateAnswer.
func (q *DateQuestion) NewAnswer() *DateAnswer { return &DateAnswer{} }

// NewAnswer returns a new *SpansAnswer.
func (q *SpansQuestion) NewAnswer() *SpansAnswer { return &SpansAnswer{} }

// MakeAnswer returns q.NewAnswer().
func (q *TextQuestion) MakeAnswer() Answer { return q.NewAnswer() }

// MakeAnswer returns q.NewAnswer().
func (q *NumberQuestion) MakeAnswer() Answer { return q.NewAnswer() }

// MakeAnswer returns q.NewAnswer().
func (q *DateQuestion) MakeAnswer() Answer { return q.NewAnswer() }

// MakeAnswer returns q.NewAnswer().
func (q *SpansQuestion) MakeAnswer() Answer { return q.NewAnswer() }

// Builders.

// Text builds a Text question.
func Text(instructions any) *TextQuestion {
	return &TextQuestion{Instructions: instructions}
}

// NumberOption configures a NumberQuestion built by Number.
type NumberOption func(*NumberQuestion)

// Number builds a Number question.
func Number(instructions any, opts ...NumberOption) *NumberQuestion {
	q := &NumberQuestion{Instructions: instructions}
	for _, o := range opts {
		o(q)
	}
	return q
}

// Unit sets the unit a Number question reads its value in, such as "EUR".
func Unit(unit string) NumberOption {
	return func(q *NumberQuestion) { q.Unit = unit }
}

// Date builds a Date question.
func Date(instructions any) *DateQuestion {
	return &DateQuestion{Instructions: instructions}
}

// SpansOption configures a SpansQuestion built by Spans.
type SpansOption func(*SpansQuestion)

// Spans builds a Spans question.
func Spans(instructions any, opts ...SpansOption) *SpansQuestion {
	q := &SpansQuestion{Instructions: instructions}
	for _, o := range opts {
		o(q)
	}
	return q
}

// MaxSpans sets the most passages a Spans question reads, 1 to 64.
func MaxSpans(n int) SpansOption {
	return func(q *SpansQuestion) { q.Max = n }
}

// Encoding.

// MarshalJSON encodes the question with "type" first.
func (q *TextQuestion) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeText)
	w.field("instructions", q.Instructions)
	w.extra(q.Extra, "type", "instructions")
	return w.bytes()
}

// MarshalJSON encodes the question with "type" first. An empty Unit is
// omitted.
func (q *NumberQuestion) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeNumber)
	w.field("instructions", q.Instructions)
	if q.Unit != "" {
		w.field("unit", q.Unit)
	}
	w.extra(q.Extra, "type", "instructions", "unit")
	return w.bytes()
}

// MarshalJSON encodes the question with "type" first.
func (q *DateQuestion) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeDate)
	w.field("instructions", q.Instructions)
	w.extra(q.Extra, "type", "instructions")
	return w.bytes()
}

// MarshalJSON encodes the question with "type" first. A zero Max is
// omitted.
func (q *SpansQuestion) MarshalJSON() ([]byte, error) {
	w := newObjectWriter()
	w.field("type", typeSpans)
	w.field("instructions", q.Instructions)
	if q.Max != 0 {
		w.field("max", q.Max)
	}
	w.extra(q.Extra, "type", "instructions", "max")
	return w.bytes()
}

// Decoding.

// UnmarshalJSON decodes a text question. Unknown members go to Extra.
func (q *TextQuestion) UnmarshalJSON(data []byte) error {
	m, err := decodeQuestionObject(data, typeText)
	if err != nil {
		return err
	}
	*q = TextQuestion{Extra: extraFrom(m, "type", "instructions")}
	q.Instructions, err = decodeAny(m["instructions"])
	return err
}

// UnmarshalJSON decodes a number question. Unknown members go to Extra.
func (q *NumberQuestion) UnmarshalJSON(data []byte) error {
	m, err := decodeQuestionObject(data, typeNumber)
	if err != nil {
		return err
	}
	*q = NumberQuestion{Extra: extraFrom(m, "type", "instructions", "unit")}
	if err := decodeOptional(m, "unit", &q.Unit); err != nil {
		return fmt.Errorf("decide: decode number question: %w", err)
	}
	q.Instructions, err = decodeAny(m["instructions"])
	return err
}

// UnmarshalJSON decodes a date question. Unknown members go to Extra.
func (q *DateQuestion) UnmarshalJSON(data []byte) error {
	m, err := decodeQuestionObject(data, typeDate)
	if err != nil {
		return err
	}
	*q = DateQuestion{Extra: extraFrom(m, "type", "instructions")}
	q.Instructions, err = decodeAny(m["instructions"])
	return err
}

// UnmarshalJSON decodes a spans question. Unknown members go to Extra.
func (q *SpansQuestion) UnmarshalJSON(data []byte) error {
	m, err := decodeQuestionObject(data, typeSpans)
	if err != nil {
		return err
	}
	*q = SpansQuestion{Extra: extraFrom(m, "type", "instructions", "max")}
	if err := decodeOptional(m, "max", &q.Max); err != nil {
		return fmt.Errorf("decide: decode spans question: %w", err)
	}
	q.Instructions, err = decodeAny(m["instructions"])
	return err
}

// Validation.

// ValidateAnswer checks a text answer: Found is finite and in [0,1], and a
// span is two offsets with start <= end.
func (q *TextQuestion) ValidateAnswer(a Answer) error {
	ta, ok := a.(*TextAnswer)
	if !ok || ta == nil {
		return fail(ReasonDecodeFailed, "answer is %T, want *TextAnswer", a)
	}
	return asError(checkValue(ta.Found, ta.src))
}

// ValidateAnswer checks a number answer: the number is finite, Found is
// finite and in [0,1], and a span is two offsets with start <= end.
func (q *NumberQuestion) ValidateAnswer(a Answer) error {
	na, ok := a.(*NumberAnswer)
	if !ok || na == nil {
		return fail(ReasonDecodeFailed, "answer is %T, want *NumberAnswer", a)
	}
	if na.Value != nil && !finite(*na.Value) {
		return fail(ReasonNotFinite, "number is %v", *na.Value)
	}
	return asError(checkValue(na.Found, na.src))
}

// ValidateAnswer checks a date answer: Found is finite and in [0,1], and a
// span is two offsets with start <= end.
func (q *DateQuestion) ValidateAnswer(a Answer) error {
	da, ok := a.(*DateAnswer)
	if !ok || da == nil {
		return fail(ReasonDecodeFailed, "answer is %T, want *DateAnswer", a)
	}
	return asError(checkValue(da.Found, da.src))
}

// ValidateAnswer checks a spans answer: there are no more passages than
// Max (or 64 when Max is 0), and each passage's Found and span are valid.
func (q *SpansQuestion) ValidateAnswer(a Answer) error {
	if q == nil {
		return fail(ReasonCustom, "nil *SpansQuestion")
	}
	sa, ok := a.(*SpansAnswer)
	if !ok || sa == nil {
		return fail(ReasonDecodeFailed, "answer is %T, want *SpansAnswer", a)
	}
	limit := q.Max
	if limit <= 0 {
		limit = maxSpansLimit
	}
	if len(sa.Passages) > limit {
		return fail(ReasonOutOfRange, "%d passages, at most %d asked for", len(sa.Passages), limit)
	}
	for i, p := range sa.Passages {
		if ae := checkValue(p.Found, p.src); ae != nil {
			ae.Detail = fmt.Sprintf("passage %d: %s", i, ae.Detail)
			return ae
		}
	}
	return nil
}

// checkValue checks the Found and span of one value or passage.
func checkValue(found *float64, src wireSource) *AnswerError {
	if found != nil {
		if ae := checkUnit("found", *found); ae != nil {
			return ae
		}
	}
	if s := src.span; s != nil {
		if len(s) != 2 {
			return fail(ReasonOutOfRange, "span has %d offsets, want 2", len(s))
		}
		if s[0] < 0 || s[0] > s[1] {
			return fail(ReasonOutOfRange, "span is [%d, %d], want 0 <= start <= end", s[0], s[1])
		}
	}
	return nil
}

// asError returns ae as an error, and nil (not a typed nil) when ae is nil.
func asError(ae *AnswerError) error {
	if ae == nil {
		return nil
	}
	return ae
}

// validMax reports whether n is a Spans question's Max that can be sent.
func validMax(n int) bool { return n == 0 || (n >= 1 && n <= maxSpansLimit) }

// spanOK reports whether a span can be checked.
func spanOK(s []int) bool { return len(s) == 2 && s[0] >= 0 && s[0] <= s[1] && s[1] < math.MaxInt32 }
