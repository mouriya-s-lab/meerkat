package markers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

const Version = 1

type Kind string

const (
	KindReview     Kind = "review"
	KindDraft      Kind = "draft"
	KindVote       Kind = "vote"
	KindRuling     Kind = "ruling"
	KindDecision   Kind = "decision"
	KindSuperseded Kind = "superseded"
	KindEscalation Kind = "escalation"
	KindReply      Kind = "reply"
	KindReplaced   Kind = "replaced"
	KindReplaces   Kind = "replaces"
)

type Marker interface {
	Kind() Kind
	validate() error
}

type ReviewEvent string

const (
	ReviewStarted     ReviewEvent = "started"
	ReviewResumed     ReviewEvent = "resumed"
	ReviewInterrupted ReviewEvent = "interrupted"
	ReviewBlocked     ReviewEvent = "blocked"
	ReviewFailed      ReviewEvent = "failed"
)

type Review struct {
	Event    ReviewEvent     `json:"event"`
	Round    int             `json:"round"`
	Sessions []ReviewSession `json:"sessions"`
	Prereq   *string         `json:"prereq"`
	Error    *string         `json:"error"`
}

type ReviewSession struct {
	Seat    string `json:"seat"`
	Kind    string `json:"kind"`
	Session string `json:"session"`
	File    string `json:"file"`
}

type Draft struct {
	Version    int      `json:"version"`
	Rows       []Row    `json:"rows"`
	Supersedes []string `json:"supersedes"`
	Resolve    *Resolve `json:"resolve"`
	Withdrawn  *string  `json:"withdrawn"`
}

type Row struct {
	ID            string   `json:"id"`
	What          string   `json:"what"`
	Where         string   `json:"where"`
	How           string   `json:"how"`
	Tradeoff      string   `json:"tradeoff"`
	Category      string   `json:"category"`
	MissingDesign bool     `json:"missingDesign"`
	Deliver       *Deliver `json:"deliver"`
}

