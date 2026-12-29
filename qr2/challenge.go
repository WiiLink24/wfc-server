package qr2

import (
	"net"
	"time"
	"wwfc/common"
	"wwfc/logging"

	"github.com/logrusorgru/aurora/v3"
)

const hexUpper = "0123456789ABCDEF"

func sendChallenge(conn net.PacketConn, addr net.UDPAddr, session Session, lookupAddr uint64) {
	challenge := session.Challenge
	if challenge == "" {
		// Generate challenge
		ip4 := addr.IP.To4()
		var hexBuf [12]byte
		for i := 0; i < 4; i++ {
			hexBuf[i*2] = hexUpper[ip4[i]>>4]
			hexBuf[i*2+1] = hexUpper[ip4[i]&0xf]
		}
		port := uint16(addr.Port)
		hexBuf[8] = hexUpper[(port>>12)&0xf]
		hexBuf[9] = hexUpper[(port>>8)&0xf]
		hexBuf[10] = hexUpper[(port>>4)&0xf]
		hexBuf[11] = hexUpper[port&0xf]

		challenge = common.RandomString(6) + "00" + string(hexBuf[:])
		mutex.Lock()
		if sessionPtr := sessions[lookupAddr]; sessionPtr != nil {
			sessionPtr.Challenge = challenge
		} else {
			mutex.Unlock()
			return
		}
		mutex.Unlock()
	}

	response := make([]byte, 0, 7+len(challenge)+1)
	var hdr [7]byte
	writeResponseHeader(&hdr, ChallengeRequest, session.SessionID)
	response = append(response, hdr[:]...)
	response = append(response, challenge...)
	response = append(response, 0)

	go func() {
		for i := 0; i < 5; i++ {
			_, err := conn.WriteTo(response, &addr)

			time.Sleep(1 * time.Second)

			if err != nil {
				continue
			}

			mutex.RLock()
			session, ok := sessions[lookupAddr]
			if !ok || session.Authenticated || session.LastKeepAlive < time.Now().UTC().Unix()-60 {
				mutex.RUnlock()
				return
			}
			addr = session.Addr
			mutex.RUnlock()
		}
		logging.Info("QR2", "Failed to send challenge to", aurora.Cyan(addr.String()))
		mutex.Lock()
		defer mutex.Unlock()
		removeSession(lookupAddr)
	}()
}
