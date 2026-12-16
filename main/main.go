// Copyright (c) 2023 Capgemini.

// Comando conflictmgr: o Conflict Manager, componente CM da Near-RT RIC.
//
// Integra os agentes do Intent-Aware, o PMon e o armazenamento SDL.
//
// Roda como componente da plataforma (namespace ricplt, chart
// helm/conflictmgr) sobre o xapp-frame, que fornece a configuração
// (CFG_FILE), o logger, o SDL e o servidor HTTP. Os xApps falam com o CM por
// REST (pacote procedures) e pela E2 Control API gRPC (pacote e2control).
// Com a E2 Control API, o CM troca RMR com o E2 Termination: envia o RIC
// Control Request (12040) e recebe o Acknowledge/Failure (12041/12042).
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"conflict-manager/cmf"
	"conflict-manager/config"
	"conflict-manager/csvresults"
	"conflict-manager/e2codec"
	"conflict-manager/e2control"
	"conflict-manager/procedures"
	"conflict-manager/sdlstore"
	"conflict-manager/security"

	"gerrit.o-ran-sc.org/r/ric-plt/xapp-frame/pkg/xapp"
)

// rmrConsumer entrega à E2 Control API as respostas do E2 Node ao RIC
// Control (12041/12042) e descarta o resto. Todo buffer RMR recebido precisa
// ser liberado para não vazar memória da biblioteca C.
type rmrConsumer struct {
	e2 *e2control.Server // nil sem a E2 Control API
}

// Tipos de mensagem RMR das respostas ao RIC Control.
const (
	ricControlAck     = 12041
	ricControlFailure = 12042
)

// Consume implementa xapp.MessageConsumer.
func (c rmrConsumer) Consume(params *xapp.RMRParams) error {
	defer func() {
		xapp.Rmr.Free(params.Mbuf)
		params.Mbuf = nil
	}()
	if c.e2 == nil || (params.Mtype != ricControlAck && params.Mtype != ricControlFailure) {
		xapp.Logger.Debug("Ignoring RMR message type %d", params.Mtype)
		return nil
	}
	ran := ""
	if params.Meid != nil {
		ran = params.Meid.RanName
	}
	n := params.PayloadLen
	if n < 0 || n > len(params.Payload) {
		n = len(params.Payload)
	}
	resp, err := e2codec.DecodeControlResponse(params.Payload[:n])
	if err != nil {
		xapp.Logger.Warn("RMR %d from %s: cannot decode the RIC control response: %v", params.Mtype, ran, err)
		return nil
	}
	if !c.e2.HandleResponse(resp) {
		// Resposta a um RIC Control de outro requestor (xApp que controla
		// direto), ou que chegou depois do prazo.
		xapp.Logger.Debug("RIC control response %d/%d from %s matches no pending request",
			resp.RequestorID, resp.InstanceID, ran)
	}
	return nil
}

