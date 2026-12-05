package csvresults

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPyFloat(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0.0", 1: "1.0", 0.08: "0.08", 1.024: "1.024", 17.140000000000107: "17.140000000000107",
		-22.345850294557692: "-22.345850294557692", 2672.3910647111006: "2672.3910647111006",
		0.09999999999999999: "0.09999999999999999", 1e-5: "1e-05", 0.0001: "0.0001", 1e16: "1e+16",
		1234567890123456.0: "1234567890123456.0", 1.5e-7: "1.5e-07", 100: "100.0", -3: "-3.0",
	} {
		if got := PyFloat(v); got != want {
			t.Errorf("PyFloat(%v) = %q, want %q", v, got, want)
		}
	}
	if PyFloat(math.NaN()) != "nan" || PyFloat(math.Inf(1)) != "inf" || PyFloat(math.Inf(-1)) != "-inf" ||
		PyFloat(math.Copysign(0, -1)) != "-0.0" {
		t.Fatal("special values")
	}
}

func TestNumpyMeanBlocks(t *testing.T) {
	for _, n := range []int{0, 1, 7, 8, 19, 128, 129, 1000} {
		a := make([]float64, n)
		for i := range a {
			a[i] = float64(i%10) / 10
		}
		got := numpyMean(a)
		if n == 0 {
			if !math.IsNaN(got) {
				t.Fatal(got)
			}
			continue
		}
		if math.Abs(got-meanOf(a)) > 1e-12 {
			t.Errorf("n=%d: %v vs %v", n, got, meanOf(a))
		}
	}
}

// reference é um diretório de cenário do repositório suplementar.
type reference struct {
	dir   string
	files map[string]string // kind -> path
	tag   string
}

var refName = regexp.MustCompile(`^(avail|cb|ho|lb|pp|rlf|satis|bs-\d+)_([A-Za-z]{3}_[A-Za-z]{3}_\d+_\d\d-\d\d-\d\d_\d{4})_(\d+)_([A-Za-z]+)\.csv$`)

func loadReference(t *testing.T, dir string) reference {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := reference{dir: dir, files: map[string]string{}}
	for _, e := range ents {
		m := refName.FindStringSubmatch(e.Name())
		if m == nil {
			t.Fatalf("unexpected reference file %s", e.Name())
		}
		r.files[m[1]] = filepath.Join(dir, e.Name())
		r.tag = m[4]
	}
	return r
}

func readRows(t *testing.T, path string) [][]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for _, l := range strings.Split(strings.TrimSuffix(string(b), "\r\n"), "\r\n")[1:] {
		rows = append(rows, strings.Split(l, ","))
	}
	return rows
}

func num(t *testing.T, s string) *float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatal(err)
	}
	return &v
}

// replay alimenta um gravador no modo report com as entradas contidas nos
// arquivos de referência (eventos da RAN, disponibilidade por BS, satisfação
// dos usuários, decisões de cio/hyst/ttt) e devolve os arquivos produzidos por tipo.
func replay(t *testing.T, ref reference, out string) map[string]string {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Directory = out
	cfg.Scenario = filepath.Base(ref.dir)
	cfg.Tag = ref.tag
	cfg.Sampling = SamplingReport
	r, err := New(cfg, WithClock(func() time.Time { return time.Date(2022, 8, 3, 16, 34, 11, 0, time.Local) }))
	if err != nil {
		t.Fatal(err)
	}

	var events []Event
	for _, row := range readRows(t, ref.files["ho"]) {
		events = append(events, Event{Type: EventHandover, Time: num(t, row[0]), PreviousBS: ID(row[1]),
			CurrentBS: ID(row[2]), User: ID(row[3]), ConnSINR: num(t, row[4]), X: num(t, row[5]), Y: num(t, row[6])})
	}
	for _, row := range readRows(t, ref.files["rlf"]) {
		events = append(events, Event{Type: EventRLF, Time: num(t, row[0]), CurrentBS: ID(row[1]), User: ID(row[2]),
			ConnSINR: num(t, row[3]), X: num(t, row[4]), Y: num(t, row[5])})
	}
	for _, row := range readRows(t, ref.files["cb"]) {
		events = append(events, Event{Type: EventCallBlockade, Time: num(t, row[0]), User: ID(row[1]),
			X: num(t, row[2]), Y: num(t, row[3])})
	}
	for i := 0; i < len(events); i += 500 {
		end := i + 500
		if end > len(events) {
			end = len(events)
		}
		if err := r.RecordEvents(events[i:end]); err != nil {
			t.Fatal(err)
		}
	}

	satis := readRows(t, ref.files["satis"])
	bs := map[string][][]string{}
	for k, p := range ref.files {
		if strings.HasPrefix(k, "bs-") {
			bs[strings.TrimPrefix(k, "bs-")] = readRows(t, p)
		}
	}
	for i, srow := range satis {
		s := Sample{Time: num(t, srow[0])}
		if srow[1] != "nan" {
			s.Satisfaction = num(t, srow[1])
		}
		for _, id := range cfg.Cells {
			row := bs[id][i]
			if row[0] != srow[0] {
				t.Fatalf("time mismatch %s/%s", row[0], srow[0])
			}
			// Os parâmetros em vigor: o que o CR Agent deixou passar.
			r.ObserveDecision(id, ParamCIO, row[3])
			r.ObserveDecision(id, ParamHyst, row[4])
			r.ObserveDecision(id, ParamTTT, row[5])
			s.Cells = append(s.Cells, CellSample{ID: ID(id), Availability: num(t, row[2])})
		}
		if err := r.RecordSample(s); err != nil {
			t.Fatal(err)
		}
	}
	info := r.Info()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range info.Files {
		m := refName.FindStringSubmatch(f)
		if m == nil || m[2] != "Wed_Aug_3_16-34-11_2022" || m[3] != "20" || m[4] != ref.tag {
			t.Fatalf("file name %s", f)
		}
		got[m[1]] = filepath.Join(info.Directory, f)
	}
	return got
}

