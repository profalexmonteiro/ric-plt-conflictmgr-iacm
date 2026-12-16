#==================================================================================
#   Copyright (c) 2023 Capgemini Intellectual Property.
#
#==================================================================================
#
#
#      Resumo:         Compila o ConflictMgr (com os testes) e gera a imagem de execução
#      Data:           12 fev 2023
#
###########################################################
FROM nexus3.o-ran-sc.org:10002/o-ran-sc/bldr-ubuntu20-c-go:1.0.0 as conflictMgrbuild
ARG GOVERSION="1.19"
RUN wget -nv https://dl.google.com/go/go${GOVERSION}.linux-amd64.tar.gz \
     && tar -xf go${GOVERSION}.linux-amd64.tar.gz \
     && mv go /opt/go/${GOVERSION} \
     && rm -f go*.gz

# Biblioteca compartilhada do RMR
ARG RMRVERSION=4.9.4
RUN wget --content-disposition https://packagecloud.io/o-ran-sc/release/packages/debian/stretch/rmr_${RMRVERSION}_amd64.deb/download.deb && dpkg -i rmr_${RMRVERSION}_amd64.deb && rm -rf rmr_${RMRVERSION}_amd64.deb
# Headers de desenvolvimento do RMR (cgo)
RUN wget --content-disposition https://packagecloud.io/o-ran-sc/release/packages/debian/stretch/rmr-dev_${RMRVERSION}_amd64.deb/download.deb && dpkg -i rmr-dev_${RMRVERSION}_amd64.deb && rm -rf rmr-dev_${RMRVERSION}_amd64.deb


ENV DEFAULTPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ENV PATH=$DEFAULTPATH:/usr/local/go/bin:/opt/go/${GOVERSION}/bin:/root/go/bin

RUN mkdir -p /go/src/conflictmgr
WORKDIR /go/src/conflictmgr
COPY go.sum go.sum
COPY go.mod go.mod
RUN go mod download
COPY api api
COPY cmf cmf
COPY config config
COPY conformance conformance
COPY e2codec e2codec
COPY e2control e2control
COPY internal internal
COPY security security
COPY constants constants
COPY csvresults csvresults
COPY main main
COPY procedures procedures
COPY sdlstore sdlstore
RUN go mod vendor
# Os testes unitários rodam a cada build: uma imagem só é gerada com eles passando.
RUN go test ./...
RUN go build -o conflictmgr ./main

FROM ubuntu:20.04
RUN mkdir /conflict
COPY  --from=conflictMgrbuild /go/src/conflictmgr/conflictmgr /conflict
# Configuração: o chart Helm helm/conflictmgr (namespace ricplt) monta em
# /opt/ric/config/config-file.json o arquivo gerado a partir dos seus values; o exemplo
# abaixo só é usado quando nada é montado. CFG_FILE (ou -f <arquivo>) escolhe outro arquivo.
# O xapp-frame escolhe o parser pela extensão e lê as portas como floats: num .yaml,
# escreva 8080.0 / 4560.0.
RUN mkdir -p /opt/ric/config
COPY  --from=conflictMgrbuild /go/src/conflictmgr/config/config-file.json /opt/ric/config/config-file.json
ENV CFG_FILE=/opt/ric/config/config-file.json
WORKDIR "/conflict"
# Arquivos CSV de resultados (controls.results.directory, relativo ao diretório de
# trabalho): monte um volume aqui para preservá-los.
RUN mkdir /conflict/results
VOLUME /conflict/results
ENV PLT_NAMESPACE="ricplt"
COPY --from=conflictMgrbuild /usr/local/include /usr/local/include
COPY --from=conflictMgrbuild /usr/local/lib /usr/local/lib
RUN ldconfig
ENTRYPOINT ["./conflictmgr"]
