#!/usr/bin/env python3
"""Gera controls.cmf.e2control.nodes a partir dos E2 Nodes registrados no e2mgr.

Uso (com a simulação ns-3 conectada à RIC):
    deploy/e2nodes.py [URL-do-e2mgr]      # padrão: descobre o serviço via kubectl

Para cada nó, gnbId é o valor inteiro do gNB ID do R-NIB, lido como o xApp o
lê (xapp-MRO/src/cm_client.py: dígitos binários ou hexadecimal), e ranName é
o inventory name (MEID). A célula sai do próprio gNB ID: o e2sim do ns-3 grava
nele os bytes ASCII do número da célula ("1\\0\\0\\0"). Se o gNB ID não seguir
esse padrão, a célula fica "?" e precisa ser preenchida à mão.
"""
import json
import subprocess
import sys
import urllib.request


def parse_bitstring(nb_id):
    s = (nb_id or "").strip()
    if s and set(s) <= {"0", "1"} and 22 <= len(s) <= 32:
        return int(s, 2), len(s)
    value, bits = int(s, 16), 4 * len(s)
    if not 22 <= bits <= 32:
        raise ValueError(f"gNB ID {nb_id!r} com {bits} bits")
    return value, bits


def cell_of(value, bits):
    nbytes = (bits + 7) // 8
    raw = (value << (8 * nbytes - bits)).to_bytes(nbytes, "big").rstrip(b"\0")
    text = raw.decode("ascii", errors="replace")
    return text if text.isdigit() else "?"


def e2mgr_url():
    ip = subprocess.check_output(
        ["kubectl", "get", "svc", "-n", "ricplt", "service-ricplt-e2mgr-http", "-o", "jsonpath={.spec.clusterIP}"],
        text=True,
    ).strip()
    return f"http://{ip}:3800"


def main():
    base = sys.argv[1] if len(sys.argv) > 1 else e2mgr_url()
    with urllib.request.urlopen(f"{base}/v1/nodeb/states", timeout=10) as r:
        states = json.load(r)
    if not states:
        sys.exit("nenhum E2 Node registrado: inicie a simulação antes")
    print("nodes:")
    for st in sorted(states, key=lambda s: s.get("inventoryName", "")):
        name = st.get("inventoryName", "")
        gid = st.get("globalNbId") or {}
        try:
            value, bits = parse_bitstring(gid.get("nbId", ""))
        except ValueError as exc:
            print(f"  # {name}: {exc}", file=sys.stderr)
            continue
        status = st.get("connectionStatus", "")
        print(f'- {{gnbId: "{value}", cell: "{cell_of(value, bits)}", ranName: {name}}}'
              f'  # nbId={gid.get("nbId")} plmn={gid.get("plmnId")} {status}')


if __name__ == "__main__":
    main()
