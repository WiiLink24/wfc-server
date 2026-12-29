package nas

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"wwfc/common"
	"wwfc/logging"

	"github.com/logrusorgru/aurora/v3"
)

var nasReaderPool = sync.Pool{
	New: func() any {
		return bufio.NewReaderSize(nil, 4096)
	},
}

type readWrapperConn struct {
	net.Conn
	in io.Reader
}

func (c readWrapperConn) Read(b []byte) (int, error) { return c.in.Read(b) }

type httpListener struct {
	net.Listener
}

// nasInConn synchronously strips duplicate Host headers from the first HTTP/1.1
// request on a connection with zero extra goroutines and zero io.Pipe overhead.
type nasInConn struct {
	net.Conn
	mu       sync.Mutex
	r        *bufio.Reader
	readers  int
	filtered bool
	hostSeen bool
	first    bool
	pending  []byte
	closed   bool
}

func newNasInConn(conn net.Conn) *nasInConn {
	r := nasReaderPool.Get().(*bufio.Reader)
	r.Reset(conn)
	return &nasInConn{
		Conn:  conn,
		r:     r,
		first: true,
	}
}

func isHostHeader(line []byte) bool {
	if len(line) < 5 {
		return false
	}
	return (line[0]|0x20) == 'h' &&
		(line[1]|0x20) == 'o' &&
		(line[2]|0x20) == 's' &&
		(line[3]|0x20) == 't' &&
		line[4] == ':'
}

func (c *nasInConn) emit(b, line []byte, err error) (int, error) {
	n := copy(b, line)
	if n < len(line) {
		c.pending = append(c.pending[:0], line[n:]...)
	}
	return n, err
}

func (c *nasInConn) acquireReader() *bufio.Reader {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.r == nil {
		return nil
	}
	c.readers++
	return c.r
}

func (c *nasInConn) releaseReader() {
	c.mu.Lock()
	c.readers--
	c.maybeRecycleLocked()
	c.mu.Unlock()
}

func (c *nasInConn) maybeRecycleLocked() {
	if c.closed && c.readers == 0 && c.r != nil {
		c.r.Reset(nil)
		nasReaderPool.Put(c.r)
		c.r = nil
	}
}

func (c *nasInConn) Read(b []byte) (int, error) {
	r := c.acquireReader()
	if r == nil {
		return 0, net.ErrClosed
	}
	defer c.releaseReader()

	if len(c.pending) > 0 {
		n := copy(b, c.pending)
		c.pending = c.pending[n:]
		return n, nil
	}
	if c.filtered {
		return r.Read(b)
	}
	for {
		line, err := r.ReadSlice('\n')
		if c.first {
			c.first = false
			if !bytes.HasSuffix(line, []byte("HTTP/1.1\r\n")) {
				c.filtered = true
			}
		} else if err == nil && (bytes.Equal(line, []byte("\r\n")) || bytes.Equal(line, []byte("\n"))) {
			c.filtered = true
		} else if err == nil && isHostHeader(line) {
			if c.hostSeen {
				continue
			}
			c.hostSeen = true
		}
		if err != nil {
			c.filtered = true
		}
		if len(line) > 0 {
			return c.emit(b, line, err)
		}
		if err != nil {
			return 0, err
		}
	}
}

func (c *nasInConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.maybeRecycleLocked()
	c.mu.Unlock()
	return c.Conn.Close()
}

func (l *httpListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}

	return newNasInConn(conn), nil
}

func listenAndServe() {
	logging.Notice("NAS", "Starting HTTP server on", aurora.BrightCyan(server.Addr))

	l, err := net.Listen("tcp", server.Addr)
	common.ShouldNotError(err)
	listener := &httpListener{Listener: l}

	err = server.Serve(listener)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		panic(err)
	}
}

type tlsListener struct {
	net.Listener
}

func (l *tlsListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}

	tlsConn := &tlsConnection{
		Conn: conn,
	}

	return newNasInConn(tlsConn), nil
}

func listenAndServeTLS() {
	logging.Notice("NAS", "Starting HTTPS server on", aurora.BrightCyan(tlsServer.Addr))

	l, err := net.Listen("tcp", tlsServer.Addr)
	common.ShouldNotError(err)
	listener := &tlsListener{Listener: l}

	defer func() {
		common.ShouldNotError(listener.Close())
	}()

	err = tlsServer.Serve(listener)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		panic(err)
	}
}
