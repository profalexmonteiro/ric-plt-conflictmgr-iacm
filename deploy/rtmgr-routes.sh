#!/usr/bin/env bash
# Rotas RIC_CONTROL_ACK (12041) e RIC_CONTROL_FAILURE (12042) do e2term até o
# CM: a resposta do E2 Node ao RIC Control que o CM envia pela E2 Control API
# (controls.cmf.e2control.awaitAck, WP7).
#
# Com awaitAck, o próprio CM registra estas rotas na API de rotas dinâmicas do
# rtmgr e as registra de novo se o rtmgr reiniciar (main/rtmgr.go): uma rota
# exata (tipo, subId) por ricInstanceID do bloco do CM (ackInstanceBase,
# ackInstances; padrão 61440 e 64), porque o e2term envia a resposta com
# subId = ricInstanceID. Este script serve para consultar e para remover as
# rotas depois de desinstalar o CM; "apply" registra à mão. O rtmgr 0.9.6
# descarta componentes de plataforma novos na configuração (só SUBMAN e E2MAN
# geram rotas), por isso a API dinâmica.
#
# Uso: deploy/rtmgr-routes.sh status|apply|remove
# Variáveis: ACK_BASE (61440), ACK_N (64), CM_RMR_ENDPOINT, RTMGR_URL.
set -euo pipefail
NS=${NS:-ricplt}
TARGET=${CM_RMR_ENDPOINT:-service-$NS-conflictmgr-rmr.$NS:4560}
RTMGR=${RTMGR_URL:-http://$(kubectl get svc -n "$NS" service-$NS-rtmgr-http -o jsonpath='{.spec.clusterIP}'):3800/ric/v1}
ACK_BASE=${ACK_BASE:-61440}
ACK_N=${ACK_N:-64}
# Rotas exatas do bloco e, para limpeza, a genérica (subId -1) de versões
# anteriores do CM.
BODY=$(python3 -c '
import json, sys
base, n, target = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
subs = list(range(base, base + n)) + [-1]
print(json.dumps([{"MessageType": m, "TargetEndPoint": target, "SubscriptionID": s, "SenderEndPoint": ""}
                  for s in subs for m in (12041, 12042)]))' "$ACK_BASE" "$ACK_N" "$TARGET")

table() { # resumo das rotas 12041/12042: genéricas por linha, as do CM contadas
    curl -sf -m 5 "$RTMGR/getdebuginfo" | python3 -c '
import json, sys
target = sys.argv[1]
lines = [l.strip() for l in json.load(sys.stdin)["RouteTable"] if l.strip().startswith(("mse|12041|", "mse|12042|"))]
cm = [l for l in lines if l.endswith("|" + target) and l.split("|")[2] != "-1"]
for l in lines:
    if l not in cm:
        print(l)
subs = sorted({int(l.split("|")[2]) for l in cm})
print("rotas exatas até o CM: %d (subId %s)" % (len(cm), "%d..%d" % (subs[0], subs[-1]) if subs else "nenhum"))' "$TARGET"
}

case ${1:-status} in
status)
    table
    ;;
apply)
    curl -sf -m 5 -X POST -H 'Content-Type: application/json' -d "$BODY" "$RTMGR/handles/addrmrroute" >/dev/null
    table
    ;;
remove)
    # O rtmgr recusa (400) o lote inteiro se uma rota não existir: só as
    # rotas até o CM presentes na tabela.
    present=$(curl -sf -m 5 "$RTMGR/getdebuginfo" | python3 -c '
import json, sys
target = sys.argv[1]
out = []
for l in json.load(sys.stdin)["RouteTable"]:
    f = l.strip().split("|")
    if len(f) == 4 and f[0] == "mse" and f[1] in ("12041", "12042") and f[3] == target:
        out.append({"MessageType": int(f[1]), "TargetEndPoint": target, "SubscriptionID": int(f[2]), "SenderEndPoint": ""})
print(json.dumps(out))' "$TARGET")
    if [[ $present != "[]" ]]; then
        curl -sf -m 5 -X DELETE -H 'Content-Type: application/json' -d "$present" "$RTMGR/handles/delrmrroute" >/dev/null ||
            { echo "rtmgr recusou a remoção" >&2; exit 1; }
    fi
    table
    ;;
*)
    echo "uso: $0 status|apply|remove" >&2
    exit 2
    ;;
esac
