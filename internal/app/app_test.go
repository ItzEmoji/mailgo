package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/itzemoji/mailgo/internal/config"
	"github.com/itzemoji/mailgo/internal/health"
)

func testConfig(t *testing.T) *config.Config {
	return &config.Config{HTTPAddr: "127.0.0.1:0", SMTPAddr: "127.0.0.1:0", IMAPAddr: "127.0.0.1:0", DataDir: t.TempDir()}
}

func TestRunServesAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready, done := make(chan Addrs, 1), make(chan error, 1)
	go func() {
		done <- Run(ctx, testConfig(t), slog.New(slog.DiscardHandler), func(a Addrs) { ready <- a })
	}()
	var addrs Addrs
	select {
	case addrs = <-ready:
	case err := <-done:
		t.Fatalf("stopped early: %v", err)
	}
	res, err := http.Get("http://" + addrs.HTTP + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Errorf("status = %d, want 204", res.StatusCode)
	}
	for _, err := range health.Check(ctx, health.Services(addrs.SMTP, addrs.IMAP, addrs.HTTP)) {
		if err != nil {
			t.Errorf("health check: %v", err)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned %v", err)
		}
	case <-time.After(2 * shutdownTimeout):
		t.Fatal("Run did not stop")
	}
}

func TestPortInUseNamesPortServiceAndSetting(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	cfg := testConfig(t)
	cfg.HTTPAddr = l.Addr().String()
	err = Run(t.Context(), cfg, slog.New(slog.DiscardHandler), nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{cfg.HTTPAddr, "web UI", "http_addr", "another program"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
