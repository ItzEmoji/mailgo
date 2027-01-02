// Package app starts and stops the listeners of mailgo.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/itzemoji/mailgo/internal/config"
	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
	"github.com/itzemoji/mailgo/internal/web"
)

// Containers get ten seconds to stop by default, so stay below that.
const shutdownTimeout = 5 * time.Second

// Addrs holds the addresses that the listeners really use.
type Addrs struct{ HTTP string }

// Run serves until ctx is canceled. It calls ready once all listeners accept
// connections.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, ready func(Addrs)) (err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	ui, err := web.New(service.New(st, cfg.Domain), log)
	if err != nil {
		return fmt.Errorf("prepare web UI: %w", err)
	}
	httpListener, err := listen(log, "web UI", "http_addr", cfg.HTTPAddr)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Handler:           ui,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	failed := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(httpListener); !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("web UI: %w", err)
		}
	}()
	log.Info("mailgo is ready", "web", "http://"+httpListener.Addr().String(), "data_dir", cfg.DataDir)
	if ready != nil {
		ready(Addrs{HTTP: httpListener.Addr().String()})
	}

	select {
	case err = <-failed:
	case <-ctx.Done():
		log.Info("shutting down")
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if stopErr := httpServer.Shutdown(stopCtx); stopErr != nil {
		err = errors.Join(err, httpServer.Close())
	}
	return err
}

// listen opens a port and explains what to change when that fails.
func listen(log *slog.Logger, name, setting, addr string) (net.Listener, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		if isAddrInUse(err) {
			return nil, fmt.Errorf("the %s cannot use %s, because another program already uses this port: stop that program or change the setting %s", name, addr, setting)
		}
		return nil, fmt.Errorf("start the %s on %s (setting %s): %w", name, addr, setting, err)
	}
	if !config.IsLoopback(addr) {
		log.Warn("this listener accepts connections from other machines", "service", name, "address", l.Addr().String(), "setting", setting)
	}
	return l, nil
}

func isAddrInUse(err error) bool {
	const windowsAddrInUse = syscall.Errno(10048) // WSAEADDRINUSE
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, windowsAddrInUse)
}
