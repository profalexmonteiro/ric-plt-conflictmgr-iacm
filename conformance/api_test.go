package conformance

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "conflict-manager/api/ricapi/e2controlv1"
	"conflict-manager/cmf"
	"conflict-manager/constants"
	"conflict-manager/internal/testpki"
	"conflict-manager/procedures"
	"conflict-manager/security"
)

const (
	mroID    = "0b6f3a52-8d0e-4b4f-9a3c-6b1d2f0e7a11"
	mlbID    = "5c7e9d10-2a3b-4c4d-8e5f-6a7b8c9d0e22"
	opsID    = "3f2e1d0c-9b8a-4766-8544-332211009988"
	oauthKey = "0123456789abcdef0123456789abcdef"
)

type nopLog struct{}

func (nopLog) Info(string, ...interface{})  {}
func (nopLog) Debug(string, ...interface{}) {}
func (nopLog) Warn(string, ...interface{})  {}
func (nopLog) Error(string, ...interface{}) {}

type cm struct {
	api   *procedures.API
	fw    *cmf.Framework
	audit *security.Audit
	pki   *testpki.PKI
	base  string
}

func securityConfig(mode security.Mode) security.Config {
	return security.Config{Mode: mode,
		Authz: []security.Grant{
			{XAppID: mroID, Actor: "MRO", Operations: []string{security.OpEvaluate, security.OpE2Guidance},
				Cells: []string{"*"}, Parameters: []string{"HOHysteresis", "HOTimeToTrigger"}},
			{XAppID: mlbID, Actor: "MLB", Operations: []string{security.OpEvaluate, security.OpE2Guidance},
				Cells: []string{"1", "2"}, Parameters: []string{"HOMeasurementOffset"}},
			{XAppID: opsID, Actor: "Focused", Operations: []string{"*"}, Cells: []string{"*"}, Parameters: []string{"*"}},
		},
		Ranges: []security.Range{{Parameter: "HOHysteresis", Min: 0, Max: 10}, {Parameter: "HOTimeToTrigger", Min: 0, Max: 5.12}},
	}
}

// startCM sobe o CM com o listener mTLS (NewAPIServer), como em produção.
func startCM(t *testing.T, sc security.Config, key []byte) *cm {
	t.Helper()
	cfg := cmf.DefaultConfig()
	cfg.CR.Priority = []string{"MRO", "MLB"}
	guidance := &procedures.GuidanceNotifier{Log: nopLog{}}
	fw, err := cmf.New(cmf.NewMemoryDatabase(), cfg, cmf.WithGuidanceChangeHandler(guidance.CellChanged))
	if err != nil {
		t.Fatal(err)
	}
	audit, err := security.NewAudit(nil, filepath.Join(t.TempDir(), "security.jsonl"), security.AuditRotation{})
	if err != nil {
		t.Fatal(err)
	}
	guard, err := security.New(sc, audit, key)
	if err != nil {
		t.Fatal(err)
	}
	api := &procedures.API{FW: fw, Log: nopLog{}, Guard: guard, Guidance: guidance,
		CMS: &procedures.CMSService{}, Metrics: procedures.NewMetrics(audit)}
	pki := testpki.New(t)
	ca, cert, keyFile := pki.WriteFiles(t, t.TempDir(), pki.Server(t))
	srv, err := procedures.NewAPIServer(api, "127.0.0.1:0", security.TLSFiles{ServerCert: cert, ServerKey: keyFile, ClientCA: ca})
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.ServeTLS(lis, "", "")
	t.Cleanup(func() { srv.Close() })
	return &cm{api: api, fw: fw, audit: audit, pki: pki, base: "https://" + lis.Addr().String()}
}

func (c *cm) client(t *testing.T, id string) *http.Client {
	t.Helper()
	var cert *tls.Certificate
	if id != "" {
		cc := c.pki.Client(t, id, "urn:uuid:"+id)
		cert = &cc
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: c.pki.ClientTLS(cert)}}
}

