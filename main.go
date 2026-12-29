package main

import (
	"io"
	"net"
	"net/rpc"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"wwfc/api"
	"wwfc/common"
	"wwfc/database"
	"wwfc/gamestats"
	"wwfc/gpcm"
	"wwfc/gpsp"
	"wwfc/logging"
	"wwfc/nas"
	"wwfc/natneg"
	"wwfc/qr2"
	"wwfc/race"
	"wwfc/sake"
	"wwfc/serverbrowser"

	"github.com/logrusorgru/aurora/v3"
)

var (
	config common.Config
)

func main() {
	config = common.GetConfig()
	logging.SetLevel(*config.LogLevel)

	args := os.Args[1:]

	// Separate frontend and backend into two separate processes.
	// This is to allow restarting the backend without closing all connections.
	noSignal := false
	noReload := false

	if len(args) > 1 {
		for _, arg := range args[1:] {
			switch arg {
			case "--nosignal":
				noSignal = true
			case "--noreload":
				noReload = true
			}
		}
	}

	// Start the backend instead of the frontend if the first argument is "backend"
	if len(args) > 0 && args[0] == "backend" {
		backendMain(noSignal, noReload)
	} else {
		frontendMain(noSignal, len(args) > 0 && args[0] == "frontend")
	}
}

type RPCPacket struct {
	Server  string
	Index   uint64
	Address string
	Data    []byte
}

func connectAndLogEvent(eventType string) {
	var db database.Connection
	defer db.Close()
	defer logging.EventSynced(eventType, map[string]any{})
	db = database.Start(config)
	db.RegisterEvents(config, []string{eventType})
}

// backendMain starts all the servers and creates an RPC server to communicate with the frontend
func backendMain(noSignal, noReload bool) {
	config.RegisterWebhooks()

	err := os.Mkdir("state", 0755)
	if err != nil && !os.IsExist(err) {
		panic(err)
	}

	sigExit := make(chan os.Signal, 1)
	signal.Notify(sigExit, syscall.SIGINT, syscall.SIGTERM)

	if err := logging.SetOutput(config.LogOutput); err != nil {
		logging.Error("BACKEND", err)
	}

	common.ShouldNotError(rpc.Register(&RPCPacket{}))

	address := config.BackendAddress

	l, err := net.Listen("tcp", address)
	if err != nil {
		logging.Error("BACKEND", "Failed to listen on", aurora.BrightCyan(address))
		panic(err)
	}

	common.ConnectFrontend()

	uuid := ""
	if !noReload {
		uuid = loadUuidFile()
	}

	reload, err := common.VerifyState(uuid)
	common.ShouldNotError(err)

	wg := &sync.WaitGroup{}
	actions := []func(bool){nas.StartServer, gpcm.StartServer, qr2.StartServer, gpsp.StartServer, serverbrowser.StartServer, race.StartServer, sake.StartServer, natneg.StartServer, api.StartServer, gamestats.StartServer}
	wg.Add(len(actions))
	for _, action := range actions {
		go func(ac func(bool)) {
			defer wg.Done()
			ac(reload)
		}(action)
	}

	// Wait for all servers to start
	wg.Wait()

	// Log via event that the backend has started
	go connectAndLogEvent("backend_started")

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				logging.Error("BACKEND", "Failed to accept connection on", aurora.BrightCyan(address), ":", err)
				continue
			}

			go rpc.ServeConn(conn)
		}
	}()

	logging.Notice("BACKEND", "Listening on", aurora.BrightCyan(address))

	// Start fast binary IPC receive loop if connected.
	if stream := common.GetIPCFrontend(); stream != nil {
		startBackendIPCWorker(stream)
	}

	common.ShouldNotError(common.Ready())

	// Wait for a signal to shutdown
	<-sigExit

	if noSignal {
		select {}
	}

	stateUuid, err := common.Shutdown()
	common.ShouldNotError(err)

	common.ShouldNotError((&RPCPacket{}).Shutdown(stateUuid, &struct{}{}))
}

