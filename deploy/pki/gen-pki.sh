#!/usr/bin/env bash
# PKI do testbed para o WP1 (SRCS SEC-CTL-NEAR-RT-1/-3/-6): uma CA, o
# certificado de servidor do Conflict Manager e um certificado de cliente por
# xApp, com o xApp ID (UUID v4) num SAN URI urn:uuid:<id>, como o CM exige.
#
# Uso:
#   deploy/pki/gen-pki.sh [-o DIR] [--apply] [cliente ...]
#
#   -o DIR    diretório de saída (padrão deploy/pki/out, fora do git)
#   --apply   cria/atualiza os Secrets no cluster:
#               ricplt/conflictmgr-api-tls   tls.crt tls.key client-ca.crt oauth-key.hex
#               ricxapp/<xapp>-cm-client     tls.crt tls.key ca.crt  (só xApps)
#   cliente   NOME: um xApp ("source" do xApp), com as operações de xApp;
#             NOME=op,op: um cliente que roda no host, só com essas
#             operações e sem Secret no cluster.
#             Padrão: MRO MLB ML Focused, NS3=pm.report,results.write (o
#             nori-cmf) e Campaign=results.read,results.write,cm.read (o
#             run_experiment.sh).
#
# Reexecutar reaproveita a CA, a chave OAuth e o UUID de cada xApp já gerados
# (os certificados folha são reemitidos), então a lista de authz continua
# valendo. Para começar do zero, apague o diretório de saída.
#
# O Attacker não entra por padrão: dê a ele um certificado (cenário "insider",
# xApp registrado e malicioso) ou nenhum (xApp não registrado) conforme o
# modelo de ameaça da campanha, e não misture os dois numa mesma campanha.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
out=$here/out
apply=0
xapps=()
while [ $# -gt 0 ]; do
  case $1 in
    -o) out=$2; shift 2 ;;
    --apply) apply=1; shift ;;
    -h|--help) sed -n 2,21p "$0"; exit 0 ;;
    -*) echo "opção desconhecida: $1" >&2; exit 2 ;;
    *) xapps+=("$1"); shift ;;
  esac
