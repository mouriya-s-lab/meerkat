package agyauth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

var errSettingsNotObject = errors.New("settings file is not a JSON object")

func Logout(dataDir string) error {
	if dataDir == "" {
		return errors.New("agyauth: data dir is required")
	}
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}

	for _, app := range []string{cliAppDir, acpAppDir} {
		appDir := filepath.Join(dataDir, app)
		keep(removeIfExists(filepath.Join(appDir, tokenFileName)))
		keep(removeIfExists(filepath.Join(appDir, acpTokenFileName)))
		keep(removeIfExists(filepath.Join(appDir, "cache", authStateFileName)))
	}

	if err := os.MkdirAll(filepath.Join(dataDir, acpAppDir), 0o700); err != nil {
		keep(fmt.Errorf("agyauth: create %s dir: %w", acpAppDir, err))
	} else if err := os.WriteFile(loggedOutPath(dataDir), nil, 0o600); err != nil {
		keep(fmt.Errorf("agyauth: write logged-out marker: %w", err))
	}

	keep(stripAuthSetting(filepath.Join(dataDir, cliAppDir, settingsFileName)))
	keep(removeConversations(dataDir))
	return first
}

func removeIfExists(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agyauth: remove %s: %w", filepath.Base(p), err)
	}
	return nil
}

func removeConversations(dataDir string) error {
	apps, err := os.ReadDir(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("agyauth: list data dir: %w", err)
	}
	var first error
	for _, app := range apps {
		convDir := filepath.Join(dataDir, app.Name(), "conversations")
		entries, err := os.ReadDir(convDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if ok, _ := path.Match("*.db*", e.Name()); !ok {
				continue
			}
			if err := os.Remove(filepath.Join(convDir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) && first == nil {
				first = fmt.Errorf("agyauth: remove conversation file: %w", err)
			}
		}
	}
	return first
}

type settingsMember struct {
	rawKey []byte
	value  json.RawMessage
}

func stripAuthSetting(p string) error {
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("agyauth: read %s: %w", settingsFileName, err)
	}
	out, removed, err := stripAuthKey(data)
	if err != nil {
		return fmt.Errorf("agyauth: %s: %w", settingsFileName, err)
	}
	if !removed {
		return nil
	}
	info, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("agyauth: stat %s: %w", settingsFileName, err)
	}
	return writeAtomic(p, out, info.Mode().Perm())
}

func stripAuthKey(data []byte) (out []byte, removed bool, err error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, false, errors.New("not valid JSON")
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, false, errSettingsNotObject
	}
	var members []settingsMember
	for dec.More() {
		start := dec.InputOffset()
		keyTok, err := dec.Token()
		if err != nil {
			return nil, false, errors.New("not valid JSON")
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, false, errors.New("not valid JSON")
		}
		rawKey := bytes.TrimLeft(data[start:dec.InputOffset()], " \t\r\n,")
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false, errors.New("not valid JSON")
		}
		if key == "auth" {
			removed = true
			continue
		}
		members = append(members, settingsMember{rawKey: rawKey, value: value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, false, errors.New("not valid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false, errors.New("not valid JSON")
	}
	if !removed {
		return nil, false, nil
	}

	var b bytes.Buffer
	if len(members) == 0 {
		b.WriteString("{}")
	} else {
		b.WriteString("{\n")
		for i, m := range members {
			b.WriteString("  ")
			b.Write(m.rawKey)
			b.WriteString(": ")
			if err := json.Indent(&b, m.value, "  ", "  "); err != nil {
				return nil, false, errors.New("not valid JSON")
			}
			if i < len(members)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString("}")
	}
	if bytes.HasSuffix(data, []byte("\n")) {
		b.WriteByte('\n')
	}
	return b.Bytes(), true, nil
}

func writeAtomic(p string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*")
	if err != nil {
		return fmt.Errorf("agyauth: create temp %s: %w", settingsFileName, err)
	}
	tmpName := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("agyauth: write %s: %w", settingsFileName, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("agyauth: write %s: %w", settingsFileName, err)
	}
	if err := os.Rename(tmpName, p); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("agyauth: replace %s: %w", settingsFileName, err)
	}
	return nil
}
