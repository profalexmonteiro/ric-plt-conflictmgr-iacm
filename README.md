# Intent-Aware Conflict Manager

Componente Go do Near-RT RIC para o experimento NORI. O `Framework` coordena
o `CDAgent`, o `PMon`, o `CRAgent` e o banco sob um mutex. O CD Agent detecta
e atribui origem. O PMon identifica o impacto. O CR Agent arbitra e aplica a
contenção. As revisões entram no estado ativo após a gravação da autorização.

## Intent-Aware CMF do chord

O CMF executa `intent_aware_origin_cmf` e integra o núcleo de
atribuição de origem de `chord/src/domain/originAttribution` às rotas
`POST /ric/v1/cmf/evaluate` e `POST /ric/v1/cmf/pmdata` do NORI.

- **CD Agent.** Compara revisões vigentes de CIO, histerese e TTT por célula.
  Um conflito direto requer valores divergentes. O indireto é registrado e
  passa a ser arbitrado quando a célula tem um episódio recente de violação.
- **PMon.** Agrupa relatórios PM com o mesmo timestamp do NORI e fecha a rodada
  na chegada do próximo timestamp. Converte satisfação em permil para [0,1],
  usa limiar 0,8 e compara a queda com a mediana das células sem controle
  recente. A admissão é síncrona por parâmetro e usa a última rodada fechada.
- **CR Agent.** Usa o registro em `controls.cmf.intent.scopes`, a ordem de
  `controls.cmf.priority` e o relógio do CMF. Em empate, preserva a revisão
  vigente. Atribuição adversária exige dois tipos distintos de evidência e
  probabilidade de pelo menos 0,8. Restrição e suspensão valem cinco segundos.
  Configure a janela de evidências em `controls.cmf.intent.windowMs`
  (3.000 por padrão).
- **CM Database.** Registra as autorizações no backend configurado, incluindo
  SDL. Mantém episódios, restrições e evidências da janela em memória do pod.
  Os sinais podem ser consultados em `GET /ric/v1/cmf/conflicts`.

O cenário `intent_aware_origin_cmf` é o padrão de `../run_experiment.sh`.
MRO e MLB exigem um veredito `allowed: true` para enviar o controle à RAN.
A resposta `allowed` autoriza uma proposta E2. A confirmação da atuação e o
rollback automático exigem confirmação da revisão instalada e um atuador E2,
que o contrato NORI atual não fornece. A recomendação de ajuste A1 aparece
como alarme. A atualização de políticas A1 exige um adaptador do ambiente.

A atribuição por proveniência depende de telemetria e evidências confiáveis.
`RecordIntentObservation` recebe leituras e escritas SDL atestadas e diagnósticos
do operador. A rota opcional `POST /ric/v1/cmf/intent/evidence` exige
`IACM_EVIDENCE_URI` e uma cadeia de certificado cliente já verificada pelo
servidor Go. O HTTP padrão do xapp-frame serve à bancada e não fornece mTLS.
Para operação fora do laboratório, autentique e vincule o principal a `source`
na admissão e restrinja a publicação de PM e o encaminhamento de E2 Control no
gateway da plataforma. A bancada atual não instala um coletor de proveniência
do SDL.

## Execução por ciclos com confirmação

[Contrato OpenAPI da API de ciclos](docs/api/cycles.openapi.yaml).

Habilite `controls.cmf.intent.cycleOnly: true` para o fluxo de paridade com o
Chord. Nesse modo, as rotas síncronas `/evaluate`, `/control` e `/pmdata`
recusam entrada de atuação. O gateway fecha um lote com propostas, KPIs e
evidências e o Serviço HTTPS avalia as propostas em ordem estável de prioridade.

- `POST /ric/v1/cmf/intent/cycles` recebe `sequence` (começa em 1), `timeMs`
  crescente, `allowArbitration` e as listas `proposals`, `kpis`, `evidence`.
  Uma proposta contém `id`, `actor`, `cell`, `durationMs` e `controls`
  (pares `parameter` e `value`). Todos os parâmetros da proposta formam um
  grupo. Um KPI contém `cell` e `satisfaction`, `load` ou ambos em [0,1].
  As evidências são enviadas na ordem de observação.
