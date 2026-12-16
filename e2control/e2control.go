// Package e2control implementa a E2_Control_API da RICAPI R005 v03.00
// (§6.2.3.1, .proto da §6.3.4.2.2.3) com imposição do veredito do CM (WP7).
//
// Ao receber E2 CONTROL (Request), a plataforma (§6.2.3.1.2):
//
//  1. autentica e autoriza o xApp (SRCS SEC-CTL-NEAR-RT-3C, "E2 Control API
//     procedure": só xApps autorizados, num escopo de E2 Nodes e funções);
//  2. decodifica o E2SM-RC Control Message e avalia os parâmetros de forma
//     atômica no CM; um conflito resulta em E2 CONTROL (Reject) com a causa
//     CONTROL_CONFLICT (§6.3.3.4a);
//  3. admitido o controle, inicia o RIC Control E2AP com o E2 Node. Com
//     awaitAck, espera o RIC CONTROL ACKNOWLEDGE/FAILURE do E2 Node, casado
//     pelo RICrequestID (HandleResponse), e responde E2 CONTROL (Success) só
//     depois do Acknowledge; Failure do E2 Node, tempo esgotado ou falha de
//     envio resultam em E2 CONTROL (Failure) e na revogação, no CM, das
//     decisões admitidas. Sem awaitAck, ou se o xApp pedir noAck, Success
//     significa "entregue ao E2 Termination".
//
// O xApp não fala mais com o E2 Termination para controlar: quem envia o RIC
// Control é o CM. Fechar o caminho direto (rmr_rts dos xApps) depende da
// implantação: ver docs/conformidade/README.md (Limitações).
package e2control

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	e2v1 "conflict-manager/api/ricapi/e2controlv1"
	ies "conflict-manager/api/ricapi/e2iesv1"
	common "conflict-manager/api/ricapi/ricapiiesv3"
	"conflict-manager/cmf"
	"conflict-manager/csvresults"
	"conflict-manager/e2codec"
	"conflict-manager/security"
)

// Node associa um E2 Node (gNB ID) à célula do CM e ao nome RAN usado pelo
// RMR (MEID).
type Node struct {
	GnbID   string `json:"gnbId"` // valor decimal do gNB ID (BitString)
	Cell    string `json:"cell"`
	RanName string `json:"ranName"`
}

// Parameter mapeia um RAN Parameter ID do E2SM-RC para o parâmetro do CM.
// O valor do CM é valueInt * Scale.
type Parameter struct {
	ID    uint64  `json:"id"`
	Name  string  `json:"name"`
	Scale float64 `json:"scale"`
}

// Config é a seção controls.cmf.e2control.
type Config struct {
	Enabled bool `json:"enabled"`
	// RANFunctions são as RAN Function IDs aceitas (padrão [300], a do
	// E2SM-RC no testbed NORI).
	RANFunctions []uint32 `json:"ranFunctions"`
	// Nodes, se não vazio, é a lista de E2 Nodes conhecidos; vazio, o gNB ID
	// decimal é a própria célula e não há MEID.
	Nodes []Node `json:"nodes"`
	// Parameters mapeia os RAN Parameter IDs (padrão: 1 CIO, 2 histerese,
	// 3 TTT, em mili-unidades, a convenção do nori-cmf.cc).
	Parameters []Parameter `json:"parameters"`
	// ControlTimespanMs é o controlTimespan registrado no CM (padrão 500).
	ControlTimespanMs int64 `json:"controlTimespanMs"`
	// RequestorID é o ricRequestorID dos RIC Control enviados pelo CM.
	RequestorID uint16 `json:"requestorId"`
	// AwaitAck faz o CM esperar a resposta do E2 Node antes de responder ao
	// xApp. Exige a rota RIC_CONTROL_ACK/FAILURE do e2term até o CM
	// (deploy/rtmgr-routes.sh).
	AwaitAck bool `json:"awaitAck"`
	// AckTimeoutMs é a espera pela resposta quando o xApp não informa
	// e2ControlTimer (padrão 1000).
	AckTimeoutMs int64 `json:"ackTimeoutMs"`
	// Com awaitAck, os ricInstanceID dos RIC Control do CM saem do bloco
	// [AckInstanceBase, AckInstanceBase+AckInstances). O e2term envia a
	// resposta com subId = ricInstanceID, e o CM registra no rtmgr uma rota
	// exata (12041/12042, subId) para cada ID do bloco: a resposta chega ao
	// CM mesmo que a rota genérica (subId -1) aponte para um xApp. Padrão:
	// 64 IDs a partir de 61440, longe dos IDs que os xApps usam.
	AckInstanceBase uint16 `json:"ackInstanceBase"`
	AckInstances    uint16 `json:"ackInstances"`
}