func do(t *testing.T, hc *http.Client, method, u, body, bearer string) (int, map[string]interface{}) {
	t.Helper()
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]interface{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func control(source, cell, param, value string) string {
	return `{"source":"` + source + `","targetCell":"` + cell + `","targetParameter":"` + param +
		`","targetValue":"` + value + `","controlTimespan":"3000"}`
}

func tableLen(t *testing.T, fw *cmf.Framework, table string) int {
	td, err := fw.Table(table)
	if err != nil {
		t.Fatal(err)
	}
	return len(td.Records)
}

// O CM é instalado como componente da plataforma (namespace ricplt).
func TestRICARCH_6_2_3_PlatformFunction(t *testing.T) {
	raw, err := os.ReadFile("../helm/conflictmgr/values.yaml")
	if os.IsNotExist(err) {
		// Build da imagem: o Dockerfile não copia helm/ nem deploy/. A matriz
		// (conformance/run.sh) roda no repositório completo, onde o teste vale.
		t.Skip("chart ausente (build da imagem)")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "namespace ricplt") {
		t.Fatal("chart not declared as a ricplt platform component")
	}
	// Os recursos usam .Release.Namespace; o deploy instala o release em ricplt.
	deploy, err := os.ReadFile("../deploy/deploy.sh")
	if err != nil || !strings.Contains(string(deploy), "ricplt") {
		t.Fatal("deploy script does not install the chart in ricplt", err)
	}
}

// O .proto embutido é o da RICAPI: pacotes e serviço com os nomes normativos.
func TestRICAPI_ProtoIsNormative(t *testing.T) {
	for _, name := range []string{
		"ricapi.e2_control_api_grpc.v1.E2_Control_API",
		"ricapi.e2_control_api_grpc.v1.E2ControlRequest",
		"ricapi.e2_related_apis_common_ies.v1.Cause",
		"ricapi.near_rt_ric_apis_common_ies.v3.GlobalE2NodeId",
	} {
		if _, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// mTLS e TLS 1.3 em todas as rotas, com 401 auditado para quem não tem
// certificado.
func TestSRCS_SEC_CTL_NEAR_RT_1_6_MutualTLS(t *testing.T) {
	c := startCM(t, securityConfig(security.ModeEnforce), nil)
	anon := c.client(t, "")
	for _, route := range []struct{ method, path, body string }{
		{"POST", constants.URLEvaluate, control("MRO", "1", "HOHysteresis", "2")},
		{"POST", constants.URLE2Guidance, control("MRO", "1", "HOHysteresis", "2")},
		{"GET", constants.URLConflicts, ""},
		{"GET", constants.URLTables + cmf.TableParameterGroups, ""},
		{"PUT", constants.URLParameterGroups, "[]"},
		{"POST", constants.URLPMData, "{}"},
	} {
		if code, out := do(t, anon, route.method, c.base+route.path, route.body, ""); code != http.StatusUnauthorized || out["allowed"] != false {
			t.Errorf("%s %s without certificate: %d %v", route.method, route.path, code, out)
		}
	}
	if c.audit.Counts()["authentication_failure"] < 6 {
		t.Fatal("denials not audited", c.audit.Counts())
	}
	if code, out := do(t, c.client(t, mroID), "POST", c.base+constants.URLEvaluate, control("MRO", "1", "HOHysteresis", "2"), ""); code != 200 || out["allowed"] != true {
		t.Fatal(code, out)
	}
	// TLS 1.2 é recusado no handshake.
	old := c.pki.ClientTLS(nil)
	old.MinVersion, old.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	if _, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: old}}).Get(c.base + constants.URLConflicts); err == nil {
		t.Fatal("TLS 1.2 accepted")
	}
}

// Autorização nas APIs E2 Guidance e de avaliação: identidade do
// certificado, operação e escopo.
func TestSRCS_SEC_CTL_NEAR_RT_3C_Authorization(t *testing.T) {
	c := startCM(t, securityConfig(security.ModeEnforce), nil)
	mlb := c.client(t, mlbID)
	for name, tc := range map[string]struct {
		path, body string
		want       int
	}{
		"source spoofing":    {constants.URLEvaluate, control("MRO", "1", "HOMeasurementOffset", "2"), 403},
		"cell outside":       {constants.URLEvaluate, control("MLB", "7", "HOMeasurementOffset", "2"), 403},
		"parameter outside":  {constants.URLEvaluate, control("MLB", "1", "HOHysteresis", "2"), 403},
		"guidance outside":   {constants.URLE2Guidance, control("MLB", "9", "HOMeasurementOffset", "2"), 403},
		"configure not held": {constants.URLParameterGroups, "[]", 403},
		"in scope":           {constants.URLEvaluate, control("MLB", "1", "HOMeasurementOffset", "2"), 200},
	} {
		method := "POST"
		if tc.path == constants.URLParameterGroups {
			method = "PUT"
		}
		if code, _ := do(t, mlb, method, c.base+tc.path, tc.body, ""); code != tc.want {
			t.Errorf("%s: %d, want %d", name, code, tc.want)
		}
	}
	stranger := c.pki.Client(t, "x", "urn:uuid:7d444840-9dc0-41d2-a1b8-3bd7a2b1c3d4")
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: c.pki.ClientTLS(&stranger)}}
	if code, _ := do(t, hc, "POST", c.base+constants.URLEvaluate, control("MLB", "1", "HOMeasurementOffset", "2"), ""); code != 403 {
		t.Fatal("unregistered xApp ID accepted", code)
	}
	counts := c.audit.Counts()
	if counts["identity_mismatch"] != 1 || counts["authorization_failure"] < 5 {
		t.Fatal(counts)
	}
}

