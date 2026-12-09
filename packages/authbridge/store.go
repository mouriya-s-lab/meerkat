package authbridge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	errAuthBusy   = errors.New("authbridge: auth store is locked by another operation")
	errLockClosed = errors.New("authbridge: bridge is closed")
	uuidV4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

type storeLock struct {
	mu       sync.Mutex
	file     *os.File
	count    int
	closed   bool
	gate     chan struct{}
	deadline time.Duration
	poll     time.Duration
}

func openStoreLock(dir string, deadline, poll time.Duration) (*storeLock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("authbridge: create auth dir: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(dir, ".auth.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("authbridge: open lock file: %w", err)
	}
	return &storeLock{
		file:     file,
		gate:     make(chan struct{}, 1),
		deadline: deadline,
		poll:     poll,
	}, nil
}

func (l *storeLock) flock(op int) error {
	conn, err := l.file.SyscallConn()
	if err != nil {
		return err
	}
	var flockErr error
	if err := conn.Control(func(fd uintptr) {
		for {
			flockErr = syscall.Flock(int(fd), op)
			if !errors.Is(flockErr, syscall.EINTR) {
				return
			}
		}
	}); err != nil {
		return err
	}
	return flockErr
}

func (l *storeLock) acquire(ctx context.Context) (func(), error) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, errLockClosed
	}
	if l.count > 0 {
		l.count++
		l.mu.Unlock()
		return l.releaser(), nil
	}
	l.mu.Unlock()

	timer := time.NewTimer(l.deadline)
	defer timer.Stop()
	select {
	case l.gate <- struct{}{}:
	case <-timer.C:
		return nil, errAuthBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-l.gate }()

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, errLockClosed
	}
	if l.count > 0 {
		l.count++
		l.mu.Unlock()
		return l.releaser(), nil
	}
	l.mu.Unlock()

	for {
		err := l.flock(syscall.LOCK_EX | syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("authbridge: lock auth store: %w", err)
		}
		wait := time.NewTimer(l.poll)
		select {
		case <-wait.C:
		case <-timer.C:
			wait.Stop()
			return nil, errAuthBusy
		case <-ctx.Done():
			wait.Stop()
			return nil, ctx.Err()
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, errLockClosed
	}
	l.count = 1
	return l.releaser(), nil
}

func (l *storeLock) releaser() func() {
	var once sync.Once
	return func() { once.Do(l.release) }
}

func (l *storeLock) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.count == 0 {
		return
	}
	l.count--
	if l.count == 0 {
		_ = l.flock(syscall.LOCK_UN)
	}
}

func (l *storeLock) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	l.count = 0
	_ = l.file.Close()
}

func ensureStoreID(dir string, lock *storeLock) (string, error) {
	path := filepath.Join(dir, "store-id")
	id, found, err := readStoreID(path)
	if err != nil {
		return "", err
	}
	if found {
		return id, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), lock.deadline+time.Second)
	defer cancel()
	release, err := lock.acquire(ctx)
	if err != nil {
		return "", fmt.Errorf("authbridge: lock auth store to create store-id: %w", err)
	}
	defer release()
	id, found, err = readStoreID(path)
	if err != nil {
		return "", err
	}
	if found {
		return id, nil
	}
	id, err = newUUIDv4()
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(dir, path, []byte(id), 0o644); err != nil {
		return "", fmt.Errorf("authbridge: write store-id: %w", err)
	}
	return id, nil
}

func readStoreID(path string) (string, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("authbridge: read store-id: %w", err)
	}
	id := strings.TrimSpace(string(raw))
	if !uuidV4Pattern.MatchString(id) {
		return "", false, fmt.Errorf("authbridge: %s does not hold a UUIDv4", path)
	}
	return id, true, nil
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("authbridge: generate store-id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func writeFileAtomic(dir, path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return cleanup(err)
	}
	if err := tmp.Chmod(perm); err != nil {
		return cleanup(err)
	}
	if err := tmp.Sync(); err != nil {
		return cleanup(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