// Defaults preenche os valores padrão.
func (c *Config) Defaults() {
	if len(c.RANFunctions) == 0 {
		c.RANFunctions = []uint32{300}
	}
	if len(c.Parameters) == 0 {
		c.Parameters = []Parameter{{1, "HOMeasurementOffset", .001}, {2, "HOHysteresis", .001}, {3, "HOTimeToTrigger", .001}}
	}
	if c.ControlTimespanMs == 0 {
		c.ControlTimespanMs = 500
	}
	if c.RequestorID == 0 {
		c.RequestorID = 2048
	}
	if c.AckTimeoutMs <= 0 {
		c.AckTimeoutMs = 1000
	}
	if c.AckInstanceBase == 0 {
		c.AckInstanceBase = 61440
	}
	if c.AckInstances == 0 {
		c.AckInstances = 64
	}
}

// AckInstanceIDs são os ricInstanceID usados com awaitAck (as rotas exatas
// que o CM registra no rtmgr).
func (c Config) AckInstanceIDs() []uint16 {
	ids := make([]uint16, 0, c.AckInstances)
	for i := uint16(0); i < c.AckInstances; i++ {
		ids = append(ids, c.AckInstanceBase+i)
	}
	return ids
}

// Config devolve a configuração em uso, com os padrões aplicados.
func (s *Server) Config() Config { return s.cfg }

// Forwarder envia o RIC Control E2AP ao E2 Node (via E2 Termination).
type Forwarder interface {
	SendControl(ctx context.Context, node Node, pdu []byte) error
}

// Observer recebe métricas (procedures.Metrics satisfaz a interface).
type Observer interface {
	ObserveE2Control(outcome string, elapsed time.Duration)
}

// Recorder grava a trilha de auditoria e os parâmetros em vigor nos arquivos
// de resultados (*csvresults.Recorder satisfaz a interface), como a rota HTTP
// /ric/v1/cmf/evaluate.
type Recorder interface {
	ObserveVerdict(v csvresults.Verdict) error
	ObserveDecision(cell, parameter, value string)
}

// Server implementa e2v1.E2_Control_APIServer.
type Server struct {
	e2v1.UnimplementedE2_Control_APIServer
	FW        *cmf.Framework
	Guard     *security.Guard
	Forwarder Forwarder
	Observer  Observer
	// Results, quando não é nil, recebe um veredito por parâmetro avaliado e,
	// nos controles com Success, os valores que entraram em vigor.
	Results Recorder
	// OnError, quando não é nil, recebe as falhas de gravação dos vereditos.
	OnError   func(error)
	cfg       Config
	nodes     map[string]Node
	params    map[uint64]Parameter
	functions map[uint32]bool

	mu       sync.Mutex
	instance uint16                                  // último ricInstanceID (sem awaitAck)
	slot     uint16                                  // posição no bloco (com awaitAck)
	pending  map[uint16]chan e2codec.ControlResponse // por ricInstanceID
}

// errNoInstance: todos os ricInstanceID do bloco esperam resposta.
var errNoInstance = errors.New("e2control: all RIC instance IDs are awaiting a response")

