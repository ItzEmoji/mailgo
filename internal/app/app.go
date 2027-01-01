// Package app starts and stops the listeners of mailgo.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"syscall"
	"time"

	"github.com/itzemoji/mailgo/internal/config"
	"github.com/itzemoji/mailgo/internal/health"
	"github.com/itzemoji/mailgo/internal/imapd"
	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/smtpd"
	"github.com/itzemoji/mailgo/internal/store"
	"github.com/itzemoji/mailgo/internal/version"
	"github.com/itzemoji/mailgo/internal/web"
)

// Containers get ten seconds to stop by default, so stay below that.
const shutdownTimeout = 5 * time.Second

// Addrs holds the addresses that the listeners really use.
type Addrs struct{ HTTP, SMTP, IMAP string }

// Run serves until ctx is canceled. It calls ready once all listeners accept
// connections.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, ready func(Addrs)) (err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	tlsConfig, err := loadTLS(cfg)
	if err != nil {
		return err
	}
	if cfg.AllowInsecureAuth {
		log.Warn("allow_insecure_auth is on: app passwords can cross the network without encryption")
	}
	svc := service.New(st, cfg.Domain, cfg.UnknownRecipients == config.Reject)
	httpListener, err := listen(log, "web UI", "http_addr", cfg.HTTPAddr)
	if err != nil {
		return err
	}
	smtpListener, err := listen(log, "SMTP server", "smtp_addr", cfg.SMTPAddr)
	if err != nil {
		return errors.Join(err, httpListener.Close())
	}
	imapListener, err := listen(log, "IMAP server", "imap_addr", cfg.IMAPAddr)
	if err != nil {
		return errors.Join(err, httpListener.Close(), smtpListener.Close())
	}
	addrs := Addrs{HTTP: httpListener.Addr().String(), SMTP: smtpListener.Addr().String(), IMAP: imapListener.Addr().String()}
	dataDir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		dataDir = cfg.DataDir
	}
	ui, err := web.New(svc, web.Info{
		Version:   version.String(),
		DataDir:   dataDir,
		Listeners: health.Services(addrs.SMTP, addrs.IMAP, addrs.HTTP),
		SMTP:      endpoint(cfg, cfg.PublicSMTPPort, addrs.SMTP),
		IMAP:      endpoint(cfg, cfg.PublicIMAPPort, addrs.IMAP),
		SMTPAuth:  cfg.SMTPAuth,
	}, log)
	if err != nil {
		return errors.Join(fmt.Errorf("prepare web UI: %w", err), httpListener.Close(), smtpListener.Close(), imapListener.Close())
	}
	imapServer := imapd.New(context.WithoutCancel(ctx), svc, log, imapd.Options{
		MaxMessageSize: cfg.MaxMessageSize,
		InsecureAuth:   insecureAuth(cfg, cfg.IMAPAddr),
		TLS:            tlsConfig,
	})
	smtpServer := smtpd.New(context.WithoutCancel(ctx), svc, log, smtpd.Options{
		Domain:         cfg.Domain,
		MaxMessageSize: cfg.MaxMessageSize,
		RequireAuth:    cfg.SMTPAuth,
		InsecureAuth:   insecureAuth(cfg, cfg.SMTPAddr),
		TLS:            tlsConfig,
	})
	httpServer := &http.Server{
		Handler:           ui,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	httpServer.RegisterOnShutdown(ui.Stop)

	failed := make(chan error, 3)
	go func() {
		if err := httpServer.Serve(httpListener); !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("web UI: %w", err)
		}
	}()
	go func() {
		if err := smtpServer.Serve(smtpListener); err != nil {
			failed <- fmt.Errorf("SMTP server: %w", err)
		}
	}()
	go func() {
		if err := imapServer.Serve(imapListener); err != nil {
			failed <- fmt.Errorf("IMAP server: %w", err)
		}
	}()
	log.Info("mailgo is ready", "web", "http://"+addrs.HTTP, "smtp", addrs.SMTP, "imap", addrs.IMAP, "data_dir", dataDir)
	if ready != nil {
		ready(addrs)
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
	err = errors.Join(err, imapServer.Close())
	// Give running deliveries a moment to finish. Clients that stay connected
	// without sending anything are cut off when the process ends.
	smtpCtx, cancelSMTP := context.WithTimeout(stopCtx, time.Second)
	defer cancelSMTP()
	if stopErr := smtpServer.Shutdown(smtpCtx); stopErr != nil {
		log.Debug("SMTP clients were still connected at shutdown")
	}
	return err
}

func loadTLS(cfg *config.Config) (*tls.Config, error) {
	if cfg.TLSCert == "" {
		return nil, nil
	}
	cert, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
	if err != nil {
		return nil, fmt.Errorf("load the TLS certificate (settings tls_cert and tls_key): %w", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, nil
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

// insecureAuth reports whether a listener accepts passwords without TLS.
func insecureAuth(cfg *config.Config, addr string) bool {
	return cfg.AllowInsecureAuth || config.IsLoopback(addr)
}

func endpoint(cfg *config.Config, publicPort int, addr string) web.Endpoint {
	_, listenPort, _ := net.SplitHostPort(addr)
	return web.Endpoint{
		Host: cfg.PublicHost, Port: publicPort, ListenPort: listenPort,
		TLS: cfg.TLSCert != "", InsecureAuth: insecureAuth(cfg, addr),
	}
}
