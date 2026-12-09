package authbridge

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

type Runtime string

const (
	RuntimeOMP Runtime = "omp"
	RuntimeAgy Runtime = "agy"
)

type OMPConfig struct{ Bin, AgentDir string }

type AgyConfig struct{ Bin, DataDir string }

type Config struct {
	AuthDir           string
	OMP               *OMPConfig
	Agy               *AgyConfig
	HasActiveSessions func(Runtime) bool
	OnAgyLogout       func()
	OperatorToken     string
}

type timing struct {
	lockDeadline    time.Duration
	lockPoll        time.Duration
	flowTTL         time.Duration
	retention       time.Duration
	firstPrompt     time.Duration
	callbackTimeout time.Duration
	opTimeout       time.Duration
}

var (
	lockDeadline       = 5 * time.Second
	lockPoll           = 50 * time.Millisecond
	flowTTL            = 10 * time.Minute
	terminalRetention  = 10 * time.Minute
	firstPromptTimeout = 30 * time.Second
	callbackTimeout    = 15 * time.Second
	opTimeout          = 60 * time.Second
)

func defaultTiming() timing {
	return timing{
		lockDeadline:    lockDeadline,
		lockPoll:        lockPoll,
		flowTTL:         flowTTL,
		retention:       terminalRetention,
		firstPrompt:     firstPromptTimeout,
		callbackTimeout: callbackTimeout,
		opTimeout:       opTimeout,
	}
}

type Bridge struct {
	operatorToken     string
	hasActiveSessions func(Runtime) bool
	onAgyLogout       func()
	omp               ompDriver
	agy               agyDriver
	storeID           string
	lock              *storeLock
	flows             *flowManager
	timing            timing
	client            *http.Client
	ctx               context.Context
	cancel            context.CancelFunc
	closeOnce         sync.Once
}

func New(cfg Config) (*Bridge, error) {
	cfg, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	var omp ompDriver
	if cfg.OMP != nil {
		omp, err = newOMPDriver(*cfg.OMP)
		if err != nil {
			return nil, fmt.Errorf("authbridge: omp driver: %w", err)
		}
	}
	var agy agyDriver
	if cfg.Agy != nil {
		agy, err = newAgyDriver(*cfg.Agy)
		if err != nil {
			return nil, fmt.Errorf("authbridge: agy driver: %w", err)
		}
	}
	return newBridge(cfg, omp, agy)
}

func normalizeConfig(cfg Config) (Config, error) {
	if cfg.AuthDir == "" {
		return Config{}, errors.New("authbridge: AuthDir is required")
	}
	if cfg.OMP != nil {
		omp := *cfg.OMP
		if omp.AgentDir == "" {
			return Config{}, errors.New("authbridge: OMP.AgentDir is required")
		}
		if omp.Bin == "" {
			omp.Bin = "omp"
		}
		cfg.OMP = &omp
	}
	if cfg.Agy != nil {
		agy := *cfg.Agy
		if agy.DataDir == "" {
			return Config{}, errors.New("authbridge: Agy.DataDir is required")
		}
		if agy.Bin == "" {
			agy.Bin = "agy"
		}
		cfg.Agy = &agy
	}
	return cfg, nil
}

func newBridge(cfg Config, omp ompDriver, agy agyDriver) (*Bridge, error) {
	if cfg.AuthDir == "" {
		return nil, errors.New("authbridge: AuthDir is required")
	}
	t := defaultTiming()
	lock, err := openStoreLock(cfg.AuthDir, t.lockDeadline, t.lockPoll)
	if err != nil {
		return nil, err
	}
	storeID, err := ensureStoreID(cfg.AuthDir, lock)
	if err != nil {
		lock.close()
		return nil, err
	}
	hasActive := cfg.HasActiveSessions
	if hasActive == nil {
		hasActive = func(Runtime) bool { return false }
	}
	onAgyLogout := cfg.OnAgyLogout
	if onAgyLogout == nil {
		onAgyLogout = func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Bridge{
		operatorToken:     cfg.OperatorToken,
		hasActiveSessions: hasActive,
		onAgyLogout:       onAgyLogout,
		omp:               omp,
		agy:               agy,
		storeID:           storeID,
		lock:              lock,
		flows:             newFlowManager(t),
		timing:            t,
		client:            newLoopbackClient(t.callbackTimeout),
		ctx:               ctx,
		cancel:            cancel,
	}, nil
}

func newLoopbackClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:             nil,
			DialContext:       dialer.DialContext,
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (b *Bridge) Close() {
	b.closeOnce.Do(func() {
		b.flows.closeAll()
		b.cancel()
		b.flows.wg.Wait()
		b.lock.close()
	})
}

func parseRuntime(s string) (Runtime, bool) {
	switch Runtime(s) {
	case RuntimeOMP:
		return RuntimeOMP, true
	case RuntimeAgy:
		return RuntimeAgy, true
	}
	return "", false
}

func (b *Bridge) enabled(rt Runtime) bool {
	switch rt {
	case RuntimeOMP:
		return b.omp != nil
	case RuntimeAgy:
		return b.agy != nil
	}
	return false
}

func (b *Bridge) opContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, b.timing.opTimeout)
	stop := context.AfterFunc(b.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}
