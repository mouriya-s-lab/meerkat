package markers

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseRawReadsTheMarkerLineTheWayThePluginDoes(t *testing.T) {
	const reply = `<!-- meerkat:reply {"v":1,"question":5,"decision":null} -->`
	cases := []struct {
		name string
		body string
		kind string
		ok   bool
	}{
		{"last line", "answer\n\n" + reply, "reply", true},
		{"whole body", reply, "reply", true},
		{"trailing whitespace and CRLF", "answer\r\n\r\n" + reply + " \r\n\t\ufeff", "reply", true},
		{"leading whitespace on the line", "answer\n  \u00a0" + reply, "reply", true},
		{"marker not last", reply + "\nmore", "", false},
		{"version two", `<!-- meerkat:reply {"v":2,"question":5} -->`, "", false},
		{"version one as float", `<!-- meerkat:reply {"v":1.0,"question":5} -->`, "reply", true},
		{"version string", `<!-- meerkat:reply {"v":"1","question":5} -->`, "", false},
		{"no version", `<!-- meerkat:reply {"question":5} -->`, "", false},
		{"invalid json", `<!-- meerkat:reply {"v":1,} -->`, "", false},
		{"upper case kind", `<!-- meerkat:Reply {"v":1} -->`, "", false},
		{"carriage return inside the json", "<!-- meerkat:reply {\"v\":1,\r\"question\":5} -->", "", false},
		{"line separator inside the json", "<!-- meerkat:reply {\"v\":1,\u2028\"question\":5} -->", "", false},
		{"empty", "", "", false},
		{"whitespace only", " \n\t ", "", false},
		{"next line is not a marker", "<!-- meerkat:reply {\"v\":1} -->\nplain", "", false},
		{"nel is not whitespace", "\u0085" + reply, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, ok := ParseRaw(c.body)
			if ok != c.ok || m.Kind != c.kind {
				t.Fatalf("ParseRaw(%q) = %q, %v; want %q, %v", c.body, m.Kind, ok, c.kind, c.ok)
			}
		})
	}
}

func TestRawFieldsAreTypedLikeJSON(t *testing.T) {
	m, ok := ParseRaw(`<!-- meerkat:replaces {"v":1,"old":"o/code#3","question":5.0,"s":"5","n":null} -->`)
	if !ok {
		t.Fatal("not parsed")
	}
	if !m.IsInt("question", 5) || m.IsInt("question", 6) {
		t.Fatal("question 5.0 must equal 5 and not 6")
	}
	for _, key := range []string{"s", "n", "old", "missing"} {
		if m.IsInt(key, 5) {
			t.Fatalf("%s must not equal 5", key)
		}
	}
	if s, ok := m.String("old"); !ok || s != "o/code#3" {
		t.Fatalf("old = %q, %v", s, ok)
	}
	for _, key := range []string{"question", "n", "missing"} {
		if s, ok := m.String(key); ok {
			t.Fatalf("%s read as string %q", key, s)
		}
	}
	if s, ok := m.String("s"); !ok || s != "5" {
		t.Fatalf("s = %q, %v", s, ok)
	}
}

func TestInsertBeforeMarker(t *testing.T) {
	const marker = `<!-- meerkat:replaces {"v":1,"old":"o/code#3","question":5} -->`
	cases := []struct{ name, body, line, want string }{
		{"marker is the whole body", marker, "[启动 dispatch](http://l/x)", "[启动 dispatch](http://l/x)\n\n" + marker},
		{"padded marker", "  " + marker + "\n", "L", "L\n\n" + marker},
		{"empty body", "", "L", "L"},
		{"blank body", " \n ", "L", "L"},
		{"text then marker", "text\n\n" + marker, "L", "text\n\nL\n\n" + marker},
		{"text with trailing spaces", "text  \n\n\n" + marker + "\n\n", "L", "text\n\nL\n\n" + marker},
		{"marker after one newline", "text\n" + marker, "L", "text\n\nL\n\n" + marker},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := InsertBeforeMarker(c.body, c.line); got != c.want {
				t.Fatalf("InsertBeforeMarker = %q, want %q", got, c.want)
			}
		})
	}
	if m, ok := ParseRaw(InsertBeforeMarker(marker, "L")); !ok || m.Kind != "replaces" {
		t.Fatalf("the marker no longer parses after the insert: %v %v", m, ok)
	}
}

