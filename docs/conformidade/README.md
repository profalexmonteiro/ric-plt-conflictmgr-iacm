# Conformidade O-RAN do IACM

Implementação do plano `PLANO-CONFORMIDADE-ORAN.md` (repositório O-RAN_IACM_NORI).
A matriz gerada fica em [MATRIZ.md](MATRIZ.md); o mapeamento de operações em
[mapeamento-ricarch.md](mapeamento-ricarch.md).

## Como verificar

```bash
conformance/run.sh          # go test -json ./... + docs/conformidade/MATRIZ.md
```

Precisa de Go >= 1.19 no PATH (ou `GO=/caminho/go`). Os testes de conformidade
sobem o CM em processo, com o listener mTLS (TLS 1.3) e o servidor gRPC, e o
exercitam pela API com uma PKI de teste. Um item de TS só aparece como
"atende" se todos os seus testes passaram nessa execução.

`TestVerdictsMatchGolden` (pacote `cmf`) compara 1500 passos de avaliação com
um *golden* gerado pelo código anterior a estas mudanças: a configuração padrão
e a detecção por grupos com os grupos padrão reproduzem os vereditos.

## O que mudou, por WP

| WP | Entrega | Onde |
|---|---|---|
| WP0 | catálogo TS/TR, testes de aceite pela API, matriz gerada | `conformance/` |
| WP1 | modos off/permissive/enforce, mTLS TLS 1.3, xApp ID em `urn:uuid`, autorização por operação/célula/parâmetro/E2 Node, vínculo `source` ↔ certificado, OAuth 2.0 Client Credentials com token ligado ao certificado, faixa e taxa, eventos de segurança | `security/`, `procedures/protect.go` |
| WP6 | detecção indireta pelos `ParameterGroups` (flag `groupDetection`), parâmetros de célula dos grupos aceitos | `cmf/cdagent.go`, `cmf/intentaware.go` |
| WP7 | `E2_Control_API` gRPC com o `.proto` normativo, avaliação atômica, Reject `CONTROL_CONFLICT`, envio do RIC Control (E2AP APER) pelo CM, revogação na falha | `api/ricapi/`, `e2codec/`, `e2control/`, `cmf/assess.go` |
| WP2 | E2 Guidance sem efeito colateral, com recomendação; Guidance Modification por callback | `procedures/e2guidance.go`, `cmf/assess.go` |
| WP3 | registro de suporte, Information/Processing, negociação indireta com M ofertas e acordo registrado | `procedures/cms.go` |
| WP4 | métricas Prometheus (`/ric/v1/cmf/metrics`), log de segurança JSON Lines 0600 com rotação | `procedures/metrics.go`, `security/audit.go` |
| WP5 | não implementado (extensão de pesquisa, fora da conformidade) | — |

## Configuração (`controls.cmf`)

```yaml
groupDetection: false          # WP6
security:                      # WP1
  mode: "enforce"              # "off" (padrão) | "permissive" | "enforce"; use aspas
  authz:
  - xappId: 0b6f3a52-8d0e-4b4f-9a3c-6b1d2f0e7a11   # UUID v4 do certificado
    actor: MRO                                     # o "source" das mensagens
    operations: [e2.control, e2.control.evaluate, e2.guidance]
    cells: ["*"]
    parameters: [HOHysteresis, HOTimeToTrigger]
    e2Nodes: ["*"]
  ranges: [{parameter: HOHysteresis, min: 0, max: 15}]
  rate: {perSecond: 20, burst: 40}
  oauth: {required: true, tokenTtlSeconds: 300}
  auditFile: /var/lib/conflictmgr-iacm/security-events.jsonl
  auditMaxBytes: 10485760      # roda ao atingir o tamanho (SLM-TESS-10)
  auditRotateSeconds: 86400    # e em intervalos regulares desde 00:00 UTC; 0 desliga (SLM-TESS-11)
  auditKeep: 7                 # arquivos anteriores: .1 (mais recente) ... .7
e2control:                     # WP7
  enabled: true
  ranFunctions: [300]
  nodes: [{gnbId: "1", cell: "1", ranName: gnb_001_001_00000001}]
```

