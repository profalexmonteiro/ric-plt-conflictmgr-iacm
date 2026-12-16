package e2control

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	e2v1 "conflict-manager/api/ricapi/e2controlv1"
	ies "conflict-manager/api/ricapi/e2iesv1"
	common "conflict-manager/api/ricapi/ricapiiesv3"
	"conflict-manager/cmf"
	"conflict-manager/csvresults"
	"conflict-manager/e2codec"
	"conflict-manager/internal/testpki"
	"conflict-manager/security"
)

const (
	mroID     = "0b6f3a52-8d0e-4b4f-9a3c-6b1d2f0e7a11"
	focusedID = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	mlbID     = "5c7e9d10-2a3b-4c4d-8e5f-6a7b8c9d0e22"
)

type fakeForwarder struct {
	mu   sync.Mutex
	pdus [][]byte
	ran  []string
	err  error
	// respond, se não nil, faz o papel do E2 Node: recebe o PDU enviado e
	// roda numa goroutine, como a resposta RMR que chega depois do envio.
	respond func(pdu []byte)
}

func (f *fakeForwarder) SendControl(_ context.Context, n Node, pdu []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.pdus = append(f.pdus, pdu)
	f.ran = append(f.ran, n.RanName)
	if f.respond != nil {
		go f.respond(pdu)
	}
	return nil
}

type env struct {
	fw   *cmf.Framework
	fwd  *fakeForwarder
	srv  *Server
	pki  *testpki.PKI
	addr string
}

func start(t *testing.T, mode security.Mode) *env { return startWith(t, mode, nil) }