// NewServer valida a configuração e cria o serviço.
func NewServer(fw *cmf.Framework, guard *security.Guard, fwd Forwarder, cfg Config) (*Server, error) {
	if fw == nil || fwd == nil {
		return nil, errors.New("e2control: framework and forwarder are required")
	}
	cfg.Defaults()
	s := &Server{FW: fw, Guard: guard, Forwarder: fwd, cfg: cfg, nodes: map[string]Node{},
		params: map[uint64]Parameter{}, functions: map[uint32]bool{}, pending: map[uint16]chan e2codec.ControlResponse{}}
	for _, n := range cfg.Nodes {
		if n.GnbID == "" || n.Cell == "" {
			return nil, errors.New("e2control.nodes: gnbId and cell are required")
		}
		s.nodes[n.GnbID] = n
	}
	for _, p := range cfg.Parameters {
		if p.Name == "" || p.Scale == 0 {
			return nil, errors.New("e2control.parameters: name and nonzero scale required")
		}
		s.params[p.ID] = p
	}
	if int(cfg.AckInstanceBase)+int(cfg.AckInstances) > 65536 {
		return nil, errors.New("e2control: ackInstanceBase + ackInstances exceeds 65536")
	}
	for _, f := range cfg.RANFunctions {
		if f > 4095 {
			return nil, fmt.Errorf("e2control: RAN function %d out of range", f)
		}
		s.functions[f] = true
	}
	return s, nil
}

// SourceMetadata é o cabeçalho gRPC com o nome do xApp, usado só nos modos
// off e permissive, quando não há certificado (testbed).
const SourceMetadata = "x-iacm-source"

// E2ControlProc atende E2 CONTROL (Request).
func (s *Server) E2ControlProc(ctx context.Context, in *e2v1.E2ControlInitMsg) (*e2v1.E2ControlOutMsg, error) {
	start := time.Now()
	out, outcome, err := s.handle(ctx, in.GetE2ControlRequest())
	if s.Observer != nil {
		if err != nil {
			outcome = status.Code(err).String()
		}
		s.Observer.ObserveE2Control(outcome, time.Since(start))
	}
	return out, err
}

