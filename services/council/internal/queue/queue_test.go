package queue

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

const repo = "o/agenda"

func ref(n int) Ref { return FormatRef(repo, n) }

func issue(n int, k Kind, st Status, agenda string, ms ...markers.Marker) Issue {
	return Issue{Ref: ref(n), Number: n, Kind: k, Status: st, Agenda: agenda, Markers: ms}
}

func blocked(is Issue, by ...int) Issue {
	for _, n := range by {
		is.BlockedBy = append(is.BlockedBy, ref(n))
	}
	return is
}

func reviewEv(ev markers.ReviewEvent, round int) markers.Review {
	return markers.Review{Event: ev, Round: round, Sessions: []markers.ReviewSession{}}
}

var seats = []Seat{{"Coordination", true}, {"ClaudeHigh", true}, {"Argon", true}, {"Drafter", false}}

func states(q Queue) map[Ref]State {
	m := map[Ref]State{}
	for _, e := range q {
		m[e.Ref] = e.State
	}
	return m
}

func entry(t *testing.T, q Queue, r Ref) Entry {
	t.Helper()
	for _, e := range q {
		if e.Ref == r {
			return e
		}
	}
	t.Fatalf("%s not in queue", r)
	return Entry{}
}

func TestStates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		issues []Issue
		want   map[Ref]State
	}{
		{
			name:   "proposal alone is ready",
			issues: []Issue{issue(1, KindProposal, StatusTodo, "D1")},
			want:   map[Ref]State{ref(1): StateReady},
		},
		{
			name: "undecided user issue holds proposal issues",
			issues: []Issue{
				issue(1, KindProposal, StatusTodo, "D1"),
				issue(2, KindProposal, StatusInProgress, "D2", reviewEv(markers.ReviewStarted, 1)),
				issue(3, KindUser, StatusTodo, "D3"),
			},
			want: map[Ref]State{ref(1): StateHeld, ref(2): StateHeld, ref(3): StateReady},
		},
		{
			name: "user issue blocked by undecided user issue",
			issues: []Issue{
				issue(1, KindUser, StatusTodo, "D1"),
				blocked(issue(2, KindUser, StatusTodo, "D2"), 1),
			},
			want: map[Ref]State{ref(1): StateReady, ref(2): StateBlocked},
		},
		{
			name: "prerequisite done unblocks; decided user issue no longer holds",
			issues: []Issue{
				issue(1, KindUser, StatusDone, "D1"),
				blocked(issue(2, KindUser, StatusTodo, "D2"), 1),
				issue(3, KindProposal, StatusTodo, "D3"),
			},
			want: map[Ref]State{ref(1): StateDecided, ref(2): StateReady, ref(3): StateHeld},
		},
		{
			name: "decision marker decides",
			issues: []Issue{
				issue(1, KindUser, StatusInProgress, "D1", markers.Decision{Version: 1}),
				issue(2, KindProposal, StatusTodo, "D2"),
			},
			want: map[Ref]State{ref(1): StateDecided, ref(2): StateReady},
		},
		{
			name: "superseded by status or marker beats blocked and held",
			issues: []Issue{
				issue(1, KindUser, StatusTodo, "D1"),
				issue(2, KindProposal, StatusSuperseded, "D2"),
				blocked(issue(3, KindProposal, StatusTodo, "D3", markers.Superseded{By: string(ref(1))}), 1),
			},
			want: map[Ref]State{ref(1): StateReady, ref(2): StateSuperseded, ref(3): StateSuperseded},
		},
		{
			name: "decided beats superseded",
			issues: []Issue{
				issue(1, KindProposal, StatusDone, "D1", markers.Superseded{By: "o/agenda#9"}),
			},
			want: map[Ref]State{ref(1): StateDecided},
		},
		{
			name: "blocked beats held",
			issues: []Issue{
				issue(1, KindUser, StatusTodo, "D1"),
				blocked(issue(2, KindProposal, StatusTodo, "D2"), 1),
			},
			want: map[Ref]State{ref(1): StateReady, ref(2): StateBlocked},
		},
		{
			name: "non-user prerequisite ignored",
			issues: []Issue{
				issue(1, KindProposal, StatusTodo, "D1"),
				blocked(issue(2, KindProposal, StatusTodo, "D2"), 1, 99),
			},
			want: map[Ref]State{ref(1): StateReady, ref(2): StateReady},
		},
		{
			name: "latest review event decides",
			issues: []Issue{
				issue(1, KindProposal, StatusInProgress, "D1", reviewEv(markers.ReviewStarted, 1)),
				issue(2, KindProposal, StatusInProgress, "D2", reviewEv(markers.ReviewStarted, 1), reviewEv(markers.ReviewInterrupted, 1)),
				issue(3, KindProposal, StatusInProgress, "D3", reviewEv(markers.ReviewInterrupted, 1), reviewEv(markers.ReviewResumed, 2)),
				issue(4, KindProposal, StatusInProgress, "D4", reviewEv(markers.ReviewStarted, 1), reviewEv(markers.ReviewFailed, 1)),
				issue(5, KindProposal, StatusTodo, "D5", reviewEv(markers.ReviewStarted, 1), reviewEv(markers.ReviewBlocked, 1)),
			},
			want: map[Ref]State{ref(1): StateDeliberating, ref(2): StateInterrupted, ref(3): StateDeliberating, ref(4): StateFailed, ref(5): StateReady},
		},
		{
			name: "closed undecided issue is closed",
			issues: []Issue{
				func() Issue {
					is := issue(1, KindProposal, StatusInProgress, "D1", reviewEv(markers.ReviewStarted, 1))
					is.Closed = true
					return is
				}(),
			},
			want: map[Ref]State{ref(1): StateClosed},
		},
		{
			name: "closed decided and superseded issues keep their state",
			issues: []Issue{
				func() Issue {
					is := issue(1, KindProposal, StatusInProgress, "D1", reviewEv(markers.ReviewStarted, 1), markers.Decision{Version: 1})
					is.Closed = true
					return is
				}(),
				func() Issue {
					is := issue(2, KindProposal, StatusSuperseded, "D2", reviewEv(markers.ReviewStarted, 1))
					is.Closed = true
					return is
				}(),
			},
			want: map[Ref]State{ref(1): StateDecided, ref(2): StateSuperseded},
		},
		{
			name: "an open superseded user issue neither holds nor blocks",
			issues: []Issue{
				issue(1, KindUser, StatusSuperseded, "D1"),
				issue(2, KindProposal, StatusTodo, "D2"),
				blocked(issue(3, KindProposal, StatusTodo, "D3"), 1),
				issue(4, KindUser, StatusTodo, "D4", markers.Superseded{By: string(ref(9))}),
			},
			want: map[Ref]State{ref(1): StateSuperseded, ref(2): StateReady, ref(3): StateReady, ref(4): StateSuperseded},
		},
		{
			name: "issues without user or proposal kind are not on the queue",
			issues: []Issue{
				issue(1, KindNone, StatusNone, ""),
				issue(2, KindImplementation, StatusTodo, ""),
				issue(3, KindProposal, StatusTodo, "D1"),
			},
			want: map[Ref]State{ref(3): StateReady},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := states(Build(Snapshot{Issues: tc.issues, Seats: seats, AgendaPrefix: "D"}))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("states = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUserPendingIgnoresSupersededUserIssues(t *testing.T) {
	q := Build(Snapshot{AgendaPrefix: "D", Issues: []Issue{
		issue(1, KindUser, StatusSuperseded, "D1"),
		issue(2, KindUser, StatusInProgress, "D2", markers.Superseded{By: string(ref(9))}),
		issue(3, KindProposal, StatusTodo, "D3"),
	}})
	if UserPending(q) {
		t.Fatalf("UserPending = true for a queue whose only user issues are superseded: %v", states(q))
	}
}

func TestBlockedByAndNotes(t *testing.T) {
	q := Build(Snapshot{AgendaPrefix: "D", Issues: []Issue{
		issue(1, KindUser, StatusTodo, "D1"),
		issue(2, KindProposal, StatusTodo, "D2"),
		blocked(issue(3, KindUser, StatusTodo, "D3"), 1),
		blocked(issue(4, KindProposal, StatusTodo, "D4"), 2),
	}})
	if e := entry(t, q, ref(3)); !reflect.DeepEqual(e.BlockedBy, []Ref{ref(1)}) || len(e.Notes) != 0 {
		t.Errorf("#3 blockedBy %v notes %v", e.BlockedBy, e.Notes)
	}
	e := entry(t, q, ref(4))
	wantNote := fmt.Sprintf("Blocked by %s ignored: not a user issue in the Project", ref(2))
	if len(e.BlockedBy) != 0 || !reflect.DeepEqual(e.Notes, []string{wantNote}) {
		t.Errorf("#4 blockedBy %v notes %v", e.BlockedBy, e.Notes)
	}
	if e.Kind != "Proposal" || entry(t, q, ref(1)).Kind != "User" {
		t.Errorf("kinds %q %q", e.Kind, entry(t, q, ref(1)).Kind)
	}
}

func TestReviewProgressAndJSONShape(t *testing.T) {
	q := Build(Snapshot{AgendaPrefix: "D", Seats: seats, Issues: []Issue{
		issue(1, KindProposal, StatusTodo, "D1"),
		issue(2, KindProposal, StatusInProgress, "D2",
			reviewEv(markers.ReviewStarted, 1),
			markers.Draft{Version: 1},
			markers.Vote{Seat: "Argon", Version: 1},
			markers.Draft{Version: 2},
			markers.Vote{Seat: "ClaudeHigh", Version: 2},
			markers.Vote{Seat: "ClaudeHigh", Version: 2},
		),
		issue(3, KindProposal, StatusInProgress, "D3", reviewEv(markers.ReviewStarted, 1)),
	}})
	if r := entry(t, q, ref(1)).Review; r != nil {
		t.Errorf("#1 review = %+v, want nil", r)
	}
	e2 := entry(t, q, ref(2))
	r := e2.Review
	if r == nil || r.Round != 1 || r.Version == nil || *r.Version != 2 ||
		!reflect.DeepEqual(r.Votes, []string{"ClaudeHigh"}) || !reflect.DeepEqual(r.Pending, []string{"Coordination", "Argon"}) {
		t.Errorf("#2 review = %+v", r)
	}
	raw, err := json.Marshal(e2)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["review"]; !ok {
		t.Errorf("json lacks review field: %s", raw)
	}
	if string(m["kind"]) != `"Proposal"` {
		t.Errorf("json kind = %s, want Proposal", m["kind"])
	}
	r = entry(t, q, ref(3)).Review
	if r == nil || r.Version != nil || len(r.Votes) != 0 || len(r.Pending) != 3 {
		t.Errorf("#3 review = %+v", r)
	}
}

func TestOrder(t *testing.T) {
	refs := func(q Queue) []Ref {
		var out []Ref
		for _, e := range q {
			out = append(out, e.Ref)
		}
		return out
	}
	s := Snapshot{AgendaPrefix: "D", Issues: []Issue{
		issue(1, KindProposal, StatusTodo, "D10"),
		issue(2, KindProposal, StatusTodo, "D9"),
		issue(3, KindUser, StatusDone, "D11"),
		issue(4, KindProposal, StatusTodo, "D2"),
		issue(5, KindProposal, StatusTodo, ""),
		issue(6, KindProposal, StatusInProgress, "D3", reviewEv(markers.ReviewStarted, 1)),
	}}
	q := Build(s)
	if got, want := refs(q), []Ref{ref(3), ref(4), ref(6), ref(2), ref(1), ref(5)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if UserPending(q) {
		t.Errorf("UserPending with only decided user issues")
	}
	s.Issues = append(s.Issues, issue(7, KindUser, StatusTodo, "D12"))
	q = Build(s)
	if q[0].Ref != ref(3) || q[1].Ref != ref(7) {
		t.Errorf("user issues first: %v", refs(q))
	}
	if !UserPending(q) || !q[1].User() || q[2].User() {
		t.Errorf("UserPending/User wrong: %v", refs(q))
	}
}

func TestCandidates(t *testing.T) {
	start := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	before, after := start.Add(-time.Hour), start.Add(time.Minute)
	at := func(is Issue, t time.Time) Issue { is.ReviewAt = t; return is }
	superseded := markers.Superseded{By: string(ref(9))}
	decision := markers.Decision{Version: 1, Rows: []markers.DecisionRow{}, Impl: []string{}, Superseded: []string{}}
	issues := []Issue{
		issue(1, KindProposal, StatusTodo, "D1"),
		at(issue(2, KindProposal, StatusInProgress, "D2", reviewEv(markers.ReviewStarted, 1)), before),
		at(issue(3, KindProposal, StatusInProgress, "D3", reviewEv(markers.ReviewInterrupted, 1)), after),
		at(issue(4, KindProposal, StatusInProgress, "D4", reviewEv(markers.ReviewFailed, 1)), before),
		at(issue(5, KindProposal, StatusInProgress, "D5", reviewEv(markers.ReviewInterrupted, 1), superseded), before),
		at(issue(6, KindProposal, StatusDone, "D6", reviewEv(markers.ReviewStarted, 1)), before),
		blocked(at(issue(7, KindProposal, StatusTodo, "D7", reviewEv(markers.ReviewBlocked, 1)), before), 8),
		issue(8, KindUser, StatusDone, "D8"),
		issue(9, KindUser, StatusDone, "D9"),
		at(issue(10, KindProposal, StatusTodo, "D10", reviewEv(markers.ReviewBlocked, 1)), before),
		at(issue(14, KindProposal, StatusInProgress, "D14", reviewEv(markers.ReviewResumed, 1)), after),
		at(issue(15, KindProposal, StatusInProgress, "D15", reviewEv(markers.ReviewFailed, 1)), after),
	}
	type c = Candidate
	for _, tc := range []struct {
		name         string
		issues       []Issue
		live         map[Ref]bool
		resumeBefore time.Time
		want         []Candidate
	}{
		{"refresh resumes no failed or deliberating issue", issues, nil, time.Time{}, []Candidate{
			c{ref(1), StartConvene}, c{ref(3), StartResume}, c{ref(7), StartConvene}, c{ref(10), StartConvene},
		}},
		{"full rebuild resumes failed and orphaned reviews from before the start", issues, nil, start, []Candidate{
			c{ref(1), StartConvene}, c{ref(2), StartResume}, c{ref(3), StartResume}, c{ref(4), StartResume},
			c{ref(7), StartConvene}, c{ref(10), StartConvene},
		}},
		{"a restart resumes what failed or was left in the earlier process", issues, nil, after.Add(time.Hour), []Candidate{
			c{ref(1), StartConvene}, c{ref(2), StartResume}, c{ref(3), StartResume}, c{ref(4), StartResume},
			c{ref(7), StartConvene}, c{ref(10), StartConvene}, c{ref(14), StartResume}, c{ref(15), StartResume},
		}},
		{"live reviews are skipped", issues, map[Ref]bool{ref(1): true, ref(2): true, ref(3): true}, start, []Candidate{
			c{ref(4), StartResume}, c{ref(7), StartConvene}, c{ref(10), StartConvene},
		}},
		{"undecided user issue holds every proposal issue", append(slices.Clone(issues), issue(11, KindUser, StatusTodo, "D11")), nil, start, []Candidate{
			c{ref(11), StartConvene},
		}},
		{"interrupted user issue resumes", []Issue{
			at(issue(12, KindUser, StatusInProgress, "D12", reviewEv(markers.ReviewInterrupted, 1)), after),
			issue(13, KindProposal, StatusTodo, "D1"),
		}, nil, time.Time{}, []Candidate{c{ref(12), StartResume}}},
		{"a decision not yet Done is published again on a full rebuild only", []Issue{
			issue(14, KindProposal, StatusInProgress, "D14", reviewEv(markers.ReviewStarted, 1), decision),
			issue(15, KindProposal, StatusDone, "D15", reviewEv(markers.ReviewStarted, 1), decision),
			issue(16, KindUser, StatusInProgress, "D16", reviewEv(markers.ReviewStarted, 1), decision),
		}, nil, start, []Candidate{c{ref(16), StartResume}, c{ref(14), StartResume}}},
		{"no publish on an event", []Issue{
			issue(14, KindProposal, StatusInProgress, "D14", reviewEv(markers.ReviewStarted, 1), decision),
		}, nil, time.Time{}, nil},
		{"an issue without an Agenda number is never convened", []Issue{
			issue(17, KindProposal, StatusTodo, ""),
			at(issue(18, KindProposal, StatusInProgress, "", reviewEv(markers.ReviewFailed, 1)), before),
			issue(19, KindProposal, StatusTodo, "D19"),
		}, nil, start, []Candidate{c{ref(19), StartConvene}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Candidates(Build(Snapshot{AgendaPrefix: "D", Issues: tc.issues}), tc.live, tc.resumeBefore, nil)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Candidates = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCandidatesRetry(t *testing.T) {
	start := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	before, after := start.Add(-time.Hour), start.Add(time.Minute)
	at := func(is Issue, t time.Time) Issue { is.ReviewAt = t; return is }
	decision := markers.Decision{Version: 1, Rows: []markers.DecisionRow{}, Impl: []string{}, Superseded: []string{}}
	closed := func(is Issue) Issue { is.Closed = true; return is }
	issues := []Issue{
		at(issue(1, KindProposal, StatusInProgress, "D1", reviewEv(markers.ReviewFailed, 1)), after),
		at(issue(2, KindProposal, StatusInProgress, "D2", reviewEv(markers.ReviewResumed, 1)), after),
		at(issue(3, KindProposal, StatusInProgress, "D3", reviewEv(markers.ReviewFailed, 1)), after),
		at(issue(4, KindProposal, StatusInProgress, "D4", reviewEv(markers.ReviewFailed, 1)), before),
		at(issue(5, KindProposal, StatusDone, "D5", reviewEv(markers.ReviewStarted, 1), decision), after),
		closed(at(issue(6, KindProposal, StatusInProgress, "D6", reviewEv(markers.ReviewFailed, 1)), after)),
		at(issue(7, KindProposal, StatusSuperseded, "D7", reviewEv(markers.ReviewFailed, 1)), after),
		issue(8, KindProposal, StatusTodo, "D8"),
	}
	q := Build(Snapshot{AgendaPrefix: "D", Issues: issues})
	set := func(ns ...int) map[Ref]bool {
		m := map[Ref]bool{}
		for _, n := range ns {
			m[ref(n)] = true
		}
		return m
	}
	for _, tc := range []struct {
		name         string
		live         map[Ref]bool
		resumeBefore time.Time
		retry        map[Ref]bool
		want         []Candidate
	}{
		{"a failed or deliberating review of this process is resumed only when retried", nil, start, set(1, 2), []Candidate{
			{ref(1), StartResume}, {ref(2), StartResume}, {ref(4), StartResume}, {ref(8), StartConvene},
		}},
		{"without the retry set neither is resumed", nil, start, nil, []Candidate{
			{ref(4), StartResume}, {ref(8), StartConvene},
		}},
		{"a refresh resumes retried reviews too", nil, time.Time{}, set(3), []Candidate{
			{ref(3), StartResume}, {ref(8), StartConvene},
		}},
		{"a retried issue with a live review is skipped", set(1), start, set(1, 3), []Candidate{
			{ref(3), StartResume}, {ref(4), StartResume}, {ref(8), StartConvene},
		}},
		{"decided, closed and superseded issues are never retried", nil, time.Time{}, set(5, 6, 7), []Candidate{
			{ref(8), StartConvene},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Candidates(q, tc.live, tc.resumeBefore, tc.retry); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Candidates = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRetryableStates(t *testing.T) {
	want := map[State]bool{
		StateFailed: true, StateDeliberating: true, StateInterrupted: true,
		StateDecided: false, StateSuperseded: false, StateClosed: false, StateBlocked: false, StateHeld: false, StateReady: false,
	}
	for s, retryable := range want {
		if got := s.Retryable(); got != retryable {
			t.Errorf("%s.Retryable() = %t, want %t", s, got, retryable)
		}
	}
}

func TestFind(t *testing.T) {
	q := Build(Snapshot{AgendaPrefix: "D", Issues: []Issue{issue(1, KindProposal, StatusTodo, "D1"), issue(2, KindUser, StatusTodo, "D2")}})
	if e, ok := q.Find(ref(2)); !ok || e.Ref != ref(2) || !e.User() {
		t.Errorf("Find(%s) = %+v, %t", ref(2), e, ok)
	}
	if _, ok := q.Find(ref(3)); ok {
		t.Errorf("Find(%s) found an issue that is not on the queue", ref(3))
	}
}

func TestClosedIssues(t *testing.T) {
	closed := func(is Issue) Issue { is.Closed = true; return is }
	decision := markers.Decision{Version: 1, Rows: []markers.DecisionRow{}, Impl: []string{}, Superseded: []string{}}
	issues := []Issue{
		issue(1, KindProposal, StatusInProgress, "D1", reviewEv(markers.ReviewInterrupted, 1)),
		closed(issue(2, KindProposal, StatusTodo, "D2")),
		closed(issue(3, KindProposal, StatusInProgress, "D3", reviewEv(markers.ReviewFailed, 1))),
		closed(issue(4, KindProposal, StatusInProgress, "D4", reviewEv(markers.ReviewInterrupted, 1))),
		closed(issue(5, KindUser, StatusInProgress, "D5", reviewEv(markers.ReviewStarted, 1))),
		closed(issue(6, KindProposal, StatusSuperseded, "D6", reviewEv(markers.ReviewStarted, 1))),
		blocked(issue(7, KindProposal, StatusTodo, "D7"), 5),
		closed(issue(8, KindProposal, StatusInProgress, "D8", reviewEv(markers.ReviewStarted, 1), decision)),
		closed(issue(9, KindProposal, StatusDone, "D9", reviewEv(markers.ReviewStarted, 1), decision)),
	}
	q := Build(Snapshot{AgendaPrefix: "D", Issues: issues})
	if UserPending(q) {
		t.Errorf("a closed undecided user issue holds the agenda")
	}
	states := map[Ref]string{}
	for _, e := range q {
		states[e.Ref] = fmt.Sprintf("%s closed=%t", e.State, e.Closed)
	}
	want := map[Ref]string{
		ref(1): "interrupted closed=false", ref(2): "closed closed=true", ref(3): "closed closed=true",
		ref(4): "closed closed=true", ref(5): "closed closed=true", ref(6): "superseded closed=true",
		ref(7): "ready closed=false", ref(8): "decided closed=true", ref(9): "decided closed=true",
	}
	if !reflect.DeepEqual(states, want) {
		t.Errorf("states = %v, want %v", states, want)
	}
	if got := Candidates(q, nil, time.Now(), nil); !reflect.DeepEqual(got, []Candidate{{ref(1), StartResume}, {ref(7), StartConvene}, {ref(8), StartResume}}) {
		t.Errorf("Candidates on a full rebuild = %v", got)
	}
	if got := Candidates(q, nil, time.Time{}, nil); !reflect.DeepEqual(got, []Candidate{{ref(1), StartResume}, {ref(7), StartConvene}}) {
		t.Errorf("Candidates on a refresh = %v", got)
	}
	for _, e := range q {
		if e.Closed && e.State != StateDecided && Candidates(Queue{e}, nil, time.Now(), nil) != nil {
			t.Errorf("closed %s is a candidate", e.Ref)
		}
	}
	for _, tc := range []struct {
		is   Issue
		left bool
	}{
		{issue(1, KindProposal, StatusInProgress, "D1"), false},
		{issue(1, KindProposal, StatusNone, ""), false},
		{closed(issue(1, KindProposal, StatusInProgress, "D1")), true},
		{issue(1, KindProposal, StatusDone, "D1"), true},
		{issue(1, KindUser, StatusSuperseded, "D1"), true},
		{closed(issue(1, KindProposal, StatusInProgress, "D1", decision)), false},
		{issue(1, KindProposal, StatusDone, "D1", decision), false},
	} {
		if got := tc.is.LeftDeliberation(); got != tc.left {
			t.Errorf("LeftDeliberation(%+v) = %t", tc.is, got)
		}
	}
}

func TestAgendaNumber(t *testing.T) {
	for in, want := range map[string]int{"D1": 1, "D25": 25, "D": 0, "D0": 0, "D01": 0, "X3": 0, "": 0, "D-1": 0} {
		if got := AgendaNumber("D", in); got != want {
			t.Errorf("AgendaNumber(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestParseRef(t *testing.T) {
	if r, n, ok := ParseRef("o/r#12"); !ok || r != "o/r" || n != 12 {
		t.Errorf("ParseRef = %q %d %v", r, n, ok)
	}
	for _, bad := range []string{"o/r", "o#1", "o/r#x", "o/r#0", "/r#1", "a/b/c#1"} {
		if _, _, ok := ParseRef(bad); ok {
			t.Errorf("ParseRef(%q) ok", bad)
		}
	}
}
