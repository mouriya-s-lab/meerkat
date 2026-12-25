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
	slots  map[string]*branchSlot
}

type branchSlot struct {
	commit string
	leases int
	idle   chan struct{}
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
		slots:  map[string]*branchSlot{},
	}
}

func remote(repo string) string { return "https://github.com/" + repo + ".git" }

func (m *Manager) clone(repo string) string { return filepath.Join(m.root, filepath.FromSlash(repo)) }

func (m *Manager) worktree(repo, commit string) string { return m.clone(repo) + "@" + commit }

func (m *Manager) branchWorktree(repo, branch string) string {
	return m.clone(repo) + "@branch-" + encodeBranch(branch)
}

func encodeBranch(branch string) string {
	var b strings.Builder
	for i := 0; i < len(branch); i++ {
		c := branch[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "_%02x", c)
		}
	}
	return b.String()
}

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
	key := repo + "@" + branch
	done := make(chan struct{})
	close(done)
	m.mu.Lock()
	m.synced[key] = commit
	m.heads[key] = &remoteHead{done: done, at: time.Now(), commit: commit}
	m.mu.Unlock()
}

func (m *Manager) LatestSynced(repo, branch string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.synced[repo+"@"+branch]
}

func (m *Manager) slotLocked(dir string) *branchSlot {
	s, ok := m.slots[dir]
	if !ok {
		s = &branchSlot{}
		m.slots[dir] = s
	}
	return s
}

func (m *Manager) releaseSlot(dir string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if s, ok := m.slots[dir]; ok {
				s.leases--
				if s.leases == 0 && s.idle != nil {
					close(s.idle)
					s.idle = nil
				}
			}
			m.mu.Unlock()
		})
	}
}

func (m *Manager) fetchBranch(ctx context.Context, repo, branch string) (string, error) {
	if err := m.ensureClone(ctx, repo); err != nil {
		return "", err
	}
	if _, err := git(ctx, m.clone(repo), "fetch", "origin", branch); err != nil {
		return "", err
	}
	commit, err := git(ctx, m.clone(repo), "rev-parse", "FETCH_HEAD^{commit}")
	if err != nil {
		return "", err
	}
	m.setLatestSynced(repo, branch, commit)
	return commit, nil
}

func (m *Manager) checkoutBranchWorktree(ctx context.Context, repo, dir, commit string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); os.IsNotExist(err) {
		if _, err := git(ctx, m.clone(repo), "worktree", "prune"); err != nil {
			return err
		}
		if _, err := git(ctx, m.clone(repo), "worktree", "add", "--detach", dir, commit); err != nil {
			return err
		}
		return nil
	} else if err != nil {
		return err
	}
	if _, err := git(ctx, dir, "checkout", "--detach", "--force", commit); err != nil {
		return err
	}
	_, err := git(ctx, dir, "clean", "-fdx")
	return err
}

func (m *Manager) SyncStable(ctx context.Context, repo, branch string) (dir, commit string, release func(), err error) {
	unlock := m.lock(repo)
	commit, err = m.fetchBranch(ctx, repo, branch)
	unlock()
	if err != nil {
		return "", "", nil, err
	}
	targetDir := m.branchWorktree(repo, branch)
	for {
		unlock = m.lock(repo)
		m.mu.Lock()
		s := m.slotLocked(targetDir)
		switch {
		case s.leases > 0 && s.commit == commit:
			s.leases++
			m.mu.Unlock()
			unlock()
			return targetDir, commit, m.releaseSlot(targetDir), nil
		case s.leases > 0:
			if s.idle == nil {
				s.idle = make(chan struct{})
			}
			waitCh := s.idle
			m.mu.Unlock()
			unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return "", "", nil, ctx.Err()
			}
		default:
			m.mu.Unlock()
			if err := m.checkoutBranchWorktree(ctx, repo, targetDir, commit); err != nil {
				unlock()
				return "", "", nil, err
			}
			m.mu.Lock()
			s = m.slotLocked(targetDir)
			s.commit = commit
			s.leases++
			m.mu.Unlock()
			unlock()
			return targetDir, commit, m.releaseSlot(targetDir), nil
		}
	}
}

func (m *Manager) SyncForFork(ctx context.Context, repo, branch string) (dir, commit string, release func(), err error) {
	defer m.lock(repo)()
	commit, err = m.fetchBranch(ctx, repo, branch)
	if err != nil {
		return "", "", nil, err
	}
	return m.acquireForCommitLocked(ctx, repo, branch, commit)
}

func (m *Manager) CheckoutForFork(ctx context.Context, repo, branch, commit string) (dir string, release func(), err error) {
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
	dir, _, release, err = m.acquireForCommitLocked(ctx, repo, branch, commit)
	return dir, release, err
}

func (m *Manager) acquireForCommitLocked(ctx context.Context, repo, branch, commit string) (string, string, func(), error) {
	targetDir := m.branchWorktree(repo, branch)
	m.mu.Lock()
	s := m.slotLocked(targetDir)
	switch {
	case s.leases > 0 && s.commit == commit:
		s.leases++
		m.mu.Unlock()
		return targetDir, commit, m.releaseSlot(targetDir), nil
	case s.leases == 0:
		m.mu.Unlock()
		if err := m.checkoutBranchWorktree(ctx, repo, targetDir, commit); err != nil {
			return "", "", nil, err
		}
		m.mu.Lock()
		s = m.slotLocked(targetDir)
		s.commit = commit
		s.leases++
		m.mu.Unlock()
		return targetDir, commit, m.releaseSlot(targetDir), nil
	default:
		m.mu.Unlock()
		ovDir, err := m.ensureWorktree(ctx, repo, commit)
		if err != nil {
			return "", "", nil, err
		}
		return ovDir, commit, m.lease(ovDir), nil
	}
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
		if !ok || !e.IsDir() || strings.HasPrefix(commit, "branch-") || slices.Contains(keep, commit) {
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