// OAuth 2.0 Client Credentials sobre mTLS; token ligado ao certificado.
func TestSRCS_SEC_CTL_NEAR_RT_3_OAuth(t *testing.T) {
	sc := securityConfig(security.ModeEnforce)
	sc.OAuth.Required = true
	c := startCM(t, sc, []byte(oauthKey))
	mro := c.client(t, mroID)
	body := control("MRO", "1", "HOHysteresis", "2")
	if code, _ := do(t, mro, "POST", c.base+constants.URLEvaluate, body, ""); code != http.StatusUnauthorized {
		t.Fatal("request without token accepted", code)
	}
	form := url.Values{"grant_type": {"client_credentials"}, "scope": {security.OpEvaluate}}
	resp, err := mro.PostForm(c.base+constants.URLOAuthToken, form)
	if err != nil {
		t.Fatal(err)
	}
	var tok security.TokenResponse
	_ = json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if resp.StatusCode != 200 || tok.TokenType != "Bearer" || tok.AccessToken == "" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(resp.StatusCode, tok)
	}
	if code, out := do(t, mro, "POST", c.base+constants.URLEvaluate, body, tok.AccessToken); code != 200 || out["allowed"] != true {
		t.Fatal(code, out)
	}
	if code, _ := do(t, mro, "POST", c.base+constants.URLE2Guidance, body, tok.AccessToken); code != http.StatusForbidden {
		t.Fatal("token used beyond its scope", code)
	}
	if code, _ := do(t, c.client(t, mlbID), "POST", c.base+constants.URLEvaluate, control("MLB", "1", "HOMeasurementOffset", "1"), tok.AccessToken); code != http.StatusUnauthorized {
		t.Fatal("token replayed by another xApp", code)
	}
	resp, _ = c.client(t, "").PostForm(c.base+constants.URLOAuthToken, form)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("token issued without client certificate", resp.StatusCode)
	}
	resp.Body.Close()
}

// Validação de faixa e de taxa, com evento de segurança.
func TestSRCS_SEC_CTL_NEAR_RT_18_InputValidation(t *testing.T) {
	sc := securityConfig(security.ModeEnforce)
	sc.Rate = security.RateConfig{PerSecond: 1, Burst: 3}
	c := startCM(t, sc, nil)
	mro := c.client(t, mroID)
	if code, _ := do(t, mro, "POST", c.base+constants.URLEvaluate, control("MRO", "1", "HOHysteresis", "99"), ""); code != 400 {
		t.Fatal("value outside range accepted", code)
	}
	if tableLen(t, c.fw, cmf.TableRecentlyChangedParameters) != 0 {
		t.Fatal("invalid value reached the CM")
	}
	limited := 0
	for i := 0; i < 6; i++ {
		if code, _ := do(t, mro, "POST", c.base+constants.URLEvaluate, control("MRO", "2", "HOTimeToTrigger", "0.1"), ""); code == http.StatusTooManyRequests {
			limited++
		}
	}
	counts := c.audit.Counts()
	if limited == 0 || counts["input_validation_failure"] != 1 || counts["rate_limit_exceeded"] == 0 {
		t.Fatal(limited, counts)
	}
}

