package e2codec

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
)

// Vetores gerados por testdata/gen_vectors.py com o pycrate 0.7.8 e as
// definições ASN.1 dos xApps (xapp-MRO/src/asn1_defs).
func vectors(t *testing.T) map[string][]byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/pycrate_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var hexes map[string]string
	if err := json.Unmarshal(raw, &hexes); err != nil {
		t.Fatal(err)
	}
	out := make(map[string][]byte)
	for k, v := range hexes {
		if out[k], err = hex.DecodeString(v); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestDecodeRCControlMessage(t *testing.T) {
	v := vectors(t)
	long := make([]RANParameter, 0, 59)
	for i := 1; i < 60; i++ {
		long = append(long, RANParameter{ID: uint64(i), Value: int64(i * 1000)})
	}
	for name, want := range map[string][]RANParameter{
		"msg_two":  {{ID: 2, Value: 1500}, {ID: 3, Value: 80}},
		"msg_neg":  {{ID: 1, KeyFlag: true, Value: -3000}},
		"msg_big":  {{ID: 70000, Value: 123456789}, {ID: 4294967295, Value: -129}, {ID: 0, Value: 0}},
		"msg_long": long,
	} {
		got, err := DecodeRCControlMessage(v[name])
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

func TestDecodeRejectsMalformedAndUnsupported(t *testing.T) {
	v := vectors(t)
	good := v["msg_two"]
	for i := 0; i < len(good); i++ {
		if _, err := DecodeRCControlMessage(good[:i]); err == nil {
			t.Errorf("truncated at %d accepted", i)
		}
	}
	if _, err := DecodeRCControlMessage(append(append([]byte(nil), good...), 0)); !errors.Is(err, ErrMalformed) {
		t.Errorf("trailing byte: %v", err)
	}
	structure := append([]byte(nil), good...)
	structure[4] = 0x10 // ranParameter-Structure no primeiro item
	if _, err := DecodeRCControlMessage(structure); !errors.Is(err, ErrUnsupported) {
		t.Errorf("structure: %v", err)
	}
	if _, err := DecodeRCControlMessage([]byte{0x80}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("choice extension: %v", err)
	}
}

func TestEncodeControlRequest(t *testing.T) {
	v := vectors(t)
	base := ControlRequest{RequestorID: 1001, InstanceID: 1, RANFunctionID: 300, CallProcessID: []byte{0, 1},
		Header: v["hdr"], Message: v["msg_two"], AckRequest: AckAbsent}
	for name, c := range map[string]ControlRequest{
		"req":     base,
		"req_ack": func() ControlRequest { c := base; c.AckRequest = Ack; return c }(),
		"req_long": func() ControlRequest {
			c := base
			c.Message, c.AckRequest = v["msg_long"], NoAck
			return c
		}(),
	} {
		got, err := EncodeControlRequest(c)
		if err != nil || !bytes.Equal(got, v[name]) {
			t.Errorf("%s:\n got %x\nwant %x (%v)", name, got, v[name], err)
		}
	}
	if _, err := EncodeControlRequest(ControlRequest{RANFunctionID: 5000, Header: []byte{1}, Message: []byte{1}}); err == nil {
		t.Error("RAN function 5000 accepted")
	}
}

func TestEncodeRCControlMessageMatchesPycrate(t *testing.T) {
	v := vectors(t)
	for _, name := range []string{"msg_two", "msg_neg", "msg_big", "msg_long"} {
		params, err := DecodeRCControlMessage(v[name])
		if err != nil {
			t.Fatal(err)
		}
		got, err := EncodeRCControlMessage(params)
		if err != nil || !bytes.Equal(got, v[name]) {
			t.Errorf("%s:\n got %x\nwant %x (%v)", name, got, v[name], err)
		}
	}
	for _, x := range []int64{0, 127, 128, -128, -129, 32767, -32768, 1 << 40, -(1 << 62)} {
		b, _ := EncodeRCControlMessage([]RANParameter{{ID: 9, Value: x}})
		if got, err := DecodeRCControlMessage(b); err != nil || got[0].Value != x {
			t.Errorf("%d: %+v %v", x, got, err)
		}
	}
}
