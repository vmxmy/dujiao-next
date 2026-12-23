package integrationtest

import (
	"bufio"
	"net"
	"strings"
	"sync"
	"testing"
)

// fakeSMTPServer 是只在本机监听的明文 SMTP 服务，记录每个收件人实际收到的邮件。
type fakeSMTPServer struct {
	addr      *net.TCPAddr
	mu        sync.Mutex
	down      bool
	rejected  map[string]int
	delivered map[string]int
}

func startFakeSMTPServer(t *testing.T) *fakeSMTPServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	server := &fakeSMTPServer{
		addr:      listener.Addr().(*net.TCPAddr),
		rejected:  map[string]int{},
		delivered: map[string]int{},
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn)
		}
	}()
	return server
}

func (s *fakeSMTPServer) setDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// rejectNext 让指定收件人接下来的 times 次投递返回临时错误。
func (s *fakeSMTPServer) rejectNext(recipient string, times int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rejected[recipient] = times
}

func (s *fakeSMTPServer) received(recipient string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.delivered[recipient]
}

func (s *fakeSMTPServer) isDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.down
}

func (s *fakeSMTPServer) takeRejection(recipient string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rejected[recipient] == 0 {
		return false
	}
	s.rejected[recipient]--
	return true
}

func (s *fakeSMTPServer) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if s.isDown() {
		return
	}
	reader := bufio.NewReader(conn)
	reply := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	reply("220 fake.smtp.test ready")
	recipient := ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		switch upper := strings.ToUpper(line); {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"), strings.HasPrefix(upper, "MAIL FROM"):
			reply("250 ok")
		case strings.HasPrefix(upper, "RCPT TO"):
			recipient = strings.Trim(line[strings.Index(line, ":")+1:], "<> ")
			if s.takeRejection(recipient) {
				reply("451 temporary failure")
				continue
			}
			reply("250 ok")
		case upper == "DATA":
			reply("354 go ahead")
			for {
				data, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(data, "\r\n") == "." {
					break
				}
			}
			s.mu.Lock()
			s.delivered[recipient]++
			s.mu.Unlock()
			reply("250 accepted")
		case upper == "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}
