package imapd

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"

	"github.com/itzemoji/mailgo/internal/store"
)

func (s *session) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.view
	data := &imap.SearchData{}
	var seqs imap.SeqSet
	var uids imap.UIDSet
	for i, state := range v.messages {
		c := &candidate{session: s, seq: uint32(i + 1), state: state}
		matches := c.matches(criteria)
		if errors.Is(c.err, store.ErrNotFound) {
			continue
		} else if c.err != nil {
			return nil, c.err
		}
		if !matches {
			continue
		}
		number := c.seq
		if kind == imapserver.NumKindUID {
			number = state.UID
		}
		seqs.AddNum(c.seq)
		uids.AddNum(imap.UID(state.UID))
		if data.Count == 0 {
			data.Min = number
		}
		data.Max = number
		data.Count++
	}
	data.All = seqs
	if kind == imapserver.NumKindUID {
		data.All = uids
	}
	if options.ReturnSave {
		v.saved = uids
	}
	return data, nil
}

// candidate checks one message. It loads the content only if a criterion needs it.
type candidate struct {
	session *session
	seq     uint32
	state   store.MessageState
	raw     []byte
	err     error
}

func (c *candidate) entity() *message.Entity {
	if c.raw == nil && c.err == nil {
		c.raw, c.err = c.session.access.Raw(c.session.ctx, c.session.view.folder, c.state.UID)
	}
	entity, _ := message.Read(bytes.NewReader(c.raw))
	if entity == nil { // malformed: search the raw text instead
		entity, _ = message.New(message.Header{}, bytes.NewReader(c.raw))
	}
	return entity
}

func (c *candidate) matches(criteria *imap.SearchCriteria) bool {
	v := c.session.view
	hasFlag := func(f imap.Flag) bool { return slices.Contains(c.state.Flags, strings.ToLower(string(f))) }
	lacksNumber := func(set imap.NumSet) bool { return !v.matcher(set)(c.seq, c.state.UID) }

	// The cheap checks come first.
	if slices.ContainsFunc(criteria.SeqNum, func(set imap.SeqSet) bool { return lacksNumber(set) }) ||
		slices.ContainsFunc(criteria.UID, func(set imap.UIDSet) bool { return lacksNumber(set) }) ||
		slices.ContainsFunc(criteria.Flag, func(f imap.Flag) bool { return !hasFlag(f) }) ||
		slices.ContainsFunc(criteria.NotFlag, hasFlag) ||
		!inDateRange(c.state.ReceivedAt, criteria.Since, criteria.Before) ||
		criteria.Larger != 0 && c.state.Size <= criteria.Larger ||
		criteria.Smaller != 0 && c.state.Size >= criteria.Smaller {
		return false
	}
	for i := range criteria.Not {
		if c.matches(&criteria.Not[i]) {
			return false
		}
	}
	for i := range criteria.Or {
		if !c.matches(&criteria.Or[i][0]) && !c.matches(&criteria.Or[i][1]) {
			return false
		}
	}
	for _, field := range criteria.Header {
		header := c.entity().Header
		if !fieldsContain(header.FieldsByKey(field.Key), field.Value) {
			return false
		}
	}
	if !criteria.SentSince.IsZero() || !criteria.SentBefore.IsZero() {
		header := mail.Header{Header: c.entity().Header}
		sent, err := header.Date()
		if err != nil || !inDateRange(sent, criteria.SentSince, criteria.SentBefore) {
			return false
		}
	}
	return !slices.ContainsFunc(criteria.Text, func(text string) bool { return !contains(c.entity(), text, true) }) &&
		!slices.ContainsFunc(criteria.Body, func(text string) bool { return !contains(c.entity(), text, false) })
}

// inDateRange compares dates without time and time zone, as IMAP requires.
func inDateRange(t, since, before time.Time) bool {
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return (since.IsZero() || !day.Before(since)) && (before.IsZero() || day.Before(before))
}

func fieldsContain(fields message.HeaderFields, text string) bool {
	text = strings.ToLower(text)
	for fields.Next() {
		value, err := fields.Text()
		if err != nil {
			value = fields.Value()
		}
		if strings.Contains(strings.ToLower(value), text) {
			return true
		}
	}
	return false
}

func contains(entity *message.Entity, text string, includeHeaders bool) bool {
	found := false
	_ = entity.Walk(func(_ []int, part *message.Entity, err error) error {
		if part == nil {
			return err
		}
		if includeHeaders && fieldsContain(part.Header.Fields(), text) {
			found = true
			return io.EOF // stops the walk
		}
		mediaType, _, typeErr := part.Header.ContentType()
		if part.MultipartReader() != nil || typeErr == nil && !strings.HasPrefix(mediaType, "text/") && mediaType != "message/rfc822" {
			return nil
		}
		body, _ := io.ReadAll(part.Body)
		if strings.Contains(strings.ToLower(string(body)), strings.ToLower(text)) {
			found = true
			return io.EOF
		}
		return nil
	})
	return found
}