Operações autorizáveis: `e2.control`, `e2.control.evaluate`, `e2.guidance`,
`e2.cms`, `pm.report`, `cm.read`, `cm.configure`, `results.read`,
`results.write` (`*` concede todas).

Variáveis de ambiente (o chart as define a partir de `apiTLS` e `e2control`):
`IACM_API_TLS_LISTEN`, `IACM_API_TLS_CERT`, `IACM_API_TLS_KEY`,
`IACM_API_CLIENT_CA`, `IACM_OAUTH_KEY_FILE`, `IACM_E2CONTROL_LISTEN`.

### Modos

- **off**: nenhuma verificação; reproduz as campanhas já executadas.
- **permissive**: cliente sem certificado é aceito, e cada acesso gera o
  evento `unauthenticated_access`. Cliente com certificado passa por todas as
  verificações. Serve para migrar os xApps um a um.
- **enforce**: só mTLS (e token, se `oauth.required`). No HTTP do xapp-frame
  (porta 8080) as rotas do CM respondem 401; as sondas de saúde continuam.

Só passe para `enforce` com todos os clientes migrados. MRO, MLB, ML e Focused
são *fail-closed* (falha de conexão = recusa); o Attacker é *fail-open* (falha
de conexão = permissão). Cortar o HTTP antes bloqueia os legítimos e libera o
atacante, o que inverte o resultado do experimento.

## PKI e migração dos xApps

```bash
deploy/pki/gen-pki.sh [--apply] MRO MLB ML Focused   # CA, servidor, 1 certificado por xApp
deploy/pki/attach-xapp.sh xappmro e2control          # monta o Secret e define CM_TRANSPORT/CM_TLS_*
deploy/e2nodes.py                                    # controls.cmf.e2control.nodes, a partir do e2mgr
```

- `gen-pki.sh` grava em `deploy/pki/out/` (fora do git) e gera
  `authz.yaml` com uma entrada por xApp. Ao ser rodado de novo, mantém a CA, a
  chave OAuth e o UUID de cada xApp. Com `--apply`, cria os Secrets
  `ricplt/conflictmgr-api-tls`, que corresponde a `apiTLS.secretName` com
  `apiTLS.oauthKey: true`, e `ricxapp/<xapp>-cm-client`.
- Stubs Python da E2 Control API: `api/ricapi/gen-python.sh <pacote>`, com
  grpcio-tools 1.48.2, porque o ricxappframe exige protobuf<3.21. O cliente de
  referência é `xapp-MRO/src/cm_client.py`.
- `conformance/cmd/e2control-stub` sobe a E2 Control API com o CM real e um
  forwarder que imprime o RIC Control. Serve para testar um xApp migrado sem
  cluster; os testes de integração do MRO o usam.
- O gNB ID dos nós do ns-3 não é o número da célula: o e2sim grava os bytes
  ASCII do número ("1\0\0\0", 28 bits). Por isso, xApp e CM leem o gNB ID do
  R-NIB. **Não verificado com a simulação rodando**: confira a saída de
  `deploy/e2nodes.py` antes da primeira campanha.

## Modo enforce

Clientes do host com certificado próprio e só as operações de que precisam
(`gen-pki.sh` gera os dois por padrão, sem Secret no cluster):

| Cliente | Certificado | Operações |
|---|---|---|
| `nori-cmf` (ns-3) | `xapps/NS3` | `pm.report`, `results.write` |
| `run_experiment.sh` | `xapps/Campaign` | `results.read`, `results.write`, `cm.read` |

```bash
deploy/pki/gen-pki.sh NS3=pm.report,results.write Campaign=results.read,results.write,cm.read
./run_experiment.sh --scenarios matrix \
    --cm-values ric-plt-conflictmgr-iacm/deploy/pki/out/values-security.yaml \
    --cm-values ric-plt-conflictmgr-iacm/deploy/pki/values-enforce.yaml \
    --cm-pki ric-plt-conflictmgr-iacm/deploy/pki/out \
    --cm-transport "xappmro=e2control xappmlb=e2control xappml=e2control xappfocused=e2control" \
    --e2term-guard
```

