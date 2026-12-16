package main

import (
	_ "embed"
	"crypto/x509"
)

//go:embed cacert.pem
var caPEM []byte

// rootPool returns a cert pool built from the embedded Mozilla CA bundle.
// We embed it so TLS works on Android without relying on /etc/ssl or
// Termux's ca-certificates.
func rootPool() *x509.CertPool {
	p := x509.NewCertPool()
	if !p.AppendCertsFromPEM(caPEM) {
		panic("failed to parse embedded CA bundle")
	}
	return p
}
