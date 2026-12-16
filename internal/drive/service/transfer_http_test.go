package service

import (
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func TestIdleTimeoutConnReadTimesOutWhenConnectionIsIdle(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	conn := &idleTimeoutConn{Conn: client, idleTimeout: 200 * time.Millisecond}
	go func() {
		_, _ = server.Write([]byte("a"))
		time.Sleep(500 * time.Millisecond)
		_, _ = server.Write([]byte("b"))
	}()

	buffer := make([]byte, 1)
	if _, err := io.ReadFull(conn, buffer); err != nil {
		t.Fatalf("read first byte: %v", err)
	}
	if _, err := conn.Read(buffer); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read after idle period = %v, want deadline exceeded", err)
	}
}

func TestIdleTimeoutConnKeepsReadingWhileDataFlows(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	const idleTimeout = 300 * time.Millisecond
	conn := &idleTimeoutConn{Conn: client, idleTimeout: idleTimeout}
	go func() {
		for _, value := range []byte("abcd") {
			time.Sleep(100 * time.Millisecond)
			_, _ = server.Write([]byte{value})
		}
	}()

	buffer := make([]byte, 1)
	for index := 0; index < 4; index++ {
		if _, err := io.ReadFull(conn, buffer); err != nil {
			t.Fatalf("read byte %d: %v", index, err)
		}
	}
}

func TestIdleTimeoutConnWriteTimesOutWhenConnectionIsIdle(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	conn := &idleTimeoutConn{Conn: client, idleTimeout: 200 * time.Millisecond}
	readDone := make(chan struct{})
	go func() {
		buffer := make([]byte, 1)
		_, _ = server.Read(buffer)
		close(readDone)
	}()

	if _, err := conn.Write([]byte("a")); err != nil {
		t.Fatalf("write first byte: %v", err)
	}
	<-readDone
	if _, err := conn.Write([]byte("b")); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("write after idle period = %v, want deadline exceeded", err)
	}
}
