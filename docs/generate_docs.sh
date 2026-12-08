#!/usr/bin/env bash
# Gera a documentação de referência do Conflict Manager em docs/api/
# (HTML navegável + Markdown versionável), a partir dos comentários do código.
#
# Usa docs/tools/godocgen (go/doc), com o Go local se houver um >= 1.19 no
# PATH; senão, dentro da imagem Docker golang:1.19. Nada é compilado: o
# gerador só lê o código-fonte, então não precisa do RMR.
#
# Uso: docs/generate_docs.sh            (de qualquer diretório)
#      GO_IMAGE=golang:1.22 docs/generate_docs.sh
set -euo pipefail

DOCS="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(dirname "$DOCS")"
GO_IMAGE="${GO_IMAGE:-golang:1.19}"
ARGS=(-root ../../.. -out ../../api -index)

# Recomeça do zero para não deixar páginas de pacotes removidos.
rm -rf "$DOCS/api"
mkdir -p "$DOCS/api"

# go/doc/comment (Markdown e HTML dos comentários) existe a partir do Go 1.19.
go_ok() {
    command -v go >/dev/null || return 1
    local v
    v="$(go env GOVERSION 2>/dev/null | sed 's/^go//')"
    [[ "$(printf '%s\n1.19\n' "$v" | sort -V | head -1)" == "1.19" ]]
}

if go_ok; then
    (cd "$DOCS/tools/godocgen" && go run . "${ARGS[@]}")
elif command -v docker >/dev/null; then
    docker run --rm -u "$(id -u):$(id -g)" -e GOCACHE=/tmp/gocache \
        -v "$ROOT:/src" -w /src/docs/tools/godocgen "$GO_IMAGE" go run . "${ARGS[@]}"
else
    echo "erro: é preciso Go >= 1.19 ou Docker para gerar a documentação" >&2
    exit 1
fi
echo ">> abra $DOCS/api/index.html"
