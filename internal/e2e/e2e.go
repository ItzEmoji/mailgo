// Package e2e runs the core workflow against a real mailgo server, as a
// developer and their application would. Tests, the smoke test of the binary
// and the container test share it. mailgo itself does not use it.
package e2e

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// Admin is the name of the admin that Run creates.
const Admin = "admin"

const message = "From: shop@example.org\r\nTo: orders@test.local\r\nSubject: =?UTF-8?Q?Gr=C3=BCezi?=\r\n\r\nIt works.\r\n"

// Addrs are the addresses of a running server.
type Addrs struct{ HTTP, SMTP, IMAP string }

// Result is what must survive a restart of the server.
type Result struct {
	login, password string
	uidValidity     uint32
}

var newPassword = regexp.MustCompile(`id="new-password">([^<]+)<`)

// Run sets up a server with an empty data directory, sends an email over SMTP
// and reads it in the web UI and over IMAP.
func Run(ctx context.Context, addrs Addrs) (*Result, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	web := browser{client: &http.Client{Jar: jar, Timeout: 30 * time.Second}, base: "http://" + addrs.HTTP}
	account := rand.Text()
	if _, _, err := web.open(ctx, "/setup", url.Values{"name": {Admin}, "password": {account}, "confirm": {account}}); err != nil {
		return nil, err
	}
	step, _, err := web.open(ctx, "/introduction", url.Values{"address": {"orders"}})
	if err != nil {
		return nil, err
	}
	_, body, err := web.open(ctx, step, url.Values{"generate": {"1"}})
	if err != nil {
		return nil, err
	}
	match := newPassword.FindStringSubmatch(body)
	if match == nil {
		return nil, errors.New("the web UI shows no app password")
	}
	r := &Result{login: "orders@test.local", password: match[1]}

	if err := send(addrs.SMTP, r.login, account); err == nil {
		return nil, errors.New("SMTP accepts the account password")
	}
	if err := send(addrs.SMTP, r.login, r.password); err != nil {
		return nil, fmt.Errorf("send over SMTP: %w", err)
	}
	mailbox := "/mailboxes/" + strings.TrimPrefix(step, "/introduction/")
	if _, body, err = web.open(ctx, mailbox, nil); err != nil {
		return nil, err
	}
	if !strings.Contains(body, "Grüezi") || !strings.Contains(body, `class="unread"`) {
		return nil, errors.New("the web UI does not show the message as unread")
	}
	if r.uidValidity, err = read(addrs.IMAP, r.login, r.password); err != nil {
		return nil, err
	}
	if _, body, err = web.open(ctx, mailbox, nil); err != nil {
		return nil, err
	}
	if strings.Contains(body, `class="unread"`) {
		return nil, errors.New("the web UI shows the message as unread after it was read over IMAP")
	}
	return r, nil
}

// CheckAfterRestart reads the email again. The app password, the message and
// its UID must be the same as before.
func (r *Result) CheckAfterRestart(addrs Addrs) error {
	uidValidity, err := read(addrs.IMAP, r.login, r.password)
	if err == nil && uidValidity != r.uidValidity {
		err = fmt.Errorf("UIDVALIDITY changed from %d to %d", r.uidValidity, uidValidity)
	}
	return err
}

type browser struct {
	client *http.Client
	base   string
}

// open returns the final path and the page. It sends a form if there is one.
func (b browser) open(ctx context.Context, path string, form url.Values) (string, string, error) {
	method := http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := b.client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("%s %s: unexpected status %s", method, path, res.Status)
	}
	return res.Request.URL.Path, string(body), nil
}

func send(addr, login, password string) error {
	c, err := smtp.Dial(addr)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if err := c.Auth(sasl.NewPlainClient("", login, password)); err != nil {
		return err
	}
	return c.SendMail("shop@example.org", []string{login}, strings.NewReader(message))
}

// read checks that the message with UID 1 is the one that was sent.
func read(addr, login, password string) (uidValidity uint32, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("read over IMAP: %w", err)
		}
	}()
	c, err := imapclient.DialInsecure(addr, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = c.Close() }()
	if err := c.Login(login, password).Wait(); err != nil {
		return 0, err
	}
	selected, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		return 0, err
	}
	section := &imap.FetchItemBodySection{}
	messages, err := c.Fetch(imap.UIDSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return 0, err
	}
	if len(messages) != 1 || string(messages[0].FindBodySection(section)) != message {
		return 0, errors.New("the message is missing or differs from the one that was sent")
	}
	return selected.UIDValidity, nil
}
