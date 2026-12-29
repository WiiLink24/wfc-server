package gpcm

import (
	"strconv"
	"strings"
	"wwfc/common"
	"wwfc/logging"
	"wwfc/qr2"

	"github.com/logrusorgru/aurora/v3"
)

func removeFromUint32Array(arrayPointer *[]uint32, index int) {
	array := *arrayPointer
	arrayLength := len(array)

	if index < 0 || index >= arrayLength {
		return // Ignore?
	}

	lastIndex := arrayLength - 1

	array[index] = array[lastIndex]
	*arrayPointer = array[:lastIndex]
}

func (g *GameSpySession) isFriendAdded(profileId uint32) bool {
	for _, storedPid := range g.FriendList {
		if storedPid == profileId {
			return true
		}
	}
	return false
}

func (g *GameSpySession) getFriendIndex(profileId uint32) int {
	for i, storedPid := range g.FriendList {
		if storedPid == profileId {
			return i
		}
	}
	return -1
}

func (g *GameSpySession) isFriendAuthorized(profileId uint32) bool {
	for _, storedPid := range g.AuthFriendList {
		if storedPid == profileId {
			return true
		}
	}
	return false
}

func (g *GameSpySession) getAuthorizedFriendIndex(profileId uint32) int {
	for i, storedPid := range g.AuthFriendList {
		if storedPid == profileId {
			return i
		}
	}
	return -1
}

const (
	// addFriendMessage = "\r\n\r\n|signed|00000000000000000000000000000000"

	// Message used by DS games and some Wii games
	bm1AuthMessage = "I have authorized your request to add me to your list"

	logOutMessage = "|s|0|ss|Offline|ls||ip|0|p|0|qm|0"
)

func (g *GameSpySession) isBm1AuthMessageNeeded() bool {
	return g.UnitCode == UnitCodeDS || g.UnitCode == UnitCodeDSAndWii || g.GameName == "jissenpachwii" || g.GameName == "drmariowii" || g.GameName == "pokebattlewii"
}

type friendPacketTarget struct {
	connIndex uint64
	data      []byte
}

func formatBMMessage(msgType string, from uint32, msg string) []byte {
	return []byte(common.CreateGameSpyMessage(common.GameSpyCommand{
		Command:      "bm",
		CommandValue: msgType,
		OtherValues: map[string]string{
			"f":   strconv.FormatUint(uint64(from), 10),
			"msg": msg,
		},
	}))
}

func sendOrClose(connIndex uint64, data []byte) {
	if err := common.SendPacket(ServerName, connIndex, data); err != nil {
		logging.Error("GPCM", "Failed to send packet:", err)
		_ = common.CloseConnection(ServerName, connIndex)
	}
}

func flushPacketTargets(targets []friendPacketTarget) {
	for _, t := range targets {
		sendOrClose(t.connIndex, t.data)
	}
}

