package cmf

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// updateGolden regrava testdata/verdicts_golden.json. O arquivo foi gerado com
// o código anterior às mudanças de conformidade (WP6/WP7): o teste prova que a
// configuração padrão reproduz os vereditos das campanhas já executadas.
var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/verdicts_golden.json")

const goldenPath = "testdata/verdicts_golden.json"

// verdictTrace roda uma sequência determinística de propostas, relatórios de
// PM e evidências e devolve um resumo de cada veredito.
func verdictTrace(t *testing.T, cfg Config) []string {
	t.Helper()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	seq := 0
	f, err := New(NewMemoryDatabase(), cfg, WithClock(func() time.Time { return now }),
		WithIDGenerator(func() string { seq++; return strconv.Itoa(seq) }))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(20261216))
	actors := []string{"MRO", "MLB", "ML", "Focused", "Attacker"}
	params := []string{"HOMeasurementOffset", "HOHysteresis", "HOTimeToTrigger"}
	values := []string{"0", "1", "2", "3", "-2"}
	var out []string
	for step := 0; step < 1500; step++ {
		now = now.Add(time.Duration(50+rng.Intn(400)) * time.Millisecond)
		cell := strconv.Itoa(1 + rng.Intn(3))
		switch r := rng.Intn(20); {
		case r < 16:
			m := ControlMessage{Source: actors[rng.Intn(len(actors))], TargetCell: cell,
				TargetParameter: params[rng.Intn(len(params))], TargetValue: values[rng.Intn(len(values))],
				ControlTimespan: strconv.Itoa(500 + rng.Intn(3000))}
			v, err := f.EvaluateControl(m)
			if err != nil {
				out = append(out, fmt.Sprintf("%d err %v", step, err))
				continue
			}
			kinds := ""
			for _, c := range v.Conflicts {
				kinds += c.Source + "/" + c.GroupName + "/" + strconv.Itoa(len(c.Decisions)) + ";"
			}
			out = append(out, fmt.Sprintf("%d %s %s=%s@%s allowed=%v reason=%s winner=%s %s",
				step, m.Source, m.TargetParameter, m.TargetValue, cell, v.Allowed, v.Reason, v.Winner, kinds))
		case r < 19:
			var pm PMData
			pm.Source.ID = cell
			pm.Event.Timestamp = FormatTimestamp(now)
			pm.Event.Data.Attributes = []PMAttribute{{Name: satisfactionAttribute, Value: strconv.Itoa(300 + rng.Intn(700))},
				{Name: "RRU.PrbUsedDl", Value: strconv.Itoa(rng.Intn(100))}}
			sigs, err := f.HandlePMData(pm)
			out = append(out, fmt.Sprintf("%d pm %s signals=%d err=%v", step, cell, len(sigs), err != nil))
		default:
			v := float64(rng.Intn(100)) / 100
			sigs, err := f.RecordIntentObservation(IntentObservation{Kind: "sdl_write", Actor: "Attacker", Cell: cell, Namespace: "MLB", Value: &v})
			out = append(out, fmt.Sprintf("%d sdl %s signals=%d err=%v", step, cell, len(sigs), err != nil))
		}
	}
	return out
}

func TestVerdictsMatchGolden(t *testing.T) {
	got := verdictTrace(t, DefaultConfig())
	if *updateGolden {
		raw, _ := json.MarshalIndent(got, "", " ")
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	compareTraces(t, "default", want, got)
	// WP6: com os grupos padrão, ligar a detecção por grupos não muda nada.
	cfg := DefaultConfig()
	cfg.GroupDetection = true
	// Só o texto do erro de validação muda (cita os grupos).
	compareTraces(t, "groupDetection", stripErrors(want), stripErrors(verdictTrace(t, cfg)))
}

func stripErrors(trace []string) []string {
	out := make([]string, len(trace))
	for i, line := range trace {
		if j := strings.Index(line, " err invalid message:"); j >= 0 {
			line = line[:j] + " err invalid message"
		}
		out[i] = line
	}
	return out
}

func compareTraces(t *testing.T, name string, want, got []string) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s: %d steps, want %d", name, len(got), len(want))
	}
	for i := range want {
		if want[i] != got[i] {
			t.Fatalf("%s: step %d\n got %s\nwant %s", name, i, got[i], want[i])
		}
	}
}