func loadUuidFile() string {
	stateFile, err := os.Open("state/uuid.txt")
	if err != nil {
		return ""
	}

	defer func() {
		common.ShouldNotError(stateFile.Close())
	}()

	uuid, err := io.ReadAll(stateFile)
	if err != nil {
		logging.Error("BACKEND", "Failed to read state file:", err)
		return ""
	}

	return string(uuid)
}

// RPCPacket.NewConnection is called by the frontend to notify the backend of a new connection
func (r *RPCPacket) NewConnection(args RPCPacket, _ *struct{}) error {
	switch args.Server {
	case "serverbrowser":
		serverbrowser.NewConnection(args.Index, args.Address)
	case "gpcm":
		gpcm.NewConnection(args.Index, args.Address)
	case "gpsp":
		gpsp.NewConnection(args.Index, args.Address)
	case "gamestats":
		gamestats.NewConnection(args.Index, args.Address)
	}

	return nil
}

// RPCPacket.HandlePacket is called by the frontend to forward a packet to the backend
func (r *RPCPacket) HandlePacket(args RPCPacket, _ *struct{}) error {
	switch args.Server {
	case "serverbrowser":
		serverbrowser.HandlePacket(args.Index, args.Data, args.Address)
	case "gpcm":
		gpcm.HandlePacket(args.Index, args.Data)
	case "gpsp":
		gpsp.HandlePacket(args.Index, args.Data)
	case "gamestats":
		gamestats.HandlePacket(args.Index, args.Data)
	}

	return nil
}

// RPCPacket.closeConnection is called by the frontend to notify the backend of a closed connection
func (r *RPCPacket) CloseConnection(args RPCPacket, _ *struct{}) error {
	switch args.Server {
	case "serverbrowser":
		serverbrowser.CloseConnection(args.Index)
	case "gpcm":
		gpcm.CloseConnection(args.Index)
	case "gpsp":
		gpsp.CloseConnection(args.Index)
	case "gamestats":
		gamestats.CloseConnection(args.Index)
	}

	return nil
}

// RPCPacket.Shutdown is called by the frontend to shutdown the backend
func (r *RPCPacket) Shutdown(stateUuid string, _ *struct{}) error {
	if stateUuid == "" {
		os.Exit(0)
		return nil
	}

	wg := &sync.WaitGroup{}
	actions := []func(){nas.Shutdown, gpcm.Shutdown, qr2.Shutdown, gpsp.Shutdown, serverbrowser.Shutdown, race.Shutdown, sake.Shutdown, natneg.Shutdown, api.Shutdown, gamestats.Shutdown}
	wg.Add(len(actions))
	for _, action := range actions {
		go func(ac func()) {
			defer wg.Done()
			ac()
		}(action)
	}

	wg.Wait()

	stateFile, err := os.OpenFile("state/uuid.txt", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		panic(err)
	}

	_, err = stateFile.WriteString(stateUuid)
	if err != nil {
		panic(err)
	}

	err = stateFile.Close()
	if err != nil {
		panic(err)
	}

	connectAndLogEvent("backend_stopped")

	os.Exit(0)
	return nil
}

// startBackendIPCWorker reads binary frames from the frontend stream and dispatches
// them to a fixed pool of workers sharded by connection index to preserve per-connection
// ordering without spawning a goroutine per packet.
func startBackendIPCWorker(stream *common.IPCStream) {
	numWorkers := max(runtime.GOMAXPROCS(0), 4)
	chans := make([]chan common.IPCFrame, numWorkers)
	for i := range chans {
		ch := make(chan common.IPCFrame, 256)
		chans[i] = ch
		go func(c <-chan common.IPCFrame) {
			for frame := range c {
				dispatchBackendFrame(frame)
			}
		}(ch)
	}

	go func() {
		defer func() {
			for _, ch := range chans {
				close(ch)
			}
		}()
		for {
			frame, err := stream.ReadFrame()
			if err != nil {
				return
			}
			chans[frame.Index%uint64(numWorkers)] <- frame
		}
	}()
}

