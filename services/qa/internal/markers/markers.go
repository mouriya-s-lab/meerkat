package markers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
)

type Marker interface{ marker() }

type Question struct {
	Tier    config.Tier
	Session string
}

type Reply struct {
	Question int64
	Decision *string
}

type Replaced struct {
	Question *int64
	By       string
}

type Escalated struct {
	Question int64
	Agenda   string
}

func (Question) marker()  {}
func (Reply) marker()     {}
func (Replaced) marker()  {}
func (Escalated) marker() {}

var lineRe = regexp.MustCompile(`^<!-- meerkat:([a-z]+) (\{.*\}) -->$`)

func split(body string) (rest, last string) {
	body = strings.TrimRight(body, " \t\r\n")
	i := strings.LastIndexByte(body, '\n')
	return body[:i+1], strings.TrimSpace(body[i+1:])
}

func Parse(body string) (Marker, error) {
	_, last := split(body)
	m := lineRe.FindStringSubmatch(last)
	if m == nil {
		return nil, nil
	}
	kind := m[1]
	dec := json.NewDecoder(strings.NewReader(m[2]))
	dec.UseNumber()
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("meerkat:%s: %w", kind, err)
	}
	f := fields{kind: kind, obj: obj}
	if v, err := f.int("v"); err != nil {
		return nil, err
	} else if v != 1 {
		return nil, fmt.Errorf("meerkat:%s: v is %d, want 1", kind, v)
	}
	switch kind {
	case "question":
		tier, err := f.str("tier")
		if err != nil {
			return nil, err
		}
		t, ok := config.ParseTier(tier)
		if !ok {
			return nil, fmt.Errorf("meerkat:question: tier %q is not simple or complex", tier)
		}
		session, err := f.str("session")
		if err != nil {
			return nil, err
		}
		return Question{Tier: t, Session: session}, nil
	case "reply":
		q, err := f.int("question")
		if err != nil {
			return nil, err
		}
		decision, err := f.nullableStr("decision")
		if err != nil {
			return nil, err
		}
		return Reply{Question: q, Decision: decision}, nil
	case "replaced":
		q, err := f.nullableInt("question")
		if err != nil {
			return nil, err
		}
		by, err := f.str("by")
		if err != nil {
			return nil, err
		}
		return Replaced{Question: q, By: by}, nil
	case "escalated":
		q, err := f.int("question")
		if err != nil {
			return nil, err
		}
		agenda, err := f.str("agenda")
		if err != nil {
			return nil, err
		}
		return Escalated{Question: q, Agenda: agenda}, nil
	}
	return nil, nil
}

func Strip(body string) string {
	rest, last := split(body)
	if !lineRe.MatchString(last) {
		return strings.TrimRight(body, " \t\r\n")
	}
	return strings.TrimRight(rest, " \t\r\n")
}

type fields struct {
	kind string
	obj  map[string]json.RawMessage
}

func (f fields) raw(key string) (json.RawMessage, error) {
	r, ok := f.obj[key]
	if !ok {
		return nil, fmt.Errorf("meerkat:%s: %s missing", f.kind, key)
	}
	return r, nil
}

func isNull(r json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(r), []byte("null")) }

func (f fields) int(key string) (int64, error) {
	r, err := f.raw(key)
	if err != nil {
		return 0, err
	}
	dec := json.NewDecoder(bytes.NewReader(r))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return 0, fmt.Errorf("meerkat:%s: %s: %w", f.kind, key, err)
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, fmt.Errorf("meerkat:%s: %s is not an integer", f.kind, key)
	}
	i, err := n.Int64()
	if err != nil {
		return 0, fmt.Errorf("meerkat:%s: %s is not an integer", f.kind, key)
	}
	return i, nil
}

func (f fields) nullableInt(key string) (*int64, error) {
	r, err := f.raw(key)
	if err != nil {
		return nil, err
	}
	if isNull(r) {
		return nil, nil
	}
	i, err := f.int(key)
	if err != nil {
		return nil, err
	}
	return &i, nil
}

func (f fields) str(key string) (string, error) {
	r, err := f.raw(key)
	if err != nil {
		return "", err
	}
	var s string
	if isNull(r) || json.Unmarshal(r, &s) != nil {
		return "", fmt.Errorf("meerkat:%s: %s is not a string", f.kind, key)
	}
	return s, nil
}

func (f fields) nullableStr(key string) (*string, error) {
	r, err := f.raw(key)
	if err != nil {
		return nil, err
	}
	if isNull(r) {
		return nil, nil
	}
	s, err := f.str(key)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

type Comment struct {
	ID   int64
	Body string
}

type PendingQuestion struct {
	Comment  int64
	Tier     config.Tier
	Question string
}

type Invalid struct {
	Comment int64
	Err     error
}

func Pending(comments []Comment) ([]PendingQuestion, []Invalid) {
	var (
		questions []PendingQuestion
		invalid   []Invalid
		settled   = map[int64]bool{}
	)
	for _, c := range comments {
		m, err := Parse(c.Body)
		if err != nil {
			invalid = append(invalid, Invalid{Comment: c.ID, Err: err})
			continue
		}
		switch m := m.(type) {
		case nil:
		case Question:
			questions = append(questions, PendingQuestion{Comment: c.ID, Tier: m.Tier, Question: Strip(c.Body)})
		case Reply:
			settled[m.Question] = true
		case Replaced:
			if m.Question != nil {
				settled[*m.Question] = true
			}
		case Escalated:
			settled[m.Question] = true
		default:
			panic(fmt.Sprintf("unhandled marker %T", m))
		}
	}
	out := questions[:0]
	for _, q := range questions {
		if !settled[q.Comment] {
			out = append(out, q)
		}
	}
	return out, invalid
}
