package decide

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"strconv"
	"strings"
)

// Position is where a value or passage lies in the state, checked against
// the state decide sent.
//
// For a string state, Start and End are byte offsets into the state, so
// state[Start:End] is the text as written. For an object or array state,
// Path is the RFC 6901 pointer of the string holding it, such as
// "/customer/id", and Start and End are byte offsets into that string.
//
// A position is set only when a response is decoded together with its
// request: by Client.SystemOne, or DecodeResponse with a request. It is in
// one of three states:
//
//   - checked: the text as written equals the state at Start:End. When the
//     provider's offsets do not hold that text, Start and End are those of
//     its occurrence nearest to them;
//   - failed: the provider gave a position, but the state there is not the
//     text it quoted. Path is kept, and Start and End are 0;
//   - not given: the provider gave no position, the value is missing, or
//     the request carried media. The answer's Position is then nil.
//
// Neither a failed nor an absent position fails validation.
type Position struct {
	Path  string // RFC 6901 pointer to the string holding the value; "" for a string state
	Start int    // byte offsets, end excluded; set only when Checked reports true
	End   int

	state positionState
}

type positionState uint8

const (
	positionNone positionState = iota
	positionChecked
	positionFailed
)

// Checked reports whether the position was checked against the state. It
// is false for a nil Position.
func (p *Position) Checked() bool { return p != nil && p.state == positionChecked }

// Failed reports whether the provider gave a position that did not match
// the state. It is false for a nil Position.
func (p *Position) Failed() bool { return p != nil && p.state == positionFailed }

// locator is implemented by answers that hold positions.
type locator interface {
	locate(c *sourceChecker)
}

func (a *TextAnswer) locate(c *sourceChecker) {
	quoted := ""
	if a.Value != nil {
		quoted = *a.Value
	}
	a.Position = c.position(a.Found, quoted, a.src)
}

func (a *NumberAnswer) locate(c *sourceChecker) {
	a.Position = c.position(a.Found, a.AsWritten, a.src)
}

func (a *DateAnswer) locate(c *sourceChecker) {
	a.Position = c.position(a.Found, a.AsWritten, a.src)
}

func (a *SpansAnswer) locate(c *sourceChecker) {
	for i := range a.Passages {
		p := &a.Passages[i]
		p.Position = c.position(p.Found, p.Text, p.src)
	}
}

// checkPositions applies the source rule: it sets the position of every
// answer in resp that has one, checked against req's state. It is
// idempotent, because it reads only the provider's span and path.
func checkPositions(req *Request, resp *Response) {
	if req == nil || resp == nil {
		return
	}
	var c *sourceChecker
	for _, a := range resp.Answers {
		l, ok := a.(locator)
		if !ok || isNilLocator(l) {
			continue
		}
		if c == nil {
			c = newSourceChecker(req)
		}
		l.locate(c)
	}
}

func isNilLocator(l locator) bool {
	switch a := l.(type) {
	case *TextAnswer:
		return a == nil
	case *NumberAnswer:
		return a == nil
	case *DateAnswer:
		return a == nil
	case *SpansAnswer:
		return a == nil
	}
	return false
}

// sourceChecker holds the request state in the forms the source rule
// needs.
type sourceChecker struct {
	media    bool
	unusable bool   // the state could not be encoded
	isString bool   // the state is a JSON string
	str      string // the state, when isString

	raw      json.RawMessage // the encoded state, when not isString
	rendered []byte          // the state rendered with 2-space indentation; nil until needed
	leaves   map[string]leaf // the string leaves of rendered, by pointer
}

// leaf is one string in the rendered state: its decoded value and the
// byte range of its encoded contents, inside the quotes.
type leaf struct {
	value      string
	start, end int
}

func newSourceChecker(req *Request) *sourceChecker {
	// A System One transport may already have encoded the attachments
	// in the reserved wire field. Neither form has text positions.
	_, inline := req.Extra["media"]
	c := &sourceChecker{media: len(req.Media) > 0 || inline}
	if s, ok := req.State.(string); ok {
		c.isString, c.str = true, s
		return c
	}
	raw, err := json.Marshal(req.State)
	if err != nil || isNull(raw) {
		c.unusable = true
		return c
	}
	if raw[0] == '"' {
		c.isString = json.Unmarshal(raw, &c.str) == nil
		c.unusable = !c.isString
		return c
	}
	c.raw = raw
	return c
}

// position checks one value against the state. When the provider's
// offsets do not hold the quoted text, the occurrence of the text nearest
// to them is taken, since providers may count in a rendering of the state
// that decide cannot reproduce exactly.
func (c *sourceChecker) position(found *float64, quoted string, src wireSource) *Position {
	if src.span == nil || isMissing(found) || c.media || c.unusable {
		return nil
	}
	if c.isString {
		if quoted != "" && spanOK(src.span) {
			s, e, ok := byteRange(c.str, src.span[0], src.span[1])
			if ok && c.str[s:e] == quoted {
				return &Position{Start: s, End: e, state: positionChecked}
			}
			if s, ok := nearest(c.str, quoted, byteAt(c.str, src.span[0])); ok {
				return &Position{Start: s, End: s + len(quoted), state: positionChecked}
			}
		}
		return &Position{state: positionFailed}
	}
	if src.path == nil {
		return &Position{state: positionFailed}
	}
	path := *src.path
	failed := &Position{Path: path, state: positionFailed}
	l, ok := c.leaf(path)
	if !ok || quoted == "" || !spanOK(src.span) {
		return failed // no such path, a path to a number, boolean, or null, or a malformed span
	}
	if s, e, ok := c.mapRendered(l, src.span); ok && l.value[s:e] == quoted {
		return &Position{Path: path, Start: s, End: e, state: positionChecked}
	}
	// The provider's offset, as bytes into the leaf's encoded contents.
	at := min(max(byteAt(string(c.rendered), src.span[0])-l.start, 0), len(l.value))
	if s, ok := nearest(l.value, quoted, at); ok {
		return &Position{Path: path, Start: s, End: s + len(quoted), state: positionChecked}
	}
	return failed
}

