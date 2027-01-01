// Command mailgo is a mail server for local email testing.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the container has no time zone database

	"github.com/itzemoji/mailgo/internal/app"
	"github.com/itzemoji/mailgo/internal/config"
	"github.com/itzemoji/mailgo/internal/health"
	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
	"github.com/itzemoji/mailgo/internal/version"
)

const usage = `mailgo is a mail server for local email testing.

Usage:
  mailgo <command> [flags]

Commands:
  serve                          start the mail server and the web UI
  reset-admin-password <name>    set a new random password for an admin
  healthcheck                    check that all listeners of a running mailgo answer
  version                        print version, commit and build date

Run "mailgo serve --help" to list all settings.
`

func main() {
	setTimeZone(os.Getenv("TZ"))
	// SIGTERM stops containers. Ctrl+C arrives as os.Interrupt on all platforms.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// setTimeZone applies TZ. Go reads TZ by itself, but not on Windows, and in a
// container possibly before the embedded time zone database is ready.
func setTimeZone(name string) {
	if name == "" {
		return
	}
	if location, err := time.LoadLocation(name); err == nil {
		time.Local = location
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch command, rest := args[0], args[1:]; command {
	case "serve":
		err = serve(ctx, rest, getenv, stderr)
	case "reset-admin-password":
		err = resetAdminPassword(ctx, rest, getenv, stdout, stderr)
	case "healthcheck":
		err = healthcheck(ctx, rest, getenv, stderr)
	case "version":
		fmt.Fprintln(stdout, version.String())
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", command, usage)
		return 2
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "mailgo:", err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) error {
	cfg, err := config.Load("serve", args, getenv, stderr)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	return app.Run(ctx, cfg, log, nil)
}

// healthcheck uses the same settings as serve to find the listeners.
func healthcheck(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) error {
	cfg, err := config.Load("healthcheck", args, getenv, stderr)
	if err != nil {
		return err
	}
	return errors.Join(health.Check(ctx, health.Services(cfg.SMTPAddr, cfg.IMAPAddr, cfg.HTTPAddr))...)
}

// resetAdminPassword prints a generated password, so that the command needs no
// terminal and the password does not end up in the shell history.
func resetAdminPassword(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) (err error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("name the admin: mailgo reset-admin-password <name>")
	}
	name := args[0]
	cfg, err := config.Load("reset-admin-password", args[1:], getenv, stderr)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()
	password := rand.Text()
	if err := service.New(st, cfg.Domain, false).ResetAdminPassword(ctx, name, password); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "New password for %s: %s\n", name, password)
	return nil
}
