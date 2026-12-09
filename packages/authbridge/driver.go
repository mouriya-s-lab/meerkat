package authbridge

import (
	"context"
	"errors"
)

type ompAccount struct {
	CredentialID int64  `json:"credentialId"`
	Provider     string `json:"provider"`
	Label        string `json:"label,omitempty"`
	Detail       string `json:"detail,omitempty"`
	Type         string `json:"type,omitempty"`
	Active       bool   `json:"active"`
}

type ompProvider struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Available     bool   `json:"available"`
	Authenticated bool   `json:"authenticated"`
}

type ompStatus struct {
	Providers []ompProvider `json:"providers"`
	Accounts  []ompAccount  `json:"accounts"`
}

var errProviderNotStored = errors.New("omp stored no credential under the requested provider id")

type ompPrompt interface{ isOmpPrompt() }

type ompOpenURL struct {
	URL          string
	LaunchURL    string
	Instructions string
}

type ompInput struct {
	ID          string
	Title       string
	Placeholder string
}

func (ompOpenURL) isOmpPrompt() {}
func (ompInput) isOmpPrompt()   {}

type flowChild interface {
	Done() <-chan struct{}
	Err() error
	Cancel()
}

type ompLogin interface {
	flowChild
	Prompts() <-chan ompPrompt
	Answer(inputID, value string) error
}

type ompDriver interface {
	Status(ctx context.Context) (ompStatus, error)
	StartLogin(ctx context.Context, providerID string) (ompLogin, error)
	Logout(ctx context.Context, providerID string, credentialID int64) error
	ImportAPIKey(ctx context.Context, providerID, apiKey string) error
}

type agyStatus struct {
	LoggedIn bool   `json:"loggedIn"`
	Email    string `json:"email,omitempty"`
}

type agyLogin interface {
	flowChild
	AuthURL() string
	State() string
	SubmitCode(code string) error
}

type agyDriver interface {
	Status() (agyStatus, error)
	Start(ctx context.Context) (agyLogin, error)
	Logout() error
}
