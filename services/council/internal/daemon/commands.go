package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/mouriya-s-lab/meerkat/services/council/internal/queue"
)

var ErrStopped = errors.New("daemon stopped")

type UnknownIssueError struct{ Number int }

func (e UnknownIssueError) Error() string {
	return fmt.Sprintf("issue #%d is not a user or proposal issue on the queue", e.Number)
}

type ConflictError struct {
	Ref   queue.Ref
	Live  bool
	State queue.State
}

func (e ConflictError) Error() string {
	if e.Live {
		return fmt.Sprintf("%s has a live review", e.Ref)
	}
	return fmt.Sprintf("%s is %s; only failed, deliberating or interrupted issues can be retried", e.Ref, e.State)
}

type command interface {
	apply(ctx context.Context, d *Daemon) pass
	reject(err error)
}

func (d *Daemon) send(ctx context.Context, c command) error {
	select {
	case d.commands <- c:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-d.stopped:
		return ErrStopped
	}
}

func (d *Daemon) request(ctx context.Context, c command, reply <-chan error) error {
	if err := d.send(ctx, c); err != nil {
		return err
	}
	return <-reply
}

func (d *Daemon) execute(ctx context.Context, c command) pass {
	if ctx.Err() != nil {
		c.reject(ErrStopped)
		return pass{skip: true}
	}
	return c.apply(ctx, d)
}

type rebuildCommand struct {
	accepted chan error
}

func (c rebuildCommand) apply(ctx context.Context, d *Daemon) pass {
	c.accepted <- nil
	return d.fullRebuild(ctx)
}

func (c rebuildCommand) reject(err error) {
	c.accepted <- err
}

func (d *Daemon) Rebuild(ctx context.Context) error {
	accepted := make(chan error, 1)
	return d.request(ctx, rebuildCommand{accepted: accepted}, accepted)
}

type retryCommand struct {
	number int
	reply  chan error
}

func (c retryCommand) apply(_ context.Context, d *Daemon) pass {
	if err := d.admitRetry(c.number); err != nil {
		c.reply <- err
		return pass{skip: true}
	}
	c.reply <- nil
	return pass{}
}

func (c retryCommand) reject(err error) {
	c.reply <- err
}

func (d *Daemon) admitRetry(number int) error {
	r, ok := d.records[number]
	if !ok {
		return UnknownIssueError{Number: number}
	}
	e, ok := d.Queue().Find(r.issue.Ref)
	if !ok {
		return UnknownIssueError{Number: number}
	}
	if d.live[number] != nil {
		return ConflictError{Ref: e.Ref, Live: true, State: e.State}
	}
	if !e.State.Retryable() {
		return ConflictError{Ref: e.Ref, State: e.State}
	}
	d.retries[e.Ref] = true
	return nil
}

func (d *Daemon) Retry(ctx context.Context, number int) error {
	reply := make(chan error, 1)
	return d.request(ctx, retryCommand{number: number, reply: reply}, reply)
}
