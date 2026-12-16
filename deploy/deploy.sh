#!/bin/bash
# Compila e instala o Conflict Manager (ric-plt-conflictmgr) como componente da
# plataforma Near-RT RIC, no namespace ricplt, como os componentes do ric-dep
# (release Helm r4-conflictmgr, chart helm/conflictmgr).
#
#   deploy/deploy.sh [--mode intent_aware_origin_cmf] [--priority MRO[,MLB]] [--skip-build]
#                    [--values arquivo.yaml ...] [--tag TAG]
#
# --values repassa arquivos de values ao helm (p.ex. segurança e E2 Control
# API; ver docs/conformidade/README.md).
#
# O cenário dos resultados CSV é intent_aware_origin_cmf;
# os arquivos CSV são gravados no nó em /var/lib/conflictmgr/results.
# Os xApps acessam o CM em http://service-ricplt-conflictmgr-http.ricplt:8080.
set -euo pipefail

cd "$(dirname "$0")/.."
NAME=conflictmgr
RELEASE=r4-$NAME
NAMESPACE=ricplt
REGISTRY=127.0.0.1:5001
TAG=1.0.0
MODE=""
PRIORITY=""
BUILD=1
EVIDENCE_SECRET=""
OBSERVER_URI="spiffe://ric.example/observer"
VALUES=()

while [[ $# -gt 0 ]]; do
    case "$1" in
        --mode) MODE="$2"; shift 2 ;;
        --priority) PRIORITY="$2"; shift 2 ;;
        --evidence-secret) EVIDENCE_SECRET="$2"; shift 2 ;;
        --observer-uri) OBSERVER_URI="$2"; shift 2 ;;
        --skip-build) BUILD=0; shift ;;
        --values) VALUES+=(-f "$2"); shift 2 ;;
        --tag) TAG="$2"; shift 2 ;;
        -h|--help) sed -n '2,/^set /{/^#/p}' "$0"; exit 0 ;;
        *) echo "opção desconhecida: $1" >&2; exit 2 ;;
    esac
done
# A imagem tem nome próprio (conflictmgr-iacm): o O-RAN_CMF_NORI publica
# "conflictmgr" no mesmo registro.
[[ "$TAG" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]*$ ]] || { echo "tag inválida: $TAG" >&2; exit 2; }
IMAGE=$REGISTRY/$NAME-iacm:$TAG
case "$MODE" in ""|intent_aware_origin_cmf) ;; *) echo "modo inválido: $MODE" >&2; exit 2 ;; esac
[[ -z "$PRIORITY" || "$PRIORITY" =~ ^[A-Za-z0-9_-]+(,[A-Za-z0-9_-]+)*$ ]] || { echo "prioridade inválida: $PRIORITY" >&2; exit 2; }

if [[ $BUILD -eq 1 ]]; then
    echo "----------------- Compilando $IMAGE (roda os testes unitários) -----------------"
    docker build . -t "$IMAGE" --network host
    docker push "$IMAGE"
fi

SET=(--set-string "conflictmgr.deployId=$(date +%s%N)" --set-string "conflictmgr.image.tag=$TAG")
[[ -n "$MODE" ]] && SET+=(--set "conflictmgr.controls.cmf.mode=$MODE")
[[ -n "$PRIORITY" ]] && SET+=(--set "conflictmgr.controls.cmf.priority={$PRIORITY}")
[[ -n "$EVIDENCE_SECRET" ]] && SET+=(--set-string "conflictmgr.evidenceTLS.secretName=$EVIDENCE_SECRET" --set-string "conflictmgr.evidenceTLS.observerURI=$OBSERVER_URI")
echo "----------------- Instalando $RELEASE em $NAMESPACE ${MODE:+(modo $MODE${PRIORITY:+, prioridade $PRIORITY})} -----------------"
# deployId altera o template do pod: exatamente um pod novo (strategy Recreate, imagePullPolicy
# Always), que baixa a imagem de novo e começa um novo conjunto de arquivos CSV.
helm upgrade --install $RELEASE helm/$NAME -n $NAMESPACE "${VALUES[@]}" "${SET[@]}"
if ! kubectl rollout status -n $NAMESPACE deployment/deployment-$NAMESPACE-$NAME --timeout=180s; then
    echo "ERRO NA INSTALAÇÃO" >&2
    kubectl get pods -n $NAMESPACE -l app=$NAMESPACE-$NAME >&2 || true
    kubectl logs -n $NAMESPACE deployment/deployment-$NAMESPACE-$NAME --tail=20 >&2 || true
    exit 1
fi

IP=$(kubectl get svc -n $NAMESPACE service-$NAMESPACE-$NAME-http -o jsonpath='{.spec.clusterIP}')
echo "Conflict Manager: http://$IP:8080 (dentro do cluster: http://service-$NAMESPACE-$NAME-http.$NAMESPACE:8080)"