func (s *Server) handle(ctx context.Context, req *e2v1.E2ControlRequest) (*e2v1.E2ControlOutMsg, string, error) {
	p, err := s.authenticate(ctx)
	if err != nil {
		return nil, "", err
	}
	if req == nil {
		return nil, "", status.Error(codes.InvalidArgument, "e2_control_request is mandatory")
	}
	reject := func(c ies.Cause_E2RelatedApiCause_ApplicationLayer, detail string) (*e2v1.E2ControlOutMsg, string, error) {
		if s.Guard != nil {
			s.Guard.RecordInvalidInput(p, security.OpE2Control, detail)
		}
		return rejectMsg(req, appCause(c)), "reject_" + c.String(), nil
	}
	node, ok := s.resolveNode(req.GetGlobalE2NodeId())
	if !ok {
		return reject(ies.Cause_E2RelatedApiCause_GLOBAL_E2_NODE_ID_INVALID, "unknown Global E2 Node ID")
	}
	fn := req.GetRanFunctionId()
	if fn == nil || !s.functions[fn.GetValue()] {
		return reject(ies.Cause_E2RelatedApiCause_RAN_FUNCTION_ID_INVALID, "RAN function not supported")
	}
	if len(req.GetE2ControlHeader().GetValue()) == 0 || len(req.GetE2ControlMessage().GetValue()) == 0 {
		return protocolReject(req, ies.Cause_E2RelatedApiCause_ABSTRACT_SYNTAX_ERROR_REJECT), "reject_missing_ie", nil
	}
	items, err := e2codec.DecodeRCControlMessage(req.GetE2ControlMessage().GetValue())
	if err != nil {
		if s.Guard != nil {
			s.Guard.RecordInvalidInput(p, security.OpE2Control, err.Error())
		}
		return protocolReject(req, ies.Cause_E2RelatedApiCause_ABSTRACT_SYNTAX_ERROR_FALSELY_CONSTRUCTED_MESSAGE), "reject_syntax", nil
	}
	source := p.Actor
	if !p.Authenticated {
		source = firstMD(ctx, SourceMetadata)
		if source == "" {
			return nil, "", status.Error(codes.Unauthenticated, "xApp identity required: client certificate or "+SourceMetadata)
		}
	}
	msgs := make([]cmf.ControlMessage, 0, len(items))
	for _, it := range items {
		param, ok := s.params[it.ID]
		if !ok {
			return protocolReject(req, ies.Cause_E2RelatedApiCause_SEMANTIC_ERROR), "reject_parameter", nil
		}
		value := float64(it.Value) * param.Scale
		if s.Guard != nil {
			if d := s.Guard.AuthorizeControl(p, security.OpE2Control, security.Control{Source: source, Cell: node.Cell,
				Parameter: param.Name, E2Node: node.GnbID, Value: value, HasValue: true}); d != nil {
				return nil, "", status.Error(grpcCode(d.Status), d.Reason)
			}
		}
		msgs = append(msgs, cmf.ControlMessage{Source: source, Command: cmf.CommandModify, TargetParameter: param.Name,
			TargetValue: strconv.FormatFloat(value, 'g', -1, 64), TargetCell: node.Cell,
			ControlTimespan: strconv.FormatInt(s.cfg.ControlTimespanMs, 10)})
	}
	verdict, err := s.FW.EvaluateControlSet(msgs)
	if errors.Is(err, cmf.ErrInvalidMessage) {
		return protocolReject(req, ies.Cause_E2RelatedApiCause_SEMANTIC_ERROR), "reject_invalid", nil
	}
	if err != nil {
		return failureMsg(req, miscCause(ies.Cause_E2RelatedApiCause_CONTROL_PROCESSING_OVERLOAD)), "failure_cm", nil
	}
	s.recordVerdicts(msgs, verdict)
	if !verdict.Allowed {
		return rejectMsg(req, appCause(ies.Cause_E2RelatedApiCause_CONTROL_CONFLICT)), "reject_conflict:" + verdict.Reason, nil
	}

	revoke := func() {
		ids := make([]string, 0, len(verdict.Verdicts))
		for _, v := range verdict.Verdicts {
			ids = append(ids, v.RecordID)
		}
		_ = s.FW.RevokeControls(ids)
	}
	await := s.cfg.AwaitAck && ackOf(req) != e2codec.NoAck
	instance, wait, err := s.allocate(await)
	if err != nil {
		revoke()
		return failureMsg(req, miscCause(ies.Cause_E2RelatedApiCause_CONTROL_PROCESSING_OVERLOAD)), "failure_overload", nil
	}
	defer s.release(instance, wait)

	pdu, err := e2codec.EncodeControlRequest(e2codec.ControlRequest{
		RequestorID: s.cfg.RequestorID, InstanceID: instance,
		RANFunctionID: uint16(fn.GetValue()), CallProcessID: req.GetE2CallProcessId().GetValue(),
		Header: req.GetE2ControlHeader().GetValue(), Message: req.GetE2ControlMessage().GetValue(),
		AckRequest: ackOf(req),
	})
	// O E2 Control Timer (RICAPI §6.2.3.1.2) limita o procedimento todo:
	// envio e, com awaitAck, a resposta do E2 Node.
	timeout := time.Duration(s.cfg.AckTimeoutMs) * time.Millisecond
	if t := req.GetE2ControlTimer(); t > 0 {
		timeout = time.Duration(t) * time.Millisecond
	}
	procCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err == nil {
		err = s.Forwarder.SendControl(procCtx, node, pdu)
	}
	if err != nil {
		revoke()
		return failureMsg(req, appCause(ies.Cause_E2RelatedApiCause_E2AP_PROCEDURE_TIMEOUT)), "failure_e2", nil
	}
	if !await {
		s.recordDecisions(msgs)
		return successMsg(req, nil), "success", nil
	}
	select {
	case resp := <-wait:
		if resp.Success {
			s.recordDecisions(msgs)
			return successMsg(req, resp.Outcome), "success_ack", nil
		}
		revoke()
		return failureMsg(req, e2apCause(resp.Cause)), "failure_node", nil
	case <-procCtx.Done():
		// Sem resposta no prazo: o xApp recebe Failure, então o CM também
		// não considera o controle aplicado. Uma resposta que chegue depois
		// é descartada (HandleResponse devolve false).
		revoke()
		return failureMsg(req, appCause(ies.Cause_E2RelatedApiCause_E2AP_PROCEDURE_TIMEOUT)), "failure_ack_timeout", nil
	}
}

