// Package cmf implementa o Conflict Mitigation Framework Intent-Aware.
// Framework executa o ciclo de avaliação sob um mutex. CDAgent detecta
// sobreposições e atribui origem, PMon acompanha violações de satisfação por
// célula, e CRAgent arbitra ou contém ações. Database registra autorizações de
// controle via SDL ou em memória.
package cmf
