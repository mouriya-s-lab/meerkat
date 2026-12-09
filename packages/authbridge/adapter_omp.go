package authbridge

import (
	"context"
	"errors"
	"sync"

	"github.com/mouriya-s-lab/meerkat/packages/authbridge/internal/ompauth"
)

type ompAdapter struct{ cfg ompauth.Config }

func newOMPDriver(cfg OMPConfig) (ompDriver, error) {
	return ompAdapter{cfg: ompauth.Config{Bin: cfg.Bin, AgentDir: cfg.AgentDir}}, nil
}

func (a ompAdapter) Status(ctx context.Context) (ompStatus, error) {
	providers, accounts, err := ompauth.Status(ctx, a.cfg)
	if err != nil {
		return ompStatus{}, err
	}
	out := ompStatus{
		Providers: make([]ompProvider, len(providers)),
		Accounts:  convertAccounts(accounts),
	}
	for i, p := range providers {
		out.Providers[i] = ompProvider{ID: p.ID, Name: p.Name, Available: p.Available, Authenticated: p.Authenticated}
	}
	return out, nil
}

func convertAccounts(in []ompauth.Account) []ompAccount {
	out := make([]ompAccount, len(in))
	for i, acc := range in {
		out[i] = ompAccount{
			CredentialID: acc.CredentialID,
			Provider:     acc.Provider,
			Label:        acc.Label,
			Detail:       acc.Detail,
			Type:         acc.Type,
			Active:       acc.Active,
		}
	}
	return out
}

func (a ompAdapter) StartLogin(ctx context.Context, providerID string) (ompLogin, error) {
	login, err := ompauth.StartLogin(ctx, a.cfg, providerID)
	if err != nil {
		return nil, err
	}
	l := &ompLoginAdapter{
		login:   login,
		prompts: make(chan ompPrompt),
		abandon: make(chan struct{}),
		done:    make(chan struct{}),
	}
	go l.forward()
	return l, nil
}

func (a ompAdapter) Logout(ctx context.Context, providerID string, credentialID int64) error {
	return ompauth.Logout(ctx, a.cfg, providerID, credentialID)
}

func (a ompAdapter) ImportAPIKey(ctx context.Context, providerID, apiKey string) error {
	err := ompauth.ImportAPIKey(ctx, a.cfg, providerID, apiKey)
	if errors.Is(err, ompauth.ErrNotStored) {
		return errProviderNotStored
	}
	return err
}

type ompLoginAdapter struct {
	login       *ompauth.Login
	prompts     chan ompPrompt
	abandon     chan struct{}
	abandonOnce sync.Once
	done        chan struct{}
}

func (l *ompLoginAdapter) Prompts() <-chan ompPrompt { return l.prompts }

func (l *ompLoginAdapter) Done() <-chan struct{} { return l.done }

func (l *ompLoginAdapter) Err() error { return l.login.Err() }

func (l *ompLoginAdapter) Answer(inputID, value string) error {
	return l.login.Answer(inputID, value)
}

func (l *ompLoginAdapter) Cancel() {
	l.abandonOnce.Do(func() { close(l.abandon) })
	l.login.Cancel()
	<-l.done
}

func (l *ompLoginAdapter) forward() {
	for p := range l.login.Prompts() {
		converted := convertPrompt(p)
		if converted == nil {
			continue
		}
		select {
		case l.prompts <- converted:
		case <-l.abandon:
		}
	}
	close(l.prompts)
	<-l.login.Done()
	close(l.done)
}

func convertPrompt(p ompauth.Prompt) ompPrompt {
	switch p := p.(type) {
	case ompauth.OpenURL:
		return ompOpenURL{URL: p.URL, LaunchURL: p.LaunchURL, Instructions: p.Instructions}
	case ompauth.Input:
		return ompInput{ID: p.ID, Title: p.Title, Placeholder: p.Placeholder}
	}
	return nil
}
