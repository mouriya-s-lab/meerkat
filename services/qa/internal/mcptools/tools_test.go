package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
)

const (
	questionMetaError = "meerkat-qa plugin: this tool needs a question session (MEERKAT_META kind=question with ref and question)"
	replacesMarker    = "\n\n" + `<!-- meerkat:replaces {"v":1,"old":"O/Code#3","question":5} -->`
	escalationMark    = "\n\n" + `<!-- meerkat:escalation {"v":1,"issue":"O/Code#3","question":5} -->`
	replacedMarker    = "\n\n" + `<!-- meerkat:replaced {"v":1,"question":5,"by":"O/Code#12"} -->`
	escalatedMark     = "\n\n" + `<!-- meerkat:escalated {"v":1,"question":5,"agenda":"o/agenda#12"} -->`
	replyMarker       = "\n\n" + `<!-- meerkat:reply {"v":1,"question":5,"decision":null} -->`
	specQuery         = "%7B%22cwd%22%3A%22%2Fw%2Fcode%22%2C%22frontend%22%3A%7B%22kind%22%3A%22terminal%22%7D%7D"
)

func link(number int) string {
	return fmt.Sprintf("http://launch.invalid/O/Code/issues/%d?spec=%s", number, specQuery)
}

func call(t *testing.T, ts agentrpc.Toolset, name string, args string) (string, error) {
	t.Helper()
	return ts.Handle(context.Background(), name, json.RawMessage(args))
}

func encodeTools(t *testing.T, tools []agentrpc.MCPTool) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(tools); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func keyOrder(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("not an object: %s", raw)
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, tok.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return keys
}

func TestToolListIsIdenticalForEverySessionKind(t *testing.T) {
	question := int64(5)
	sessions := map[string]Session{
		"prewarm":                 {Meta: Meta{Kind: KindPrewarm}},
		"lookup":                  {Meta: Meta{Kind: KindLookup, Ref: "o/agenda#1"}},
		"question":                questionSession(),
		"question without github": {Meta: Meta{Kind: KindQuestion, Ref: "o/code#1", Question: &question}},
	}
	var want string
	for name, s := range sessions {
		ts := New(s, Deps{GitHub: newFake(t)})
		if !reflect.DeepEqual(ts.Names(), config.MeerkatTools) {
			t.Fatalf("%s: tool names = %v, want %v", name, ts.Names(), config.MeerkatTools)
		}
		got := encodeTools(t, ts.Tools)
		if want == "" {
			want = got
		}
		if got != want {
			t.Fatalf("%s: tool list differs:\n%s\nwant:\n%s", name, got, want)
		}
	}
}

