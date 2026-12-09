package acprpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
)

const maxFrameBytes = 64 << 20

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if len(e.Data) > 0 {
		return fmt.Sprintf("%s (code %d): %s", e.Message, e.Code, e.Data)
	}
	return fmt.Sprintf("%s (code %d)", e.Message, e.Code)
}

const (
	codeAuthRequired   = -32000
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
)

type inbound struct {
	Seq    uint64
	ID     json.RawMessage
	Method string
	Params json.RawMessage
}

func (m inbound) isRequest() bool { return len(m.ID) > 0 }

type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type reply struct {
	seq    uint64
	result json.RawMessage
	err    *RPCError
}

type conn struct {
	w       io.Writer
	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan reply

	in     chan inbound
	quit   chan struct{}
	closed chan struct{}
	once   sync.Once
}

func newConn(r io.Reader, w io.Writer) *conn {
	c := &conn{w: w, pending: map[string]chan reply{}, in: make(chan inbound), quit: make(chan struct{}), closed: make(chan struct{})}
	raw := make(chan inbound)
	go c.read(r, raw)
	go pump(raw, c.in, c.quit)
	return c
}

func (c *conn) Inbound() <-chan inbound { return c.in }

func (c *conn) Closed() <-chan struct{} { return c.closed }

func (c *conn) Stop() { c.once.Do(func() { close(c.quit) }) }

func (c *conn) Call(ctx context.Context, method string, params, result any) error {
	_, err := c.CallSeq(ctx, method, params, result)
	return err
}

func (c *conn) CallSeq(ctx context.Context, method string, params, result any) (uint64, error) {
	id := strconv.FormatInt(c.nextID.Add(1), 10)
	p, err := json.Marshal(params)
	if err != nil {
		return 0, err
	}
	ch := make(chan reply, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()
	if err := c.write(frame{JSONRPC: "2.0", ID: json.RawMessage(id), Method: method, Params: p}); err != nil {
		return 0, fmt.Errorf("write %s: %w", method, err)
	}
	var r reply
	select {
	case r = <-ch:
	case <-c.closed:
		select {
		case r = <-ch:
		default:
			return 0, errExited
		}
	case <-ctx.Done():
		return 0, context.Cause(ctx)
	}
	if r.err != nil {
		return r.seq, r.err
	}
	if result != nil && len(r.result) > 0 {
		if err := json.Unmarshal(r.result, result); err != nil {
			return r.seq, fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return r.seq, nil
}

var errExited = errors.New("agy exited")

func (c *conn) Notify(method string, params any) error {
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(frame{JSONRPC: "2.0", Method: method, Params: p})
}

func (c *conn) Respond(id json.RawMessage, result any, rerr *RPCError) error {
	f := frame{JSONRPC: "2.0", ID: id, Error: rerr}
	if rerr == nil {
		b, err := json.Marshal(result)
		if err != nil {
			return err
		}
		f.Result = b
	}
	return c.write(f)
}

func (c *conn) write(f frame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}

func (c *conn) read(r io.Reader, out chan<- inbound) {
	defer close(c.closed)
	defer close(out)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxFrameBytes)
	var seq uint64
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var f frame
		if err := json.Unmarshal(line, &f); err != nil {
			slog.Warn("agy: undecodable stdout frame", "err", err)
			continue
		}
		if f.Method == "" {
			c.pendingMu.Lock()
			ch, ok := c.pending[string(f.ID)]
			c.pendingMu.Unlock()
			if ok {
				ch <- reply{seq: seq, result: bytes.Clone(f.Result), err: f.Error}
			}
			continue
		}
		seq++
		out <- inbound{Seq: seq, ID: bytes.Clone(f.ID), Method: f.Method, Params: bytes.Clone(f.Params)}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		slog.Warn("agy: stdout read failed", "err", err)
	}
}

func pump(in <-chan inbound, out chan<- inbound, quit <-chan struct{}) {
	defer close(out)
	var queue []inbound
	for in != nil || len(queue) > 0 {
		var send chan<- inbound
		var head inbound
		if len(queue) > 0 {
			send = out
			head = queue[0]
		}
		select {
		case m, ok := <-in:
			if !ok {
				in = nil
				continue
			}
			queue = append(queue, m)
		case send <- head:
			queue[0] = inbound{}
			queue = queue[1:]
		case <-quit:
			if in != nil {
				for range in {
				}
			}
			return
		}
	}
}
