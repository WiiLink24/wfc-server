package serverbrowser

import (
	"fmt"
	"wwfc/filter"
	"wwfc/logging"
	"wwfc/qr2"

	"github.com/logrusorgru/aurora/v3"
)

// DWC makes requests in the following formats:
// Matching ver 03: dwc_mver = %d and dwc_pid != %u and maxplayers = %d and numplayers < %d and dwc_mtype = %d and dwc_hoststate = %u and dwc_suspend = %u and (%s)
// Matching ver 90: dwc_mver = %d and dwc_pid != %u and maxplayers = %d and numplayers < %d and dwc_mtype = %d and dwc_mresv != dwc_pid and (%s)
// ...OR
// Self Lookup: dwc_pid = %u

// Example: dwc_mver = 90 and dwc_pid != 43 and maxplayers = 11 and numplayers < 11 and dwc_mtype = 0 and dwc_hoststate = 2 and dwc_suspend = 0 and (rk = 'vs' and ev >= 4250 and ev <= 5750 and p = 0)

func visitFilteredServers(moduleName string, queryGame string, expression string, emit func(server map[string]string)) {
	// Matchmaking search
	cf, err := filter.ParseCachedCompiled(expression, queryGame)
	if err != nil {
		logging.Error(moduleName, "Error parsing filter:", err.Error())
		return
	}

	rkFilter := cf.RKFilter()
	matched := 0

	var evalErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				evalErr = fmt.Errorf("%v", r)
			}
		}()
		qr2.VisitSessionHotIndexed(queryGame, rkFilter, func(h *filter.HotFields) {
			if h.GameName != queryGame || !h.DeviceAuth {
				return
			}
			if h.DWCMver == "90" && (h.DWCHostState != "0" && h.DWCHostState != "2") {
				return
			}
			if cf.MatchHot(h) {
				matched++
				emit(h.Data)
			}
		})
	}()

	if evalErr != nil {
		logging.Error(moduleName, "Error evaluating filter:", evalErr.Error())
		return
	}

	if matched != 0 && logging.IsLevelEnabled(4) {
		logging.Info(moduleName, "Matched", aurora.BrightCyan(matched), "servers")
	}
}

func filterSelfLookup(moduleName string, queryGame string, dwcPid string, publicIP string) []map[string]string {
	filtered, exact := qr2.FilterSelfLookupServers(queryGame, dwcPid, publicIP)
	if exact {
		logging.Info(moduleName, "Lookup", aurora.Cyan(dwcPid), "ok")
		return filtered
	}
	if len(filtered) == 0 {
		logging.Error(moduleName, "Could not find server with dwc_pid", aurora.Cyan(dwcPid))
		return nil
	}

	logging.Info(moduleName, "Self lookup for", aurora.Cyan(dwcPid), "matched", aurora.BrightCyan(len(filtered)), "servers via public IP")
	return filtered
}
