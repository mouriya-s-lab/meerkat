package agyauth

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func unsignedJWT(claims string) string {
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + enc.EncodeToString([]byte(claims)) + "."
}

func writeAppFile(t *testing.T, dataDir, rel, content string) {
	t.Helper()
	p := filepath.Join(dataDir, "antigravity-cli", rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadStatus(t *testing.T) {
	jwt := unsignedJWT(`{"iss":"x","email":"jwt@example.com","email_verified":true}`)
	noEmailJWT := unsignedJWT(`{"iss":"x"}`)
	cases := []struct {
		name  string
		files map[string]string
		want  Status
	}{
		{name: "no files", want: Status{}},
		{
			name:  "id_token_email",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"access_token":"ya29.a","refresh_token":"1//r"},"auth_method":"consumer","id_token_email":"me@example.com"}`},
			want:  Status{LoggedIn: true, Email: "me@example.com"},
		},
		{
			name:  "logged in without any email",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"refresh_token":"1//r"}}`},
			want:  Status{LoggedIn: true},
		},
		{
			name:  "id_token_email wins over a JWT",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"refresh_token":"1//r"},"id_token_email":"me@example.com","id_token":"` + jwt + `"}`},
			want:  Status{LoggedIn: true, Email: "me@example.com"},
		},
		{
			name:  "top-level id_token JWT email claim",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"refresh_token":"1//r"},"id_token":"` + jwt + `"}`},
			want:  Status{LoggedIn: true, Email: "jwt@example.com"},
		},
		{
			name:  "nested id_token JWT email claim",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"refresh_token":"1//r","id_token":"` + jwt + `"}}`},
			want:  Status{LoggedIn: true, Email: "jwt@example.com"},
		},
		{
			name:  "JWT without email claim",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"refresh_token":"1//r"},"id_token":"` + noEmailJWT + `"}`},
			want:  Status{LoggedIn: true},
		},
		{
			name:  "undecodable id_token is ignored",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"refresh_token":"1//r"},"id_token":"not-a-jwt"}`},
			want:  Status{LoggedIn: true},
		},
		{
			name:  "access token only is not logged in",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"access_token":"ya29.a"},"id_token_email":"me@example.com"}`},
			want:  Status{},
		},
		{
			name:  "empty refresh token is not logged in",
			files: map[string]string{"antigravity-oauth-token": `{"token":{"refresh_token":""},"id_token_email":"me@example.com"}`},
			want:  Status{},
		},
		{
			name:  "acp_token.json with refresh token and JWT",
			files: map[string]string{"acp_token.json": `{"token":{"refresh_token":"1//r"},"id_token":"` + jwt + `"}`},
			want:  Status{LoggedIn: true, Email: "jwt@example.com"},
		},
		{
			name:  "acp_token.json with access token only",
			files: map[string]string{"acp_token.json": `{"access_token":"ya29.a","id_token_email":"acp@example.com"}`},
			want:  Status{LoggedIn: true, Email: "acp@example.com"},
		},
		{
			name:  "acp_token.json without tokens",
			files: map[string]string{"acp_token.json": `{"id_token_email":"acp@example.com"}`},
			want:  Status{},
		},
		{
			name: "main token email preferred over acp_token.json",
			files: map[string]string{
				"antigravity-oauth-token": `{"token":{"refresh_token":"1//r"},"id_token_email":"main@example.com"}`,
				"acp_token.json":          `{"token":{"access_token":"ya29.a"},"id_token_email":"acp@example.com"}`,
			},
			want: Status{LoggedIn: true, Email: "main@example.com"},
		},
		{
			name: "acp_token.json supplies the email when the main file has none",
			files: map[string]string{
				"antigravity-oauth-token": `{"token":{"refresh_token":"1//r"}}`,
				"acp_token.json":          `{"token":{"access_token":"ya29.a"},"id_token_email":"acp@example.com"}`,
			},
			want: Status{LoggedIn: true, Email: "acp@example.com"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, content := range tc.files {
				writeAppFile(t, dir, rel, content)
			}
			got, err := ReadStatus(dir)
			if err != nil {
				t.Fatalf("ReadStatus: %v", err)
			}
			if got != tc.want {
				t.Fatalf("status = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestReadStatusMissingDataDirIsNotAnError(t *testing.T) {
	got, err := ReadStatus(filepath.Join(t.TempDir(), "absent"))
	if err != nil || got != (Status{}) {
		t.Fatalf("ReadStatus = %+v, %v; want Status{}, nil", got, err)
	}
}

func TestReadStatusRejectsEmptyDataDir(t *testing.T) {
	if _, err := ReadStatus(""); err == nil {
		t.Fatal("ReadStatus accepted an empty data dir")
	}
}

func TestReadStatusGarbledFilesErrorWithoutLeakingValues(t *testing.T) {
	const secret = "SUPER-SECRET-VALUE"
	cases := []struct{ name, file, content string }{
		{"truncated token", "antigravity-oauth-token", `{"token":{"refresh_token":"` + secret},
		{"empty token file", "antigravity-oauth-token", ``},
		{"wrong type", "antigravity-oauth-token", `{"token":{"refresh_token":12345},"id_token_email":"` + secret + `"}`},
		{"not an object", "antigravity-oauth-token", `["` + secret + `"]`},
		{"trailing data", "antigravity-oauth-token", `{"token":{"refresh_token":"` + secret + `"}} junk`},
		{"garbled acp token", "acp_token.json", `{"access_token":"` + secret + `",`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeAppFile(t, dir, tc.file, tc.content)
			got, err := ReadStatus(dir)
			if err == nil {
				t.Fatalf("ReadStatus = %+v, nil; want an error", got)
			}
			if got != (Status{}) {
				t.Fatalf("status on error = %+v, want zero", got)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaks file content: %q", err)
			}
		})
	}
}

func TestReadStatusNeverExposesTokenValues(t *testing.T) {
	dir := t.TempDir()
	writeAppFile(t, dir, "antigravity-oauth-token", `{"token":{"access_token":"`+fakeAccess+`","refresh_token":"`+fakeRefresh+`"},"id_token_email":"`+fakeEmail+`"}`)
	got, err := ReadStatus(dir)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	dump := fmt.Sprintf("%+v %#v", got, got)
	if strings.Contains(dump, fakeAccess) || strings.Contains(dump, fakeRefresh) {
		t.Fatalf("Status exposes a token value: %s", dump)
	}
}
