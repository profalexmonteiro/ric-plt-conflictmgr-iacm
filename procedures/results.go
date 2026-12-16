// Interface REST dos arquivos CSV de resultados (pacote csvresults).
//
// O componente CM não enxerga os usuários: a RAN (o cenário ns-3 ou um coletor
// de KPIs) informa aqui os eventos e as amostras por BS, nas unidades dos
// arquivos de referência (tempo em s, SINR em dB, posições em m e
// disponibilidade como fração livre dos PRBs).
//
//	POST /ric/v1/cmf/results/events
//	  [{"type":"handover","time":17.14,"user":235,"previousBs":6,"currentBs":9,
//	    "connSinr":-22.3,"x":2729.2,"y":369.5}, ...]   (ou {"events": [...]}, ou um único evento)
//	  tipo "rlf": currentBs, user, connSinr, x, y; "callBlockade": user, x, y.
//	  Os handovers ping-pong são deduzidos pelo CM. "time" pode faltar (tempo
//	  desde o início da execução).
//	POST /ric/v1/cmf/results/samples
//	  {"time":150.0, "cells":[{"id":1,"availability":0.16}, ...],
//	   "satisfaction":0.95}    (ou "userSatisfaction":[1.0, 0.8, ...])

package procedures

import (
	"encoding/json"
	"fmt"
	"net/http"

	"conflict-manager/constants"
	"conflict-manager/csvresults"
	"conflict-manager/security"
)

const (
	maxResultsBodyBytes = 4 << 20 // 4 MiB: um lote grande de eventos
	maxEventsPerRequest = 20000
)

// registerResults instala as rotas dos arquivos de resultados.
func (a *API) registerResults(p protectedRegistrar) {
	p(constants.URLResults, security.OpResultsRead, a.handleResultsInfo, http.MethodGet)
	p(constants.URLResultsEvents, security.OpResultsWrite, a.handleResultsEvents, http.MethodPost)
	p(constants.URLResultsSamples, security.OpResultsWrite, a.handleResultsSample, http.MethodPost)
	p(constants.URLResultsRestart, security.OpResultsWrite, a.handleResultsRestart, http.MethodPost)
}

// handleResultsInfo descreve a execução atual (diretório, arquivos, linhas).
func (a *API) handleResultsInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Results.Info())
}

// handleResultsEvents grava um lote de eventos. O lote é validado inteiro
// antes de qualquer escrita.
func (a *API) handleResultsEvents(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if err := decodeLimit(w, r, &raw, maxResultsBodyBytes); err != nil {
		a.fail(w, err)
		return
	}
	events, err := parseEvents(raw)
	if err != nil {
		a.fail(w, err)
		return
	}
	if err := a.Results.RecordEvents(events); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"recorded": len(events)})
}

// parseEvents aceita três formas de corpo: uma lista de eventos,
// {"events": [...]} ou um único evento. Lotes acima de maxEventsPerRequest
// são recusados.
func parseEvents(raw json.RawMessage) ([]csvresults.Event, error) {
	var events []csvresults.Event
	if isJSONArray(raw) {
		if err := json.Unmarshal(raw, &events); err != nil {
			return nil, badRequest(err)
		}
	} else {
		var wrapped struct {
			Events []csvresults.Event `json:"events"`
		}
		if err := json.Unmarshal(raw, &wrapped); err != nil {
			return nil, badRequest(err)
		}
		events = wrapped.Events
		if events == nil {
			var single csvresults.Event
			if err := json.Unmarshal(raw, &single); err != nil {
				return nil, badRequest(err)
			}
			events = []csvresults.Event{single}
		}
	}
	if len(events) > maxEventsPerRequest {
		return nil, fmt.Errorf("%w: more than %d events", errBadRequest, maxEventsPerRequest)
	}
	return events, nil
}

// handleResultsSample grava uma amostra de disponibilidade e satisfação.
func (a *API) handleResultsSample(w http.ResponseWriter, r *http.Request) {
	var s csvresults.Sample
	if err := decodeLimit(w, r, &s, maxResultsBodyBytes); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.Results.RecordSample(s); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"recorded": true})
}

// handleResultsRestart fecha os arquivos atuais e abre uma nova execução.
func (a *API) handleResultsRestart(w http.ResponseWriter, r *http.Request) {
	info, err := a.Results.Restart(func(err error) { a.Log.Error("CSV results: %v", err) })
	if err != nil {
		a.fail(w, err)
		return
	}
	a.Log.Info("CSV results: new run in %s", info.Directory)
	writeJSON(w, http.StatusOK, info)
}
