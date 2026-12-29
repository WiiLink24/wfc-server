package api

import (
	"net/http"
	"wwfc/qr2"
)

type StatsResponseSpec = qr2.StatsCounts

func HandleStats(w http.ResponseWriter, r *http.Request) {
	query, err := parseGet(r, w, RoleNone)
	if err != nil {
		return
	}

	replyOK(w, qr2.ComputeStats(query["game"]))
}