// nearest returns the byte offset of the occurrence of quoted in s nearest
// to at, or false when quoted does not occur in s.
func nearest(s, quoted string, at int) (int, bool) {
	best := -1
	for i := 0; i <= len(s)-len(quoted); {
		j := strings.Index(s[i:], quoted)
		if j < 0 {
			break
		}
		j += i
		if best < 0 || abs(j-at) < abs(best-at) {
			best = j
		}
		i = j + 1
	}
	return best, best >= 0
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// byteAt converts an offset in code points of s to bytes, or len(s) when
// it is past the end.
func byteAt(s string, cp int) int {
	n := 0
	for i := range s {
		if n == cp {
			return i
		}
		n++
	}
	return len(s)
}

// leaf returns the string at path in the state.
func (c *sourceChecker) leaf(path string) (leaf, bool) {
	if c.rendered == nil {
		c.leaves = make(map[string]leaf)
		var b bytes.Buffer
		if err := c.render(&b, c.raw, 0, ""); err != nil {
			c.unusable = true
			return leaf{}, false
		}
		c.rendered = b.Bytes()
	}
	l, ok := c.leaves[path]
	return l, ok
}

// mapRendered maps a span in code points of the rendered state to byte
// offsets into l's value. It fails when the span is not inside l or cuts
// an escape sequence.
func (c *sourceChecker) mapRendered(l leaf, span []int) (int, int, bool) {
	if !spanOK(span) {
		return 0, 0, false
	}
	rs, re, ok := byteRange(string(c.rendered), span[0], span[1])
	if !ok || rs < l.start || re > l.end {
		return 0, 0, false
	}
	prefix, ok1 := unescape(c.rendered[l.start:rs])
	text, ok2 := unescape(c.rendered[rs:re])
	if !ok1 || !ok2 || len(prefix)+len(text) > len(l.value) {
		return 0, 0, false
	}
	return len(prefix), len(prefix) + len(text), true
}

// unescape decodes the contents of a JSON string.
func unescape(contents []byte) (string, bool) {
	var s string
	q := append(append([]byte{'"'}, contents...), '"')
	return s, json.Unmarshal(q, &s) == nil
}

// render writes raw as json.MarshalIndent(v, "", "  ") would, but keeping
// object members in the order they were sent and without HTML escaping,
// and records every string leaf by its pointer.
func (c *sourceChecker) render(b *bytes.Buffer, raw json.RawMessage, depth int, ptr string) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return errors.New("decide: empty JSON value")
	}
	indent := func(d int) {
		b.WriteByte('\n')
		for range d {
			b.WriteString("  ")
		}
	}
	switch raw[0] {
	case '{':
		members, err := decodeOrderedObject(raw)
		if err != nil {
			return err
		}
		if len(members) == 0 {
			b.WriteString("{}")
			return nil
		}
		b.WriteByte('{')
		for i, m := range members {
			if i > 0 {
				b.WriteByte(',')
			}
			indent(depth + 1)
			if err := writeQuoted(b, m.Key); err != nil {
				return err
			}
			b.WriteString(": ")
			if err := c.render(b, m.Value, depth+1, ptr+"/"+escapePointer(m.Key)); err != nil {
				return err
			}
		}
		indent(depth)
		b.WriteByte('}')
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return err
		}
		if len(items) == 0 {
			b.WriteString("[]")
			return nil
		}
		b.WriteByte('[')
		for i, item := range items {
			if i > 0 {
				b.WriteByte(',')
			}
			indent(depth + 1)
			if err := c.render(b, item, depth+1, ptr+"/"+strconv.Itoa(i)); err != nil {
				return err
			}
		}
		indent(depth)
		b.WriteByte(']')
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		start := b.Len()
		if err := writeQuoted(b, s); err != nil {
			return err
		}
		c.leaves[ptr] = leaf{value: s, start: start + 1, end: b.Len() - 1}
	default:
		b.Write(raw) // a number, true, false, or null
	}
	return nil
}

func writeQuoted(b *bytes.Buffer, s string) error {
	q, err := jsontext.AppendQuote(nil, s)
	b.Write(q)
	return err
}

// escapePointer escapes one RFC 6901 reference token.
func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// byteRange converts [start, end) in code points of s to byte offsets.
// start <= end is required.
func byteRange(s string, start, end int) (int, int, bool) {
	bs, cp := -1, 0
	for i := range s {
		if cp == start {
			bs = i
		}
		if cp == end {
			return bs, i, bs >= 0
		}
		cp++
	}
	if start == cp {
		bs = len(s)
	}
	if end == cp {
		return bs, len(s), bs >= 0
	}
	return 0, 0, false
}
