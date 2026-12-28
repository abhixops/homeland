package health

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// selfSignedServer starts an HTTPS server on 127.0.0.1 with its own new
// certificate and returns its URL and the certificate's PEM file.
func selfSignedServer(t *testing.T, tmpl x509.Certificate) (url, pemPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(1)
	tmpl.NotBefore = time.Now().Add(-time.Hour)
	tmpl.NotAfter = time.Now().Add(time.Hour)
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	pemPath = filepath.Join(t.TempDir(), "cert.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(pemPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return srv.URL, pemPath
}

func TestCACert(t *testing.T) {
	// None of these but the first is valid for 127.0.0.1, where it is served.
	for name, tmpl := range map[string]x509.Certificate{
		"matching address": {IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}},
		"other name":       {DNSNames: []string{"nas.lan"}},
		"wildcard":         {DNSNames: []string{"*.lan"}},
		"other address":    {IPAddresses: []net.IP{net.IPv4(10, 0, 0, 1)}},
		"marked as CA":     {DNSNames: []string{"nas.lan"}, IsCA: true, BasicConstraintsValid: true},
	} {
		t.Run(name, func(t *testing.T) {
			url, pemPath := selfSignedServer(t, tmpl)
			app := httpApp("a", url)
			if got := checkOnce(t, app); got.Status != StatusDown {
				t.Fatalf("without ca_cert: got %q, want down", got.Status)
			}
			app.HealthCheck.CACert = pemPath
			if got := checkOnce(t, app); got.Status != StatusUp {
				t.Fatalf("with ca_cert: got %+v, want up", got)
			}
		})
	}
}

func TestCACertRejectsOtherCertificates(t *testing.T) {
	tmpl := x509.Certificate{DNSNames: []string{"nas.lan"}}
	_, trusted := selfSignedServer(t, tmpl)
	impostor, _ := selfSignedServer(t, tmpl) // same name, different key
	app := httpApp("a", impostor)
	app.HealthCheck.CACert = trusted
	if got := checkOnce(t, app); got.Status != StatusDown || !strings.Contains(got.Error, "certificate") {
		t.Fatalf("got %+v, want down with a certificate error", got)
	}
}

func TestCACertFileProblems(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.pem")
	if err := os.WriteFile(empty, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{empty, empty + ".missing"} {
		app := httpApp("a", "https://127.0.0.1:1")
		app.HealthCheck.CACert = path
		if got := checkOnce(t, app); got.Status != StatusDown || !strings.HasPrefix(got.Error, "ca_cert: ") {
			t.Errorf("%s: got %+v, want down with a ca_cert error", path, got)
		}
	}
}
