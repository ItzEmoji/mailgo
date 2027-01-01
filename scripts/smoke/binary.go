package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/itzemoji/mailgo/internal/e2e"
)

type binary struct {
	path, dir string
	settings  []string
	process   *exec.Cmd
}

func newBinary(path string) (*binary, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "mailgo-smoke-")
	if err != nil {
		return nil, err
	}
	// An empty file keeps the test independent of the config file of the user.
	return &binary{path: path, dir: dir}, os.WriteFile(filepath.Join(dir, "empty.toml"), nil, 0o600)
}

func (b *binary) start(_ context.Context, addrs e2e.Addrs) error {
	b.settings = []string{"--config", filepath.Join(b.dir, "empty.toml"), "--data-dir", filepath.Join(b.dir, "data"),
		"--http-addr", addrs.HTTP, "--smtp-addr", addrs.SMTP, "--imap-addr", addrs.IMAP}
	b.process = exec.Command(b.path, append([]string{"serve"}, b.settings...)...)
	b.process.Stdout, b.process.Stderr = os.Stdout, os.Stderr
	prepareInterrupt(b.process)
	return b.process.Start()
}

func (b *binary) healthy(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, b.path, append([]string{"healthcheck"}, b.settings...)...).CombinedOutput()
	if err != nil {
		return errors.New(string(out))
	}
	return nil
}

// stop does the same as Ctrl+C in a terminal.
func (b *binary) stop() error {
	if err := interrupt(b.process); err != nil {
		return errors.Join(err, b.process.Process.Kill(), b.process.Wait())
	}
	timer := time.AfterFunc(15*time.Second, func() { _ = b.process.Process.Kill() })
	defer timer.Stop()
	return b.process.Wait()
}

func (b *binary) cleanUp() { _ = os.RemoveAll(b.dir) }
