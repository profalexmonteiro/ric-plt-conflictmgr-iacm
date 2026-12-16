// Copyright (c) 2023 Capgemini.
//
// Constantes globais do Conflict Manager: rotas REST e valores padrão.

// Package constants reúne as rotas REST compartilhadas pelo CMF.
package constants

// Rotas REST do Conflict Manager (ver o pacote procedures).
const (
	URLControl                 = "/ric/v1/cmf/control"                          // POST: mensagem de controle no formato do CMF
	URLEvaluate                = "/ric/v1/cmf/evaluate"                         // POST: idem, aceita também o formato legado dos xApps NORI
	URLPMData                  = "/ric/v1/cmf/pmdata"                           // POST: dados de PM do NORI
	URLParameterGroups         = "/ric/v1/cmf/parametergroups"                  // GET/PUT: definições de Parameter Group
	URLConflicts               = "/ric/v1/cmf/conflicts"                        // GET: sinais de conflito recentes
	URLTables                  = "/ric/v1/cmf/tables/"                          // GET: visão FetchAll de uma tabela (sufixo = nome)
	URLE2Guidance              = "/ric/v1/conflictmgr/e2guidance"               // POST: E2 Guidance Request/Response (RICARCH §9.3.3.1)
	URLE2GuidanceSubscriptions = "/ric/v1/conflictmgr/e2guidance/subscriptions" // POST/DELETE: E2 Guidance Modification (§9.3.3.5)
	URLCMSNegotiations         = "/ric/v1/conflictmgr/cms/negotiations"         // POST: Conflict Avoidance Negotiation (§9.3.3.6.2)
	URLCMSInformation          = "/ric/v1/conflictmgr/cms/information"          // POST: Conflict Mitigation Information (§9.3.3.6.1)
	URLCMSXApps                = "/ric/v1/conflictmgr/cms/xapps"                // POST/GET: xApps que declaram suporte ao CMS
	URLOAuthToken              = "/ric/v1/cmf/oauth/token"                      // POST: OAuth 2.0 Client Credentials (só no listener mTLS)
	URLMetrics                 = "/ric/v1/cmf/metrics"                          // GET: métricas no formato de texto do Prometheus

	// Arquivos CSV de resultados (pacote csvresults).
	URLResults        = "/ric/v1/cmf/results"         // GET: execução atual
	URLResultsEvents  = "/ric/v1/cmf/results/events"  // POST: eventos da RAN
	URLResultsSamples = "/ric/v1/cmf/results/samples" // POST: amostras por BS
	URLResultsRestart = "/ric/v1/cmf/results/restart" // POST: nova execução
)
