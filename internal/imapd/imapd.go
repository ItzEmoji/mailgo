// Package imapd serves mailboxes over IMAP. All go-imap types stay in here.
//
// The IMAP specification calls folders "mailboxes". In this package, a mailbox
// is always the mailgo mailbox, and a folder is what a client selects.
package imapd

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"math"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

const delimiter = '/'

// Options configures the server.
type Options struct {
	MaxMessageSize int64
	InsecureAuth   bool        // allow authentication without TLS
	TLS            *tls.Config // enables STARTTLS, may be nil
}

// New creates an IMAP server. Canceling ctx aborts database work.
func New(ctx context.Context, svc *service.Service, log *slog.Logger, opts Options) *imapserver.Server {
	return imapserver.New(&imapserver.Options{
		NewSession: func(c *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return &session{
				ctx: ctx, service: svc, log: log.With("client", c.NetConn().RemoteAddr().String()),
				appendLimit: uint32(min(opts.MaxMessageSize, math.MaxUint32)),
			}, nil, nil
		},
		Caps: imap.CapSet{
			imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {},
			// Extensions that are part of IMAP4rev2, for clients that use IMAP4rev1.
			imap.CapNamespace: {}, imap.CapUIDPlus: {}, imap.CapESearch: {}, imap.CapSearchRes: {},
			imap.CapListExtended: {}, imap.CapListStatus: {}, imap.CapMove: {}, imap.CapStatusSize: {},
			imap.CapBinary: {}, imap.CapSpecialUse: {},
		},
		Logger:       slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		TLSConfig:    opts.TLS,
		InsecureAuth: opts.InsecureAuth,
	})
}

func no(code imap.ResponseCode, text string) error {
	return &imap.Error{Type: imap.StatusResponseTypeNo, Code: code, Text: text}
}

// imapError turns service errors into IMAP responses. go-imap logs all other
// errors and answers with a general failure.
func imapError(err error) error {
	var inputErr service.InputError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return no(imap.ResponseCodeNonExistent, "No such folder")
	case errors.Is(err, store.ErrExists):
		return no(imap.ResponseCodeAlreadyExists, "This folder already exists")
	case errors.As(err, &inputErr):
		return no(imap.ResponseCodeCannot, inputErr.Error())
	}
	return err
}

// destinationError tells the client that it may create a missing target folder.
func destinationError(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return no(imap.ResponseCodeTryCreate, "No such folder")
	}
	return err
}
