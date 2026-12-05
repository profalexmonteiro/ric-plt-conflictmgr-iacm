package procedures

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"
)

// EvidenceTLSFiles holds the mTLS listener configuration for /ric/v1/cmf/intent/evidence.
type EvidenceTLSFiles struct {
	Address    string
	ServerCert string
	ServerKey  string
	ClientCA   string
}

// NewEvidenceServer builds an mTLS HTTP server that serves only POST /ric/v1/cmf/intent/evidence.
func NewEvidenceServer(api *API, files EvidenceTLSFiles) (*http.Server, error) {
	if files.Address == "" {
		return nil, errors.New("evidence TLS listener address is required")
	}
	if api == nil || api.IntentObserverURI == "" {
		return nil, errors.New("IntentObserverURI is required for evidence TLS server")
	}
	cert, err := tls.LoadX509KeyPair(files.ServerCert, files.ServerKey)
	if err != nil {
		return nil, fmt.Errorf("load evidence server key pair: %w", err)
	}
	pem, err := os.ReadFile(files.ClientCA)
	if err != nil {
		return nil, fmt.Errorf("load evidence client CA: %w", err)
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid evidence client CA")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ric/v1/cmf/intent/evidence", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorBody{Allowed: false, Error: "method not allowed"})
			return
		}
		api.handleIntentEvidence(w, r)
	})
	return &http.Server{
		Addr:    files.Address,
		Handler: mux,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{cert},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    ca,
		},
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}, nil
}
