// Package health checks whether the listeners of mailgo answer.
package health

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

const timeout = 3 * time.Second

// Service is one of the three listeners.
type Service struct {
	Name string
	Addr string
	// Greeting is what the server sends first. It is empty for HTTP.
	Greeting string
	// Farewell asks the server to close the connection.
	Farewell string
}

// Services lists the listeners on the given addresses.
func Services(smtpAddr, imapAddr, httpAddr string) []Service {
	return []Service{
		{Name: "SMTP", Addr: smtpAddr, Greeting: "220 ", Farewell: "QUIT\r\n"},
		{Name: "IMAP", Addr: imapAddr, Greeting: "* OK", Farewell: "a LOGOUT\r\n"},
		{Name: "Web UI", Addr: httpAddr},
	}
}

// Check connects to all services at the same time. The result has one entry for
// each service, nil if it answered correctly.
func Check(ctx context.Context, services []Service) []error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	errs := make([]error, len(services))
	var wg sync.WaitGroup
	for i, s := range services {
		wg.Go(func() {
			if err := s.check(ctx); err != nil {
				errs[i] = fmt.Errorf("%s on %s: %w", s.Name, s.Addr, err)
			}
		})
	}
	wg.Wait()
	return errs
}

func (s Service) check(ctx context.Context) error {
	addr, err := dialAddr(s.Addr)
	if err != nil {
		return err
	}
	if s.Greeting == "" {
		return checkHTTP(ctx, addr)
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	got := make([]byte, len(s.Greeting))
	if _, err := io.ReadFull(conn, got); err != nil {
		return err
	}
	if string(got) != s.Greeting {
		return fmt.Errorf("unexpected greeting %q", got)
	}
	// Without this, the server logs a broken connection after each check.
	if _, err := io.WriteString(conn, s.Farewell); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, conn)
	return err
}

func checkHTTP(ctx context.Context, addr string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return err
	}
	// No proxy: a proxy from the environment must not see this request.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("unexpected status %s", res.Status)
	}
	return nil
}

// dialAddr replaces a listen address for all interfaces with a loopback address.
func dialAddr(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.Equal(net.IPv4zero) {
		host = "127.0.0.1"
	} else if ip != nil && ip.IsUnspecified() {
		host = "::1"
	}
	return net.JoinHostPort(host, port), nil
}
