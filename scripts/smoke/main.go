// Command smoke tests a finished build of mailgo from the outside. It sets up a
// server, sends an email over SMTP, reads it over IMAP, stops the server and
// checks that the email is still there after a new start.
//
//	go run ./scripts/smoke binary out/mailgo
//	go run ./scripts/smoke container docker mailgo:dev
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"time"

	"github.com/itzemoji/mailgo/internal/e2e"
)

const startTimeout = 30 * time.Second

// server is a build of mailgo that keeps its data between two starts.
type server interface {
	start(ctx context.Context, addrs e2e.Addrs) error
	healthy(ctx context.Context) error
	stop() error // must fail if the shutdown was not clean
	cleanUp()
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:])
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoke:", err)
		os.Exit(1)
	}
	fmt.Println("smoke test passed")
}

func run(ctx context.Context, args []string) error {
	var s server
	var err error
	switch {
	case len(args) == 2 && args[0] == "binary":
		s, err = newBinary(args[1])
	case len(args) == 3 && args[0] == "container":
		s = newContainer(args[1], args[2])
	default:
		return errors.New(`expected "binary <file>" or "container <docker or podman> <image>"`)
	}
	if err != nil {
		return err
	}
	defer s.cleanUp()

	var result *e2e.Result
	if err := session(ctx, s, func(addrs e2e.Addrs) (err error) {
		result, err = e2e.Run(ctx, addrs)
		return err
	}); err != nil {
		return err
	}
	return session(ctx, s, result.CheckAfterRestart)
}

// session starts the server, uses it and stops it.
func session(ctx context.Context, s server, use func(e2e.Addrs) error) error {
	addrs, err := freeAddrs()
	if err != nil {
		return err
	}
	began := time.Now()
	if err := s.start(ctx, addrs); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	err = waitUntilHealthy(ctx, s)
	if err == nil {
		fmt.Printf("healthy after %.1f s\n", time.Since(began).Seconds())
		err = use(addrs)
	}
	began = time.Now()
	if stopErr := s.stop(); stopErr != nil {
		return errors.Join(err, fmt.Errorf("stop: %w", stopErr))
	}
	fmt.Printf("stopped cleanly after %.1f s\n", time.Since(began).Seconds())
	return err
}

func waitUntilHealthy(ctx context.Context, s server) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	for {
		err := s.healthy(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("not healthy after %s: %w", startTimeout, err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// freeAddrs finds three free ports on the loopback address.
func freeAddrs() (e2e.Addrs, error) {
	var addrs [3]string
	for i := range addrs {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return e2e.Addrs{}, err
		}
		defer func() { _ = l.Close() }()
		addrs[i] = l.Addr().String()
	}
	return e2e.Addrs{HTTP: addrs[0], SMTP: addrs[1], IMAP: addrs[2]}, nil
}
