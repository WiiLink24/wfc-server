package common

import (
	"net"
	"net/rpc"
	"sync/atomic"
	"time"
	"wwfc/logging"
)

var (
	rpcFrontend *rpc.Client
	ipcFrontend atomic.Pointer[IPCStream]
)

type RPCFrontendPacket struct {
	Server string
	Index  uint64
	Data   []byte
}

// ConnectFrontend connects to the frontend RPC server
func ConnectFrontend() {
	config := GetConfig()

	var err error
	for i := 0; rpcFrontend == nil; i++ {
		rpcFrontend, err = rpc.Dial("tcp", config.BackendFrontendAddress)
		if err != nil {
			if i > 20 {
				panic(err)
			}

			// Sleep for 200 ms before trying again
			<-time.After(200 * time.Millisecond)
		}
	}

	// Negotiate fast binary IPC stream for hot-path packet forwarding.
	var dataAddr string
	if err := rpcFrontend.Call("RPCFrontendPacket.GetDataAddress", struct{}{}, &dataAddr); err == nil && dataAddr != "" {
		if conn, err := net.Dial("tcp", dataAddr); err == nil {
			ipcFrontend.Store(NewIPCStream(conn))
		} else {
			logging.Warn("COMMON", "Failed to connect binary IPC stream, falling back to RPC:", err)
		}
	}
}

func sendIPC(server string, index uint64, data []byte, isClose bool) (bool, error) {
	stream := ipcFrontend.Load()
	if stream == nil {
		return false, nil
	}
	serverID, err := ServerNameToID(server)
	if err != nil {
		return true, err
	}
	if isClose {
		err = stream.WriteBackendCloseConn(serverID, index)
	} else {
		err = stream.WriteSendPacket(serverID, index, data)
	}
	return true, err
}

func callFrontend(server string, index uint64, data []byte, isClose bool) error {
	handled, err := sendIPC(server, index, data, isClose)
	if !handled && rpcFrontend == nil {
		ConnectFrontend()
		handled, err = sendIPC(server, index, data, isClose)
	}
	if !handled {
		method := "RPCFrontendPacket.SendPacket"
		if isClose {
			method = "RPCFrontendPacket.CloseConnection"
		}
		err = rpcFrontend.Call(method, RPCFrontendPacket{Server: server, Index: index, Data: data}, nil)
	}
	if err != nil {
		if isClose {
			logging.Error("COMMON", "Failed to close connection:", err)
		} else {
			logging.Error("COMMON", "Failed to send packet to frontend:", err)
		}
	}
	return err
}

// SendPacket is used by backend servers to send a packet to a connection
func SendPacket(server string, index uint64, data []byte) error {
	return callFrontend(server, index, data, false)
}

// CloseConnection is used by backend servers to close a connection
func CloseConnection(server string, index uint64) error {
	return callFrontend(server, index, nil, true)
}

// GetIPCFrontend returns the active binary IPC stream, if connected.
func GetIPCFrontend() *IPCStream {
	return ipcFrontend.Load()
}

// Ready will notify the frontend that the backend is ready to accept connections
func Ready() error {
	if rpcFrontend == nil {
		ConnectFrontend()
	}

	err := rpcFrontend.Call("RPCFrontendPacket.Ready", struct{}{}, nil)
	if err != nil {
		logging.Error("COMMON", "Failed to notify frontend that backend is ready:", err)
	}
	return err
}

// Shutdown will notify the frontend that the backend is shutting down
func Shutdown() (string, error) {
	if rpcFrontend == nil {
		ConnectFrontend()
	}

	var stateUuid string
	err := rpcFrontend.Call("RPCFrontendPacket.ShutdownBackend", struct{}{}, &stateUuid)
	if err != nil {
		logging.Error("COMMON", "Failed to notify frontend that backend is shutting down:", err)
	}

	return stateUuid, err
}

// VerifyState will verify the state UUID with the frontend
func VerifyState(stateUuid string) (bool, error) {
	if rpcFrontend == nil {
		ConnectFrontend()
	}

	valid := false
	err := rpcFrontend.Call("RPCFrontendPacket.VerifyState", stateUuid, &valid)
	if err != nil {
		logging.Error("COMMON", "Failed to verify state UUID with frontend:", err)
	}
	return valid, err
}