func TestFormattedMarkersAreWhatTheProgramReads(t *testing.T) {
	const (
		reply     = "\n\n<!-- meerkat:reply {\"v\":1,\"question\":5,\"decision\":null} -->"
		replaces  = "\n\n<!-- meerkat:replaces {\"v\":1,\"old\":\"o/code#3\",\"question\":5} -->"
		replaced  = "\n\n<!-- meerkat:replaced {\"v\":1,\"question\":5,\"by\":\"o/code#9\"} -->"
		escalaton = "\n\n<!-- meerkat:escalation {\"v\":1,\"issue\":\"o/code#3\",\"question\":5} -->"
		escalated = "\n\n<!-- meerkat:escalated {\"v\":1,\"question\":5,\"agenda\":\"o/agenda#2\"} -->"
	)
	for got, want := range map[string]string{
		FormatReply(5):                   reply,
		FormatReplaces("o/code#3", 5):    replaces,
		FormatReplaced(5, "o/code#9"):    replaced,
		FormatEscalation("o/code#3", 5):  escalaton,
		FormatEscalated(5, "o/agenda#2"): escalated,
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	question := int64(5)
	for body, want := range map[string]Marker{
		"answer" + FormatReply(5):                    Reply{Question: 5},
		"why" + FormatReplaced(5, "o/code#9"):        Replaced{Question: &question, By: "o/code#9"},
		"text" + FormatEscalated(5, "o/agenda#2"):    Escalated{Question: 5, Agenda: "o/agenda#2"},
		"issue body" + FormatReplaces("o/code#3", 5): nil,
		"agenda body" + FormatEscalation("o/c#3", 5): nil,
	} {
		got, err := Parse(body)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Parse(%q) = %#v, %v; want %#v", body, got, err, want)
		}
	}
	for _, body := range []string{FormatReplaces("o/code#3", 5), FormatEscalation("o/code#3", 5)} {
		if m, ok := ParseRaw(body); !ok || !m.IsInt("question", 5) {
			t.Errorf("ParseRaw(%q) = %v, %v", body, m, ok)
		}
	}
}

func TestJSONStringIsWhatJavaScriptWrites(t *testing.T) {
	cases := map[string]string{
		"plain":                  `"plain"`,
		`quote" back\`:           `"quote\" back\\"`,
		"a\nb\rc\td\be\ff":       `"a\nb\rc\td\be\ff"`,
		"\x01\x1f\x7f":           "\"\\u0001\\u001f\x7f\"",
		"<>& é 🎉":                "\"<>& é 🎉\"",
		"sep\u2028\u2029":        "\"sep\u2028\u2029\"",
		`already \u2028 escaped`: `"already \\u2028 escaped"`,
		"":                       `""`,
	}
	for in, want := range cases {
		if got := JSONString(in); got != want {
			t.Errorf("JSONString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestFirstParagraph(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Reason line\nsecond line\n\nrest", "Reason line\nsecond line"},
		{"  lead\r\n \r\nrest  ", "lead"},
		{"single", "single"},
		{"", ""},
		{" \n\n x", "x"},
		{"a\n\n\n\nb", "a"},
		{"a\n \u00a0\u3000 \nb", "a"},
		{"a\r\n\r\n\r\nb", "a"},
		{"a\u2028\u2028b", "a\u2028\u2028b"},
	}
	for _, c := range cases {
		if got := FirstParagraph(c.in); got != c.want {
			t.Errorf("FirstParagraph(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTrimSpaceUsesTheJavaScriptSpaceSet(t *testing.T) {
	if got := TrimSpace("\ufeff\u00a0 x\u3000\u2029"); got != "x" {
		t.Fatalf("TrimSpace = %q", got)
	}
	if got := TrimSpace("\u0085x\u0085"); got != "\u0085x\u0085" {
		t.Fatalf("NEL must stay: %q", got)
	}
	if got := LastLine("a\nb  \n\n \r\n"); got != "b" {
		t.Fatalf("LastLine = %q", got)
	}
	if got := LastLine(strings.Repeat(" ", 3)); got != "" {
		t.Fatalf("LastLine of blank = %q", got)
	}
}
