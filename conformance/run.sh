#!/usr/bin/env bash
# Arnês de conformidade (WP0): roda todos os testes Go do CM, inclusive os de
# conformidade que sobem o CM com mTLS e gRPC e o exercitam pela API, e gera
# docs/conformidade/MATRIZ.md. Sai com erro se algum item de TS com teste
# falhar.
#
# Requisitos: Go >= 1.19 no PATH (ou GO=/caminho/do/go). Os pacotes testados
# não usam cgo; o binário main (RMR) não é compilado aqui.
set -euo pipefail
cd "$(dirname "$0")/.."
GO=${GO:-go}
OUT=${OUT:-docs/conformidade/MATRIZ.md}
mkdir -p "$(dirname "$OUT")"
PKGS=$($GO list ./... | grep -v -e '/main$' -e '/docs/')
LOG=$(mktemp)
trap 'rm -f "$LOG"' EXIT
set +e
CGO_ENABLED=0 $GO test -count=1 -json $PKGS >"$LOG"
TEST_STATUS=$?
CGO_ENABLED=0 $GO run ./conformance/cmd/matrix <"$LOG" >"$OUT"
MATRIX_STATUS=$?
set -e
grep -E '^- (TS|TR) ' "$OUT" || true
echo "Matriz gravada em $OUT"
if [ $TEST_STATUS -ne 0 ] || [ $MATRIX_STATUS -ne 0 ]; then
  echo "Há testes falhando: veja go test e a matriz." >&2
  exit 1
fi
