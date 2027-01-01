package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/itzemoji/mailgo/internal/e2e"
)

// container runs the image with all hardening options. Each start creates a new
// container with the same volume.
type container struct{ engine, image, name string }

func newContainer(engine, image string) *container {
	return &container{engine: engine, image: image, name: "mailgo-smoke-" + strings.ToLower(rand.Text()[:8])}
}

func (c *container) run(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, c.engine, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, fmt.Errorf("%s %s: %w: %s", c.engine, args[0], err, text)
	}
	return text, nil
}

func (c *container) start(ctx context.Context, addrs e2e.Addrs) error {
	_, err := c.run(ctx, "run", "--detach", "--name", c.name,
		"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--publish", addrs.HTTP+":8080", "--publish", addrs.SMTP+":1025", "--publish", addrs.IMAP+":1143",
		"--volume", c.name+":/data", c.image)
	return err
}

func (c *container) healthy(ctx context.Context) error {
	if strings.Contains(filepath.Base(c.engine), "podman") {
		// Podman needs systemd to run health checks on its own.
		_, err := c.run(ctx, "healthcheck", "run", c.name)
		return err
	}
	status, err := c.run(ctx, "inspect", "--format", "{{.State.Health.Status}}", c.name)
	if err == nil && status != "healthy" {
		err = fmt.Errorf("the container is %s", status)
	}
	return err
}

func (c *container) stop() error {
	ctx := context.Background()
	if _, err := c.run(ctx, "exec", c.name, "mailgo", "reset-admin-password", e2e.Admin); err != nil {
		return err
	}
	if _, err := c.run(ctx, "stop", c.name); err != nil {
		return err
	}
	logs, _ := c.run(ctx, "logs", c.name)
	fmt.Fprintln(os.Stderr, logs)
	code, err := c.run(ctx, "inspect", "--format", "{{.State.ExitCode}}", c.name)
	if err == nil && code != "0" {
		err = fmt.Errorf("exit code %s", code)
	}
	if err != nil {
		return err
	}
	_, err = c.run(ctx, "rm", c.name)
	return err
}

func (c *container) cleanUp() {
	_, _ = c.run(context.Background(), "rm", "--force", c.name)
	_, _ = c.run(context.Background(), "volume", "rm", "--force", c.name)
}