// recordVerdicts grava o veredito do CR Agent sobre cada parâmetro do pedido.
// Num pedido recusado, os parâmetros que não causaram a recusa também foram
// bloqueados (o pedido é atômico): ficam com a razão not_evaluated ou
// rolled_back. O veredito é gravado antes do envio ao E2 Node: uma falha
// posterior (Failure) não muda a decisão do CM.
func (s *Server) recordVerdicts(msgs []cmf.ControlMessage, set cmf.ControlSetVerdict) {
	if s.Results == nil {
		return
	}
	for i, v := range set.Verdicts {
		m := msgs[i]
		err := s.Results.ObserveVerdict(csvresults.Verdict{Source: m.Source, Cell: m.TargetCell,
			Parameter: m.TargetParameter, Value: m.TargetValue, Allowed: v.Allowed, Reason: v.Reason,
			Winner: v.Winner, Conflicts: len(v.Conflicts)})
		if err != nil && s.OnError != nil {
			s.OnError(err)
		}
	}
}

// recordDecisions atualiza os parâmetros em vigor da célula, depois do Success.
func (s *Server) recordDecisions(msgs []cmf.ControlMessage) {
	if s.Results == nil {
		return
	}
	for _, m := range msgs {
		s.Results.ObserveDecision(m.TargetCell, m.TargetParameter, m.TargetValue)
	}
}

// allocate escolhe o ricInstanceID do RIC Control e, se await, registra a
// espera pela resposta do E2 Node. Com awaitAck, o ID sai do bloco das rotas
// exatas (também para os pedidos noAck, cuja resposta não vem).
func (s *Server) allocate(await bool) (uint16, chan e2codec.ControlResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id uint16
	if s.cfg.AwaitAck {
		free := false
		for i := uint16(0); i < s.cfg.AckInstances; i++ {
			s.slot = (s.slot + 1) % s.cfg.AckInstances
			id = s.cfg.AckInstanceBase + s.slot
			if _, busy := s.pending[id]; !busy {
				free = true
				break
			}
		}
		if !free {
			return 0, nil, errNoInstance
		}
	} else {
		s.instance++
		id = s.instance
	}
	var ch chan e2codec.ControlResponse
	if await {
		ch = make(chan e2codec.ControlResponse, 1)
		s.pending[id] = ch
	}
	return id, ch, nil
}

// release encerra a espera de ch; HandleResponse pode já tê-la removido.
func (s *Server) release(instance uint16, ch chan e2codec.ControlResponse) {
	if ch == nil {
		return
	}
	s.mu.Lock()
	if s.pending[instance] == ch {
		delete(s.pending, instance)
	}
	s.mu.Unlock()
}

// HandleResponse entrega ao pedido pendente o RIC CONTROL ACKNOWLEDGE/FAILURE
// recebido do E2 Termination (RMR 12041/12042). Devolve false se a resposta
// não for de um pedido do CM que ainda espera (outro requestor, tempo
// esgotado ou duplicada).
func (s *Server) HandleResponse(resp e2codec.ControlResponse) bool {
	if resp.RequestorID != s.cfg.RequestorID {
		return false
	}
	s.mu.Lock()
	ch, ok := s.pending[resp.InstanceID]
	if ok {
		delete(s.pending, resp.InstanceID)
	}
	s.mu.Unlock()
	if ok {
		ch <- resp // buffer 1: nunca bloqueia
	}
	return ok
}

func successMsg(req *e2v1.E2ControlRequest, outcome []byte) *e2v1.E2ControlOutMsg {
	m := &e2v1.E2ControlSuccess{ProcedureTransactionId: req.ProcedureTransactionId, GlobalE2NodeId: req.GlobalE2NodeId,
		RanFunctionId: req.RanFunctionId, E2CallProcessId: req.E2CallProcessId}
	if outcome != nil {
		m.E2ControlOutcome = &ies.E2ControlOutcome{Value: outcome}
	}
	return &e2v1.E2ControlOutMsg{TypeOfMessage: &e2v1.E2ControlOutMsg_E2ControlSuccess{E2ControlSuccess: m}}
}

