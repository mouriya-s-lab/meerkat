package authbridge

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	fakeCLIEnv        = "AUTHBRIDGE_FAKE_CLI"
	fakeDirEnv        = "AUTHBRIDGE_FAKE_DIR"
	fakeImportFailEnv = "AUTHBRIDGE_FAKE_IMPORT_FAIL"

	fakeLoginState = "fake-login-state-1"
	fakeAgyState   = "c3RhdGUtMTIzNDU2Nzg5MA"
	fakeAgyEmail   = "x@example.com"
	fakeAgyBadCode = "bad-code"
	fakeAgyBadText = `couldn't log in: token exchange failed: oauth2: "invalid_grant" "Malformed auth code."`
)

func runFakeCLI() int {
	args := os.Args[1:]
	switch {
	case len(args) > 0 && args[0] == "acp":
		return runFakeAgy(args)
	case len(args) > 0 && args[0] == "auth":
		return runFakeImport(args)
	}
	return runFakeOmp()
}

func fakeRecordPath(name string) string {
	return filepath.Join(os.Getenv(fakeDirEnv), name)
}

func fakeWriteRecord(name, text string) {
	_ = os.WriteFile(fakeRecordPath(name), []byte(text), 0o600)
}

func fakeAppendRecord(name, text string) {
	f, err := os.OpenFile(fakeRecordPath(name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(text)
}

func runFakeImport(args []string) int {
	data, _ := io.ReadAll(os.Stdin)
	argv, _ := json.Marshal(args)
	fakeWriteRecord("import-argv", string(argv))
	fakeWriteRecord("import-stdin", string(data))
	fakeWriteRecord("import-profile", os.Getenv("OMP_PROFILE"))
	if os.Getenv(fakeImportFailEnv) != "" {
		fmt.Fprintf(os.Stderr, "cannot import credentials: %s\n", data)
		return 1
	}
	imported := importFakeCredentials(data)
	fmt.Fprintf(os.Stderr, "Imported %d credential(s) for %s.\n", len(imported), strings.Join(imported, ", "))
	return 0
}

type fakeRow struct {
	CredentialID int64  `json:"credentialId"`
	Provider     string `json:"provider"`
	Label        string `json:"label"`
	Detail       string `json:"detail"`
	Type         string `json:"type"`
	Active       bool   `json:"active"`
}

var (
	fakeAliases = map[string]string{
		"anthropic-long-lived": "anthropic",
		"zai-coding-plan":      "zai",
		"openai-codex-device":  "openai-codex",
	}
	fakeCatalog  = []string{"openai", "anthropic", "groq", "zai"}
	fakeLoginIDs = []struct{ id, name string }{
		{"anthropic", "Anthropic"},
		{"anthropic-long-lived", "Anthropic (long-lived)"},
		{"zai-coding-plan", "Z.AI (GLM Coding Plan)"},
		{"openai-codex", "OpenAI Codex"},
	}
)

func fakeStoreID(id string) string {
	if target, ok := fakeAliases[id]; ok {
		return target
	}
	return id
}

func readFakeStore() []fakeRow {
	raw, err := os.ReadFile(fakeRecordPath("store.json"))
	if err != nil {
		return []fakeRow{{CredentialID: 3, Provider: "anthropic", Label: "me@example.com", Detail: "max plan", Type: "oauth", Active: true}}
	}
	var rows []fakeRow
	_ = json.Unmarshal(raw, &rows)
	return rows
}

func writeFakeStore(rows []fakeRow) {
	raw, _ := json.Marshal(rows)
	fakeWriteRecord("store.json", string(raw))
}

func importFakeCredentials(data []byte) []string {
	var doc struct {
		Credentials []struct {
			Provider   string `json:"provider"`
			Credential struct {
				Type string `json:"type"`
			} `json:"credential"`
		} `json:"credentials"`
	}
	_ = json.Unmarshal(data, &doc)
	rows := readFakeStore()
	var next int64
	for _, r := range rows {
		next = max(next, r.CredentialID)
	}
	var imported []string
	for _, c := range doc.Credentials {
		kept := rows[:0]
		for _, r := range rows {
			if r.Provider != c.Provider || r.Type != c.Credential.Type {
				kept = append(kept, r)
			}
		}
		next++
		rows = append(kept, fakeRow{
			CredentialID: next,
			Provider:     c.Provider,
			Label:        fmt.Sprintf("API key #%d", next),
			Detail:       fmt.Sprintf("stored API key #%d", next),
			Type:         c.Credential.Type,
			Active:       true,
		})
		imported = append(imported, c.Provider)
	}
	writeFakeStore(rows)
	return imported
}

func fakeRowsOf(rows []fakeRow, provider string) []fakeRow {
	out := []fakeRow{}
	for _, r := range rows {
		if r.Provider == provider {
			out = append(out, r)
		}
	}
	return out
}

type fakeOut struct{ mu sync.Mutex }

func (o *fakeOut) write(frame map[string]any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	data, _ := json.Marshal(frame)
	_, _ = os.Stdout.Write(append(data, '\n'))
}

func (o *fakeOut) reply(id, command string, data any) {
	o.write(map[string]any{"id": id, "type": "response", "command": command, "success": true, "data": data})
}

func (o *fakeOut) fail(id, command, text string) {
	o.write(map[string]any{"id": id, "type": "response", "command": command, "success": false, "error": text})
}

type fakeCommand struct {
	ID           string `json:"id"`
	Type         string `json:"type"`
	ProviderID   string `json:"providerId"`
	CredentialID int64  `json:"credentialId"`
	Value        string `json:"value"`
}

func runFakeOmp() int {
	fakeWriteRecord("omp-argv", strings.Join(os.Args[1:], " "))
	out := &fakeOut{}
	out.write(map[string]any{"type": "ready", "protocolVersion": 1, "maxFrameBytes": 1048576, "maxReassembledFrameBytes": 67108864})
	pastes := make(chan string, 8)
	reader := bufio.NewReader(os.Stdin)
	for {
		line, err := reader.ReadString('\n')
		if strings.TrimSpace(line) != "" {
			fakeAppendRecord("omp-frames.log", line)
			var cmd fakeCommand
			if json.Unmarshal([]byte(line), &cmd) == nil {
				handleFakeOmpCommand(out, cmd, pastes)
			}
		}
		if err != nil {
			return 0
		}
	}
}

func handleFakeOmpCommand(out *fakeOut, cmd fakeCommand, pastes chan string) {
	switch cmd.Type {
	case "get_login_providers":
		rows := readFakeStore()
		providers := []map[string]any{}
		for _, p := range fakeLoginIDs {
			providers = append(providers, map[string]any{"id": p.id, "name": p.name, "available": true, "authenticated": len(fakeRowsOf(rows, fakeStoreID(p.id))) > 0})
		}
		out.reply(cmd.ID, cmd.Type, map[string]any{"providers": providers})
	case "get_available_models":
		rows := readFakeStore()
		models := []map[string]any{}
		for _, provider := range fakeCatalog {
			if len(fakeRowsOf(rows, provider)) == 0 {
				continue
			}
			for i := range 3 {
				models = append(models, map[string]any{"id": fmt.Sprintf("%s-model-%d", provider, i), "provider": provider, "name": "Model"})
			}
		}
		out.reply(cmd.ID, cmd.Type, map[string]any{"models": models})
	case "get_logout_accounts":
		if cmd.ProviderID == "" {
			out.fail(cmd.ID, cmd.Type, "providerId must be a string")
			return
		}
		out.reply(cmd.ID, cmd.Type, map[string]any{"accounts": fakeRowsOf(readFakeStore(), fakeStoreID(cmd.ProviderID))})
	case "logout":
		store := fakeStoreID(cmd.ProviderID)
		rows := readFakeStore()
		kept := make([]fakeRow, 0, len(rows))
		for _, r := range rows {
			if r.Provider != store || r.CredentialID != cmd.CredentialID {
				kept = append(kept, r)
			}
		}
		if len(kept) == len(rows) {
			out.fail(cmd.ID, cmd.Type, fmt.Sprintf("Credential %d is not stored for %s", cmd.CredentialID, cmd.ProviderID))
			return
		}
		writeFakeStore(kept)
		out.reply(cmd.ID, cmd.Type, map[string]any{})
	case "login":
		go runFakeLogin(out, cmd.ID, cmd.ProviderID, pastes)
	case "extension_ui_response":
		select {
		case pastes <- cmd.Value:
		default:
		}
	}
}

type fakeLoginResult struct {
	code string
	fail string
}

func runFakeLogin(out *fakeOut, id, providerID string, pastes <-chan string) {
	fakeWriteRecord("login-pid", strconv.Itoa(os.Getpid()))
	switch providerID {
	case "anthropic":
		runFakeLoopbackLogin(out, id, pastes)
	case "github-copilot":
		runFakeDeviceLogin(out, id)
	case "instant-fail":
		out.write(map[string]any{
			"type": "extension_ui_request", "id": "open-1", "method": "open_url",
			"url": "https://github.com/login/device", "instructions": "Enter code: QQQQ-0000",
		})
		out.fail(id, "login", "denied by provider")
	default:
		out.fail(id, "login", "Unknown login provider: "+providerID)
	}
}

func runFakeDeviceLogin(out *fakeOut, id string) {
	out.write(map[string]any{
		"type": "extension_ui_request", "id": "open-1", "method": "open_url",
		"url": "https://github.com/login/device", "instructions": "Enter code: WXYZ-5678",
	})
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(fakeRecordPath("device-approve")); err == nil {
			out.reply(id, "login", map[string]any{})
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	out.fail(id, "login", "device authorization timed out")
}

func runFakeLoopbackLogin(out *fakeOut, id string, pastes <-chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		out.fail(id, "login", "cannot listen: "+err.Error())
		return
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	results := make(chan fakeLoginResult, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		fakeAppendRecord("callback-requests", r.Method+" "+r.URL.RequestURI()+"\n")
		query := r.URL.Query()
		if query.Get("state") != fakeLoginState {
			http.Error(w, "state mismatch", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("ok"))
		_ = http.NewResponseController(w).Flush()
		if reason := query.Get("error"); reason != "" {
			results <- fakeLoginResult{fail: "OAuth error: " + reason}
		} else {
			results <- fakeLoginResult{code: query.Get("code")}
		}
	})
	go func() { _ = http.Serve(ln, mux) }()
	fakeWriteRecord("login-port", strconv.Itoa(port))

	redirect := fmt.Sprintf("http://localhost:%d/callback", port)
	authURL := "https://auth.example.com/authorize?client_id=x&response_type=code&state=" + fakeLoginState + "&redirect_uri=" + url.QueryEscape(redirect)
	out.write(map[string]any{"type": "extension_ui_request", "id": "open-1", "method": "open_url", "url": authURL})
	out.write(map[string]any{"type": "extension_ui_request", "id": "paste-1", "method": "input", "title": "Paste the authorization code (or full redirect URL):", "timeout": 600000})

	for {
		select {
		case result := <-results:
			finishFakeLogin(out, id, result)
			return
		case value := <-pastes:
			if code, ok := fakePastedCode(value); ok {
				finishFakeLogin(out, id, fakeLoginResult{code: code})
				return
			}
		}
	}
}

func fakePastedCode(value string) (string, bool) {
	value = strings.TrimSpace(value)
	rawQuery := ""
	if u, err := url.Parse(value); err == nil && u.IsAbs() {
		rawQuery = u.RawQuery
	} else if strings.Contains(value, "=") {
		rawQuery = strings.TrimPrefix(value, "?")
	} else {
		return value, value != ""
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", false
	}
	if state := query.Get("state"); state != "" && state != fakeLoginState {
		return "", false
	}
	code := query.Get("code")
	return code, code != ""
}

func finishFakeLogin(out *fakeOut, id string, result fakeLoginResult) {
	if result.fail != "" {
		out.fail(id, "login", result.fail)
		return
	}
	fakeWriteRecord("login-code", result.code)
	out.reply(id, "login", map[string]any{})
}

func runFakeAgy(args []string) int {
	argv, _ := json.Marshal(args)
	fakeWriteRecord("agy-argv", string(argv))
	fakeWriteRecord("agy-pid", strconv.Itoa(os.Getpid()))
	fakeWriteRecord("agy-env", os.Getenv("SSH_TTY")+"|"+os.Getenv("AGY_ACP_FORCE_FILE_STORAGE"))
	dir := ""
	for i := range len(args) - 1 {
		if args[i] == "--gemini-dir" {
			dir = args[i+1]
		}
	}
	authURL := "https://accounts.google.com/o/oauth2/auth?access_type=offline&client_id=agy&redirect_uri=https%3A%2F%2Fantigravity.google%2Foauth-callback&response_type=code&state=" + fakeAgyState
	fmt.Printf("Open this link in a browser to log in with Google:\n\n  %s\n\nThen paste the authorization code, or the full URL of the page you land on, and press Enter:\n", authURL)

	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		fmt.Println("\nlogin cancelled: no authorization code was entered")
		return 1
	}
	fakeWriteRecord("agy-code", line)
	if strings.TrimSpace(line) == fakeAgyBadCode {
		fmt.Println("\n" + fakeAgyBadText)
		return 1
	}
	appDir := filepath.Join(dir, "antigravity-cli")
	_ = os.MkdirAll(appDir, 0o700)
	doc, _ := json.Marshal(map[string]any{
		"token": map[string]any{
			"access_token":  "ya29.fake-access",
			"token_type":    "Bearer",
			"refresh_token": "1//fake-refresh",
		},
		"auth_method":    "consumer",
		"id_token_email": fakeAgyEmail,
	})
	_ = os.WriteFile(filepath.Join(appDir, "antigravity-oauth-token"), doc, 0o600)
	fmt.Println("Logged in as x.")
	return 0
}
