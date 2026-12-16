package e2codec

import (
	"encoding/hex"
	"errors"
	"reflect"
	"testing"
)

// Respostas capturadas do e2sim com patches/e2sim/0001-ric-control-ack-aper.patch
// (O-RAN_IACM_NORI), o E2 Node do ns-3: RICrequestID 2048/65535, função 300
// (Acknowledge) e 4095 (Failure ran-function-id-invalid).
const (
	e2simAck  = "20040012000002001d0005000800ffff00050002012c"
	e2simFail = "40040018000003001d0005000800ffff000500020fff000140020000"
)

func TestDecodeControlResponse(t *testing.T) {
	v := vectors(t)
	hx := func(s string) []byte {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	base := ControlResponse{RequestorID: 2048, InstanceID: 103, RANFunctionID: 300}
	with := func(f func(*ControlResponse)) ControlResponse { c := base; f(&c); return c }
	for name, tc := range map[string]struct {
		in   []byte
		want ControlResponse
	}{
		"ack": {v["ack"], with(func(c *ControlResponse) { c.Success = true })},
		"ack_full": {v["ack_full"], with(func(c *ControlResponse) {
			c.Success, c.CallProcessID, c.Outcome = true, []byte{0, 1}, []byte{0xaa, 0xbb, 0xcc}
		})},
		"fail_ricrequest": {v["fail_ricrequest"], with(func(c *ControlResponse) {
			c.CallProcessID, c.Cause = []byte{0, 1}, &Cause{CauseRICrequest, 11}
		})},
		"fail_e2node": {v["fail_e2node"], with(func(c *ControlResponse) { c.Cause = &Cause{CauseE2node, 0} })},
		"fail_misc": {v["fail_misc"], with(func(c *ControlResponse) {
			c.Outcome, c.Cause = []byte{0xaa, 0xbb, 0xcc}, &Cause{CauseMisc, 3}
		})},
		"fail_protocol": {v["fail_protocol"], with(func(c *ControlResponse) { c.Cause = &Cause{CauseProtocol, 5} })},
		"e2sim_ack":     {hx(e2simAck), ControlResponse{Success: true, RequestorID: 2048, InstanceID: 65535, RANFunctionID: 300}},
		"e2sim_fail": {hx(e2simFail), ControlResponse{RequestorID: 2048, InstanceID: 65535, RANFunctionID: 4095,
			Cause: &Cause{CauseRICrequest, 0}}},
	} {
		got, err := DecodeControlResponse(tc.in)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v (cause %+v), %v; want %+v (cause %+v)", name, got, got.Cause, err, tc.want, tc.want.Cause)
		}
	}
}

func TestDecodeControlResponseRejects(t *testing.T) {
	v := vectors(t)
	// Um RIC Control Request não é resposta.
	if _, err := DecodeControlResponse(v["req"]); !errors.Is(err, ErrNotControlResponse) {
		t.Errorf("request accepted as response: %v", err)
	}
	for _, name := range []string{"ack_full", "fail_ricrequest"} {
		good := v[name]
		for i := 0; i < len(good); i++ {
			if _, err := DecodeControlResponse(good[:i]); err == nil {
				t.Errorf("%s truncated at %d accepted", name, i)
			}
		}
	}
}
