package sessions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
)

type Kind string

const (
	KindPrewarm  Kind = "prewarm"
	KindLookup   Kind = "lookup"
	KindQuestion Kind = "question"
)

type Meta struct {
	Kind             Kind         `json:"kind"`
	Ref              string       `json:"ref,omitempty"`
	Question         int64        `json:"question,omitempty"`
	Prewarm          string       `json:"prewarm"`
	Model            string       `json:"model"`
	Seat             string       `json:"seat,omitempty"`
	Tier             config.Tier  `json:"tier,omitempty"`
	Fingerprint      *Fingerprint `json:"fingerprint,omitempty"`
	SummaryFallback  bool         `json:"summaryFallback,omitempty"`
	HeadCommit       string       `json:"headCommit,omitempty"`
	CommitsBehind    int          `json:"commitsBehind,omitempty"`
	ChangedFileCount int          `json:"changedFileCount,omitempty"`
}

type Fingerprint struct {
	Model                 string `json:"model"`
	PromptSha256          string `json:"promptSha256"`
	Tools                 string `json:"tools"`
	RuntimeSettingsSha256 string `json:"runtimeSettingsSha256"`
	Commit                string `json:"commit"`
}

func (f *Fingerprint) UnmarshalJSON(b []byte) error {
	type plain Fingerprint
	var v struct {
		plain
		OMPSettingsSha256 string `json:"ompSettingsSha256"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*f = Fingerprint(v.plain)
	if f.RuntimeSettingsSha256 == "" {
		f.RuntimeSettingsSha256 = v.OMPSettingsSha256
	}
	return nil
}

type File struct {
	Path              string
	ID                string
	ParentSession     string
	StartedAt         time.Time
	LastAt            time.Time
	Meta              *Meta
	ToolOK            map[string]time.Time
	LastError         string
	Failure           string
	FailedAt          time.Time
	Usage             *Usage
	ReadBytes         int64
	LastContextTokens int64
}

type Usage struct {
	InputTokens      int64   `json:"inputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	CacheHitRatio    float64 `json:"cacheHitRatio"`
}

func usageOf(input, cacheRead, cacheWrite int64) *Usage {
	total := input + cacheRead + cacheWrite
	if total == 0 {
		return nil
	}
	return &Usage{
		InputTokens: input, CacheReadTokens: cacheRead, CacheWriteTokens: cacheWrite,
		CacheHitRatio: float64(cacheRead) / float64(total),
	}
}

type failureRecord struct {
	Reason    string      `json:"reason"`
	At        time.Time   `json:"at,omitzero"`
	ID        string      `json:"id,omitzero"`
	Kind      Kind        `json:"kind,omitzero"`
	Prewarm   string      `json:"prewarm,omitzero"`
	Ref       string      `json:"ref,omitzero"`
	Seat      string      `json:"seat,omitzero"`
	Question  int64       `json:"question,omitzero"`
	Tier      config.Tier `json:"tier,omitzero"`
	Model     string      `json:"model,omitzero"`
	StartedAt time.Time   `json:"startedAt,omitzero"`
}

func FailurePath(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".meerkat-failure.json"
}

func writeFailure(sessionFile string, rec failureRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	path := FailurePath(sessionFile)
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func (f *File) CompletedAt(tools []string) (time.Time, bool) {
	var at time.Time
	var ok bool
	for _, t := range tools {
		if ts, done := f.ToolOK[t]; done && (!ok || ts.After(at)) {
			at, ok = ts, true
		}
	}
	return at, ok
}

var ErrNotSession = errors.New("not an omp session file")

const maxLineBytes = 64 << 20

type entry struct {
	Type          string `json:"type"`
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"`
	ParentSession string `json:"parentSession"`
	CustomType    string `json:"customType"`
	Message       struct {
		Role         string `json:"role"`
		ToolName     string `json:"toolName"`
		IsError      bool   `json:"isError"`
		ErrorMessage string `json:"errorMessage"`
		Content      []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			Input      int64 `json:"input"`
			CacheRead  int64 `json:"cacheRead"`
			CacheWrite int64 `json:"cacheWrite"`
		} `json:"usage"`
	} `json:"message"`
}

func (e *entry) isMeta() bool { return e.Type == "custom" && e.CustomType == "meerkat-meta" }

type metaLine struct {
	entry
	Data json.RawMessage `json:"data"`
}

func (l *metaLine) meta() (*Meta, bool) {
	var m Meta
	if json.Unmarshal(l.Data, &m) != nil {
		return nil, false
	}
	return &m, true
}

type header struct {
	id, parentSession string
	startedAt         time.Time
}

type lineReader struct {
	r    *bufio.Reader
	long []byte
	line []byte
	err  error
}

const (
	headerBuf = 4 << 10
	entryBuf  = 64 << 10
)

func newLineReader(size int) *lineReader {
	return &lineReader{r: bufio.NewReaderSize(nil, size)}
}

func (l *lineReader) open(path string) (*os.File, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	l.r.Reset(fh)
	l.line, l.err = nil, nil
	return fh, nil
}

func (l *lineReader) scan() bool {
	if l.err != nil {
		return false
	}
	line, err := l.r.ReadSlice('\n')
	if err == bufio.ErrBufferFull {
		l.long = append(l.long[:0], line...)
		for err == bufio.ErrBufferFull {
			if len(l.long) > maxLineBytes {
				l.err = bufio.ErrTooLong
				return false
			}
			line, err = l.r.ReadSlice('\n')
			l.long = append(l.long, line...)
		}
		line = l.long
	}
	switch {
	case err == io.EOF && len(line) == 0:
		l.err = err
		return false
	case err != nil && err != io.EOF:
		l.err = err
		return false
	}
	l.err = err
	if len(line) > maxLineBytes {
		l.err = bufio.ErrTooLong
		return false
	}
	line = bytes.TrimSuffix(line, []byte{'\n'})
	l.line = bytes.TrimSuffix(line, []byte{'\r'})
	return true
}

func (l *lineReader) bytes() []byte { return l.line }

func (l *lineReader) failed() error {
	if l.err == io.EOF {
		return nil
	}
	return l.err
}

func scanHeader(l *lineReader) (header, error) {
	for l.scan() {
		var e entry
		if json.Unmarshal(l.bytes(), &e) != nil {
			continue
		}
		switch e.Type {
		case "title":
		case "session":
			if e.ID != "" {
				return header{id: e.ID, parentSession: e.ParentSession, startedAt: parseTime(e.Timestamp)}, nil
			}
		default:
			return header{}, ErrNotSession
		}
	}
	if err := l.failed(); err != nil {
		return header{}, err
	}
	return header{}, ErrNotSession
}

func readHeader(path string, l *lineReader) (header, error) {
	fh, err := l.open(path)
	if err != nil {
		return header{}, err
	}
	defer fh.Close()
	return scanHeader(l)
}

func readMeta(path string, l *lineReader) (*Meta, error) {
	fh, err := l.open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	if _, err := scanHeader(l); err != nil {
		return nil, err
	}
	var meta *Meta
	for l.scan() {
		line := l.bytes()
		if !bytes.Contains(line, metaToken) {
			continue
		}
		var ml metaLine
		if json.Unmarshal(line, &ml) != nil || !ml.isMeta() {
			continue
		}
		if m, ok := ml.meta(); ok {
			meta = m
		}
	}
	return meta, l.failed()
}

var metaToken = []byte(`"meerkat-meta"`)

func ParseFile(path string) (*File, error) {
	l := newLineReader(entryBuf)
	fh, err := l.open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	h, err := scanHeader(l)
	if err != nil {
		return nil, err
	}
	f := &File{
		Path: path, ID: h.id, ParentSession: h.parentSession, StartedAt: h.startedAt, LastAt: h.startedAt,
		ToolOK: map[string]time.Time{},
	}
	var input, cacheRead, cacheWrite, readBytes, lastCtx int64
	for l.scan() {
		var e entry
		if json.Unmarshal(l.bytes(), &e) != nil {
			continue
		}
		ts := parseTime(e.Timestamp)
		if ts.After(f.LastAt) {
			f.LastAt = ts
		}
		if e.isMeta() {
			var ml metaLine
			if json.Unmarshal(l.bytes(), &ml) == nil {
				if m, ok := ml.meta(); ok {
					f.Meta = m
				}
			}
			continue
		}
		if e.Type != "message" || ts.Before(f.StartedAt) {
			continue
		}
		switch e.Message.Role {
		case "toolResult":
			if !e.Message.IsError {
				f.ToolOK[e.Message.ToolName] = ts
				if e.Message.ToolName == "read" {
					for _, part := range e.Message.Content {
						if part.Type == "text" {
							readBytes += int64(len(part.Text))
						}
					}
				}
			}
		case "assistant":
			if e.Message.ErrorMessage != "" {
				f.LastError = e.Message.ErrorMessage
			}
			u := &e.Message.Usage
			in := max(u.Input, 0)
			cr := max(u.CacheRead, 0)
			cw := max(u.CacheWrite, 0)
			input += in
			cacheRead += cr
			cacheWrite += cw
			if turnCtx := in + cr + cw; turnCtx > 0 {
				lastCtx = turnCtx
			}
		}
	}
	if err := l.failed(); err != nil {
		return nil, err
	}
	f.Usage = usageOf(input, cacheRead, cacheWrite)
	f.ReadBytes = readBytes
	f.LastContextTokens = lastCtx
	switch b, err := os.ReadFile(FailurePath(path)); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		var rec failureRecord
		if err := json.Unmarshal(b, &rec); err != nil {
			return nil, fmt.Errorf("%s: %w", FailurePath(path), err)
		}
		f.Failure, f.FailedAt = rec.Reason, rec.At
		if f.Meta == nil {
			backfillMeta(f, rec)
		}
	}
	return f, nil
}

