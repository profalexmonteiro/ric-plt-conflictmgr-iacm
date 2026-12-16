// Handlers HTTP das rotas do CMF (controle, PM, Parameter Groups, conflitos e
// tabelas) e funções comuns de codificação de requisições e respostas.

package procedures

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"conflict-manager/cmf"
	"conflict-manager/constants"
	"conflict-manager/csvresults"
	"conflict-manager/security"
)

// maxBodyBytes limita o corpo de cada requisição (64 KiB).
const maxBodyBytes = 64 << 10

// Logger é o subconjunto do logger do xapp-frame usado aqui.
type Logger interface {
	Info(pattern string, args ...interface{})
	Debug(pattern string, args ...interface{})
	Warn(pattern string, args ...interface{})
	Error(pattern string, args ...interface{})
}

// RouteRegistrar registra uma rota HTTP (xapp.Resource.InjectRoute no
// xapp-frame; um mapa nos testes).
type RouteRegistrar func(path string, h http.HandlerFunc, method string)

// API atende a interface REST.
type API struct {
	FW  *cmf.Framework
	Log Logger
	// IntentObserverURI authorizes a verified TLS client to submit observations.
	IntentObserverURI string
	// Results, quando não é nil, grava os arquivos CSV de resultados: as
	// decisões permitidas aqui formam as colunas cio / hyst / ttt.
	Results *csvresults.Recorder
	// Guard aplica os controles de segurança do WG11 (WP1); nil equivale ao
	// modo off.
	Guard *security.Guard
	// Guidance entrega as notificações de E2 Guidance Modification (WP2).
	Guidance *GuidanceNotifier
	// CMS é o E2 Conflict Mitigation Support (WP3).
	CMS *CMSService
	// Metrics expõe as métricas do pipeline (WP4).
	Metrics *Metrics
}

// Register instala todas as rotas. As rotas de resultados só existem quando
// Results não é nil. Cada rota passa pelo Guard (WP1): em modo off, sem efeito.
func (a *API) Register(r RouteRegistrar) {
	p := func(path, op string, h http.HandlerFunc, method string) { r(path, a.protect(op, h), method) }
	p(constants.URLControl, security.OpEvaluate, a.handleControl, http.MethodPost)
	p(constants.URLEvaluate, security.OpEvaluate, a.handleControl, http.MethodPost)
	p(constants.URLPMData, security.OpPMReport, a.handlePMData, http.MethodPost)
	if !a.FW.CycleOnly() && a.IntentObserverURI != "" {
		r("/ric/v1/cmf/intent/evidence", a.handleIntentEvidence, http.MethodPost)
	}
	p(constants.URLParameterGroups, security.OpRead, a.handleGetGroups, http.MethodGet)
	p(constants.URLParameterGroups, security.OpConfigure, a.handlePutGroups, http.MethodPut)
	p(constants.URLConflicts, security.OpRead, a.handleConflicts, http.MethodGet)
	for _, t := range []string{cmf.TableRecentlyChangedParameters, cmf.TableParameterGroups,
		cmf.TableRecentlyChangedParameterGroups, cmf.TableRANKPIDegradationOccurences} {
		table := t // cópia por iteração, capturada pelo closure
		p(constants.URLTables+table, security.OpRead, func(w http.ResponseWriter, req *http.Request) { a.handleTable(w, req, table) }, http.MethodGet)
	}
	p(constants.URLE2Guidance, security.OpE2Guidance, a.handleE2Guidance, http.MethodPost)
	if a.Guidance != nil {
		p(constants.URLE2GuidanceSubscriptions, security.OpE2Guidance, a.handleGuidanceSubscribe, http.MethodPost)
		p(constants.URLE2GuidanceSubscriptions, security.OpE2Guidance, a.handleGuidanceUnsubscribe, http.MethodDelete)
	}
	if a.CMS != nil {
		a.registerCMS(p)
	}
	if a.Metrics != nil {
		p(constants.URLMetrics, security.OpRead, a.handleMetrics, http.MethodGet)
	}
	if a.Results != nil {
		a.registerResults(p)
	}
}

// writeJSON responde com o código HTTP e v codificado em JSON.
func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// errorBody é o corpo das respostas de erro. Allowed é sempre false, para um
// xApp que só lê "allowed" nunca tomar um erro como permissão.
type errorBody struct {
	Allowed bool   `json:"allowed"`
	Error   string `json:"error"`
}

// errBadRequest marca erros de decodificação da requisição (HTTP 400).
var errBadRequest = errors.New("bad request")

