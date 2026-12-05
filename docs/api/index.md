# Conflict Manager — documentação de referência

Referência gerada a partir dos comentários do código. Para a visão geral, a API REST, os arquivos CSV e a implantação, veja o README.md do repositório.

Módulo `conflict-manager`. Para regenerar: `docs/generate_docs.sh`.

| Pacote | Resumo |
|---|---|
| [conflict-manager/cmf](cmf.md) | Package cmf implementa o Conflict Mitigation Framework (CMF), o componente CM (Conflict Management) da Near-RT RIC descrito por C. Adamczyk e A. Kliks, "Conflict Mitigation Framework and Conflict Detection in O-RAN Near-RT RIC", IEEE Communications Magazine, dez. 2023 (DOI 10.1109/MCOM.018.2200752). |
| [conflict-manager/config](config.md) | Package config lê a configuração do Conflict Manager, que fica na seção "controls" do arquivo de configuração do xapp-frame (ver config/config-file.json e helm/conflictmgr/values.yaml). |
| [conflict-manager/constants](constants.md) | Package constants reúne as constantes compartilhadas pelos pacotes do Conflict Manager: as rotas da API REST, os tipos de recurso das requisições de E2 guidance (herdadas da Fase 1 do Conflict Manager da O-RAN SC) e o controlTimespan padrão dessas requisições. |
| [conflict-manager/csvresults](csvresults.md) | Package csvresults grava os arquivos CSV de resultados da avaliação do CMF de Adamczyk & Kliks, exatamente no layout do diretório "simulation_results" do repositório suplementar (https://github.com/czezy/O-RAN_CMF_CM2023): |
| [conflict-manager/main](main.md) | Comando conflictmgr: o Conflict Manager, componente CM da Near-RT RIC. |
| [conflict-manager/procedures](procedures.md) | Package procedures expõe a API REST do Conflict Manager (componente CM da Near-RT RIC). As rotas são registradas no servidor HTTP do xapp-frame (porta 8080, Service service-ricplt-conflictmgr-http.ricplt): |
| [conflict-manager/sdlstore](sdlstore.md) | Package sdlstore implementa o banco de dados do CMF ([cmf.Database]) sobre a Shared Data Layer (SDL) da Near-RT RIC, isto é, sobre o Redis do dbaas. |