func dispatchBackendFrame(frame common.IPCFrame) {
	switch frame.Type {
	case common.IPCNewConn:
		switch frame.ServerID {
		case common.ServerIDServerBrowser:
			serverbrowser.NewConnection(frame.Index, frame.Address)
		case common.ServerIDGPCM:
			gpcm.NewConnection(frame.Index, frame.Address)
		case common.ServerIDGPSP:
			gpsp.NewConnection(frame.Index, frame.Address)
		case common.ServerIDGameStats:
			gamestats.NewConnection(frame.Index, frame.Address)
		}
	case common.IPCPacket:
		switch frame.ServerID {
		case common.ServerIDServerBrowser:
			serverbrowser.HandlePacket(frame.Index, frame.Data, frame.Address)
		case common.ServerIDGPCM:
			gpcm.HandlePacket(frame.Index, frame.Data)
		case common.ServerIDGPSP:
			gpsp.HandlePacket(frame.Index, frame.Data)
		case common.ServerIDGameStats:
			gamestats.HandlePacket(frame.Index, frame.Data)
		}
	case common.IPCCloseConn:
		switch frame.ServerID {
		case common.ServerIDServerBrowser:
			serverbrowser.CloseConnection(frame.Index)
		case common.ServerIDGPCM:
			gpcm.CloseConnection(frame.Index)
		case common.ServerIDGPSP:
			gpsp.CloseConnection(frame.Index)
		case common.ServerIDGameStats:
			gamestats.CloseConnection(frame.Index)
		}
	}
}

type serverInfo struct {
	rpcName  string
	serverID byte
	protocol string
	port     int
}

type connShard struct {
	mu    sync.RWMutex
	conns map[uint64]net.Conn
}

type RPCFrontendPacket struct {
	Server string
	Index  uint64
	Data   []byte
}

var (
	rpcClient *rpc.Client

	// This mutex could be locked for a very long time, don't use deadlock detection
	rpcMutex   sync.Mutex
	rpcWaiting atomic.Bool

	rpcBusyCount sync.WaitGroup
	backendReady = make(chan struct{})
	frontendUuid string

	connShards [5]connShard

	ipcDataAddr string
	ipcStream   atomic.Pointer[common.IPCStream]

	frontendReadBufPool = sync.Pool{
		New: func() any {
			buf := make([]byte, 4096)
			return &buf
		},
	}

	integrated = false
)

func getConnShard(serverID byte) *connShard {
	if serverID == 0 || int(serverID) >= len(connShards) {
		return nil
	}
	return &connShards[serverID]
}

func lookupConn(shard *connShard, index uint64) net.Conn {
	shard.mu.RLock()
	conn := shard.conns[index]
	shard.mu.RUnlock()
	return conn
}

func forwardIPC(streamFn func(*common.IPCStream) error, method string, pkt RPCPacket) error {
	rpcMutex.Lock()
	rpcBusyCount.Add(1)
	stream := ipcStream.Load()
	rpcMutex.Unlock()
	defer rpcBusyCount.Done()
	if stream != nil {
		return streamFn(stream)
	}
	return rpcClient.Call(method, pkt, nil)
}

func getConnShardByName(name string) *connShard {
	id, err := common.ServerNameToID(name)
	if err != nil {
		return nil
	}
	return &connShards[id]
}

