// Package csvresults grava os arquivos CSV de resultados da avaliação do CMF
// de Adamczyk & Kliks, exatamente no layout do diretório "simulation_results"
// do repositório suplementar (https://github.com/czezy/O-RAN_CMF_CM2023):
//
//	<diretório>/<cenário>/<tipo>_<Wed_Aug_3_16-34-11_2022>_<usuáriosPorBS>_<tag>.csv
//
//	avail   time,availability                                disponibilidade média das BSs (carga = 1 - avail)
//	satis   time,satisfaction                                satisfação média dos usuários
//	lb      time,lb ratio                                    índice de Jain das cargas das BSs
//	cb      time,user,x pos,y pos                            bloqueios de chamada
//	rlf     time,current bs,user,conn_sinr,x pos,y pos       falhas de enlace de rádio
//	ho      time,previous bs,current bs,user,conn_sinr,x pos,y pos   handovers
//	pp      time,current bs,user,conn_sinr,x pos,y pos,ho pp time    handovers ping-pong
//	bs-<id> time,current bs,availability,cio,hyst,ttt        disponibilidade e parâmetros por BS
//
// As linhas terminam em "\r\n" (csv.writer do Python) e os números reais são
// strings de repr() do Python ([PyFloat]). Cenário e tag são "no_CM"/"MROMLB"
// (CM desabilitado), "prio_MRO"/"prioMRO" e "prio_MLB"/"prioMLB" (CR Agent
// priorizando MRO ou MLB); ver [ScenarioNames].
//
// O componente CM não enxerga os usuários, então a RAN (o cenário ns-3 ou um
// coletor de KPIs) informa por REST os eventos de handover, RLF e bloqueio de
// chamada e as amostras de disponibilidade por BS e de satisfação dos usuários.
// O próprio CM fornece o que ele sabe: os valores de cio / hyst / ttt em vigor
// (as últimas decisões que ele permitiu), os handovers ping-pong (deduzidos dos
// handovers pela regra do artigo: volta à BS anterior em até 10 s), a
// disponibilidade da rede (média do numpy) e a lb ratio.
//
// Uso típico: [New] cria os arquivos da primeira execução, [Recorder.Start]
// inicia a amostragem por timer, [Recorder.RecordEvents] e
// [Recorder.RecordSample] recebem os dados, [Recorder.Restart] abre uma nova
// execução e [Recorder.Close] fecha tudo.
package csvresults
