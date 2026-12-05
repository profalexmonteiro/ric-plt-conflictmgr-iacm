package procedures

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"conflict-manager/cmf"
	"conflict-manager/constants"
)

type nopLog struct{}

func (nopLog) Info(string, ...interface{})  {}
func (nopLog) Debug(string, ...interface{}) {}
func (nopLog) Warn(string, ...interface{})  {}
func (nopLog) Error(string, ...interface{}) {}

type route struct {
	method string
	h      http.HandlerFunc
}

func newServer(t *testing.T, cr cmf.CRConfig) (*API, map[string]route) {
	t.Helper()
	cfg := cmf.DefaultConfig()
	cfg.CR = cr
	fw, err := cmf.New(cmf.NewMemoryDatabase(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{FW: fw, Log: nopLog{}}
	routes := map[string]route{}
	api.Register(func(p string, h http.HandlerFunc, m string) { routes[m+" "+p] = route{m, h} })
	return api, routes
}

func call(t *testing.T, routes map[string]route, method, path, body string) (int, map[string]interface{}) {
	t.Helper()
	rt, ok := routes[method+" "+path]
	if !ok {
		t.Fatalf("no route %s %s", method, path)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	rt.h(rec, req)
	var out map[string]interface{}
	if rec.Body.Len() > 0 && strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("response %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

// A requisição legada dos xApps NORI continua funcionando (README do O-RAN_CMF_NORI).
func TestLegacyEvaluate(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware, Priority: []string{"MRO"}})
	code, out := call(t, routes, "POST", constants.URLEvaluate, `{"source":"MRO","cellId":20,"parameterId":2,"value":1.5}`)
	if code != 200 || out["allowed"] != true {
		t.Fatalf("%d %v", code, out)
	}
	code, out = call(t, routes, "POST", constants.URLEvaluate, `{"source":"MLB","cellId":20,"parameterId":2,"value":3.0}`)
	if code != 200 || out["allowed"] != false || out["reason"] != "priority" || out["winner"] != "MRO" {
		t.Fatalf("%d %v", code, out)
	}
}

func TestControlMessageFormat(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware})
	body := `{"source":"MRO","command":"Modify","targetParameter":"HOHysteresis","targetValue":"2","targetCell":"7","controlTimespan":"500"}`
	if code, out := call(t, routes, "POST", constants.URLControl, body); code != 200 || out["allowed"] != true || out["recordId"] == nil {
		t.Fatalf("%d %v", code, out)
	}
	// Corpo misto, como o enviado pelos xApps NORI: os campos do CMF prevalecem e os legados são ignorados.
	body = `{"source":"MLB","command":"Modify","targetParameter":"HOMeasurementOffset","targetValue":"1","targetCell":"7","controlTimespan":"500","cellId":7,"parameterId":1,"value":1}`
	code, out := call(t, routes, "POST", constants.URLEvaluate, body)
	if code != 200 || len(out["conflicts"].([]interface{})) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	code, out = call(t, routes, "GET", constants.URLConflicts, "")
	_ = out
	if code != 200 {
		t.Fatal(code)
	}
}

func TestBadRequests(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware})
	for _, b := range []string{
		``, `{`, `[]`, `{"source":"x"}`, `{"source":"x","targetParameter":"p","targetCell":"1"} {}`,
		`{"source":"x","parameterId":"abc","cellId":1}`,
		`{"source":"x","targetParameter":"p","targetCell":"1","controlTimespan":"-5"}`,
		`{"source":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
	} {
		if code, out := call(t, routes, "POST", constants.URLControl, b); code != 400 || out["allowed"] != false {
			t.Errorf("body %.40q: %d %v", b, code, out)
		}
	}
}

func TestPMDataAndTables(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware})
	pm := `{"source":{"name":"CU-UP1","id":"000-000-000"},"event":{"id":"Perf00000001","timestamp":"Tue Dec 31 23:59:59.890 2019","type":"perfStream","data":{"attributes":[{"name":"AverageDLThroughputMbps","value":"12"}]}}}`
	if code, out := call(t, routes, "POST", constants.URLPMData, pm); code != 200 || out["conflicts"] == nil {
		t.Fatalf("%d %v", code, out)
	}
	for _, tb := range []string{cmf.TableRecentlyChangedParameters, cmf.TableParameterGroups,
		cmf.TableRecentlyChangedParameterGroups, cmf.TableRANKPIDegradationOccurences} {
		if code, out := call(t, routes, "GET", constants.URLTables+tb, ""); code != 200 || out["table"] != tb {
			t.Errorf("%s: %d %v", tb, code, out)
		}
	}
}

func TestParameterGroupsEndpoint(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware})
	code, out := call(t, routes, "PUT", constants.URLParameterGroups, `[{"groupName":"G","parameters":[{"changeTarget":"Cell","parameterName":"A"}]}]`)
	if code != 200 || len(out["records"].([]interface{})) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	// O formato de tabela do ICD3 também é aceito.
	code, out = call(t, routes, "PUT", constants.URLParameterGroups,
		`{"table":"ParameterGroups","records":[{"recordId":"0","content":{"groupName":"X","parameters":[]}},{"recordId":"1","content":{"groupName":"Y","parameters":[]}}]}`)
	if code != 200 || len(out["records"].([]interface{})) != 2 {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := call(t, routes, "PUT", constants.URLParameterGroups, `[{"groupName":""}]`); code != 400 {
		t.Fatal(code)
	}
	if code, _ := call(t, routes, "GET", constants.URLParameterGroups, ""); code != 200 {
		t.Fatal(code)
	}
}

func TestGuidanceWithoutValuesIsRejected(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{})
	code, out := call(t, routes, http.MethodPost, constants.URLE2Guidance, `{"transactionID":1,"resourceType":1,"resourceID":9,"paramList":[2,3]}`)
	if code != http.StatusBadRequest || out["allowed"] != false {
		t.Fatal(code, out)
	}
}

func TestIntentModeUsesExistingEvaluateRoute(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware, Priority: []string{"MLB", "MRO"}})
	code, out := call(t, routes, http.MethodPost, constants.URLEvaluate, `{"source":"MLB","cellId":20,"parameterId":1,"value":1}`)
	if code != 200 || out["allowed"] != true {
		t.Fatalf("%d %v", code, out)
	}
	code, out = call(t, routes, http.MethodPost, constants.URLEvaluate, `{"source":"MRO","cellId":20,"parameterId":1,"value":2}`)
	if code != 200 || out["allowed"] != false || out["reason"] != "priority" || out["winner"] != "MLB" {
		t.Fatalf("%d %v", code, out)
	}
}

func TestIntentEvidenceRequiresVerifiedObserver(t *testing.T) {
	api, _ := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware})
	api.IntentObserverURI = "spiffe://ric.example/observer"
	uri, err := url.Parse(api.IntentObserverURI)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		cert *tls.ConnectionState
		want int
	}{
		{"plain", nil, 403},
		{"unverified", &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{URIs: []*url.URL{uri}}}}, 403},
		{"verified", &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{URIs: []*url.URL{uri}}}}}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/ric/v1/cmf/intent/evidence", strings.NewReader(`{"kind":"fault_reproduced","actor":"MRO","cell":"20"}`))
			req.TLS = tc.cert
			w := httptest.NewRecorder()
			api.handleIntentEvidence(w, req)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}
}
