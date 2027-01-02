package app

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/itzemoji/mailgo/internal/config"
	"github.com/itzemoji/mailgo/internal/e2e"
)

// TestCoreWorkflow follows a developer from the first start to the first email
// and checks that everything is still there after a restart.
func TestCoreWorkflow(t *testing.T) {
	cfg, err := config.Load("serve", []string{"--config", "testdata/empty.toml", "--data-dir", t.TempDir(),
		"--smtp-addr", "127.0.0.1:0", "--imap-addr", "127.0.0.1:0", "--http-addr", "127.0.0.1:0"},
		func(string) string { return "" }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var result *e2e.Result
	withServer(t, cfg, func(addrs e2e.Addrs) {
		if result, err = e2e.Run(t.Context(), addrs); err != nil {
			t.Fatal(err)
		}
	})
	withServer(t, cfg, func(addrs e2e.Addrs) {
		if err := result.CheckAfterRestart(addrs); err != nil {
			t.Error(err)
		}
	})
}

// withServer runs the complete server while use runs.
func withServer(t *testing.T, cfg *config.Config, use func(e2e.Addrs)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan Addrs, 1), make(chan error, 1)
	go func() { done <- Run(ctx, cfg, slog.New(slog.DiscardHandler), func(a Addrs) { ready <- a }) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run returned %v", err)
		}
	}()
	select {
	case addrs := <-ready:
		use(e2e.Addrs(addrs))
	case err := <-done:
		done <- err
		t.Fatal("the server did not start")
	}
}
