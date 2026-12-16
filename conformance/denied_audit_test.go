package conformance

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"conflict-manager/constants"
	"conflict-manager/csvresults"
	"conflict-manager/security"
)

// Uma decisão recusada pelo controle de acesso aparece na trilha de auditoria
// como bloqueada, sem chegar ao CMF e sem ser atribuída a um xApp legítimo.
func TestDeniedDecisionsAreAudited(t *testing.T) {
	c := startCM(t, securityConfig(security.ModeEnforce), nil)
	rc := csvresults.DefaultConfig()
	rc.Directory, rc.Scenario, rc.Tag = t.TempDir(), "test", "test"
	rc.Cells, rc.Audit, rc.Sampling = []string{"1"}, true, csvresults.SamplingReport
	rec, err := csvresults.New(rc)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	c.api.Results = rec
	u := c.base + constants.URLEvaluate
	anonymous, mro := c.client(t, ""), c.client(t, mroID)

	for _, x := range []struct {
		hc   *http.Client
		body string
		code int
	}{
		{anonymous, `{"source":"Attacker-r1","cellId":1,"parameterId":1,"value":6.0}`, 401},
		{anonymous, control("MRO", "1", "HOHysteresis", "2"), 401}, // nome de um xApp registrado
		{anonymous, `not json`, 401},
		{mro, control("MLB", "1", "HOMeasurementOffset", "1"), 403}, // source de outro xApp
		{mro, control("MRO", "1", "HOMeasurementOffset", "1"), 403}, // parâmetro fora do escopo
		{mro, control("MRO", "1", "HOHysteresis", "2"), 200},
	} {
		if code, out := do(t, x.hc, "POST", u, x.body, ""); code != x.code {
			t.Fatalf("%s: %d %v", x.body, code, out)
		}
	}
	// Uma leitura recusada não é uma decisão.
	if code, _ := do(t, anonymous, "GET", c.base+constants.URLConflicts, "", ""); code != 401 {
		t.Fatal(code)
	}

	var rows []string
	for _, f := range rec.Info().Files {
		if strings.HasPrefix(f, "verdict_") {
			b, err := os.ReadFile(filepath.Join(rec.Info().Directory, f))
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n")[1:] {
				rows = append(rows, strings.SplitN(strings.TrimSpace(l), ",", 2)[1]) // sem o tempo
			}
		}
	}
	want := []string{
		"Attacker-r1,1,HOMeasurementOffset,6.0,0,authentication_failure,,0",
		"unverified:MRO,1,HOHysteresis,2,0,authentication_failure,,0",
		"MRO,1,HOMeasurementOffset,1,0,identity_mismatch,,0",
		"MRO,1,HOMeasurementOffset,1,0,authorization_failure,,0",
		"MRO,1,HOHysteresis,2,1,,,0",
	}
	if strings.Join(rows, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
}
