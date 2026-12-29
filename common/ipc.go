package common

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
)

const (
	IPCNewConn byte = iota + 1
	IPCPacket
	IPCCloseConn
	IPCSendPacket
	IPCBackendCloseConn
)

const (
	ServerIDServerBrowser byte = iota + 1
	ServerIDGPCM
	ServerIDGPSP
	ServerIDGameStats
)

var (
	ErrUnknownIPCServer = errors.New("unknown IPC server name")
	ErrUnknownIPCMsg    = errors.New("unknown IPC message type")
)

var ipcServerNames = [5]string{"", "serverbrowser", "gpcm", "gpsp", "gamestats"}

func ServerNameToID(name string) (byte, error) {
	for id := byte(1); int(id) < len(ipcServerNames); id++ {
		if ipcServerNames[id] == name {
			return id, nil
		}
	}
	return 0, ErrUnknownIPCServer
}

type IPCFrame struct {
	Type     byte
	ServerID byte
	Index    uint64
	Address  string
	Data     []byte
}

// IPCStream provides a fast, zero-reflection, length-prefixed binary stream over net.Conn.
type IPCStream struct {
	conn net.Conn
	r    *bufio.Reader
	wMu  sync.Mutex
	w    *bufio.Writer
	hdr  [16]byte
}

func NewIPCStream(conn net.Conn) *IPCStream {
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	return &IPCStream{
		conn: conn,
		r:    bufio.NewReaderSize(conn, 64*1024),
		w:    bufio.NewWriterSize(conn, 64*1024),
	}
}

func (s *IPCStream) Close() error { return s.conn.Close() }

func (s *IPCStream) writeFrame(typ, serverID byte, index uint64, addr string, data []byte, hasAddr, hasData bool) error {
	s.wMu.Lock()
	defer s.wMu.Unlock()

	n := 10
	s.hdr[0], s.hdr[1] = typ, serverID
	binary.LittleEndian.PutUint64(s.hdr[2:10], index)
	if hasAddr {
		binary.LittleEndian.PutUint16(s.hdr[n:n+2], uint16(len(addr)))
		n += 2
	}
	if hasData {
		binary.LittleEndian.PutUint32(s.hdr[n:n+4], uint32(len(data)))
		n += 4
	}
	if _, err := s.w.Write(s.hdr[:n]); err != nil {
		return err
	}
	if len(addr) > 0 {
		if _, err := s.w.WriteString(addr); err != nil {
			return err
		}
	}
	if len(data) > 0 {
		if _, err := s.w.Write(data); err != nil {
			return err
		}
	}
	return s.w.Flush()
}

func (s *IPCStream) WriteNewConn(serverID byte, index uint64, addr string) error {
	return s.writeFrame(IPCNewConn, serverID, index, addr, nil, true, false)
}

func (s *IPCStream) WritePacket(serverID byte, index uint64, addr string, data []byte) error {
	return s.writeFrame(IPCPacket, serverID, index, addr, data, true, true)
}

func (s *IPCStream) WriteCloseConn(serverID byte, index uint64) error {
	return s.writeFrame(IPCCloseConn, serverID, index, "", nil, false, false)
}

func (s *IPCStream) WriteSendPacket(serverID byte, index uint64, data []byte) error {
	return s.writeFrame(IPCSendPacket, serverID, index, "", data, false, true)
}

func (s *IPCStream) WriteBackendCloseConn(serverID byte, index uint64) error {
	return s.writeFrame(IPCBackendCloseConn, serverID, index, "", nil, false, false)
}

func (s *IPCStream) readString(n int) (string, error) {
	if n == 0 {
		return "", nil
	}
	var stack [64]byte
	buf := stack[:n]
	if n > len(stack) {
		buf = make([]byte, n)
	}
	if _, err := io.ReadFull(s.r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func (s *IPCStream) readBytes(n int) ([]byte, error) {
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(s.r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// ReadFrame reads the next binary IPC frame from the stream.
func (s *IPCStream) ReadFrame() (IPCFrame, error) {
	var hdr [16]byte
	if _, err := io.ReadFull(s.r, hdr[:10]); err != nil {
		return IPCFrame{}, err
	}
	frame := IPCFrame{
		Type:     hdr[0],
		ServerID: hdr[1],
		Index:    binary.LittleEndian.Uint64(hdr[2:10]),
	}

	var addrLen, dataLen int
	var err error
	switch frame.Type {
	case IPCNewConn:
		_, err = io.ReadFull(s.r, hdr[10:12])
		addrLen = int(binary.LittleEndian.Uint16(hdr[10:12]))
	case IPCPacket:
		_, err = io.ReadFull(s.r, hdr[10:16])
		addrLen = int(binary.LittleEndian.Uint16(hdr[10:12]))
		dataLen = int(binary.LittleEndian.Uint32(hdr[12:16]))
	case IPCSendPacket:
		_, err = io.ReadFull(s.r, hdr[10:14])
		dataLen = int(binary.LittleEndian.Uint32(hdr[10:14]))
	case IPCCloseConn, IPCBackendCloseConn:
		return frame, nil
	default:
		return IPCFrame{}, ErrUnknownIPCMsg
	}
	if err != nil {
		return IPCFrame{}, err
	}
	if frame.Address, err = s.readString(addrLen); err != nil {
		return IPCFrame{}, err
	}
	if frame.Data, err = s.readBytes(dataLen); err != nil {
		return IPCFrame{}, err
	}
	return frame, nil
}
