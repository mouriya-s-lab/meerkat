package ompauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

var ErrNotStored = errors.New("ompauth: omp stored no credential under the requested provider id")

const (
	maxImportStderr   = 64 << 10
	maxImportErrorLen = 4 << 10
	redactedKey       = "[redacted]"
)

type importDocument struct {
	Version     int                `json:"version"`
	Credentials []importCredential `json:"credentials"`
}

type importCredential struct {
	Provider   string       `json:"provider"`
	Credential apiKeyRecord `json:"credential"`
}

type apiKeyRecord struct {
	Type string `json:"type"`
	Key  string `json:"key"`
}

type stderrBuffer struct {
	buf       []byte
	truncated bool
}

func (b *stderrBuffer) Write(p []byte) (int, error) {
	room := maxImportStderr - len(b.buf)
	if room > 0 {
		b.buf = append(b.buf, p[:min(room, len(p))]...)
	}
	if len(p) > room {
		b.truncated = true
	}
	return len(p), nil
}

func ImportAPIKey(ctx context.Context, cfg Config, provider, apiKey string) error {
	if provider == "" {
		return errors.New("ompauth: provider id is required")
	}
	if apiKey == "" {
		return errors.New("ompauth: api key is required")
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := encodeJSON(importDocument{
		Version:     1,
		Credentials: []importCredential{{Provider: provider, Credential: apiKeyRecord{Type: "api_key", Key: apiKey}}},
	})
	if err != nil {
		return fmt.Errorf("ompauth: encode credential document: %w", err)
	}

	var stderr stderrBuffer
	cmd := exec.CommandContext(ctx, cfg.bin(), "auth", "import", "-")
	cmd.Env = cfg.env()
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		return nil
	}
	cmd.WaitDelay = defaultLimits.drain

	err = cmd.Run()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return verifyStored(ctx, cfg, provider)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return errors.New(redactKey(fmt.Sprintf("ompauth: run %s auth import: %v", cfg.bin(), err), apiKey, false))
	}
	text := strings.TrimSpace(redactKey(string(stderr.buf), apiKey, stderr.truncated))
	text = strings.TrimSpace(sanitizeText(text))
	if len(text) > maxImportErrorLen {
		text = strings.ToValidUTF8(text[:maxImportErrorLen], "")
	}
	if text == "" {
		text = exitErr.Error()
	}
	return errors.New(text)
}

func verifyStored(ctx context.Context, cfg Config, provider string) error {
	stored, err := storedUnder(ctx, cfg, provider)
	if err != nil {
		return fmt.Errorf("ompauth: verify the imported credential: %w", err)
	}
	if !stored {
		return ErrNotStored
	}
	return nil
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func redactKey(text, key string, truncated bool) string {
	text = strings.ReplaceAll(text, key, redactedKey)
	if enc, err := encodeJSON(key); err == nil && len(enc) >= 2 {
		if inner := string(enc[1 : len(enc)-1]); inner != key {
			text = strings.ReplaceAll(text, inner, redactedKey)
		}
	}
	if truncated {
		for n := min(len(key)-1, len(text)); n > 0; n-- {
			if strings.HasSuffix(text, key[:n]) {
				return text[:len(text)-n]
			}
		}
	}
	return text
}

func sanitizeText(s string) string {
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}
