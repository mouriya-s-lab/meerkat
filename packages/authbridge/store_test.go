package authbridge

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func riskPrompt(id string) ompPrompt {
	return ompInput{
		ID:          id,
		Title:       "\u26a0 Antigravity CLI (Gemini, Claude, GPT-OSS): use at your own risk\n\nType \"yes\" to accept the risk and continue",
		Placeholder: "yes",
	}
}

func devicePrompt() ompPrompt {
	return ompOpenURL{URL: "https://device.example.com/verify", Instructions: "Enter code: ABCD-1234"}
}

func TestStoreIDCreatedOnceAndReused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "auth", "nested")
	a := newHarness(t, harnessOpts{dir: dir})

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("auth dir perm = %o, want 700", perm)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "store-id"))
	if err != nil {
		t.Fatal(err)
	}
	id := string(raw)
	if !uuidV4Pattern.MatchString(id) {
		t.Fatalf("store-id %q is not a UUIDv4", id)
	}
	idInfo, err := os.Stat(filepath.Join(dir, "store-id"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := idInfo.Mode().Perm(); perm != 0o644 {
		t.Fatalf("store-id perm = %o, want 644", perm)
	}
	if got := a.call(http.MethodGet, "/v1/auth/status", nil).str("storeId"); got != id {
		t.Fatalf("status storeId = %q, want %q", got, id)
	}

	b := newHarness(t, harnessOpts{dir: dir})
	if got := b.call(http.MethodGet, "/v1/auth/status", nil).str("storeId"); got != id {
		t.Fatalf("second bridge storeId = %q, want %q", got, id)
	}

	a.bridge.Close()
	b.bridge.Close()
	c := newHarness(t, harnessOpts{dir: dir})
	if got := c.call(http.MethodGet, "/v1/auth/status", nil).str("storeId"); got != id {
		t.Fatalf("storeId after Close/New = %q, want %q", got, id)
	}
	after, err := os.ReadFile(filepath.Join(dir, "store-id"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != id {
		t.Fatalf("store-id rewritten: %q -> %q", id, after)
	}
}

func TestStoreIDCreatedOnceUnderConcurrentStartup(t *testing.T) {
	dir := t.TempDir()
	const n = 8
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := newBridge(Config{AuthDir: dir}, nil, nil)
			if err != nil {
				errs[i] = err
				return
			}
			ids[i] = b.storeID
			b.Close()
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("bridge %d: %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("bridge %d store-id %q differs from %q", i, ids[i], ids[0])
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "store-id"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != ids[0] {
		t.Fatalf("store-id file %q differs from bridges' %q", raw, ids[0])
	}
}

func TestGarbledStoreIDIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "store-id"), []byte("not-a-uuid"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := newBridge(Config{AuthDir: dir}, nil, nil); err == nil {
		b.Close()
		t.Fatal("newBridge accepted a garbled store-id")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "store-id"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "not-a-uuid" {
		t.Fatalf("garbled store-id was overwritten with %q", raw)
	}
}

func TestLockExcludesBridgesOnOneAuthDir(t *testing.T) {
	shorten(t, func() {
		lockDeadline = 300 * time.Millisecond
		lockPoll = 10 * time.Millisecond
	})
	dir := t.TempDir()
	a := newHarness(t, harnessOpts{dir: dir})
	b := newHarness(t, harnessOpts{dir: dir})
	a.omp.setPrompts(devicePrompt())
	flow := a.mustStart("omp", "anthropic")

	started := time.Now()
	resp := b.importKey("openai", "sk-test")
	if resp.status != http.StatusConflict || resp.str("error") != "auth_busy" {
		t.Fatalf("import while A holds the lock = %d %s", resp.status, resp.raw)
	}
	if elapsed := time.Since(started); elapsed < 250*time.Millisecond {
		t.Fatalf("auth_busy answered after %v, before the lock deadline", elapsed)
	}
	if got := b.startFlow("agy", ""); got.status != http.StatusConflict || got.str("error") != "auth_busy" {
		t.Fatalf("flow start while A holds the lock = %d %s", got.status, got.raw)
	}
	if got := b.call(http.MethodPost, "/v1/auth/omp/logout", map[string]any{"provider": "anthropic", "credentialId": 1}); got.status != http.StatusConflict || got.str("error") != "auth_busy" {
		t.Fatalf("logout while A holds the lock = %d %s", got.status, got.raw)
	}
	if imports, logouts := b.omp.importList(), b.omp.logoutList(); len(imports) != 0 || len(logouts) != 0 {
		t.Fatalf("B's driver ran a mutation without the lock: imports=%v logouts=%v", imports, logouts)
	}

	if got := a.cancelFlow(flow.str("id")); got.status != http.StatusOK {
		t.Fatalf("cancel = %d %s", got.status, got.raw)
	}
	if got := b.importKey("openai", "sk-test"); got.status != http.StatusNoContent {
		t.Fatalf("import after A's flow ended = %d %s", got.status, got.raw)
	}
}

func TestLockIsHeldUntilLastConcurrentMutationEnds(t *testing.T) {
	shorten(t, func() {
		lockDeadline = 150 * time.Millisecond
		lockPoll = 10 * time.Millisecond
	})
	dir := t.TempDir()
	a := newHarness(t, harnessOpts{dir: dir})
	b := newHarness(t, harnessOpts{dir: dir})
	a.omp.setPrompts(devicePrompt())
	first := a.mustStart("omp", "anthropic")
	second := a.mustStart("omp", "openai")

	if got := a.importKey("zai", "k"); got.status != http.StatusNoContent {
		t.Fatalf("import on the bridge that already holds the lock = %d %s", got.status, got.raw)
	}

	a.cancelFlow(first.str("id"))
	if got := b.importKey("zai", "k"); got.status != http.StatusConflict || got.str("error") != "auth_busy" {
		t.Fatalf("B import while the second flow still runs = %d %s", got.status, got.raw)
	}
	a.cancelFlow(second.str("id"))
	if got := b.importKey("zai", "k"); got.status != http.StatusNoContent {
		t.Fatalf("B import after both flows ended = %d %s", got.status, got.raw)
	}
}

func TestNormalizeConfigDefaultsAndRequirements(t *testing.T) {
	if _, err := normalizeConfig(Config{}); err == nil {
		t.Fatal("empty AuthDir accepted")
	}
	if _, err := normalizeConfig(Config{AuthDir: "/x", OMP: &OMPConfig{}}); err == nil {
		t.Fatal("OMP block without AgentDir accepted")
	}
	if _, err := normalizeConfig(Config{AuthDir: "/x", Agy: &AgyConfig{}}); err == nil {
		t.Fatal("Agy block without DataDir accepted")
	}
	omp := &OMPConfig{AgentDir: "/a"}
	agy := &AgyConfig{DataDir: "/d"}
	got, err := normalizeConfig(Config{AuthDir: "/x", OMP: omp, Agy: agy})
	if err != nil {
		t.Fatal(err)
	}
	if got.OMP.Bin != "omp" || got.Agy.Bin != "agy" {
		t.Fatalf("default bins = %q, %q", got.OMP.Bin, got.Agy.Bin)
	}
	if omp.Bin != "" || agy.Bin != "" {
		t.Fatal("normalizeConfig mutated the caller's blocks")
	}
	custom, err := normalizeConfig(Config{AuthDir: "/x", OMP: &OMPConfig{Bin: "/opt/omp", AgentDir: "/a"}})
	if err != nil {
		t.Fatal(err)
	}
	if custom.OMP.Bin != "/opt/omp" {
		t.Fatalf("explicit bin replaced: %q", custom.OMP.Bin)
	}
}
