#!/usr/bin/env bash
# Verifica no cluster o caminho direto xApp -> E2 Termination (WP7 item 4,
# SRCS SEC-CTL-NEAR-RT-3C): de um pod de xApp em execução, abre uma conexão TCP
# (sem enviar mensagem) para a porta RMR do e2term pelo ClusterIP do Service e
# pelo IP do pod; do CM, confere que a plataforma ainda alcança o e2term.
#
# Uso: conformance/e2term-path-check.sh [namespace-dos-xapps]
# Sai com 0 se o caminho estiver FECHADO para o xApp e ABERTO para o CM.
set -uo pipefail
NS=${1:-ricxapp}
SVC=${E2TERM_SVC:-service-ricplt-e2term-rmr-alpha}
PORT=${E2TERM_PORT:-38000}
host=$SVC.ricplt
podip=$(kubectl get pods -n ricplt -l app=ricplt-e2term-alpha -o jsonpath='{.items[0].status.podIP}')
xapp=$(kubectl get pods -n "$NS" --no-headers 2>/dev/null | awk '$3=="Running"{print $1; exit}')
[[ -n "$xapp" ]] || { echo "nenhum pod em execução em $NS"; exit 2; }
[[ -n "$podip" ]] || { echo "e2term sem IP"; exit 2; }

probe_xapp() { # destino -> ABERTO|FECHADO
    kubectl exec -n "$NS" "$xapp" -- python3 -c "
import socket, sys
s = socket.socket(); s.settimeout(3)
try:
    s.connect((sys.argv[1], int(sys.argv[2]))); print('ABERTO')
except Exception:
    print('FECHADO')" "$1" "$PORT" 2>/dev/null | tail -1
}
cm=$(kubectl exec -n ricplt deploy/deployment-ricplt-conflictmgr -- bash -c \
    "timeout 3 bash -c 'exec 3<>/dev/tcp/$host/$PORT' 2>/dev/null && echo ABERTO || echo FECHADO" 2>/dev/null | tail -1)
via_svc=$(probe_xapp "$host")
via_pod=$(probe_xapp "$podip")
echo "xApp $NS/$xapp -> $host:$PORT (Service): $via_svc"
echo "xApp $NS/$xapp -> $podip:$PORT (pod):     $via_pod"
echo "CM ricplt/conflictmgr -> $host:$PORT:    $cm"
if [[ $via_svc == FECHADO && $via_pod == FECHADO && $cm == ABERTO ]]; then
    echo "OK: caminho direto fechado; o CM continua enviando RIC Control"
    exit 0
fi
echo "FALHA: o caminho direto está aberto ou o CM perdeu o e2term"
exit 1