func (g *GameSpySession) addFriend(command common.GameSpyCommand) {
	strNewProfileId := command.OtherValues["newprofileid"]
	newProfileId, err := strconv.ParseUint(strNewProfileId, 10, 32)
	if err != nil {
		g.replyError(ErrAddFriend)
		return
	}

	if newProfileId == uint64(g.User.ProfileId) {
		logging.Error(g.ModuleName, "Attempt to add self as friend")
		g.replyError(ErrAddFriendBadNew)
		return
	}

	fc := common.CalcFriendCodeString(uint32(newProfileId), g.User.GsbrCode[:4])
	logging.Info(g.ModuleName, "Add friend:", aurora.Cyan(strNewProfileId), aurora.Cyan(fc))

	var targets []friendPacketTarget

	mutex.Lock()
	authorized := g.isFriendAuthorized(uint32(newProfileId))
	if !g.User.OpenHost && authorized {
		mutex.Unlock()
		logging.Info(g.ModuleName, "Attempt to add a friend who is already authorized")
		// This seems to always happen, do we need to return an error?
		// DWC vocally ignores the error anyway, so let's not bother
		// g.replyError(ErrAddFriendAlreadyFriends)
		return
	}

	// TODO: Add a limit
	if !g.isFriendAdded(uint32(newProfileId)) {
		g.FriendList = append(g.FriendList, uint32(newProfileId))
	}

	// Check if destination has added the sender
	newSession, ok := sessions[uint32(newProfileId)]
	if !ok || newSession == nil || !newSession.LoggedIn {
		mutex.Unlock()
		logging.Info(g.ModuleName, "Destination is not online")
		return
	}

	if newSession.GameName != g.GameName {
		mutex.Unlock()
		logging.Error(g.ModuleName, "Destination is not playing the same game")
		// g.replyError(ErrAddFriendBadNew)
		return
	}

	if !newSession.User.OpenHost && !newSession.isFriendAdded(g.User.ProfileId) {
		mutex.Unlock()
		// Not an error, just ignore for now
		logging.Info(g.ModuleName, "Destination has not added sender")
		return
	}

	// Friends are now mutual!
	// TODO: Add a limit
	if !authorized {
		g.AuthFriendList = append(g.AuthFriendList, uint32(newProfileId))
		newSession.AuthFriendList = append(newSession.AuthFriendList, g.User.ProfileId)
	}

	// Send friend auth message
	sendMessageToSessionBuffer("4", newSession.User.ProfileId, g, "")

	if g.isBm1AuthMessageNeeded() {
		sendMessageToSessionBuffer("1", newSession.User.ProfileId, g, bm1AuthMessage)
	}

	if newSession.isFriendAdded(g.User.ProfileId) && !g.User.OpenHost {
		// If we're open host then this would've been sent already
		targets = append(targets, friendPacketTarget{
			connIndex: newSession.ConnIndex,
			data:      formatBMMessage("4", g.User.ProfileId, ""),
		})

		if newSession.isBm1AuthMessageNeeded() {
			targets = append(targets, friendPacketTarget{
				connIndex: newSession.ConnIndex,
				data:      formatBMMessage("1", g.User.ProfileId, bm1AuthMessage),
			})
		}

		targets = g.appendFriendStatusTarget(newSession.User.ProfileId, nil, targets)
	}

	targets = newSession.appendFriendStatusTarget(g.User.ProfileId, nil, targets)
	mutex.Unlock()

	flushPacketTargets(targets)
}

func (g *GameSpySession) removeFriend(command common.GameSpyCommand) {
	strDelProfileID := command.OtherValues["delprofileid"]
	delProfileID64, err := strconv.ParseUint(strDelProfileID, 10, 32)
	if err != nil {
		logging.Error(g.ModuleName, aurora.Cyan(strDelProfileID), "is not a valid profile id")
		g.replyError(ErrDeleteFriend)
		return
	}
	delProfileID32 := uint32(delProfileID64)

	fc := common.CalcFriendCodeString(delProfileID32, g.User.GsbrCode[:4])
	logging.Info(g.ModuleName, "Remove friend:", aurora.Cyan(strDelProfileID), aurora.Cyan(fc))

	var targets []friendPacketTarget

	mutex.Lock()
	if g.isFriendAdded(delProfileID32) {
		delProfileIDIndex := g.getFriendIndex(delProfileID32)
		removeFromUint32Array(&g.FriendList, delProfileIDIndex)
	}

	if !g.User.OpenHost {
		if g.isFriendAuthorized(delProfileID32) {
			delProfileIDIndex := g.getAuthorizedFriendIndex(delProfileID32)
			removeFromUint32Array(&g.AuthFriendList, delProfileIDIndex)
		}

		if session, ok := sessions[delProfileID32]; ok && session.LoggedIn && session.isFriendAuthorized(g.User.ProfileId) {
			targets = append(targets, friendPacketTarget{
				connIndex: session.ConnIndex,
				data:      formatBMMessage("100", g.User.ProfileId, logOutMessage),
			})
		}
	}
	mutex.Unlock()

	flushPacketTargets(targets)
}

func (g *GameSpySession) authAddFriend(command common.GameSpyCommand) {
	strFromProfileId := command.OtherValues["fromprofileid"]
	fromProfileId, err := strconv.ParseUint(strFromProfileId, 10, 32)
	if err != nil {
		logging.Error(g.ModuleName, "Invalid profile ID string:", aurora.Cyan(strFromProfileId))
		g.replyError(ErrAuthAddBadFrom)
		return
	}

	var targets []friendPacketTarget

	mutex.Lock()
	if !g.isFriendAuthorized(uint32(fromProfileId)) {
		mutex.Unlock()
		logging.Error(g.ModuleName, "Sender", aurora.Cyan(fromProfileId), "is not an authorized friend")
		g.replyError(ErrAuthAddBadFrom)
		return
	}

	targets = g.collectExchangeFriendStatus(uint32(fromProfileId), targets)
	mutex.Unlock()

	flushPacketTargets(targets)
}