type Deliver struct {
	Repo  string `json:"repo"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type ResolveKind string

const (
	ResolveReply   ResolveKind = "reply"
	ResolveReplace ResolveKind = "replace"
)

type Resolve struct {
	Kind ResolveKind `json:"kind"`
	Text string      `json:"text"`
}

type Vote struct {
	Seat    string    `json:"seat"`
	Version int       `json:"version"`
	Rows    []VoteRow `json:"rows"`
}

type Choice string

const (
	ChoiceApprove Choice = "approve"
	ChoiceOppose  Choice = "oppose"
	ChoiceVeto    Choice = "veto"
)

type VoteRow struct {
	Row            string  `json:"row"`
	Choice         Choice  `json:"choice"`
	Counterexample *string `json:"counterexample"`
	Citation       *string `json:"citation"`
	Classification *string `json:"classification"`
}

type Ruling struct {
	Seat    string      `json:"seat"`
	Version int         `json:"version"`
	Rows    []RulingRow `json:"rows"`
}

type RulingRow struct {
	Row      string `json:"row"`
	Category string `json:"category"`
}

type Decision struct {
	Version    int           `json:"version"`
	Rows       []DecisionRow `json:"rows"`
	Impl       []string      `json:"impl"`
	Superseded []string      `json:"superseded"`
}

type Outcome string

const (
	OutcomePassed    Outcome = "passed"
	OutcomeRejected  Outcome = "rejected"
	OutcomeWithdrawn Outcome = "withdrawn"
)

type DecisionRow struct {
	Row       string  `json:"row"`
	Outcome   Outcome `json:"outcome"`
	Approve   int     `json:"approve"`
	Threshold int     `json:"threshold"`
	Reason    string  `json:"reason"`
}

type Superseded struct {
	By string `json:"by"`
}

type Escalation struct {
	Issue    string `json:"issue"`
	Question int64  `json:"question"`
}

type Reply struct {
	Question int64   `json:"question"`
	Decision *string `json:"decision"`
}

type Replaced struct {
	Question *int64 `json:"question"`
	By       string `json:"by"`
}

type Replaces struct {
	Old      string `json:"old"`
	Question *int64 `json:"question"`
}

func (Review) Kind() Kind     { return KindReview }
func (Draft) Kind() Kind      { return KindDraft }
func (Vote) Kind() Kind       { return KindVote }
func (Ruling) Kind() Kind     { return KindRuling }
func (Decision) Kind() Kind   { return KindDecision }
func (Superseded) Kind() Kind { return KindSuperseded }
func (Escalation) Kind() Kind { return KindEscalation }
func (Reply) Kind() Kind      { return KindReply }
func (Replaced) Kind() Kind   { return KindReplaced }
func (Replaces) Kind() Kind   { return KindReplaces }

func (r Review) validate() error {
	switch r.Event {
	case ReviewStarted, ReviewResumed, ReviewInterrupted, ReviewBlocked, ReviewFailed:
		return nil
	}
	return fmt.Errorf("event: unknown value %q", r.Event)
}

func (d Draft) validate() error {
	if d.Resolve != nil {
		switch d.Resolve.Kind {
		case ResolveReply, ResolveReplace:
		default:
			return fmt.Errorf("resolve.kind: unknown value %q", d.Resolve.Kind)
		}
	}
	return nil
}

func (v Vote) validate() error {
	for i, r := range v.Rows {
		switch r.Choice {
		case ChoiceApprove, ChoiceOppose, ChoiceVeto:
		default:
			return fmt.Errorf("rows[%d].choice: unknown value %q", i, r.Choice)
		}
	}
	return nil
}

func (Ruling) validate() error { return nil }

func (d Decision) validate() error {
	for i, r := range d.Rows {
		switch r.Outcome {
		case OutcomePassed, OutcomeRejected, OutcomeWithdrawn:
		default:
			return fmt.Errorf("rows[%d].outcome: unknown value %q", i, r.Outcome)
		}
	}
	return nil
}

func (Superseded) validate() error { return nil }
func (Escalation) validate() error { return nil }
func (Reply) validate() error      { return nil }
func (Replaced) validate() error   { return nil }
func (Replaces) validate() error   { return nil }

var linePattern = regexp.MustCompile(`^<!-- meerkat:([a-z]+) (\{.*\}) -->$`)

var ErrNoMarker = errors.New("no meerkat marker")

func LastLine(body string) string {
	body = strings.TrimRight(body, " \t\r\n")
	line := body[strings.LastIndexByte(body, '\n')+1:]
	return strings.TrimSpace(line)
}

func ParseLine(line string) (Marker, error) {
	m := linePattern.FindStringSubmatch(line)
	if m == nil {
		return nil, ErrNoMarker
	}
	kind, raw := Kind(m[1]), []byte(m[2])
	var mk Marker
	switch kind {
	case KindReview:
		mk = &Review{}
	case KindDraft:
		mk = &Draft{}
	case KindVote:
		mk = &Vote{}
	case KindRuling:
		mk = &Ruling{}
	case KindDecision:
		mk = &Decision{}
	case KindSuperseded:
		mk = &Superseded{}
	case KindEscalation:
		mk = &Escalation{}
	case KindReply:
		mk = &Reply{}
	case KindReplaced:
		mk = &Replaced{}
	case KindReplaces:
		mk = &Replaces{}
	default:
		return nil, fmt.Errorf("meerkat:%s: not a council marker kind", kind)
	}
	if err := decode(raw, mk); err != nil {
		return nil, fmt.Errorf("meerkat:%s: %w", kind, err)
	}
	return reflect.ValueOf(mk).Elem().Interface().(Marker), nil
}

func Parse(body string) (Marker, error) {
	return ParseLine(LastLine(body))
}

func decode(raw []byte, dst Marker) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return err
	}
	var v int
	if r, ok := obj["v"]; !ok {
		return errors.New("v: missing")
	} else if err := json.Unmarshal(r, &v); err != nil || v != Version {
		return fmt.Errorf("v: want %d, got %s", Version, r)
	}
	if err := present(reflect.TypeOf(dst).Elem(), raw, ""); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return err
	}
	return dst.validate()
}

func present(t reflect.Type, raw json.RawMessage, path string) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if t.Kind() == reflect.Pointer {
			return nil
		}
		return fmt.Errorf("%s: null", label(path))
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return fmt.Errorf("%s: %w", label(path), err)
		}
		for i := range t.NumField() {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			fp := name
			if path != "" {
				fp = path + "." + name
			}
			r, ok := obj[name]
			if !ok {
				return fmt.Errorf("%s: missing", fp)
			}
			if err := present(f.Type, r, fp); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return fmt.Errorf("%s: %w", label(path), err)
		}
		for i, r := range items {
			if err := present(t.Elem(), r, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func label(path string) string {
	if path == "" {
		return "marker"
	}
	return path
}

func Format(m Marker) (string, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	if len(b) < 2 || b[0] != '{' {
		return "", fmt.Errorf("meerkat:%s: marker is not a JSON object", m.Kind())
	}
	sep := ","
	if string(b) == "{}" {
		sep = ""
	}
	return fmt.Sprintf(`<!-- meerkat:%s {"v":%d%s%s -->`, m.Kind(), Version, sep, b[1:]), nil
}

func Comment(text string, m Marker) (string, error) {
	line, err := Format(m)
	if err != nil {
		return "", err
	}
	if _, err := Parse(line); err != nil {
		return "", err
	}
	return strings.TrimRight(text, "\n") + "\n\n" + line, nil
}

func LastReview(ms []Marker) (Review, bool) {
	for i := len(ms) - 1; i >= 0; i-- {
		if r, ok := ms[i].(Review); ok {
			return r, true
		}
	}
	return Review{}, false
}

func LastDecision(ms []Marker) (Decision, bool) {
	for i := len(ms) - 1; i >= 0; i-- {
		if d, ok := ms[i].(Decision); ok {
			return d, true
		}
	}
	return Decision{}, false
}