func startWith(t *testing.T, mode security.Mode, tune func(*Config)) *env {
	t.Helper()
	cfg := cmf.DefaultConfig()
	cfg.CR.Priority = []string{"MRO", "MLB"}
	fw, err := cmf.New(cmf.NewMemoryDatabase(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	guard, err := security.New(security.Config{Mode: mode, Authz: []security.Grant{
		{XAppID: mroID, Actor: "MRO", Operations: []string{security.OpE2Control}, Cells: []string{"*"},
			Parameters: []string{"HOHysteresis", "HOTimeToTrigger"}, E2Nodes: []string{"*"}},
		{XAppID: focusedID, Actor: "Focused", Operations: []string{security.OpE2Control}, Cells: []string{"*"},
			Parameters: []string{"*"}, E2Nodes: []string{"*"}},
		{XAppID: mlbID, Actor: "MLB", Operations: []string{security.OpE2Control}, Cells: []string{"*"},
			Parameters: []string{"HOMeasurementOffset"}, E2Nodes: []string{"1"}},
	}, Ranges: []security.Range{{Parameter: "HOHysteresis", Min: 0, Max: 10}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fwd := &fakeForwarder{}
	c := Config{Nodes: []Node{{GnbID: "1", Cell: "1", RanName: "gnb_1"}, {GnbID: "2", Cell: "2", RanName: "gnb_2"}}}
	if tune != nil {
		tune(&c)
	}
	srv, err := NewServer(fw, guard, fwd, c)
	if err != nil {
		t.Fatal(err)
	}
	pki := testpki.New(t)
	ca, cert, key := pki.WriteFiles(t, t.TempDir(), pki.Server(t))
	g, err := NewGRPCServer(srv, security.TLSFiles{ServerCert: cert, ServerKey: key, ClientCA: ca})
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go g.Serve(lis)
	t.Cleanup(g.Stop)
	return &env{fw: fw, fwd: fwd, srv: srv, pki: pki, addr: lis.Addr().String()}
}

func (e *env) client(t *testing.T, id string) e2v1.E2_Control_APIClient {
	t.Helper()
	var cert *tls.Certificate
	if id != "" {
		c := e.pki.Client(t, "xapp", "urn:uuid:"+id)
		cert = &c
	}
	conn, err := grpc.Dial(e.addr, grpc.WithTransportCredentials(credentials.NewTLS(e.pki.ClientTLS(cert))))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return e2v1.NewE2_Control_APIClient(conn)
}

func gnb(id byte) *common.GlobalE2NodeId {
	return &common.GlobalE2NodeId{NodeType: &common.GlobalE2NodeId_Gnb{Gnb: &common.GlobalE2NodeId_GlobalE2NodeGnbId{
		GlobalGnbId: &common.GlobalGnbId{PlmnIdentity: &common.PlmnIdentity{Value: []byte{0x00, 0xf1, 0x10}},
			GnbIdChoice: &common.GlobalGnbId_GnbId{GnbId: &common.BitString{Value: []byte{0, 0, 0, id}, Len: proto.Uint32(32)}}}}}}
}

func request(t *testing.T, node byte, fn uint32, params ...e2codec.RANParameter) *e2v1.E2ControlInitMsg {
	t.Helper()
	msg, err := e2codec.EncodeRCControlMessage(params)
	if err != nil {
		t.Fatal(err)
	}
	return &e2v1.E2ControlInitMsg{E2ControlRequest: &e2v1.E2ControlRequest{
		ProcedureTransactionId: &common.ProcedureTransactionId{Value: proto.Uint32(7)},
		GlobalE2NodeId:         gnb(node),
		RanFunctionId:          &common.RanFunctionId{Value: proto.Uint32(fn)},
		E2ControlHeader:        &ies.E2ControlHeader{Value: []byte{0x00, 0x02, 0x00, 0x00, 0x01, 0x01, 0x00, 0x01}},
		E2ControlMessage:       &ies.E2ControlMessage{Value: msg},
	}}
}

func appCauseOf(c *ies.Cause) ies.Cause_E2RelatedApiCause_ApplicationLayer {
	return c.GetE2RelatedApiCause().GetApplicationLayer()
}

func records(t *testing.T, fw *cmf.Framework) int {
	td, err := fw.Table(cmf.TableRecentlyChangedParameters)
	if err != nil {
		t.Fatal(err)
	}
	return len(td.Records)
}

// RICAPI-6.2.3.1: Success, Reject (Control conflict) e Failure.
func TestE2ControlProcedure(t *testing.T) {
	e := start(t, security.ModeEnforce)
	ctx := context.Background()
	mro, focused := e.client(t, mroID), e.client(t, focusedID)

	out, err := mro.E2ControlProc(ctx, request(t, 1, 300, e2codec.RANParameter{ID: 2, Value: 1500}, e2codec.RANParameter{ID: 3, Value: 80}))
	if err != nil || out.GetE2ControlSuccess() == nil || out.GetE2ControlSuccess().GetProcedureTransactionId().GetValue() != 7 {
		t.Fatalf("success: %v %v", out, err)
	}
	if len(e.fwd.pdus) != 1 || e.fwd.ran[0] != "gnb_1" || records(t, e.fw) != 2 {
		t.Fatalf("forwarded %d, records %d", len(e.fwd.pdus), records(t, e.fw))
	}

	// Focused muda a histerese em vigor do MRO, que tem prioridade.
	out, err = focused.E2ControlProc(ctx, request(t, 1, 300, e2codec.RANParameter{ID: 1, Value: 2000}, e2codec.RANParameter{ID: 2, Value: 4000}))
	if err != nil || appCauseOf(out.GetE2ControlReject().GetCause()) != ies.Cause_E2RelatedApiCause_CONTROL_CONFLICT {
		t.Fatalf("reject: %v %v", out, err)
	}
	if len(e.fwd.pdus) != 1 || records(t, e.fw) != 2 {
		t.Fatal("rejected control reached the E2 node or was stored (atomicity)")
	}

	e.fwd.err = errors.New("E2 termination unreachable")
	out, err = focused.E2ControlProc(ctx, request(t, 2, 300, e2codec.RANParameter{ID: 1, Value: 2000}))
	if err != nil || appCauseOf(out.GetE2ControlFailure().GetCause()) != ies.Cause_E2RelatedApiCause_E2AP_PROCEDURE_TIMEOUT {
		t.Fatalf("failure: %v %v", out, err)
	}
	if records(t, e.fw) != 2 {
		t.Fatal("decision of a failed control was not revoked")
	}
}

func TestE2ControlRejectsInvalidRequests(t *testing.T) {
	e := start(t, security.ModeEnforce)
	ctx := context.Background()
	mro := e.client(t, mroID)
	hyst := e2codec.RANParameter{ID: 2, Value: 1000}
	out, _ := mro.E2ControlProc(ctx, request(t, 9, 300, hyst))
	if appCauseOf(out.GetE2ControlReject().GetCause()) != ies.Cause_E2RelatedApiCause_GLOBAL_E2_NODE_ID_INVALID {
		t.Fatal(out)
	}
	out, _ = mro.E2ControlProc(ctx, request(t, 1, 2, hyst))
	if appCauseOf(out.GetE2ControlReject().GetCause()) != ies.Cause_E2RelatedApiCause_RAN_FUNCTION_ID_INVALID {
		t.Fatal(out)
	}
	bad := request(t, 1, 300, hyst)
	bad.E2ControlRequest.E2ControlMessage.Value = []byte{0x20, 0x01, 0x00}
	out, _ = mro.E2ControlProc(ctx, bad)
	if out.GetE2ControlReject().GetCause().GetE2RelatedApiCause().GetProtocol() != ies.Cause_E2RelatedApiCause_ABSTRACT_SYNTAX_ERROR_FALSELY_CONSTRUCTED_MESSAGE {
		t.Fatal(out)
	}
	if len(e.fwd.pdus) != 0 {
		t.Fatal("invalid request forwarded")
	}
}

// SEC-CTL-NEAR-RT-3C (E2 Control API procedure) e -18.
func TestE2ControlSecurity(t *testing.T) {
	e := start(t, security.ModeEnforce)
	ctx := context.Background()
	hyst := e2codec.RANParameter{ID: 2, Value: 1000}
	for name, tc := range map[string]struct {
		id   string
		req  *e2v1.E2ControlInitMsg
		want codes.Code
	}{
		"no certificate":      {"", request(t, 1, 300, hyst), codes.Unauthenticated},
		"unregistered xApp":   {"7d444840-9dc0-41d2-a1b8-3bd7a2b1c3d4", request(t, 1, 300, hyst), codes.PermissionDenied},
		"parameter outside":   {mlbID, request(t, 1, 300, hyst), codes.PermissionDenied},
		"E2 node outside":     {mlbID, request(t, 2, 300, e2codec.RANParameter{ID: 1, Value: 1000}), codes.PermissionDenied},
		"value outside range": {mroID, request(t, 1, 300, e2codec.RANParameter{ID: 2, Value: 11000}), codes.InvalidArgument},
	} {
		_, err := e.client(t, tc.id).E2ControlProc(ctx, tc.req)
		if status.Code(err) != tc.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(e.fwd.pdus) != 0 {
		t.Fatal("unauthorized control forwarded")
	}
}

// Modo off sem TLS: o nome vem do metadado, como no testbed atual.
func TestE2ControlOffModeWithoutTLS(t *testing.T) {
	fw, _ := cmf.New(cmf.NewMemoryDatabase(), cmf.DefaultConfig())
	guard, _ := security.New(security.Config{}, nil, nil)
	fwd := &fakeForwarder{}
	srv, _ := NewServer(fw, guard, fwd, Config{})
	g, err := NewGRPCServer(srv, security.TLSFiles{})
	if err != nil {
		t.Fatal(err)
	}
	lis, _ := net.Listen("tcp", "127.0.0.1:0")
	go g.Serve(lis)
	defer g.Stop()
	conn, err := grpc.Dial(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := e2v1.NewE2_Control_APIClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.E2ControlProc(ctx, request(t, 5, 300, e2codec.RANParameter{ID: 2, Value: 1000})); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
	out, err := c.E2ControlProc(metadata.AppendToOutgoingContext(ctx, SourceMetadata, "MRO"), request(t, 5, 300, e2codec.RANParameter{ID: 2, Value: 1000}))
	if err != nil || out.GetE2ControlSuccess() == nil || len(fwd.pdus) != 1 {
		t.Fatal(out, err)
	}
	td, _ := fw.Table(cmf.TableRecentlyChangedParameters)
	if len(td.Records) != 1 {
		t.Fatal(td)
	}
	guardOn, _ := security.New(security.Config{Mode: security.ModeEnforce}, nil, nil)
	srv.Guard = guardOn
	if _, err := NewGRPCServer(srv, security.TLSFiles{}); err == nil {
		t.Fatal("enforce mode without TLS accepted")
	}
}

// requestIDOf lê o RICrequestID (primeiro IE) de um RICcontrolRequest
// codificado por e2codec.EncodeControlRequest.
func requestIDOf(t *testing.T, pdu []byte) (uint16, uint16) {
	t.Helper()
	i := 3 // extensão+escolha, procedureCode, criticalidade
	if pdu[i]&0x80 != 0 {
		i++ // comprimento em dois octetos
	}
	i++ // fim do comprimento
	// corpo: extensão, nº de IEs (2), id (2), criticalidade, comprimento (1), extensão
	i += 1 + 2
	if id := uint16(pdu[i])<<8 | uint16(pdu[i+1]); id != 29 {
		t.Fatalf("first IE is %d, not RICrequestID", id)
	}
	i += 2 + 1 + 1 + 1
	return uint16(pdu[i])<<8 | uint16(pdu[i+1]), uint16(pdu[i+2])<<8 | uint16(pdu[i+3])
}

// RICAPI-6.2.3.1.2 com awaitAck: Success só depois do RIC CONTROL
// ACKNOWLEDGE do E2 Node; RIC CONTROL FAILURE e falta de resposta viram E2
// CONTROL (Failure) e revogam a decisão no CM.
func TestE2ControlAwaitsE2NodeResponse(t *testing.T) {
	e := startWith(t, security.ModeEnforce, func(c *Config) { c.AwaitAck = true; c.AckTimeoutMs = 300 })
	ctx := context.Background()
	mro := e.client(t, mroID)
	reply := func(r e2codec.ControlResponse) func([]byte) {
		return func(pdu []byte) {
			r.RequestorID, r.InstanceID = requestIDOf(t, pdu)
			r.RANFunctionID = 300
			if !e.srv.HandleResponse(r) {
				t.Errorf("response %+v not matched to a pending request", r)
			}
		}
	}

	// Acknowledge com RICcontrolOutcome: Success com o E2ControlOutcome.
	e.fwd.respond = reply(e2codec.ControlResponse{Success: true, Outcome: []byte{0xaa}})
	out, err := mro.E2ControlProc(ctx, request(t, 1, 300, e2codec.RANParameter{ID: 2, Value: 1500}))
	if err != nil || string(out.GetE2ControlSuccess().GetE2ControlOutcome().GetValue()) != "\xaa" {
		t.Fatalf("ack: %v %v", out, err)
	}
	if records(t, e.fw) != 1 {
		t.Fatal("acknowledged control not kept")
	}

	// Failure do E2 Node: causa E2AP repassada, decisão revogada.
	e.fwd.respond = reply(e2codec.ControlResponse{Cause: &e2codec.Cause{Group: e2codec.CauseRICrequest, Value: 11}})
	out, err = mro.E2ControlProc(ctx, request(t, 2, 300, e2codec.RANParameter{ID: 2, Value: 1500}))
	if err != nil || out.GetE2ControlFailure().GetCause().GetE2ApCause().GetRicRequest() != ies.Cause_E2ApCause_CONTROL_FAILED_TO_EXECUTE {
		t.Fatalf("node failure: %v %v", out, err)
	}
	if records(t, e.fw) != 1 {
		t.Fatal("decision of a control refused by the E2 node was not revoked")
	}

	// Sem resposta: Failure E2AP_PROCEDURE_TIMEOUT depois de ackTimeoutMs.
	e.fwd.respond = nil
	began := time.Now()
	out, err = mro.E2ControlProc(ctx, request(t, 2, 300, e2codec.RANParameter{ID: 3, Value: 80}))
	if err != nil || appCauseOf(out.GetE2ControlFailure().GetCause()) != ies.Cause_E2RelatedApiCause_E2AP_PROCEDURE_TIMEOUT {
		t.Fatalf("timeout: %v %v", out, err)
	}
	if d := time.Since(began); d < 250*time.Millisecond || d > 2*time.Second {
		t.Fatalf("waited %v, want about 300 ms", d)
	}
	if records(t, e.fw) != 1 {
		t.Fatal("decision of an unanswered control was not revoked")
	}
	// A resposta atrasada não casa com nada.
	req, inst := requestIDOf(t, e.fwd.pdus[len(e.fwd.pdus)-1])
	if e.srv.HandleResponse(e2codec.ControlResponse{Success: true, RequestorID: req, InstanceID: inst}) {
		t.Fatal("late response matched")
	}
	// Outro requestor (um xApp que controla direto) é ignorado.
	if e.srv.HandleResponse(e2codec.ControlResponse{Success: true, RequestorID: req + 1, InstanceID: inst}) {
		t.Fatal("response of another requestor matched")
	}

	// noAck pedido pelo xApp: Success na entrega, sem esperar.
	r := request(t, 1, 300, e2codec.RANParameter{ID: 3, Value: 80})
	noAck := ies.E2ControlAckRequest_E2_CONTROL_ACK_REQUEST_NO_ACK
	r.E2ControlRequest.E2ControlAckRequest = &noAck
	began = time.Now()
	out, err = mro.E2ControlProc(ctx, r)
	if err != nil || out.GetE2ControlSuccess() == nil || time.Since(began) > 200*time.Millisecond {
		t.Fatalf("noAck: %v %v after %v", out, err, time.Since(began))
	}
}

// Com awaitAck, os ricInstanceID saem do bloco das rotas exatas; com o bloco
// todo esperando resposta, o pedido seguinte recebe Failure (overload).
func TestE2ControlAckInstancePool(t *testing.T) {
	e := startWith(t, security.ModeEnforce, func(c *Config) {
		c.AwaitAck, c.AckTimeoutMs, c.AckInstanceBase, c.AckInstances = true, 500, 65534, 2
	})
	if got := e.srv.Config().AckInstanceIDs(); len(got) != 2 || got[0] != 65534 || got[1] != 65535 {
		t.Fatalf("AckInstanceIDs = %v", got)
	}
	if _, err := NewServer(e.fw, nil, e.fwd, Config{AckInstanceBase: 65535, AckInstances: 2}); err == nil {
		t.Fatal("block beyond 65535 accepted")
	}
	mro := e.client(t, mroID)
	var wg sync.WaitGroup
	for _, node := range []byte{1, 2} { // ninguém responde: os dois IDs ficam ocupados
		wg.Add(1)
		go func(node byte) {
			defer wg.Done()
			mro.E2ControlProc(context.Background(), request(t, node, 300, e2codec.RANParameter{ID: 3, Value: 80}))
		}(node)
	}
	time.Sleep(150 * time.Millisecond)
	out, err := mro.E2ControlProc(context.Background(), request(t, 1, 300, e2codec.RANParameter{ID: 2, Value: 1000}))
	if err != nil || out.GetE2ControlFailure().GetCause().GetE2RelatedApiCause().GetMisc() != ies.Cause_E2RelatedApiCause_CONTROL_PROCESSING_OVERLOAD {
		t.Fatalf("exhausted pool: %v %v", out, err)
	}
	wg.Wait()
	for _, pdu := range e.fwd.pdus {
		if _, inst := requestIDOf(t, pdu); inst < 65534 {
			t.Fatalf("instance %d outside the block", inst)
		}
	}
}

type fakeRecorder struct {
	mu        sync.Mutex
	verdicts  []csvresults.Verdict
	decisions []string
	err       error
}

func (r *fakeRecorder) ObserveVerdict(v csvresults.Verdict) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.verdicts = append(r.verdicts, v)
	return r.err
}

func (r *fakeRecorder) ObserveDecision(cell, parameter, value string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.decisions = append(r.decisions, cell+" "+parameter+"="+value)
}

// Todo veredito vai para a trilha de auditoria; só os controles com Success
// mudam os parâmetros em vigor.
func TestE2ControlRecordsVerdicts(t *testing.T) {
	e := startWith(t, security.ModeEnforce, func(c *Config) { c.AwaitAck = true; c.AckTimeoutMs = 300 })
	rec := &fakeRecorder{}
	var failures int
	e.srv.Results, e.srv.OnError = rec, func(error) { failures++ }
	ctx := context.Background()
	mro, focused := e.client(t, mroID), e.client(t, focusedID)
	reply := func(success bool) func([]byte) {
		return func(pdu []byte) {
			r := e2codec.ControlResponse{Success: success, RANFunctionID: 300}
			r.RequestorID, r.InstanceID = requestIDOf(t, pdu)
			e.srv.HandleResponse(r)
		}
	}
	check := func(step string, nv, nd int) {
		t.Helper()
		if len(rec.verdicts) != nv || len(rec.decisions) != nd {
			t.Fatalf("%s: verdicts %+v, decisions %v", step, rec.verdicts, rec.decisions)
		}
	}

	e.fwd.respond = reply(true)
	if out, err := mro.E2ControlProc(ctx, request(t, 1, 300, e2codec.RANParameter{ID: 2, Value: 1500}, e2codec.RANParameter{ID: 3, Value: 80})); err != nil || out.GetE2ControlSuccess() == nil {
		t.Fatalf("success: %v %v", out, err)
	}
	check("success", 2, 2)
	if v := rec.verdicts[0]; v.Source != "MRO" || v.Cell != "1" || v.Parameter != "HOHysteresis" || v.Value != "1.5" || !v.Allowed {
		t.Fatalf("verdict %+v", v)
	}
	if rec.decisions[1] != "1 HOTimeToTrigger=0.08" {
		t.Fatal(rec.decisions)
	}

	// Recusa por conflito: os dois parâmetros bloqueados, nada em vigor.
	if out, err := focused.E2ControlProc(ctx, request(t, 1, 300, e2codec.RANParameter{ID: 1, Value: 2000}, e2codec.RANParameter{ID: 2, Value: 4000})); err != nil || out.GetE2ControlReject() == nil {
		t.Fatalf("reject: %v %v", out, err)
	}
	check("reject", 4, 2)
	if a, b := rec.verdicts[2], rec.verdicts[3]; a.Allowed || b.Allowed || a.Reason != "rolled_back:1" || b.Reason == "" || b.Winner != "MRO" || b.Conflicts == 0 {
		t.Fatalf("verdicts %+v %+v", a, b)
	}

	// Failure do E2 Node: o CM permitiu, mas o valor não entrou em vigor.
	e.fwd.respond = reply(false)
	if out, err := mro.E2ControlProc(ctx, request(t, 2, 300, e2codec.RANParameter{ID: 2, Value: 1500})); err != nil || out.GetE2ControlFailure() == nil {
		t.Fatalf("failure: %v %v", out, err)
	}
	check("failure", 5, 2)
	if !rec.verdicts[4].Allowed {
		t.Fatalf("verdict %+v", rec.verdicts[4])
	}

	// Uma falha de gravação é relatada e não derruba o controle.
	e.fwd.respond, rec.err = reply(true), errors.New("disk full")
	if out, err := mro.E2ControlProc(ctx, request(t, 2, 300, e2codec.RANParameter{ID: 3, Value: 80})); err != nil || out.GetE2ControlSuccess() == nil {
		t.Fatalf("recording failure: %v %v", out, err)
	}
	check("recording failure", 6, 3)
	if failures != 1 {
		t.Fatalf("%d failures reported", failures)
	}
}