// compare confere os arquivos produzidos contra a referência, byte a byte.
// Linhas lb podem diferir em poucos ulps no máximo maxLbULP vezes: o simulador
// de referência calculou 2 dos seus 3003 valores de lb com outro arredondamento
// (no_CM t=668 s, prio_MLB t=519 s).
func compare(t *testing.T, ref reference, got map[string]string, maxLbULP int) {
	t.Helper()
	if len(got) != len(ref.files) {
		t.Fatalf("%d files, reference has %d", len(got), len(ref.files))
	}
	kinds := make([]string, 0, len(ref.files))
	for k := range ref.files {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	lbULP := 0
	for _, k := range kinds {
		want, err := os.ReadFile(ref.files[k])
		if err != nil {
			t.Fatal(err)
		}
		have, err := os.ReadFile(got[k])
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if string(want) == string(have) {
			continue
		}
		wl, hl := strings.Split(string(want), "\r\n"), strings.Split(string(have), "\r\n")
		if len(wl) != len(hl) {
			t.Errorf("%s: %d lines, reference %d", k, len(hl), len(wl))
			continue
		}
		for i := range wl {
			if wl[i] == hl[i] {
				continue
			}
			if k == "lb" {
				w, h := strings.Split(wl[i], ","), strings.Split(hl[i], ",")
				wv, _ := strconv.ParseFloat(w[1], 64)
				hv, _ := strconv.ParseFloat(h[1], 64)
				if w[0] == h[0] && math.Abs(wv-hv) <= 4*(math.Nextafter(wv, 2)-wv) {
					lbULP++
					continue
				}
			}
			t.Errorf("%s line %d:\n have %s\n want %s", k, i+1, hl[i], wl[i])
			break
		}
	}
	if lbULP > maxLbULP {
		t.Errorf("%d lb rows differ by a few ulps (max %d)", lbULP, maxLbULP)
	}
	if lbULP > 0 {
		t.Logf("%s: %d lb row(s) differ by a few ulps", filepath.Base(ref.dir), lbULP)
	}
}

// Os primeiros 60 s da execução "no_CM" do repositório suplementar
// (testdata/reference, ver testdata/README.md) são reproduzidos exatamente.
func TestReferenceExcerpt(t *testing.T) {
	ref := loadReference(t, filepath.Join("testdata", "reference", "no_CM"))
	compare(t, ref, replay(t, ref, t.TempDir()), 0)
}

// CMF_REFERENCE_RESULTS=<clone>/simulation_results confere os 78 arquivos das
// três execuções (no_CM, prio_MRO, prio_MLB).
func TestReferenceFull(t *testing.T) {
	root := os.Getenv("CMF_REFERENCE_RESULTS")
	if root == "" {
		t.Skip("CMF_REFERENCE_RESULTS not set")
	}
	for _, sc := range []string{"no_CM", "prio_MRO", "prio_MLB"} {
		t.Run(sc, func(t *testing.T) {
			ref := loadReference(t, filepath.Join(root, sc))
			compare(t, ref, replay(t, ref, t.TempDir()), 1)
		})
	}
}

func TestScenarioNames(t *testing.T) {
	for _, c := range []struct {
		mode    string
		prio    []string
		sc, tag string
	}{
		{"disabled", nil, "no_CM", "MROMLB"},
		{"none", []string{"MRO"}, "no_CM", "MROMLB"},
		{"priority", []string{"MRO", "MLB"}, "prio_MRO", "prioMRO"},
		{"priority", []string{"MLB"}, "prio_MLB", "prioMLB"},
	} {
		sc, tag := ScenarioNames(c.mode, c.prio, []string{"MRO", "MLB"})
		if sc != c.sc || tag != c.tag {
			t.Errorf("%v: %s %s", c, sc, tag)
		}
	}
}

func newTestRecorder(t *testing.T, mut func(*Config), clock func() time.Time) *Recorder {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Directory = t.TempDir()
	cfg.Scenario, cfg.Tag = "prio_MRO", "prioMRO"
	cfg.Cells = []string{"1", "2"}
	if mut != nil {
		mut(&cfg)
	}
	r, err := New(cfg, WithClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func fileOf(t *testing.T, r *Recorder, kind string) string {
	t.Helper()
	r.mu.Lock()
	r.flush()
	p := r.files[kind].path
	r.mu.Unlock()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return lf(t, string(b))
}

// lf confere que toda linha termina em "\r\n" e devolve o texto com "\n".
func lf(t *testing.T, s string) string {
	t.Helper()
	if strings.Count(s, "\n") != strings.Count(s, "\r\n") {
		t.Fatalf("row without \\r\\n in %q", s)
	}
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func f(v float64) *float64 { return &v }

func TestTimerSamplingAndDecisions(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 5, 7, 0, time.UTC)
	r := newTestRecorder(t, nil, func() time.Time { return now })
	if r.Info().Files[0] != "avail_Fri_Dec_4_09-05-07_2026_20_prioMRO.csv" {
		t.Fatal(r.Info().Files)
	}
	if err := r.Poll(); err != nil { // nothing reported yet
		t.Fatal(err)
	}
	r.ObserveDecision("1", ParamHyst, "1.5")
	r.ObserveDecision("2", ParamCIO, "3")
	r.ObserveDecision("2", "TxPower", "10")
	r.ObserveDecision("2", ParamTTT, "abc")
	if err := r.RecordSample(Sample{Time: f(99), Cells: []CellSample{{"1", f(0.5)}, {"2", f(1)}},
		UserSatisfaction: []float64{1, 0.5}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Poll(); err != nil {
		t.Fatal(err)
	}
	if got := fileOf(t, r, "avail"); got != "time,availability\n0.0,nan\n1.0,0.75\n" {
		t.Fatalf("%q", got)
	}
	if got := fileOf(t, r, "satis"); got != "time,satisfaction\n0.0,nan\n1.0,0.75\n" {
		t.Fatalf("%q", got)
	}
	if got := fileOf(t, r, "lb"); got != "time,lb ratio\n0.0,nan\n1.0,0.5\n" {
		t.Fatalf("%q", got)
	}
	if got := fileOf(t, r, "bs-1"); got != "time,current bs,availability,cio,hyst,ttt\n0.0,1,nan,0.0,1.0,0.08\n1.0,1,0.5,0.0,1.5,0.08\n" {
		t.Fatalf("%q", got)
	}
	if got := fileOf(t, r, "bs-2"); !strings.HasSuffix(got, "1.0,2,1.0,3.0,1.0,0.08\n") {
		t.Fatalf("%q", got)
	}
}

func TestStartStopsAndRestart(t *testing.T) {
	var mu = make(chan time.Time, 1)
	base := time.Date(2026, 12, 4, 9, 5, 7, 0, time.UTC)
	mu <- base
	clock := func() time.Time { v := <-mu; mu <- v; return v }
	r := newTestRecorder(t, func(c *Config) { c.SampleInterval = 5 * time.Millisecond }, clock)
	r.Start(nil)
	r.Start(nil) // idempotent
	time.Sleep(30 * time.Millisecond)
	if _, err := r.Restart(nil); err == nil {
		t.Fatal("restart in the same second accepted")
	}
	<-mu
	mu <- base.Add(time.Second)
	info, err := r.Restart(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.Files[0], "09-05-08") || len(info.Files) != 9 {
		t.Fatal(info.Files)
	}
	time.Sleep(20 * time.Millisecond)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.SplitN(fileOfClosed(t, info, "avail"), "\n", 3)[1], "0.0,") {
		t.Fatal("new run does not start at 0.0")
	}
	if err := r.RecordSample(Sample{}); err == nil {
		t.Fatal("closed recorder accepted a sample")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func fileOfClosed(t *testing.T, info RunInfo, kind string) string {
	t.Helper()
	for _, f := range info.Files {
		if strings.HasPrefix(f, kind+"_") {
			b, err := os.ReadFile(filepath.Join(info.Directory, f))
			if err != nil {
				t.Fatal(err)
			}
			return lf(t, string(b))
		}
	}
	t.Fatalf("no %s file", kind)
	return ""
}

func TestPingPongRule(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, func(c *Config) { c.Sampling = SamplingReport }, func() time.Time { return now })
	ho := func(tm float64, user, from, to string) Event {
		return Event{Type: EventHandover, Time: f(tm), User: ID(user), PreviousBS: ID(from), CurrentBS: ID(to),
			ConnSINR: f(-3), X: f(1), Y: f(2)}
	}
	if err := r.RecordEvents([]Event{
		ho(1, "7", "1", "2"), ho(1.5, "7", "2", "1"), // ping-pong after 0.5 s
		ho(20, "7", "1", "2"), ho(31, "7", "2", "1"), // back after 11 s: not a ping-pong
		ho(32, "8", "2", "3"), ho(33, "8", "3", "1"), // to a third BS: not a ping-pong
	}); err != nil {
		t.Fatal(err)
	}
	if got := fileOf(t, r, "pp"); got != "time,current bs,user,conn_sinr,x pos,y pos,ho pp time\n1.5,1,7,-3.0,1.0,2.0,0.5\n" {
		t.Fatalf("%q", got)
	}
	if got := strings.Count(fileOf(t, r, "ho"), "\n"); got != 7 {
		t.Fatal(got)
	}
}

func TestInvalidInput(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, func(c *Config) { c.Sampling = SamplingReport }, func() time.Time { return now })
	for _, e := range []Event{
		{Type: "x", User: "1", X: f(0), Y: f(0)},
		{Type: EventCallBlockade, User: "1", X: f(0)},
		{Type: EventCallBlockade, User: "=cmd|x", X: f(0), Y: f(0)},
		{Type: EventCallBlockade, User: "../x", X: f(0), Y: f(0)},
		{Type: EventRLF, User: "1", CurrentBS: "1", X: f(0), Y: f(0)},
		{Type: EventHandover, User: "1", CurrentBS: "1", ConnSINR: f(0), X: f(0), Y: f(0)},
		{Type: EventCallBlockade, Time: f(math.Inf(1)), User: "1", X: f(0), Y: f(0)},
	} {
		if err := r.RecordEvents([]Event{{Type: EventCallBlockade, User: "1", X: f(0), Y: f(0)}, e}); err == nil {
			t.Errorf("accepted %+v", e)
		}
	}
	if got := fileOf(t, r, "cb"); got != "time,user,x pos,y pos\n" {
		t.Fatalf("partial batch written: %q", got)
	}
	for _, s := range []Sample{
		{Cells: []CellSample{{"1", f(1.5)}}},
		{Cells: []CellSample{{"1", nil}}},
		{Cells: []CellSample{{"9", f(0.5)}}},
		{Cells: []CellSample{{"a/b", f(0.5)}}},
		{UserSatisfaction: []float64{math.NaN()}},
	} {
		if err := r.RecordSample(s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	for _, mut := range []func(*Config){
		func(c *Config) { c.Scenario = "../etc" },
		func(c *Config) { c.Cells = []string{"1", "1"} },
		func(c *Config) { c.Sampling = "x" },
		func(c *Config) { c.SampleInterval = 0 },
		func(c *Config) { c.Directory = "" },
	} {
		cfg := DefaultConfig()
		cfg.Directory, cfg.Scenario, cfg.Tag = t.TempDir(), "no_CM", "MROMLB"
		mut(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("accepted %+v", cfg)
		}
	}
}

func TestLearntCells(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, func(c *Config) { c.Cells = nil; c.Sampling = SamplingReport }, func() time.Time { return now })
	if err := r.RecordSample(Sample{Time: f(0), Cells: []CellSample{{"20", f(0.25)}, {"10", f(1)}}}); err != nil {
		t.Fatal(err)
	}
	if got := fileOf(t, r, "bs-20"); got != "time,current bs,availability,cio,hyst,ttt\n0.0,20,0.25,0.0,1.0,0.08\n" {
		t.Fatalf("%q", got)
	}
	if got := fileOf(t, r, "avail"); got != "time,availability\n0.0,0.625\n" {
		t.Fatalf("%q", got)
	}
}

// Linhas de evento sem tempo usam o tempo decorrido da execução.
func TestElapsedTime(t *testing.T) {
	start := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	cur := start
	r := newTestRecorder(t, nil, func() time.Time { return cur })
	cur = start.Add(2500 * time.Millisecond)
	if err := r.RecordEvents([]Event{{Type: EventCallBlockade, User: "3", X: f(1), Y: f(2)}}); err != nil {
		t.Fatal(err)
	}
	if got := fileOf(t, r, "cb"); got != "time,user,x pos,y pos\n2.5,3,1.0,2.0\n" {
		t.Fatalf("%q", got)
	}
}
