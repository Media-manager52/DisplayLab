// SPDX-License-Identifier: AGPL-3.0-only

// Package lockfile ensures only one DisplayLab process uses a data
// directory at a time. The operating system releases the lock if the
// process dies, so there are no stale locks.
package lockfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrLocked means another process holds the lock.
var ErrLocked = errors.New("lockfile: data directory is in use by another DisplayLab process")

// Lock is a held lock.
type Lock struct{ f *os.File }

// Acquire takes an exclusive, non-blocking lock on dir/displaylab.lock.
func Acquire(dir string) (*Lock, error) {
	f, err := os.OpenFile(filepath.Join(dir, "displaylab.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		f.Close()
		if errors.Is(err, ErrLocked) {
			return nil, err
		}
		return nil, fmt.Errorf("lockfile: %w", err)
	}
	return &Lock{f: f}, nil
}

// Release releases the lock.
func (l *Lock) Release() error {
	if err := unlock(l.f); err != nil {
		l.f.Close()
		return err
	}
	return l.f.Close()
}
