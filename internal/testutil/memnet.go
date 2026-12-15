// SPDX-License-Identifier: AGPL-3.0-only

package testutil

import (
	"context"
	"errors"
	"net"
	"sync"
)

// MemListener is an in-memory net.Listener built on net.Pipe. Servers and
// clients using it can run inside a testing/synctest bubble, where real
// network I/O would prevent virtual time from advancing.
type MemListener struct {
	conns  chan net.Conn
	once   sync.Once
	closed chan struct{}
}

// NewMemListener returns a listener ready to accept connections.
func NewMemListener() *MemListener {
	return &MemListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

type memAddr struct{}

func (memAddr) Network() string { return "mem" }
func (memAddr) String() string  { return "mem" }

// Accept implements net.Listener.
func (l *MemListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// Close implements net.Listener.
func (l *MemListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

// Addr implements net.Listener.
func (l *MemListener) Addr() net.Addr { return memAddr{} }

// DialContext connects to the listener; use it as an http.Transport dialer.
func (l *MemListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		return nil, errors.New("memnet: listener closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
