package procedures

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"conflict-manager/cmf"
	"conflict-manager/constants"
	"conflict-manager/csvresults"
)

func newResultsServer(t *testing.T) (*API, map[string]route) {
	t.Helper()
	cfg := cmf.DefaultConfig()
	cfg.CR = cmf.CRConfig{Mode: cmf.ModeIntentAware, Priority: []string{"MRO"}}
	fw, err := cmf.New(cmf.NewMemoryDatabase(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	rc := csvresults.DefaultConfig()
	rc.Directory = t.TempDir()
	rc.Scenario, rc.Tag = csvresults.ScenarioNames(cmf.ModeIntentAware, nil, nil)
	rc.Cells = []string{"20", "21"}
	rc.Sampling = csvresults.SamplingReport
	rec, err := csvresults.New(rc, csvresults.WithClock(func() time.Time { return time.Date(2022, 8, 3, 17, 49, 53, 0, time.Local) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rec.Close() })
	api := &API{FW: fw, Log: nopLog{}, Results: rec}
	routes := map[string]route{}
	api.Register(func(p string, h http.HandlerFunc, m string) { routes[m+" "+p] = route{m, h} })
	return api, routes
}

func readResult(t *testing.T, api *API, prefix string) string {
	t.Helper()
	info := api.Results.Info()
	for _, f := range info.Files {
		if strings.HasPrefix(f, prefix+"_") {
			b, err := os.ReadFile(filepath.Join(info.Directory, f))
			if err != nil {
				t.Fatal(err)
			}
			return strings.ReplaceAll(string(b), "\r\n", "\n")
		}
	}
	t.Fatalf("no %s file in %v", prefix, info.Files)
	return ""
}

// Os arquivos bs trazem as decisões que o CR Agent deixou passar, não as bloqueadas.
func TestResultsFollowAllowedDecisions(t *testing.T) {
	api, routes := newResultsServer(t)
	if code, out := call(t, routes, "GET", constants.URLResults, ""); code != 200 || out["scenario"] != "intent_aware_origin_cmf" ||
		!strings.HasSuffix(out["directory"].(string), "intent_aware_origin_cmf") || len(out["files"].([]interface{})) != 9 {
		t.Fatalf("%d %v", code, out)
	}
	if !strings.Contains(strings.Join(api.Results.Info().Files, " "), "bs-20_Wed_Aug_3_17-49-53_2022_20_intentAware.csv") {
		t.Fatal(api.Results.Info().Files)
	}
	call(t, routes, "POST", constants.URLEvaluate, `{"source":"MRO","cellId":20,"parameterId":2,"value":1.5}`)
	if _, out := call(t, routes, "POST", constants.URLEvaluate, `{"source":"MLB","cellId":20,"parameterId":2,"value":3.0}`); out["allowed"] != false {
		t.Fatal(out)
	}
	call(t, routes, "POST", constants.URLControl,
		`{"source":"MLB","targetParameter":"HOMeasurementOffset","targetValue":"2.5","targetCell":"21"}`)
	if code, out := call(t, routes, "POST", constants.URLResultsSamples,
		`{"time":150.0,"cells":[{"id":20,"availability":0.16},{"id":"21","availability":1}],"satisfaction":0.9}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if got := readResult(t, api, "bs-20"); got != "time,current bs,availability,cio,hyst,ttt\n150.0,20,0.16,0.0,1.5,0.08\n" {
		t.Fatalf("%q", got)
	}
	if got := readResult(t, api, "bs-21"); !strings.HasSuffix(got, "150.0,21,1.0,2.5,1.0,0.08\n") {
		t.Fatalf("%q", got)
	}
	if got := readResult(t, api, "satis"); got != "time,satisfaction\n150.0,0.9\n" {
		t.Fatalf("%q", got)
	}
}

func TestResultsEvents(t *testing.T) {
	api, routes := newResultsServer(t)
	ho := `{"type":"handover","time":17.18,"user":16,"previousBs":9,"currentBs":13,"connSinr":-19.5,"x":2940.1,"y":501.5}`
	back := `{"type":"handover","time":17.24,"user":16,"previousBs":13,"currentBs":9,"connSinr":-20.25,"x":2940.3,"y":501.6}`
	for _, body := range []string{ho, `{"events":[` + back + `]}`,
		`[{"type":"rlf","time":18.24,"user":351,"currentBs":11,"connSinr":-17.4,"x":-924.75,"y":-1068.5},` +
			`{"type":"callBlockade","time":19.25,"user":258,"x":2672.5,"y":126.75}]`} {
		if code, out := call(t, routes, "POST", constants.URLResultsEvents, body); code != 200 {
			t.Fatalf("%s: %d %v", body, code, out)
		}
	}
	t1, t0 := 17.24, 17.18 // float64 subtraction, as in the simulator (not exact constants)
	if got := readResult(t, api, "pp"); got != "time,current bs,user,conn_sinr,x pos,y pos,ho pp time\n17.24,9,16,-20.25,2940.3,501.6,"+
		csvresults.PyFloat(t1-t0)+"\n" {
		t.Fatalf("%q", got)
	}
	if got := readResult(t, api, "rlf"); got != "time,current bs,user,conn_sinr,x pos,y pos\n18.24,11,351,-17.4,-924.75,-1068.5\n" {
		t.Fatalf("%q", got)
	}
	if got := readResult(t, api, "cb"); got != "time,user,x pos,y pos\n19.25,258,2672.5,126.75\n" {
		t.Fatalf("%q", got)
	}
	for _, body := range []string{`{`, `[{"type":"x"}]`, `{"type":"rlf","user":1}`, `[{"type":"callBlockade","user":1.5,"x":0,"y":0}]`} {
		if code, _ := call(t, routes, "POST", constants.URLResultsEvents, body); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := call(t, routes, "POST", constants.URLResultsSamples, `{"cells":[{"id":99,"availability":0.5}]}`); code != 400 {
		t.Fatal(code)
	}
	if code, _ := call(t, routes, "POST", constants.URLResultsRestart, ""); code != 400 {
		t.Fatal("restart within the same second accepted", code)
	}
}

func TestResultsDisabled(t *testing.T) {
	_, routes := newServer(t, cmf.CRConfig{Mode: cmf.ModeIntentAware})
	if _, ok := routes["GET "+constants.URLResults]; ok {
		t.Fatal("results routes registered without a recorder")
	}
}

func TestEvaluateWritesAuditTrail(t *testing.T) {
	cfg := cmf.DefaultConfig()
	cfg.CR = cmf.CRConfig{Mode: cmf.ModeIntentAware, Priority: []string{"MLB", "MRO"}}
	fw, err := cmf.New(cmf.NewMemoryDatabase(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	rc := csvresults.DefaultConfig()
	rc.Directory = t.TempDir()
	rc.Scenario, rc.Tag = csvresults.ScenarioNames(cmf.ModeIntentAware, nil, nil)
	rc.Cells = []string{"20"}
	rc.Audit = true
	rec, err := csvresults.New(rc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rec.Close() })
	api := &API{FW: fw, Log: nopLog{}, Results: rec}
	routes := map[string]route{}
	api.Register(func(p string, h http.HandlerFunc, m string) { routes[m+" "+p] = route{m, h} })

	for _, body := range []string{
		`{"source":"MLB","cellId":20,"parameterId":1,"value":1}`,
		`{"source":"MRO","cellId":20,"parameterId":1,"value":2}`,
		`{"source":"Attacker","cellId":20,"parameterId":1,"value":6}`,
	} {
		if code, out := call(t, routes, http.MethodPost, constants.URLEvaluate, body); code != 200 {
			t.Fatalf("%d %v", code, out)
		}
	}
	info := rec.Info()
	var verdicts string
	for _, f := range info.Files {
		if strings.HasPrefix(f, "verdict_") {
			b, err := os.ReadFile(filepath.Join(info.Directory, f))
			if err != nil {
				t.Fatal(err)
			}
			verdicts = strings.ReplaceAll(string(b), "\r\n", "\n")
		}
	}
	rows := strings.Split(strings.TrimSuffix(verdicts, "\n"), "\n")
	if len(rows) != 4 {
		t.Fatalf("%q", verdicts)
	}
	for i, want := range []string{",MLB,20,HOMeasurementOffset,1,1,,,0", ",MRO,20,HOMeasurementOffset,2,0,priority,MLB,1",
		",Attacker,20,HOMeasurementOffset,6,0,unregistered_actor,,"} {
		if !strings.Contains(rows[i+1], want) {
			t.Fatalf("row %d: %q, want %q", i+1, rows[i+1], want)
		}
	}
}
