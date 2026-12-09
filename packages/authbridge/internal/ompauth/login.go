package ompauth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
)

var (
	errCancelled     = errors.New("ompauth: login cancelled")
	errLoginFinished = errors.New("ompauth: login has already finished")
)

type Login struct {
	proc *proc
	id   string

	prompts  chan Prompt
	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	pumpDone chan struct{}
	done     chan struct{}

	cancelled atomic.Bool

	mu     sync.Mutex
	queue  []Prompt
	sealed bool

	err error
}

func StartLogin(ctx context.Context, cfg Config, providerID string) (*Login, error) {
	if providerID == "" {
		return nil, errors.New("ompauth: provider id is required")
	}
	p, err := openRPC(ctx, cfg)
	if err != nil {
		return nil, err
	}
	id := p.nextID()
	if err := p.send(providerCommand{header{ID: id, Type: "login"}, providerID}); err != nil {
		err = p.sendFailed(ctx, err)
		p.abort()
		return nil, err
	}

	l := &Login{
		proc:     p,
		id:       id,
		prompts:  make(chan Prompt),
		wake:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		pumpDone: make(chan struct{}),
		done:     make(chan struct{}),
	}
	go l.pump()
	go l.run()
	go l.watch(ctx)
	return l, nil
}

func (l *Login) Prompts() <-chan Prompt { return l.prompts }

func (l *Login) Done() <-chan struct{} { return l.done }

func (l *Login) Err() error {
	select {
	case <-l.done:
		return l.err
	default:
		return nil
	}
}

func (l *Login) Answer(inputID, value string) error {
	if inputID == "" {
		return errors.New("ompauth: input id is required")
	}
	select {
	case <-l.done:
		return errLoginFinished
	default:
	}
	if err := l.proc.send(uiResponse{Type: "extension_ui_response", ID: inputID, Value: value}); err != nil {
		if errors.Is(err, errStdinClosed) || errors.Is(err, os.ErrClosed) {
			return errLoginFinished
		}
		return err
	}
	return nil
}

func (l *Login) Cancel() {
	select {
	case <-l.done:
		return
	default:
	}
	l.stopOnce.Do(func() {
		l.cancelled.Store(true)
		close(l.stop)
		l.proc.terminate()
	})
	<-l.done
}

func (l *Login) watch(ctx context.Context) {
	select {
	case <-ctx.Done():
		l.Cancel()
	case <-l.done:
	}
}

func (l *Login) run() {
	p := l.proc
	responded := false
	var result error
	for f := range p.frames {
		switch f.Type {
		case "extension_ui_request":
			l.request(f)
		case "response":
			if f.ID == l.id && !responded {
				responded = true
				if !f.Success {
					result = responseError(f)
				}
				p.closeStdin()
			}
		}
	}
	p.finish(context.Background())

	switch {
	case responded:
		l.err = result
	case l.cancelled.Load():
		l.err = errCancelled
	default:
		l.err = fmt.Errorf("ompauth: omp exited before the login finished: %s", p.failure())
	}
	l.seal()
	<-l.pumpDone
	close(l.done)
}

func (l *Login) request(f frame) {
	switch f.Method {
	case "open_url":
		l.enqueue(OpenURL{URL: f.URL, LaunchURL: f.LaunchURL, Instructions: f.Instructions})
	case "input":
		l.enqueue(Input{ID: f.ID, Title: f.Title, Placeholder: f.Placeholder})
	}
}

func (l *Login) enqueue(p Prompt) {
	l.mu.Lock()
	l.queue = append(l.queue, p)
	l.mu.Unlock()
	l.signal()
}

func (l *Login) seal() {
	l.mu.Lock()
	l.sealed = true
	l.mu.Unlock()
	l.signal()
}

func (l *Login) signal() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *Login) pump() {
	defer close(l.pumpDone)
	defer close(l.prompts)
	for {
		l.mu.Lock()
		if len(l.queue) > 0 {
			next := l.queue[0]
			l.queue[0] = nil
			l.queue = l.queue[1:]
			l.mu.Unlock()
			select {
			case l.prompts <- next:
			case <-l.stop:
				return
			}
			continue
		}
		sealed := l.sealed
		l.mu.Unlock()
		if sealed {
			return
		}
		select {
		case <-l.wake:
		case <-l.stop:
			return
		}
	}
}
