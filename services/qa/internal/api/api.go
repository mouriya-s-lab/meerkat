package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/authbridge"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/lookups"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/questions"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

type Server struct {
	cfg       *config.Config
	reg       *sessions.Registry
	prewarms  *prewarms.Manager
	lookups   *lookups.Runner
	questions *questions.Runner
	startedAt time.Time
	auth      Auth
}

type Auth struct {
	Bridge        *authbridge.Bridge
	OperatorToken string
}

func New(cfg *config.Config, reg *sessions.Registry, p *prewarms.Manager, l *lookups.Runner, q *questions.Runner, startedAt time.Time, auth Auth) *Server {
	return &Server{cfg: cfg, reg: reg, prewarms: p, lookups: l, questions: q, startedAt: startedAt, auth: auth}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("GET /v1/prewarms", s.listPrewarms)
	mux.Handle("POST /v1/prewarms/{id}/rewarm", authbridge.RequireOperator(s.auth.OperatorToken, http.HandlerFunc(s.rewarm)))
	mux.HandleFunc("POST /v1/lookups", s.lookup)
	mux.HandleFunc("POST /v1/questions", s.submitQuestion)
	mux.HandleFunc("GET /v1/sessions", s.listSessions)
	mux.HandleFunc("GET /v1/sessions/{id}/log", s.sessionLog)
	mux.HandleFunc("GET /v1/config", s.showConfig)
	mux.HandleFunc("POST /v1/config/check", s.checkConfig)
	if s.auth.Bridge != nil {
		s.auth.Bridge.Register(mux)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	version := "dev"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		version = bi.Main.Version
	}
	writeJSON(w, http.StatusOK, map[string]any{"component": "qa", "version": version, "startedAt": s.startedAt})
}

func (s *Server) listPrewarms(w http.ResponseWriter, r *http.Request) {
	views, err := s.prewarms.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) rewarm(w http.ResponseWriter, r *http.Request) {
	switch err := s.prewarms.Rewarm(r.PathValue("id")); {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]string{"prewarm": r.PathValue("id")})
	case errors.Is(err, prewarms.ErrUnknown):
		writeError(w, http.StatusNotFound, "unknown_prewarm", "no prewarm "+r.PathValue("id"))
	case errors.Is(err, prewarms.ErrWarming):
		writeError(w, http.StatusConflict, "warming", "prewarm "+r.PathValue("id")+" is warming")
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

const maxRequestBody = 1 << 20

func decodeRequest(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody)).Decode(v)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("body exceeds %d bytes", maxRequestBody))
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_request", "body: "+err.Error())
	default:
		return true
	}
	return false
}

func (s *Server) lookup(w http.ResponseWriter, r *http.Request) {
	var req lookups.Request
	if !decodeRequest(w, r, &req) {
		return
	}
	res, err := s.lookups.Read(r.Context(), req)
	var (
		rejected *lookups.RejectedError
		failed   *lookups.SessionFailed
	)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, res)
	case errors.As(err, &rejected):
		status, code := lookupRejection(rejected.Reason)
		writeError(w, status, code, rejected.Message)
	case errors.As(err, &failed):
		writeError(w, http.StatusBadGateway, "session_failed", failed.Reason)
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

func lookupRejection(r lookups.Rejection) (int, string) {
	switch r {
	case lookups.Invalid:
		return http.StatusBadRequest, "invalid_request"
	case lookups.NoAgent:
		return http.StatusNotFound, "no_agent"
	case lookups.PrewarmNotReady:
		return http.StatusConflict, "prewarm_not_ready"
	}
	panic(fmt.Sprintf("unhandled lookup rejection %d", r))
}

func (s *Server) submitQuestion(w http.ResponseWriter, r *http.Request) {
	var req questions.Request
	if !decodeRequest(w, r, &req) {
		return
	}
	out, err := s.questions.Submit(r.Context(), req)
	var rejected *questions.RejectedError
	switch {
	case errors.As(err, &rejected):
		status, code := questionRejection(rejected.Reason)
		writeError(w, status, code, rejected.Message)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	body := map[string]string{"question": strconv.FormatInt(req.Comment, 10)}
	switch out {
	case questions.Started:
		writeJSON(w, http.StatusAccepted, body)
	case questions.Exists:
		writeJSON(w, http.StatusOK, body)
	default:
		panic(fmt.Sprintf("unhandled question outcome %d", out))
	}
}

func questionRejection(r questions.Rejection) (int, string) {
	switch r {
	case questions.Invalid:
		return http.StatusBadRequest, "invalid_request"
	case questions.UnknownRepo:
		return http.StatusNotFound, "unknown_repo"
	case questions.PrewarmNotReady:
		return http.StatusConflict, "prewarm_not_ready"
	}
	panic(fmt.Sprintf("unhandled question rejection %d", r))
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if q := r.URL.Query().Get("limit"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit must be a positive integer")
			return
		}
		limit = n
	}
	completions := map[sessions.Kind][]string{
		sessions.KindPrewarm:  s.cfg.Goals.Prewarm.CompletionTools,
		sessions.KindLookup:   s.cfg.Goals.Lookup.CompletionTools,
		sessions.KindQuestion: s.cfg.Goals.Question.CompletionTools,
	}
	list, err := s.reg.List(s.cfg.Runtime.SessionsDir, completions, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) sessionLog(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	path, ok, err := sessions.FindFile(s.cfg.Runtime.SessionsDir, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "unknown_session", "no session "+id)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	if _, err := io.Copy(w, f); err != nil {
		slog.Warn("session log copy failed", "session", id, "err", err)
	}
}

type configCheckBody struct {
	Files map[string]string `json:"files"`
}

type configCheckResult struct {
	OK     bool               `json:"ok"`
	Errors []config.Violation `json:"errors,omitempty"`
}

const maxConfigCheckBody = 8 << 20

func (s *Server) showConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.Manifest)
}

func (s *Server) checkConfig(w http.ResponseWriter, r *http.Request) {
	var body configCheckBody
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "body: "+err.Error())
		return
	}
	if body.Files == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", `body: "files" is required`)
		return
	}
	errs := config.Check(s.cfg.Root, body.Files)
	if len(errs) == 0 {
		writeJSON(w, http.StatusOK, configCheckResult{OK: true})
		return
	}
	writeJSON(w, http.StatusOK, configCheckResult{Errors: errs})
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigCheckBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after the JSON object")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response failed", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message})
}
