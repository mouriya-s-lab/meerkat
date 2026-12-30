package markers

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

type Raw struct {
	Kind string
	data map[string]json.RawMessage
}

var rawLineRe = regexp.MustCompile(`^<!-- meerkat:([a-z]+) (\{[^\n\r\x{2028}\x{2029}]*\}) -->$`)

func isSpace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0d, r == 0x20, r == 0xa0, r == 0x1680, r >= 0x2000 && r <= 0x200a,
		r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000, r == 0xfeff:
		return true
	}
	return false
}

func TrimSpace(s string) string { return strings.TrimFunc(s, isSpace) }

func LastLine(body string) string {
	trimmed := strings.TrimRightFunc(body, isSpace)
	return TrimSpace(trimmed[strings.LastIndexByte(trimmed, '\n')+1:])
}

var paragraphBreakRe = regexp.MustCompile(`\r?\n[\t\n\x0b\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]*\r?\n`)

func FirstParagraph(text string) string {
	text = TrimSpace(text)
	if loc := paragraphBreakRe.FindStringIndex(text); loc != nil {
		text = text[:loc[0]]
	}
	return TrimSpace(text)
}

func ParseRaw(body string) (Raw, bool) {
	m := rawLineRe.FindStringSubmatch(LastLine(body))
	if m == nil {
		return Raw{}, false
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal([]byte(m[2]), &data); err != nil {
		return Raw{}, false
	}
	r := Raw{Kind: m[1], data: data}
	if !r.IsInt("v", 1) {
		return Raw{}, false
	}
	return r, true
}

func (r Raw) number(key string) (float64, bool) {
	raw := r.data[key]
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(raw), 64)
	return f, err == nil
}

func (r Raw) IsInt(key string, want int64) bool {
	f, ok := r.number(key)
	return ok && f == float64(want)
}

func (r Raw) String(key string) (string, bool) {
	raw := r.data[key]
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func InsertBeforeMarker(body, line string) string {
	end := len(strings.TrimRightFunc(body, isSpace))
	i := -1
	if end > 0 {
		i = strings.LastIndexByte(body[:end], '\n')
	}
	if i < 0 {
		head := strings.TrimLeftFunc(body[:end], isSpace)
		if head == "" {
			return line
		}
		return line + "\n\n" + head
	}
	head := len(strings.TrimRightFunc(body[:i], isSpace))
	return body[:head] + "\n\n" + line + "\n\n" + TrimSpace(body[i+1:end])
}

func JSONString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte("0123456789abcdef"[r>>4])
				b.WriteByte("0123456789abcdef"[r&0xf])
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

type kv struct{ key, value string }

func strKV(key, s string) kv { return kv{key, JSONString(s)} }

func intKV(key string, n int64) kv { return kv{key, strconv.FormatInt(n, 10)} }

func formatLine(kind string, pairs ...kv) string {
	var b strings.Builder
	b.WriteString("\n\n<!-- meerkat:")
	b.WriteString(kind)
	b.WriteString(` {"v":1`)
	for _, f := range pairs {
		b.WriteByte(',')
		b.WriteString(JSONString(f.key))
		b.WriteByte(':')
		b.WriteString(f.value)
	}
	b.WriteString("} -->")
	return b.String()
}

func FormatReply(question int64) string {
	return formatLine("reply", intKV("question", question), kv{"decision", "null"})
}

func FormatReplaces(old string, question int64) string {
	return formatLine("replaces", strKV("old", old), intKV("question", question))
}

func FormatReplaced(question int64, by string) string {
	return formatLine("replaced", intKV("question", question), strKV("by", by))
}

func FormatEscalation(issue string, question int64) string {
	return formatLine("escalation", strKV("issue", issue), intKV("question", question))
}

func FormatEscalated(question int64, agenda string) string {
	return formatLine("escalated", intKV("question", question), strKV("agenda", agenda))
}
