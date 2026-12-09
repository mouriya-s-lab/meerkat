package authbridge

import (
	"context"

	"github.com/mouriya-s-lab/meerkat/packages/authbridge/internal/agyauth"
)

type agyAdapter struct{ cfg agyauth.Config }

func newAgyDriver(cfg AgyConfig) (agyDriver, error) {
	return agyAdapter{cfg: agyauth.Config{Bin: cfg.Bin, DataDir: cfg.DataDir}}, nil
}

func (a agyAdapter) Status() (agyStatus, error) {
	status, err := agyauth.ReadStatus(a.cfg.DataDir)
	if err != nil {
		return agyStatus{}, err
	}
	return agyStatus{LoggedIn: status.LoggedIn, Email: status.Email}, nil
}

func (a agyAdapter) Start(ctx context.Context) (agyLogin, error) {
	login, err := agyauth.Start(ctx, a.cfg)
	if err != nil {
		return nil, err
	}
	return login, nil
}

func (a agyAdapter) Logout() error {
	return agyauth.Logout(a.cfg.DataDir)
}
