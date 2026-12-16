#!/usr/bin/env bash
# Gera os stubs Python da E2_Control_API (RICAPI R005 v03.00) num pacote.
# Uso: api/ricapi/gen-python.sh <diretório-do-pacote>
# Requer grpcio-tools==1.48.2 (protobuf 3.20): o ricxappframe exige protobuf<3.21.
set -euo pipefail
dest=${1:?diretório de destino}
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$dest"
protos=(e2_control_api.proto e2_related_apis_common_ies_ver_1_2_0.proto near_rt_ric_apis_common_ies_ver_3_0_0.proto)
(cd "$here" && python3 -m grpc_tools.protoc -I. --python_out="$dest" --grpc_python_out="$dest" "${protos[@]}")
cd "$dest"
# Os IEs não têm serviço: só o stub do E2_Control_API interessa.
rm -f e2_related_apis_common_ies_ver_1_2_0_pb2_grpc.py near_rt_ric_apis_common_ies_ver_3_0_0_pb2_grpc.py
# protoc gera imports absolutos; dentro de um pacote eles precisam ser relativos.
sed -i -E 's/^import (e2_related_apis_common_ies_ver_1_2_0_pb2|near_rt_ric_apis_common_ies_ver_3_0_0_pb2|e2_control_api_pb2) as/from . import \1 as/' ./*.py
cat > __init__.py <<'PY'
# Stubs gerados de ric-plt-conflictmgr-iacm/api/ricapi/*.proto (RICAPI R005 v03.00)
# com grpcio-tools 1.48.2 (protobuf 3.20, exigido pelo ricxappframe). Regenere com
# ric-plt-conflictmgr-iacm/api/ricapi/gen-python.sh <este diretório>.
PY
