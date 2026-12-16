package security

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// TLSFiles são os arquivos PEM de um listener mTLS.
type TLSFiles struct {
	ServerCert, ServerKey, ClientCA string
}

// ServerTLSConfig monta a configuração TLS 1.3 dos listeners das APIs.
//
// Usa VerifyClientCertIfGiven, e não RequireAndVerifyClientCert: um cliente
// sem certificado completa o handshake e recebe 401/403 com evento de
// segurança registrado, em vez de uma falha de handshake sem auditoria. Um
// certificado apresentado e não verificável continua derrubando o handshake.
func ServerTLSConfig(f TLSFiles) (*tls.Config, error) {
	if f.ServerCert == "" || f.ServerKey == "" || f.ClientCA == "" {
		return nil, errors.New("server certificate, key and client CA are required")
	}
	cert, err := tls.LoadX509KeyPair(f.ServerCert, f.ServerKey)
	if err != nil {
		return nil, fmt.Errorf("load server key pair: %w", err)
	}
	pem, err := os.ReadFile(f.ClientCA)
	if err != nil {
		return nil, fmt.Errorf("load client CA: %w", err)
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid client CA")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: ca}, nil
}

// PeerFromState devolve o certificado verificado do cliente, ou nil.
func PeerFromState(st *tls.ConnectionState) *x509.Certificate {
	if st == nil || len(st.VerifiedChains) == 0 || len(st.VerifiedChains[0]) == 0 {
		return nil
	}
	return st.VerifiedChains[0][0]
}

// BearerToken extrai o token de um cabeçalho Authorization: Bearer.
func BearerToken(h string) string {
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// AuthenticateHTTP aplica Authenticate a uma requisição HTTP.
func (g *Guard) AuthenticateHTTP(r *http.Request, op string) (Principal, *Denial) {
	return g.Authenticate(PeerFromState(r.TLS), BearerToken(r.Header.Get("Authorization")), r.RemoteAddr, op)
}
