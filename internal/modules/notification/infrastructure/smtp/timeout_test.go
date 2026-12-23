package smtp

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/config"
)

const smtpTestLimit = 200 * time.Millisecond

func serveOneSMTPConn(t *testing.T, handle func(net.Conn)) *net.TCPAddr {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		handle(conn)
	}()
	return listener.Addr().(*net.TCPAddr)
}

// smtpScript 按命令前缀应答；没有应答的命令保持沉默，直到对端断开。
func smtpScript(replies map[string]string) func(net.Conn) {
	return func(conn net.Conn) {
		_, _ = conn.Write([]byte("220 ready\r\n"))
		reader := bufio.NewReader(conn)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			for command, reply := range replies {
				if strings.HasPrefix(strings.ToUpper(line), command) {
					_, _ = conn.Write([]byte(reply + "\r\n"))
				}
			}
		}
	}
}

func holdOpen(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }

func waitForTLSClientHello(conn net.Conn) {
	_ = tls.Server(conn, &tls.Config{}).Handshake()
}

func TestSendFailsWithinLimitWhenServerStalls(t *testing.T) {
	envelope := map[string]string{"EHLO": "250 ok", "MAIL": "250 ok", "RCPT": "250 ok", "DATA": "354 go"}
	startTLSOnly := map[string]string{"EHLO": "250-ok\r\n250 STARTTLS", "STARTTLS": "220 go"}
	for _, tc := range []struct {
		name           string
		useSSL, useTLS bool
		handle         func(net.Conn)
	}{
		{name: "implicit_tls_handshake", useSSL: true, handle: holdOpen},
		{name: "starttls_against_implicit_tls_port", useTLS: true, handle: waitForTLSClientHello},
		{name: "starttls_handshake", useTLS: true, handle: smtpScript(startTLSOnly)},
		{name: "plain_greeting", handle: holdOpen},
		{name: "plain_after_message_body", handle: smtpScript(envelope)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := serveOneSMTPConn(t, tc.handle)
			service := New(&config.EmailConfig{
				Enabled: true, Host: "127.0.0.1", Port: addr.Port, From: "from@example.test",
				UseSSL: tc.useSSL, UseTLS: tc.useTLS,
			})
			service.timeouts = smtpTimeouts{connect: smtpTestLimit, handshake: smtpTestLimit, session: 2 * smtpTestLimit}

			result := make(chan error, 1)
			go func() { result <- service.SendCustomEmail("to@example.test", "subject", "body") }()
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("a stalled session must fail")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("send did not stop within its limit")
			}
		})
	}
}

func TestSendSucceedsWhenServerDropsConnectionAfterAccepting(t *testing.T) {
	addr := serveOneSMTPConn(t, func(conn net.Conn) {
		reader := bufio.NewReader(conn)
		_, _ = conn.Write([]byte("220 ready\r\n"))
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "DATA"):
				_, _ = conn.Write([]byte("354 go\r\n"))
			case line == ".\r\n":
				_, _ = conn.Write([]byte("250 accepted\r\n"))
				return
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "MAIL"), strings.HasPrefix(line, "RCPT"):
				_, _ = conn.Write([]byte("250 ok\r\n"))
			}
		}
	})
	service := New(&config.EmailConfig{Enabled: true, Host: "127.0.0.1", Port: addr.Port, From: "from@example.test"})
	if err := service.SendCustomEmail("to@example.test", "subject", "body"); err != nil {
		t.Fatalf("an accepted message must not be reported as failed: %v", err)
	}
}
