package qr2

import (
	"encoding/binary"
	"net"
	"sync"
	"sync/atomic"
	"time"
	"wwfc/common"
	"wwfc/database"
	"wwfc/logging"

	"github.com/logrusorgru/aurora/v3"
)

const (
	QueryRequest            = 0x00
	ChallengeRequest        = 0x01
	EchoRequest             = 0x02
	HeartbeatRequest        = 0x03
	AddErrorRequest         = 0x04
	EchoResponseRequest     = 0x05
	ClientMessageRequest    = 0x06
	ClientMessageAckRequest = 0x07
	KeepAliveRequest        = 0x08
	AvailableRequest        = 0x09
	ClientRegisteredReply   = 0x0A

	// Added by WiiLink
	ClientExploitReply = 0x10
)

var (
	masterConn net.PacketConn
	qr2DB      database.Connection
	inShutdown atomic.Bool
	stopSweep  chan struct{}
	waitGroup  = sync.WaitGroup{}
	udpBufPool = sync.Pool{
		New: func() any {
			var b [1024]byte
			return &b
		},
	}
)

func StartServer(reload bool) {
	// Get config
	config := common.GetConfig()

	address := *config.GameSpyAddress + ":27900"
	conn, err := net.ListenPacket("udp", address)
	if err != nil {
		panic(err)
	}

	// Connect to database for event logging
	if config.EventReporting.LogToDatabase {
		qr2DB = database.Start(config)
		qr2DB.RegisterEvents(config, []string{
			"group_created",
			"group_deleted",
			"group_joined",
			"group_left",
			"group_host_changed",
			"natneg_succeeded",
			"natneg_failed",
		})
	}

	masterConn = conn
	inShutdown.Store(false)
	stopSweep = make(chan struct{})

	waitGroup.Add(1)
	go sweepUnreachableLoop(stopSweep)

	if reload {
		err := loadSessions()
		if err != nil {
			panic(err)
		}

		logging.Notice("QR2", "Loaded", aurora.Cyan(len(sessions)), "sessions")

		err = loadLogins()
		if err != nil {
			panic(err)
		}

		logging.Notice("QR2", "Loaded", aurora.Cyan(len(logins)), "logins")

		err = loadGroups()
		if err != nil {
			panic(err)
		}

		logging.Notice("QR2", "Loaded", aurora.Cyan(len(groups)), "groups")
	}

	waitGroup.Add(1)

	go func() {
		defer waitGroup.Done()

		// Close the listener when the application closes.
		defer func() {
			_ = conn.Close()
		}()
		logging.Notice("QR2", "Listening on", aurora.BrightCyan(address))

		var buf [1024]byte
		for {
			if inShutdown.Load() {
				return
			}

			n, addr, err := conn.ReadFrom(buf[:])
			if err != nil || n < 5 {
				continue
			}

			udpAddr := *addr.(*net.UDPAddr)
			packetType := buf[0]

			// Fast-path O(1) in-memory packets inline: zero goroutine spawn, zero buffer alloc.
			switch packetType {
			case KeepAliveRequest, AvailableRequest, ClientMessageAckRequest, ClientExploitReply, ChallengeRequest,
				QueryRequest, EchoRequest, AddErrorRequest, EchoResponseRequest, ClientMessageRequest, ClientRegisteredReply:
				waitGroup.Add(1)
				handleConnection(conn, udpAddr, buf[:n], n)
			default:
				p := udpBufPool.Get().(*[1024]byte)
				copy(p[:n], buf[:n])
				waitGroup.Add(1)
				go func(p *[1024]byte, n int, udpAddr net.UDPAddr) {
					defer udpBufPool.Put(p)
					handleConnection(conn, udpAddr, p[:n], n)
				}(p, n, udpAddr)
			}
		}
	}()
}

func Shutdown() {
	inShutdown.Store(true)
	if stopSweep != nil {
		close(stopSweep)
	}
	common.ShouldNotError(masterConn.Close())
	waitGroup.Wait()
	qr2DB.Close()

	mutex.Lock()
	defer mutex.Unlock()

	err := saveSessions()
	if err != nil {
		logging.Error("QR2", "Failed to save sessions:", err)
	}

	logging.Notice("QR2", "Saved", aurora.Cyan(len(sessions)), "sessions")

	err = saveLogins()
	if err != nil {
		logging.Error("QR2", "Failed to save logins:", err)
	}

	logging.Notice("QR2", "Saved", aurora.Cyan(len(logins)), "logins")

	err = saveGroups()
	if err != nil {
		logging.Error("QR2", "Failed to save groups:", err)
	}

	logging.Notice("QR2", "Saved", aurora.Cyan(len(groups)), "groups")
}

