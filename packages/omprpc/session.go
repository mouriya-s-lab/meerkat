package omprpc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
)

type SessionSpec struct {
	Options            Options
	Opening            string
	Continue           string
	CompletionTools    []string
	MaxContinuePrompts int
	ReadyTimeout       time.Duration
	ExitGrace          time.Duration
	MaxDuration        time.Duration
	OnReady            func(sessionID, sessionFile string)
}

type SessionResult = agentrpc.SessionResult

type SessionFailure = agentrpc.SessionFailure

func RunSession(ctx context.Context, s SessionSpec) (SessionResult, error) {
	fail := func(reason string) (SessionResult, error) { return SessionResult{}, &SessionFailure{Reason: reason} }

	var timeout *SessionFailure
	if s.MaxDuration > 0 {
		timeout = &SessionFailure{Reason: fmt.Sprintf("session timeout after %gs", s.MaxDuration.Seconds())}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, s.MaxDuration, timeout)
		defer cancel()
	}
	timedOut := func() bool { return timeout != nil && context.Cause(ctx) == error(timeout) }

	readyCtx, cancel := context.WithTimeout(ctx, s.ReadyTimeout)
	proc, err := Start(readyCtx, s.Options)
	cancel()
	if err != nil {
		if timedOut() {
			return SessionResult{}, timeout
		}
		return fail(err.Error())
	}
	res, err := awaitCompletion(ctx, proc, s)
	if err != nil {
		_ = proc.Kill()
		_ = proc.Wait()
		if timedOut() {
			return SessionResult{}, timeout
		}
	}
	return res, err
}

func awaitCompletion(ctx context.Context, proc *Process, s SessionSpec) (SessionResult, error) {
	fail := func(reason string) (SessionResult, error) { return SessionResult{}, &SessionFailure{Reason: reason} }

	data, err := proc.Call(ctx, map[string]any{"type": "get_state"})
	if err != nil {
		return fail(err.Error())
	}
	var state struct {
		SessionID   string `json:"sessionId"`
		SessionFile string `json:"sessionFile"`
	}
	if err := json.Unmarshal(data, &state); err != nil || state.SessionID == "" {
		return fail(fmt.Sprintf("get_state without sessionId: %s", data))
	}
	if s.OnReady != nil {
		s.OnReady(state.SessionID, state.SessionFile)
	}
	completion := make(map[string]bool, len(s.CompletionTools))
	for _, t := range s.CompletionTools {
		completion[t] = true
	}

	if err := proc.Prompt(ctx, s.Opening); err != nil {
		return fail(err.Error())
	}
	starts := map[string]json.RawMessage{}
	continues := 0
	for {
		select {
		case <-ctx.Done():
			return fail(ctx.Err().Error())
		case e, ok := <-proc.Events():
			if !ok {
				proc.awaitStderr()
				return fail(fmt.Sprintf("omp exited before a completion tool %v succeeded: %s", s.CompletionTools, proc.StderrTail()))
			}
			if v, ok := DecodeToolStart(e); ok && completion[v.ToolName] {
				starts[v.ToolCallID] = v.Args
				continue
			}
			if v, ok := DecodeToolEnd(e); ok && completion[v.ToolName] && !v.IsError {
				args, ok := starts[v.ToolCallID]
				if !ok {
					return fail(fmt.Sprintf("%s ended without a start event for %s", v.ToolName, v.ToolCallID))
				}
				if err := proc.CloseStdin(); err != nil {
					return fail(err.Error())
				}
				waitExit(proc, s.ExitGrace)
				return SessionResult{SessionID: state.SessionID, SessionFile: state.SessionFile, ToolName: v.ToolName, Args: args}, nil
			}
			if v, ok := DecodePromptResult(e); ok {
				if v.Status == "error" && v.Error != nil && !v.Error.Retryable {
					return fail(v.Error.Message)
				}
				if continues >= s.MaxContinuePrompts {
					return fail("continue limit reached")
				}
				continues++
				if err := proc.Prompt(ctx, s.Continue); err != nil {
					return fail(err.Error())
				}
			}
		}
	}
}

func waitExit(proc *Process, grace time.Duration) {
	done := make(chan struct{})
	go func() {
		_ = proc.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(grace):
		_ = proc.Kill()
		<-done
	}
}