// E2 Guidance: indica o conflito, recomenda como alterar a ação e não muda
// o estado do CM; seguir a recomendação resulta em veredito permitido.
func TestRICARCH_9_3_3_1_GuidanceRequestResponse(t *testing.T) {
	c := startCM(t, securityConfig(security.ModeEnforce), nil)
	mro, mlb := c.client(t, mroID), c.client(t, mlbID)
	do(t, mro, "POST", c.base+constants.URLEvaluate, control("MRO", "1", "HOHysteresis", "2"), "")
	do(t, mlb, "POST", c.base+constants.URLEvaluate, control("MLB", "1", "HOMeasurementOffset", "1"), "")
	before := tableLen(t, c.fw, cmf.TableRecentlyChangedParameters)
	signals := len(c.fw.RecentSignals())

	ops := c.client(t, opsID) // Focused: terceiro xApp, sem prioridade
	ask := control("Focused", "1", "HOHysteresis", "4")
	_, first := do(t, ops, "POST", c.base+constants.URLE2Guidance, ask, "")
	_, second := do(t, ops, "POST", c.base+constants.URLE2Guidance, ask, "")
	a, _ := json.Marshal(withoutTimestamps(first))
	b, _ := json.Marshal(withoutTimestamps(second))
	if !bytes.Equal(a, b) || first["allowed"] != false || first["recommendation"] == nil {
		t.Fatalf("guidance:\n%s\n%s", a, b)
	}
	if tableLen(t, c.fw, cmf.TableRecentlyChangedParameters) != before || len(c.fw.RecentSignals()) != signals {
		t.Fatal("guidance changed the CM tables or signals")
	}
	rec := first["recommendation"].(map[string]interface{})
	code, out := do(t, ops, "POST", c.base+constants.URLEvaluate, control("Focused", "1", rec["targetParameter"].(string), rec["targetValue"].(string)), "")
	if code != 200 || out["allowed"] != true {
		t.Fatal("following the recommendation was not admitted", code, out)
	}
}

// E2 Guidance Modification: depois de uma decisão admitida na célula, o
// assinante é notificado.
func TestRICARCH_9_3_3_5_GuidanceModification(t *testing.T) {
	c := startCM(t, securityConfig(security.ModeEnforce), nil)
	got := make(chan procedures.GuidanceNotification, 4)
	cb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var n procedures.GuidanceNotification
		_ = json.NewDecoder(r.Body).Decode(&n)
		got <- n
	}))
	defer cb.Close()
	mlb := c.client(t, mlbID)
	code, out := do(t, mlb, "POST", c.base+constants.URLE2GuidanceSubscriptions, `{"callbackUrl":"`+cb.URL+`","cells":["1"]}`, "")
	if code != http.StatusCreated || out["subscriptionId"] == "" {
		t.Fatal(code, out)
	}
	if code, _ := do(t, mlb, "POST", c.base+constants.URLE2GuidanceSubscriptions, `{"callbackUrl":"`+cb.URL+`","cells":["9"]}`, ""); code != 403 {
		t.Fatal("subscription outside the scope accepted", code)
	}
	do(t, c.client(t, mroID), "POST", c.base+constants.URLEvaluate, control("MRO", "1", "HOHysteresis", "3"), "")
	select {
	case n := <-got:
		if n.Cell != "1" || n.Event != "guidance_modified" || n.SubscriptionID != out["subscriptionId"] {
			t.Fatal(n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no guidance modification")
	}
	do(t, c.client(t, mroID), "POST", c.base+constants.URLEvaluate, control("MRO", "2", "HOHysteresis", "3"), "")
	select {
	case n := <-got:
		t.Fatal("notified for a cell outside the subscription", n)
	case <-time.After(200 * time.Millisecond):
	}
}

// fakeXApp é um xApp de teste que declara suporte ao CMS.
type fakeXApp struct {
	offer  string // oferta que este xApp propõe ("" = aceita qualquer)
	mu     sync.Mutex
	result json.RawMessage
}

func (x *fakeXApp) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch r.URL.Path {
		case "/cms/information", "/cms/processing":
			writeJSONResp(w, map[string]interface{}{"data": map[string]interface{}{"preferred": x.offer, "cell": string(in["cell"])}})
		case "/cms/negotiation/request":
			writeJSONResp(w, map[string]bool{"accept": true})
		case "/cms/negotiation/indication":
			current := string(in["offer"])
			switch {
			case x.offer == "" && current != "null":
				writeJSONResp(w, map[string]bool{"accept": true})
			case x.offer != "" && current == x.offer:
				writeJSONResp(w, map[string]bool{"accept": true})
			default:
				writeJSONResp(w, map[string]json.RawMessage{"offer": json.RawMessage(x.offer)})
			}
		case "/cms/negotiation/response":
			x.mu.Lock()
			x.result = in["agreement"]
			x.mu.Unlock()
			writeJSONResp(w, map[string]interface{}{"result": "success", "agreement": in["agreement"]})
		default:
			http.NotFound(w, r)
		}
	})
}