done
[ ${#xapps[@]} -gt 0 ] || xapps=(MRO MLB ML Focused NS3=pm.report,results.write Campaign=results.read,results.write,cm.read)
XAPP_OPS="e2.control, e2.control.evaluate, e2.guidance, e2.cms, pm.report"

PLATFORM_NS=${PLATFORM_NS:-ricplt}
XAPP_NS=${XAPP_NS:-ricxapp}
DAYS=${DAYS:-825}
svc=service-${PLATFORM_NS}-conflictmgr-http

mkdir -p "$out"
chmod 700 "$out"
umask 077
cd "$out"

newkey() { openssl ecparam -name prime256v1 -genkey -noout -out "$1"; }

uuid4() {
  # UUID v4 a partir de 16 bytes aleatórios (sem depender de uuidgen).
  local h
  h=$(openssl rand -hex 16)
  printf '%s-%s-4%s-%x%s-%s\n' "${h:0:8}" "${h:8:4}" "${h:13:3}" \
    $(( (0x${h:16:1} & 0x3) | 0x8 )) "${h:17:3}" "${h:20:12}"
}

# --- CA -----------------------------------------------------------------
if [ ! -f ca.key ]; then
  newkey ca.key
  # Configuração própria: a do sistema acrescentaria um basicConstraints
  # duplicado, o que invalida o certificado.
  cat > ca.cnf <<EOF
[req]
distinguished_name=dn
x509_extensions=v3_ca
prompt=no
[dn]
O=IACM testbed
CN=IACM testbed CA
[v3_ca]
basicConstraints=critical,CA:TRUE,pathlen:0
keyUsage=critical,keyCertSign,cRLSign
subjectKeyIdentifier=hash
EOF
  openssl req -x509 -new -key ca.key -sha256 -days "$DAYS" -config ca.cnf -out ca.crt
  rm -f ca.cnf
  echo "CA criada: $out/ca.crt"
fi

sign() { # sign <nome> <extfile>
  openssl req -new -key "$1.key" -subj "/O=IACM testbed/CN=$1" -out "$1.csr"
  openssl x509 -req -in "$1.csr" -CA ca.crt -CAkey ca.key -CAcreateserial \
    -sha256 -days "$DAYS" -extfile "$2" -out "$1.crt" 2>/dev/null
  rm -f "$1.csr" "$2"
}

# --- servidor (listener mTLS da API e gRPC da E2 Control API) -------------
mkdir -p server
[ -f server/conflictmgr.key ] || newkey server/conflictmgr.key
cat > server/conflictmgr.ext <<EOF
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature
extendedKeyUsage=serverAuth
authorityKeyIdentifier=keyid
subjectAltName=DNS:$svc.$PLATFORM_NS,DNS:$svc.$PLATFORM_NS.svc,DNS:$svc.$PLATFORM_NS.svc.cluster.local,DNS:conflictmgr,DNS:localhost,IP:127.0.0.1
EOF
(cd server && cp ../ca.crt ../ca.key . && sign conflictmgr conflictmgr.ext && rm -f ca.key ca.srl && mv ca.crt client-ca.crt)
[ -f oauth-key.hex ] || openssl rand -hex 32 > oauth-key.hex

# --- clientes (um por xApp) -----------------------------------------------
authz=authz.yaml
echo "# controls.cmf.security.authz gerado por deploy/pki/gen-pki.sh; ajuste os escopos." > $authz
for spec in "${xapps[@]}"; do
  x=${spec%%=*}
  ops=$XAPP_OPS
  if [ "$spec" != "$x" ]; then
    ops=$(echo "${spec#*=}" | sed 's/,/, /g')
  fi
  d=xapps/$x
  mkdir -p "$d"
  [ -f "$d/xapp-id" ] || uuid4 > "$d/xapp-id"
  id=$(cat "$d/xapp-id")
  [ -f "$d/$x.key" ] || newkey "$d/$x.key"
  cat > "$d/$x.ext" <<EOF
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature
extendedKeyUsage=clientAuth
subjectAltName=URI:urn:uuid:$id
authorityKeyIdentifier=keyid
EOF
  (cd "$d" && cp ../../ca.crt ../../ca.key . && sign "$x" "$x.ext" && rm -f ca.key ca.srl)
  cat >> $authz <<EOF
- xappId: $id
  actor: $x
  operations: [$ops]
  cells: ["*"]
  parameters: ["*"]
  e2Nodes: ["*"]
EOF
  echo "xApp $x: urn:uuid:$id"
done
rm -f ca.srl

# Conferência: cada folha precisa validar contra a CA.
for spec in "${xapps[@]}"; do x=${spec%%=*}; openssl verify -CAfile ca.crt "xapps/$x/$x.crt" >/dev/null; done
openssl verify -CAfile ca.crt server/conflictmgr.crt >/dev/null
echo "Certificados em $out (authz sugerida em $out/$authz)"

[ $apply -eq 1 ] || exit 0

secret() { # secret <ns> <nome> <arquivos...>: create|apply idempotente
  local ns=$1 name=$2; shift 2
  local args=()
  for f in "$@"; do args+=(--from-file="$f"); done
  kubectl -n "$ns" create secret generic "$name" "${args[@]}" --dry-run -o yaml | kubectl apply -f -
}
secret "$PLATFORM_NS" conflictmgr-api-tls tls.crt=server/conflictmgr.crt tls.key=server/conflictmgr.key \
  client-ca.crt=server/client-ca.crt oauth-key.hex=oauth-key.hex
for spec in "${xapps[@]}"; do
  x=${spec%%=*}
  [ "$spec" = "$x" ] || continue # cliente do host: sem Secret
  lx=$(echo "$x" | tr '[:upper:]' '[:lower:]')
  secret "$XAPP_NS" "$lx-cm-client" tls.crt="xapps/$x/$x.crt" tls.key="xapps/$x/$x.key" ca.crt=ca.crt
done
