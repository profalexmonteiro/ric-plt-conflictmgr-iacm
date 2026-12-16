# Matriz de conformidade do IACM

Gerada por `conformance/run.sh` em 2026-12-16 09:44 UTC a partir de `go test -json ./...`.
Não edite à mão: o catálogo fica em `conformance/catalog.go`.

Legenda: 🟢 atende/adotada · 🟡 parcial · 🔴 não atende, não conformidade conhecida ou não adotada · ⚪ não se aplica

## Conformidade (TS)

Só um item com todos os testes aprovados nesta execução é "atende". Justificativa não torna um item conforme.

| Item | Documento | Ref. | O que se verifica | WP | Situação | Evidência / observação |
|---|---|---|---|---|---|---|
| RICARCH-6.2.3 | WG3 RICARCH R005 v09.00 | §6.2.3 | Conflict Mitigation como função da plataforma Near-RT RIC | base | 🟢 atende | `conformance.TestRICARCH_6_2_3_PlatformFunction` ✔ |
| RICARCH-6.2.6.2 | WG3 RICARCH R005 v09.00 | §6.2.6.2 | Fault supervision e provisioning da plataforma por O1 | WP4 | 🔴 não conformidade conhecida | o CM expõe métricas (/ric/v1/cmf/metrics) e eventos de segurança, mas não há integração com o O1 mediator nem modelo de FM/provisionamento |
| RICARCH-6A.2.3.4 | WG3 RICARCH R005 v09.00 | §6A.2.3.4 | Serviço E2 Guidance exposto aos xApps | WP2 | 🟢 atende | `conformance.TestRICARCH_9_3_3_1_GuidanceRequestResponse` ✔; mensagens proprietárias (REST/JSON): a RICAPI não define os campos nem o .proto |
| RICARCH-9.3.3.1 | WG3 RICARCH R005 v09.00 | §9.3.3.1 | E2 Guidance Request/Response: indicação de conflito e recomendação, sem efeito colateral | WP2 | 🟢 atende | `conformance.TestRICARCH_9_3_3_1_GuidanceRequestResponse` ✔; `cmf.TestPreviewIsSideEffectFreeAndRecommends` ✔ |
| RICARCH-9.3.3.5 | WG3 RICARCH R005 v09.00 | §9.3.3.5 | E2 Guidance Modification: a plataforma sinaliza orientação alterada | WP2 | 🟢 atende | `conformance.TestRICARCH_9_3_3_5_GuidanceModification` ✔; `cmf.TestGuidanceChangeHandler` ✔ |
| RICARCH-6A.3.3.1 | WG3 RICARCH R005 v09.00 | §6A.3.3.1 | Serviço E2 Conflict Mitigation Support (plataforma consumidora, xApps produtores) | WP3 | 🟢 atende | `conformance.TestRICARCH_9_3_3_6_1_InformationAndProcessing` ✔; mensagens proprietárias: o serviço não está na RICAPI R005 v03.00 |
| RICARCH-9.3.3.6.1 | WG3 RICARCH R005 v09.00 | §9.3.3.6.1 | Conflict Mitigation Processing e Information, só para xApps que declaram suporte | WP3 | 🟢 atende | `conformance.TestRICARCH_9_3_3_6_1_InformationAndProcessing` ✔ |
| RICARCH-9.3.3.6.2 | WG3 RICARCH R005 v09.00 | §9.3.3.6.2 | Conflict Avoidance Negotiation indireta (relay), limite de M ofertas e registro do acordo | WP3 | 🟢 atende | `conformance.TestRICARCH_9_3_3_6_2_Negotiation` ✔; negociação direta (opção 1) não implementada; a opção 2 basta ao procedimento |
| RICAPI-6.2.3.1 | WG3 RICAPI R005 v03.00 | §6.2.3.1 | E2 Control: avaliação de conflito pela plataforma; Success, Reject (Control conflict) e Failure | WP7 | 🟢 atende | `e2control.TestE2ControlProcedure` ✔; `e2control.TestE2ControlRejectsInvalidRequests` ✔; `cmf.TestControlSetIsAtomic` ✔; `e2control.TestE2ControlAwaitsE2NodeResponse` ✔; `e2control.TestE2ControlAckInstancePool` ✔; `e2codec.TestDecodeControlResponse` ✔; `e2codec.TestDecodeControlResponseRejects` ✔; com awaitAck, Success só depois do RIC Control Acknowledge do E2 Node, casado pelo RICrequestID; Failure do E2 Node (causa E2AP) ou sem resposta: Failure e revogação. Requer a rota 12041/12042 (deploy/rtmgr-routes.sh) e, no testbed, o e2sim com patches/e2sim do O-RAN_IACM_NORI. Sem awaitAck, Success indica entrega ao E2 Termination |
| RICAPI-6.3.4.2.2.3 | WG3 RICAPI R005 v03.00 | §6.3.4.2.2.3, §6.3.4.2.3, §10.2.1 | E2_Control_API em gRPC com o .proto normativo | WP7 | 🟢 atende | `conformance.TestRICAPI_ProtoIsNormative` ✔; api/ricapi/*.proto extraídos da especificação; só go_package acrescentado |
| RICAPI-6.1.1 | WG3 RICAPI R005 v03.00 | §6.1.1, §6.3.5.2 | APIs E2 em gRPC com Protocol Buffers | WP7 | 🔴 não conformidade conhecida | E2 Control atende (gRPC); E2 Guidance continua em REST/JSON porque a RICAPI não define as mensagens |
| RICAPI-10.1.2 | WG3 RICAPI R005 v03.00 | §10.1.2 | xApp ID como UUID | WP1 | 🟢 atende | `security.TestIdentityFromCert` ✔ |
| SRCS-SEC-CTL-NEAR-RT-1 | WG11 SRCS R005 v16.00 | §5.1.3 | mTLS com X.509v3 nas APIs transacionais (REST e gRPC) | WP1 | 🟢 atende | `conformance.TestSRCS_SEC_CTL_NEAR_RT_1_6_MutualTLS` ✔; `e2control.TestE2ControlSecurity` ✔; vale com security.mode=enforce; em off (padrão) as APIs continuam em HTTP |
| SRCS-SEC-CTL-NEAR-RT-6 | WG11 SRCS R005 v16.00 | §5.1.3 | TLS para confidencialidade e integridade nas APIs transacionais | WP1 | 🟢 atende | `conformance.TestSRCS_SEC_CTL_NEAR_RT_1_6_MutualTLS` ✔ |
| SRCS-SEC-CTL-NEAR-RT-2 | WG11 SRCS R005 v16.00 | §5.1.3 | IPsec/IKEv2 nas APIs de tempo crítico sem TLS (RMR, E2) | - | 🔴 não conformidade conhecida | RMR e SCTP sem proteção no testbed; depende da implantação (CNI/IPsec), fora do código do CM |
| SRCS-SEC-CTL-NEAR-RT-7 | WG11 SRCS R005 v16.00 | §5.1.3 | IPsec para confidencialidade e integridade das APIs de tempo crítico | - | 🔴 não conformidade conhecida | idem SEC-CTL-NEAR-RT-2 |
| SRCS-SEC-CTL-NEAR-RT-3 | WG11 SRCS R005 v16.00 | §5.1.3 | OAuth 2.0, Client Credentials Grant sobre mTLS | WP1 | 🟢 atende | `conformance.TestSRCS_SEC_CTL_NEAR_RT_3_OAuth` ✔; `security.TestOAuthCertificateBoundTokens` ✔; o CM emite os próprios tokens (servidor de autorização mínimo do testbed); a plataforma O-RAN SC não oferece um |
| SRCS-SEC-CTL-NEAR-RT-3A | WG11 SRCS R005 v16.00 | §5.1.3 | Direitos sobre os serviços da plataforma como recursos | WP1 | 🟢 atende | `security.TestModes` ✔; `conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_Authorization` ✔ |
| SRCS-SEC-CTL-NEAR-RT-3B | WG11 SRCS R005 v16.00 | §5.1.3 | Mínimo privilégio por xApp (operação, célula, parâmetro, E2 Node) | WP1 | 🟢 atende | `security.TestModes` ✔; `e2control.TestE2ControlSecurity` ✔ |
| SRCS-SEC-CTL-NEAR-RT-3C | WG11 SRCS R005 v16.00 | §5.1.3 | Autorização imposta nas APIs E2 Control e E2 Guidance | WP1/WP7 | 🟢 atende | `conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_Authorization` ✔; `e2control.TestE2ControlSecurity` ✔; E2 Subscription e SDL ficam no submgr e no dbaas, fora do CM |
| SRCS-SEC-CTL-NEAR-RT-3C-RMR | WG11 SRCS R005 v16.00 | §5.1.3 | Só xApps autorizados iniciam RIC Control: sem caminho RMR direto xApp → E2 Termination | WP7 | 🔴 não conformidade conhecida | `conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_NoDirectRMRPath` (pulado: rode com IACM_CLUSTER_CHECK=1 no cluster); fechado no nó por deploy/e2term-guard (o flannel não impõe deploy/networkpolicy-e2term.yaml); vale só com o guard implantado e todos os xApps benignos na E2 Control API (run_experiment.sh --e2term-guard) |
| SRCS-SEC-CTL-NEAR-RT-12 | WG11 SRCS R005 v16.00 | §5.1.3 | Registro do xApp com emissão de certificado pela RA da plataforma | WP1 | 🔴 não conformidade conhecida | a PKI do testbed é provisionada fora do registro; o CM só verifica a identidade no certificado |
| SRCS-SEC-CTL-NEAR-RT-13 | WG11 SRCS R005 v16.00 | §5.1.3 | xApp ID UUID v4 | WP1 | 🟢 atende | `security.TestIdentityFromCert` ✔; `security.TestConfigValidation` ✔ |
| SRCS-SEC-CTL-NEAR-RT-14 | WG11 SRCS R005 v16.00 | §5.1.3 | xApp ID como URI-ID urn:uuid no subjectAltName | WP1 | 🟢 atende | `security.TestIdentityFromCert` ✔; `conformance.TestSRCS_SEC_CTL_NEAR_RT_3C_Authorization` ✔ |
| SRCS-SEC-CTL-NEAR-RT-18 | WG11 SRCS R005 v16.00 | §5.1.3 | Validação de valor e de taxa dos dados das APIs E2, com evento de segurança | WP1 | 🟢 atende | `conformance.TestSRCS_SEC_CTL_NEAR_RT_18_InputValidation` ✔; `security.TestRateLimit` ✔; `e2control.TestE2ControlSecurity` ✔ |
| SRCS-REQ-SEC-SLM-TESS-1 | WG11 SRCS R005 v16.00 | §5.3 (SLM) | Log de segurança persistido | WP4 | 🟢 atende | `security.TestAuditFileRotation` ✔; arquivo JSON Lines (security.auditFile) num volume do pod |
| SRCS-REQ-SEC-SLM-TESS-10 | WG11 SRCS R005 v16.00 | §5.3 (SLM) | Rotação do log por tamanho | WP4 | 🟢 atende | `security.TestAuditFileRotation` ✔ |
| SRCS-REQ-SEC-SLM-TESS-11 | WG11 SRCS R005 v16.00 | §5.3 (SLM) | Rotação configurável também por tempo | WP4 | 🔴 não conformidade conhecida | só rotação por tamanho |
| SRCS-REQ-SEC-SLM-1 | WG11 SRCS R005 v16.00 | §5.3 (SLM) | Geração e transmissão dos logs de segurança | WP4 | 🔴 não conformidade conhecida | eventos gerados (log e arquivo); a transmissão a um coletor central (SMO) não existe |

## Alinhamento (TR, informativos)

Um TR não cria requisito: aqui se registra se a solução foi adotada.

| Item | Documento | Ref. | O que se verifica | WP | Situação | Evidência / observação |
|---|---|---|---|---|---|---|
| ConMit-4.2.1 | WG3 ConMit R004 v01.00 | §4.2.1 | Conflitos diretos, indiretos e implícitos |  | 🟢 adotada | cmf/cdagent.go, cmf/pmon.go |
| ConMit-5.1.1 | WG3 ConMit R004 v01.00 | §5.1.1 (KI#1) | Detecção pré-ação |  | 🟢 adotada | para controles de handover e, com groupDetection, para os parâmetros dos grupos |
| ConMit-5.2.2 | WG3 ConMit R004 v01.00 | §5.2.2 (Sol#2) | Detecção direta E2SM pela plataforma |  | 🟡 parcial | a E2 Control API decodifica E2SM-RC Format1 (ELEMENT inteiro) e usa Global E2 Node ID e RAN Function ID; STRUCTURE/LIST são recusados |
| ConMit-5.2.3 | WG3 ConMit R004 v01.00 | §5.2.3 (Sol#3) | Detecção E2SM pelos xApps |  | ⚪ não se aplica | solução do lado do xApp |
| ConMit-5.2.4 | WG3 ConMit R004 v01.00 | §5.2.4 (Sol#4) | Detecção pós-ação por KPI |  | 🟡 parcial | KPIs fixos (satisfação, PRB), não informados pelos xApps |
| ConMit-5.2.5 | WG3 ConMit R004 v01.00 | §5.2.5 (Sol#5) | Detecção indireta com dependências configuradas pelo operador |  | 🟢 adotada | `cmf.TestGroupDetectionFollowsParameterGroups` ✔; `cmf.TestVerdictsMatchGolden` ✔; controls.cmf.groupDetection=true; desligado, a lista fixa reproduz os vereditos anteriores |
| ConMit-5.2.6 | WG3 ConMit R004 v01.00 | §5.2.6-5.2.7 (Sol#6, #7) | Detecção pré-ação de conflitos implícitos com dependências parâmetro-KPI |  | 🔴 não adotada | os ParameterGroups não descrevem dependências parâmetro-KPI |
| ConMit-6.2.1 | WG3 ConMit R004 v01.00 | §6.2.1 (Sol#1) | Resolução de conflitos diretos |  | 🟡 parcial | prioridade (alternativa citada em §6.2.1.1); o valor comum (média/Nash) não é implementado |
| ConMit-7.2.1 | WG3 ConMit R004 v01.00 | §7.2.1 (Sol#1) | Prevenção de conflito por negociação entre xApps |  | 🟢 adotada | `conformance.TestRICARCH_9_3_3_6_2_Negotiation` ✔; negociação indireta, com o CM como relay; o acordo é registrado mas ainda não restringe os vereditos |
| xAppsSec-Sol11 | WG11 xApps Security R005 v07.00 | §6.12 (Sol#11, KI#3) | Mitigação de xApps conflitantes: guidance obrigatória |  | 🟡 parcial | a guidance não é exigida na subscrição (exigiria alterar o submgr); no caminho de controle, a E2 Control API (WP7) torna a avaliação do CM obrigatória |

## Resumo

- TR ⚪ não se aplica: 1
- TR 🔴 não adotada: 1
- TR 🟡 parcial: 4
- TR 🟢 adotada: 4
- TS 🔴 não conformidade conhecida: 8
- TS 🟢 atende: 21
