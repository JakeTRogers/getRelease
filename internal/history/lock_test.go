package history

import (
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

// fakeClock is a clock whose sleep advances it instead of waiting.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time        { return c.t }
func (c *fakeClock) sleep(d time.Duration) { c.t = c.t.Add(d) }

// fakeLockTiming is the default lock timing on clock, polling every second.
func fakeLockTiming(clock *fakeClock) lockTiming {
	return lockTiming{timeout: defaultLockTiming.timeout, poll: time.Second, sleep: clock.sleep}
}

// holdLock takes the lock on the History file at path as another run would,
// and returns the function that releases it.
func holdLock(t *testing.T, path string) func() error {
	t.Helper()
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	acquired, err := other.acquireLock()
	if err != nil {
		t.Fatalf("other run acquireLock: %v", err)
	}
	release := sync.OnceValue(acquired)
	t.Cleanup(func() { _ = release() })
	return release
}

// ageLockFile dates the lock file at lockPath an hour back, as a lock file
// left behind long ago would be.
func ageLockFile(t *testing.T, lockPath string) {
	t.Helper()
	old := testNow.Add(-time.Hour)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestSaveLock(t *testing.T) {
	t.Parallel()
	timeout := defaultLockTiming.timeout

	tests := []struct {
		name string
		// leftFile says whether a run that has exited left the lock file.
		leftFile bool
		// held says whether another run holds the lock, releasing it after
		// releaseAfter polls if that is set.
		held         bool
		releaseAfter int
		wantErr      bool
		// wantWaited is how long Save waited on the fake clock.
		wantWaited time.Duration
	}{
		{name: "no lock file is taken at once"},
		{name: "a lock file left by a run that exited is taken at once", leftFile: true},
		{name: "a lock released while waiting is taken", held: true, releaseAfter: 2, wantWaited: 2 * time.Second},
		{name: "a held lock times out however old its file", held: true, wantErr: true, wantWaited: timeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeHistory(t, Package{ID: "rec1", Owner: "acme", Repo: "old"})
			lockPath := path + ".lock"
			if tt.leftFile {
				if err := os.WriteFile(lockPath, []byte("12345-crashed\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				ageLockFile(t, lockPath)
			}
			release := func() error { return nil }
			if tt.held {
				release = holdLock(t, path)
				ageLockFile(t, lockPath)
			}
			clock := &fakeClock{t: testNow}
			timing := fakeLockTiming(clock)
			polls := 0
			timing.sleep = func(d time.Duration) {
				clock.sleep(d)
				if polls++; polls == tt.releaseAfter {
					if err := release(); err != nil {
						t.Errorf("other run release: %v", err)
					}
				}
			}
			h, err := Open(path, WithClock(clock.now), withLockTiming(timing))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.RecordInstall(Install{Owner: "acme", Repo: "tool"}); err != nil {
				t.Fatal(err)
			}

			err = h.Save()
			if waited := clock.t.Sub(testNow); waited != tt.wantWaited {
				t.Errorf("Save waited %v, want %v", waited, tt.wantWaited)
			}
			if tt.wantErr {
				if !errors.Is(err, ErrLocked) {
					t.Fatalf("Save error = %v, want %v", err, ErrLocked)
				}
				if got := repos(saved(t, path)); len(got) != 1 {
					t.Errorf("saved Packages = %v, want the file unchanged", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			if got := repos(saved(t, path)); len(got) != 2 {
				t.Errorf("saved Packages = %v, want acme/old and acme/tool", got)
			}
		})
	}
}

// TestLockIsNeverTakenOver reproduces runs A and C waiting on a lock run B
// holds, its file old enough to look abandoned. Neither may take it while B
// holds it, and once B releases it only one of them gets it at a time.
func TestLockIsNeverTakenOver(t *testing.T) {
	t.Parallel()
	path := writeHistory(t)
	lockPath := path + ".lock"
	releaseB := holdLock(t, path)
	ageLockFile(t, lockPath)

	acquire := func(run string) (func() error, error) {
		t.Helper()
		clock := &fakeClock{t: testNow}
		h, err := Open(path, WithClock(clock.now), withLockTiming(fakeLockTiming(clock)))
		if err != nil {
			t.Fatal(err)
		}
		release, err := h.acquireLock()
		if err != nil && !errors.Is(err, ErrLocked) {
			t.Fatalf("run %s acquireLock: %v", run, err)
		}
		return release, err
	}

	for _, run := range []string{"A", "C"} {
		if _, err := acquire(run); !errors.Is(err, ErrLocked) {
			t.Fatalf("run %s acquireLock while B holds the lock = %v, want %v", run, err, ErrLocked)
		}
	}
	if err := releaseB(); err != nil {
		t.Fatalf("run B release: %v", err)
	}
	releaseA, err := acquire("A")
	if err != nil {
		t.Fatalf("run A acquireLock after B released = %v, want the lock", err)
	}
	if _, err := acquire("C"); !errors.Is(err, ErrLocked) {
		t.Fatalf("run C acquireLock while A holds the lock = %v, want %v", err, ErrLocked)
	}
	if err := releaseA(); err != nil {
		t.Fatalf("run A release: %v", err)
	}
	releaseC, err := acquire("C")
	if err != nil {
		t.Fatalf("run C acquireLock after A released = %v, want the lock", err)
	}
	if err := releaseC(); err != nil {
		t.Fatalf("run C release: %v", err)
	}
}
