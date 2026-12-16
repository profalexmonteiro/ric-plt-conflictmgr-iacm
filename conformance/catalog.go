// Package conformance é o arnês de conformidade do IACM (WP0 do plano).
//
// Catalog lista, por item das especificações O-RAN, como ele é verificado:
// por testes Go (identificados por pacote e nome) ou por uma situação
// declarada (não conformidade conhecida, não se aplica, alinhamento de TR).
// conformance/run.sh roda `go test -json ./...` e o comando
// conformance/cmd/matrix cruza o resultado com o catálogo para gerar a
// matriz em docs/conformidade/MATRIZ.md, separando conformidade (TS) de
// alinhamento (TR). Um item de TS só é "atende" se todos os seus testes
// passaram nesta execução.
package conformance

// Kind separa especificações técnicas (requisitos) de relatórios técnicos
// (informativos).
type Kind string

// Tipos de documento.
const (
	TS Kind = "TS"
	TR Kind = "TR"
)

// Declared é a situação de um item sem teste automatizado.
type Declared string

// Situações declaradas.
const (
	KnownNonConformity Declared = "não conformidade conhecida"
	NotApplicable      Declared = "não se aplica"
	Adopted            Declared = "adotada"
	Partial            Declared = "parcial"
	NotAdopted         Declared = "não adotada"
)

// Item é uma linha da matriz.
type Item struct {
	ID       string   // ex.: SRCS-SEC-CTL-NEAR-RT-3C
	Doc      string   // documento e versão
	Kind     Kind     // TS ou TR
	Ref      string   // cláusula
	Title    string   // o que se verifica
	WP       string   // pacote de trabalho do plano
	Tests    []string // "<pacote>.<Teste>", relativos a conflict-manager/
	Declared Declared // situação sem teste (ou alinhamento, para TR)
	// Cluster: os testes exigem o cluster (IACM_CLUSTER_CHECK=1). Quando
	// pulados, vale Declared; quando rodam, só o resultado deles.
	Cluster bool
	Note    string // evidência, motivo ou restrição
}

const (
	ricarch = "WG3 RICARCH R005 v09.00"
	ricapi  = "WG3 RICAPI R005 v03.00"
	srcs    = "WG11 SRCS R005 v16.00"
	conmit  = "WG3 ConMit R004 v01.00"
	xappsec = "WG11 xApps Security R005 v07.00"
)

