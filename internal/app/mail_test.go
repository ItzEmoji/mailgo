package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/itzemoji/mailgo/internal/config"
)

// startServer runs the complete server and returns a function that stops it.
func startServer(t *testing.T, cfg *config.Config) (Addrs, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan Addrs, 1), make(chan error, 1)
	go func() { done <- Run(ctx, cfg, slog.New(slog.DiscardHandler), func(a Addrs) { ready <- a }) }()
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run returned %v", err)
			}
		}
	}
	t.Cleanup(stop)
	select {
	case addrs := <-ready:
		return addrs, stop
	case err := <-done:
		stopped = true
		cancel()
		t.Fatal(err)
		return Addrs{}, nil
	}
}

func request(t *testing.T, client *http.Client, method, address string, form url.Values) (string, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: status = %d", method, address, res.StatusCode)
	}
	return res.Request.URL.Path, string(body)
}

func readOverIMAP(t *testing.T, addr, password string) (uidValidity uint32, raw string) {
	t.Helper()
	c, err := imapclient.DialInsecure(addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Login("orders@test.local", password).Wait(); err != nil {
		t.Fatal(err)
	}
	selected, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		t.Fatal(err)
	}
	section := &imap.FetchItemBodySection{}
	messages, err := c.Fetch(imap.UIDSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil || len(messages) != 1 {
		t.Fatalf("fetched %d messages, error %v", len(messages), err)
	}
	return selected.UIDValidity, string(messages[0].FindBodySection(section))
}

// TestCoreWorkflow follows a developer from the first start to the first email.
func TestCoreWorkflow(t *testing.T) {
	cfg, err := config.Load("serve", []string{"--config", "testdata/empty.toml", "--data-dir", t.TempDir(),
		"--smtp-addr", "127.0.0.1:0", "--imap-addr", "127.0.0.1:0", "--http-addr", "127.0.0.1:0"},
		func(string) string { return "" }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	addrs, stop := startServer(t, cfg)
	base := "http://" + addrs.HTTP
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	request(t, client, http.MethodPost, base+"/setup", url.Values{"name": {"admin"}, "password": {"long password"}, "confirm": {"long password"}})
	settings, _ := request(t, client, http.MethodPost, base+"/mailboxes", url.Values{"address": {"orders"}})
	mailbox := strings.TrimSuffix(settings, "/settings")
	_, body := request(t, client, http.MethodPost, base+mailbox+"/app-passwords", url.Values{"label": {"app"}, "smtp": {"1"}, "imap": {"1"}})
	match := regexp.MustCompile(`id="new-password">([^<]+)<`).FindStringSubmatch(body)
	if match == nil {
		t.Fatal("no app password on the page")
	}
	password := match[1]

	raw := "From: shop@example.org\r\nTo: orders@test.local\r\nSubject: =?UTF-8?Q?Gr=C3=BCezi?=\r\n\r\nIt works.\r\n"
	err = smtp.SendMail(addrs.SMTP, sasl.NewPlainClient("", "orders@test.local", password), "shop@example.org", []string{"orders@test.local"}, strings.NewReader(raw))
	if err == nil {
		t.Fatal("smtp.SendMail needs STARTTLS, so it must fail without a certificate")
	}
	c, err := smtp.Dial(addrs.SMTP)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Auth(sasl.NewPlainClient("", "orders@test.local", password)); err != nil {
		t.Fatal(err)
	}
	if err := c.SendMail("shop@example.org", []string{"orders@test.local"}, strings.NewReader(raw)); err != nil {
		t.Fatal(err)
	}

	if _, body := request(t, client, http.MethodGet, base+mailbox, nil); !strings.Contains(body, "Grüezi") || !strings.Contains(body, `class="unread"`) {
		t.Error("the web UI does not show the unread message")
	}
	validity, got := readOverIMAP(t, addrs.IMAP, password)
	if got != raw {
		t.Errorf("IMAP returned %q, want %q", got, raw)
	}
	if _, body := request(t, client, http.MethodGet, base+mailbox, nil); strings.Contains(body, `class="unread"`) {
		t.Error("the web UI still shows the message as unread after reading it over IMAP")
	}

	stop()
	addrs, _ = startServer(t, cfg)
	if again, got := readOverIMAP(t, addrs.IMAP, password); got != raw || again != validity {
		t.Errorf("after a restart: UIDVALIDITY %d, want %d; message %q", again, validity, got)
	}
}