func main() {
	controls, err := config.Parse(xapp.Config.Get("controls"))
	if err != nil {
		fatal("Invalid configuration: %v", err)
	}
	xapp.Logger.Info("Conflict Manager controls: %+v", controls)

	cfg := controls.FrameworkConfig()
	guard, audit := startSecurity(controls.CMF.Security)
	defer audit.Close()
	metrics := procedures.NewMetrics(audit)
	guidance := &procedures.GuidanceNotifier{Log: xapp.Logger, AllowedHosts: hostSet(controls.CMF.Guidance.CallbackHosts)}
	onSignal := func(s cmf.ConflictSignal) {
		logSignal(s)
		metrics.ObserveSignal(s.ConflictType, s.Origin)
	}
	opts := []cmf.Option{cmf.WithSignalHandler(onSignal), cmf.WithGuidanceChangeHandler(guidance.CellChanged)}
	if cfg.Intent.CycleOnly {
		secret, err := os.ReadFile(os.Getenv("IACM_CYCLE_JOURNAL_KEY_FILE"))
		if err != nil {
			fatal("Cannot read cycle journal key: %v", err)
		}
		key, err := hex.DecodeString(strings.TrimSpace(string(secret)))
		if err != nil || len(key) < 32 || len(key) > 64 {
			fatal("Cycle journal key must encode 32?64 bytes in hex")
		}
		opts = append(opts, cmf.WithCycleJournalKey(key))
	}
	rec := startResults(controls)
	if rec != nil {
		defer rec.Close()
		// O último WithSignalHandler prevalece: este também registra em log.
		opts = append(opts, cmf.WithSignalHandler(func(s cmf.ConflictSignal) {
			onSignal(s)
			if err := rec.ObserveSignal(auditSignal(s)); err != nil {
				xapp.Logger.Warn("CSV results: signal not recorded: %v", err)
			}
		}))
		opts = append(opts, cmf.WithCycleCommitHandler(func(op cmf.CycleOperation, outcome string) {
			if outcome != "applied" || (op.Kind != "apply" && op.Kind != "rollback") {
				return
			}
			for _, v := range op.Controls {
				rec.ObserveDecision(op.Cell, v.Parameter, strconv.FormatFloat(v.Value, 'g', -1, 64))
			}
		}))
	}
	fw, err := cmf.New(openDatabase(controls.DB), cfg, opts...)
	if err != nil {
		fatal("Cannot start the CMF: %v", err)
	}

	api := &procedures.API{FW: fw, Log: xapp.Logger, IntentObserverURI: os.Getenv("IACM_EVIDENCE_URI"), Results: rec,
		Guard: guard, Guidance: guidance, CMS: &procedures.CMSService{Log: xapp.Logger}, Metrics: metrics}
	apiTLS := security.TLSFiles{ServerCert: os.Getenv("IACM_API_TLS_CERT"), ServerKey: os.Getenv("IACM_API_TLS_KEY"),
		ClientCA: os.Getenv("IACM_API_CLIENT_CA")}
	startAPITLS(api, os.Getenv("IACM_API_TLS_LISTEN"), apiTLS)
	var consumer rmrConsumer
	if controls.CMF.E2Control.Enabled {
		consumer.e2 = startE2Control(fw, guard, metrics, rec, controls.CMF.E2Control, os.Getenv("IACM_E2CONTROL_LISTEN"), apiTLS)
		if controls.CMF.E2Control.AwaitAck {
			rtmgr, self := os.Getenv("IACM_RTMGR_URL"), os.Getenv("IACM_RMR_ENDPOINT")
			if rtmgr == "" || self == "" {
				fatal("e2control.awaitAck requires IACM_RTMGR_URL and IACM_RMR_ENDPOINT (route of the E2 node responses)")
			}
			go keepRtmgrRoutes(rtmgr, self, consumer.e2.Config().AckInstanceIDs(), 30*time.Second)
		}
	}
	if api.IntentObserverURI != "" && os.Getenv("IACM_EVIDENCE_LISTEN") != "" {
		evServer, err := procedures.NewEvidenceServer(api, procedures.EvidenceTLSFiles{
			Address:    os.Getenv("IACM_EVIDENCE_LISTEN"),
			ServerCert: os.Getenv("IACM_EVIDENCE_TLS_CERT"),
			ServerKey:  os.Getenv("IACM_EVIDENCE_TLS_KEY"),
			ClientCA:   os.Getenv("IACM_EVIDENCE_CLIENT_CA"),
		})
		if err != nil {
			fatal("Cannot configure evidence TLS listener: %v", err)
		}
		evListener, err := net.Listen("tcp", evServer.Addr)
		if err != nil {
			fatal("Cannot bind evidence TLS listener: %v", err)
		}
		go func() {
			if err := evServer.ServeTLS(evListener, "", ""); err != nil {
				fatal("Evidence TLS listener stopped: %v", err)
			}
		}()
	}
	if fw.CycleOnly() {
		server, err := procedures.NewCycleServer(api, procedures.CycleTLSFiles{
			Address: os.Getenv("IACM_CYCLE_LISTEN"), ServerCert: os.Getenv("IACM_CYCLE_TLS_CERT"),
			ServerKey: os.Getenv("IACM_CYCLE_TLS_KEY"), ClientCA: os.Getenv("IACM_CYCLE_CLIENT_CA"),
			GatewayURI: os.Getenv("IACM_CYCLE_GATEWAY_URI"),
		})
		if err != nil {
			fatal("Cannot configure cycle TLS listener: %v", err)
		}
		listener, err := net.Listen("tcp", server.Addr)
		if err != nil {
			fatal("Cannot bind cycle TLS listener: %v", err)
		}
		go func() {
			if err := server.ServeTLS(listener, "", ""); err != nil {
				fatal("Cycle TLS listener stopped: %v", err)
			}
		}()
	}
	api.Register(func(path string, h http.HandlerFunc, method string) {
		xapp.Resource.InjectRoute(path, h, method)
	})
	xapp.AddConfigChangeListener(func(f string) {
		xapp.Logger.Warn("Config file %s changed: restart the Conflict Manager to apply it", f)
	})

	xapp.Logger.Info("Conflict Manager started (CR mode %s)", fw.Mode())
	xapp.RunWithParams(consumer, false)
}