func TestToolSchemasFollowTheZodObjectLayout(t *testing.T) {
	wantProps := map[string][]string{
		ToolPrewarmReady: {"summary"},
		ToolReturnFacts:  {"facts"},
		ToolReply:        {"body"},
		ToolReplace:      {"title", "body"},
		ToolEscalate:     {"title", "body"},
	}
	for _, tool := range New(Session{}, Deps{}).Tools {
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		if got := keyOrder(t, tool.InputSchema); !reflect.DeepEqual(got, []string{"type", "properties", "required", "additionalProperties"}) {
			t.Errorf("%s: schema keys = %v", tool.Name, got)
		}
		var schema struct {
			Type                 string                     `json:"type"`
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
			AdditionalProperties bool                       `json:"additionalProperties"`
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		if schema.Type != "object" || schema.AdditionalProperties {
			t.Errorf("%s: schema = %+v", tool.Name, schema)
		}
		names := wantProps[tool.Name]
		if !reflect.DeepEqual(schema.Required, names) {
			t.Errorf("%s: required = %v, want %v", tool.Name, schema.Required, names)
		}
		var propsRaw struct {
			Properties json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tool.InputSchema, &propsRaw); err != nil {
			t.Fatal(err)
		}
		if got := keyOrder(t, propsRaw.Properties); !reflect.DeepEqual(got, names) {
			t.Errorf("%s: properties = %v, want %v", tool.Name, got, names)
		}
		for _, name := range names {
			prop := schema.Properties[name]
			if got := keyOrder(t, prop); !reflect.DeepEqual(got, []string{"type", "description"}) {
				t.Errorf("%s.%s keys = %v", tool.Name, name, got)
			}
			var p struct{ Type, Description string }
			if err := json.Unmarshal(prop, &p); err != nil || p.Type != "string" || p.Description == "" {
				t.Errorf("%s.%s = %s", tool.Name, name, prop)
			}
		}
	}
}

func TestArgumentsAreDecodedStrictly(t *testing.T) {
	ts := New(questionSession(), Deps{GitHub: newFake(t)})
	legacyReady := "meerkat_" + "base_ready"
	cases := []struct {
		tool, args, want string
	}{
		{ToolPrewarmReady, `{"summary":"s"}`, "recorded"},
		{ToolReturnFacts, `{"facts":"f"}`, "recorded"},
		{ToolPrewarmReady, `{"summary":""}`, "recorded"},
		{ToolPrewarmReady, `{}`, "meerkat_prewarm_ready: invalid arguments: summary is required"},
		{ToolPrewarmReady, ``, "meerkat_prewarm_ready: invalid arguments: summary is required"},
		{ToolPrewarmReady, `null`, "meerkat_prewarm_ready: invalid arguments: summary is required"},
		{ToolPrewarmReady, `{"summary":null}`, "meerkat_prewarm_ready: invalid arguments: summary is required"},
		{ToolReturnFacts, `{"summary":"s"}`, `meerkat_return_facts: invalid arguments: json: unknown field "summary"`},
		{ToolPrewarmReady, `{"summary":"s","extra":1}`, `meerkat_prewarm_ready: invalid arguments: json: unknown field "extra"`},
		{ToolPrewarmReady, `{"summary":"s"} {}`, "meerkat_prewarm_ready: invalid arguments: unexpected data after the arguments object"},
		{ToolReply, `{}`, "meerkat_reply: invalid arguments: body is required"},
		{ToolReplace, `{"body":"b"}`, "meerkat_replace: invalid arguments: title is required"},
		{ToolReplace, `{"title":"t"}`, "meerkat_replace: invalid arguments: body is required"},
		{ToolEscalate, `{"title":"t"}`, "meerkat_escalate: invalid arguments: body is required"},
		{legacyReady, `{"summary":"s"}`, `unknown tool "` + legacyReady + `"`},
		{"meerkat_nope", `{}`, `unknown tool "meerkat_nope"`},
	}
	for _, c := range cases {
		got, err := call(t, ts, c.tool, c.args)
		if err == nil {
			if got != c.want {
				t.Errorf("%s %s = %q, want %q", c.tool, c.args, got, c.want)
			}
			continue
		}
		if err.Error() != c.want {
			t.Errorf("%s %s error = %q, want %q", c.tool, c.args, err, c.want)
		}
	}
	for _, args := range []string{`[]`, `{"summary":1}`, `"s"`} {
		if _, err := call(t, ts, ToolPrewarmReady, args); err == nil || !strings.HasPrefix(err.Error(), "meerkat_prewarm_ready: invalid arguments: ") {
			t.Errorf("args %s error = %v", args, err)
		}
	}
}

func TestQuestionToolsNeedAQuestionSession(t *testing.T) {
	question := int64(5)
	sessions := map[string]Session{
		"prewarm kind":  {Meta: Meta{Kind: KindPrewarm, Ref: "o/code#3", Question: &question}},
		"lookup kind":   {Meta: Meta{Kind: KindLookup, Ref: "o/code#3", Question: &question}},
		"no question":   {Meta: Meta{Kind: KindQuestion, Ref: "o/code#3"}},
		"no ref":        {Meta: Meta{Kind: KindQuestion, Question: &question}},
		"empty session": {},
	}
	args := map[string]string{ToolReply: `{"body":"b"}`, ToolReplace: `{"title":"t","body":"b"}`, ToolEscalate: `{"title":"t","body":"b"}`}
	for name, s := range sessions {
		for tool, a := range args {
			fake := newFake(t)
			_, err := call(t, New(s, Deps{GitHub: fake}), tool, a)
			if err == nil || err.Error() != questionMetaError {
				t.Errorf("%s %s: error = %v", name, tool, err)
			}
			if len(fake.calls) != 0 {
				t.Errorf("%s %s: calls = %v", name, tool, fake.calls)
			}
		}
	}
	for _, ref := range []string{"bad", "a/b#0", "a/b#007", "a/b", "a b/c#1", "a/b#1 "} {
		s := Session{Meta: Meta{Kind: KindQuestion, Ref: ref, Question: &question}}
		_, err := call(t, New(s, Deps{GitHub: newFake(t)}), ToolReply, `{"body":"b"}`)
		want := fmt.Sprintf("meerkat-qa plugin: %q is not owner/name#n", ref)
		if err == nil || err.Error() != want {
			t.Errorf("ref %q: error = %v, want %s", ref, err, want)
		}
	}
}

func TestSessionDecodesTheEnvironmentTheProgramWrites(t *testing.T) {
	const fixture = `{
		"meta": {"kind":"question","ref":"o/code#3","question":5.0,"prewarm":"p","model":"m","tier":"simple"},
		"github": {"agendaRepo":"o/agenda","project":{"owner":"o","number":1},
			"fields":{"status":{"name":"Status","options":{"todo":"Todo","inProgress":"In Progress","done":"Done","superseded":"Superseded"}},
				"kind":{"name":"Kind","options":{"user":"User","proposal":"Proposal","implementation":"Implementation"}},
				"agenda":{"name":"Agenda"},
				"proposer":{"name":"Proposer","options":{"user":"User","qa":"QA","coordination":"Coordination"}}},
			"code":[{"repo":"o/code","cwd":"/w/code"}]},
		"link": {"base":"http://launch.invalid","frontend":{"kind":"terminal"}}
	}`
	var s Session
	if err := json.Unmarshal([]byte(fixture), &s); err != nil {
		t.Fatal(err)
	}
	want := questionSession()
	want.Meta.Ref = "o/code#3"
	want.Meta.refSet = true
	want.Link.Base = "http://launch.invalid"
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("session = %#v, want %#v", s, want)
	}
	fake := newFake(t)
	got, err := call(t, New(s, Deps{GitHub: fake}), ToolReply, `{"body":"answer"}`)
	if err != nil || got != "Replied to question 5 on o/code#3: https://github.com/o/code/issues/3#c1" {
		t.Fatalf("reply = %q, %v", got, err)
	}
}

