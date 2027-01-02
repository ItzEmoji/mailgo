package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"github.com/itzemoji/mailgo/internal/store"
)

// FinishIntroduction stops showing the introduction on the first page.
func (s *Service) FinishIntroduction(ctx context.Context, user *store.User) error {
	return s.store.SetIntroDone(ctx, user.ID)
}

// SendTestEmail puts an email into a mailbox of the user. It takes the same way
// as an email that arrives over SMTP.
func (s *Service) SendTestEmail(ctx context.Context, user *store.User, mailboxID int64) error {
	mailbox, err := s.Mailbox(ctx, user, mailboxID)
	if err != nil {
		return err
	}
	from := "mailgo@" + s.domain
	raw := fmt.Sprintf("From: mailgo <%s>\r\nTo: <%s>\r\nSubject: Test email from mailgo\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+
		"Your mailbox works.\r\n\r\nEmails from your application appear here in the same way.\r\n",
		from, mailbox.Address, time.Now().Format(time.RFC1123Z), rand.Text(), s.domain)
	return s.Deliver(ctx, from, []string{mailbox.Address}, []byte(raw))
}
