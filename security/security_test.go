package security

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conflict-manager/internal/testpki"
)

const (
	mroID = "0b6f3a52-8d0e-4b4f-9a3c-6b1d2f0e7a11"
	mlbID = "5c7e9d10-2a3b-4c4d-8e5f-6a7b8c9d0e22"
)

type warnLog struct{ lines []string }

func (w *warnLog) Warn(p string, a ...interface{}) { w.lines = append(w.lines, p) }

func testConfig(mode Mode) Config {
	return Config{Mode: mode,
		Authz: []Grant{
			{XAppID: mroID, Actor: "MRO", Operations: []string{OpEvaluate, OpE2Guidance}, Cells: []string{"*"}, Parameters: []string{"HOHysteresis", "HOTimeToTrigger"}},
			{XAppID: mlbID, Actor: "MLB", Operations: []string{OpEvaluate}, Cells: []string{"1", "2"}, Parameters: []string{"HOMeasurementOffset"}},
		},
		Ranges: []Range{{Parameter: "HOHysteresis", Min: 0, Max: 10}},
	}
}

func newGuard(t *testing.T, cfg Config, key []byte) (*Guard, *Audit) {
	t.Helper()
	audit, err := NewAudit(&warnLog{}, filepath.Join(t.TempDir(), "security.jsonl"), AuditRotation{})
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(cfg, audit, key)
	if err != nil {
		t.Fatal(err)
	}
	return g, audit
}

