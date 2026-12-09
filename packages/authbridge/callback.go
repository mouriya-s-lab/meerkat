package authbridge

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/mouriya-s-lab/meerkat/packages/authbridge/internal/agyauth"
)

const (
	maxCallbackQueryBytes = 8 << 10
	maxLoopbackDrainBytes = 64 << 10
	maxAuthErrorRunes     = 200
)

func stateMatches(captured, got string) bool {
	return captured != "" && subtle.ConstantTimeCompare([]byte(captured), []byte(got)) == 1
}

func hasControl(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func parseCallbackQuery(raw, capturedState string) (url.Values, *apiError) {
	if strings.TrimSpace(raw) == "" {
		return nil, badRequest("callbackUrl is required")
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, badRequest("callbackUrl is not a valid URL")
	}
	if len(u.RawQuery) > maxCallbackQueryBytes {
		return nil, badRequest("callbackUrl query is too long")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, badRequest("callbackUrl query is malformed")
	}
	for key, values := range query {
		if hasControl(key) {
			return nil, badRequest("callbackUrl query contains control characters")
		}
		for _, v := range values {
			if hasControl(v) {
				return nil, badRequest("callbackUrl query contains control characters")
			}
		}
	}
	states := query["state"]
	if len(states) != 1 || !stateMatches(capturedState, states[0]) {
		return nil, errStateMismatch()
	}
	if query.Get("code") == "" && query.Get("error") == "" {
		return nil, badRequest("callbackUrl carries neither a code nor an error")
	}
	return query, nil
}

func errStateMismatch() *apiError {
	return newAPIError(http.StatusBadRequest, "state_mismatch", "callbackUrl does not carry the expected state")
}

func (b *Bridge) forwardLoopback(ctx context.Context, k oauthLoopbackKind, query url.Values) *apiError {
	target := "http://127.0.0.1:" + k.port + k.path + "?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return internalError(errors.New("build loopback callback request"))
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return newAPIError(http.StatusBadGateway, "callback_failed", "could not reach the login callback listener")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxLoopbackDrainBytes))
	return nil
}

type agyReply interface{ isAgyReply() }

type agyCodeReply struct{ code string }

type agyDeniedReply struct{ reason string }

func (agyCodeReply) isAgyReply()   {}
func (agyDeniedReply) isAgyReply() {}

func agyReplyFromInput(value, capturedState string) (agyReply, *apiError) {
	trimmed := strings.TrimSpace(value)
	if u, err := url.Parse(trimmed); err == nil && u.IsAbs() && u.Host != "" {
		query := u.Query()
		if query.Get("error") != "" || query.Get("code") != "" {
			if !stateMatches(capturedState, query.Get("state")) {
				return nil, errStateMismatch()
			}
			return agyReplyFromQuery(query)
		}
	}
	return agyCodeFromString(value)
}

func agyReplyFromQuery(query url.Values) (agyReply, *apiError) {
	if reason := query.Get("error"); reason != "" {
		return agyDeniedReply{reason: reason}, nil
	}
	return agyCodeFromString(query.Get("code"))
}

func agyCodeFromString(s string) (agyReply, *apiError) {
	code, err := agyauth.SanitizeCode(s)
	if err != nil {
		return nil, badRequest("the code is not acceptable: " + err.Error())
	}
	return agyCodeReply{code: code}, nil
}

func (b *Bridge) applyAgyReply(ctx context.Context, f *flow, login agyLogin, reply agyReply) *apiError {
	switch r := reply.(type) {
	case agyCodeReply:
		if err := login.SubmitCode(r.code); err != nil {
			return newAPIError(http.StatusConflict, "conflict", capMessage(err.Error(), 512))
		}
	case agyDeniedReply:
		b.failAuthorization(ctx, f, r.reason)
	}
	return nil
}

func (b *Bridge) failAuthorization(ctx context.Context, f *flow, reason string) {
	reason = capMessage(reason, maxAuthErrorRunes)
	if reason == "" {
		reason = "unknown error"
	}
	b.flows.abort(f, flowFailed, "Authorization failed: "+reason)
	select {
	case <-f.finished:
	case <-ctx.Done():
	}
}

