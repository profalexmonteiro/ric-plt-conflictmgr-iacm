`reference/no_CM/` contém os primeiros 60 s da execução "no_CM" do material
suplementar de C. Adamczyk e A. Kliks, "Conflict Mitigation Framework and Conflict
Detection in O-RAN Near-RT RIC", IEEE Communications Magazine, 2023
(https://github.com/czezy/O-RAN_CMF_CM2023, `simulation_results/no_CM/`), com os
nomes de arquivo, terminações de linha e formatação numérica originais. As linhas
foram cortadas em time <= 60.0 s; nada mais foi alterado.

O teste reproduz as entradas contidas nesses arquivos (eventos de handover, RLF e
bloqueio de chamada, disponibilidade por BS, satisfação dos usuários, decisões de
cio/hyst/ttt) e espera que o gravador escreva os mesmos bytes. Para conferir os 78
arquivos das três execuções, clone o repositório e rode

    CMF_REFERENCE_RESULTS=<clone>/simulation_results go test -run TestReferenceFull ./csvresults