// startSecurity cria o registro de eventos e o Guard (WP1). A chave dos
// tokens OAuth vem de IACM_OAUTH_KEY_FILE (32 a 64 bytes em hexadecimal).
func startSecurity(c security.Config) (*security.Guard, *security.Audit) {
	audit, err := security.NewAudit(xapp.Logger, c.AuditFile, c.AuditRotation())
	if err != nil {
		fatal("Cannot open the security audit file: %v", err)
	}
	var key []byte
	if path := os.Getenv("IACM_OAUTH_KEY_FILE"); path != "" {
		raw, err := os.ReadFile(path)
		if err == nil {
			key, err = hex.DecodeString(strings.TrimSpace(string(raw)))
		}
		if err != nil || len(key) < 32 || len(key) > 64 {
			fatal("OAuth signing key must encode 32 to 64 bytes in hex")
		}
	}
	guard, err := security.New(c, audit, key)
	if err != nil {
		fatal("Invalid security configuration: %v", err)
	}
	if guard.Mode() == security.ModeOff {
		xapp.Logger.Warn("Security mode off: the CM APIs accept unauthenticated HTTP (SRCS SEC-CTL-NEAR-RT-1/3/6 not enforced)")
	}
	return guard, audit
}

// startAPITLS sobe o listener mTLS da API (WP1). Em modo enforce ele é
// obrigatório: no HTTP do xapp-frame as rotas respondem 401.
func startAPITLS(api *procedures.API, address string, files security.TLSFiles) {
	if address == "" {
		if api.Guard.Mode() == security.ModeEnforce {
			fatal("security.mode enforce requires IACM_API_TLS_LISTEN")
		}
		return
	}
	server, err := procedures.NewAPIServer(api, address, files)
	if err != nil {
		fatal("Cannot configure the API TLS listener: %v", err)
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		fatal("Cannot bind the API TLS listener: %v", err)
	}
	go func() {
		if err := server.ServeTLS(listener, "", ""); err != nil {
			fatal("API TLS listener stopped: %v", err)
		}
	}()
	xapp.Logger.Info("CM API served with mutual TLS on %s (security mode %s)", address, api.Guard.Mode())
}

// startE2Control sobe a E2_Control_API gRPC (WP7). rec pode ser nil (resultados
// desligados).
func startE2Control(fw *cmf.Framework, guard *security.Guard, metrics *procedures.Metrics, rec *csvresults.Recorder, c e2control.Config, address string, files security.TLSFiles) *e2control.Server {
	if address == "" {
		address = ":50051"
	}
	srv, err := e2control.NewServer(fw, guard, rmrForwarder{}, c)
	if err != nil {
		fatal("Invalid E2 control configuration: %v", err)
	}
	srv.Observer = metrics
	if rec != nil { // um *Recorder nil na interface não seria nil
		srv.Results = rec
		srv.OnError = func(err error) { xapp.Logger.Warn("CSV results: verdict not recorded: %v", err) }
	}
	g, err := e2control.NewGRPCServer(srv, files)
	if err != nil {
		fatal("Cannot configure the E2 control API: %v", err)
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		fatal("Cannot bind the E2 control API: %v", err)
	}
	go func() {
		if err := g.Serve(listener); err != nil {
			fatal("E2 control API stopped: %v", err)
		}
	}()
	xapp.Logger.Info("E2_Control_API (RICAPI 6.2.3) served on %s (await E2 node response: %v)", address, c.AwaitAck)
	return srv
}

