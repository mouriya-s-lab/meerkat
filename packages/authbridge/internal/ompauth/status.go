package ompauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type wireProvider struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Available     bool   `json:"available"`
	Authenticated bool   `json:"authenticated"`
}

type wireAccount struct {
	CredentialID int64  `json:"credentialId"`
	Provider     string `json:"provider"`
	Label        string `json:"label"`
	Detail       string `json:"detail"`
	Type         string `json:"type"`
	Active       bool   `json:"active"`
}

func listProviders() request {
	return request{typ: "get_login_providers", build: func(h header) any { return listProvidersCommand{h} }}
}

func listModels() request {
	return request{typ: "get_available_models", build: func(h header) any { return listModelsCommand{h} }}
}

func listAccounts(providerID string) request {
	return request{typ: "get_logout_accounts", build: func(h header) any { return providerCommand{h, providerID} }}
}

func decodeAccounts(raw json.RawMessage, queried string) ([]wireAccount, error) {
	var stored struct {
		Accounts []wireAccount `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("ompauth: decode accounts of %s: %w", queried, err)
	}
	return stored.Accounts, nil
}

func Status(ctx context.Context, cfg Config) ([]Provider, []Account, error) {
	p, err := openRPC(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	defer p.finish(ctx)

	first, err := p.callAll(ctx, []request{listProviders(), listModels()})
	if err != nil {
		return nil, nil, err
	}
	var listed struct {
		Providers []wireProvider `json:"providers"`
	}
	if err := json.Unmarshal(first[0], &listed); err != nil {
		return nil, nil, fmt.Errorf("ompauth: decode login providers: %w", err)
	}
	var models struct {
		Models []struct {
			Provider string `json:"provider"`
		} `json:"models"`
	}
	if err := json.Unmarshal(first[1], &models); err != nil {
		return nil, nil, fmt.Errorf("ompauth: decode available models: %w", err)
	}

	providers := make([]Provider, 0, len(listed.Providers))
	var candidates []string
	seen := make(map[string]struct{})
	consider := func(id string) {
		if id == "" {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		candidates = append(candidates, id)
	}
	for _, wp := range listed.Providers {
		providers = append(providers, Provider{ID: wp.ID, Name: wp.Name, Available: wp.Available, Authenticated: wp.Authenticated})
		consider(wp.ID)
	}
	for _, m := range models.Models {
		consider(m.Provider)
	}

	sweep := make([]request, len(candidates))
	for i, id := range candidates {
		sweep[i] = listAccounts(id)
	}
	answers, err := p.callAll(ctx, sweep)
	if err != nil {
		return nil, nil, err
	}

	type key struct {
		provider string
		id       int64
	}
	found := make(map[key]struct{})
	accounts := make([]Account, 0)
	for i, raw := range answers {
		stored, err := decodeAccounts(raw, candidates[i])
		if err != nil {
			return nil, nil, err
		}
		for _, wa := range stored {
			k := key{provider: wa.Provider, id: wa.CredentialID}
			if _, dup := found[k]; dup {
				continue
			}
			found[k] = struct{}{}
			accounts = append(accounts, Account{
				CredentialID: wa.CredentialID,
				Provider:     wa.Provider,
				Label:        wa.Label,
				Detail:       wa.Detail,
				Type:         wa.Type,
				Active:       wa.Active,
			})
		}
	}
	slices.SortFunc(accounts, func(a, b Account) int {
		if c := strings.Compare(a.Provider, b.Provider); c != 0 {
			return c
		}
		switch {
		case a.CredentialID < b.CredentialID:
			return -1
		case a.CredentialID > b.CredentialID:
			return 1
		}
		return 0
	})
	return providers, accounts, nil
}

func Logout(ctx context.Context, cfg Config, providerID string, credentialID int64) error {
	if providerID == "" {
		return errors.New("ompauth: provider id is required")
	}
	p, err := openRPC(ctx, cfg)
	if err != nil {
		return err
	}
	defer p.finish(ctx)
	_, err = p.call(ctx, "logout", func(h header) any { return logoutCommand{h, providerID, credentialID} })
	return err
}

func storedUnder(ctx context.Context, cfg Config, providerID string) (bool, error) {
	p, err := openRPC(ctx, cfg)
	if err != nil {
		return false, err
	}
	defer p.finish(ctx)
	query := listAccounts(providerID)
	raw, err := p.call(ctx, query.typ, query.build)
	if err != nil {
		return false, err
	}
	accounts, err := decodeAccounts(raw, providerID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(accounts, func(a wireAccount) bool { return a.Provider == providerID }), nil
}
