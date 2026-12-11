package history

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// ErrLocked reports that a change to History could not get the History lock
// in time because another run holds it.
var ErrLocked = errors.New("history is locked by another getRelease run")

// errLockHeld reports that tryLock found the lock held by another run.
var errLockHeld = errors.New("lock held")

// lockTiming says how a change to History waits for the History lock.
type lockTiming struct {
	// timeout is how long a change waits for the lock.
	timeout time.Duration
	// poll is how long a change sleeps between attempts.
	poll time.Duration
	// sleep waits for d.
	sleep func(d time.Duration)
}

var defaultLockTiming = lockTiming{
	timeout: 10 * time.Second,
	poll:    50 * time.Millisecond,
	sleep:   time.Sleep,
}

// withLockTiming sets how a change to History waits for the History lock.
func withLockTiming(l lockTiming) Option {
	return func(h *History) { h.lock = l }
}

// acquireLock takes the lock on the History file and returns the function
// that releases it. The lock is an operating-system lock on a file next to
// the History file: flock on Unix, LockFileEx on Windows. The operating
// system releases it when the run exits, however it exits, so a crashed run
// never leaves it held and no run ever has to take a lock over. The lock
// file stays in place after release: removing it would let one run lock the
// removed file while another locks a new one at the same path.
func (h *History) acquireLock() (func() error, error) {
	path := h.path + ".lock"
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open history lock %s: %w", path, err)
	}
	deadline := h.now().Add(h.lock.timeout)
	for {
		err := tryLock(f)
		if err == nil {
			return func() error {
				if err := errors.Join(unlock(f), f.Close()); err != nil {
					return fmt.Errorf("release history lock %s: %w", path, err)
				}
				return nil
			}, nil
		}
		if !errors.Is(err, errLockHeld) {
			return nil, fmt.Errorf("lock history %s: %w", path, errors.Join(err, f.Close()))
		}
		if !h.now().Before(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("%w: gave up after %s waiting for %s", ErrLocked, h.lock.timeout, path)
		}
		h.lock.sleep(h.lock.poll)
	}
}
