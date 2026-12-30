package queue

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/markers"
)

type Ref string

func FormatRef(repo string, n int) Ref { return Ref(fmt.Sprintf("%s#%d", repo, n)) }

func ParseRef(s string) (repo string, n int, ok bool) {
	repo, num, ok := strings.Cut(s, "#")
	if !ok || strings.Count(repo, "/") != 1 || strings.HasPrefix(repo, "/") || strings.HasSuffix(repo, "/") {
		return "", 0, false
	}
	n, err := strconv.Atoi(num)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return repo, n, true
}

type Kind int

const (
	KindNone Kind = iota
	KindUser
	KindProposal
	KindImplementation
)

type Status int

const (
	StatusNone Status = iota
	StatusTodo
	StatusInProgress
	StatusDone
	StatusSuperseded
)

type Issue struct {
	Ref        Ref
	Number     int
	Closed     bool
	Kind       Kind
	Status     Status
	StatusName string
	Agenda     string
	BlockedBy  []Ref
	Markers    []markers.Marker
	ReviewAt   time.Time
}

func (is Issue) LeftDeliberation() bool {
	if hasKind(is.Markers, markers.KindDecision) {
		return false
	}
	return is.Closed || is.Status == StatusDone || is.Status == StatusSuperseded
}

func (is Issue) OpenUndecided() bool {
	return (is.Kind == KindUser || is.Kind == KindProposal) && !is.Closed && !decided(is) && !superseded(is)
}

type Seat struct {
	ID      string
	CanVote bool
}

type Snapshot struct {
	Issues       []Issue
	Seats        []Seat
	AgendaPrefix string
}

type State string

const (
	StateDecided      State = "decided"
	StateSuperseded   State = "superseded"
	StateClosed       State = "closed"
	StateBlocked      State = "blocked"
	StateHeld         State = "held"
	StateDeliberating State = "deliberating"
	StateInterrupted  State = "interrupted"
	StateFailed       State = "failed"
	StateReady        State = "ready"
)

type Entry struct {
	Ref       Ref      `json:"ref"`
	Agenda    *string  `json:"agenda"`
	Kind      string   `json:"kind"`
	Status    *string  `json:"status"`
	BlockedBy []Ref    `json:"blockedBy"`
	State     State    `json:"state"`
	Notes     []string `json:"notes"`
	Review    *Review  `json:"review"`
	Closed    bool     `json:"closed"`

	user        bool
	number      int
	issue       int
	reviewAt    time.Time
	unpublished bool
}

type Review struct {
	Round   int      `json:"round"`
	Version *int     `json:"version"`
	Votes   []string `json:"votes"`
	Pending []string `json:"pending"`
}

type Queue []Entry

const (
	kindUser     = "User"
	kindProposal = "Proposal"
)

func Build(s Snapshot) Queue {
	byRef := make(map[Ref]*Issue, len(s.Issues))
	for i := range s.Issues {
		byRef[s.Issues[i].Ref] = &s.Issues[i]
	}
	userPending := false
	for _, is := range s.Issues {
		if is.Kind == KindUser && !decided(is) && !superseded(is) && !is.Closed {
			userPending = true
		}
	}
	q := Queue{}
	for _, is := range s.Issues {
		if is.Kind != KindUser && is.Kind != KindProposal {
			continue
		}
		e := Entry{
			Ref:       is.Ref,
			Kind:      kindProposal,
			BlockedBy: []Ref{},
			Notes:     []string{},
			user:      is.Kind == KindUser,
			number:    AgendaNumber(s.AgendaPrefix, is.Agenda),
			issue:     is.Number,
			reviewAt:  is.ReviewAt,
			Closed:    is.Closed,
		}
		if e.user {
			e.Kind = kindUser
		}
		if is.Agenda != "" {
			e.Agenda = new(is.Agenda)
		}
		if is.StatusName != "" {
			e.Status = new(is.StatusName)
		}
		waiting := false
		for _, p := range is.BlockedBy {
			pre, ok := byRef[p]
			if !ok || pre.Kind != KindUser {
				e.Notes = append(e.Notes, fmt.Sprintf("Blocked by %s ignored: not a user issue in the Project", p))
				continue
			}
			e.BlockedBy = append(e.BlockedBy, p)
			if !pre.Closed && !decided(*pre) && !superseded(*pre) {
				waiting = true
			}
		}
		e.Review = reviewProgress(is.Markers, s.Seats)
		e.State = state(is, waiting, userPending)
		e.unpublished = hasKind(is.Markers, markers.KindDecision) && is.Status != StatusDone
		q = append(q, e)
	}
	slices.SortStableFunc(q, compare)
	return q
}