func handleConnection(conn net.PacketConn, addr net.UDPAddr, buffer []byte, n int) {
	defer waitGroup.Done()

	packetType := buffer[0]
	var moduleName string
	getModule := func() string {
		if moduleName == "" {
			moduleName = "QR2:" + addr.String()
		}
		return moduleName
	}

	var session *Session
	if packetType != HeartbeatRequest && packetType != AvailableRequest {
		lookup := makeLookupAddrUDP(&addr)
		mutex.Lock()

		var ok bool
		session, ok = sessions[lookup]
		if !ok {
			mutex.Unlock()
			logging.Error(getModule(), "Cannot find session for this IP address")
			return
		}

		session.SessionID = binary.BigEndian.Uint32(buffer[1:5])

		mutex.Unlock()
	}

	switch packetType {
	case QueryRequest:
		logging.Info(getModule(), "Command:", aurora.Yellow("QUERY"))

	case ChallengeRequest:
		logging.Info(getModule(), "Command:", aurora.Yellow("CHALLENGE"))

		mutex.Lock()
		if session.Challenge != "" {
			// TODO: Verify the challenge
			session.Authenticated = true
			session.ensurePub().auth.Store(true)
			sid := session.SessionID
			mutex.Unlock()

			var resp [7]byte
			writeResponseHeader(&resp, ClientRegisteredReply, sid)
			_, _ = conn.WriteTo(resp[:], &addr)
		} else {
			mutex.Unlock()
		}

	case EchoRequest:
		logging.Info(getModule(), "Command:", aurora.Yellow("ECHO"))

	case HeartbeatRequest:
		// logging.Info(getModule(), "Command:", aurora.Yellow("HEARTBEAT"))
		heartbeat(getModule(), conn, addr, buffer)

	case AddErrorRequest:
		logging.Info(getModule(), "Command:", aurora.Yellow("ADDERROR"))

	case EchoResponseRequest:
		logging.Info(getModule(), "Command:", aurora.Yellow("ECHO_RESPONSE"))

	case ClientMessageRequest:
		logging.Info(getModule(), "Command:", aurora.Yellow("CLIENT_MESSAGE"))
		return

	case ClientMessageAckRequest:
		// logging.Info(getModule(), "Command:", aurora.Yellow("CLIENT_MESSAGE_ACK"))

		// In case ClientExploitReply is lost, this can be checked as well
		// This would be sent either after the payload is downloaded, or the client is already patched
		session.ExploitReceived = true
		if login := session.login; login != nil {
			login.NeedsExploit = false
		}

		session.messageAckWaker.Assert()
		return

	case KeepAliveRequest:
		// logging.Info(getModule(), "Command:", aurora.Yellow("KEEPALIVE"))
		var resp [7]byte
		writeResponseHeader(&resp, KeepAliveRequest, 0)
		_, _ = conn.WriteTo(resp[:], &addr)

		now := time.Now().UTC().Unix()
		session.LastKeepAlive = now
		if p := session.pub; p != nil {
			p.keepAlive.Store(now)
		}
		return

	case AvailableRequest:
		// Expect a null terminated string
		if n-1 < 5 || buffer[n-1] != 0 {
			return
		}

		// Only respond if the game name provided in the packet is valid
		gameName := string(buffer[5 : n-1])
		gameInfo := common.GetGameInfoByName(gameName)

		if gameInfo == nil {
			return
		}

		logging.Info("QR2", "Command:", aurora.Yellow("AVAILABLE"))
		var resp [7]byte
		writeResponseHeader(&resp, AvailableRequest, 0)
		_, _ = conn.WriteTo(resp[:], &addr)
		return

	case ClientRegisteredReply:
		logging.Info(getModule(), "Command:", aurora.Yellow("CLIENT_REGISTERED"))

	case ClientExploitReply:
		logging.Info(getModule(), "Command:", aurora.Yellow("CLIENT_EXPLOIT_ACK"))

		session.ExploitReceived = true
		if login := session.login; login != nil {
			login.NeedsExploit = false
		}

	default:
		logging.Error(getModule(), "Unknown command:", aurora.Yellow(buffer[0]))
		return
	}
}

func writeResponseHeader(dst *[7]byte, command byte, sessionId uint32) {
	dst[0] = 0xfe
	dst[1] = 0xfd
	dst[2] = command
	binary.BigEndian.PutUint32(dst[3:7], sessionId)
}