func skipped(err error) bool {
	return errors.Is(err, ErrNotSession) || errors.Is(err, fs.ErrNotExist)
}

func walk(dir string, session func(path string) error, record func(path string) error) error {
	var records []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		switch {
		case d.IsDir():
		case strings.HasSuffix(path, ".jsonl"):
			return session(path)
		case record != nil && strings.HasSuffix(path, ".meerkat-failure.json"):
			records = append(records, path)
		}
		return nil
	})
	if err != nil || record == nil {
		return err
	}
	for _, path := range records {
		if err := record(path); err != nil {
			return err
		}
	}
	return nil
}

type Candidate struct {
	path      string
	startedAt time.Time
	orphan    *File
}

func (c Candidate) Parse() (f *File, ok bool, err error) {
	if c.orphan != nil {
		return c.orphan, true, nil
	}
	f, err = ParseFile(c.path)
	if skipped(err) {
		return nil, false, nil
	}
	return f, err == nil, err
}

func Newest(dir string) ([]Candidate, error) {
	var out []Candidate
	lr := newLineReader(headerBuf)
	err := walk(dir, func(path string) error {
		h, err := readHeader(path, lr)
		if skipped(err) {
			return nil
		}
		if err != nil {
			return err
		}
		out = append(out, Candidate{path: path, startedAt: h.startedAt})
		return nil
	}, func(recPath string) error {
		f, ok, err := orphanFile(recPath)
		if ok {
			out = append(out, Candidate{path: f.Path, startedAt: f.StartedAt, orphan: f})
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].startedAt.After(out[j].startedAt) })
	return out, nil
}

