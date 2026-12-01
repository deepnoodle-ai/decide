package template

import (
	"strings"
	"testing"
)

const valueTemplate = `{"name":"x","description":"d","questions":{
	"risky": {"type":"noul","instructions":"?"},
	"number": {"type":"text","instructions":"?"},
	"total": {"type":"number","instructions":"?","unit":"EUR"},
	"due": {"type":"date","instructions":"?"},
	"fees": {"type":"spans","instructions":"?","max":8}},
	"flags": %s}`

func TestValueQuestionsLoad(t *testing.T) {
	s, err := parse([]byte(strings.Replace(valueTemplate, "%s", `{}`, 1)), "test")
	if err != nil {
		t.Fatal(err)
	}
	if !s.ReadsValues() {
		t.Fatal("ReadsValues is false")
	}
	if got := strings.Join(s.Types(), ","); got != "noul,text,number,date,spans" {
		t.Fatalf("types = %s", got)
	}
	qs, err := s.Decode()
	if err != nil || len(qs) != 5 {
		t.Fatalf("decode: %v, %v", qs, err)
	}

	judgment, err := parse([]byte(strings.Replace(flagTemplate, "%s", `{}`, 1)), "test")
	if err != nil || judgment.ReadsValues() {
		t.Fatalf("a judgment template reads values: %v", err)
	}
	for body, want := range map[string]string{
		`{"type":"spans","instructions":"?","max":65}`:  "max 65; it must be 1 to 64",
		`{"type":"number","instructions":"?","unit":3}`: "unit",
		`{"type":"box","instructions":"?"}`:             `"text", "number", "date", or "spans"`,
	} {
		raw := `{"name":"x","description":"d","questions":{"q":` + body + `}}`
		if _, err := parse([]byte(raw), "test"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}

func TestValueConditions(t *testing.T) {
	s, err := parse([]byte(strings.Replace(valueTemplate, "%s", `{
		"number": ["missing", "unchecked", "found < 80%"],
		"total": ["missing", "unreadable", "> 10000", "<= -1.5", "found>=99%"],
		"due": ["unreadable", "found <= 50 %"],
		"fees": ["missing", "unchecked"]}`, 1)), "test")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string][]Condition{
		"number": {{Check: CheckMissing}, {Check: CheckUnchecked}, {Check: CheckFound, Op: "<", Value: 0.8}},
		"total": {{Check: CheckMissing}, {Check: CheckUnreadable}, {Check: CheckNumber, Op: ">", Value: 10000},
			{Check: CheckNumber, Op: "<=", Value: -1.5}, {Check: CheckFound, Op: ">=", Value: 0.99}},
		"due":  {{Check: CheckUnreadable}, {Check: CheckFound, Op: "<=", Value: 0.5}},
		"fees": {{Check: CheckMissing}, {Check: CheckUnchecked}},
	} {
		typ := map[string]string{"number": "text", "total": "number", "due": "date", "fees": "spans"}[key]
		got, err := s.Flags[key].Conditions(typ)
		if err != nil || len(got) != len(want) {
			t.Fatalf("%s: %v, %v", key, got, err)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s[%d] = %+v, want %+v", key, i, got[i], want[i])
			}
		}
	}
}

// A condition that does not fit the question's type says which ones do.
func TestValueConditionsThatDoNotFit(t *testing.T) {
	for flags, want := range map[string]string{
		`{"number": "> 10"}`:          `flag "> 10" compares a number; a text question is flagged with "missing", "found < 80%", or "unchecked"`,
		`{"number": "unreadable"}`:    "applies only to a number or date",
		`{"due": "> 2026"}`:           "compares a number",
		`{"fees": "found < 80%"}`:     `a spans question is flagged with "missing" (no passages found) or "unchecked"`,
		`{"fees": "> 3"}`:             "compares a number",
		`{"total": "yes"}`:            `is not a condition decide knows; a number question is flagged with "missing", "found < 80%", "unreadable", "unchecked", or a comparison like "> 10000"`,
		`{"total": "found < 180%"}`:   "as a percentage",
		`{"total": "found < 0.8"}`:    "as a percentage",
		`{"total": "> lots"}`:         `should compare the number, like "> 10000"`,
		`{"risky": "missing"}`:        `a yes-or-no question is flagged with "yes" or "no", not "missing"`,
		`{"total": ["missing", "x"]}`: `flag "x" is not a condition`,
	} {
		_, err := parse([]byte(strings.Replace(valueTemplate, "%s", flags, 1)), "test")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("flags %s: %v, want %q", flags, err, want)
		}
	}
	// Matches take the same conditions, in their own words.
	matchTemplate := strings.Replace(valueTemplate, `"flags": %s`, `"matches": {"number": "> 10"}`, 1)
	if _, err := parse([]byte(matchTemplate), "test"); err == nil || !strings.Contains(err.Error(), `match "> 10" compares a number; a text question is matched with`) {
		t.Errorf("match: %v", err)
	}
}

func TestHoldsFor(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		c    Condition
		f    Facts
		want bool
	}{
		{Condition{Check: CheckMissing}, Facts{Missing: true}, true},
		{Condition{Check: CheckMissing}, Facts{Found: f(0.9)}, false},
		{Condition{Check: CheckUnreadable}, Facts{Unreadable: true}, true},
		{Condition{Check: CheckUnreadable}, Facts{Missing: true}, false},
		{Condition{Check: CheckUnchecked}, Facts{Unchecked: true}, true},
		{Condition{Check: CheckUnchecked}, Facts{}, false},
		{Condition{Check: CheckFound, Op: "<", Value: 0.8}, Facts{Found: f(0.79)}, true},
		{Condition{Check: CheckFound, Op: "<", Value: 0.8}, Facts{Found: f(0.8)}, false},
		{Condition{Check: CheckFound, Op: "<", Value: 0.8}, Facts{}, false}, // no Found to compare
		{Condition{Check: CheckNumber, Op: ">", Value: 10000}, Facts{Number: f(10000.5)}, true},
		{Condition{Check: CheckNumber, Op: ">", Value: 10000}, Facts{Number: f(10000)}, false},
		{Condition{Check: CheckNumber, Op: ">", Value: 10000}, Facts{Unreadable: true}, false},
		{Condition{Check: CheckNumber, Op: ">", Value: 1}, Facts{Missing: true, Number: f(5)}, false},
	} {
		if got := tc.c.HoldsFor(tc.f); got != tc.want {
			t.Errorf("%+v on %+v = %v, want %v", tc.c, tc.f, got, tc.want)
		}
	}
}