- A resposta conserva `decisions`, `signals` e, enquanto houver trabalho,
  uma única operação `pending`. O gateway envia `sequence`, `operationId`
  e `outcome` para `POST /ric/v1/cmf/intent/cycles/ack` e usa a próxima
  resposta para continuar. Um `apply` confirmado com `applied` deve trazer
  `previous` com os valores efetivamente substituídos. `rejected` registra
  uma recusa definitiva da aplicação na RAN. Em caso de resultado incerto,
  o gateway reconcilia a operação antes de confirmar.
- Um `rollback` exige comparação atômica de `expectedRevision` e
  `expectedValue` com a revisão instalada. O gateway devolve `stale` se
  outra revisão já substituiu a esperada. Um `sdl_restrict` revoga a escrita
  para `actor` até `throughCycle` inclusive. Esse efeito precisa ser confirmado
  antes de o CMF liberar a próxima operação. `procedures.CycleBridge` implementa
  o protocolo HTTP e delega essas ações a um `CycleActuator` idempotente.
- Configure envelopes A1 em `controls.cmf.intent.policies` (campos `actor`,
  `parameter`, `min` e `max`). O veredito registra proposta e valor efetivo
  em `adjustments`. `controls.cmf.intent.tuning` permite ajustar os limiares
  e os prazos em ciclos do agente. As prioridades vêm do registro do operador.
- O diário encadeado por HMAC compromete a entrada e os ACKs antes de
  publicar efeitos ou revisões. No reinício, reconstrói o ciclo em andamento
  e verifica se as operações reconstituídas coincidem com as confirmadas.
  Reutilize o mesmo lote após timeout. O gateway deve deduplicar o
  `operationId` na plataforma. Use um único escritor e uma área SDL
  autorizada para o CMF. O diário é limitado a 64 MiB e 65.536 registros,
  e a admissão recusa novos ciclos quando o espaço reservado termina.
  Política ou chave alterada exige uma transição coordenada para outro
  diário. Para detectar remoção de um sufixo inteiro, é necessária uma
  âncora externa do diário.

No Helm, configure `conflictmgr.cycleTLS.secretName`,
`conflictmgr.cycleTLS.gatewayURI` e, se necessário, `conflictmgr.cycleTLS.port`.
O Secret contém `tls.crt`, `tls.key`, `client-ca.crt` e `journal-key.hex`
(32 a 64 bytes aleatórios em hexadecimal). Use uma réplica e
`controls.db.backend: sdl` para preservar o diário após reinício.

O modo síncrono permanece a configuração padrão da bancada existente.
A habilitação do fluxo por ciclos pressupõe um gateway com confirmação
de aplicação E2, comparação de revisão para rollback e controle de acesso
SDL. Os handlers legados dos xApps NORI enviam controles individualmente e
ainda não preenchem esse contrato. Os testes de integração usam mTLS real
com um atuador local de teste.

## Interface REST