func pasteStateOK(value, capturedState string) bool {
	if capturedState == "" {
		return true
	}
	trimmed := strings.TrimSpace(value)
	var rawQuery string
	if u, err := url.Parse(trimmed); err == nil && u.IsAbs() && u.Host != "" {
		rawQuery = u.RawQuery
	} else if strings.Contains(trimmed, "=") {
		rawQuery = strings.TrimPrefix(trimmed, "?")
	} else {
		return true
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return true
	}
	states := query["state"]
	if len(states) == 0 {
		return true
	}
	return len(states) == 1 && stateMatches(capturedState, states[0])
}

func (b *Bridge) submitCallback(ctx context.Context, f *flow, raw string) *apiError {
	snap := b.flows.snapshot(f)
	if snap.state != flowPending || snap.handle == nil {
		return newAPIError(http.StatusConflict, "flow_not_pending", "the flow is not waiting for a callback")
	}
	switch h := snap.handle.(type) {
	case ompHandle:
		k, ok := snap.kind.(oauthLoopbackKind)
		if !ok {
			return wrongFlowKind()
		}
		query, aerr := parseCallbackQuery(raw, k.state)
		if aerr != nil {
			return aerr
		}
		return b.forwardLoopback(ctx, k, query)
	case agyHandle:
		k, ok := snap.kind.(manualCodeKind)
		if !ok {
			return wrongFlowKind()
		}
		query, aerr := parseCallbackQuery(raw, k.state)
		if aerr != nil {
			return aerr
		}
		reply, aerr := agyReplyFromQuery(query)
		if aerr != nil {
			return aerr
		}
		return b.applyAgyReply(ctx, f, h.login, reply)
	}
	return wrongFlowKind()
}

func (b *Bridge) submitInput(ctx context.Context, f *flow, value string) *apiError {
	snap := b.flows.snapshot(f)
	if snap.state != flowPending || snap.handle == nil {
		return newAPIError(http.StatusConflict, "flow_not_pending", "the flow is not waiting for input")
	}
	switch h := snap.handle.(type) {
	case ompHandle:
		if snap.pendingInput == "" {
			return newAPIError(http.StatusConflict, "no_pending_input", "the login is not waiting for input")
		}
		switch k := snap.kind.(type) {
		case manualCodeKind:
			if aerr := requirePaste(value, k.state); aerr != nil {
				return aerr
			}
		case oauthLoopbackKind:
			if aerr := requirePaste(value, k.state); aerr != nil {
				return aerr
			}
		case deviceCodeKind:
			if aerr := requirePaste(value, ""); aerr != nil {
				return aerr
			}
		case riskAckKind:
		case nil:
			return wrongFlowKind()
		}
		id, ok := b.flows.claimInput(f)
		if !ok {
			return newAPIError(http.StatusConflict, "no_pending_input", "the login is not waiting for input")
		}
		if err := h.login.Answer(id, value); err != nil {
			b.flows.restoreInput(f, id)
			return newAPIError(http.StatusConflict, "conflict", capMessage(redactSecret(err.Error(), value), 512))
		}
		return nil
	case agyHandle:
		k, ok := snap.kind.(manualCodeKind)
		if !ok {
			return wrongFlowKind()
		}
		reply, aerr := agyReplyFromInput(value, k.state)
		if aerr != nil {
			return aerr
		}
		return b.applyAgyReply(ctx, f, h.login, reply)
	}
	return wrongFlowKind()
}

func requirePaste(value, capturedState string) *apiError {
	if strings.TrimSpace(value) == "" {
		return badRequest("value is required")
	}
	if !pasteStateOK(value, capturedState) {
		return errStateMismatch()
	}
	return nil
}

func wrongFlowKind() *apiError {
	return newAPIError(http.StatusConflict, "wrong_flow_kind", "the flow does not accept this request")
}