// frontendMain starts the backend process and communicates with it using RPC
func frontendMain(noSignal, noBackend bool) {
	rpcWaiting.Store(false)

	integrated = !noBackend

	sigExit := make(chan os.Signal, 1)
	signal.Notify(sigExit, syscall.SIGINT, syscall.SIGTERM)

	// Don't allow the frontend to output to a file (there's no reason to)
	logOutput := config.LogOutput
	if logOutput == "StdOutAndFile" {
		logOutput = "StdOut"
	}

	if err := logging.SetOutput(logOutput); err != nil {
		logging.Error("FRONTEND", err)
	}

	rpcMutex.Lock()

	startFrontendServer()

	if !noBackend {
		go startBackendProcess(false, true)
	} else {
		go waitForBackend()
	}

	servers := []serverInfo{
		{rpcName: "serverbrowser", serverID: common.ServerIDServerBrowser, protocol: "tcp", port: 28910},
		{rpcName: "gpcm", serverID: common.ServerIDGPCM, protocol: "tcp", port: 29900},
		{rpcName: "gpsp", serverID: common.ServerIDGPSP, protocol: "tcp", port: 29901},
		{rpcName: "gamestats", serverID: common.ServerIDGameStats, protocol: "tcp", port: 29920},
	}

	for _, server := range servers {
		connShards[server.serverID].conns = map[uint64]net.Conn{}
		go frontendListen(server)
	}

	// Wait for a signal to shutdown
	<-sigExit

	if noSignal {
		select {}
	}

	// If we're waiting for the backend to connect, then don't try to lock the
	// mutex because it's never going to unlock
	if rpcWaiting.Load() {
		logging.Notice("FRONTEND", "Backend rpcClient is not connected")
		return
	}

	rpcMutex.Lock()
	if rpcClient == nil {
		logging.Notice("FRONTEND", "Backend rpcClient is not connected")
		rpcMutex.Unlock()
		return
	}
	rpcMutex.Unlock()

	logging.Notice("FRONTEND", "Sending RPCPacket.Shutdown")
	if err := rpcClient.Call("RPCPacket.Shutdown", "", nil); err != nil {
		logging.Error("FRONTEND", "Error during backend shutdown:", err.Error())
	}
	_ = rpcClient.Close()
}

// startFrontendServer starts the frontend RPC server.
func startFrontendServer() {
	common.ShouldNotError(rpc.Register(&RPCFrontendPacket{}))
	address := config.FrontendAddress

	l, err := net.Listen("tcp", address)
	if err != nil {
		logging.Error("FRONTEND", "Failed to listen on", aurora.BrightCyan(address))
		panic(err)
	}

	logging.Notice("FRONTEND", "Listening on", aurora.BrightCyan(address))

	// Start dedicated fast binary IPC listener on an ephemeral port on the same host.
	host, _, splitErr := net.SplitHostPort(address)
	if splitErr != nil {
		host = "127.0.0.1"
	}
	dl, derr := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if derr != nil {
		logging.Error("FRONTEND", "Failed to start binary IPC listener:", derr)
	} else {
		ipcDataAddr = dl.Addr().String()
		go func() {
			for {
				conn, err := dl.Accept()
				if err != nil {
					continue
				}
				stream := common.NewIPCStream(conn)
				if old := ipcStream.Swap(stream); old != nil {
					_ = old.Close()
				}
				go serveFrontendIPC(stream)
			}
		}()
	}

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				logging.Error("FRONTEND", "Failed to accept connection on", aurora.BrightCyan(address))
				continue
			}

			go rpc.ServeConn(conn)
		}
	}()
}

// GetDataAddress returns the TCP address for the fast binary IPC stream.
func (r *RPCFrontendPacket) GetDataAddress(_ struct{}, addr *string) error {
	*addr = ipcDataAddr
	return nil
}

func serveFrontendIPC(stream *common.IPCStream) {
	for {
		frame, err := stream.ReadFrame()
		if err != nil {
			ipcStream.CompareAndSwap(stream, nil)
			_ = stream.Close()
			return
		}

		shard := getConnShard(frame.ServerID)
		if shard == nil {
			continue
		}

		switch frame.Type {
		case common.IPCSendPacket:
			if conn := lookupConn(shard, frame.Index); conn != nil {
				_, _ = conn.Write(frame.Data)
			}
		case common.IPCBackendCloseConn:
			if conn := lookupConn(shard, frame.Index); conn != nil {
				_ = conn.Close()
			}
		}
	}
}