func TestConfigValidation(t *testing.T) {
	for _, c := range []Config{
		{Mode: "strict"},
		{Authz: []Grant{{XAppID: "MRO", Actor: "MRO"}}},
		{Authz: []Grant{{XAppID: strings.ToUpper(mroID), Actor: "MRO"}}},
		{Authz: []Grant{{XAppID: mroID, Actor: "MRO"}, {XAppID: mlbID, Actor: "MRO"}}},
		{Ranges: []Range{{Parameter: "X", Min: 2, Max: 1}}},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	if _, err := New(Config{OAuth: OAuthConfig{Required: true}}, nil, []byte("short")); err == nil {
		t.Error("short OAuth key accepted")
	}
}

func TestIdentityFromCert(t *testing.T) {
	pki := testpki.New(t)
	ok := pki.Client(t, "mro", "urn:uuid:"+mroID)
	if id, err := IdentityFromCert(ok.Leaf); err != nil || id != mroID {
		t.Fatal(id, err)
	}
	for _, uris := range [][]string{nil, {"urn:uuid:not-a-uuid"}, {"urn:uuid:" + mroID, "urn:uuid:" + mlbID},
		{"urn:uuid:6ba7b810-9dad-11d1-80b4-00c04fd430c8"}, // UUID v1
		{"https://xapp.example/mro"}} {
		c := pki.Client(t, "x", uris...)
		if _, err := IdentityFromCert(c.Leaf); err == nil {
			t.Errorf("accepted %v", uris)
		}
	}
}

func TestModes(t *testing.T) {
	pki := testpki.New(t)
	mro := pki.Client(t, "mro", "urn:uuid:"+mroID)
	stranger := pki.Client(t, "x", "urn:uuid:7d444840-9dc0-41d2-a1b8-3bd7a2b1c3d4")

	off, _ := newGuard(t, testConfig(ModeOff), nil)
	if p, d := off.Authenticate(nil, "", "10.0.0.1:1", OpEvaluate); d != nil || p.Authenticated {
		t.Fatal(d)
	}
	if d := off.AuthorizeControl(Principal{}, OpEvaluate, Control{Parameter: "HOHysteresis", Value: 99, HasValue: true}); d != nil {
		t.Fatal("off mode validated ranges")
	}

	perm, audit := newGuard(t, testConfig(ModePermissive), nil)
	if _, d := perm.Authenticate(nil, "", "10.0.0.1:1", OpEvaluate); d != nil {
		t.Fatal(d)
	}
	if audit.Counts()["unauthenticated_access"] != 1 {
		t.Fatal(audit.Counts())
	}

	enf, audit := newGuard(t, testConfig(ModeEnforce), nil)
	if _, d := enf.Authenticate(nil, "", "10.0.0.1:1", OpEvaluate); d == nil || d.Status != http.StatusUnauthorized {
		t.Fatal(d)
	}
	if _, d := enf.Authenticate(stranger.Leaf, "", "", OpEvaluate); d == nil || d.Status != http.StatusForbidden {
		t.Fatal(d)
	}
	p, d := enf.Authenticate(mro.Leaf, "", "", OpEvaluate)
	if d != nil || p.Actor != "MRO" {
		t.Fatal(d)
	}
	if d := enf.Authorize(p, OpConfigure); d == nil || d.Status != http.StatusForbidden {
		t.Fatal("operation outside the grant allowed")
	}
	for _, c := range []Control{
		{Source: "MLB", Cell: "1", Parameter: "HOHysteresis"},
		{Source: "MRO", Cell: "1", Parameter: "HOMeasurementOffset"},
		{Source: "MRO", Cell: "1", Parameter: "HOHysteresis", Value: 11, HasValue: true},
	} {
		if d := enf.AuthorizeControl(p, OpEvaluate, c); d == nil {
			t.Errorf("allowed %+v", c)
		}
	}
	if d := enf.AuthorizeControl(p, OpEvaluate, Control{Source: "MRO", Cell: "7", Parameter: "HOHysteresis", Value: 2, HasValue: true}); d != nil {
		t.Fatal(d)
	}
	counts := audit.Counts()
	if counts["identity_mismatch"] != 1 || counts["input_validation_failure"] != 1 || counts["authorization_failure"] < 3 {
		t.Fatal(counts)
	}
}

func TestRateLimit(t *testing.T) {
	cfg := testConfig(ModeEnforce)
	cfg.Rate = RateConfig{PerSecond: 2, Burst: 2}
	g, audit := newGuard(t, cfg, nil)
	now := time.Unix(1000, 0)
	g.WithClock(func() time.Time { return now })
	pki := testpki.New(t)
	p, _ := g.Authenticate(pki.Client(t, "mro", "urn:uuid:"+mroID).Leaf, "", "", OpEvaluate)
	for i := 0; i < 2; i++ {
		if d := g.Authorize(p, OpEvaluate); d != nil {
			t.Fatal(i, d)
		}
	}
	if d := g.Authorize(p, OpEvaluate); d == nil || d.Status != http.StatusTooManyRequests {
		t.Fatal(d)
	}
	now = now.Add(500 * time.Millisecond)
	if d := g.Authorize(p, OpEvaluate); d != nil {
		t.Fatal("bucket did not refill")
	}
	if audit.Counts()["rate_limit_exceeded"] != 1 {
		t.Fatal(audit.Counts())
	}
}

func TestOAuthCertificateBoundTokens(t *testing.T) {
	cfg := testConfig(ModeEnforce)
	cfg.OAuth.Required = true
	key := []byte("0123456789abcdef0123456789abcdef")
	g, _ := newGuard(t, cfg, key)
	now := time.Unix(5000, 0)
	g.WithClock(func() time.Time { return now })
	pki := testpki.New(t)
	mro := pki.Client(t, "mro", "urn:uuid:"+mroID)
	mro2 := pki.Client(t, "mro-other-key", "urn:uuid:"+mroID)
	mlb := pki.Client(t, "mlb", "urn:uuid:"+mlbID)

	if _, d := g.Authenticate(mro.Leaf, "", "", OpEvaluate); d == nil {
		t.Fatal("missing token accepted")
	}
	p, d := g.Authenticate(mro.Leaf, "", "", OpToken)
	if d != nil {
		t.Fatal(d)
	}
	if _, err := g.Tokens().Issue(p, OpConfigure); err == nil {
		t.Fatal("scope beyond the grant issued")
	}
	tok, err := g.Tokens().Issue(p, OpEvaluate)
	if err != nil {
		t.Fatal(err)
	}
	if _, d := g.Authenticate(mro.Leaf, tok.AccessToken, "", OpEvaluate); d != nil {
		t.Fatal(d)
	}
	if _, d := g.Authenticate(mro.Leaf, tok.AccessToken, "", OpE2Guidance); d == nil {
		t.Fatal("token used beyond its scope")
	}
	if _, d := g.Authenticate(mro2.Leaf, tok.AccessToken, "", OpEvaluate); d == nil {
		t.Fatal("token accepted with another certificate of the same xApp ID")
	}
	if _, d := g.Authenticate(mlb.Leaf, tok.AccessToken, "", OpEvaluate); d == nil {
		t.Fatal("token accepted for another xApp")
	}
	tampered := tok.AccessToken[:len(tok.AccessToken)-2] + "AA"
	if _, d := g.Authenticate(mro.Leaf, tampered, "", OpEvaluate); d == nil {
		t.Fatal("tampered token accepted")
	}
	now = now.Add(301 * time.Second)
	if _, d := g.Authenticate(mro.Leaf, tok.AccessToken, "", OpEvaluate); d == nil {
		t.Fatal("expired token accepted")
	}
}

func TestAuditFileRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sec.jsonl")
	a, err := NewAudit(nil, path, AuditRotation{MaxBytes: 400})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		a.Record(Event{Kind: "authorization_failure", Actor: "MLB", Outcome: "denied"})
	}
	a.Close()
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 || st.Size() > 400 {
		t.Fatal(st, err)
	}
	f, _ := os.Open(path + ".1")
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil || e.Kind != "authorization_failure" || e.Seq == 0 {
			t.Fatal(sc.Text(), err)
		}
	}
}

// Acessos permitidos sem certificado: um registro por cliente e operação na
// janela, mas todos contam nas métricas; recusas são sempre registradas.
func TestAuditCoalescesAllowedUnauthenticated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.jsonl")
	log := &warnLog{}
	a, err := NewAudit(log, path, AuditRotation{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	allowed := func(remote string) {
		a.Record(Event{Kind: "unauthenticated_access", Remote: remote, Operation: OpEvaluate, Outcome: "allowed"})
	}
	allowed("10.0.0.1:1111")
	allowed("10.0.0.1:2222") // mesmo host, outra porta
	allowed("10.0.0.2:1111")
	a.Record(Event{Kind: "authorization_failure", Remote: "10.0.0.1:3333", Operation: OpEvaluate, Outcome: "denied"})
	a.Record(Event{Kind: "authorization_failure", Remote: "10.0.0.1:3333", Operation: OpEvaluate, Outcome: "denied"})
	now = now.Add(AllowedRepeatWindow)
	allowed("10.0.0.1:4444")
	a.Close()
	raw, _ := os.ReadFile(path)
	// 1 evento de configuração da rotação + 5
	if n := strings.Count(string(raw), "\n"); n != 6 {
		t.Fatalf("%d lines:\n%s", n, raw)
	}
	if c := a.Counts()["unauthenticated_access"]; c != 4 {
		t.Fatalf("count %d", c)
	}
}
