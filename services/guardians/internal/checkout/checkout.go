package checkout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	remoteHeadTTL     = 60 * time.Second
	remoteHeadTimeout = 30 * time.Second
)

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// Manager serializes git operations per repository.
type Manager struct {
	root string

	mu     sync.Mutex
	locks  map[string]*sync.Mutex
	heads  map[string]*remoteHead
	leases map[string]int
	synced map[string]string
}

type remoteHead struct {
	done   chan struct{}
	at     time.Time
	commit string
	err    error
}

func New(root string) *Manager {
	return &Manager{
		root:   root,
		locks:  map[string]*sync.Mutex{},
		heads:  map[string]*remoteHead{},
		leases: map[string]int{},
		synced: map[string]string{},
	}
}

func remote(repo string) string { return "https://github.com/" + repo + ".git" }

func (m *Manager) clone(repo string) string { return filepath.Join(m.root, filepath.FromSlash(repo)) }

func (m *Manager) worktree(repo, commit string) string { return m.clone(repo) + "@" + commit }

func (m *Manager) lock(repo string) func() {
	m.mu.Lock()
	l, ok := m.locks[repo]
	if !ok {
		l = &sync.Mutex{}
		m.locks[repo] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (m *Manager) Sync(ctx context.Context, repo, branch string) (dir, commit string, release func(), err error) {
	defer m.lock(repo)()
	if err := m.ensureClone(ctx, repo); err != nil {
		return "", "", nil, err
	}
	if _, err := git(ctx, m.clone(repo), "fetch", "origin", branch); err != nil {
		return "", "", nil, err
	}
	if commit, err = git(ctx, m.clone(repo), "rev-parse", "FETCH_HEAD^{commit}"); err != nil {
		return "", "", nil, err
	}
	if dir, err = m.ensureWorktree(ctx, repo, commit); err != nil {
		return "", "", nil, err
	}
	m.setLatestSynced(repo, branch, commit)
	return dir, commit, m.lease(dir), nil
}

func (m *Manager) setLatestSynced(repo, branch, commit string) {
	m.mu.Lock()
	m.synced[repo+"@"+branch] = commit
	m.mu.Unlock()
}

func (m *Manager) LatestSynced(repo, branch string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.synced[repo+"@"+branch]
}

func (m *Manager) Checkout(ctx context.Context, repo, commit string) (dir string, release func(), err error) {
	if !commitPattern.MatchString(commit) {
		return "", nil, fmt.Errorf("checkout %s: %q is not a commit id", repo, commit)
	}
	defer m.lock(repo)()
	if err := m.ensureClone(ctx, repo); err != nil {
		return "", nil, err
	}
	if _, err := git(ctx, m.clone(repo), "cat-file", "-e", commit+"^{commit}"); err != nil {
		if _, err := git(ctx, m.clone(repo), "fetch", "origin", commit); err != nil {
			return "", nil, err
		}
	}
	if dir, err = m.ensureWorktree(ctx, repo, commit); err != nil {
		return "", nil, err
	}
	return dir, m.lease(dir), nil
}

func (m *Manager) ensureClone(ctx context.Context, repo string) error {
	dir := m.clone(repo)
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	_, err := git(ctx, "", "clone", "--no-checkout", remote(repo), dir)
	return err
}

func (m *Manager) ensureWorktree(ctx context.Context, repo, commit string) (string, error) {
	dir := m.worktree(repo, commit)
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		return dir, err
	}
	if _, err := git(ctx, m.clone(repo), "worktree", "prune"); err != nil {
		return "", err
	}
	if _, err := git(ctx, m.clone(repo), "worktree", "add", "--detach", dir, commit); err != nil {
		return "", err
	}
	return dir, nil
}

func (m *Manager) lease(dir string) func() {
	m.mu.Lock()
	m.leases[dir]++
	m.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if m.leases[dir]--; m.leases[dir] == 0 {
				delete(m.leases, dir)
			}
			m.mu.Unlock()
		})
	}
}

func (m *Manager) Prune(ctx context.Context, repo string, keep []string) error {
	defer m.lock(repo)()
	parent, prefix := filepath.Dir(m.clone(repo)), filepath.Base(m.clone(repo))+"@"
	entries, err := os.ReadDir(parent)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		commit, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !e.IsDir() || slices.Contains(keep, commit) {
			continue
		}
		dir := filepath.Join(parent, e.Name())
		m.mu.Lock()
		leased := m.leases[dir] > 0
		m.mu.Unlock()
		if leased {
			continue
		}
		if _, err := git(ctx, m.clone(repo), "worktree", "remove", "--force", dir); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) RemoteHead(ctx context.Context, repo, branch string) (string, error) {
	key := repo + "@" + branch
	m.mu.Lock()
	h := m.heads[key]
	if h == nil || h.expired() {
		h = &remoteHead{done: make(chan struct{})}
		m.heads[key] = h
		go h.read(repo, branch)
	}
	m.mu.Unlock()
	select {
	case <-h.done:
		return h.commit, h.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (h *remoteHead) expired() bool {
	select {
	case <-h.done:
		return time.Since(h.at) >= remoteHeadTTL
	default:
		return false
	}
}

func (h *remoteHead) read(repo, branch string) {
	ctx, cancel := context.WithTimeout(context.Background(), remoteHeadTimeout)
	defer cancel()
	out, err := git(ctx, "", "ls-remote", remote(repo), "refs/heads/"+branch)
	if err == nil {
		if fields := strings.Fields(out); len(fields) > 0 {
			h.commit = fields[0]
		} else {
			err = fmt.Errorf("branch %s not found on origin", branch)
		}
	}
	h.err, h.at = err, time.Now()
	close(h.done)
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitRaw(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gitRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func gitExit(ctx context.Context, dir string, args ...string) (int, []byte, error) {
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return 0, stdout.Bytes(), nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), stdout.Bytes(), nil
	}
	return -1, nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
}