func Matching(dir string, keep func(*Meta) bool) ([]*File, error) {
	var out []*File
	lr := newLineReader(entryBuf)
	err := walk(dir, func(path string) error {
		m, err := readMeta(path, lr)
		if skipped(err) || err == nil && m != nil && !keep(m) {
			return nil
		}
		if err != nil {
			return err
		}
		f, err := ParseFile(path)
		if skipped(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if m == nil && (f.Meta == nil || !keep(f.Meta)) {
			return nil
		}
		out = append(out, f)
		return nil
	}, func(recPath string) error {
		f, ok, err := orphanFile(recPath)
		if ok && keep(f.Meta) {
			out = append(out, f)
		}
		return err
	})
	return out, err
}

func orphanFile(recPath string) (*File, bool, error) {
	sessionFile := strings.TrimSuffix(recPath, ".meerkat-failure.json") + ".jsonl"
	if _, err := os.Stat(sessionFile); err == nil {
		return nil, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	b, err := os.ReadFile(recPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var rec failureRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, false, fmt.Errorf("%s: %w", recPath, err)
	}
	f := &File{Path: sessionFile, ToolOK: map[string]time.Time{}, Failure: rec.Reason, FailedAt: rec.At}
	if !backfillMeta(f, rec) {
		return nil, false, nil
	}
	return f, true, nil
}

func backfillMeta(f *File, rec failureRecord) bool {
	if rec.ID == "" || rec.Kind == "" {
		return false
	}
	f.Meta = &Meta{
		Kind: rec.Kind, Prewarm: rec.Prewarm, Ref: rec.Ref, Seat: rec.Seat,
		Question: rec.Question, Tier: rec.Tier, Model: rec.Model,
	}
	if f.ID == "" {
		f.ID = rec.ID
	}
	if f.StartedAt.IsZero() {
		f.StartedAt = rec.StartedAt
	}
	if f.LastAt.IsZero() {
		f.LastAt = rec.StartedAt
	}
	return true
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}
