package health

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// trustingTransport returns a transport that trusts only the certificates in
// the given PEM file. The file is read on every check, so a renewed
// certificate is picked up without a reload.
func trustingTransport(path, host string) (*http.Transport, error) {
	certs, err := readCertificates(path)
	if err != nil {
		return nil, fmt.Errorf("ca_cert: %w", err)
	}
	pool := x509.NewCertPool()
	for _, cert := range certs {
		pool.AddCert(cert)
	}

	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: serverName(certs, host), MinVersion: tls.VersionTLS12}
	t.DisableKeepAlives = true // used for a single request
	return t, nil
}

// serverName returns the name the server's certificate must be valid for.
// That is normally the host being checked. A self-signed certificate often
// does not list the address in use (a container name or LAN IP), so when the
// file holds just that one certificate, a name it does list is used instead.
// This is safe because no other certificate is trusted.
func serverName(certs []*x509.Certificate, host string) string {
	if len(certs) != 1 || certs[0].VerifyHostname(host) == nil {
		return host
	}
	switch cert := certs[0]; {
	case len(cert.DNSNames) > 0:
		return strings.Replace(cert.DNSNames[0], "*", "homeland", 1)
	case len(cert.IPAddresses) > 0:
		return cert.IPAddresses[0].String()
	}
	return host // a CA certificate, which names no servers
}

func readCertificates(path string) ([]*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		if block, data = pem.Decode(data); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		return nil, fmt.Errorf("%s contains no PEM certificate", path)
	}
	return certs, nil
}
