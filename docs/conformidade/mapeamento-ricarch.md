# Mapeamento RICARCH/RICAPI → serviço → handler (WP3, item 3)

Origem das mensagens: **RICAPI** = definida na RICAPI R005 v03.00 (normativa);
**proprietária** = campos definidos aqui, porque a RICAPI não os define.

| Operação (RICARCH) | Ref. | Transporte | Rota / RPC | Handler | Mensagens | Origem |
|---|---|---|---|---|---|---|
| E2 Control | RICAPI §6.2.3.1 | gRPC (TLS 1.3, mTLS) | `ricapi.e2_control_api_grpc.v1.E2_Control_API/E2ControlProc` | `e2control.Server.E2ControlProc` | `E2ControlRequest` → `E2ControlSuccess` / `E2ControlReject` / `E2ControlFailure` | RICAPI (`api/ricapi/*.proto`) |
| E2 Guidance Request/Response | RICARCH §9.3.3.1 | REST | `POST /ric/v1/conflictmgr/e2guidance` | `procedures.API.handleE2Guidance` → `cmf.Framework.PreviewControl` | corpo de controle do CMF → `cmf.Guidance` | proprietária |
| E2 Guidance Modification | RICARCH §9.3.3.5 | REST + callback | `POST`/`DELETE /ric/v1/conflictmgr/e2guidance/subscriptions` | `handleGuidanceSubscribe`, `GuidanceNotifier` | `{callbackUrl, cells}`; notificação `GuidanceNotification` | proprietária |
| E2 Conflict Mitigation Information | RICARCH §9.3.3.6.1 | REST (CM cliente) | `POST /ric/v1/conflictmgr/cms/information` (gatilho) → `POST <xApp>/cms/information` | `CMSService.Request` | `{requestId, cell, context}` → `{data}` | proprietária |
| E2 Conflict Mitigation Processing | RICARCH §9.3.3.6.1 | REST (CM cliente) | idem, `kind=processing` → `POST <helper>/cms/processing` | `CMSService.Request` | idem | proprietária |
| E2 Conflict Avoidance Negotiation (Request/Response) | RICARCH §9.3.3.6.2 | REST (CM cliente) | `POST /ric/v1/conflictmgr/cms/negotiations` → `<xApp>/cms/negotiation/request` e `/response` | `CMSService.Negotiate` | `{negotiationKey, cell, overlaps, peers, maxOffers}`; `{agreement}` | proprietária |
| E2 Conflict Avoidance Negotiation Indication (relay) | RICARCH §9.3.3.6.2 opção 2 | REST (CM cliente) | `<xApp>/cms/negotiation/indication` | `CMSService.Negotiate` | `{round, offer, from}` → `{accept, offer}` | proprietária |
| Declaração de suporte ao CMS | RICARCH §9.3.3.6.1 (pressuposto) | REST | `POST`/`GET /ric/v1/conflictmgr/cms/xapps` | `handleCMSDeclare` | `{actor, endpoint, supports}` | proprietária |

Interfaces de operação e de experimento (não são APIs da RICAPI):
`/ric/v1/cmf/control`, `/evaluate`, `/pmdata`, `/parametergroups`,
`/conflicts`, `/tables/*`, `/results*`, `/metrics` e `/oauth/token`.

## IEs da E2 Control API usados pelo CM

| IE | Uso |
|---|---|
| Global E2 Node ID | só `gnb.global_gnb_id.gnb_id` (BitString 22 a 32 bits); vira a célula do CM pelo mapa `e2control.nodes`; desconhecido → Reject `GLOBAL_E2_NODE_ID_INVALID` |
| RAN Function ID | precisa estar em `e2control.ranFunctions` → senão Reject `RAN_FUNCTION_ID_INVALID` |
| E2 Control Header | obrigatório; repassado ao E2 Node sem interpretação |
| E2 Control Message | E2SM-RC Format1 decodificado (`e2codec`); cada RAN Parameter ID vira um parâmetro do CM por `e2control.parameters` |
| E2 Call Process ID | repassado no RICcontrolRequest e devolvido em Success/Failure |
| E2 Control Ack Request | repassado como RICcontrolAckRequest |
| E2 Control Timer | prazo do envio ao E2 Termination (ms) |
| Procedure Transaction ID | ecoado na resposta |
| Cause | `CONTROL_CONFLICT` (conflito ou contenção do ator), `E2AP_PROCEDURE_TIMEOUT` (falha no envio), causas de protocolo para PDU inválida |
