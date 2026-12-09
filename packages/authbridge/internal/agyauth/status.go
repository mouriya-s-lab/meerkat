package agyauth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type Status struct {
	LoggedIn bool
	Email    string
}

type tokenBody struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
}

type tokenDoc struct {
	tokenBody
	Token        *tokenBody `json:"token"`
	IDTokenEmail string     `json:"id_token_email"`
}

func (d *tokenDoc) nested() tokenBody {
	if d.Token == nil {
		return tokenBody{}
	}
	return *d.Token
}

func (d *tokenDoc) hasRefreshToken() bool {
	return d.nested().RefreshToken != ""
}

func (d *tokenDoc) hasAnyToken() bool {
	n := d.nested()
	return n.RefreshToken != "" || n.AccessToken != "" || d.RefreshToken != "" || d.AccessToken != ""
}

func (d *tokenDoc) email() string {
	if d.IDTokenEmail != "" {
		return d.IDTokenEmail
	}
	for _, jwt := range []string{d.IDToken, d.nested().IDToken} {
		if e := jwtEmail(jwt); e != "" {
			return e
		}
	}
	return ""
}

func jwtEmail(jwt string) string {
	parts := strings.Split(jwt, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Email
}

func readTokenDoc(path string) (doc tokenDoc, present bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return tokenDoc{}, false, nil
	}
	if err != nil {
		return tokenDoc{}, false, fmt.Errorf("agyauth: read %s: %w", filepath.Base(path), err)
	}
	if json.Unmarshal(data, &doc) != nil {
		return tokenDoc{}, true, fmt.Errorf("agyauth: %s is not a valid token file", filepath.Base(path))
	}
	return doc, true, nil
}

func ReadStatus(dataDir string) (Status, error) {
	if dataDir == "" {
		return Status{}, errors.New("agyauth: data dir is required")
	}
	cli, _, err := readTokenDoc(tokenPath(dataDir))
	if err != nil {
		return Status{}, err
	}
	acp, _, err := readTokenDoc(filepath.Join(dataDir, cliAppDir, acpTokenFileName))
	if err != nil {
		return Status{}, err
	}
	var st Status
	if cli.hasRefreshToken() {
		st.LoggedIn = true
		st.Email = cli.email()
	}
	if acp.hasAnyToken() {
		st.LoggedIn = true
		if st.Email == "" {
			st.Email = acp.email()
		}
	}
	return st, nil
}