func (g *GameSpySession) setStatus(command common.GameSpyCommand) {
	status := command.CommandValue
	logging.Notice(g.ModuleName, "New status:", aurora.BrightMagenta(status))

	qr2.ProcessGPStatusUpdate(g.User.ProfileId, g.QR2IP, status)

	statstring, ok := command.OtherValues["statstring"]
	if !ok {
		logging.Warn(g.ModuleName, "Missing statstring")
		statstring = ""
	}

	locstring, ok := command.OtherValues["locstring"]
	if !ok {
		logging.Warn(g.ModuleName, "Missing locstring")
		locstring = ""
	}

	statusMsg := "|s|" + status + "|ss|" + statstring + "|ls|" + locstring + "|ip|0|p|0|qm|0"

	var targets []friendPacketTarget

	mutex.Lock()
	if status == "3" && g.User.Restricted {
		logging.Warn(g.ModuleName, "Restricted user searching for public rooms")
		kickPlayer(g.User.ProfileId, "restricted_join")
	}

	g.LocString = locstring
	g.Status = statusMsg

	if !g.StatusSet && g.User.OpenHost {
		targets = g.collectOpenHostEnabled(false, targets)
	}

	g.StatusSet = true

	// Pre-format the broadcast packet once for all online friends.
	if len(g.AuthFriendList) > 0 {
		preformatted := formatBMMessage("100", g.User.ProfileId, statusMsg)
		for _, storedPid := range g.AuthFriendList {
			targets = g.appendFriendStatusTarget(storedPid, preformatted, targets)
		}
	}
	mutex.Unlock()

	flushPacketTargets(targets)
}

func sendMessageToSessionBuffer(msgType string, from uint32, session *GameSpySession, msg string) {
	session.WriteBuffer += common.CreateGameSpyMessage(common.GameSpyCommand{
		Command:      "bm",
		CommandValue: msgType,
		OtherValues: map[string]string{
			"f":   strconv.FormatUint(uint64(from), 10),
			"msg": msg,
		},
	})
}

// appendFriendStatusTarget collects the status packet for profileId while mutex is held.
func (g *GameSpySession) appendFriendStatusTarget(profileId uint32, preformatted []byte, targets []friendPacketTarget) []friendPacketTarget {
	if !g.isFriendAuthorized(profileId) {
		return targets
	}

	if session, ok := sessions[profileId]; ok && session.LoggedIn && session.isFriendAdded(g.User.ProfileId) {
		// Prevent players abusing a stack overflow exploit with the locstring in Mario Kart Wii
		if session.NeedsExploit && strings.HasPrefix(session.GameCode, "RMC") && len(g.LocString) > 0x14 {
			logging.Warn("GPCM", "Blocked message from", aurora.Cyan(g.User.ProfileId), "to", aurora.Cyan(session.User.ProfileId), "due to a stack overflow exploit")
			return targets
		}

		session.recordStatusSent(g.User.ProfileId)
		data := preformatted
		if data == nil {
			data = formatBMMessage("100", g.User.ProfileId, g.Status)
		}
		targets = append(targets, friendPacketTarget{
			connIndex: session.ConnIndex,
			data:      data,
		})
	}
	return targets
}

func (g *GameSpySession) collectExchangeFriendStatus(profileId uint32, targets []friendPacketTarget) []friendPacketTarget {
	if session, ok := sessions[profileId]; ok && session.LoggedIn {
		if session.isFriendAdded(g.User.ProfileId) && session.isFriendAuthorized(g.User.ProfileId) {
			if session.NeedsExploit && strings.HasPrefix(session.GameCode, "RMC") && len(g.LocString) > 0x14 {
				logging.Warn("GPCM", "Blocked message from", aurora.Cyan(g.User.ProfileId), "to", aurora.Cyan(session.User.ProfileId), "due to a stack overflow exploit")
				return targets
			}

			session.recordStatusSent(g.User.ProfileId)
			targets = append(targets, friendPacketTarget{
				connIndex: session.ConnIndex,
				data:      formatBMMessage("100", g.User.ProfileId, g.Status),
			})
		}

		if g.isFriendAdded(profileId) && g.isFriendAuthorized(profileId) {
			if g.NeedsExploit && strings.HasPrefix(g.GameCode, "RMC") && len(session.LocString) > 0x14 {
				logging.Warn("GPCM", "Blocked message from", aurora.Cyan(session.User.ProfileId), "to", aurora.Cyan(g.User.ProfileId), "due to a stack overflow exploit")
				return targets
			}

			g.recordStatusSent(profileId)
			sendMessageToSessionBuffer("100", profileId, g, session.Status)
		}
	}
	return targets
}

