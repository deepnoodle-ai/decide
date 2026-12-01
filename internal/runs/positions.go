package runs

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/deepnoodle-ai/decide"
	"github.com/deepnoodle-ai/decide/internal/source"
)

// Position states.
const (
	Checked = "checked" // the text as written is in the state there
	Failed  = "failed"  // the provider gave a position, and the state there is other text
	None    = "none"    // no position: the value is missing, the provider gave none, or the input was media
)

// Position is where a value or a passage lies, as decide's own item JSON
// records it beside the answers. The answers stay as the provider sent
// them, with its offsets in code points of the request.
type Position struct {
	State string `json:"state"` // Checked, Failed, or None
	// Start and End are byte offsets, end excluded, set when the position
	// is checked. For text read from a file they count from the start of
	// the file, so the file's bytes between them are the text as written,
	// with its own line breaks; otherwise they count in the string at Path.
	Start *int `json:"start,omitempty"`
	End   *int `json:"end,omitempty"`
	// Line is the file's line the value starts on, from 1, for text read
	// from a file.
	Line int `json:"line,omitempty"`
	// Path is the RFC 6901 pointer to the string holding the value, when
	// it is not the text of a file, such as "/body" in a record.
	Path string `json:"path,omitempty"`
}

// Positions are the positions of one question's answer: one for a value,
// or one per passage for a spans question, in the passages' order.
type Positions struct {
	Value    *Position
	Passages []Position
}

// MarshalJSON writes a value's position as an object and passages'
// positions as a list.
func (p Positions) MarshalJSON() ([]byte, error) {
	if p.Value != nil {
		return json.Marshal(p.Value)
	}
	if p.Passages == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(p.Passages)
}

// UnmarshalJSON reads an object as a value's position and a list as
// passages' positions.
func (p *Positions) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		*p = Positions{Passages: []Position{}}
		return json.Unmarshal(data, &p.Passages)
	}
	*p = Positions{Value: &Position{}}
	return json.Unmarshal(data, p.Value)
}

// textState is the text of a file that a request's state holds, and where
// positions in it point: the state itself when it is a string, or its
// "content" member, as for a file, a section, or a part.
type textState struct {
	text string
	path string // "" for a string state, "/content" for an object
	ok   bool
}

func textOf(state json.RawMessage) textState {
	var s string
	if json.Unmarshal(state, &s) == nil {
		return textState{text: s, ok: true}
	}
	var obj struct {
		Content *string `json:"content"`
	}
	if json.Unmarshal(state, &obj) == nil && obj.Content != nil {
		return textState{text: *obj.Content, path: "/content", ok: true}
	}
	return textState{}
}

// locate finds the positions of the answers that read values or passages,
// checked against the state sent with media. It decodes the answers as
// stored, so answers from the cache get positions as fresh ones do.
func locate(in input, state json.RawMessage, media []decide.Media, questions map[string]decide.Question, answers map[string]json.RawMessage) map[string]Positions {
	req := decide.NewRequest(state)
	req.Media = media
	for key, q := range questions {
		switch q.QuestionType() {
		case "text", "number", "date", "spans":
			if _, ok := answers[key]; ok {
				req.Questions[key] = q
			}
		}
	}
	if len(req.Questions) == 0 {
		return nil
	}
	sent := map[string]json.RawMessage{}
	for key := range req.Questions {
		sent[key] = answers[key]
	}
	body, err := json.Marshal(map[string]any{"answers": sent})
	if err != nil {
		return nil
	}
	resp, err := decide.DecodeResponse(body, req)
	if err != nil {
		return nil
	}
	text := textOf(state)
	at := func(p *decide.Position) Position {
		switch {
		case p.Checked():
			return checked(p, in.Origin, text)
		case p.Failed():
			out := Position{State: Failed}
			if !text.ok || p.Path != text.path {
				out.Path = p.Path
			}
			return out
		}
		return Position{State: None}
	}
	out := map[string]Positions{}
	for key, a := range resp.Answers {
		switch a := a.(type) {
		case *decide.TextAnswer:
			p := at(a.Position)
			out[key] = Positions{Value: &p}
		case *decide.NumberAnswer:
			p := at(a.Position)
			out[key] = Positions{Value: &p}
		case *decide.DateAnswer:
			p := at(a.Position)
			out[key] = Positions{Value: &p}
		case *decide.SpansAnswer:
			ps := make([]Position, len(a.Passages))
			for i := range a.Passages {
				ps[i] = at(a.Passages[i].Position)
			}
			out[key] = Positions{Passages: ps}
		}
	}
	return out
}

// notGiven makes every position "none", keeping how many passages each
// answer has.
func notGiven(positions map[string]Positions) map[string]Positions {
	for key, p := range positions {
		if p.Value != nil {
			p.Value = &Position{State: None}
		}
		for i := range p.Passages {
			p.Passages[i] = Position{State: None}
		}
		positions[key] = p
	}
	return positions
}

// checked converts a checked position to offsets in the file and a line,
// when it lies in the text of a file, or keeps its path otherwise.
func checked(p *decide.Position, origin *source.Origin, text textState) Position {
	start, end := p.Start, p.End
	out := Position{State: Checked}
	if origin != nil && text.ok && p.Path == text.path && end <= len(text.text) {
		out.Line = origin.Line + strings.Count(text.text[:start], "\n")
		start, end = origin.FileOffset(text.text, start), origin.FileOffset(text.text, end)
	} else {
		out.Path = p.Path
	}
	out.Start, out.End = &start, &end
	return out
}