func state(is Issue, waiting, userPending bool) State {
	switch {
	case decided(is):
		return StateDecided
	case superseded(is):
		return StateSuperseded
	case is.Closed:
		return StateClosed
	case waiting:
		return StateBlocked
	case is.Kind != KindUser && userPending:
		return StateHeld
	}
	if r, ok := markers.LastReview(is.Markers); ok {
		switch r.Event {
		case markers.ReviewStarted, markers.ReviewResumed:
			return StateDeliberating
		case markers.ReviewInterrupted:
			return StateInterrupted
		case markers.ReviewFailed:
			return StateFailed
		case markers.ReviewBlocked:
		}
	}
	return StateReady
}

func decided(is Issue) bool {
	return is.Status == StatusDone || hasKind(is.Markers, markers.KindDecision)
}

func superseded(is Issue) bool {
	return is.Status == StatusSuperseded || hasKind(is.Markers, markers.KindSuperseded)
}

func hasKind(ms []markers.Marker, k markers.Kind) bool {
	return slices.ContainsFunc(ms, func(m markers.Marker) bool { return m.Kind() == k })
}

func reviewProgress(ms []markers.Marker, seats []Seat) *Review {
	last, ok := markers.LastReview(ms)
	if !ok {
		return nil
	}
	r := &Review{Round: last.Round, Votes: []string{}, Pending: []string{}}
	for _, m := range ms {
		if d, ok := m.(markers.Draft); ok && (r.Version == nil || d.Version > *r.Version) {
			r.Version = new(d.Version)
		}
	}
	voted := map[string]bool{}
	if r.Version != nil {
		for _, m := range ms {
			if v, ok := m.(markers.Vote); ok && v.Version == *r.Version && !voted[v.Seat] {
				voted[v.Seat] = true
				r.Votes = append(r.Votes, v.Seat)
			}
		}
	}
	for _, s := range seats {
		if s.CanVote && !voted[s.ID] {
			r.Pending = append(r.Pending, s.ID)
		}
	}
	return r
}

func compare(a, b Entry) int {
	if a.user != b.user {
		if a.user {
			return -1
		}
		return 1
	}
	if (a.number == 0) != (b.number == 0) {
		if a.number == 0 {
			return 1
		}
		return -1
	}
	if c := cmp.Compare(a.number, b.number); c != 0 {
		return c
	}
	return cmp.Compare(a.issue, b.issue)
}

func AgendaNumber(prefix, agenda string) int {
	rest, ok := strings.CutPrefix(agenda, prefix)
	if !ok || rest == "" || rest[0] == '0' {
		return 0
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func (q Queue) Find(ref Ref) (Entry, bool) {
	i := slices.IndexFunc(q, func(e Entry) bool { return e.Ref == ref })
	if i < 0 {
		return Entry{}, false
	}
	return q[i], true
}

func (s State) Retryable() bool {
	switch s {
	case StateFailed, StateDeliberating, StateInterrupted:
		return true
	case StateDecided, StateSuperseded, StateClosed, StateBlocked, StateHeld, StateReady:
		return false
	default:
		panic(fmt.Sprintf("unhandled queue state %q", s))
	}
}

func (e Entry) User() bool { return e.user }

func UserPending(q Queue) bool {
	return slices.ContainsFunc(q, func(e Entry) bool {
		return e.user && !e.Closed && e.State != StateDecided && e.State != StateSuperseded
	})
}

type Start int

const (
	StartConvene Start = iota
	StartResume
)

func (s Start) String() string {
	switch s {
	case StartConvene:
		return "convene"
	case StartResume:
		return "resume"
	}
	return fmt.Sprintf("Start(%d)", int(s))
}

type Candidate struct {
	Ref   Ref
	Start Start
}

func Candidates(q Queue, live map[Ref]bool, resumeBefore time.Time, retry map[Ref]bool) []Candidate {
	var out []Candidate
	for _, e := range q {
		if live[e.Ref] || e.Agenda == nil || (e.Closed && !(e.State == StateDecided && e.unpublished)) {
			continue
		}
		switch e.State {
		case StateReady:
			out = append(out, Candidate{e.Ref, StartConvene})
		case StateInterrupted:
			out = append(out, Candidate{e.Ref, StartResume})
		case StateFailed, StateDeliberating:
			if retry[e.Ref] || e.reviewAt.Before(resumeBefore) {
				out = append(out, Candidate{e.Ref, StartResume})
			}
		case StateDecided:
			if e.unpublished && !resumeBefore.IsZero() {
				out = append(out, Candidate{e.Ref, StartResume})
			}
		case StateSuperseded, StateClosed, StateBlocked, StateHeld:
		default:
			panic(fmt.Sprintf("unhandled queue state %q", e.State))
		}
	}
	return out
}
