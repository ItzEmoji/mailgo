package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/itzemoji/mailgo/internal/message"
	"github.com/itzemoji/mailgo/internal/store"
)

// ErrUnknownRecipient means that no mailbox has this address and that unknown
// recipients are rejected.
var ErrUnknownRecipient = errors.New("no such mailbox")

// Route returns the ID of the mailbox that receives mail for an address. With
// the setting "capture", that is the catch-all store for unknown addresses.
func (s *Service) Route(ctx context.Context, address string) (int64, error) {
	id, err := s.store.MailboxIDByAddress(ctx, address)
	if !errors.Is(err, store.ErrNotFound) {
		return id, err
	}
	if s.rejectUnknown {
		return 0, ErrUnknownRecipient
	}
	return s.store.CatchAllID(ctx)
}

// Deliver stores a message for all envelope recipients. Each mailbox gets one
// copy, which lists only its own envelope recipients. This is where BCC
// recipients become visible without revealing them to other users.
func (s *Service) Deliver(ctx context.Context, from string, recipients []string, raw []byte) error {
	var deliveries []store.Delivery
	for _, recipient := range recipients {
		id, err := s.Route(ctx, recipient)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(deliveries, func(d store.Delivery) bool { return d.MailboxID == id })
		if i < 0 {
			deliveries = append(deliveries, store.Delivery{MailboxID: id})
			i = len(deliveries) - 1
		}
		deliveries[i].Recipients = append(deliveries[i].Recipients, recipient)
	}
	if len(deliveries) == 0 {
		return errors.New("a message needs at least one recipient")
	}
	m := newMessage(raw, time.Now())
	m.EnvelopeFrom = from
	if err := s.store.Deliver(ctx, m, deliveries); err != nil {
		return err
	}
	for _, d := range deliveries {
		s.publish(d.MailboxID)
	}
	return nil
}

func newMessage(raw []byte, receivedAt time.Time) store.NewMessage {
	parsed := message.Parse(raw)
	return store.NewMessage{
		Raw: raw, ReceivedAt: receivedAt,
		Sender: parsed.From, Recipients: parsed.To, Subject: parsed.Subject,
		HasAttachments: len(parsed.Attachments) > 0,
	}
}