// e2apCause converte o Cause do RIC CONTROL FAILURE no grupo E2apCause da
// RICAPI, que tem os mesmos ENUMERATED na mesma ordem. Um valor de extensão
// vira misc unspecified.
func e2apCause(c *e2codec.Cause) *ies.Cause {
	e := &ies.Cause_E2ApCause{}
	switch {
	case c == nil || c.Value < 0:
		e.CauseGroup = &ies.Cause_E2ApCause_Misc_{Misc: ies.Cause_E2ApCause_MISC_UNSPECIFIED}
	case c.Group == e2codec.CauseRICrequest:
		e.CauseGroup = &ies.Cause_E2ApCause_RicRequest_{RicRequest: ies.Cause_E2ApCause_RicRequest(c.Value)}
	case c.Group == e2codec.CauseRICservice:
		e.CauseGroup = &ies.Cause_E2ApCause_RicService_{RicService: ies.Cause_E2ApCause_RicService(c.Value)}
	case c.Group == e2codec.CauseE2node:
		e.CauseGroup = &ies.Cause_E2ApCause_E2Node_{E2Node: ies.Cause_E2ApCause_E2Node(c.Value)}
	case c.Group == e2codec.CauseTransport:
		e.CauseGroup = &ies.Cause_E2ApCause_Transport_{Transport: ies.Cause_E2ApCause_Transport(c.Value)}
	case c.Group == e2codec.CauseProtocol:
		e.CauseGroup = &ies.Cause_E2ApCause_Protocol_{Protocol: ies.Cause_E2ApCause_Protocol(c.Value)}
	default:
		e.CauseGroup = &ies.Cause_E2ApCause_Misc_{Misc: ies.Cause_E2ApCause_Misc(c.Value)}
	}
	return &ies.Cause{CauseGroup: &ies.Cause_E2ApCause_{E2ApCause: e}}
}

func ackOf(req *e2v1.E2ControlRequest) e2codec.AckRequest {
	if req.E2ControlAckRequest == nil {
		return e2codec.AckAbsent
	}
	if req.GetE2ControlAckRequest() == ies.E2ControlAckRequest_E2_CONTROL_ACK_REQUEST_ACK {
		return e2codec.Ack
	}
	return e2codec.NoAck
}

// authenticate aplica o Guard ao par TLS e ao token do metadado.
func (s *Server) authenticate(ctx context.Context) (security.Principal, error) {
	var p security.Principal
	if s.Guard == nil || s.Guard.Mode() == security.ModeOff {
		return p, nil
	}
	var remote string
	var leaf security.PeerCertificate
	if pr, ok := peer.FromContext(ctx); ok {
		remote = pr.Addr.String()
		if ti, ok := pr.AuthInfo.(credentials.TLSInfo); ok {
			leaf = security.PeerFromState(&ti.State)
		}
	}
	p, d := s.Guard.Authenticate(leaf, security.BearerToken(firstMD(ctx, "authorization")), remote, security.OpE2Control)
	if d == nil {
		d = s.Guard.Authorize(p, security.OpE2Control)
	}
	if d != nil {
		return p, status.Error(grpcCode(d.Status), d.Reason)
	}
	return p, nil
}

func firstMD(ctx context.Context, key string) string {
	md, _ := metadata.FromIncomingContext(ctx)
	if v := md.Get(key); len(v) > 0 {
		return v[0]
	}
	return ""
}

func grpcCode(httpStatus int) codes.Code {
	switch httpStatus {
	case 400:
		return codes.InvalidArgument
	case 401:
		return codes.Unauthenticated
	case 429:
		return codes.ResourceExhausted
	}
	return codes.PermissionDenied
}

