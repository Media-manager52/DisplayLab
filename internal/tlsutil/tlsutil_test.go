// SPDX-License-Identifier: AGPL-3.0-only

package tlsutil

import (
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCALifecycleAndConstraints(t *testing.T) {
	dir := t.TempDir()
	ca, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, CAKeyFile))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("CA key permissions %v (%v)", info.Mode().Perm(), err)
		}
	}
	again, err := LoadOrCreateCA(dir)
	if err != nil || again.Fingerprint() != ca.Fingerprint() {
		t.Fatalf("CA not reused: %v", err)
	}
	if len(ca.Fingerprint()) != 95 {
		t.Fatalf("fingerprint format %q", ca.Fingerprint())
	}

	cert, err := ca.IssueServerCert([]net.IP{net.ParseIP("192.168.1.20")}, []string{"displaylab.local"})
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	if _, err := cert.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "displaylab.local"}); err != nil {
		t.Fatalf("leaf does not verify: %v", err)
	}
	if cert.Leaf.NotAfter.Sub(cert.Leaf.NotBefore).Hours() > 825*24 {
		t.Fatal("leaf validity exceeds the iOS limit")
	}
	// Name constraints: public names and addresses are refused.
	if _, err := ca.IssueServerCert([]net.IP{net.ParseIP("8.8.8.8")}, nil); err == nil {
		t.Fatal("CA issued a certificate for a public IP")
	}
	if _, err := ca.IssueServerCert(nil, []string{"www.example.com"}); err == nil {
		t.Fatal("CA issued a certificate for a public domain")
	}
}

func TestCorruptCAIsReported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, CACertFile), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, CAKeyFile), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateCA(dir); err == nil {
		t.Fatal("corrupt CA silently replaced or accepted")
	}
}

func TestCAIsNeverReplacedSilently(t *testing.T) {
	dir := t.TempDir()
	ca, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Link-local addresses are outside the constraints, like public ones.
	if _, err := ca.IssueServerCert([]net.IP{net.ParseIP("169.254.10.1")}, nil); err == nil {
		t.Fatal("CA issued a certificate for a link-local address")
	}
	// A missing key with the certificate still present is an error, not a
	// reason to create a new CA that every phone would have to reinstall.
	if err := os.Remove(filepath.Join(dir, CAKeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateCA(dir); err == nil {
		t.Fatal("CA replaced although its certificate exists")
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		// An unreadable key is reported too.
		dir2 := t.TempDir()
		if _, err := LoadOrCreateCA(dir2); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(dir2, CAKeyFile), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateCA(dir2); err == nil {
			t.Fatal("CA replaced although its key is only unreadable")
		}
	}
}
