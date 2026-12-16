#!/usr/bin/env bash
# Liga um xApp instalado pelo dms_cli ao CM com mTLS e/ou pela E2 Control API.
#
# O chart genérico do dms_cli não monta Secrets: este script aplica um patch
# no Deployment, que monta o Secret <xapp>-cm-client (criado por
# gen-pki.sh --apply) em /etc/iacm/cm e define as variáveis lidas pelo
# cm_client.py do xApp. Um "dms_cli install" novo desfaz o patch: reaplique.
#
# Uso: deploy/pki/attach-xapp.sh <xapp> [http|e2control]
#   <xapp>      nome do dms_cli, p.ex. xappmro (Secret: xappmro-cm-client ou,
#               se não existir, <actor>-cm-client, p.ex. mro-cm-client)
#   http        avaliação por HTTPS no listener mTLS (porta 8445) e RIC Control
#               pelo próprio xApp, como antes
#   e2control   E2_Control_API (gRPC, porta 50051): o CM envia o RIC Control
#               (padrão)
set -euo pipefail
x=${1:?uso: attach-xapp.sh <xapp> [http|e2control]}
transport=${2:-e2control}
NS=${XAPP_NS:-ricxapp}
PLT=${PLATFORM_NS:-ricplt}
svc=service-$PLT-conflictmgr-http.$PLT
dep=deployment/$NS-$x

case $x in
  xappmro) actor=mro ;; xappmlb) actor=mlb ;; xappml) actor=ml ;;
  xappfocused) actor=focused ;; xappattacker) actor=attacker ;; *) actor=$x ;;
esac
secret=$x-cm-client
kubectl -n "$NS" get secret "$secret" >/dev/null 2>&1 || secret=$actor-cm-client
kubectl -n "$NS" get secret "$secret" >/dev/null || { echo "Secret $secret ausente: rode gen-pki.sh --apply" >&2; exit 1; }

container=$(kubectl -n "$NS" get "$dep" -o jsonpath='{.spec.template.spec.containers[0].name}')
case $transport in
  http) extra=$(printf ',{"name":"CMF_EVALUATE_URL","value":"https://%s:8445/ric/v1/cmf/evaluate"}' "$svc") ;;
  e2control) extra=$(printf ',{"name":"CM_E2CONTROL_ADDR","value":"%s:50051"}' "$svc") ;;
  *) echo "transporte $transport: use http ou e2control" >&2; exit 2 ;;
esac

kubectl -n "$NS" patch "$dep" --type strategic -p "$(cat <<EOF
{"spec":{"template":{"spec":{
  "volumes":[{"name":"cm-client","secret":{"secretName":"$secret","defaultMode":256}}],
  "containers":[{"name":"$container",
    "volumeMounts":[{"name":"cm-client","mountPath":"/etc/iacm/cm","readOnly":true}],
    "env":[{"name":"CM_TRANSPORT","value":"$transport"},
           {"name":"CM_TLS_CERT","value":"/etc/iacm/cm/tls.crt"},
           {"name":"CM_TLS_KEY","value":"/etc/iacm/cm/tls.key"},
           {"name":"CM_TLS_CA","value":"/etc/iacm/cm/ca.crt"}$extra]}]}}}}
EOF
)"
kubectl -n "$NS" rollout status "$dep" --timeout=120s