// resolveNode converte o Global E2 Node ID (só gNB) no nó configurado.
func (s *Server) resolveNode(id *common.GlobalE2NodeId) (Node, bool) {
	gnb := id.GetGnb().GetGlobalGnbId().GetGnbId()
	if gnb == nil || len(gnb.GetValue()) == 0 || gnb.GetLen() < 22 || gnb.GetLen() > 32 || int(gnb.GetLen()) > 8*len(gnb.GetValue()) {
		return Node{}, false
	}
	// BitString: os len bits mais significativos de value.
	v := new(big.Int).SetBytes(gnb.GetValue())
	v.Rsh(v, uint(8*len(gnb.GetValue())-int(gnb.GetLen())))
	key := v.String()
	if len(s.nodes) == 0 {
		return Node{GnbID: key, Cell: key}, true
	}
	n, ok := s.nodes[key]
	return n, ok
}

func appCause(c ies.Cause_E2RelatedApiCause_ApplicationLayer) *ies.Cause {
	return &ies.Cause{CauseGroup: &ies.Cause_E2RelatedApiCause_{E2RelatedApiCause: &ies.Cause_E2RelatedApiCause{
		CauseGroup: &ies.Cause_E2RelatedApiCause_ApplicationLayer_{ApplicationLayer: c}}}}
}

func miscCause(c ies.Cause_E2RelatedApiCause_Misc) *ies.Cause {
	return &ies.Cause{CauseGroup: &ies.Cause_E2RelatedApiCause_{E2RelatedApiCause: &ies.Cause_E2RelatedApiCause{
		CauseGroup: &ies.Cause_E2RelatedApiCause_Misc_{Misc: c}}}}
}

func protocolReject(req *e2v1.E2ControlRequest, c ies.Cause_E2RelatedApiCause_Protocol) *e2v1.E2ControlOutMsg {
	return rejectMsg(req, &ies.Cause{CauseGroup: &ies.Cause_E2RelatedApiCause_{E2RelatedApiCause: &ies.Cause_E2RelatedApiCause{
		CauseGroup: &ies.Cause_E2RelatedApiCause_Protocol_{Protocol: c}}}})
}

func rejectMsg(req *e2v1.E2ControlRequest, cause *ies.Cause) *e2v1.E2ControlOutMsg {
	return &e2v1.E2ControlOutMsg{TypeOfMessage: &e2v1.E2ControlOutMsg_E2ControlReject{E2ControlReject: &e2v1.E2ControlReject{
		ProcedureTransactionId: req.ProcedureTransactionId, GlobalE2NodeId: req.GlobalE2NodeId,
		RanFunctionId: req.RanFunctionId, Cause: cause}}}
}

func failureMsg(req *e2v1.E2ControlRequest, cause *ies.Cause) *e2v1.E2ControlOutMsg {
	return &e2v1.E2ControlOutMsg{TypeOfMessage: &e2v1.E2ControlOutMsg_E2ControlFailure{E2ControlFailure: &e2v1.E2ControlFailure{
		ProcedureTransactionId: req.ProcedureTransactionId, GlobalE2NodeId: req.GlobalE2NodeId,
		RanFunctionId: req.RanFunctionId, E2CallProcessId: req.E2CallProcessId, Cause: cause}}}
}

// NewGRPCServer monta o servidor gRPC. tlsFiles vazio só é aceito em modo
// off (testbed sem PKI); nos demais, o serviço exige TLS 1.3 com mTLS.
func NewGRPCServer(s *Server, files security.TLSFiles) (*grpc.Server, error) {
	var opts []grpc.ServerOption
	if files.ServerCert != "" {
		cfg, err := security.ServerTLSConfig(files)
		if err != nil {
			return nil, err
		}
		opts = append(opts, grpc.Creds(credentials.NewTLS(cfg)))
	} else if s.Guard != nil && s.Guard.Mode() != security.ModeOff {
		return nil, errors.New("e2control: TLS is required unless security.mode is off")
	}
	opts = append(opts, grpc.MaxRecvMsgSize(64<<10), grpc.ConnectionTimeout(5*time.Second))
	g := grpc.NewServer(opts...)
	e2v1.RegisterE2_Control_APIServer(g, s)
	return g, nil
}
