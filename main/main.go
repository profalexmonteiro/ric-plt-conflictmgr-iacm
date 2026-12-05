// Copyright (c) 2023 Capgemini.

// Comando conflictmgr: o Conflict Manager, componente CM da Near-RT RIC.
//
// Integra os agentes do Intent-Aware, o PMon e o armazenamento SDL.
//
// Roda como componente da plataforma (namespace ricplt, chart
// helm/conflictmgr) sobre o xapp-frame, que fornece a configuração
// (CFG_FILE), o logger, o SDL e o servidor HTTP. Os xApps falam com o CM por
// REST (pacote procedures); o CM não troca mensagens RMR.
package main

import (
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"conflict-manager/cmf"
	"conflict-manager/config"
	"conflict-manager/csvresults"
	"conflict-manager/procedures"
	"conflict-manager/sdlstore"

	"gerrit.o-ran-sc.org/r/ric-plt/xapp-frame/pkg/xapp"
)

// rmrConsumer descarta as mensagens RMR: o componente CM é acessado por REST.
// O xapp-frame exige um consumidor, e todo buffer RMR recebido precisa ser
// liberado para não vazar memória da biblioteca C.
type rmrConsumer struct{}

// Consume implementa xapp.MessageConsumer.
func (rmrConsumer) Consume(params *xapp.RMRParams) error {
	xapp.Logger.Debug("Ignoring RMR message type %d", params.Mtype)
	xapp.Rmr.Free(params.Mbuf)
	params.Mbuf = nil
	return nil
}

func main() {
	controls, err := config.Parse(xapp.Config.Get("controls"))
	if err != nil {
		fatal("Invalid configuration: %v", err)
	}
	xapp.Logger.Info("Conflict Manager controls: %+v", controls)

	cfg := controls.FrameworkConfig()
	opts := []cmf.Option{cmf.WithSignalHandler(logSignal)}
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
			logSignal(s)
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

	api := &procedures.API{FW: fw, Log: xapp.Logger, IntentObserverURI: os.Getenv("IACM_EVIDENCE_URI"), Results: rec}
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
	xapp.RunWithParams(rmrConsumer{}, false)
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