| Rota | Uso |
| --- | --- |
| `POST /ric/v1/cmf/evaluate` ou `POST /ric/v1/cmf/control` | Avalia uma proposta de controle. Aceita o formato NORI `source`, `cellId`, `parameterId` e `value`, ou a mensagem com `targetCell`, `targetParameter` e `targetValue`. |
| `POST /ric/v1/cmf/pmdata` | Recebe satisfação por célula em `QoS.MeanUeSatisfactionPermille` e carga de DL em `RRU.PrbUsedDl`. |
| `GET /ric/v1/cmf/conflicts` | Lista os sinais recentes de sobreposição, atribuição e contenção. |
| `POST /ric/v1/cmf/intent/evidence` | Recebe observações autenticadas quando a identidade do observador está configurada. |
| `GET /ric/v1/cmf/tables/{table}` | Consulta registros SDL, incluindo as tabelas históricas quando presentes. |
| `GET /ric/v1/cmf/parametergroups` e `PUT /ric/v1/cmf/parametergroups` | Consulta e atualiza o catálogo de grupos. Com `controls.cmf.groupDetection: true`, a detecção indireta segue os grupos; desligada (padrão), usa o grupo de handover do `chord`. |
| `POST /ric/v1/conflictmgr/e2guidance` | E2 Guidance (RICARCH §9.3.3.1): mesmo corpo de `/evaluate`; responde se a proposta conflita e, se der, um valor admitido (`recommendation`), sem alterar o estado do CM. |
| `POST`/`DELETE /ric/v1/conflictmgr/e2guidance/subscriptions` | E2 Guidance Modification (§9.3.3.5): callback chamado quando uma decisão admitida muda a orientação de uma célula. |
| `POST /ric/v1/conflictmgr/cms/{xapps,information,negotiations}` | E2 Conflict Mitigation Support (§9.3.3.6): o CM consulta xApps que declararam suporte e conduz a negociação indireta. |
| `GET /ric/v1/cmf/metrics` | Métricas no formato do Prometheus. |
| `POST /ric/v1/cmf/oauth/token` | OAuth 2.0 Client Credentials, só no listener mTLS. |
| gRPC `E2_Control_API/E2ControlProc` | E2 Control da RICAPI §6.2.3 com imposição do veredito (`controls.cmf.e2control.enabled`). |

Segurança (mTLS, autorização por xApp, OAuth 2.0, validação de faixa e taxa)
e conformidade com as especificações O-RAN: ver
[docs/conformidade/README.md](docs/conformidade/README.md) e a matriz gerada
por `conformance/run.sh`.

Exemplo NORI, com CIO em dB:

```json
{"source":"MLB","cellId":20,"parameterId":1,"value":2.5}
```

Uma resposta com `allowed: false` pode incluir `reason` e, em caso de
arbitragem, `winner`. Os IDs 1, 2 e 3 representam CIO, histerese e TTT.

## Arquivos CSV de resultados
O CM grava os arquivos de resultados da avaliação do artigo exatamente no layout do diretório
`simulation_results` do repositório suplementar (pacote `csvresults`):
```
results/<cenário>/<tipo>_<Wed_Aug_3_16-34-11_2022>_<usuáriosPorBS>_<tag>.csv
```
O cenário padrão é `intent_aware_origin_cmf`, com a tag `intentAware`.

| Arquivo | Colunas | Origem |
|---------|---------|--------|
| `avail` | `time,availability` | disponibilidade média das BSs (média do numpy dos valores bs) |
| `lb` | `time,lb ratio` | índice de justiça de Jain das cargas das BSs (1 - disponibilidade) |
| `satis` | `time,satisfaction` | satisfação média dos usuários informada pela RAN (`nan`: nenhum usuário) |
| `bs-<id>` | `time,current bs,availability,cio,hyst,ttt` | disponibilidade informada pela RAN; cio / hyst / ttt = última decisão de `HOMeasurementOffset` / `HOHysteresis` / `HOTimeToTrigger` **permitida pelo CM** |
| `ho` | `time,previous bs,current bs,user,conn_sinr,x pos,y pos` | eventos de handover da RAN |
| `pp` | `time,current bs,user,conn_sinr,x pos,y pos,ho pp time` | deduzido pelo CM: handover de volta à BS anterior em até `pingPongPeriodMs` (10 s) |
| `rlf` | `time,current bs,user,conn_sinr,x pos,y pos` | eventos de RLF da RAN |
| `cb` | `time,user,x pos,y pos` | eventos de bloqueio de chamada da RAN |

