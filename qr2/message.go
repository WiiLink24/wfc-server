package qr2

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"wwfc/common"
	"wwfc/logging"

	"github.com/logrusorgru/aurora/v3"
	"gvisor.dev/gvisor/pkg/sleep"
)

var exploitCache sync.Map

func printHex(data []byte) string {
	if !logging.IsLevelEnabled(2) {
		return ""
	}
	var b strings.Builder
	b.Grow(len(data) * 3)
	const hexChars = "0123456789abcdef"
	for i := 0; i < len(data); i++ {
		if (i % 32) == 0 {
			b.WriteByte('\n')
		}
		b.WriteByte(hexChars[data[i]>>4])
		b.WriteByte(hexChars[data[i]&0xf])
		b.WriteByte(' ')
	}
	return b.String()
}

func SendClientMessage(senderIP string, destSearchID uint64, message []byte) {
	moduleName := "QR2/MSG"

	var matchData common.MatchCommandData
	var sender *Session
	var receiver *Session

	useSearchID := destSearchID < (1 << 24)
	mutex.RLock()
	if useSearchID {
		receiver = sessionBySearchID[destSearchID]
	} else {
		// It's an IP address, used in some circumstances
		receiver = sessions[destSearchID]
	}

	if receiver == nil || !receiver.Authenticated {
		mutex.RUnlock()
		logging.Error(moduleName, "Destination", aurora.Cyan(destSearchID), "does not exist")
		return
	}

	if destPid, ok := receiver.Data["dwc_pid"]; !ok || destPid == "" {
		mutex.RUnlock()
		logging.Error(moduleName, "Destination", aurora.Cyan(destSearchID), "has no profile ID")
		return
	}
	mutex.RUnlock()

	login := receiver.login
	if login == nil || !login.DeviceAuthenticated {
		logging.Error(moduleName, "Destination", aurora.Cyan(destSearchID), "is not device authenticated")
		return
	}

	// Decode and validate the message
	isNatnegPacket := false
	if len(message) >= 2 && bytes.Equal(message[:2], []byte{0xfd, 0xfc}) {
		// Sending natneg cookie
		isNatnegPacket = true
		if len(message) != 0xA {
			logging.Error(moduleName, "Received invalid length NATNEG packet")
			return
		}

		natnegID := binary.LittleEndian.Uint32(message[0x6:0xA])
		moduleName = "QR2/MSG:s" + strconv.FormatUint(uint64(natnegID), 10)
	} else if len(message) >= 4 && (bytes.Equal(message[:4], []byte{0xbb, 0x49, 0xcc, 0x4d}) || bytes.Equal(message[:4], []byte("SBCM"))) {
		// DWC match command
		if len(message) < 0x14 || len(message) > 0x94 {
			logging.Error(moduleName, "Received invalid length match command packet")
			return
		}

		version := int(binary.LittleEndian.Uint32(message[0x04:0x08]))
		if version != 3 && version != 11 && version != 90 {
			logging.Error(moduleName, "Received invalid match version")
			return
		}

		senderProfileID := binary.LittleEndian.Uint32(message[0x10:0x14])
		moduleName = "QR2/MSG:p" + strconv.FormatUint(uint64(senderProfileID), 10)

		if (int(message[9]) + 0x14) != len(message) {
			logging.Error(moduleName, "Received invalid match command packet header")
			return
		}

		qr2IP := binary.BigEndian.Uint32(message[0x0C:0x10])
		qr2Port := binary.LittleEndian.Uint16(message[0x0A:0x0C])

		mutex.RLock()
		sender = sessions[(uint64(qr2Port)<<32)|uint64(qr2IP)]
		mutex.RUnlock()
		if sender == nil || !sender.Authenticated {
			logging.Error(moduleName, "Session does not exist with QR2 IP and port")
			return
		}

		if !sender.setProfileID(moduleName, strconv.FormatUint(uint64(senderProfileID), 10), strings.Split(senderIP, ":")[0]) {
			// Error already logged
			return
		}

		login := sender.login
		if login == nil || !login.DeviceAuthenticated {
			logging.Error(moduleName, "Sender is not device authenticated")
			return
		}

		mutex.RLock()
		if sender.Data["gamename"] != receiver.Data["gamename"] {
			mutex.RUnlock()
			logging.Error(moduleName, "Sender and receiver are not playing the same game")
			return
		}
		mutex.RUnlock()

		var ok bool
		matchData, ok = common.DecodeMatchCommand(message[8], message[0x14:], version)
		if !ok {
			logging.Error(moduleName, "Received invalid match command:", aurora.Cyan(printHex(message)))
			return
		}

		if message[8] == common.MatchReservation {
			if matchData.Reservation.HasPublicIP {
				if qr2IP != matchData.Reservation.PublicIP {
					logging.Error(moduleName, "RESERVATION: Public IP mismatch in header and command")
					return
				}

				if qr2Port != matchData.Reservation.PublicPort {
					logging.Error(moduleName, "RESERVATION: Public port mismatch in header and command")
					return
				}
			}

			if version == 90 {
				if matchData.Reservation.LocalPort < 1024 {
					logging.Error(moduleName, "RESERVATION: Local port is reserved")
					return
				}
			}

			if useSearchID {
				matchData.Reservation.PublicIP = uint32(sender.SearchID & 0xffffffff)
				matchData.Reservation.PublicPort = uint16((sender.SearchID >> 32) & 0xffff)
				matchData.Reservation.LocalIP = 0
				matchData.Reservation.LocalPort = 0
			}
		}

		if message[8] == common.MatchResvOK {
			if qr2IP != matchData.ResvOK.PublicIP {
				logging.Error(moduleName, "RESERVATION: Public IP mismatch in header and command")
				return
			}

			if qr2Port != matchData.ResvOK.PublicPort {
				logging.Error(moduleName, "RESERVATION: Public port mismatch in header and command")
				return
			}

			if version == 90 {
				if matchData.ResvOK.LocalPort < 1024 {
					logging.Error(moduleName, "RESV_OK: Local port is reserved")
					return
				}

				if matchData.ResvOK.ProfileID != senderProfileID {
					logging.Error(moduleName, "RESV_OK: Profile ID mismatch in header")
					return
				}
			}

			if useSearchID {
				matchData.ResvOK.PublicIP = uint32(sender.SearchID & 0xffffffff)
				matchData.ResvOK.PublicPort = uint16((sender.SearchID >> 32) & 0xffff)
				matchData.ResvOK.LocalIP = 0
				matchData.ResvOK.LocalPort = 0
			}
		}

		if message[8] == common.MatchTellAddr {
			mutex.RLock()
			if sender.Data["publicip"] != receiver.Data["publicip"] {
				mutex.RUnlock()
				logging.Error(moduleName, "TELL_ADDR: Public IP does not match receiver")
				return
			}
			mutex.RUnlock()

			if matchData.TellAddr.LocalPort < 1024 {
				logging.Error(moduleName, "TELL_ADDR: Local port is reserved")
				return
			}
		}

		if useSearchID {
			// Convert public IP to search ID
			qr2SearchID := binary.LittleEndian.AppendUint16([]byte{}, uint16((sender.SearchID>>32)&0xffff))
			qr2SearchID = binary.BigEndian.AppendUint32(qr2SearchID, uint32(sender.SearchID&0xffffffff))
			message = append(message[:0x0A], append(qr2SearchID, message[0x10:0x14]...)...)
		} else {
			message = message[:0x14]
		}

		var matchMessage []byte
		matchMessage, ok = common.EncodeMatchCommand(message[8], matchData)
		if !ok || len(matchMessage) > 0x80 {
			logging.Error(moduleName, "Failed to reencode match command:", aurora.Cyan(printHex(message)))
			return
		}

		if len(matchMessage) != 0 {
			message = append(message, matchMessage...)
		}
	} else {
		logging.Error(moduleName, "Invalid message:", aurora.Cyan(printHex(message)))
		return
	}

	destSessionID, packetCount, destAddr := processClientMessage(moduleName, sender, receiver, message, isNatnegPacket, matchData)

	payload := buildClientMessagePayload(destSessionID, packetCount, message)

	receiver.messageMutex.Lock()
	defer receiver.messageMutex.Unlock()

	if receiver.login == nil {
		return
	}

	s := sleep.Sleeper{}
	defer s.Done()

	receiver.messageAckWaker.Clear()
	s.AddWaker(receiver.messageAckWaker)

	timeWaker := sleep.Waker{}
	s.AddWaker(&timeWaker)

	timer := time.AfterFunc(1*time.Second, func() {
		timeWaker.Assert()
	})
	defer timer.Stop()

	timeOutCount := 0
	for {
		timer.Reset(1 * time.Second)

		_, err := masterConn.WriteTo(payload, &destAddr)
		if err != nil {
			logging.Error(moduleName, "Error sending message:", err.Error())
		}

		// Wait for an ack or timeout
		switch s.Fetch(true) {
		case &timeWaker:
			timeOutCount++

			// Enforce a 10 second timeout
			if timeOutCount <= 10 {
				break
			}

			logging.Error(moduleName, "Timed out waiting for ack")
			// Kick the player
			if login := receiver.login; login != nil {
				gpErrorCallback(login.ProfileID, "network_error")
				receiver.login = nil
			}
			return

		default:
			return
		}
	}
}