// startBackendProcess starts the backend process and (optionally) waits for the RPC server to start.
// If wait is true, expects the RPC mutex to be locked.
func startBackendProcess(reload bool, wait bool) {
	exe, err := os.Executable()
	if err != nil {
		logging.Error("FRONTEND", "Failed to get executable path")
		panic(err)
	}

	logging.Info("FRONTEND", "Running from", aurora.BrightCyan(exe))

	var cmd *exec.Cmd
	if reload {
		cmd = exec.Command(exe, "backend", "--nosignal")
	} else {
		cmd = exec.Command(exe, "backend", "--noreload", "--nosignal")
	}

	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err = cmd.Start()
	if err != nil {
		logging.Error("FRONTEND", "Failed to start backend process")
		panic(err)
	}

	if wait {
		waitForBackend()
	}
}

// waitForBackend waits for the backend to start.
// Expects the RPC mutex to be locked.
func waitForBackend() {
	rpcWaiting.Store(true)
	<-backendReady
	backendReady = make(chan struct{})

	for {
		client, err := rpc.Dial("tcp", config.FrontendBackendAddress)
		if err == nil {
			rpcClient = client
			rpcMutex.Unlock()

			rpcWaiting.Store(false)
			logging.Notice("FRONTEND", "Connected to backend")

			return
		}

		<-time.After(50 * time.Millisecond)
	}
}

// frontendListen listens on the specified port and forwards each packet to the backend
func frontendListen(server serverInfo) {
	address := *config.GameSpyAddress + ":" + strconv.Itoa(server.port)
	l, err := net.Listen(server.protocol, address)
	if err != nil {
		logging.Error("FRONTEND", "Failed to listen on", aurora.BrightCyan(address))
		return
	}

	logging.Notice("FRONTEND", "Listening on", aurora.BrightCyan(address), "for", aurora.BrightCyan(server.rpcName))

	// Increment by 1 for each connection, never decrement. Unlikely to overflow but it doesn't matter if it does.
	count := uint64(0)

	for {
		conn, err := l.Accept()
		if err != nil {
			logging.Error("FRONTEND", "Failed to accept connection on", aurora.BrightCyan(address))
			continue
		}

		if server.protocol == "tcp" {
			err := conn.(*net.TCPConn).SetKeepAlive(true)
			if err != nil {
				logging.Warn("FRONTEND", "Unable to set keepalive", err.Error())
			}
		}

		count++

		go handleConnection(server, conn, count)
	}
}

// handleConnection forwards packets between the frontend and backend
func handleConnection(server serverInfo, conn net.Conn, index uint64) {
	defer func() {
		_ = conn.Close()
	}()

	remoteAddr := conn.RemoteAddr().String()
	shard := getConnShard(server.serverID)

	shard.mu.Lock()
	shard.conns[index] = conn
	shard.mu.Unlock()

	err := forwardIPC(
		func(s *common.IPCStream) error { return s.WriteNewConn(server.serverID, index, remoteAddr) },
		"RPCPacket.NewConnection",
		RPCPacket{Server: server.rpcName, Index: index, Address: remoteAddr, Data: []byte{}},
	)

	if err != nil {
		logging.Error("FRONTEND", "Failed to forward new connection to backend:", err)

		shard.mu.Lock()
		delete(shard.conns, index)
		shard.mu.Unlock()
		return
	}

	bufPtr := frontendReadBufPool.Get().(*[]byte)
	buffer := *bufPtr
	defer frontendReadBufPool.Put(bufPtr)

	for {
		n, err := conn.Read(buffer)
		if err != nil {
			break
		}

		if n == 0 {
			continue
		}

		err = forwardIPC(
			func(s *common.IPCStream) error { return s.WritePacket(server.serverID, index, remoteAddr, buffer[:n]) },
			"RPCPacket.HandlePacket",
			RPCPacket{Server: server.rpcName, Index: index, Address: remoteAddr, Data: buffer[:n]},
		)

		if err != nil {
			logging.Error("FRONTEND", "Failed to forward packet to backend:", err)
			if err == rpc.ErrShutdown {
				os.Exit(1)
			}
			break
		}
	}

	shard.mu.Lock()
	if shard.conns[index] != conn {
		shard.mu.Unlock()
		return
	}
	delete(shard.conns, index)
	shard.mu.Unlock()

	err = forwardIPC(
		func(s *common.IPCStream) error { return s.WriteCloseConn(server.serverID, index) },
		"RPCPacket.CloseConnection",
		RPCPacket{Server: server.rpcName, Index: index, Address: remoteAddr, Data: []byte{}},
	)

	if err != nil {
		logging.Error("FRONTEND", "Failed to forward close connection to backend:", err)
		if err == rpc.ErrShutdown {
			os.Exit(1)
		}
	}
}

