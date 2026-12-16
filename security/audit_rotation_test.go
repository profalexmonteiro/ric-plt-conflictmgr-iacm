package security

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock é um relógio de teste seguro para o timer da rotação.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// REQ-SEC-SLM-TESS-11: rotação em intervalos regulares (alinhados a 00:00
// UTC), além da por tamanho, com Keep arquivos anteriores.
func TestAuditTimeRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sec.jsonl")
	clk := &clock{t: time.Date(2026, 12, 16, 22, 0, 0, 0, time.UTC)}
	a, err := newAudit(nil, path, AuditRotation{Every: 24 * time.Hour, Keep: 2}, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ev := func(actor string) { a.Record(Event{Kind: "authorization_failure", Actor: actor, Outcome: "denied"}) }

	ev("d16")
	clk.add(time.Hour + 59*time.Minute) // 23:59: mesmo dia
	ev("d16b")
	clk.add(2 * time.Minute) // 00:01 do dia 17: novo período
	ev("d17")
	clk.add(24 * time.Hour) // dia 18
	ev("d18")
	clk.add(24 * time.Hour) // dia 19: o do dia 16 sai (Keep 2)
	ev("d19")

	want := map[string][]string{"": {"d19"}, ".1": {"d18"}, ".2": {"d17"}}
	for suffix, actors := range want {
		got := lines(t, path+suffix)
		if len(got) != len(actors) || !strings.Contains(got[0], `"actor":"`+actors[0]+`"`) {
			t.Fatalf("%s: %v", path+suffix, got)
		}
		if st, _ := os.Stat(path + suffix); st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: mode %v", suffix, st.Mode())
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatalf(".3 exists: %v", err)
	}
}

// Na virada do período o arquivo fecha mesmo sem eventos; um arquivo vazio
// não é rodado.
func TestAuditTimeRotationWithoutEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sec.jsonl")
	clk := &clock{t: time.Unix(0, 0).Add(59*time.Minute + 59*time.Second + 900*time.Millisecond)}
	a, err := newAudit(nil, path, AuditRotation{Every: time.Hour}, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.Record(Event{Kind: "authorization_failure", Outcome: "denied"})
	clk.add(time.Second) // passa da hora; o timer acorda em ~110 ms
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(path + ".1"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no rotation at the period boundary")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st, _ := os.Stat(path); st.Size() != 0 {
		t.Fatalf("current file has %d bytes", st.Size())
	}
	// Período seguinte sem eventos: o arquivo vazio fica.
	before := lines(t, path+".1")
	clk.add(time.Hour)
	a.mu.Lock()
	a.rotateIfDue(0)
	a.mu.Unlock()
	if got := lines(t, path+".1"); len(got) != len(before) || got[0] != before[0] {
		t.Fatalf("empty file rotated: %v", got)
	}
}

// Reinício do CM depois da virada: o arquivo do período anterior roda na
// abertura. REQ-SEC-SLM-TESS-12: mudança na rotação gera evento; a mesma
// configuração não gera outro.
func TestAuditRestartAndReconfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sec.jsonl")
	day := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	rot := AuditRotation{MaxBytes: 1 << 20, Every: 24 * time.Hour}
	a, err := newAudit(nil, path, rot, func() time.Time { return day })
	if err != nil {
		t.Fatal(err)
	}
	a.Record(Event{Kind: "authorization_failure", Outcome: "denied"})
	a.Close()
	if err := os.Chtimes(path, day, day); err != nil {
		t.Fatal(err)
	}
	if got := lines(t, path); len(got) != 2 || !strings.Contains(got[0], `"kind":"log_rotation_configured"`) ||
		!strings.Contains(got[0], "initial: maxBytes=1048576 every=24h0m0s keep=1") {
		t.Fatalf("first run: %v", got)
	}

	// Mesmo dia, mesma configuração: nem rotação nem evento.
	a, _ = newAudit(nil, path, rot, func() time.Time { return day.Add(time.Hour) })
	a.Close()
	if got := lines(t, path); len(got) != 2 {
		t.Fatalf("same settings: %v", got)
	}
	os.Chtimes(path, day, day)

	// Dia seguinte, configuração nova: roda o do dia 16 e registra a mudança.
	rot.Keep = 3
	a, _ = newAudit(nil, path, rot, func() time.Time { return day.Add(24 * time.Hour) })
	a.Close()
	if got := lines(t, path+".1"); len(got) != 2 {
		t.Fatalf("not rotated on restart: %v", got)
	}
	got := lines(t, path)
	if len(got) != 1 || !strings.Contains(got[0], "from maxBytes=1048576 every=24h0m0s keep=1 to maxBytes=1048576 every=24h0m0s keep=3") {
		t.Fatalf("reconfiguration: %v", got)
	}
	if c := a.Counts()["log_rotation_configured"]; c != 1 {
		t.Fatalf("count %d", c)
	}
}

func TestAuditRotationConfig(t *testing.T) {
	for _, c := range []Config{{AuditRotateSeconds: -1}, {AuditRotateSeconds: 30}, {AuditKeep: -1}, {AuditKeep: 1001}, {AuditMaxBytes: -1}} {
		if err := c.Validate(); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
	c := Config{AuditRotateSeconds: 86400}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if r := c.AuditRotation(); r.Every != 24*time.Hour || r.Keep != 1 || r.MaxBytes != 10<<20 {
		t.Fatalf("%+v", r)
	}
}
