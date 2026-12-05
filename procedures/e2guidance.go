package procedures

import "net/http"

func (a *API) handleE2Guidance(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusBadRequest, errorBody{
		Error: "E2 guidance without target values is unsupported; submit a cell control to /ric/v1/cmf/evaluate",
	})
}