func TestMetaWithAMistypedFieldFailsAtCallTime(t *testing.T) {
	for _, meta := range []string{
		`{"kind":"question","ref":"o/code#3","question":"5"}`,
		`{"kind":"question","ref":"o/code#3","question":5.5}`,
		`{"kind":"question","ref":"o/code#3","question":null}`,
		`{"kind":"question","ref":7,"question":5}`,
		`{"kind":"question","ref":"o/code#3"}`,
		`{"kind":["question"],"ref":"o/code#3","question":5}`,
	} {
		var s Session
		if err := json.Unmarshal([]byte(`{"meta":`+meta+`}`), &s); err != nil {
			t.Fatalf("%s: %v", meta, err)
		}
		if _, err := call(t, New(s, Deps{GitHub: newFake(t)}), ToolReply, `{"body":"b"}`); err == nil || err.Error() != questionMetaError {
			t.Errorf("%s: error = %v", meta, err)
		}
	}
}

func TestReplyPostsTheBodyWithItsMarker(t *testing.T) {
	fake := newFake(t)
	fake.addComment("O/Code", 3, "unrelated discussion")
	fake.addComment("O/Code", 3, "other question settled"+"\n\n"+`<!-- meerkat:reply {"v":1,"question":6,"decision":null} -->`)
	fake.addComment("O/Code", 3, "future version"+"\n\n"+`<!-- meerkat:reply {"v":2,"question":5} -->`)
	fake.addComment("O/Code", 3, "the question itself"+"\n\n"+`<!-- meerkat:question {"v":1,"question":5} -->`)
	fake.addComment("O/Code", 3, "marker not last"+"\n\n"+`<!-- meerkat:reply {"v":1,"question":5} -->`+"\ntrailing text")
	fake.addComment("O/Code", 3, "   ")
	ts := New(questionSession(), Deps{GitHub: fake})
	got, err := call(t, ts, ToolReply, `{"body":"Use the pool.\n\nSee a.go:3"}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Replied to question 5 on O/Code#3: https://github.com/O/Code/issues/3#c7"; got != want {
		t.Fatalf("result = %q, want %q", got, want)
	}
	want := []string{
		"GET comments O/Code#3",
		fmt.Sprintf("POST comment O/Code#3 %q", "Use the pool.\n\nSee a.go:3"+replyMarker),
	}
	if !reflect.DeepEqual(fake.calls, want) {
		t.Fatalf("calls = %q\nwant %q", fake.calls, want)
	}
}

func TestSettledQuestionIsNeverWrittenTwice(t *testing.T) {
	markerFor := map[string]string{
		"reply":     `<!-- meerkat:reply {"v":1,"question":5,"decision":"o/agenda#2"} -->`,
		"replaced":  `<!-- meerkat:replaced {"v":1,"question":5,"by":"o/code#9"} -->`,
		"escalated": `<!-- meerkat:escalated {"v":1,"question":5,"agenda":"o/agenda#2"} -->`,
	}
	args := map[string]string{ToolReply: `{"body":"b"}`, ToolReplace: `{"title":"t","body":"b"}`, ToolEscalate: `{"title":"t","body":"b"}`}
	for kind, marker := range markerFor {
		for tool, a := range args {
			if tool == ToolReplace && kind == "replaced" {
				continue
			}
			fake := newFake(t)
			fake.addComment("O/Code", 3, "first")
			fake.addComment("O/Code", 3, "settled\r\n\r\n"+marker+"  \r\n")
			got, err := call(t, New(questionSession(), Deps{GitHub: fake}), tool, a)
			want := fmt.Sprintf("Question 5 on O/Code#3 is already settled (%s): https://github.com/O/Code/issues/3#c2. Nothing new was written.", kind)
			if err != nil || got != want {
				t.Errorf("%s after %s = %q, %v; want %q", tool, kind, got, err, want)
			}
			if !reflect.DeepEqual(fake.calls, []string{"GET comments O/Code#3"}) {
				t.Errorf("%s after %s: calls = %q", tool, kind, fake.calls)
			}
		}
	}
}

func TestSettlementPicksTheFirstMarkerNamingTheQuestion(t *testing.T) {
	fake := newFake(t)
	fake.addComment("O/Code", 3, "x\n"+`<!-- meerkat:escalated {"v":1,"question":5,"agenda":"o/agenda#2"} -->`)
	fake.addComment("O/Code", 3, "y\n"+`<!-- meerkat:reply {"v":1,"question":5,"decision":null} -->`)
	got, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolReply, `{"body":"b"}`)
	if err != nil || !strings.Contains(got, "(escalated): https://github.com/O/Code/issues/3#c1.") {
		t.Fatalf("reply = %q, %v", got, err)
	}
}

func replaceFake(t *testing.T) *fakeGitHub {
	fake := newFake(t)
	fake.addIssue("O/Code", fakeIssue{number: 3, nodeID: "I_old"})
	return fake
}

func TestReplaceCreatesTheNewIssueAndRetiresTheOldOne(t *testing.T) {
	fake := replaceFake(t)
	ts := New(questionSession(), Deps{GitHub: fake})
	got, err := call(t, ts, ToolReplace, `{"title":"New title","body":"Because the API moved.\nSecond line.\n\nBuild X.\n\nAccept Y."}`)
	if err != nil {
		t.Fatal(err)
	}
	created := "Because the API moved.\nSecond line.\n\nBuild X.\n\nAccept Y." + replacesMarker
	linked := "Because the API moved.\nSecond line.\n\nBuild X.\n\nAccept Y.\n\n[启动 dispatch](" + link(12) + ")" + replacesMarker
	wantCalls := []string{
		"GET comments O/Code#3",
		"GET comment O/Code 5",
		`GET issues O/Code since="2026-11-07T00:00:00Z"`,
		fmt.Sprintf("POST issue O/Code %q %q", "New title", created),
		"GraphQL parents O/Code 3 12",
		"GraphQL project o #1",
		"GraphQL project items of I_new in P1",
		"GraphQL add I_new to P1",
		"GraphQL set P1 PVTI_I_new F2 O2-Implementation",
		"GraphQL set P1 PVTI_I_new F1 O0-Todo",
		"GraphQL set P1 PVTI_I_new F3 O1-QA",
		fmt.Sprintf("PATCH issue O/Code#12 body %q", linked),
		fmt.Sprintf("POST comment O/Code#3 %q", "Because the API moved.\nSecond line."+replacedMarker),
		"GraphQL project items of I_old in P1",
		"GraphQL add I_old to P1",
		"GraphQL set P1 PVTI_I_old F1 O3-Superseded",
		"PATCH issue O/Code#3 closed not_planned",
	}
	if !reflect.DeepEqual(fake.calls, wantCalls) {
		t.Fatalf("calls =\n%s\nwant\n%s", strings.Join(fake.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	want := "Replaced O/Code#3 by O/Code#12 for question 5:\n" +
		"- created new issue https://github.com/O/Code/issues/12\n" +
		"- O/Code#3 has no parent issue, so the new issue has none\n" +
		"- Project Kind=Implementation, Status=Todo, Proposer=QA\n" +
		"- added the dispatch link\n" +
		"- replaced marker on the old issue https://github.com/O/Code/issues/3#c1\n" +
		"- O/Code#3 Status=Superseded, closed as not planned"
	if got != want {
		t.Fatalf("result =\n%s\nwant\n%s", got, want)
	}
	if body := fake.issue("O/Code", 12).body; body != linked {
		t.Fatalf("new issue body = %q, want %q", body, linked)
	}
	if !fake.issue("O/Code", 3).closed {
		t.Fatal("old issue not closed")
	}
	if fake.resolves != 1 {
		t.Fatalf("project resolved %d times, want once", fake.resolves)
	}
}

func TestReplaceMakesTheNewIssueASubIssueOfTheOldOnesParent(t *testing.T) {
	cases := map[string]github.ParentedIssue{
		"no parent":       {ID: "I_new"},
		"another parent":  {ID: "I_new", Parent: &github.Parent{ID: "I_other"}},
		"the same parent": {ID: "I_new", Parent: &github.Parent{ID: "I_parent"}},
	}
	for name, newIssue := range cases {
		fake := replaceFake(t)
		fake.parents = github.Parents{
			Old: github.ParentedIssue{ID: "I_old", Parent: &github.Parent{ID: "I_parent", URL: "https://github.com/O/Code/issues/1"}},
			New: newIssue,
		}
		got, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolReplace, `{"title":"t","body":"b"}`)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wantAdds := 1
		if name == "the same parent" {
			wantAdds = 0
		}
		if n := fake.called("GraphQL addSubIssue I_parent I_new"); n != wantAdds || fake.called("GraphQL addSubIssue") != wantAdds {
			t.Errorf("%s: addSubIssue calls = %d, want %d (%q)", name, n, wantAdds, fake.calls)
		}
		if !strings.Contains(got, "\n- sub-issue of https://github.com/O/Code/issues/1\n") {
			t.Errorf("%s: result = %s", name, got)
		}
		addAt, itemAt := -1, -1
		for i, c := range fake.calls {
			if strings.HasPrefix(c, "GraphQL addSubIssue") {
				addAt = i
			}
			if strings.HasPrefix(c, "GraphQL project items of I_new") {
				itemAt = i
			}
		}
		if wantAdds == 1 && addAt > itemAt {
			t.Errorf("%s: the sub-issue is added after the Project item: %q", name, fake.calls)
		}
	}
}

func TestReplaceReusesWhatAnInterruptedRunLeft(t *testing.T) {
	fake := replaceFake(t)
	fake.addIssue("O/Code", fakeIssue{number: 6, body: "plain issue"})
	fake.addIssue("O/Code", fakeIssue{number: 7, body: "other question\n\n" + `<!-- meerkat:replaces {"v":1,"old":"O/Code#3","question":6} -->`})
	fake.addIssue("O/Code", fakeIssue{number: 8, body: "other issue\n\n" + `<!-- meerkat:replaces {"v":1,"old":"O/Code#4","question":5} -->`})
	fake.addIssue("O/Code", fakeIssue{number: 11, body: "   "})
	fake.addIssue("O/Code", fakeIssue{number: 9, body: "Why.\n\nBuild.\n\n[启动 dispatch](" + link(9) + ")\n\n" + `<!-- meerkat:replaces {"v":1,"old":"o/code#3","question":5} -->`})
	fake.nextIssue = 20
	fake.addComment("O/Code", 3, "Why.\n\n"+`<!-- meerkat:replaced {"v":1,"question":5,"by":"O/Code#9"} -->`)
	fake.parents = github.Parents{
		Old: github.ParentedIssue{ID: "I_old", Parent: &github.Parent{ID: "I_parent", URL: "https://github.com/O/Code/issues/1"}},
		New: github.ParentedIssue{ID: "I_new", Parent: &github.Parent{ID: "I_parent"}},
	}
	fake.items["I_new"] = "PVTI_new"
	got, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolReplace, `{"title":"ignored","body":"ignored"}`)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{
		"GET comments O/Code#3",
		"GET comment O/Code 5",
		`GET issues O/Code since="2026-11-07T00:00:00Z"`,
		"GET issue O/Code#9",
		"GraphQL parents O/Code 3 9",
		"GraphQL project o #1",
		"GraphQL project items of I_new in P1",
		"GraphQL set P1 PVTI_new F2 O2-Implementation",
		"GraphQL set P1 PVTI_new F3 O1-QA",
		"GraphQL project items of I_old in P1",
		"GraphQL add I_old to P1",
		"GraphQL set P1 PVTI_I_old F1 O3-Superseded",
		"PATCH issue O/Code#3 closed not_planned",
	}
	if !reflect.DeepEqual(fake.calls, wantCalls) {
		t.Fatalf("calls =\n%s\nwant\n%s", strings.Join(fake.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	want := "Replaced O/Code#3 by O/Code#9 for question 5:\n" +
		"- reused new issue https://github.com/O/Code/issues/9\n" +
		"- sub-issue of https://github.com/O/Code/issues/1\n" +
		"- Project Kind=Implementation, Proposer=QA (Status left to dispatch: the link was already published)\n" +
		"- old issue already has the replaced marker https://github.com/O/Code/issues/3#c1\n" +
		"- O/Code#3 Status=Superseded, closed as not planned"
	if got != want {
		t.Fatalf("result =\n%s\nwant\n%s", got, want)
	}
}

func TestReplaceAddsTheMissingLinkToAReusedIssue(t *testing.T) {
	fake := replaceFake(t)
	fake.addIssue("O/Code", fakeIssue{number: 9, body: "Why.\n\nBuild.\n\n" + `<!-- meerkat:replaces {"v":1,"old":"O/Code#3","question":5} -->`})
	got, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolReplace, `{"title":"t","body":"Why.\n\nBuild."}`)
	if err != nil {
		t.Fatal(err)
	}
	wantBody := "Why.\n\nBuild.\n\n[启动 dispatch](" + link(9) + ")\n\n" + `<!-- meerkat:replaces {"v":1,"old":"O/Code#3","question":5} -->`
	if body := fake.issue("O/Code", 9).body; body != wantBody {
		t.Fatalf("body = %q, want %q", body, wantBody)
	}
	if fake.called("POST issue") != 0 || !strings.Contains(got, "- reused new issue https://github.com/O/Code/issues/9\n") ||
		!strings.Contains(got, "- Project Kind=Implementation, Status=Todo, Proposer=QA\n- added the dispatch link\n") {
		t.Fatalf("calls = %q\nresult = %s", fake.calls, got)
	}
}

func TestReplaceRefusesWhatItCannotDo(t *testing.T) {
	noCode := questionSession()
	noCode.GitHub.Code = []config.CodeRepo{{Repo: "o/other", Cwd: "/w/other"}}
	noGitHub := questionSession()
	noGitHub.GitHub = nil
	badGitHub := questionSession()
	badGitHub.GitHub.Code = nil
	noLink := questionSession()
	noLink.Link = nil
	noLinkKind := questionSession()
	noLinkKind.Link.Frontend.Kind = ""
	noGitHubNoLink := questionSession()
	noGitHubNoLink.GitHub, noGitHubNoLink.Link = nil, nil
	cases := map[string]struct {
		s    Session
		want string
	}{
		"not a code repository": {noCode, "O/Code is not a code repository in MEERKAT_GITHUB"},
		"no github env":         {noGitHub, "meerkat-qa plugin: MEERKAT_GITHUB is not set"},
		"incomplete github env": {badGitHub, "meerkat-qa plugin: MEERKAT_GITHUB lacks agendaRepo, project, fields or code"},
		"no launch link":        {noLink, "meerkat-qa plugin: MEERKAT_LAUNCH_LINK is not set"},
		"incomplete link":       {noLinkKind, "meerkat-qa plugin: MEERKAT_LAUNCH_LINK lacks base or frontend.kind"},
		"github env first":      {noGitHubNoLink, "meerkat-qa plugin: MEERKAT_GITHUB is not set"},
	}
	for name, c := range cases {
		fake := replaceFake(t)
		_, err := call(t, New(c.s, Deps{GitHub: fake}), ToolReplace, `{"title":"t","body":"b"}`)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: error = %v, want %s", name, err, c.want)
		}
		if len(fake.calls) != 0 {
			t.Errorf("%s: calls = %q", name, fake.calls)
		}
	}
}

func TestReplyNeedsNoGitHubEnvironment(t *testing.T) {
	s := questionSession()
	s.GitHub, s.Link = nil, nil
	if _, err := call(t, New(s, Deps{GitHub: newFake(t)}), ToolReply, `{"body":"b"}`); err != nil {
		t.Fatal(err)
	}
	noLink := questionSession()
	noLink.Link = nil
	if _, err := call(t, New(noLink, Deps{GitHub: newFake(t)}), ToolEscalate, `{"title":"t","body":"b"}`); err != nil {
		t.Fatalf("escalate needs no launch link: %v", err)
	}
}

func TestEscalateRaisesAProposalIssue(t *testing.T) {
	fake := newFake(t)
	fake.addIssue("o/agenda", fakeIssue{number: 4, body: "plain"})
	fake.addIssue("o/agenda", fakeIssue{number: 5, body: "other question\n\n" + `<!-- meerkat:escalation {"v":1,"issue":"O/Code#3","question":6} -->`})
	fake.addIssue("o/agenda", fakeIssue{number: 6, body: "other issue\n\n" + `<!-- meerkat:escalation {"v":1,"issue":"O/Code#4","question":5} -->`})
	fake.addIssue("o/agenda", fakeIssue{number: 7, body: ""})
	fake.nextIssue = 12
	got, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolEscalate, `{"title":"Which pool?","body":"Decide the pool.\n\nBackground."}`)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{
		"GET comments O/Code#3",
		`GET issues o/agenda since=""`,
		fmt.Sprintf("POST issue o/agenda %q %q", "Which pool?", "Decide the pool.\n\nBackground."+escalationMark),
		"GraphQL project o #1",
		"GraphQL project items of N12 in P1",
		"GraphQL add N12 to P1",
		"GraphQL set P1 PVTI_N12 F2 O1-Proposal",
		"GraphQL set P1 PVTI_N12 F3 O1-QA",
		fmt.Sprintf("POST comment O/Code#3 %q", "该提问需要议会决策，已提为方案议题 o/agenda#12；议会定案后以答复或取代处理。"+escalatedMark),
	}
	if !reflect.DeepEqual(fake.calls, wantCalls) {
		t.Fatalf("calls =\n%s\nwant\n%s", strings.Join(fake.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	want := "Escalated question 5 on O/Code#3 to o/agenda#12:\n" +
		"- created proposal issue https://github.com/o/agenda/issues/12\n" +
		"- Project Kind=Proposal, Proposer=QA\n" +
		"- escalated marker on O/Code#3 https://github.com/O/Code/issues/3#c1"
	if got != want {
		t.Fatalf("result =\n%s\nwant\n%s", got, want)
	}
}

func TestEscalateReusesTheProposalIssueWhateverCaseTheRefHas(t *testing.T) {
	fake := newFake(t)
	fake.addIssue("o/agenda", fakeIssue{number: 9, nodeID: "N9", body: "Decide.\n\n" + `<!-- meerkat:escalation {"v":1,"issue":"o/code#3","question":5} -->`})
	fake.items["N9"] = "PVTI_9"
	got, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolEscalate, `{"title":"ignored","body":"ignored"}`)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{
		"GET comments O/Code#3",
		`GET issues o/agenda since=""`,
		"GraphQL project o #1",
		"GraphQL project items of N9 in P1",
		"GraphQL set P1 PVTI_9 F2 O1-Proposal",
		"GraphQL set P1 PVTI_9 F3 O1-QA",
		fmt.Sprintf("POST comment O/Code#3 %q", "该提问需要议会决策，已提为方案议题 o/agenda#9；议会定案后以答复或取代处理。"+"\n\n"+`<!-- meerkat:escalated {"v":1,"question":5,"agenda":"o/agenda#9"} -->`),
	}
	if !reflect.DeepEqual(fake.calls, wantCalls) {
		t.Fatalf("calls =\n%s\nwant\n%s", strings.Join(fake.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	if !strings.HasPrefix(got, "Escalated question 5 on O/Code#3 to o/agenda#9:\n- reused proposal issue https://github.com/o/agenda/issues/9\n") {
		t.Fatalf("result = %s", got)
	}
}

func TestProjectItemAddedByAnotherWriterIsReadBack(t *testing.T) {
	exists := errors.New("GraphQL: Content already exists in this project (addProjectV2ItemById)")
	cases := map[string]struct {
		addErr  error
		races   bool
		wantErr error
		item    string
	}{
		"raced":         {addErr: exists, races: true, item: "PVTI_raced"},
		"vanished":      {addErr: exists, wantErr: exists},
		"another error": {addErr: errBoom, races: true, wantErr: errBoom},
	}
	for name, c := range cases {
		fake := newFake(t)
		fake.addErr, fake.addRaces = c.addErr, c.races
		got, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolEscalate, `{"title":"t","body":"b"}`)
		if c.wantErr != nil {
			if !errors.Is(err, c.wantErr) {
				t.Errorf("%s: error = %v, want %v", name, err, c.wantErr)
			}
			if fake.called("POST comment") != 0 {
				t.Errorf("%s: wrote the marker despite the failure: %q", name, fake.calls)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if fake.called("GraphQL set P1 "+c.item+" F2 ") != 1 || fake.called("GraphQL set P1 "+c.item+" F3 ") != 1 || fake.called("GraphQL set P1 PVTI_N12") != 0 {
			t.Errorf("%s: calls = %q\nresult = %s", name, fake.calls, got)
		}
	}
}

func TestProjectIsResolvedOncePerToolsetAndRetriedAfterAFailure(t *testing.T) {
	fake := newFake(t)
	fake.resolveErrs = []error{errBoom}
	ts := New(questionSession(), Deps{GitHub: fake})
	if _, err := call(t, ts, ToolEscalate, `{"title":"t","body":"b"}`); !errors.Is(err, errBoom) {
		t.Fatalf("first call error = %v", err)
	}
	if fake.resolves != 1 || fake.called("POST comment") != 0 {
		t.Fatalf("resolves = %d, calls = %q", fake.resolves, fake.calls)
	}
	got, err := call(t, ts, ToolEscalate, `{"title":"t","body":"b"}`)
	if err != nil || !strings.Contains(got, "- reused proposal issue https://github.com/o/agenda/issues/12\n") {
		t.Fatalf("second call = %q, %v", got, err)
	}
	if fake.resolves != 2 {
		t.Fatalf("project resolved %d times after the retry, want 2", fake.resolves)
	}
	other := New(questionSession(), Deps{GitHub: fake})
	if _, err := call(t, other, ToolReply, `{"body":"b"}`); err != nil {
		t.Fatal(err)
	}
	if fake.resolves != 2 {
		t.Fatalf("a reply must not resolve the project: %d", fake.resolves)
	}
}

func TestProjectMismatchesAreReportedByName(t *testing.T) {
	cases := map[string]struct {
		edit func(*fakeGitHub)
		want string
	}{
		"missing project":      {func(f *fakeGitHub) { f.projectMissing = true }, "Project o #1 not found"},
		"missing status field": {func(f *fakeGitHub) { delete(f.project.Fields, "Status") }, "Project field Status not found"},
		"missing kind option":  {func(f *fakeGitHub) { delete(f.project.Fields["Kind"].Options, "Implementation") }, "Project field Kind has no option Implementation"},
		"missing superseded":   {func(f *fakeGitHub) { delete(f.project.Fields["Status"].Options, "Superseded") }, "Project field Status has no option Superseded"},
		"missing proposer":     {func(f *fakeGitHub) { delete(f.project.Fields, "Proposer") }, "Project field Proposer not found"},
		"missing agenda field": {func(f *fakeGitHub) { delete(f.project.Fields, "Agenda") }, "Project field Agenda not found"},
		"unresolved option id": {func(f *fakeGitHub) { f.project.Fields["Kind"].Options["Proposal"] = "" }, "Project field Kind option Proposal not resolved"},
	}
	for name, c := range cases {
		fake := newFake(t)
		c.edit(fake)
		_, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolEscalate, `{"title":"t","body":"b"}`)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: error = %v, want %s", name, err, c.want)
		}
		if fake.called("POST comment") != 0 {
			t.Errorf("%s: wrote the marker despite the failure", name)
		}
	}
}

func TestDispatchLinkEncodesTheSpecLikeEncodeURIComponent(t *testing.T) {
	r := ref{Owner: "o", Name: "c", Repo: "o/c", Number: 7, Text: "o/c#7"}
	got := dispatchLink(config.LaunchLink{Base: "https://l.example///", Frontend: config.Frontend{Kind: "term inal"}}, r, "/w/my dir/é<&>'()!*~")
	want := "https://l.example/o/c/issues/7?spec=" +
		"%7B%22cwd%22%3A%22%2Fw%2Fmy%20dir%2F%C3%A9%3C%26%3E'()!*~%22%2C%22frontend%22%3A%7B%22kind%22%3A%22term%20inal%22%7D%7D"
	if got != want {
		t.Fatalf("link = %s\nwant   %s", got, want)
	}
}

func TestWriteFailureIsAToolError(t *testing.T) {
	fake := &failingGitHub{fakeGitHub: newFake(t)}
	_, err := call(t, New(questionSession(), Deps{GitHub: fake}), ToolReply, `{"body":"b"}`)
	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v", err)
	}
}

type failingGitHub struct{ *fakeGitHub }

func (f *failingGitHub) CreateComment(context.Context, string, int, string) (string, error) {
	return "", errBoom
}

func decodeSession(t *testing.T, text string) Session {
	t.Helper()
	var s Session
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return s
}

func TestMetaThatIsNotAnObjectIsReportedByTheQuestionTools(t *testing.T) {
	for _, meta := range []string{`5`, `"question"`, `true`, `null`} {
		s := decodeSession(t, `{"meta":`+meta+`}`)
		fake := newFake(t)
		_, err := call(t, New(s, Deps{GitHub: fake}), ToolReply, `{"body":"b"}`)
		if err == nil || err.Error() != "meerkat-qa plugin: MEERKAT_META is not an object" {
			t.Errorf("meta %s: error = %v", meta, err)
		}
		if got, err := call(t, New(s, Deps{GitHub: fake}), ToolPrewarmReady, `{"summary":"s"}`); err != nil || got != "recorded" {
			t.Errorf("meta %s: prewarm_ready = %q, %v", meta, got, err)
		}
		if len(fake.calls) != 0 {
			t.Errorf("meta %s: calls = %q", meta, fake.calls)
		}
	}
	s := decodeSession(t, `{"meta":[]}`)
	if _, err := call(t, New(s, Deps{GitHub: newFake(t)}), ToolReply, `{"body":"b"}`); err == nil || err.Error() != questionMetaError {
		t.Errorf("array meta: error = %v", err)
	}
}

func TestAnEmptyRefIsABadRefNotAMissingOne(t *testing.T) {
	s := decodeSession(t, `{"meta":{"kind":"question","ref":"","question":5}}`)
	_, err := call(t, New(s, Deps{GitHub: newFake(t)}), ToolReply, `{"body":"b"}`)
	if err == nil || err.Error() != `meerkat-qa plugin: "" is not owner/name#n` {
		t.Fatalf("error = %v", err)
	}
}

