package qr2

import (
	"bytes"
	"encoding/binary"
	"net"
	"strconv"
	"strings"
	"wwfc/common"
	"wwfc/logging"

	"github.com/logrusorgru/aurora/v3"
)

func ip4ToStrings(addr *net.UDPAddr) (ipStr, portStr, ipLEStr, portLEStr string) {
	ip4 := addr.IP.To4()
	if ip4 == nil {
		s := addr.String()
		ipStr, portStr = common.IPFormatToString(s)
		ipLEStr, portLEStr = common.IPFormatToStringLE(s)
		return
	}
	intIP := int32((uint32(ip4[0]) << 24) | (uint32(ip4[1]) << 16) | (uint32(ip4[2]) << 8) | uint32(ip4[3]))
	ipStr = strconv.FormatInt(int64(intIP), 10)
	portStr = strconv.FormatUint(uint64(addr.Port), 10)
	intIPLE := int32((uint32(ip4[3]) << 24) | (uint32(ip4[2]) << 16) | (uint32(ip4[1]) << 8) | uint32(ip4[0]))
	ipLEStr = strconv.FormatInt(int64(intIPLE), 10)
	portLEStr = portStr
	return
}

var (
	qr2InternKeys = map[string]string{
		"gamename": "gamename", "gamever": "gamever", "hostname": "hostname", "hostport": "hostport",
		"publicip": "publicip", "publicport": "publicport", "localip0": "localip0", "localip1": "localip1",
		"localport": "localport", "natneg": "natneg", "statechanged": "statechanged",
		"dwc_pid": "dwc_pid", "dwc_mver": "dwc_mver", "dwc_mtype": "dwc_mtype", "dwc_mresv": "dwc_mresv",
		"dwc_hoststate": "dwc_hoststate", "dwc_suspend": "dwc_suspend",
		"maxplayers": "maxplayers", "numplayers": "numplayers",
		"rk": "rk", "ev": "ev", "eb": "eb", "p": "p", "g": "g", "f": "f", "r": "r", "s": "s",
	}
	qr2InternVals = map[string]string{
		"": "", "0": "0", "1": "1", "2": "2", "3": "3", "4": "4", "5": "5", "6": "6", "7": "7",
		"8": "8", "9": "9", "10": "10", "11": "11", "12": "12", "90": "90",
		"vs": "vs", "bt": "bt",
		"vs_0": "vs_0", "vs_1": "vs_1", "vs_2": "vs_2", "vs_3": "vs_3", "vs_4": "vs_4", "vs_5": "vs_5",
		"bt_0": "bt_0", "bt_1": "bt_1", "bt_2": "bt_2", "bt_3": "bt_3", "bt_4": "bt_4", "bt_5": "bt_5",
		"mariokartwii": "mariokartwii", "mariokartds": "mariokartds", "smashbrawlwii": "smashbrawlwii",
	}
)

func internQR2(table map[string]string, b []byte) string {
	if s, ok := table[string(b)]; ok {
		return s
	}
	return string(b)
}