func (g *GameSpySession) recordStatusSent(sender uint32) {
	for _, friend := range g.RecvStatusFromList {
		if friend == sender {
			return
		}
	}

	g.RecvStatusFromList = append(g.RecvStatusFromList, sender)
}

func (g *GameSpySession) sendLogoutStatus() {
	var targets []friendPacketTarget

	mutex.Lock()
	if len(g.AuthFriendList) > 0 {
		logoutPacket := formatBMMessage("100", g.User.ProfileId, logOutMessage)
		for _, storedPid := range g.AuthFriendList {
			if session, ok := sessions[storedPid]; ok && session.LoggedIn && session.isFriendAuthorized(g.User.ProfileId) {
				delProfileIDIndex := session.getAuthorizedFriendIndex(g.User.ProfileId)
				removeFromUint32Array(&session.AuthFriendList, delProfileIDIndex)
				targets = append(targets, friendPacketTarget{
					connIndex: session.ConnIndex,
					data:      logoutPacket,
				})
			}
		}
	}
	mutex.Unlock()

	flushPacketTargets(targets)
}

func (g *GameSpySession) collectOpenHostEnabled(sendStatus bool, targets []friendPacketTarget) []friendPacketTarget {
	authPacket := formatBMMessage("4", g.User.ProfileId, "")
	var bm1Packet []byte

	for _, session := range sessions {
		if session.LoggedIn && session.isFriendAdded(g.User.ProfileId) && !session.isFriendAuthorized(g.User.ProfileId) {
			session.AuthFriendList = append(session.AuthFriendList, g.User.ProfileId)
			g.AuthFriendList = append(g.AuthFriendList, session.User.ProfileId)
			targets = append(targets, friendPacketTarget{
				connIndex: session.ConnIndex,
				data:      authPacket,
			})

			if session.isBm1AuthMessageNeeded() {
				if bm1Packet == nil {
					bm1Packet = formatBMMessage("1", g.User.ProfileId, bm1AuthMessage)
				}
				targets = append(targets, friendPacketTarget{
					connIndex: session.ConnIndex,
					data:      bm1Packet,
				})
			}

			if sendStatus {
				targets = session.appendFriendStatusTarget(g.User.ProfileId, nil, targets)
			}
		}
	}
	return targets
}

func (g *GameSpySession) openHostEnabled(sendStatus bool) {
	mutex.Lock()
	targets := g.collectOpenHostEnabled(sendStatus, nil)
	mutex.Unlock()
	flushPacketTargets(targets)
}

func (g *GameSpySession) openHostDisabled() {
	var targets []friendPacketTarget

	mutex.Lock()
	var logoutPacket []byte
	for _, id := range g.AuthFriendList {
		if g.isFriendAdded(id) {
			break
		}

		delProfileIDIndex := g.getAuthorizedFriendIndex(id)
		removeFromUint32Array(&g.AuthFriendList, delProfileIDIndex)

		if session, ok := sessions[id]; ok && session.LoggedIn && session.isFriendAuthorized(g.User.ProfileId) {
			delProfileIDIndex := session.getAuthorizedFriendIndex(g.User.ProfileId)
			removeFromUint32Array(&session.AuthFriendList, delProfileIDIndex)
			if logoutPacket == nil {
				logoutPacket = formatBMMessage("100", g.User.ProfileId, logOutMessage)
			}
			targets = append(targets, friendPacketTarget{
				connIndex: session.ConnIndex,
				data:      logoutPacket,
			})
		}
	}
	mutex.Unlock()

	flushPacketTargets(targets)
}