// fail responde a um erro: 400 com a mensagem para entrada inválida, 500 com
// "internal error" (e o detalhe no log) para os demais.
func (a *API) fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	if errors.Is(err, cmf.ErrCycleConflict) {
		code = http.StatusConflict
	} else if errors.Is(err, cmf.ErrInvalidMessage) || errors.Is(err, errBadRequest) || errors.Is(err, csvresults.ErrInvalid) {
		code = http.StatusBadRequest
	} else {
		a.Log.Error("CMF internal error: %v", err)
		err = errors.New("internal error")
	}
	writeJSON(w, code, errorBody{Allowed: false, Error: err.Error()})
}

// decode lê um único valor JSON do corpo, limitado a maxBodyBytes.
func decode(w http.ResponseWriter, r *http.Request, v interface{}) error {
	return decodeLimit(w, r, v, maxBodyBytes)
}

// decodeLimit lê um único valor JSON do corpo, limitado a limit bytes; dados
// depois do valor são erro.
func decodeLimit(w http.ResponseWriter, r *http.Request, v interface{}, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("%w: trailing data after JSON body", errBadRequest)
	}
	return nil
}

// badRequest embrulha um erro de decodificação como errBadRequest.
func badRequest(err error) error { return fmt.Errorf("%w: %v", errBadRequest, err) }

// isJSONArray informa se o JSON bruto começa com "[".
func isJSONArray(raw json.RawMessage) bool {
	return strings.HasPrefix(strings.TrimSpace(string(raw)), "[")
}

// legacyParameterNames converte os ids de parâmetro da RAN usados pelos xApps
// NORI (convenção de RicControlCallback() em nori-cmf.cc) em nomes do CMF.
var legacyParameterNames = map[int64]string{
	1: "HOMeasurementOffset",
	2: "HOHysteresis",
	3: "HOTimeToTrigger",
}

// evaluateRequest aceita tanto a mensagem de controle do CMF quanto o pedido
// legado {source, cellId, parameterId, value}; os campos do CMF, quando
// presentes, têm precedência.
type evaluateRequest struct {
	cmf.ControlMessage
	CellID      *json.Number `json:"cellId,omitempty"`
	ParameterID *json.Number `json:"parameterId,omitempty"`
	Value       *json.Number `json:"value,omitempty"`
}

// toControlMessage completa a mensagem do CMF com os campos legados. Um
// parameterId sem nome conhecido vira "RANParameter-<id>".
func (e evaluateRequest) toControlMessage() (cmf.ControlMessage, error) {
	m := e.ControlMessage
	if m.TargetParameter == "" && e.ParameterID != nil {
		id, err := e.ParameterID.Int64()
		if err != nil {
			return m, fmt.Errorf("%w: parameterId: %v", errBadRequest, err)
		}
		if name, ok := legacyParameterNames[id]; ok {
			m.TargetParameter = name
		} else {
			m.TargetParameter = "RANParameter-" + strconv.FormatInt(id, 10)
		}
	}
	if m.TargetCell == "" && m.TargetUE == "" && m.TargetBearer == "" && e.CellID != nil {
		m.TargetCell = e.CellID.String()
	}
	if m.TargetValue == "" && e.Value != nil {
		m.TargetValue = e.Value.String()
	}
	return m, nil
}

