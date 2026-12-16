# iacm-e2term-guard: impõe no nó a regra que o flannel não impõe (WP7 item 4).
FROM alpine:3.18
# "iptables" no Alpine 3.18 é o backend legado, o mesmo do nó (Ubuntu 20.04).
RUN apk add --no-cache iptables curl jq
COPY guard.sh /guard.sh
ENTRYPOINT ["/bin/sh", "/guard.sh"]