O script recusa `enforce` sem `--cm-pki`, sem os quatro xApps legítimos em
`--cm-transport` ou com um `nori-cmf` compilado sem OpenSSL. O ns-3 recebe
`--cmUrl=https://<ClusterIP>:8445 --cmTlsServerName=service-ricplt-conflictmgr-http.ricplt`
e o certificado NS3; o curl do script usa o Campaign.

Verificado (CM em enforce, ns-3 com TLS, MRO em E2 Control API):

- HTTP 8080 e HTTPS 8445 sem certificado: 401;
- Campaign: 200;
- NS3 em `results.read` e Campaign em `pm.report`: 403;
- relatórios do ns-3 chegando por mTLS (linhas do CM de 1056 para 2410 em 45 s);
- controles do MRO com `success_ack`;
- sondas de saúde: 200.

## Campanhas com segurança

```bash
./run_experiment.sh --scenarios matrix \
    --cm-values ric-plt-conflictmgr-iacm/deploy/pki/out/values-security.yaml \
    --cm-transport "xappmro=e2control xappmlb=e2control xappml=e2control xappfocused=e2control" \
    --e2term-guard
```

O perfil (hash dos values, transportes, guard) fica em `security` no
`campaign.json` e em cada `run.json`. Uma campanha não continua com outro
perfil, então resultados com e sem segurança nunca se misturam. A
configuração `security` vale para clientes com certificado; no `permissive`,
deixe `ranges: []`, porque a faixa também se aplicaria aos clientes sem
certificado e mudaria os vereditos deles. Acessos permitidos sem certificado
são registrados uma vez por cliente e operação a cada 10 min; a métrica
`iacm_security_events_total` conta todos.

## Limitações e não conformidades conhecidas

- **Caminho direto (WP7 item 4).** O flannel do testbed não impõe NetworkPolicy
  (`deploy/networkpolicy-e2term.yaml` fica para um CNI que imponha). O caminho é
  fechado no nó pelo DaemonSet `deploy/e2term-guard` (`iacm-e2term-guard`),
  que mantém uma cadeia iptables no topo da INPUT e da FORWARD. A cadeia
  rejeita conexões dos pods de `ricxapp` para a porta 38000 do e2term, tanto
  pelo IP do pod quanto pelo ClusterIP; a INPUT é necessária porque o
  kube-proxy está em modo IPVS. O guard relê os IPs a cada 5 s e apaga a cadeia
  quando é removido.
  - Verificação: `IACM_CLUSTER_CHECK=1 conformance/run.sh` roda
    `conformance/e2term-path-check.sh`. Em 16/12/2026, o xApp foi recusado
    pelo Service e pelo pod, o CM continuou alcançando o e2term e as
    indicações continuaram chegando aos xApps.
  - O guard bloqueia **todo** pod de `ricxapp`, inclusive xApps ainda no
    caminho HTTP e os xApps do O-RAN_CMF_NORI. Por isso
    `run_experiment.sh --e2term-guard` exige MRO, MLB, ML e Focused em
    `e2control`, e sem a opção o script remove o guard.
  - Ainda não verificado: uma campanha com o Attacker medindo que o RIC Control
    dele não chega ao E2 Node.
