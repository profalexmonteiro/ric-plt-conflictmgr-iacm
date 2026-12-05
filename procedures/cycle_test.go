package procedures

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"conflict-manager/cmf"
)

const cycleGatewayURI = "spiffe://ric.example/cycle-gateway"

func cycleAPI(t *testing.T) *API {
	t.Helper()
	cfg := cmf.DefaultConfig()
	cfg.Intent.CycleOnly = true
	f, err := cmf.New(cmf.NewMemoryDatabase(), cfg, cmf.WithCycleJournalKey(bytes.Repeat([]byte{4}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return &API{FW: f, Log: nopLog{}}
}

func TestCycleHTTPRejectsUnverifiedIdentityAndAmbiguousInput(t *testing.T) {
	handler, err := NewCycleHandler(cycleAPI(t), cycleGatewayURI)
	if err != nil {
		t.Fatal(err)
	}
	uri, err := url.Parse(cycleGatewayURI)
	if err != nil {
		t.Fatal(err)
	}
	chain := [][]*x509.Certificate{{{URIs: []*url.URL{uri}}}}
	for _, tc := range []struct {
		name, body string
		tls        *tls.ConnectionState
		want       int
	}{
		{"no mTLS", `{"sequence":1,"timeMs":0,"allowArbitration":true}`, nil, 403},
		{"peer certificate without verified chain", `{"sequence":1,"timeMs":0,"allowArbitration":true}`,
			&tls.ConnectionState{PeerCertificates: chain[0]}, 403},
		{"duplicate fields", `{"sequence":1,"SEQUENCE":2,"timeMs":0,"allowArbitration":true}`,
			&tls.ConnectionState{VerifiedChains: chain}, 400},
		{"missing arbitration", `{"sequence":1,"timeMs":0}`, &tls.ConnectionState{VerifiedChains: chain}, 400},
		{"missing control value", `{"sequence":1,"timeMs":0,"allowArbitration":true,"proposals":[{"id":"a","actor":"MLB","cell":"1","durationMs":100,"controls":[{"parameter":"HOMeasurementOffset"}]}]}`,
			&tls.ConnectionState{VerifiedChains: chain}, 400},
		{"unknown field", `{"sequence":1,"timeMs":0,"allowArbitration":true,"priority":50}`,
			&tls.ConnectionState{VerifiedChains: chain}, 400},
		{"valid empty cycle", `{"sequence":1,"timeMs":0,"allowArbitration":true}`,
			&tls.ConnectionState{VerifiedChains: chain}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, CycleStartPath, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.TLS = tc.tls
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}
}

type cycleActuatorFunc func(context.Context, cmf.CycleOperation) (string, []cmf.ControlValue, error)

func (f cycleActuatorFunc) Execute(ctx context.Context, o cmf.CycleOperation) (string, []cmf.ControlValue, error) {
	return f(ctx, o)
}

func TestCycleBridgeMutualTLSAndConfirmedEffects(t *testing.T) {
	api := cycleAPI(t)
	handler, err := NewCycleHandler(api, cycleGatewayURI)
	if err != nil {
		t.Fatal(err)
	}
	pool, issue := testCycleAuthority(t)
	server := httptest.NewUnstartedServer(handler)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	server.StartTLS()
	defer server.Close()

	var calls []string
	actuator := cycleActuatorFunc(func(_ context.Context, op cmf.CycleOperation) (string, []cmf.ControlValue, error) {
		calls = append(calls, op.Actor)
		return "applied", []cmf.ControlValue{{Parameter: op.Controls[0].Parameter, Value: 0}}, nil
	})
	newBridge := func(cert tls.Certificate) *CycleBridge {
		t.Helper()
		transport := server.Client().Transport.(*http.Transport).Clone()
		transport.TLSClientConfig.Certificates = []tls.Certificate{cert}
		t.Cleanup(transport.CloseIdleConnections)
		bridge, err := NewCycleBridge(server.URL, &http.Client{Transport: transport, Timeout: 3 * time.Second}, actuator)
		if err != nil {
			t.Fatal(err)
		}
		return bridge
	}
	req := cmf.CycleRequest{Sequence: 1, AllowArbitration: true, Proposals: []cmf.CycleProposal{
		{ID: "arrival-first", Actor: "MLB", Cell: "1", DurationMS: 1000, Controls: []cmf.ControlValue{{Parameter: "HOMeasurementOffset", Value: 2}}},
		{ID: "higher-priority", Actor: "MRO", Cell: "1", DurationMS: 1000, Controls: []cmf.ControlValue{{Parameter: "HOMeasurementOffset", Value: 1}}},
	}}
	if _, err := newBridge(issue("spiffe://ric.example/not-gateway")).Run(context.Background(), req); err == nil {
		t.Fatal("authorized a different client URI")
	}
	bridge := newBridge(issue(cycleGatewayURI))
	for i := 0; i < 2; i++ {
		status, err := bridge.Run(context.Background(), req)
		if err != nil || !status.Done || len(status.Decisions) != 2 ||
			status.Decisions[0].Application != "applied" || status.Decisions[1].Winner != "MRO" {
			t.Fatalf("unexpected result %+v, %v", status, err)
		}
	}
	if len(calls) != 1 || calls[0] != "MRO" {
		t.Fatalf("unexpected gateway operations: %+v", calls)
	}
}

func testCycleAuthority(t *testing.T) (*x509.CertPool, func(string) tls.Certificate) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	serial := int64(1)
	return pool, func(identity string) tls.Certificate {
		t.Helper()
		uri, err := url.Parse(identity)
		if err != nil {
			t.Fatal(err)
		}
		pub, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		serial++
		leaf := &x509.Certificate{
			SerialNumber: big.NewInt(serial), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
			URIs: []*url.URL{uri},
		}
		raw, err := x509.CreateCertificate(rand.Reader, leaf, ca, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: private}
	}
}
