package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// keyPair is a self-signed certificate and its key in PEM, known by its serial number.
type keyPair struct{ cert, key []byte }

func newKeyPair(t *testing.T, serial int64) keyPair {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"example.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return keyPair{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}
}

// certFiles are the two files a renewal replaces.
type certFiles struct {
	t                 *testing.T
	certPath, keyPath string
	stamp             time.Time
}

func newCertFiles(t *testing.T, pair keyPair) *certFiles {
	t.Helper()
	dir := t.TempDir()
	f := &certFiles{t: t, certPath: filepath.Join(dir, "fullchain.pem"), keyPath: filepath.Join(dir, "privkey.pem"), stamp: time.Now().Add(-time.Hour)}
	f.write(f.certPath, pair.cert)
	f.write(f.keyPath, pair.key)
	return f
}

// write replaces one file the way the renewal hook does (a new file moved over the
// old one), with a modification time later than any before it.
func (f *certFiles) write(path string, content []byte) {
	f.t.Helper()
	if err := os.WriteFile(path+".new", content, 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.stamp = f.stamp.Add(time.Minute)
	if err := os.Chtimes(path+".new", f.stamp, f.stamp); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		f.t.Fatal(err)
	}
}

// servedSerial does one TLS handshake against config over an in-memory connection and
// returns the serial number of the certificate the server presented.
func servedSerial(t *testing.T, config *tls.Config) int64 {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	done := make(chan error, 1)
	go func() { done <- tls.Server(serverConn, config).Handshake() }()
	client := tls.Client(clientConn, &tls.Config{InsecureSkipVerify: true, ServerName: "example.com"})
	if err := client.Handshake(); err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("server handshake: %v", err)
	}
	return client.ConnectionState().PeerCertificates[0].SerialNumber.Int64()
}

func checkEveryHandshake(t *testing.T) {
	t.Helper()
	prev := certCheckInterval
	certCheckInterval = 0
	t.Cleanup(func() { certCheckInterval = prev })
}

// A renewal replaces the two files; the next handshake serves the new certificate,
// with no restart.
func TestRenewedCertificateIsServedWithoutRestart(t *testing.T) {
	checkEveryHandshake(t)
	files := newCertFiles(t, newKeyPair(t, 1001))
	withSSL(t, true, files.certPath, files.keyPath)

	reloader, err := newCertReloader(files.certPath, files.keyPath)
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{GetCertificate: reloader.GetCertificate}

	for i := 0; i < 2; i++ {
		if got := servedSerial(t, config); got != 1001 {
			t.Fatalf("handshake %d serves serial %d, want 1001", i+1, got)
		}
	}

	renewed := newKeyPair(t, 2002)
	files.write(files.keyPath, renewed.key)
	// Between the two files of a renewal the pair does not match: the certificate in
	// use stays.
	if got := servedSerial(t, config); got != 1001 {
		t.Fatalf("with only the key replaced, serial %d is served, want 1001 still", got)
	}
	files.write(files.certPath, renewed.cert)
	if got := servedSerial(t, config); got != 2002 {
		t.Fatalf("after the renewal serial %d is served, want 2002", got)
	}

	// A file that goes missing leaves the certificate in use; when it is back, it is read.
	if err := os.Remove(files.certPath); err != nil {
		t.Fatal(err)
	}
	if got := servedSerial(t, config); got != 2002 {
		t.Fatalf("with the certificate file missing, serial %d is served, want 2002 still", got)
	}
	third := newKeyPair(t, 3003)
	files.write(files.keyPath, third.key)
	files.write(files.certPath, third.cert)
	if got := servedSerial(t, config); got != 3003 {
		t.Fatalf("after the second renewal serial %d is served, want 3003", got)
	}

	// New files that cannot be read yet: the certificate in use stays, and the files
	// are tried again though nothing about them changes but their permissions.
	fourth := newKeyPair(t, 4004)
	files.write(files.keyPath, fourth.key)
	files.write(files.certPath, fourth.cert)
	if err := os.Chmod(files.keyPath, 0); err != nil {
		t.Fatal(err)
	}
	if got := servedSerial(t, config); got != 3003 {
		t.Fatalf("with the new key unreadable, serial %d is served, want 3003 still", got)
	}
	if err := os.Chmod(files.keyPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := servedSerial(t, config); got != 4004 {
		t.Fatalf("once the new key can be read, serial %d is served, want 4004", got)
	}
}

// The files are not looked at on every handshake: within the check interval the
// certificate in use is served, and after it the new one.
func TestCertificateFilesCheckedAtIntervals(t *testing.T) {
	prev := certCheckInterval
	certCheckInterval = time.Hour
	t.Cleanup(func() { certCheckInterval = prev })

	files := newCertFiles(t, newKeyPair(t, 1001))
	reloader, err := newCertReloader(files.certPath, files.keyPath)
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{GetCertificate: reloader.GetCertificate}
	renewed := newKeyPair(t, 2002)
	files.write(files.keyPath, renewed.key)
	files.write(files.certPath, renewed.cert)
	if got := servedSerial(t, config); got != 1001 {
		t.Fatalf("inside the interval serial %d is served, want 1001", got)
	}
	reloader.mu.Lock()
	reloader.checked = time.Now().Add(-2 * time.Hour)
	reloader.mu.Unlock()
	if got := servedSerial(t, config); got != 2002 {
		t.Fatalf("after the interval serial %d is served, want 2002", got)
	}
}

// Listen hands the server a TLS config that follows the files, and still refuses to
// start on a pair that cannot be loaded.
func TestListenFollowsTheCertificateFiles(t *testing.T) {
	checkEveryHandshake(t)
	files := newCertFiles(t, newKeyPair(t, 1001))
	withSSL(t, true, files.certPath, files.keyPath)

	ln, err := Listen(freeAddr(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.tlsConfig == nil || ln.tlsConfig.GetCertificate == nil || len(ln.tlsConfig.Certificates) != 0 {
		t.Fatalf("Listen's TLS config holds a fixed certificate")
	}
	if got := servedSerial(t, ln.tlsConfig); got != 1001 {
		t.Fatalf("serial %d served, want 1001", got)
	}
	renewed := newKeyPair(t, 2002)
	files.write(files.keyPath, renewed.key)
	files.write(files.certPath, renewed.cert)
	if got := servedSerial(t, ln.tlsConfig); got != 2002 {
		t.Fatalf("after the renewal serial %d is served, want 2002", got)
	}

	other := newKeyPair(t, 4004)
	files.write(files.keyPath, other.key) // a key that does not match the certificate
	if _, err := newCertReloader(files.certPath, files.keyPath); err == nil {
		t.Fatal("a pair that does not match was loaded at start")
	}
}