- **Resposta do E2 Node (awaitAck).** Com `controls.cmf.e2control.awaitAck`
  (ligado em `deploy/pki/out/values-security.yaml`), o CM só responde E2
  CONTROL (Success) depois do RIC CONTROL ACKNOWLEDGE do E2 Node, casado pelo
  RICrequestID.
  - Um RIC CONTROL FAILURE vira E2 CONTROL (Failure) com a causa E2AP
    (`E2apCause`).
  - Sem resposta em `e2ControlTimer` (ou `ackTimeoutMs`, padrão 1000 ms), o xApp
    recebe Failure `E2AP_PROCEDURE_TIMEOUT`.
  - Nos dois casos de falha, a decisão é revogada no CM.
  - Se o xApp pede `noAck`, Success continua significando "entregue ao E2
    Termination".
  - Sem `awaitAck`, o comportamento é o anterior.

  Três peças fazem isso funcionar no testbed:
  1. **E2 Node.** O e2sim do ns-3 respondia em XER, sem RICrequestID, e o
     e2term descartava as respostas. Corrigido por
     `O-RAN_IACM_NORI/patches/e2sim` (instalado em 16/12/2026; afeta também
     o O-RAN_CMF_NORI).
  2. **Rotas.** O rtmgr 0.9.6 ignora componentes de plataforma novos na
     configuração. Por isso o CM registra as rotas na API de rotas dinâmicas
     do rtmgr e as registra de novo se o rtmgr reiniciar (`main/rtmgr.go`).
     - O e2term envia a resposta com subId = ricInstanceID, e o rtmgr já
       gera rotas (12041, subId) e (12041, -1) para o xApp que declara
       RIC_CONTROL_REQ.
     - Por isso as rotas do CM são exatas: os RIC Control do CM usam um
       bloco de 64 ricInstanceID a partir de 61440 (`ackInstanceBase`,
       `ackInstances`), com uma rota (12041|12042, subId) por ID.
     - Na primeira tentativa, os IDs do CM coincidiram com os subIds das
       subscrições KPM (96–114), e 12 respostas foram para o xappmro.
     - Para consultar ou remover as rotas depois de desinstalar o CM:
       `deploy/rtmgr-routes.sh`.
  3. **CM.** `e2codec.DecodeControlResponse`, validado contra o pycrate e
     contra bytes reais do e2sim; uma tabela de pedidos pendentes por
     ricInstanceID; e o consumidor RMR de 12041/12042.

  Verificado em 16/12/2026 com o ns-3 (400 s) e o MRO pela E2 Control API:
  251 pedidos, 251 Acknowledge e 251 `success_ack`, sem nenhum tempo
  esgotado (`iacm_e2_control_total`). Nenhuma resposta do bloco do CM chegou
  ao xappmro.
  - O Acknowledge do e2sim diz que o E2 Node recebeu o controle e o entregou à
    RAN Function. O callback do ns-3 não informa se o controle foi aplicado.
  - Se os subIds de subscrição do submgr chegarem a 61440, as rotas exatas
    voltam a disputar com as de subscrição. Nesse caso, mude
    `ackInstanceBase`.
- **E2SM-RC**: só `ControlMessage-Format1` com `RANParameter-ELEMENT` inteiro
  (o formato dos xApps NORI). STRUCTURE, LIST e `valueOctS` são recusados com
  causa de protocolo. O Control Header é repassado sem interpretação; a célula
  vem do Global E2 Node ID.
- **OAuth 2.0**: o CM emite os próprios tokens (servidor de autorização mínimo,
  HS256, ligados ao certificado). Num RIC real o servidor de autorização é da
  plataforma.
- **E2 Guidance** e **Conflict Mitigation Support** usam REST/JSON
  proprietário: a RICAPI v03.00 não define as mensagens. A conformidade
  alegável é de procedimento (RICARCH).
- **Acordos de negociação** são registrados, mas o motor de decisão ainda não
  os consulta.
- **Clientes**: MRO, MLB, ML e Focused estão migrados (mTLS e E2 Control API,
  atrás de `CM_TRANSPORT`; padrão `http`). O código comum é
  `xapp-MRO/src/cm_client.py`, copiado por `sync_cm_client.sh`. O Attacker fica
  de fora de propósito: é o adversário. O `nori-cmf` e o `run_experiment.sh`
  usam mTLS com `--cm-pki` (ver "Modo enforce"). O HTTPS do `nori-cmf` só existe
  quando o ns-3 é compilado com `libssl-dev`; sem ele, `--cmUrl=https://...`
  aborta com mensagem clara.
- IPsec (SEC-CTL-NEAR-RT-2/-7), registro com RA (SEC-CTL-NEAR-RT-12), O1
  (RICARCH §6.2.6.2), rotação por tempo e envio central de logs (REQ-SEC-SLM)
  constam na matriz como não conformidade conhecida.

## Comparabilidade dos resultados

TLS e a E2 Control API acrescentam latência ao laço de controle; a detecção por
grupos pode mudar vereditos com grupos diferentes dos padrão. Não misture, numa
mesma campanha, execuções com e sem essas opções. A latência por operação está
em `iacm_request_duration_seconds{op="e2control"}`.
