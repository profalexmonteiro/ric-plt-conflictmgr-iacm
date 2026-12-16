// Package testpki gera, em memória, a PKI dos testes: uma CA, o certificado
// do CM e certificados de xApp com o xApp ID numa URI SAN urn:uuid
// (SEC-CTL-NEAR-RT-14).
package testpki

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
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// PKI é uma CA de teste.
type PKI struct {
	CA     *x509.Certificate
	caKey  *ecdsa.PrivateKey
	Pool   *x509.CertPool
	serial int64
}

// New cria a CA.
func New(t testing.TB) *PKI {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "iacm-test-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return &PKI{CA: ca, caKey: key, Pool: pool, serial: 1}
}

func (p *PKI) issue(t testing.TB, tpl *x509.Certificate) tls.Certificate {
	t.Helper()
	p.serial++
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl.SerialNumber = big.NewInt(p.serial)
	tpl.NotBefore, tpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
	tpl.KeyUsage = x509.KeyUsageDigitalSignature
	der, err := x509.CreateCertificate(rand.Reader, tpl, p.CA, &key.PublicKey, p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// Server emite o certificado do CM para localhost.
func (p *PKI) Server(t testing.TB) tls.Certificate {
	return p.issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: "conflictmgr"}, DNSNames: []string{"localhost"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
}

// Client emite o certificado de um xApp; uris são as URI SAN (por exemplo
// "urn:uuid:<xApp ID>").
func (p *PKI) Client(t testing.TB, name string, uris ...string) tls.Certificate {
	tpl := &x509.Certificate{Subject: pkix.Name{CommonName: name}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	for _, u := range uris {
		parsed, err := url.Parse(u)
		if err != nil {
			t.Fatal(err)
		}
		tpl.URIs = append(tpl.URIs, parsed)
	}
	return p.issue(t, tpl)
}

// WriteFiles grava CA, certificado e chave do servidor em dir e devolve os
// caminhos (ca, cert, key).
func (p *PKI) WriteFiles(t testing.TB, dir string, server tls.Certificate) (string, string, string) {
	t.Helper()
	ca := filepath.Join(dir, "ca.pem")
	cert := filepath.Join(dir, "server.pem")
	key := filepath.Join(dir, "server.key")
	write := func(path, typ string, der []byte) {
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(ca, "CERTIFICATE", p.CA.Raw)
	write(cert, "CERTIFICATE", server.Certificate[0])
	der, err := x509.MarshalPKCS8PrivateKey(server.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	write(key, "PRIVATE KEY", der)
	return ca, cert, key
}

// ClientTLS devolve a configuração TLS de um cliente (cert pode ser nil).
func (p *PKI) ClientTLS(cert *tls.Certificate) *tls.Config {
	c := &tls.Config{RootCAs: p.Pool, MinVersion: tls.VersionTLS13, ServerName: "localhost"}
	if cert != nil {
		c.Certificates = []tls.Certificate{*cert}
	}
	return c
}
