// Package smtpd receives mail over SMTP. It never sends any.
package smtpd

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/itzemoji/mailgo/internal/service"
)

const (
	maxRecipients  = 1000
	commandTimeout = 5 * time.Minute
)

// Options configures the server.
type Options struct {
	Domain         string
	MaxMessageSize int64
	RequireAuth    bool
	InsecureAuth   bool        // allow authentication without TLS
	TLS            *tls.Config // enables STARTTLS, may be nil
}

// New creates an SMTP server. Canceling ctx aborts database work.
func New(ctx context.Context, svc *service.Service, log *slog.Logger, opts Options) *smtp.Server {
	s := smtp.NewServer(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) {
		return &session{
			ctx: ctx, service: svc, requireAuth: opts.RequireAuth,
			log: log.With("client", c.Conn().RemoteAddr().String()),
		}, nil
	}))
	s.Domain = opts.Domain
	s.MaxMessageBytes = opts.MaxMessageSize
	s.MaxRecipients = maxRecipients
	s.AllowInsecureAuth = opts.InsecureAuth
	s.TLSConfig = opts.TLS
	s.EnableSMTPUTF8 = true
	s.ReadTimeout, s.WriteTimeout = commandTimeout, commandTimeout
	s.ErrorLog = slog.NewLogLogger(log.Handler(), slog.LevelWarn)
	return s
}

type session struct {
	ctx         context.Context
	service     *service.Service
	log         *slog.Logger
	requireAuth bool
	signedIn    bool
	from        string
	recipients  []string
}

func (s *session) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *session) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(identity, username, password string) error {
		if identity != "" && identity != username {
			return smtp.ErrAuthFailed
		}
		_, err := s.service.SignInMailbox(s.ctx, username, password, service.ScopeSMTP)
		if errors.Is(err, service.ErrBadCredentials) {
			s.log.Warn("SMTP sign-in refused", "mailbox", username)
			return smtp.ErrAuthFailed
		} else if err != nil {
			return s.internalError("SMTP sign-in failed", err)
		}
		s.signedIn = true
		return nil
	}), nil
}

// Mail accepts every sender, because developers test with arbitrary senders.
func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	if s.requireAuth && !s.signedIn {
		return smtp.ErrAuthRequired
	}
	s.from = from
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if _, err := s.service.Route(s.ctx, to); errors.Is(err, service.ErrUnknownRecipient) {
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "No such mailbox here"}
	} else if err != nil {
		return s.internalError("look up recipient", err)
	}
	s.recipients = append(s.recipients, to)
	return nil
}

func (s *session) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err // too large, or the client is gone
	}
	if err := s.service.Deliver(s.ctx, s.from, s.recipients, raw); err != nil {
		return s.internalError("store message", err)
	}
	s.log.Info("message received", "recipients", len(s.recipients), "bytes", len(raw))
	return nil
}

func (s *session) Reset() { s.from, s.recipients = "", nil }

func (s *session) Logout() error { return nil }

func (s *session) internalError(action string, err error) error {
	s.log.Error(action, "error", err)
	return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Internal error, see the mailgo log"}
}