// handleControl atende /control e /evaluate: avalia a decisão no CMF e
// responde com o veredito. Uma decisão permitida sobre uma célula atualiza os
// parâmetros em vigor dos CSVs de resultados.
func (a *API) handleControl(w http.ResponseWriter, r *http.Request) {
	var req evaluateRequest
	if err := decode(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	msg, err := req.toControlMessage()
	if err != nil {
		a.fail(w, err)
		return
	}
	if !a.authorizeMessage(w, r, security.OpEvaluate, msg) {
		return
	}
	v, err := a.FW.EvaluateControl(msg)
	a.Metrics.observeVerdict("evaluate", v.Allowed, v.Reason, err)
	if err != nil {
		a.fail(w, err)
		return
	}
	if a.Results != nil {
		if v.Allowed && msg.TargetCell != "" {
			a.Results.ObserveDecision(msg.TargetCell, msg.TargetParameter, msg.TargetValue)
		}
		cell := msg.TargetCell
		if cell == "" {
			cell = msg.TargetKey()
		}
		if err := a.Results.ObserveVerdict(csvresults.Verdict{Source: msg.Source, Cell: cell,
			Parameter: msg.TargetParameter, Value: msg.TargetValue, Allowed: v.Allowed, Reason: v.Reason,
			Winner: v.Winner, Conflicts: len(v.Conflicts)}); err != nil {
			a.Log.Warn("CSV results: verdict not recorded: %v", err)
		}
	}
	a.logVerdict(msg, v)
	writeJSON(w, http.StatusOK, v)
}

// logVerdict registra em log as decisões que tiveram conflito.
func (a *API) logVerdict(msg cmf.ControlMessage, v cmf.Verdict) {
	if len(v.Conflicts) == 0 && v.Allowed {
		return
	}
	state := "ALLOWED"
	if !v.Allowed {
		state = "BLOCKED"
	}
	a.Log.Info("CMF: %s %s=%s on %s -> %s, %d conflict(s) %s", msg.Source, msg.TargetParameter,
		msg.TargetValue, msg.TargetKey(), state, len(v.Conflicts), v.Reason)
}

// handlePMData atende /pmdata e responde {"conflicts": [ImCD9...]}.
func (a *API) handlePMData(w http.ResponseWriter, r *http.Request) {
	var pm cmf.PMData
	if err := decode(w, r, &pm); err != nil {
		a.fail(w, err)
		return
	}
	sigs, err := a.FW.HandlePMData(pm)
	if err != nil {
		a.fail(w, err)
		return
	}
	for _, s := range sigs {
		a.Log.Info("CMF: signal=%s kpi=%s origin=%s", s.ConflictType, s.DegradKPI, s.Origin)
	}
	if sigs == nil {
		sigs = []cmf.ConflictSignal{}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"conflicts": sigs})
}

func (a *API) handleIntentEvidence(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "verified observer certificate required"})
		return
	}
	cert := r.TLS.VerifiedChains[0][0]
	if len(cert.URIs) != 1 || cert.URIs[0].String() != a.IntentObserverURI {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "observer identity not authorized"})
		return
	}
	var event cmf.IntentObservation
	if err := decode(w, r, &event); err != nil {
		a.fail(w, err)
		return
	}
	signals, err := a.FW.RecordIntentObservation(event)
	if err != nil {
		a.fail(w, err)
		return
	}
	if signals == nil {
		signals = []cmf.ConflictSignal{}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"conflicts": signals})
}

// handleGetGroups devolve a tabela ParameterGroups.
func (a *API) handleGetGroups(w http.ResponseWriter, r *http.Request) {
	a.handleTable(w, r, cmf.TableParameterGroups)
}

// handlePutGroups substitui as definições de PG e devolve a tabela nova.
func (a *API) handlePutGroups(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if err := decode(w, r, &raw); err != nil {
		a.fail(w, err)
		return
	}
	groups, err := parseParameterGroups(raw)
	if err != nil {
		a.fail(w, err)
		return
	}
	if err := a.FW.SetParameterGroups(groups); err != nil {
		a.fail(w, err)
		return
	}
	a.Log.Info("CMF: %d Parameter Groups configured", len(groups))
	a.handleTable(w, r, cmf.TableParameterGroups)
}

// parseParameterGroups aceita uma lista de grupos ([{"groupName": ...}]) ou a
// tabela no formato de ICD3 ({"records": [{"content": {...}}]}).
func parseParameterGroups(raw json.RawMessage) ([]cmf.ParameterGroup, error) {
	var groups []cmf.ParameterGroup
	if isJSONArray(raw) {
		if err := json.Unmarshal(raw, &groups); err != nil {
			return nil, badRequest(err)
		}
		return groups, nil
	}
	var td cmf.TableData
	if err := json.Unmarshal(raw, &td); err != nil {
		return nil, badRequest(err)
	}
	for _, rec := range td.Records {
		var g cmf.ParameterGroup
		if err := json.Unmarshal(rec.Content, &g); err != nil {
			return nil, badRequest(err)
		}
		groups = append(groups, g)
	}
	return groups, nil
}

// handleConflicts devolve os sinais de conflito recentes ([] se não houver).
func (a *API) handleConflicts(w http.ResponseWriter, r *http.Request) {
	sigs := a.FW.RecentSignals()
	if sigs == nil {
		sigs = []cmf.ConflictSignal{}
	}
	writeJSON(w, http.StatusOK, sigs)
}

// handleTable devolve a visão FetchAll de uma tabela.
func (a *API) handleTable(w http.ResponseWriter, r *http.Request, table string) {
	td, err := a.FW.Table(table)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, td)
}
