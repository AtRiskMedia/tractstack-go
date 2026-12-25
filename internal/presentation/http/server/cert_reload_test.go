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
	return newKeyPairFor(t, serial, "example.com")
}

// newKeyPairFor makes a pair whose certificate holds the names given.
func newKeyPairFor(t *testing.T, serial int64, names ...string) keyPair {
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
		DNSNames:     names,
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
	return servedSerialFor(t, config, "example.com")
}

// servedSerialFor is the serial of the certificate served to a client that asks for
// name; "" is a client that sends no name.
func servedSerialFor(t *testing.T, config *tls.Config, name string) int64 {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	done := make(chan error, 1)
	go func() { done <- tls.Server(serverConn, config).Handshake() }()
	client := tls.Client(clientConn, &tls.Config{InsecureSkipVerify: true, ServerName: name})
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

// A tenant of a multi-tenant install that has a domain of its own has a certificate
// pair of its own beside the install's. It is served for the tenant's own name only.
func TestCertificateIsPickedByName(t *testing.T) {
	checkEveryHandshake(t)
	install := newCertFiles(t, newKeyPairFor(t, 1, "install.com", "*.install.com"))
	reloader, err := newCertReloader(install.certPath, install.keyPath)
	if err != nil {
		t.Fatal(err)
	}
	tenantsDir := filepath.Join(filepath.Dir(install.certPath), "tenants")
	writeTenantPair := func(tenantID string, pair keyPair) {
		dir := filepath.Join(tenantsDir, tenantID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		install.write(filepath.Join(dir, filepath.Base(install.keyPath)), pair.key)
		install.write(filepath.Join(dir, filepath.Base(install.certPath)), pair.cert)
	}
	// t1 has its own domain. t2 is at its subdomain and has a pair for a redirect domain
	// only. t3 is registered under a name of its own and has no pair.
	registered := map[string]string{
		"customer.com": "t1", "t2.install.com": "t2", "third.org": "t3", "install.com": "default", "evil.com": "../../etc",
	}
	writeTenantPair("t1", newKeyPairFor(t, 11, "customer.com", "*.customer.com"))
	writeTenantPair("t2", newKeyPairFor(t, 12, "old-name.net", "*.old-name.net"))

	picker := &certPicker{install: reloader, tenantsDir: tenantsDir}
	config := &tls.Config{GetCertificate: picker.GetCertificate}

	// Before the tenant registry is read, every name gets the install's pair.
	if got := servedSerialFor(t, config, "customer.com"); got != 1 {
		t.Errorf("before the registry is read, customer.com got certificate %d, want 1", got)
	}
	picker.tenantFor = func(host string) string { return registered[host] }

	for name, want := range map[string]int64{
		"install.com":    1,  // the install's own name
		"t9.install.com": 1,  // a subdomain nobody is registered under
		"customer.com":   11, // a tenant's own name
		"CUSTOMER.com":   11,
		"t2.install.com": 1, // a tenant whose pair does not hold the name asked for
		"third.org":      1, // a tenant with no pair
		"unknown.net":    1, // nobody's name
		"evil.com":       1, // a tenant id that is no folder name
		"":               1, // no name sent
	} {
		if got := servedSerialFor(t, config, name); got != want {
			t.Errorf("%q got certificate %d, want %d", name, got, want)
		}
	}

	// A renewal replaces the tenant's files: the next handshake serves the new pair.
	writeTenantPair("t1", newKeyPairFor(t, 21, "customer.com", "*.customer.com"))
	if got := servedSerialFor(t, config, "customer.com"); got != 21 {
		t.Errorf("after the tenant's renewal customer.com got %d, want 21", got)
	}
	// A pair that does not load leaves the one in use.
	install.write(filepath.Join(tenantsDir, "t1", filepath.Base(install.certPath)), []byte("not a certificate"))
	if got := servedSerialFor(t, config, "customer.com"); got != 21 {
		t.Errorf("with a pair that does not load customer.com got %d, want 21", got)
	}
	// A pair that arrives later is picked up without a restart.
	writeTenantPair("t3", newKeyPairFor(t, 13, "third.org"))
	if got := servedSerialFor(t, config, "third.org"); got != 13 {
		t.Errorf("a pair that arrived later: third.org got %d, want 13", got)
	}
}