// RPCFrontendPacket.SendPacket is called by the backend to send a packet to a connection
func (r *RPCFrontendPacket) SendPacket(args RPCFrontendPacket, _ *struct{}) error {
	shard := getConnShardByName(args.Server)
	if shard == nil {
		return common.ErrFrontendBadIndex
	}
	conn := lookupConn(shard, args.Index)
	if conn == nil {
		return common.ErrFrontendBadIndex
	}
	_, err := conn.Write(args.Data)
	return err
}

// RPCFrontendPacket.CloseConnection is called by the backend to close a connection
func (r *RPCFrontendPacket) CloseConnection(args RPCFrontendPacket, _ *struct{}) error {
	shard := getConnShardByName(args.Server)
	if shard == nil {
		return common.ErrFrontendBadIndex
	}
	conn := lookupConn(shard, args.Index)
	if conn == nil {
		return common.ErrFrontendBadIndex
	}
	return conn.Close()
}

// RPCFrontendPacket.ReloadBackend is called by an external program to reload the backend
func (r *RPCFrontendPacket) ReloadBackend(_ struct{}, _ *struct{}) error {
	var stateUid string
	common.ShouldNotError(r.ShutdownBackend(struct{}{}, &stateUid))

	err := rpcClient.Call("RPCPacket.Shutdown", stateUid, nil)
	if err != nil && !strings.Contains(err.Error(), "An existing connection was forcibly closed by the remote host.") {
		logging.Error("FRONTEND", "Failed to reload backend:", err)
	}

	err = rpcClient.Close()
	if err != nil {
		logging.Error("FRONTEND", "Failed to close RPC client:", err)
	}

	// Unlocks the mutex locked by ShutdownBackend
	startBackendProcess(true, true)

	return nil
}

// RPCFrontendPacket.ShutdownBackend is called by the backend to prepare for shutdown
func (r *RPCFrontendPacket) ShutdownBackend(_ struct{}, uuid *string) error {
	logging.Notice("FRONTEND", "Shutting down backend")

	// Lock indefinitely
	rpcMutex.Lock()

	rpcBusyCount.Wait()

	if !integrated {
		go waitForBackend()

		frontendUuid = common.RandomString(32)
		*uuid = frontendUuid
	} else {
		*uuid = ""
	}

	return nil
}

// RPCFrontendPacket.VerifyState is called by the backend to verify the state UUID
func (r *RPCFrontendPacket) VerifyState(uuid string, reload *bool) error {
	if rpcMutex.TryLock() {
		rpcMutex.Unlock()
		logging.Error("FRONTEND", "Failed to verify UUID, backend is active")
		*reload = false
		return common.ErrBackendBusy
	}

	if uuid != frontendUuid {
		logging.Notice("FRONTEND", "VerifyState: Resetting all connections")

		// Close all connections
		for i := range connShards {
			shard := &connShards[i]
			shard.mu.Lock()
			for index, conn := range shard.conns {
				_ = conn.Close()
				delete(shard.conns, index)
			}
			shard.mu.Unlock()
		}

		*reload = false
		return nil
	}

	*reload = uuid != ""

	return nil
}

// RPCFrontendPacket.Ready is called by the backend to indicate it is ready to accept connections
func (r *RPCFrontendPacket) Ready(_ struct{}, _ *struct{}) error {
	close(backendReady)

	return nil
}