// rmrForwarder envia o RIC Control Request (RMR 12040) ao E2 Termination,
// endereçado pelo MEID (nome RAN do E2 Node). A rota 12040 do CM até o
// e2term precisa existir na tabela de rotas da plataforma.
type rmrForwarder struct{}

// ricControlReq é o tipo de mensagem RMR do RIC Control Request.
const ricControlReq = 12040

func (rmrForwarder) SendControl(ctx context.Context, n e2control.Node, pdu []byte) error {
	if n.RanName == "" {
		return errors.New("E2 node " + n.GnbID + " has no ranName configured")
	}
	timeout := 500 * time.Millisecond
	if d, ok := ctx.Deadline(); ok {
		timeout = time.Until(d)
	}
	params := &xapp.RMRParams{Mtype: ricControlReq, Payload: pdu, PayloadLen: len(pdu), SubId: -1,
		Meid: &xapp.RMRMeid{RanName: n.RanName}}
	return xapp.Rmr.SendWithRetry(params, false, timeout)
}

func hostSet(hosts []string) map[string]bool {
	if len(hosts) == 0 {
		return nil
	}
	m := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		m[h] = true
	}
	return m
}

// fatal registra o erro e encerra o processo; o Kubernetes reinicia o pod.
func fatal(pattern string, args ...interface{}) {
	xapp.Logger.Error(pattern, args...)
	os.Exit(1)
}

// openDatabase abre o banco do CMF: o SDL da Near-RT RIC (esperando até ele
// responder) ou a memória do processo.
func openDatabase(c config.DBConfig) cmf.Database {
	if c.Backend == config.BackendMemory {
		xapp.Logger.Warn("CMF tables kept in memory: they are lost on restart and not shared between replicas")
		return cmf.NewMemoryDatabase()
	}
	probe := c.Namespace + "." + cmf.TableParameterGroups
	xapp.Logger.Info("Waiting for the Near-RT RIC Database (SDL namespace %s)", probe)
	xapp.SdlStorage.TestConnection(probe)
	return sdlstore.New(xapp.SdlStorage, c.Namespace)
}

// logSignal registra cada sinal de conflito, em JSON, no log.
func logSignal(s cmf.ConflictSignal) {
	b, _ := json.Marshal(s)
	xapp.Logger.Info("CMF conflict signal: %s", b)
}

// auditSignal converte um sinal do CMF para a trilha de auditoria. Sinais
// pré-ação (DCD/ICD) não trazem Actors: os atores são as fontes das decisões
// envolvidas, sem repetição e na ordem em que aparecem.
func auditSignal(s cmf.ConflictSignal) csvresults.Signal {
	actors := s.Actors
	if len(actors) == 0 {
		seen := map[string]bool{}
		for _, m := range s.Messages() {
			if m.Source != "" && !seen[m.Source] {
				seen[m.Source] = true
				actors = append(actors, m.Source)
			}
		}
	}
	return csvresults.Signal{Type: s.ConflictType, Origin: s.Origin, Cell: s.TargetCell, Source: s.Source, Actors: actors}
}

// startResults cria os arquivos CSV de resultados e inicia a amostragem, se
// habilitados na configuração; devolve nil quando desabilitados.
func startResults(controls config.Controls) *csvresults.Recorder {
	rcfg, enabled := controls.ResultsConfig()
	if !enabled {
		return nil
	}
	rec, err := csvresults.New(rcfg)
	if err != nil {
		fatal("Cannot create the CSV result files: %v", err)
	}
	rec.Start(func(err error) { xapp.Logger.Error("CSV results: %v", err) })
	xapp.Logger.Info("CSV results written to %s (%s sampling)", rec.Info().Directory, rcfg.Sampling)
	return rec
}
