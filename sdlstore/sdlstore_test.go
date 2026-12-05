package sdlstore

import (
	"encoding/json"
	"testing"

	"conflict-manager/cmf"
)

// fakeKV imita o SDL: os valores voltam como strings.
type fakeKV map[string]map[string]interface{}

func (f fakeKV) Store(ns, key string, v interface{}) error {
	if f[ns] == nil {
		f[ns] = map[string]interface{}{}
	}
	f[ns][key] = v
	return nil
}

func (f fakeKV) MRead(ns string, keys []string) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	for _, k := range keys {
		if v, ok := f[ns][k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (f fakeKV) ReadAllKeys(ns string) ([]string, error) {
	var ks []string
	for k := range f[ns] {
		ks = append(ks, k)
	}
	return ks, nil
}

func (f fakeKV) Delete(ns string, keys []string) error {
	for _, k := range keys {
		delete(f[ns], k)
	}
	return nil
}

func TestRoundTrip(t *testing.T) {
	kv := fakeKV{}
	db := New(kv, "")
	for _, id := range []string{"10", "2", "1"} {
		if err := db.Store(cmf.TableRecentlyChangedParameters, id, json.RawMessage(`{"id":"`+id+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := kv["conflictmgr.RecentlyChangedParameters"]; !ok {
		t.Fatal("namespace not used")
	}
	recs, err := db.FetchAll(cmf.TableRecentlyChangedParameters)
	if err != nil || len(recs) != 3 || recs[0].RecordID != "1" || recs[2].RecordID != "10" {
		t.Fatalf("%+v %v", recs, err)
	}
	if err := db.Remove(cmf.TableRecentlyChangedParameters, "2"); err != nil {
		t.Fatal(err)
	}
	if err := db.Remove(cmf.TableRecentlyChangedParameters); err != nil {
		t.Fatal(err)
	}
	recs, _ = db.FetchAll(cmf.TableRecentlyChangedParameters)
	if len(recs) != 2 {
		t.Fatalf("%+v", recs)
	}
	kv["conflictmgr.X"] = map[string]interface{}{"1": "not json"}
	if _, err := db.FetchAll("X"); err == nil {
		t.Fatal("invalid JSON accepted")
	}
}

// O framework inteiro roda sem mudanças sobre o adaptador SDL.
func TestFrameworkOnSDL(t *testing.T) {
	fw, err := cmf.New(New(fakeKV{}, "cm"), cmf.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	v, err := fw.EvaluateControl(cmf.ControlMessage{Source: "MRO", TargetParameter: "HOHysteresis", TargetValue: "2", TargetCell: "1"})
	if err != nil || !v.Allowed {
		t.Fatal(v, err)
	}
	v, err = fw.EvaluateControl(cmf.ControlMessage{Source: "MLB", TargetParameter: "HOMeasurementOffset", TargetValue: "1", TargetCell: "1"})
	if err != nil || len(v.Conflicts) != 1 {
		t.Fatal(v, err)
	}
}