func TestGitHubEnvironmentIsCheckedByPresenceAndType(t *testing.T) {
	const valid = `{"agendaRepo":"o/agenda","project":{"owner":"o","number":1},` +
		`"fields":{"status":{"name":"Status"},"kind":{"name":"Kind"},"agenda":{"name":"Agenda"},"proposer":{"name":"Proposer"}},"code":[]}`
	cases := map[string]struct {
		github string
		ok     bool
	}{
		"valid":                  {valid, true},
		"empty strings and zero": {`{"agendaRepo":"","project":{"owner":"","number":0},"fields":{"status":{"name":""},"kind":{"name":""},"agenda":{"name":""},"proposer":{"name":""}},"code":[]}`, true},
		"agendaRepo missing":     {strings.Replace(valid, `"agendaRepo":"o/agenda",`, "", 1), false},
		"agendaRepo mistyped":    {strings.Replace(valid, `"o/agenda"`, `5`, 1), false},
		"owner mistyped":         {strings.Replace(valid, `"owner":"o"`, `"owner":null`, 1), false},
		"number mistyped":        {strings.Replace(valid, `"number":1`, `"number":"1"`, 1), false},
		"number fractional":      {strings.Replace(valid, `"number":1`, `"number":1.5`, 1), false},
		"project missing":        {strings.Replace(valid, `"project":{"owner":"o","number":1},`, "", 1), false},
		"proposer name missing":  {strings.Replace(valid, `"proposer":{"name":"Proposer"}`, `"proposer":{}`, 1), false},
		"fields mistyped":        {strings.Replace(valid, `"status":{"name":"Status"}`, `"status":"Status"`, 1), false},
		"code missing":           {strings.Replace(valid, `,"code":[]`, "", 1), false},
		"code null":              {strings.Replace(valid, `"code":[]`, `"code":null`, 1), false},
		"code not an array":      {strings.Replace(valid, `"code":[]`, `"code":{}`, 1), false},
	}
	for name, c := range cases {
		s := decodeSession(t, `{"github":`+c.github+`}`)
		env, err := s.github()
		switch {
		case c.ok && (err != nil || env == nil):
			t.Errorf("%s: err = %v", name, err)
		case !c.ok && (err == nil || err.Error() != "meerkat-qa plugin: MEERKAT_GITHUB lacks agendaRepo, project, fields or code"):
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := decodeSession(t, `{}`).github(); err == nil || err.Error() != "meerkat-qa plugin: MEERKAT_GITHUB is not set" {
		t.Errorf("absent github: err = %v", err)
	}
}

func TestLaunchLinkIsCheckedByPresenceAndType(t *testing.T) {
	const lacks = "meerkat-qa plugin: MEERKAT_LAUNCH_LINK lacks base or frontend.kind"
	cases := map[string]string{
		"valid":            "",
		"base mistyped":    `{"base":5,"frontend":{"kind":"terminal"}}`,
		"base empty":       `{"base":"","frontend":{"kind":"terminal"}}`,
		"frontend string":  `{"base":"http://l","frontend":"terminal"}`,
		"kind empty":       `{"base":"http://l","frontend":{"kind":""}}`,
		"kind missing":     `{"base":"http://l","frontend":{}}`,
		"frontend missing": `{"base":"http://l"}`,
	}
	for name, link := range cases {
		if link == "" {
			link = `{"base":"http://l","frontend":{"kind":"terminal"}}`
			if _, err := decodeSession(t, `{"link":`+link+`}`).launchLink(); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if _, err := decodeSession(t, `{"link":`+link+`}`).launchLink(); err == nil || err.Error() != lacks {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := decodeSession(t, `{}`).launchLink(); err == nil || err.Error() != "meerkat-qa plugin: MEERKAT_LAUNCH_LINK is not set" {
		t.Errorf("absent link: err = %v", err)
	}
}
