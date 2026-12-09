package authbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	maxBodyBytes       = 64 << 10
	maxIdentifierBytes = 256
	maxErrorMessage    = 512
	statusClientClosed = 499
)

type apiError struct {
	status  int
	code    string
	message string
}

func newAPIError(status int, code, message string) *apiError {
	return &apiError{status: status, code: code, message: message}
}

func badRequest(message string) *apiError {
	return newAPIError(http.StatusBadRequest, "invalid_request", message)
}

func errShuttingDown() *apiError {
	return newAPIError(http.StatusServiceUnavailable, "shutting_down", "authbridge is shutting down")
}

func internalError(err error) *apiError {
	slog.Error("authbridge internal error", "error", err)
	return newAPIError(http.StatusInternalServerError, "internal", "internal error")
}

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.Error("authbridge encode response", "error", err)
		status = http.StatusInternalServerError
		body = []byte(`{"error":"internal","message":"internal error"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

func writeError(w http.ResponseWriter, e *apiError) {
	writeJSON(w, e.status, errorBody{Error: e.code, Message: e.message})
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any, optional bool) *apiError {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.Is(err, io.EOF) && optional:
			return nil
		case errors.As(err, &tooLarge):
			return badRequest("request body is too large")
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return badRequest("request body must be a JSON object")
		}
		return badRequest("request body is not valid JSON for this route")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return badRequest("request body is too large")
		}
		return badRequest("request body must hold a single JSON value")
	}
	return nil
}

func validIdentifier(s string) bool {
	return s != "" && len(s) <= maxIdentifierBytes && utf8.ValidString(s) && !hasControl(s)
}

func redactSecret(message, secret string) string {
	if secret == "" {
		return message
	}
	encoded, err := json.Marshal(secret)
	variants := []string{secret, strings.TrimSpace(secret)}
	if err == nil && len(encoded) > 2 {
		variants = append(variants, string(encoded[1:len(encoded)-1]))
	}
	for _, v := range variants {
		if v != "" {
			message = strings.ReplaceAll(message, v, "[redacted]")
		}
	}
	return message
}

type statusJSON struct {
	StoreID string     `json:"storeId"`
	OMP     *ompStatus `json:"omp"`
	Agy     *agyStatus `json:"agy"`
	Flows   []flowJSON `json:"flows"`
}

type startFlowRequest struct {
	Runtime  string `json:"runtime"`
	Provider string `json:"provider"`
}

type callbackRequest struct {
	CallbackURL string `json:"callbackUrl"`
}

type inputRequest struct {
	Value string `json:"value"`
}

type apiKeyRequest struct {
	Provider string `json:"provider"`
	APIKey   string `json:"apiKey"`
}

type ompLogoutRequest struct {
	Provider     string `json:"provider"`
	CredentialID *int64 `json:"credentialId"`
}

func (b *Bridge) Register(mux *http.ServeMux) {
	mutating := func(h http.HandlerFunc) http.Handler {
		return RequireOperator(b.operatorToken, h)
	}
	mux.HandleFunc("GET /v1/auth/status", b.handleStatus)
	mux.Handle("POST /v1/auth/flows", mutating(b.handleStartFlow))
	mux.HandleFunc("GET /v1/auth/flows/{id}", b.handleGetFlow)
	mux.Handle("POST /v1/auth/flows/{id}/callback", mutating(b.handleCallback))
	mux.Handle("POST /v1/auth/flows/{id}/input", mutating(b.handleInput))
	mux.Handle("DELETE /v1/auth/flows/{id}", mutating(b.handleCancel))
	mux.Handle("POST /v1/auth/omp/api-key", mutating(b.handleAPIKey))
	mux.Handle("POST /v1/auth/omp/logout", mutating(b.handleOMPLogout))
	mux.Handle("POST /v1/auth/agy/logout", mutating(b.handleAgyLogout))
}

func runtimeDisabled(rt Runtime) *apiError {
	return newAPIError(http.StatusNotFound, "runtime_disabled", string(rt)+" is not enabled on this server")
}

func (b *Bridge) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := b.opContext(r.Context())
	defer cancel()
	out := statusJSON{StoreID: b.storeID}
	if b.omp != nil {
		st, err := b.omp.Status(ctx)
		if err != nil {
			writeError(w, newAPIError(http.StatusBadGateway, "runtime_error", "omp: "+capMessage(err.Error(), maxErrorMessage)))
			return
		}
		out.OMP = &ompStatus{Providers: nonNil(st.Providers), Accounts: nonNil(st.Accounts)}
	}
	if b.agy != nil {
		st, err := b.agy.Status()
		if err != nil {
			writeError(w, newAPIError(http.StatusBadGateway, "runtime_error", "agy: "+capMessage(err.Error(), maxErrorMessage)))
			return
		}
		out.Agy = &st
	}
	out.Flows = b.flows.active()
	writeJSON(w, http.StatusOK, out)
}

func nonNil[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func (b *Bridge) handleStartFlow(w http.ResponseWriter, r *http.Request) {
	var req startFlowRequest
	if aerr := decodeBody(w, r, &req, false); aerr != nil {
		writeError(w, aerr)
		return
	}
	rt, ok := parseRuntime(req.Runtime)
	if !ok {
		writeError(w, badRequest("runtime must be \"omp\" or \"agy\""))
		return
	}
	if !b.enabled(rt) {
		writeError(w, runtimeDisabled(rt))
		return
	}
	provider := req.Provider
	switch rt {
	case RuntimeOMP:
		if !validIdentifier(provider) {
			writeError(w, badRequest("provider is required"))
			return
		}
	case RuntimeAgy:
		if provider == "" {
			provider = agyProvider
		}
		if provider != agyProvider {
			writeError(w, badRequest("agy only supports the \""+agyProvider+"\" provider"))
			return
		}
	}
	f, aerr := b.startFlow(r.Context(), rt, provider)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	writeJSON(w, http.StatusCreated, f)
}

func (b *Bridge) lookupFlow(r *http.Request) (*flow, *apiError) {
	f, ok := b.flows.get(r.PathValue("id"))
	if !ok {
		return nil, newAPIError(http.StatusNotFound, "unknown_flow", "no such flow")
	}
	return f, nil
}

func (b *Bridge) handleGetFlow(w http.ResponseWriter, r *http.Request) {
	f, aerr := b.lookupFlow(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, b.flows.view(f))
}

func (b *Bridge) handleCallback(w http.ResponseWriter, r *http.Request) {
	f, aerr := b.lookupFlow(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var req callbackRequest
	if aerr := decodeBody(w, r, &req, false); aerr != nil {
		writeError(w, aerr)
		return
	}
	if aerr := b.submitCallback(r.Context(), f, req.CallbackURL); aerr != nil {
		writeError(w, aerr)
		return
	}
	writeJSON(w, http.StatusAccepted, b.flows.view(f))
}

func (b *Bridge) handleInput(w http.ResponseWriter, r *http.Request) {
	f, aerr := b.lookupFlow(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var req inputRequest
	if aerr := decodeBody(w, r, &req, false); aerr != nil {
		writeError(w, aerr)
		return
	}
	if aerr := b.submitInput(r.Context(), f, req.Value); aerr != nil {
		writeError(w, aerr)
		return
	}
	writeJSON(w, http.StatusAccepted, b.flows.view(f))
}

func (b *Bridge) handleCancel(w http.ResponseWriter, r *http.Request) {
	f, aerr := b.lookupFlow(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	b.cancelFlow(r.Context(), f)
	writeJSON(w, http.StatusOK, b.flows.view(f))
}

func (b *Bridge) handleAPIKey(w http.ResponseWriter, r *http.Request) {
	if b.omp == nil {
		writeError(w, runtimeDisabled(RuntimeOMP))
		return
	}
	var req apiKeyRequest
	if aerr := decodeBody(w, r, &req, false); aerr != nil {
		writeError(w, aerr)
		return
	}
	if !validIdentifier(req.Provider) {
		writeError(w, badRequest("provider is required"))
		return
	}
	if req.APIKey == "" {
		writeError(w, badRequest("apiKey is required"))
		return
	}
	ctx, cancel := b.opContext(r.Context())
	defer cancel()
	release, err := b.lock.acquire(ctx)
	if err != nil {
		writeError(w, lockError(err))
		return
	}
	defer release()
	if err := b.omp.ImportAPIKey(ctx, req.Provider, req.APIKey); err != nil {
		if errors.Is(err, errProviderNotStored) {
			slog.Warn("authbridge api key import stored nothing usable", "provider", req.Provider)
			writeError(w, newAPIError(http.StatusUnprocessableEntity, "provider_not_stored",
				fmt.Sprintf("omp stored no usable credential under %q: it is an alias or unknown provider id; an unusable row may remain in agent.db", req.Provider)))
			return
		}
		message := capMessage(redactSecret(err.Error(), req.APIKey), maxErrorMessage)
		slog.Warn("authbridge api key import failed", "provider", req.Provider, "error", message)
		writeError(w, newAPIError(http.StatusBadGateway, "import_failed", "omp could not import the api key: "+message))
		return
	}
	slog.Info("authbridge api key imported", "provider", req.Provider)
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bridge) logout(ctx context.Context, rt Runtime, run func() error) *apiError {
	if b.hasActiveSessions(rt) {
		return newAPIError(http.StatusConflict, "conflict", "live "+string(rt)+" sessions are using the credentials")
	}
	done, aerr := b.flows.beginMutation(rt)
	if aerr != nil {
		return aerr
	}
	defer done()
	release, err := b.lock.acquire(ctx)
	if err != nil {
		return lockError(err)
	}
	defer release()
	if err := run(); err != nil {
		slog.Warn("authbridge logout failed", "runtime", rt, "error", capMessage(err.Error(), maxErrorMessage))
		return newAPIError(http.StatusBadGateway, "logout_failed", string(rt)+" logout failed: "+capMessage(err.Error(), maxErrorMessage))
	}
	slog.Info("authbridge logout", "runtime", rt)
	return nil
}

func (b *Bridge) handleOMPLogout(w http.ResponseWriter, r *http.Request) {
	if b.omp == nil {
		writeError(w, runtimeDisabled(RuntimeOMP))
		return
	}
	var req ompLogoutRequest
	if aerr := decodeBody(w, r, &req, false); aerr != nil {
		writeError(w, aerr)
		return
	}
	if !validIdentifier(req.Provider) || req.CredentialID == nil || *req.CredentialID < 0 {
		writeError(w, badRequest("provider and a non-negative integer credentialId are required"))
		return
	}
	credentialID := *req.CredentialID
	ctx, cancel := b.opContext(r.Context())
	defer cancel()
	aerr := b.logout(ctx, RuntimeOMP, func() error {
		return b.omp.Logout(ctx, req.Provider, credentialID)
	})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bridge) handleAgyLogout(w http.ResponseWriter, r *http.Request) {
	if b.agy == nil {
		writeError(w, runtimeDisabled(RuntimeAgy))
		return
	}
	var req struct{}
	if aerr := decodeBody(w, r, &req, true); aerr != nil {
		writeError(w, aerr)
		return
	}
	ctx, cancel := b.opContext(r.Context())
	defer cancel()
	aerr := b.logout(ctx, RuntimeAgy, func() error {
		err := b.agy.Logout()
		b.onAgyLogout()
		return err
	})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