func writeJSONResp(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func declare(t *testing.T, c *cm, actor, url string, supports ...string) {
	t.Helper()
	body, _ := json.Marshal(map[string]interface{}{"actor": actor, "endpoint": url, "supports": supports})
	if code, out := do(t, c.client(t, ""), "POST", c.base+constants.URLCMSXApps, string(body), ""); code != http.StatusCreated {
		t.Fatal(code, out)
	}
}

// Conflict Mitigation Processing e Information.
func TestRICARCH_9_3_3_6_1_InformationAndProcessing(t *testing.T) {
	c := startCM(t, securityConfig(security.ModePermissive), nil)
	a := httptest.NewServer((&fakeXApp{offer: `{"HOHysteresis":"MRO"}`}).handler(t))
	defer a.Close()
	b := httptest.NewServer((&fakeXApp{}).handler(t))
	defer b.Close()
	declare(t, c, "A", a.URL, procedures.SupportInformation, procedures.SupportProcessing)
	declare(t, c, "B", b.URL, procedures.SupportNegotiation)
	hc := c.client(t, "")
	code, out := do(t, hc, "POST", c.base+constants.URLCMSInformation, `{"kind":"information","cell":"1","actors":["A"]}`, "")
	if code != 200 || len(out["responses"].([]interface{})) != 1 {
		t.Fatal(code, out)
	}
	if code, _ := do(t, hc, "POST", c.base+constants.URLCMSInformation, `{"kind":"processing","cell":"1","actors":["A"]}`, ""); code != 200 {
		t.Fatal("processing", code)
	}
	// B não declarou suporte a Information: o CM não pode pedir.
	if code, _ := do(t, hc, "POST", c.base+constants.URLCMSInformation, `{"kind":"information","cell":"1","actors":["B"]}`, ""); code != 400 {
		t.Fatal("request to an xApp without declared support", code)
	}
}

// Conflict Avoidance Negotiation: acordo registrado e esgotamento de M.
func TestRICARCH_9_3_3_6_2_Negotiation(t *testing.T) {
	c := startCM(t, securityConfig(security.ModePermissive), nil)
	proposer := &fakeXApp{offer: `{"HOHysteresis":"MRO","HOMeasurementOffset":"MLB"}`}
	acceptor := &fakeXApp{}
	stubborn := &fakeXApp{offer: `{"HOHysteresis":"MLB"}`}
	for name, x := range map[string]*fakeXApp{"MRO": proposer, "MLB": acceptor, "Rogue": stubborn} {
		srv := httptest.NewServer(x.handler(t))
		defer srv.Close()
		declare(t, c, name, srv.URL, procedures.SupportNegotiation)
	}
	hc := c.client(t, "")
	code, out := do(t, hc, "POST", c.base+constants.URLCMSNegotiations, `{"cell":"1","actors":["MRO","MLB"],"maxOffers":3}`, "")
	if code != 200 || out["outcome"] != "agreed" || out["negotiationKey"] == "" {
		t.Fatal(code, out)
	}
	if !jsonEq(acceptor.result, []byte(proposer.offer)) {
		t.Fatal("agreement not delivered to the xApps", string(acceptor.result))
	}
	code, rec := do(t, hc, "GET", c.base+constants.URLCMSNegotiations+"?key="+out["negotiationKey"].(string), "", "")
	if code != 200 || rec["outcome"] != "agreed" {
		t.Fatal("agreement not recorded", code, rec)
	}
	code, out = do(t, hc, "POST", c.base+constants.URLCMSNegotiations, `{"cell":"1","actors":["MRO","Rogue"],"maxOffers":4}`, "")
	if code != 200 || out["outcome"] != "no_agreement" || out["offers"].(float64) != 4 {
		t.Fatal("M offers not enforced", code, out)
	}
}

func jsonEq(a, b []byte) bool {
	var x, y interface{}
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}

// withoutTimestamps remove os carimbos de tempo (relógio real) da resposta.
func withoutTimestamps(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		out := map[string]interface{}{}
		for k, val := range x {
			if k != "timestamp" {
				out[k] = withoutTimestamps(val)
			}
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, val := range x {
			out[i] = withoutTimestamps(val)
		}
		return out
	}
	return v
}
