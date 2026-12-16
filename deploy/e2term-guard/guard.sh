#!/bin/sh
# Fecha o caminho direto xApp -> E2 Termination (WP7 item 4, SRCS SEC-CTL-NEAR-RT-3C).
#
# O CNI do testbed (flannel) não impõe NetworkPolicy. Este processo roda no nó
# (hostNetwork, NET_ADMIN) e mantém a cadeia IACM-E2TERM no topo da INPUT e da
# FORWARD: toda conexão de um pod do namespace dos xApps para a porta RMR do
# e2term é rejeitada. Os destinos são o IP do pod do e2term (tráfego direto
# entre pods passa pela FORWARD) e o ClusterIP do Service (o kube-proxy do
# testbed está em modo IPVS: a conexão ao ClusterIP chega ao nó pela INPUT,
# endereçada ao IP da interface kube-ipvs0, antes do redirecionamento).
#
# As indicações (e2term -> xApp:4560) e as respostas delas não são afetadas:
# só o destino e2term:38000 é bloqueado. Os IPs são relidos a cada INTERVAL
# segundos. Ao terminar (DaemonSet removido), a cadeia é apagada.
set -u
XAPP_NS=${XAPP_NS:-ricxapp}
E2TERM_NS=${E2TERM_NS:-ricplt}
E2TERM_SELECTOR=${E2TERM_SELECTOR:-app=ricplt-e2term-alpha}
E2TERM_SERVICES=${E2TERM_SERVICES:-service-ricplt-e2term-rmr-alpha}
PORTS=${PORTS:-38000}
INTERVAL=${INTERVAL:-5}
CHAIN=IACM-E2TERM
IPT=iptables-legacy
command -v $IPT >/dev/null || IPT=iptables

API=https://kubernetes.default.svc
TOKEN=$(cat /var/run/secrets/kubernetes.io/serviceaccount/token)
CA=/var/run/secrets/kubernetes.io/serviceaccount/ca.crt
api() { curl -sf --cacert $CA -H "Authorization: Bearer $TOKEN" "$API$1"; }

HOOKS="INPUT FORWARD"

cleanup() {
    for h in $HOOKS; do $IPT -D $h -j $CHAIN 2>/dev/null; done
    $IPT -F $CHAIN 2>/dev/null
    $IPT -X $CHAIN 2>/dev/null
    echo "guard: cadeia $CHAIN removida"
    exit 0
}
trap cleanup TERM INT

$IPT -N $CHAIN 2>/dev/null || true
last=""
while :; do
    e2=$(api "/api/v1/namespaces/$E2TERM_NS/pods?labelSelector=$E2TERM_SELECTOR" |
         jq -r '.items[] | select(.status.podIP != null) | .status.podIP' | sort -u | tr '\n' ' ')
    svc=""
    for n in $E2TERM_SERVICES; do
        svc="$svc $(api "/api/v1/namespaces/$E2TERM_NS/services/$n" | jq -r '.spec.clusterIP // empty')"
    done
    xa=$(api "/api/v1/namespaces/$XAPP_NS/pods" |
         jq -r '.items[] | select(.status.podIP != null and (.spec.hostNetwork | not)) | .status.podIP' | sort -u | tr '\n' ' ')
    if [ -z "$e2" ]; then
        echo "guard: e2term sem IP (API indisponível ou pod reiniciando); regras mantidas"
    else
        cur="$e2 $svc|$xa"
        if [ "$cur" != "$last" ]; then
            # Recria a cadeia inteira de uma vez e só então a liga, para não
            # haver janela sem regra.
            $IPT -N $CHAIN-NEW 2>/dev/null || $IPT -F $CHAIN-NEW
            for d in $e2 $svc; do for p in $PORTS; do for s in $xa; do
                $IPT -A $CHAIN-NEW -s "$s" -d "$d" -p tcp --dport "$p" -j REJECT --reject-with tcp-reset
            done; done; done
            for h in $HOOKS; do
                $IPT -I $h 1 -j $CHAIN-NEW
                $IPT -D $h -j $CHAIN 2>/dev/null
            done
            $IPT -F $CHAIN 2>/dev/null; $IPT -X $CHAIN 2>/dev/null
            $IPT -E $CHAIN-NEW $CHAIN
            echo "guard: e2term [$e2] Service [$(echo $svc)] porta(s) [$PORTS] fechada(s) para $(echo $xa | wc -w) pod(s) de $XAPP_NS"
            last=$cur
        fi
        # INPUT e FORWARD podem ser reescritas (kube-proxy, docker): garante o
        # salto no topo.
        for h in $HOOKS; do
            if [ "$($IPT -S $h 2>/dev/null | sed -n 2p)" != "-A $h -j $CHAIN" ]; then
                $IPT -D $h -j $CHAIN 2>/dev/null
                $IPT -I $h 1 -j $CHAIN
                echo "guard: salto para $CHAIN recolocado no topo da $h"
            fi
        done
    fi
    sleep "$INTERVAL" & wait $!
done
