package health

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func greeter(t *testing.T, greeting string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte(greeting))
			_, _ = conn.Read(make([]byte, 64))
			_ = conn.Close()
		}
	}()
	return l.Addr().String()
}

func TestCheck(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer web.Close()
	errs := Check(t.Context(), Services(greeter(t, "220 ready\r\n"), greeter(t, "HTTP/1.1 400\r\n"), web.Listener.Addr().String()))
	if errs[0] != nil || errs[1] == nil || errs[2] != nil {
		t.Errorf("errors = %v, want one for IMAP only", errs)
	}
}

func TestDialAddr(t *testing.T) {
	for addr, want := range map[string]string{
		"0.0.0.0:25": "127.0.0.1:25", ":25": "127.0.0.1:25", "[::]:25": "[::1]:25", "192.168.1.5:25": "192.168.1.5:25",
	} {
		if got, err := dialAddr(addr); err != nil || got != want {
			t.Errorf("dialAddr(%q) = %q, %v, want %q", addr, got, err, want)
		}
	}
}