func processClientMessage(moduleName string, sender, receiver *Session, message []byte, isNatnegPacket bool, matchData common.MatchCommandData) (destSessionID uint32, packetCount uint32, destAddr net.UDPAddr) {
	mutex.Lock()

	destPid, ok := receiver.Data["dwc_pid"]
	if !ok || destPid == "" {
		destPid = "<UNKNOWN>"
	}

	destSessionID = receiver.SessionID
	packetCount = receiver.PacketCount + 1
	receiver.PacketCount = packetCount
	destAddr = receiver.Addr

	if isNatnegPacket {
		mutex.Unlock()
		cookie := binary.BigEndian.Uint32(message[0x6:0xA])
		logging.Notice(moduleName, "Send NN cookie", aurora.Cyan(strconv.FormatUint(uint64(cookie), 16)), "to", aurora.BrightCyan(destPid))
		return
	}
	defer mutex.Unlock()

	cmd := message[8]
	common.LogMatchCommand(moduleName, destPid, cmd, matchData)

	switch cmd {
	case common.MatchReservation:
		resvError := checkReservationAllowed(moduleName, sender, receiver, matchData.Reservation.MatchType)
		if resvError != "ok" {
			if resvError == "restricted" || resvError == "restricted_join" {
				logging.Error(moduleName, "RESERVATION: Restricted player attempted to join a public match")

				if sender.login != nil && sender.login.Restricted {
					profileId := sender.login.ProfileID

					mutex.Unlock()
					gpErrorCallback(profileId, resvError)
					mutex.Lock()
				}
				if receiver.login != nil && receiver.login.Restricted {
					profileId := receiver.login.ProfileID

					mutex.Unlock()
					gpErrorCallback(profileId, resvError)
					mutex.Lock()
				}
			}
			return
		}

		sender.Reservation = matchData
		sender.ReservationID = receiver.SearchID

	case common.MatchResvOK, common.MatchResvDeny, common.MatchResvWait:
		if receiver.ReservationID != sender.SearchID || receiver.Reservation.Reservation == nil {
			logging.Warn(moduleName, "Destination has no reservation with the sender")
			if receiver.groupPointer == nil || receiver.groupPointer != sender.groupPointer {
				return
			}
			// Allow the message through anyway to avoid a room deadlock
		}

		if receiver.Reservation.Version != matchData.Version {
			logging.Error(moduleName, "Reservation version mismatch")
			return
		}

		if cmd == common.MatchResvOK {
			if !processResvOK(moduleName, matchData.Version, *receiver.Reservation.Reservation, *matchData.ResvOK, sender, receiver) {
				return
			}
		} else if receiver.ReservationID == sender.SearchID {
			receiver.ReservationID = 0
		}

	case common.MatchTellAddr:
		processTellAddr(moduleName, sender, receiver)
	}

	return
}

