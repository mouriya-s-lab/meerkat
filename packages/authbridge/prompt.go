package authbridge

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type flowKind interface {
	name() string
	fill(*flowJSON)
}

type oauthLoopbackKind struct {
	authURL string
	state   string
	port    string
	path    string
}

type deviceCodeKind struct {
	verificationURI string
	userCode        string
	instructions    string
}

type manualCodeKind struct {
	prompt  string
	authURL string
	state   string
}

type riskAckKind struct {
	prompt string
}

func (oauthLoopbackKind) name() string { return "oauth_loopback" }
func (deviceCodeKind) name() string    { return "device_code" }
func (manualCodeKind) name() string    { return "manual_code" }
func (riskAckKind) name() string       { return "risk_ack" }

func (k oauthLoopbackKind) fill(j *flowJSON) {
	j.AuthURL = k.authURL
}

func (k deviceCodeKind) fill(j *flowJSON) {
	j.VerificationURI = k.verificationURI
	j.UserCode = k.userCode
	j.Prompt = k.instructions
}

func (k manualCodeKind) fill(j *flowJSON) {
	j.AuthURL = k.authURL
	j.Prompt = k.prompt
}

func (k riskAckKind) fill(j *flowJSON) {
	j.Prompt = k.prompt
}

const maxPromptRunes = 2048

var userCodePattern = regexp.MustCompile(`Enter code:\s*(\S+)`)

func classifyOmpPrompt(prev flowKind, p ompPrompt) flowKind {
	switch p := p.(type) {
	case ompOpenURL:
		return classifyOpenURL(p)
	case ompInput:
		return classifyOmpInput(prev, p)
	}
	return prev
}

func classifyOpenURL(p ompOpenURL) flowKind {
	authURL := safeWebURL(p.URL)
	if port, path, ok := loopbackRedirect(authURL); ok {
		return oauthLoopbackKind{
			authURL: authURL,
			state:   urlState(authURL),
			port:    port,
			path:    path,
		}
	}
	userCode := ""
	if m := userCodePattern.FindStringSubmatch(p.Instructions); m != nil {
		userCode = m[1]
	}
	return deviceCodeKind{
		verificationURI: authURL,
		userCode:        userCode,
		instructions:    capPrompt(p.Instructions, maxPromptRunes),
	}
}

func classifyOmpInput(prev flowKind, p ompInput) flowKind {
	switch k := prev.(type) {
	case oauthLoopbackKind:
		return k
	case deviceCodeKind:
		if k.userCode != "" {
			return k
		}
	}
	prompt := capPrompt(firstNonEmpty(p.Title, p.Placeholder), maxPromptRunes)
	if isRiskAck(p) {
		return riskAckKind{prompt: prompt}
	}
	authURL := priorAuthURL(prev)
	return manualCodeKind{prompt: prompt, authURL: authURL, state: urlState(authURL)}
}

func isRiskAck(p ompInput) bool {
	return strings.EqualFold(strings.TrimSpace(p.Placeholder), "yes") &&
		strings.Contains(strings.ToLower(p.Title), "at your own risk")
}

func priorAuthURL(prev flowKind) string {
	switch k := prev.(type) {
	case oauthLoopbackKind:
		return k.authURL
	case deviceCodeKind:
		return k.verificationURI
	case manualCodeKind:
		return k.authURL
	case riskAckKind:
		return ""
	case nil:
		return ""
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func safeWebURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return raw
}

func urlState(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Query().Get("state")
}

func loopbackRedirect(authURL string) (port, path string, ok bool) {
	if authURL == "" {
		return "", "", false
	}
	u, err := url.Parse(authURL)
	if err != nil {
		return "", "", false
	}
	redirect, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.User != nil {
		return "", "", false
	}
	switch redirect.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return "", "", false
	}
	port = redirect.Port()
	if port == "" {
		port = "80"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", "", false
	}
	path = redirect.EscapedPath()
	if path == "" {
		path = "/"
	}
	return port, path, true
}

func capMessage(s string, limit int) string {
	return capRunes(s, limit, false)
}

func capPrompt(s string, limit int) string {
	return capRunes(s, limit, true)
}

func capRunes(s string, limit int, keepLayout bool) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if keepLayout && (r == '\n' || r == '\t') {
			return r
		}
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s))
	runes := []rune(s)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return s
}
