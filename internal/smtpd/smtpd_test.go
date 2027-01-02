package smtpd

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

type fixture struct {
	t        *testing.T
	addr     string
	db       *sql.DB // reads what was stored, without going through mailgo
	password string  // SMTP password for orders@test.local
	imapOnly string
}

const accountPassword = "account password"

func start(t *testing.T, reject bool, opts Options) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db, err := sql.Open("sqlite", filepath.Join(dir, "mailgo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	svc := service.New(st, "test.local", reject)
	f := &fixture{t: t, db: db}
	admin, err := svc.Setup(t.Context(), "admin", accountPassword)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"orders", "billing"} {
		mailbox, err := svc.CreateMailbox(t.Context(), admin, address, "")
		if err != nil {
			t.Fatal(err)
		}
		if address == "orders" {
			if f.password, err = svc.CreateAppPassword(t.Context(), admin, mailbox.ID, "smtp", true, false); err != nil {
				t.Fatal(err)
			}
			if f.imapOnly, err = svc.CreateAppPassword(t.Context(), admin, mailbox.ID, "imap", false, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := New(context.Background(), svc, slog.New(slog.DiscardHandler), opts)
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { _ = server.Close() })
	f.addr = l.Addr().String()
	return f
}

func (f *fixture) dial() *smtp.Client {
	f.t.Helper()
	c, err := smtp.Dial(f.addr)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = c.Close() })
	return c
}

func (f *fixture) signIn(username, password string) (*smtp.Client, error) {
	f.t.Helper()
	c := f.dial()
	return c, c.Auth(sasl.NewPlainClient("", username, password))
}

// stored returns "envelope recipients|raw message" for each message of a mailbox.
func (f *fixture) stored(address string) []string {
	f.t.Helper()
	rows, err := f.db.Query(`
		SELECT msg.envelope_to || '|' || CAST(b.raw AS TEXT) FROM messages msg
		JOIN folders fo ON fo.id = msg.folder_id JOIN mailboxes m ON m.id = fo.mailbox_id
		JOIN blobs b ON b.id = msg.blob_id WHERE m.address = ? ORDER BY msg.uid`, address)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var all []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		all = append(all, s)
	}
	return all
}

func wantCode(t *testing.T, err error, code int) {
	t.Helper()
	var smtpErr *smtp.SMTPError
	if !errors.As(err, &smtpErr) || smtpErr.Code != code {
		t.Errorf("error = %v, want SMTP code %d", err, code)
	}
}

var defaultOptions = Options{Domain: "test.local", MaxMessageSize: 1 << 20, RequireAuth: true, InsecureAuth: true}

func TestDeliversToMailboxesBccAndCatchAll(t *testing.T) {
	f := start(t, false, defaultOptions)
	c, err := f.signIn("orders@test.local", f.password)
	if err != nil {
		t.Fatal(err)
	}
	// Dots at the start of a line and trailing spaces must survive.
	raw := "From: anyone@example.org\r\nTo: orders@test.local\r\nSubject: Hi\r\n\r\n.dot\r\n..two  \r\n"
	to := []string{"Orders@test.local", "billing@test.local", "unknown@example.org"}
	if err := c.SendMail("anyone@example.org", to, strings.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]string{
		"orders@test.local":  `["Orders@test.local"]|` + raw,
		"billing@test.local": `["billing@test.local"]|` + raw,
		"":                   `["unknown@example.org"]|` + raw,
	} {
		if got := f.stored(address); len(got) != 1 || got[0] != want {
			t.Errorf("mailbox %q = %q, want [%q]", address, got, want)
		}
	}
}

func TestMalformedMessageIsStored(t *testing.T) {
	f := start(t, false, defaultOptions)
	c, err := f.signIn("orders@test.local", f.password)
	if err != nil {
		t.Fatal(err)
	}
	raw := "this is not a header\r\nContent-Type: multipart/mixed\r\n\r\n--\r\n"
	if err := c.SendMail("", []string{"orders@test.local"}, strings.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	if got := f.stored("orders@test.local"); len(got) != 1 || !strings.HasSuffix(got[0], "|"+raw) {
		t.Errorf("stored = %q", got)
	}
}

func TestRejectsUnknownRecipients(t *testing.T) {
	f := start(t, true, defaultOptions)
	c, err := f.signIn("orders@test.local", f.password)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Mail("a@b.test", nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, c.Rcpt("unknown@example.org", nil), 550)
	if err := c.Rcpt("orders@test.local", nil); err != nil {
		t.Errorf("known recipient after a rejected one: %v", err)
	}
}

func TestAuthentication(t *testing.T) {
	f := start(t, false, defaultOptions)
	for name, login := range map[string][2]string{
		"wrong password":   {"orders@test.local", "wrong"},
		"IMAP password":    {"orders@test.local", f.imapOnly},
		"account password": {"orders@test.local", accountPassword},
		"account name":     {"admin", accountPassword},
		"other mailbox":    {"billing@test.local", f.password},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.signIn(login[0], login[1])
			wantCode(t, err, 535)
		})
	}
	wantCode(t, f.dial().Mail("a@b.test", nil), smtp.ErrAuthRequired.Code)
}

func TestAuthenticationCanBeTurnedOff(t *testing.T) {
	opts := defaultOptions
	opts.RequireAuth = false
	f := start(t, false, opts)
	if err := f.dial().SendMail("a@b.test", []string{"orders@test.local"}, strings.NewReader("Subject: x\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := f.stored("orders@test.local"); len(got) != 1 {
		t.Errorf("stored %d messages, want 1", len(got))
	}
}

func TestAuthenticationNeedsTLSWhenInsecureAuthIsOff(t *testing.T) {
	opts := defaultOptions
	opts.InsecureAuth = false
	f := start(t, false, opts)
	if ok, _ := f.dial().Extension("AUTH"); ok {
		t.Error("AUTH is offered without TLS")
	}
	if _, err := f.signIn("orders@test.local", f.password); err == nil {
		t.Error("sign-in without TLS succeeded")
	}
}

func TestStartTLSAllowsAuthentication(t *testing.T) {
	// httptest brings a certificate that is valid for 127.0.0.1.
	web := httptest.NewTLSServer(nil)
	defer web.Close()
	opts := defaultOptions
	opts.InsecureAuth = false
	opts.TLS = &tls.Config{Certificates: web.TLS.Certificates}
	f := start(t, false, opts)

	roots := x509.NewCertPool()
	roots.AddCert(web.Certificate())
	c, err := smtp.DialStartTLS(f.addr, &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Auth(sasl.NewPlainClient("", "orders@test.local", f.password)); err != nil {
		t.Errorf("sign-in after STARTTLS: %v", err)
	}
}

func TestMessageSizeLimit(t *testing.T) {
	opts := defaultOptions
	opts.MaxMessageSize = 1000
	f := start(t, false, opts)
	c, err := f.signIn("orders@test.local", f.password)
	if err != nil {
		t.Fatal(err)
	}
	big := bytes.NewReader(bytes.Repeat([]byte("0123456789012345678901234567890123456789\r\n"), 50))
	wantCode(t, c.SendMail("a@b.test", []string{"orders@test.local"}, big), 552)
	if got := f.stored("orders@test.local"); len(got) != 0 {
		t.Errorf("stored %d messages, want none", len(got))
	}
}