// Catalog é a matriz de conformidade e alinhamento.
var Catalog = []Item{
	// ---------------- WG3 RICARCH (TS) ----------------
	{ID: "RICARCH-6.2.3", Doc: ricarch, Kind: TS, Ref: "§6.2.3", WP: "base",
		Title: "Conflict Mitigation como função da plataforma Near-RT RIC",
		Tests: []string{"conformance.TestRICARCH_6_2_3_PlatformFunction"}},
	{ID: "RICARCH-6.2.6.2", Doc: ricarch, Kind: TS, Ref: "§6.2.6.2", WP: "WP4",
		Title: "Fault supervision e provisioning da plataforma por O1", Declared: KnownNonConformity,
		Note: "o CM expõe métricas (/ric/v1/cmf/metrics) e eventos de segurança, mas não há integração com o O1 mediator nem modelo de FM/provisionamento"},
	{ID: "RICARCH-6A.2.3.4", Doc: ricarch, Kind: TS, Ref: "§6A.2.3.4", WP: "WP2",
		Title: "Serviço E2 Guidance exposto aos xApps",
		Tests: []string{"conformance.TestRICARCH_9_3_3_1_GuidanceRequestResponse"},
		Note:  "mensagens proprietárias (REST/JSON): a RICAPI não define os campos nem o .proto"},
	{ID: "RICARCH-9.3.3.1", Doc: ricarch, Kind: TS, Ref: "§9.3.3.1", WP: "WP2",
		Title: "E2 Guidance Request/Response: indicação de conflito e recomendação, sem efeito colateral",
		Tests: []string{"conformance.TestRICARCH_9_3_3_1_GuidanceRequestResponse", "cmf.TestPreviewIsSideEffectFreeAndRecommends"}},
	{ID: "RICARCH-9.3.3.5", Doc: ricarch, Kind: TS, Ref: "§9.3.3.5", WP: "WP2",
		Title: "E2 Guidance Modification: a plataforma sinaliza orientação alterada",
		Tests: []string{"conformance.TestRICARCH_9_3_3_5_GuidanceModification", "cmf.TestGuidanceChangeHandler"}},
	{ID: "RICARCH-6A.3.3.1", Doc: ricarch, Kind: TS, Ref: "§6A.3.3.1", WP: "WP3",
		Title: "Serviço E2 Conflict Mitigation Support (plataforma consumidora, xApps produtores)",
		Tests: []string{"conformance.TestRICARCH_9_3_3_6_1_InformationAndProcessing"},
		Note:  "mensagens proprietárias: o serviço não está na RICAPI R005 v03.00"},
	{ID: "RICARCH-9.3.3.6.1", Doc: ricarch, Kind: TS, Ref: "§9.3.3.6.1", WP: "WP3",
		Title: "Conflict Mitigation Processing e Information, só para xApps que declaram suporte",
		Tests: []string{"conformance.TestRICARCH_9_3_3_6_1_InformationAndProcessing"}},
	{ID: "RICARCH-9.3.3.6.2", Doc: ricarch, Kind: TS, Ref: "§9.3.3.6.2", WP: "WP3",
		Title: "Conflict Avoidance Negotiation indireta (relay), limite de M ofertas e registro do acordo",
		Tests: []string{"conformance.TestRICARCH_9_3_3_6_2_Negotiation"},
		Note:  "negociação direta (opção 1) não implementada; a opção 2 basta ao procedimento"},

	// ---------------- WG3 RICAPI (TS) ----------------
	{ID: "RICAPI-6.2.3.1", Doc: ricapi, Kind: TS, Ref: "§6.2.3.1", WP: "WP7",
		Title: "E2 Control: avaliação de conflito pela plataforma; Success, Reject (Control conflict) e Failure",
		Tests: []string{"e2control.TestE2ControlProcedure", "e2control.TestE2ControlRejectsInvalidRequests", "cmf.TestControlSetIsAtomic",
			"e2control.TestE2ControlAwaitsE2NodeResponse", "e2control.TestE2ControlAckInstancePool", "e2codec.TestDecodeControlResponse", "e2codec.TestDecodeControlResponseRejects"},
		Note: "com awaitAck, Success só depois do RIC Control Acknowledge do E2 Node, casado pelo RICrequestID; Failure do E2 Node (causa E2AP) ou sem resposta: Failure e revogação. " +
			"Requer a rota 12041/12042 (deploy/rtmgr-routes.sh) e, no testbed, o e2sim com patches/e2sim do O-RAN_IACM_NORI. Sem awaitAck, Success indica entrega ao E2 Termination"},
	{ID: "RICAPI-6.3.4.2.2.3", Doc: ricapi, Kind: TS, Ref: "§6.3.4.2.2.3, §6.3.4.2.3, §10.2.1", WP: "WP7",
		Title: "E2_Control_API em gRPC com o .proto normativo",
		Tests: []string{"conformance.TestRICAPI_ProtoIsNormative"},
		Note:  "api/ricapi/*.proto extraídos da especificação; só go_package acrescentado"},
	{ID: "RICAPI-6.1.1", Doc: ricapi, Kind: TS, Ref: "§6.1.1, §6.3.5.2", WP: "WP7",
		Title: "APIs E2 em gRPC com Protocol Buffers", Declared: KnownNonConformity,
		Note: "E2 Control atende (gRPC); E2 Guidance continua em REST/JSON porque a RICAPI não define as mensagens"},
	{ID: "RICAPI-10.1.2", Doc: ricapi, Kind: TS, Ref: "§10.1.2", WP: "WP1",
		Title: "xApp ID como UUID", Tests: []string{"security.TestIdentityFromCert"}},

	// ---------------- WG11 SRCS (TS) ----------------
	{ID: "SRCS-SEC-CTL-NEAR-RT-1", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "mTLS com X.509v3 nas APIs transacionais (REST e gRPC)",
		Tests: []string{"conformance.TestSRCS_SEC_CTL_NEAR_RT_1_6_MutualTLS", "e2control.TestE2ControlSecurity"},
		Note:  "vale com security.mode=enforce; em off (padrão) as APIs continuam em HTTP"},
	{ID: "SRCS-SEC-CTL-NEAR-RT-6", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "TLS para confidencialidade e integridade nas APIs transacionais",
		Tests: []string{"conformance.TestSRCS_SEC_CTL_NEAR_RT_1_6_MutualTLS"}},
	{ID: "SRCS-SEC-CTL-NEAR-RT-2", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "-",
		Title: "IPsec/IKEv2 nas APIs de tempo crítico sem TLS (RMR, E2)", Declared: KnownNonConformity,
		Note: "RMR e SCTP sem proteção no testbed; depende da implantação (CNI/IPsec), fora do código do CM"},
	{ID: "SRCS-SEC-CTL-NEAR-RT-7", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "-",
		Title: "IPsec para confidencialidade e integridade das APIs de tempo crítico", Declared: KnownNonConformity,
		Note: "idem SEC-CTL-NEAR-RT-2"},
	{ID: "SRCS-SEC-CTL-NEAR-RT-3", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "OAuth 2.0, Client Credentials Grant sobre mTLS",
		Tests: []string{"conformance.TestSRCS_SEC_CTL_NEAR_RT_3_OAuth", "security.TestOAuthCertificateBoundTokens"},
		Note:  "o CM emite os próprios tokens (servidor de autorização mínimo do testbed); a plataforma O-RAN SC não oferece um"},
	{ID: "SRCS-SEC-CTL-NEAR-RT-3A", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "Direitos sobre os serviços da plataforma como recursos",
		Tests: []string{"security.TestModes", "conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_Authorization"}},
	{ID: "SRCS-SEC-CTL-NEAR-RT-3B", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "Mínimo privilégio por xApp (operação, célula, parâmetro, E2 Node)",
		Tests: []string{"security.TestModes", "e2control.TestE2ControlSecurity"}},
	{ID: "SRCS-SEC-CTL-NEAR-RT-3C", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1/WP7",
		Title: "Autorização imposta nas APIs E2 Control e E2 Guidance",
		Tests: []string{"conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_Authorization", "e2control.TestE2ControlSecurity"},
		Note:  "E2 Subscription e SDL ficam no submgr e no dbaas, fora do CM"},
	{ID: "SRCS-SEC-CTL-NEAR-RT-3C-RMR", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP7",
		Title: "Só xApps autorizados iniciam RIC Control: sem caminho RMR direto xApp → E2 Termination", Declared: KnownNonConformity,
		Tests: []string{"conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_NoDirectRMRPath"}, Cluster: true,
		Note: "fechado no nó por deploy/e2term-guard (o flannel não impõe deploy/networkpolicy-e2term.yaml); vale só com o guard implantado e todos os xApps benignos na E2 Control API (run_experiment.sh --e2term-guard)"},
	{ID: "SRCS-SEC-CTL-NEAR-RT-12", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "Registro do xApp com emissão de certificado pela RA da plataforma", Declared: KnownNonConformity,
		Note: "a PKI do testbed é provisionada fora do registro; o CM só verifica a identidade no certificado"},
	{ID: "SRCS-SEC-CTL-NEAR-RT-13", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "xApp ID UUID v4", Tests: []string{"security.TestIdentityFromCert", "security.TestConfigValidation"}},
	{ID: "SRCS-SEC-CTL-NEAR-RT-14", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "xApp ID como URI-ID urn:uuid no subjectAltName",
		Tests: []string{"security.TestIdentityFromCert", "conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_Authorization"}},
	{ID: "SRCS-SEC-CTL-NEAR-RT-18", Doc: srcs, Kind: TS, Ref: "§5.1.3", WP: "WP1",
		Title: "Validação de valor e de taxa dos dados das APIs E2, com evento de segurança",
		Tests: []string{"conformance.TestSRCS_SEC_CTL_NEAR_RT_18_InputValidation", "security.TestRateLimit", "e2control.TestE2ControlSecurity"}},
	{ID: "SRCS-REQ-SEC-SLM-TESS-1", Doc: srcs, Kind: TS, Ref: "§5.3 (SLM)", WP: "WP4",
		Title: "Log de segurança persistido", Tests: []string{"security.TestAuditFileRotation"},
		Note: "arquivo JSON Lines (security.auditFile) num volume do pod"},
	{ID: "SRCS-REQ-SEC-SLM-TESS-10", Doc: srcs, Kind: TS, Ref: "§5.3 (SLM)", WP: "WP4",
		Title: "Rotação do log por tamanho", Tests: []string{"security.TestAuditFileRotation"}},
	{ID: "SRCS-REQ-SEC-SLM-TESS-11", Doc: srcs, Kind: TS, Ref: "§5.3 (SLM)", WP: "WP4",
		Title: "Rotação configurável em intervalos regulares e por tamanho máximo",
		Tests: []string{"security.TestAuditTimeRotation", "security.TestAuditTimeRotationWithoutEvents",
			"security.TestAuditRestartAndReconfiguration", "security.TestAuditRotationConfig", "security.TestAuditFileRotation"},
		Note: "auditRotateSeconds (alinhado a 00:00 UTC), auditMaxBytes, auditKeep"},
	{ID: "SRCS-REQ-SEC-SLM-TESS-12", Doc: srcs, Kind: TS, Ref: "§5.3 (SLM)", WP: "WP4",
		Title: "Registro de toda reconfiguração da rotação do log",
		Tests: []string{"security.TestAuditRestartAndReconfiguration"},
		Note:  "evento log_rotation_configured na primeira execução e a cada mudança (a configuração vale no reinício do CM)"},
	{ID: "SRCS-REQ-SEC-SLM-1", Doc: srcs, Kind: TS, Ref: "§5.3 (SLM)", WP: "WP4",
		Title: "Geração e transmissão dos logs de segurança", Declared: KnownNonConformity,
		Note: "eventos gerados (log e arquivo); a transmissão a um coletor central (SMO) não existe"},

	// ---------------- WG3 ConMit (TR, alinhamento) ----------------
	{ID: "ConMit-4.2.1", Doc: conmit, Kind: TR, Ref: "§4.2.1", Declared: Adopted,
		Title: "Conflitos diretos, indiretos e implícitos", Note: "cmf/cdagent.go, cmf/pmon.go"},
	{ID: "ConMit-5.1.1", Doc: conmit, Kind: TR, Ref: "§5.1.1 (KI#1)", Declared: Adopted,
		Title: "Detecção pré-ação", Note: "para controles de handover e, com groupDetection, para os parâmetros dos grupos"},
	{ID: "ConMit-5.2.2", Doc: conmit, Kind: TR, Ref: "§5.2.2 (Sol#2)", Declared: Partial,
		Title: "Detecção direta E2SM pela plataforma",
		Note:  "a E2 Control API decodifica E2SM-RC Format1 (ELEMENT inteiro) e usa Global E2 Node ID e RAN Function ID; STRUCTURE/LIST são recusados"},
	{ID: "ConMit-5.2.3", Doc: conmit, Kind: TR, Ref: "§5.2.3 (Sol#3)", Declared: NotApplicable,
		Title: "Detecção E2SM pelos xApps", Note: "solução do lado do xApp"},
	{ID: "ConMit-5.2.4", Doc: conmit, Kind: TR, Ref: "§5.2.4 (Sol#4)", Declared: Partial,
		Title: "Detecção pós-ação por KPI", Note: "KPIs fixos (satisfação, PRB), não informados pelos xApps"},
	{ID: "ConMit-5.2.5", Doc: conmit, Kind: TR, Ref: "§5.2.5 (Sol#5)", Declared: Adopted,
		Title: "Detecção indireta com dependências configuradas pelo operador",
		Tests: []string{"cmf.TestGroupDetectionFollowsParameterGroups", "cmf.TestVerdictsMatchGolden"},
		Note:  "controls.cmf.groupDetection=true; desligado, a lista fixa reproduz os vereditos anteriores"},
	{ID: "ConMit-5.2.6", Doc: conmit, Kind: TR, Ref: "§5.2.6-5.2.7 (Sol#6, #7)", Declared: NotAdopted,
		Title: "Detecção pré-ação de conflitos implícitos com dependências parâmetro-KPI",
		Note:  "os ParameterGroups não descrevem dependências parâmetro-KPI"},
	{ID: "ConMit-6.2.1", Doc: conmit, Kind: TR, Ref: "§6.2.1 (Sol#1)", Declared: Partial,
		Title: "Resolução de conflitos diretos", Note: "prioridade (alternativa citada em §6.2.1.1); o valor comum (média/Nash) não é implementado"},
	{ID: "ConMit-7.2.1", Doc: conmit, Kind: TR, Ref: "§7.2.1 (Sol#1)", Declared: Adopted,
		Title: "Prevenção de conflito por negociação entre xApps",
		Tests: []string{"conformance.TestRICARCH_9_3_3_6_2_Negotiation"},
		Note:  "negociação indireta, com o CM como relay; o acordo é registrado mas ainda não restringe os vereditos"},

	// ---------------- WG11 xApps Security (TR, alinhamento) ----------------
	{ID: "xAppsSec-Sol11", Doc: xappsec, Kind: TR, Ref: "§6.12 (Sol#11, KI#3)", Declared: Partial,
		Title: "Mitigação de xApps conflitantes: guidance obrigatória",
		Note:  "a guidance não é exigida na subscrição (exigiria alterar o submgr); no caminho de controle, a E2 Control API (WP7) torna a avaliação do CM obrigatória"},
}