Formato igual ao da referência: números reais como o `repr` do Python (`1.0`, `0.08`, `nan`),
fim de linha `\r\n`, carimbo de tempo do arquivo no formato de `time.ctime()`. O CM não enxerga os
usuários, então a RAN (cenário ns-3 ou um coletor de KPIs) informa o que só ela sabe:
```
POST /ric/v1/cmf/results/events   [{"type":"handover","time":17.14,"user":235,"previousBs":6,"currentBs":9,"connSinr":-22.3,"x":2729.2,"y":369.5},
                                   {"type":"rlf","time":18.24,"user":351,"currentBs":11,"connSinr":-17.4,"x":-924.7,"y":-1068.6},
                                   {"type":"callBlockade","time":19.24,"user":258,"x":2672.4,"y":126.9}]
POST /ric/v1/cmf/results/samples  {"time":150.0,"cells":[{"id":1,"availability":0.16}, ...],"satisfaction":0.95}
# enviados pelo cenário ns-3 nori-cmf.cc com --cmUrl=http://<CM>:8080
GET  /ric/v1/cmf/results          execução corrente (diretório, arquivos, linhas)
POST /ric/v1/cmf/results/restart  fecha os arquivos e inicia uma nova execução (tempo volta a 0)
```
`time` é o tempo de simulação em s; se omitido, o CM usa o tempo desde o início da execução.
Com `sampling: timer` (padrão) o CM faz uma leitura a cada `sampleIntervalMs`, como o simulador de
referência (linhas `0.0`, `1.0`, `2.0`, ... com os últimos valores informados, `nan` antes do
primeiro relatório); com `sampling: report` ele grava uma linha por requisição `/samples`, com o
`time` dela.

### Trilha de auditoria do Intent-Aware

Com `controls.results.audit: true` (padrão), cada execução tem mais dois arquivos, fora do formato
de referência (com `audit: false` o conjunto volta a ser idêntico ao do artigo):

| Arquivo | Colunas | Origem |
|---------|---------|--------|
| `verdict` | `time,source,cell,parameter,value,allowed,reason,winner,conflicts` | **todo** veredito de `/evaluate` e `/control`, permitido (`allowed=1`) ou bloqueado (`reason`: `priority`, `quarantined`, `restricted`, `suspended`, `unregistered_actor`, `throttled`) |
| `signal` | `time,type,origin,cell,actors,source` | todo sinal do CMF: `direct`/`indirect` (DCD/ICD, com os atores das decisões envolvidas) e as respostas do CR Agent (`restriction`, `escalation`, `suspension`, `fault_report`, `monitoring`, `a1_adjustment_recommended`), com a origem atribuída (`CAI`, `CA_F`, `CA_I`, `CU`); atores separados por `;` |

No modo `report`, o `time` é o último tempo de simulação informado pela RAN somado ao tempo de
parede decorrido desde então (o ns-3 roda em tempo real); antes da primeira amostra é `nan`. Cada
linha é descarregada no disco na hora, e os campos vindos dos xApps só mantêm `[A-Za-z0-9_.:+#-]`
(até 128 bytes): um `source` malicioso não quebra colunas nem injeta fórmulas numa planilha. É a
fonte das métricas de segurança de `compute_results.py`; o log do pod não serve para isso, porque o
kubelet o rotaciona e só os vereditos com conflito são registrados nele.

Verificação (`csvresults/results_test.go`): reproduzir as entradas contidas nos 78 arquivos de
referência (eventos, disponibilidade por BS, satisfação, decisões de cio/hyst/ttt) gera todos eles
byte a byte, exceto 2 dos 3003 valores de `lb` (no_CM t=668 s, prio_MLB t=519 s), que o simulador
de referência arredondou de outra forma (2 ulp). Os primeiros 60 s de `no_CM` fazem parte dos testes
unitários; para a verificação completa, defina `CMF_REFERENCE_RESULTS=<clone>/simulation_results`.

## Configuração e execução

O bloco `controls.cmf` usa a prioridade, o escopo e a janela de observação
provisionados pelo operador. Se a configuração contém `mode`, o único valor
aceito é `intent_aware_origin_cmf`. Remova as opções de EWMA e ImCD de
configurações históricas ao atualizá-las.

Os exemplos estão em `config/config-file.json` e `helm/conflictmgr/values.yaml`.
No ambiente NORI, `../run_experiment.sh` executa o cenário Intent-Aware.
`deploy/deploy.sh` prepara o componente de plataforma com o chart local.

Para validar os pacotes portáveis:

```sh
go test -race ./cmf ./config ./csvresults ./procedures ./sdlstore
go vet ./cmf ./config ./csvresults ./procedures ./sdlstore
```

A construção de `./main` requer Linux, o SDK O-RAN SC e a biblioteca nativa
RMR. O Dockerfile referencia as dependências da bancada.
