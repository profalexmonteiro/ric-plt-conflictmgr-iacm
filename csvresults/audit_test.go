package csvresults

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// manualClock é um relógio controlado pelo teste, seguro para uso concorrente.
type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *manualClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *manualClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// rawFileOf lê o arquivo de um tipo sem descarregar os buffers: a auditoria
// precisa estar no disco logo depois de cada registro.
func rawFileOf(t *testing.T, r *Recorder, kind string) string {
	t.Helper()
	r.mu.Lock()
	cf, ok := r.files[kind]
	r.mu.Unlock()
	if !ok {
		t.Fatalf("no %s file", kind)
	}
	b, err := os.ReadFile(cf.path)
	if err != nil {
		t.Fatal(err)
	}
	return lf(t, string(b))
}

func TestAuditDisabledKeepsReferenceFiles(t *testing.T) {
	r := newTestRecorder(t, nil, time.Now)
	if n := len(r.Info().Files); n != 9 { // 7 de rede + bs-1 + bs-2
		t.Fatalf("%d files", n)
	}
	if err := r.ObserveVerdict(Verdict{Source: "MRO", Allowed: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.ObserveSignal(Signal{Type: "restriction"}); err != nil {
		t.Fatal(err)
	}
	if r.Info().Rows != 0 {
		t.Fatal("audit rows written with Audit off")
	}
}

func TestAuditUsesSimulationTime(t *testing.T) {
	clk := &manualClock{now: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	r := newTestRecorder(t, func(c *Config) { c.Audit = true; c.Sampling = SamplingReport }, clk.Now)
	files := r.Info().Files
	if len(files) != 11 || !strings.HasPrefix(files[9], "verdict_") || !strings.HasPrefix(files[10], "signal_") {
		t.Fatal(files)
	}

	// Antes de a RAN informar o tempo de simulação: nan.
	if err := r.ObserveVerdict(Verdict{Source: "MRO", Cell: "1", Parameter: ParamTTT, Value: "0.16", Allowed: true}); err != nil {
		t.Fatal(err)
	}
	clk.Add(30 * time.Second)
	if err := r.RecordSample(Sample{Time: f(100), Cells: []CellSample{{"1", f(0.5)}, {"2", f(1)}}}); err != nil {
		t.Fatal(err)
	}
	clk.Add(2500 * time.Millisecond)
	if err := r.ObserveVerdict(Verdict{Source: "Attacker", Cell: "2", Parameter: ParamCIO, Value: "6.0",
		Reason: "unregistered_actor", Conflicts: 1}); err != nil {
		t.Fatal(err)
	}
	// Um evento atrasado não faz o relógio recuar.
	if err := r.RecordEvents([]Event{{Type: EventCallBlockade, Time: f(101), User: "7", X: f(0), Y: f(0)}}); err != nil {
		t.Fatal(err)
	}
	if err := r.ObserveSignal(Signal{Type: "restriction", Origin: "CAI", Cell: "2", Source: "IntentAware",
		Actors: []string{"Attacker", "", "ML"}}); err != nil {
		t.Fatal(err)
	}
	want := verdictHeader + "\nnan,MRO,1,HOTimeToTrigger,0.16,1,,,0\n" +
		"102.5,Attacker,2,HOMeasurementOffset,6.0,0,unregistered_actor,,1\n"
	if got := rawFileOf(t, r, kindVerdict); got != want {
		t.Fatalf("%q", got)
	}
	if got := rawFileOf(t, r, kindSignal); got != signalHeader+"\n102.5,restriction,CAI,2,Attacker;ML,IntentAware\n" {
		t.Fatalf("%q", got)
	}

	// Um novo início de execução zera o relógio de simulação.
	clk.Add(time.Second)
	if _, err := r.Restart(nil); err != nil {
		t.Fatal(err)
	}
	if err := r.ObserveVerdict(Verdict{Source: "MLB"}); err != nil {
		t.Fatal(err)
	}
	if got := rawFileOf(t, r, kindVerdict); !strings.HasSuffix(got, "\nnan,MLB,,,,0,,,0\n") {
		t.Fatalf("%q", got)
	}
}

func TestAuditTimerModeAndSanitizing(t *testing.T) {
	clk := &manualClock{now: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	r := newTestRecorder(t, func(c *Config) { c.Audit = true }, clk.Now)
	clk.Add(4 * time.Second)
	if err := r.ObserveVerdict(Verdict{Source: "Att,acker\r\n=1", Cell: "../1", Value: strings.Repeat("9", 200),
		Reason: "a b"}); err != nil {
		t.Fatal(err)
	}
	got := rawFileOf(t, r, kindVerdict)
	line := strings.Split(got, "\n")[1]
	cols := strings.Split(line, ",")
	if len(cols) != 9 || cols[0] != "4.0" || cols[1] != "Att_acker___1" || cols[2] != ".._1" ||
		len(cols[4]) != maxAuditField || cols[6] != "a_b" {
		t.Fatalf("%q", line)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.ObserveVerdict(Verdict{Source: "MRO"}); err != errClosed {
		t.Fatalf("after Close: %v", err)
	}
}
