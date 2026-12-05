// Copyright (c) 2023 Capgemini.
//
// Constantes globais do Conflict Manager: rotas REST e valores padrão.

// Package constants reúne as rotas REST compartilhadas pelo CMF.
package constants

// Rotas REST do Conflict Manager (ver o pacote procedures).
const (
	URLControl         = "/ric/v1/cmf/control"         // POST: mensagem de controle no formato do CMF
	URLEvaluate        = "/ric/v1/cmf/evaluate"        // POST: idem, aceita também o formato legado dos xApps NORI
	URLPMData          = "/ric/v1/cmf/pmdata"          // POST: dados de PM do NORI
	URLParameterGroups = "/ric/v1/cmf/parametergroups" // GET/PUT: definições de Parameter Group
	URLConflicts       = "/ric/v1/cmf/conflicts"       // GET: sinais de conflito recentes
	URLTables          = "/ric/v1/cmf/tables/"         // GET: visão FetchAll de uma tabela (sufixo = nome)
	URLE2Guidance      = "/ric/v1/conflictmgr/e2guidance"

	// Arquivos CSV de resultados (pacote csvresults).
	URLResults        = "/ric/v1/cmf/results"         // GET: execução atual
	URLResultsEvents  = "/ric/v1/cmf/results/events"  // POST: eventos da RAN
	URLResultsSamples = "/ric/v1/cmf/results/samples" // POST: amostras por BS
	URLResultsRestart = "/ric/v1/cmf/results/restart" // POST: nova execução
)
