package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/packages/agentrpc"
	"github.com/mouriya-s-lab/meerkat/packages/authbridge"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/api"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/checkout"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/config"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/github"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/lookups"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/mcptools"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/prewarms"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/questions"
	"github.com/mouriya-s-lab/meerkat/services/qa/internal/sessions"
)

const (
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 30 * time.Second
)

func main() {
	root := flag.String("config-root", "", "directory holding qa/ and shared/ (required)")
	flag.Parse()
	if *root == "" {
		fmt.Fprintln(os.Stderr, "meerkat-qa: --config-root is required")
		os.Exit(2)
	}
	if err := run(*root); err != nil {
		fmt.Fprintln(os.Stderr, "meerkat-qa:", err)
		os.Exit(1)
	}
}

func run(root string) error {
	token := os.Getenv("GH_TOKEN")
	if token == "" {
		return errors.New("GH_TOKEN is empty; export it (for a local run: export GH_TOKEN=$(gh auth token))")
	}
	cfg, err := config.Load(root)
	if err != nil {
		return err
	}
	gh, err := github.New(token)
	if err != nil {
		return err
	}
	runners := sessions.Runners{OMP: sessions.OMPRunner(cfg.Runtime.OMP)}
	if a := cfg.Runtime.Agy; a != nil {
		agy, err := acprpc.NewRunner(acprpc.Config{Bin: a.Bin, DataDir: a.DataDir, ReadyTimeout: a.ReadyTimeout(), ExitGrace: a.ExitGrace(), AllowSummaryFallback: a.AllowSummaryFallback})
		if err != nil {
			return err
		}
		defer agy.Close()
		runners.Agy = agy
		runners.Tools = func(s mcptools.Session) agentrpc.Toolset {
			return mcptools.New(s, mcptools.Deps{GitHub: gh})
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startedAt := time.Now().UTC()
	s, err := newServices(ctx, cfg, gh, runners)
	if err != nil {
		return err
	}
	auth := authbridge.Config{
		AuthDir: resolveAuthDir(cfg.Runtime.OMP.ProfileDir),
		OMP:     &authbridge.OMPConfig{Bin: cfg.Runtime.OMP.Bin, Profile: cfg.Runtime.OMP.Profile},
		HasActiveSessions: func(rt authbridge.Runtime) bool {
			return s.reg.Running(func(model string) bool { return acprpc.IsAgyModel(model) == (rt == authbridge.RuntimeAgy) })
		},
		OperatorToken: os.Getenv("MEERKAT_AUTH_TOKEN"),
	}
	if a := cfg.Runtime.Agy; a != nil {
		auth.Agy = &authbridge.AgyConfig{Bin: a.Bin, DataDir: a.DataDir}
	}
	bridge, err := authbridge.New(auth)
	if err != nil {
		return err
	}
	defer bridge.Close()
	srv := &http.Server{
		Handler:           api.New(cfg, s.reg, s.prewarms, s.lookups, s.questions, startedAt, api.Auth{Bridge: bridge, OperatorToken: auth.OperatorToken}).Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	ln, err := net.Listen("tcp", cfg.Runtime.Listen)
	if err != nil {
		return err
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	slog.Info("listening", "addr", ln.Addr().String())

	err = s.start(ctx)
	if err == nil {
		select {
		case err = <-served:
		case <-ctx.Done():
			slog.Info("shutting down")
		}
	}
	return errors.Join(err, shutdown(stop, srv, s))
}

func resolveAuthDir(fallback string) string {
	if dir := strings.TrimSpace(os.Getenv("MEERKAT_AUTH_DIR")); dir != "" {
		return dir
	}
	return fallback
}

type services struct {
	reg       *sessions.Registry
	prewarms  *prewarms.Manager
	lookups   *lookups.Runner
	questions *questions.Runner
}

func newServices(ctx context.Context, cfg *config.Config, gh questions.GitHub, runners sessions.Runners) (*services, error) {
	reg := sessions.NewRegistry(cfg.LaunchLink, runners)
	pm := prewarms.New(ctx, cfg, reg, checkout.New(cfg.Runtime.CheckoutsDir))
	qr, err := questions.New(ctx, cfg, reg, pm, gh)
	if err != nil {
		return nil, err
	}
	pm.OnReady(func(p config.Prewarm) { qr.RecoverRepo(ctx, p.Repo) })
	return &services{reg: reg, prewarms: pm, lookups: lookups.New(cfg, reg, pm), questions: qr}, nil
}

func (s *services) start(ctx context.Context) error {
	if err := s.prewarms.WarmMissing(); err != nil {
		return err
	}
	go s.questions.Recover(ctx)
	return nil
}

func (s *services) wait() {
	s.prewarms.Wait()
	s.questions.Wait()
}

func shutdown(stop context.CancelFunc, srv *http.Server, s *services) error {
	stop()
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err := srv.Shutdown(sctx)
	done := make(chan struct{})
	go func() {
		s.wait()
		close(done)
	}()
	select {
	case <-done:
		return err
	case <-sctx.Done():
		return errors.Join(err, fmt.Errorf("sessions still running %s after shutdown began", shutdownTimeout))
	}
}
