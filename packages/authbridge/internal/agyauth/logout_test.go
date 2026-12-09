package agyauth

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, root, rel string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	if err == nil {
		return true
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	t.Fatalf("lstat %s: %v", rel, err)
	return false
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestLogoutRemovesCredentialsInBothAppDirsAndWritesMarker(t *testing.T) {
	dir := t.TempDir()
	for _, app := range []string{"antigravity-cli", "antigravity-acp"} {
		put(t, dir, app+"/antigravity-oauth-token", `{"token":{"refresh_token":"1//r"}}`)
		put(t, dir, app+"/acp_token.json", `{"access_token":"a"}`)
		put(t, dir, app+"/cache/acp-auth-state.json", `{"methodId":"oauth-personal"}`)
		put(t, dir, app+"/cache/conversation_metadata.json", `{}`)
		put(t, dir, app+"/installation_id", "id")
	}
	put(t, dir, "antigravity-cli/conversation_summaries.db", "keep")

	if err := Logout(dir); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	for _, app := range []string{"antigravity-cli", "antigravity-acp"} {
		for _, gone := range []string{"/antigravity-oauth-token", "/acp_token.json", "/cache/acp-auth-state.json"} {
			if exists(t, dir, app+gone) {
				t.Errorf("%s%s still exists", app, gone)
			}
		}
		for _, kept := range []string{"/cache/conversation_metadata.json", "/installation_id"} {
			if !exists(t, dir, app+kept) {
				t.Errorf("%s%s was removed", app, kept)
			}
		}
	}
	if !exists(t, dir, "antigravity-cli/conversation_summaries.db") {
		t.Error("conversation_summaries.db outside conversations/ was removed")
	}

	marker := filepath.Join(dir, "antigravity-acp", "logged-out")
	info, err := os.Stat(marker)
	if err != nil {
		t.Fatalf("logged-out marker: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("logged-out mode = %o, want 600", info.Mode().Perm())
	}
	st, err := ReadStatus(dir)
	if err != nil || st != (Status{}) {
		t.Fatalf("ReadStatus after logout = %+v, %v", st, err)
	}
}

func TestLogoutDeletesOnlyConversationDatabases(t *testing.T) {
	dir := t.TempDir()
	deleted := []string{
		"antigravity-cli/conversations/a.db",
		"antigravity-cli/conversations/a.db-shm",
		"antigravity-cli/conversations/a.db-wal",
		"antigravity-acp/conversations/b.db-wal",
		"antigravity/conversations/c.db",
		"custom-app/conversations/d.db-shm",
	}
	kept := []string{
		"antigravity-cli/conversations/a.pb",
		"antigravity-cli/conversations/notes.txt",
		"antigravity-cli/conversations/dir.db/inner.db",
		"antigravity-cli/brain/x.db",
		"antigravity-cli/conversations/nested/y.db",
		"antigravity-ide/other.db",
		"conversations/top.db",
		"conversations/top.db-wal",
		"stray.db",
	}
	for _, rel := range append(append([]string{}, deleted...), kept...) {
		put(t, dir, rel, "x")
	}
	if err := os.MkdirAll(filepath.Join(dir, "antigravity-ide", "conversations"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := Logout(dir); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	for _, rel := range deleted {
		if exists(t, dir, rel) {
			t.Errorf("%s was not deleted", rel)
		}
	}
	for _, rel := range kept {
		if !exists(t, dir, rel) {
			t.Errorf("%s was deleted", rel)
		}
	}
}

func TestLogoutStripsOnlyTheAuthSetting(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "antigravity-cli/settings.json", "{\n"+
		`    "model":   "m",`+"\n"+
		`  "auth" : {"type":"oauth","accounts":[1,2]},`+"\n"+
		`  "trustedWorkspaces":["/a","/b"],`+"\n"+
		`  "esc\u003cape": 1.50,`+"\n"+
		`  "nested":{"b":1,"a":[1,2.50,{"z":null}],"auth":"inner stays"},`+"\n"+
		`  "showTips": true`+"\n"+
		"}\n")
	if err := os.Chmod(filepath.Join(dir, "antigravity-cli", "settings.json"), 0o640); err != nil {
		t.Fatal(err)
	}

	if err := Logout(dir); err != nil {
		t.Fatalf("Logout: %v", err)
	}

	want := `{
  "model": "m",
  "trustedWorkspaces": [
    "/a",
    "/b"
  ],
  "esc\u003cape": 1.50,
  "nested": {
    "b": 1,
    "a": [
      1,
      2.50,
      {
        "z": null
      }
    ],
    "auth": "inner stays"
  },
  "showTips": true
}
`
	if got := readFile(t, dir, "antigravity-cli/settings.json"); got != want {
		t.Fatalf("settings.json =\n%s\nwant\n%s", got, want)
	}
	info, err := os.Stat(filepath.Join(dir, "antigravity-cli", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("settings.json mode = %o, want 640", info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Join(dir, "antigravity-cli"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".settings.json") {
			t.Errorf("temp file %s left behind", e.Name())
		}
	}
}

func TestLogoutStripsAuthAtEitherEndAndWhenAlone(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"first", `{"auth":{"a":1},"b":2}`, "{\n  \"b\": 2\n}"},
		{"last", `{"b":2,"auth":"x"}`, "{\n  \"b\": 2\n}"},
		{"alone", `{"auth":{}}`, "{}"},
		{"alone with newline", "{\"auth\":null}\n", "{}\n"},
		{"duplicated", `{"auth":1,"b":2,"auth":3}`, "{\n  \"b\": 2\n}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "antigravity-cli/settings.json", tc.in)
			if err := Logout(dir); err != nil {
				t.Fatalf("Logout: %v", err)
			}
			if got := readFile(t, dir, "antigravity-cli/settings.json"); got != tc.want {
				t.Fatalf("settings.json = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLogoutLeavesSettingsByteIdenticalWithoutTopLevelAuth(t *testing.T) {
	cases := map[string]string{
		"no auth key":        "{\"a\":1,   \"b\" :  [1,\n2]}",
		"nested auth only":   "{ \"x\": {\"auth\": 1} }\n",
		"similar key":        `{"authx":1,"Auth":2}`,
		"empty object":       "{ }",
		"unusual formatting": "\t{\r\n\"model\"\t:\t\"m\"\r\n}\r\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "antigravity-cli/settings.json", content)
			p := filepath.Join(dir, "antigravity-cli", "settings.json")
			before, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := Logout(dir); err != nil {
				t.Fatalf("Logout: %v", err)
			}
			if got := readFile(t, dir, "antigravity-cli/settings.json"); got != content {
				t.Fatalf("settings.json changed: %q -> %q", content, got)
			}
			after, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
				t.Fatal("settings.json was rewritten although it has no auth key")
			}
		})
	}
}

func TestLogoutWithoutSettingsDoesNotCreateOne(t *testing.T) {
	dir := t.TempDir()
	if err := Logout(dir); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if exists(t, dir, "antigravity-cli/settings.json") {
		t.Fatal("Logout created settings.json")
	}
	if !exists(t, dir, "antigravity-acp/logged-out") {
		t.Fatal("marker missing")
	}
}

func TestLogoutOnMissingDataDirCreatesMarkerOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	if err := Logout(dir); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if !exists(t, dir, "antigravity-acp/logged-out") {
		t.Fatal("marker missing")
	}
	if err := Logout(dir); err != nil {
		t.Fatalf("second Logout: %v", err)
	}
}

func TestLogoutRejectsEmptyDataDir(t *testing.T) {
	if err := Logout(""); err == nil {
		t.Fatal("Logout accepted an empty data dir")
	}
}

func TestLogoutReportsGarbledSettingsButCompletesOtherSteps(t *testing.T) {
	dir := t.TempDir()
	const garbled = `{"auth": {"secret": "SUPER-SECRET`
	put(t, dir, "antigravity-cli/settings.json", garbled)
	put(t, dir, "antigravity-cli/antigravity-oauth-token", `{"token":{"refresh_token":"1//r"}}`)
	put(t, dir, "antigravity-cli/conversations/a.db", "x")

	err := Logout(dir)
	if err == nil {
		t.Fatal("Logout = nil for an unparseable settings.json")
	}
	if strings.Contains(err.Error(), "SUPER-SECRET") {
		t.Fatalf("error leaks file content: %q", err)
	}
	if got := readFile(t, dir, "antigravity-cli/settings.json"); got != garbled {
		t.Fatalf("garbled settings.json modified: %q", got)
	}
	if exists(t, dir, "antigravity-cli/antigravity-oauth-token") {
		t.Error("token survived a Logout that reported an error")
	}
	if exists(t, dir, "antigravity-cli/conversations/a.db") {
		t.Error("conversation db survived a Logout that reported an error")
	}
	if !exists(t, dir, "antigravity-acp/logged-out") {
		t.Error("marker missing after a Logout that reported an error")
	}
}

func TestLogoutReportsFirstErrorAfterAttemptingEveryStep(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "antigravity-cli/settings.json", `["not an object"]`)
	put(t, dir, "antigravity-acp/antigravity-oauth-token", "x")
	put(t, dir, "antigravity/conversations/a.db", "x")

	if err := Logout(dir); err == nil || !strings.Contains(err.Error(), "settings.json") {
		t.Fatalf("Logout = %v, want the settings.json error", err)
	}
	if exists(t, dir, "antigravity-acp/antigravity-oauth-token") || exists(t, dir, "antigravity/conversations/a.db") {
		t.Error("steps after the failing one were skipped")
	}
}
