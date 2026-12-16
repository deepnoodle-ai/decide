package cli

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/deepnoodle-ai/decide/internal/runs"
	"github.com/deepnoodle-ai/decide/internal/source"
	"github.com/deepnoodle-ai/decide/internal/template"
	"github.com/deepnoodle-ai/wonton/cli"
)

// This file holds what decide does with questions that read values (text,
// number, and date) or find passages (spans): which providers answer
// them, how parts combine, how flags read them, and how they print.

var judgmentTypes = []string{"noul", "choice", "score"}

// questionTypes lists the question types each provider answers, by
// provider, or by "provider model" where a model answers other types. It
// sits beside mediaProviders, and TestTypesTableMatchesTransports keeps it
// in step with the transports.
var questionTypes = map[string][]string{
	"typesafe":                 judgmentTypes,
	"liquid":                   append(slices.Clone(judgmentTypes), template.ValueTypes...),
	"cloudflare":               judgmentTypes,
	"cloudflare clairic":       template.ValueTypes,
	"cloudflare clairic-flash": template.ValueTypes,
	"openai":                   judgmentTypes,
	"gemini":                   judgmentTypes,
	"mobius":                   append(slices.Clone(judgmentTypes), template.ValueTypes...),
}

// valueProviders are the providers decide tries, in order, for a template
// that reads values, and the model it uses on each.
var valueProviders = []struct{ provider, model string }{{"liquid", "d1.2"}, {"cloudflare", "clairic"}}

// typesOf returns the question types a provider's model answers. A model
// that questionTypes lists under another provider answers none here.
func typesOf(provider, model string) []string {
	// Mobius can route to Clairic by name as well as through auto.
	if provider == "mobius" && model == "clairic" {
		return template.ValueTypes
	}
	if t, ok := questionTypes[provider+" "+model]; ok {
		return t
	}
	if owner := modelProvider(model); owner != "" && owner != provider {
		return nil
	}
	return questionTypes[provider]
}

// modelProvider returns the provider that questionTypes lists model under,
// such as "cloudflare" for clairic, or "" when it lists the model under
// none.
func modelProvider(model string) string {
	for key := range questionTypes {
		if p, m, ok := strings.Cut(key, " "); ok && m == model {
			return p
		}
	}
	return ""
}

// answersAll reports whether a provider's model answers every type.
func answersAll(provider, model string, types []string) bool {
	have := typesOf(provider, model)
	for _, t := range types {
		if !slices.Contains(have, t) {
			return false
		}
	}
	return true
}

// onlyValues reports whether every question reads a value or passages.
func onlyValues(s *template.Template) bool {
	types := s.Types()
	return len(types) > 0 && !slices.ContainsFunc(types, func(t string) bool { return !template.IsValueType(t) })
}

// valueModel is the model decide uses on a provider for a template that
// reads values, when no model is chosen: Clairic on Cloudflare when every
// question reads a value, or else the provider's default.
func valueModel(s *template.Template, provider string) string {
	if provider == "cloudflare" && onlyValues(s) {
		return "clairic"
	}
	return defaultModels[provider]
}

// valueProvider returns the first provider with credentials set that
// answers every question type in s, or "" when there is none. A model of
// one provider, such as clairic, always selects that provider.
func valueProvider(s *template.Template, model string) string {
	if p := modelProvider(model); p != "" {
		return p
	}
	for _, p := range valueProviders {
		if s.Input.Media() && !slices.Contains(mediaProviders[s.Input], p.provider) {
			continue // Liquid reads text only
		}
		m := cmpOr(model, valueModel(s, p.provider))
		if _, err := credentials(p.provider, false); err != nil {
			continue
		}
		if answersAll(p.provider, m, s.Types()) {
			return p.provider
		}
	}
	return ""
}

// mediaTakers lists the providers eligible for automatic selection
// that can read the file and answer every question, default first.
func mediaTakers(s *template.Template, kind template.Input) []string {
	ps := mediaProviders[kind]
	if !s.ReadsValues() {
		return ps
	}
	var out []string
	for _, p := range ps {
		if answersAll(p, valueModel(s, p), s.Types()) {
			out = append(out, p)
		}
	}
	return out
}

