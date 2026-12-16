package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// fileTransferIdleTimeout bounds how long a file transfer connection may stay
// silent before it is treated as broken. It deliberately does not limit the
// total transfer duration, so a large file keeps transferring as long as bytes
// keep flowing.
const fileTransferIdleTimeout = 10 * time.Minute

// newFileTransferHTTPClient returns an HTTP client for raw file data transfers.
// The client has no overall Timeout: callers stop transfers through the request
// context, while the dialer wrapper aborts connections that go idle.
func newFileTransferHTTPClient() *http.Client {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	transport := base.Clone()
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &idleTimeoutConn{Conn: conn, idleTimeout: fileTransferIdleTimeout}, nil
	}
	return &http.Client{Transport: transport}
}

// idleTimeoutConn refreshes the I/O deadline whenever bytes are transferred so
// that it enforces an idle timeout instead of a deadline for the whole
// transfer.
type idleTimeoutConn struct {
	net.Conn
	idleTimeout time.Duration
}

func (c *idleTimeoutConn) Read(buffer []byte) (int, error) {
	if err := c.Conn.SetReadDeadline(time.Now().Add(c.idleTimeout)); err != nil {
		return 0, err
	}
	read, err := c.Conn.Read(buffer)
	if err != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		return read, fmt.Errorf("传输连接空闲超过 %s: %w", c.idleTimeout, err)
	}
	return read, err
}

func (c *idleTimeoutConn) Write(buffer []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(c.idleTimeout)); err != nil {
		return 0, err
	}
	written, err := c.Conn.Write(buffer)
	if err != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		return written, fmt.Errorf("传输连接空闲超过 %s: %w", c.idleTimeout, err)
	}
	return written, err
}