func buildClientMessagePayload(sessionID, packetCount uint32, body []byte) []byte {
	payload := make([]byte, 11+len(body))
	var hdr [7]byte
	writeResponseHeader(&hdr, ClientMessageRequest, sessionID)
	copy(payload[0:7], hdr[:])
	binary.BigEndian.PutUint32(payload[7:11], packetCount)
	copy(payload[11:], body)
	return payload
}

func sendClientExploit(moduleName string, sessionCopy Session) {
	gameCode := sessionCopy.login.GameCode
	if len(gameCode) != 4 || !common.IsUppercaseAlphanumeric(gameCode) {
		logging.Error(moduleName, "Invalid game code:", aurora.Cyan(gameCode))
		return
	}

	var exploit []byte
	if cached, ok := exploitCache.Load(gameCode); ok {
		exploit = cached.([]byte)
	} else {
		var err error
		exploit, err = os.ReadFile("payload/sbcm/" + "payload." + gameCode + ".bin")
		if err != nil {
			logging.Error(moduleName, "Error reading exploit file", aurora.Cyan(gameCode), "-", err.Error())
			return
		}
		exploitCache.Store(gameCode, exploit)
	}

	lookupAddr := makeLookupAddrUDP(&sessionCopy.Addr)
	mutex.Lock()
	session, sessionExists := sessions[lookupAddr]
	if !sessionExists {
		mutex.Unlock()
		logging.Error(moduleName, "Session not found")
		return
	}

	packetCount := session.PacketCount + 1
	session.PacketCount = packetCount
	mutex.Unlock()

	// Now send the exploit
	payload := buildClientMessagePayload(sessionCopy.SessionID, packetCount, exploit[0xB:])

	go func() {
		for i := 0; i < 10; i++ {
			_, err := masterConn.WriteTo(payload, &sessionCopy.Addr)
			if err != nil {
				logging.Error(moduleName, "Error sending message:", err.Error())
			}

			// Resend the message if no ack after 2 seconds
			time.Sleep(2 * time.Second)

			mutex.RLock()
			session, sessionExists := sessions[lookupAddr]
			if !sessionExists || session.ExploitReceived || session.login == nil || !session.login.NeedsExploit {
				mutex.RUnlock()
				return
			}

			mutex.RUnlock()
			logging.Notice(moduleName, "Resending SBCM exploit to DNS patcher client")
		}

		logging.Error(moduleName, "Failed to send SBCM exploit after 10 attempts")
	}()
}