// noMediaTaker explains that no provider reads a kind of media file and
// answers every question in s. It returns nil when one does.
func noMediaTaker(s *template.Template, kind template.Input) error {
	if len(mediaTakers(s, kind)) > 0 {
		return nil
	}
	if kind == template.Image {
		return cli.Errorf("%s asks yes-or-no, choice, or score questions and %s, and no provider does both", s.Name, readsFrom(s, kind)).
			Hint("Cloudflare's Clairic reads values from images, and answers only text, number, date, and spans questions.\n" +
				"Split the template: one with only those questions, run with --provider cloudflare --model clairic,\nand one with the rest.")
	}
	return cli.Errorf("%s %s, and no provider does that yet", s.Name, readsFrom(s, kind)).
		Hint("Cloudflare's Clairic reads values from images. Save each page as a PNG or JPEG,\nand run a template with only text, number, date, and spans questions on it.")
}

// readsFrom says what s does with a kind of media, such as "reads values
// from images" or "finds passages in PDFs".
func readsFrom(s *template.Template, kind template.Input) string {
	if what := readsWhat(s); what == "finds passages" {
		return what + " in " + source.MediaPlural(kind)
	}
	return "reads values from " + source.MediaPlural(kind)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// readsWhat says what a template's value questions do, such as "reads
// values", or what its judgment questions do when it has no value
// questions.
func readsWhat(s *template.Template) string {
	if !s.ReadsValues() {
		return "asks yes-or-no, choice, or score questions"
	}
	for _, t := range s.Types() {
		if template.IsValueType(t) && t != "spans" {
			return "reads values"
		}
	}
	return "finds passages"
}

// modelName names a provider's model for people, such as "Cloudflare's
// clairic", or the provider when its models answer the same types.
func modelName(provider, model string) string {
	if provider == "cloudflare" {
		return "Cloudflare's " + clean(model)
	}
	return providerNames[provider]
}

// checkTypes stops a run whose provider does not answer every question
// type in its template, before any request, and says which provider does.
// chosen is set when --provider or DECIDE_PROVIDER chose the provider;
// otherwise decide found no provider with a key that answers them all.
func checkTypes(s *template.Template, provider, model string, chosen bool) error {
	types := s.Types()
	values := onlyValues(s)
	media := s.Input.Media() && values
	// Mobius is opt-in. Its image route can extract values through Clairic.
	mobiusImage := provider == "mobius" && s.Input == template.Image
	if answersAll(provider, model, types) && (!media || mobiusImage || slices.Contains(mediaTakers(s, s.Input), provider)) {
		return nil
	}
	// A model of another provider, such as --model clairic with OpenAI,
	// says so first, since the messages below describe the model in use.
	if owner := modelProvider(model); owner != "" && typesOf(provider, model) == nil {
		return cli.Errorf("%s is a model of %s, not %s", clean(model), providerNames[owner], providerNames[provider]).
			Hint(fmt.Sprintf("Run it with --provider %s --model %s", owner, clean(model)))
	}
	if media {
		e := cli.Errorf("%s %s, which Clairic can do through Cloudflare or Mobius", s.Name, readsFrom(s, s.Input))
		if provider == "cloudflare" {
			if _, err := credentials("cloudflare", false); err == nil {
				return e.Hint("Run it with --model clairic")
			}
		}
		return e.Hint("Run it with --provider cloudflare --model clairic, and set\n  " + exportLine("cloudflare"))
	}
	if s.Input.Media() && !s.ReadsValues() {
		// Judgments about media: Liquid reads text only, so the hint
		// names the providers that read the media and answer judgments.
		e := cli.Errorf("%s asks yes-or-no, choice, or score questions, and %s answers only text, number, date, and spans questions",
			s.Name, modelName(provider, model))
		if provider == "cloudflare" || provider == "mobius" {
			return e.Hint("Run it with --model " + defaultModels[provider] + ", or without --model")
		}
		ps := mediaTakers(s, s.Input)
		flags := make([]string, len(ps))
		for i, p := range ps {
			flags[i] = "--provider " + p
		}
		return e.Hint("Run it with " + orJoin(flags, "or"))
	}
	if !chosen {
		e := cli.Errorf("%s %s, which %s does not answer", s.Name, readsWhat(s), providerNames[provider])
		var b strings.Builder
		if values {
			b.WriteString("Set a key for one of these providers, which do:\n")
			fmt.Fprintf(&b, "  %-10s  %s\n", "Liquid", exportLine("liquid"))
			fmt.Fprintf(&b, "  %-10s  %s\n", "Cloudflare", exportLine("cloudflare"))
		} else {
			fmt.Fprintf(&b, "Set a key for Liquid, which does:\n  %s\n", exportLine("liquid"))
		}
		b.WriteString("To check your data first without a key, add --dry-run.")
		return e.Hint(b.String())
	}
	have := typesOf(provider, model)
	var e *cli.CommandError
	if slices.Equal(have, template.ValueTypes) {
		e = cli.Errorf("%s asks yes-or-no, choice, or score questions too, and %s answers only text, number, date, and spans questions",
			s.Name, modelName(provider, model))
	} else {
		e = cli.Errorf("%s %s, and %s answers only yes-or-no, choice, and score questions", s.Name, readsWhat(s), modelName(provider, model))
	}
	liquid := "Run it with --provider liquid"
	if _, err := credentials("liquid", false); err != nil {
		liquid += ", and set LIQUID_API_KEY"
	}
	switch {
	case values && provider == "cloudflare":
		return e.Hint("Run it with --model clairic, or " + strings.TrimPrefix(liquid, "Run it with "))
	case values:
		return e.Hint(liquid + ".\nOr run it with --provider cloudflare --model clairic")
	}
	return e.Hint(liquid)
}

// mediaNote says once, before a run of a template that reads values, that
// positions in media files are not checked, since decide holds no text to
// check them against. It names only the kinds the provider takes.
func mediaNote(s *template.Template, t *tally, provider string) string {
	if !s.ReadsValues() {
		return ""
	}
	var kinds []string
	for _, u := range []struct{ unit, name string }{{source.UnitPDF, "PDF"}, {source.UnitImage, "image"}, {source.UnitAudio, "audio"}, {source.UnitVideo, "video"}} {
		if t.units[u.unit] > 0 && slices.Contains(mediaProviders[template.Input(u.unit)], provider) {
			kinds = append(kinds, u.name)
		}
	}
	if len(kinds) == 0 {
		return ""
	}
	return fmt.Sprintf("Positions are not checked for %s input.", orJoin(kinds, "or"))
}

// valueAnswer is the stored JSON form of an answer that reads a value or
// finds passages. Its members follow Liquid's wire names, which the
// Cloudflare translator writes too.
type valueAnswer struct {
	Type    string   `json:"type"`
	Text    *string  `json:"text"` // the value of a text answer; the text as written for a number or date
	Number  *float64 `json:"number"`
	Unit    *string  `json:"unit"`
	Date    *string  `json:"date"`
	Found   *float64 `json:"found"`
	Spans   []span   `json:"spans"`
	AtLeast bool     `json:"at_least"`
}

type span struct {
	Text  string   `json:"text"`
	Found *float64 `json:"found"`
}

// decodeValue decodes a stored answer that reads a value or passages. ok
// is false for any other answer.
func decodeValue(raw json.RawMessage) (valueAnswer, bool) {
	var v valueAnswer
	if json.Unmarshal(raw, &v) != nil || !template.IsValueType(v.Type) {
		return valueAnswer{}, false
	}
	return v, true
}

// missing reports whether the value is not in the state, Found being
// under 50%, or for passages, whether none were found.
func (v valueAnswer) missing() bool {
	if v.Type == "spans" {
		return len(v.Spans) == 0
	}
	return v.Found != nil && *v.Found < 0.5
}

// value is the value for people to read, such as "1080 EUR", or nil when
// there is none.
func (v valueAnswer) value() *string {
	if v.missing() {
		return nil
	}
	var s string
	switch v.Type {
	case "text":
		if v.Text == nil {
			return nil
		}
		s = *v.Text
	case "number":
		if v.Number == nil {
			return nil
		}
		s = strconv.FormatFloat(*v.Number, 'f', -1, 64)
		if v.Unit != nil && *v.Unit != "" {
			s += " " + *v.Unit
		}
	case "date":
		if v.Date == nil {
			return nil
		}
		s = *v.Date
	default:
		return nil
	}
	return &s
}

// asWritten is the text a number or date was read from, or "".
func (v valueAnswer) asWritten() string {
	if v.Type == "text" || v.Text == nil || v.missing() {
		return ""
	}
	return *v.Text
}

// unreadable reports whether the value was found but could not be read.
func (v valueAnswer) unreadable() bool {
	return v.Type != "spans" && !v.missing() && v.value() == nil
}

// facts are what a flag condition reads from a value and its positions.
func (v valueAnswer) facts(pos runs.Positions) template.Facts {
	f := template.Facts{Missing: v.missing(), Unreadable: v.unreadable()}
	if v.Type != "spans" {
		f.Found = v.Found
	}
	if v.Type == "number" && !f.Missing {
		f.Number = v.Number
	}
	if pos.Value != nil && pos.Value.State == runs.Failed {
		f.Unchecked = true
	}
	for _, p := range pos.Passages {
		if p.State == runs.Failed {
			f.Unchecked = true
		}
	}
	return f
}

// judgeValue compares a value with its question's flag and match
// conditions. A flag outweighs a match.
func judgeValue(flag, match []template.Condition, f template.Facts) verdict {
	for _, c := range flag {
		if c.HoldsFor(f) {
			return flagged
		}
	}
	for _, c := range match {
		if c.HoldsFor(f) {
			return matched
		}
	}
	switch {
	case len(flag) > 0:
		return clear
	case len(match) > 0:
		return unmatched
	}
	return plain
}

// whereText says where a value lies, such as "line 3" or "no position".
func whereText(p *runs.Position) string {
	switch {
	case p == nil || p.State == runs.None || p.State == "":
		return "no position"
	case p.State == runs.Failed:
		return "position not in the text"
	case p.Line > 0:
		return "line " + strconv.Itoa(p.Line)
	case p.Path != "":
		return "at " + clean(p.Path)
	}
	return "position checked"
}

// quoted puts text from outside the program in quotes, cleaned and cut to
// n runes.
func quoted(s string, n int) string { return `"` + truncate(clean(s), n) + `"` }

// passageCount says how many passages there are, such as "3 passages" or
// "8+ passages" when every slot was used.
func (v valueAnswer) passageCount() string {
	n := strconv.Itoa(len(v.Spans))
	if v.AtLeast {
		n += "+"
	}
	if len(v.Spans) == 1 && !v.AtLeast {
		return "1 passage"
	}
	return n + " passages"
}

// valueParts are the columns of a value's one-line form: the value, its
// Found, and where it lies. A missing value has only "missing".
func valueParts(v valueAnswer, pos runs.Positions) (ans, figure, where string) {
	switch {
	case v.Type == "spans" && v.missing():
		return "none found", "", ""
	case v.Type == "spans":
		var first *runs.Position
		if len(pos.Passages) > 0 {
			first = &pos.Passages[0]
		}
		return v.passageCount() + "  " + quoted(v.Spans[0].Text, 40), "", whereText(first)
	case v.missing():
		return "missing", "", ""
	}
	if v.Found != nil {
		figure = percent(*v.Found)
	}
	if val := v.value(); val != nil {
		ans = truncate(clean(*val), 40)
	} else {
		ans = "unreadable"
		if w := v.asWritten(); w != "" {
			ans += " " + quoted(w, 30)
		}
	}
	return ans, figure, whereText(pos.Value)
}

// plainValue is a value in words, such as "INV-2291 99% line 3".
func plainValue(v valueAnswer, pos runs.Positions) string {
	ans, figure, where := valueParts(v, pos)
	out := ans
	for _, s := range []string{figure, where} {
		if s != "" {
			out += " " + s
		}
	}
	return out
}

// valueDetails writes what --details shows of a value: the text as
// written when it differs from the value, and every passage.
func valueDetails(b *strings.Builder, indent string, v valueAnswer, pos runs.Positions) {
	if w := v.asWritten(); w != "" && v.value() != nil && clean(w) != clean(*v.value()) {
		fmt.Fprintf(b, "%s%s %s\n", indent, dim("as written"), quoted(w, 60))
	}
	if pos.Value != nil && pos.Value.State == runs.Failed {
		fmt.Fprintf(b, "%s%s\n", indent, dim("the provider's position holds other text"))
	}
	for i, s := range v.Spans {
		line := fmt.Sprintf("%s%d. %s", indent, i+1, quoted(s.Text, 60))
		if s.Found != nil {
			line += "  " + percent(*s.Found)
		}
		var p *runs.Position
		if i < len(pos.Passages) {
			p = &pos.Passages[i]
		}
		fmt.Fprintln(b, line+"  "+dim(whereText(p)))
	}
}

// csvValue is a value's three CSV cells: the value, its Found, and its
// line. Passages are joined with " | ", and their lines with spaces.
func csvValue(v valueAnswer, pos runs.Positions) []string {
	line := func(p *runs.Position) string {
		if p == nil || p.Line == 0 {
			return ""
		}
		return strconv.Itoa(p.Line)
	}
	if v.Type == "spans" {
		texts := make([]string, len(v.Spans))
		var lines []string
		for i, s := range v.Spans {
			texts[i] = s.Text
			if i < len(pos.Passages) {
				if l := line(&pos.Passages[i]); l != "" {
					lines = append(lines, l)
				}
			}
		}
		return []string{strings.Join(texts, " | "), "", strings.Join(lines, " ")}
	}
	found := ""
	if v.Found != nil {
		found = number(*v.Found)
	}
	val := ""
	if p := v.value(); p != nil {
		val = *p
		if v.Type == "number" {
			val = strconv.FormatFloat(*v.Number, 'f', -1, 64)
		}
	} else if !v.missing() {
		val = v.asWritten()
	}
	if v.missing() {
		return []string{"", found, ""}
	}
	return []string{val, found, line(pos.Value)}
}

// combineValue combines the parts' answers to a question that reads a
// value or passages. A value takes the answer of the part with the highest
// Found, so it is missing only when every part misses it; passages are
// joined in file order. Positions are already counted from the start of
// the file.
func combineValue(parts []runs.Result, key, typ string) (json.RawMessage, runs.Positions, string, bool) {
	if typ == "spans" {
		var spans []json.RawMessage
		var positions []runs.Position
		atLeast := false
		var first map[string]json.RawMessage
		for _, p := range parts {
			var a map[string]json.RawMessage
			if json.Unmarshal(p.Answers[key], &a) != nil {
				return nil, runs.Positions{}, "", false
			}
			if first == nil {
				first = a
			}
			var list []json.RawMessage
			json.Unmarshal(a["spans"], &list)
			spans = append(spans, list...)
			var al bool
			json.Unmarshal(a["at_least"], &al)
			atLeast = atLeast || al
			pos := p.Positions[key].Passages
			for i := range list {
				if i < len(pos) {
					positions = append(positions, pos[i])
				} else {
					positions = append(positions, runs.Position{State: runs.None})
				}
			}
		}
		if spans == nil {
			spans = []json.RawMessage{}
		}
		first["spans"], _ = json.Marshal(spans)
		first["count"], _ = json.Marshal(len(spans))
		first["at_least"], _ = json.Marshal(atLeast)
		raw, err := json.Marshal(first)
		if positions == nil {
			positions = []runs.Position{}
		}
		return raw, runs.Positions{Passages: positions}, "", err == nil
	}
	best, bestFound := -1, math.Inf(-1)
	for i, p := range parts {
		v, ok := decodeValue(p.Answers[key])
		if !ok {
			return nil, runs.Positions{}, "", false
		}
		found := 0.0
		switch {
		case v.Found != nil:
			found = *v.Found
		case v.value() != nil:
			found = 1
		}
		if found > bestFound {
			best, bestFound = i, found
		}
	}
	return parts[best].Answers[key], parts[best].Positions[key], partName(parts[best].Part), true
}
