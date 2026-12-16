package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gerrit.o-ran-sc.org/r/ric-plt/xapp-frame/pkg/xapp"
)

// O rtmgr (0.9.6 no testbed) só gera rotas de plataforma para SUBMAN e E2MAN:
// um componente novo em PlatformComponents/PlatformRoutes é descartado
// ("Addition of route skipped"). Por isso o CM registra a rota das respostas
// ao RIC Control (e2term -> CM) pela API de rotas dinâmicas do rtmgr
// (POST /handles/addrmrroute).
//
// A rota é exata, uma por ricInstanceID do bloco do CM: o e2term envia a
// resposta com subId = ricInstanceID, e o RMR prefere a chave (tipo, subId)
// à genérica (tipo, -1). A genérica o rtmgr gera para todo xApp que declara
// RIC_CONTROL_REQ; com duas linhas para a mesma chave, só uma vale, e qual
// vale muda conforme a ordem da tabela distribuída.
//
// As rotas dinâmicas ficam só na memória do rtmgr: o CM confere a tabela
// periodicamente e as registra de novo depois de um reinício do rtmgr.

type rmrRoute struct {
	MessageType    int    `json:"MessageType"`
	TargetEndPoint string `json:"TargetEndPoint"`
	SubscriptionID int    `json:"SubscriptionID"`
	SenderEndPoint string `json:"SenderEndPoint"`
}

// keepRtmgrRoutes mantém no rtmgr (base, p.ex.
// http://service-ricplt-rtmgr-http.ricplt:3800/ric/v1) as rotas
// (12041|12042, subId) até target (host:porta RMR do CM), para cada subId.
func keepRtmgrRoutes(base, target string, subIDs []uint16, every time.Duration) {
	client := &http.Client{Timeout: 5 * time.Second}
	routes := make([]rmrRoute, 0, 2*len(subIDs))
	for _, id := range subIDs {
		routes = append(routes,
			rmrRoute{MessageType: ricControlAck, TargetEndPoint: target, SubscriptionID: int(id)},
			rmrRoute{MessageType: ricControlFailure, TargetEndPoint: target, SubscriptionID: int(id)})
	}
	registered := false
	for {
		missing, err := missingRoutes(client, base, routes)
		switch {
		case err != nil:
			xapp.Logger.Warn("rtmgr: cannot read the route table: %v", err)
		case len(missing) > 0:
			if err := addRoutes(client, base, missing); err != nil {
				xapp.Logger.Warn("rtmgr: cannot add the RIC control response routes: %v", err)
			} else {
				if registered {
					xapp.Logger.Warn("rtmgr: RIC control response routes were missing (rtmgr restarted?); added again")
				} else {
					xapp.Logger.Info("rtmgr: %d routes 12041/12042 (e2term -> %s, subId %d..%d) added",
						len(missing), target, subIDs[0], subIDs[len(subIDs)-1])
				}
				registered = true
			}
		default:
			registered = true
		}
		time.Sleep(every)
	}
}

// missingRoutes devolve as rotas que não estão na tabela do rtmgr
// (GET /getdebuginfo, linhas "mse|<tipo>|<subid>|<destinos>").
func missingRoutes(c *http.Client, base string, want []rmrRoute) ([]rmrRoute, error) {
	resp, err := c.Get(base + "/getdebuginfo")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("getdebuginfo: HTTP %d", resp.StatusCode)
	}
	var info struct {
		RouteTable []string `json:"RouteTable"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, line := range info.RouteTable {
		have[strings.TrimSpace(line)] = true
	}
	var missing []rmrRoute
	for _, r := range want {
		if !have[fmt.Sprintf("mse|%d|%d|%s", r.MessageType, r.SubscriptionID, r.TargetEndPoint)] {
			missing = append(missing, r)
		}
	}
	return missing, nil
}

func addRoutes(c *http.Client, base string, routes []rmrRoute) error {
	body, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	resp, err := c.Post(base+"/handles/addrmrroute", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("addrmrroute: HTTP %d", resp.StatusCode)
	}
	return nil
}