func heartbeat(moduleName string, conn net.PacketConn, addr net.UDPAddr, buffer []byte) {
	sessionId := binary.BigEndian.Uint32(buffer[1:5])

	payload := make(map[string]string, 16)
	var firstUnknown string
	rest := buffer[5:]
	for len(rest) > 0 {
		kEnd := bytes.IndexByte(rest, 0)
		if kEnd < 0 {
			break
		}
		keyBytes := rest[:kEnd]
		rest = rest[kEnd+1:]
		vEnd := bytes.IndexByte(rest, 0)
		if vEnd < 0 {
			break
		}
		valBytes := rest[:vEnd]
		rest = rest[vEnd+1:]

		if len(keyBytes) == 0 || keyBytes[0] == '+' {
			continue
		}

		if len(keyBytes) == 7 && string(keyBytes) == "unknown" {
			if firstUnknown == "" {
				firstUnknown = string(valBytes)
			}
			continue
		}

		payload[internQR2(qr2InternKeys, keyBytes)] = internQR2(qr2InternVals, valBytes)
	}

	if payload["dwc_mtype"] != "" {
		logging.Info(moduleName, "Match type:", aurora.Cyan(payload["dwc_mtype"]))
	}

	if payload["dwc_hoststate"] != "" {
		logging.Info(moduleName, "Host state:", aurora.Cyan(payload["dwc_hoststate"]))
	}

	realIP, realPort, realIPLE, realPortLE := ip4ToStrings(&addr)

	noIP := false
	if ip, ok := payload["publicip"]; !ok || ip == "0" {
		noIP = true
	}

	clientEndianness := common.GetExpectedUnitCode(payload["gamename"])
	if !noIP && clientEndianness == ClientBigEndian {
		if payload["publicip"] != realIP || payload["publicport"] != realPort {
			// Client is mistaken about its public IP
			logging.Error(moduleName, "Public IP mismatch")
			return
		}
	} else if !noIP && clientEndianness == ClientLittleEndian {
		if payload["publicip"] != realIPLE || payload["publicport"] != realPortLE {
			// Client is mistaken about its public IP
			logging.Error(moduleName, "Public IP mismatch")
			return
		}
	}
	// Else it's a cross-compatible game and the endianness is ambiguous

	payload["publicip"] = realIP
	payload["publicport"] = realPort

	lookupAddr := makeLookupAddrUDP(&addr)

	statechanged, ok := payload["statechanged"]
	if ok && statechanged == "2" {
		logging.Notice(moduleName, "Client session shutdown")
		mutex.Lock()
		removeSession(lookupAddr)
		mutex.Unlock()
		return
	}

	if ratingError := checkValidRating(moduleName, payload); ratingError != "ok" {
		mutex.RLock()
		session, sessionExists := sessions[lookupAddr]
		if sessionExists && session.login != nil {
			profileId := session.login.ProfileID

			mutex.RUnlock()
			gpErrorCallback(profileId, ratingError)
			return
		} else {
			// Else don't return and move on, so we can return an error once logged in
			mutex.RUnlock()
		}
	}

	session, ok := setSessionData(moduleName, &addr, sessionId, payload)
	if !ok {
		return
	}

	if firstUnknown != "" {
		// Try to login using the first unknown as a profile ID
		// This makes it possible to execute the exploit on the client sooner

		mutex.Lock()
		sessionPtr, sessionExists := sessions[lookupAddr]
		if !sessionExists {
			logging.Error(moduleName, "Session not found")
		} else if sessionPtr.login == nil {
			logging.Info(moduleName, "Attempting to use unknown as profile ID", aurora.Cyan(firstUnknown))
			sessionPtr.setProfileID(moduleName, firstUnknown, "")
		}
		session = *sessionPtr
		mutex.Unlock()
	}

	if !session.Authenticated || noIP {
		sendChallenge(conn, addr, session, lookupAddr)
	}

	if login := session.login; !session.ExploitReceived && login != nil && session.login.NeedsExploit {
		// The version of DWC in Mario Kart DS doesn't check matching status
		if (!noIP && statechanged == "1") || login.GameCode == "AMCE" || login.GameCode == "AMCP" || login.GameCode == "AMCJ" {
			logging.Notice(moduleName, "Sending SBCM exploit to DNS patcher client")
			sendClientExploit(moduleName, session)
		}
	}

	mutex.Lock()
	if session.groupPointer != nil {
		if session.groupPointer.server == nil {
			session.groupPointer.findNewServer()
		} else {
			// Update the match type if needed
			session.groupPointer.updateMatchType()
		}
	}
	mutex.Unlock()
}

func checkValidRating(moduleName string, payload map[string]string) string {
	if payload["gamename"] != "mariokartwii" {
		return "ok"
	}

	if public, isBattle := isPublicMatchRegion(payload["rk"]); public {
		// ev and eb values must be in range 1 to 9999
		if ev := payload["ev"]; !isBattle && ev != "" {
			evInt, err := strconv.ParseInt(ev, 10, 16)
			if err != nil || evInt < 1 || evInt > 9999 {
				logging.Error(moduleName, "Invalid ev value:", aurora.Cyan(ev))
				return "invalid_elo"
			}
		} else if eb := payload["eb"]; isBattle && eb != "" {
			ebInt, err := strconv.ParseInt(eb, 10, 16)
			if err != nil || ebInt < 1 || ebInt > 9999 {
				logging.Error(moduleName, "Invalid eb value:", aurora.Cyan(eb))
				return "invalid_elo"
			}
		}
	}
	return "ok"
}

func isPublicMatchRegion(rk string) (bool, bool) {
	if rk == "vs" {
		return true, false
	} else if rk == "bt" {
		return true, true
	} else if len(rk) == 4 && rk[3] >= '0' && rk[3] < '6' {
		if strings.HasPrefix(rk, "vs_") {
			return true, false
		} else if strings.HasPrefix(rk, "bt_") {
			return true, true
		}
	}
	return false, false
}
