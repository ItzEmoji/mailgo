package imapd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

type session struct {
	ctx         context.Context
	service     *service.Service
	log         *slog.Logger
	appendLimit uint32

	// go-imap can still run Idle while it closes the session.
	mu      sync.Mutex
	access  *service.FolderAccess // nil before sign-in
	changes <-chan struct{}
	cancel  func()
	view    *view // nil unless a folder is selected
}

var (
	_ imapserver.SessionIMAP4rev2   = (*session)(nil)
	_ imapserver.SessionAppendLimit = (*session)(nil)
)

func (s *session) AppendLimit() uint32 { return s.appendLimit }

func (s *session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view = nil
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

func (s *session) Login(username, password string) error {
	access, err := s.service.OpenMailbox(s.ctx, username, password)
	if errors.Is(err, service.ErrBadCredentials) {
		s.log.Warn("IMAP sign-in refused", "mailbox", username)
		return imapserver.ErrAuthFailed
	} else if err != nil {
		return err
	}
	s.access = access
	s.changes, s.cancel = access.Subscribe()
	return nil
}

func (s *session) Namespace() (*imap.NamespaceData, error) {
	return &imap.NamespaceData{Personal: []imap.NamespaceDescriptor{{Delim: delimiter}}}, nil
}

// folderName treats INBOX in any case as the same folder.
func folderName(name string) string {
	if strings.EqualFold(name, store.Inbox) {
		return store.Inbox
	}
	return name
}

func (s *session) Create(name string, _ *imap.CreateOptions) error {
	// A trailing delimiter only announces that folders will follow below it.
	return imapError(s.access.Create(s.ctx, folderName(strings.TrimSuffix(name, string(delimiter)))))
}

func (s *session) Delete(name string) error {
	return imapError(s.access.Delete(s.ctx, folderName(name)))
}

func (s *session) Rename(name, newName string, _ *imap.RenameOptions) error {
	return imapError(s.access.Rename(s.ctx, folderName(name), folderName(newName)))
}

func (s *session) Subscribe(name string) error {
	return imapError(s.access.SetSubscribed(s.ctx, folderName(name), true))
}

func (s *session) Unsubscribe(name string) error {
	return imapError(s.access.SetSubscribed(s.ctx, folderName(name), false))
}

func (s *session) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	if len(patterns) == 0 { // the client asks only for the delimiter
		return w.WriteList(&imap.ListData{Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect}, Delim: delimiter})
	}
	folders, err := s.access.Folders(s.ctx)
	if err != nil {
		return err
	}
	for _, f := range folders {
		matches := slices.ContainsFunc(patterns, func(p string) bool {
			return imapserver.MatchList(f.Name, delimiter, ref, p) ||
				f.Name == store.Inbox && imapserver.MatchList(f.Name, delimiter, strings.ToUpper(ref), strings.ToUpper(p))
		})
		if !matches || options.SelectSubscribed && !f.Subscribed || options.SelectSpecialUse && f.SpecialUse == "" {
			continue
		}
		data := &imap.ListData{Mailbox: f.Name, Delim: delimiter}
		if f.SpecialUse != "" {
			data.Attrs = append(data.Attrs, imap.MailboxAttr(f.SpecialUse))
		}
		if f.Subscribed && (options.SelectSubscribed || options.ReturnSubscribed) {
			data.Attrs = append(data.Attrs, imap.MailboxAttrSubscribed)
		}
		if options.ReturnChildren {
			attr := imap.MailboxAttrHasNoChildren
			if slices.ContainsFunc(folders, func(c *store.FolderState) bool { return strings.HasPrefix(c.Name, f.Name+string(delimiter)) }) {
				attr = imap.MailboxAttrHasChildren
			}
			data.Attrs = append(data.Attrs, attr)
		}
		if options.ReturnStatus != nil {
			if data.Status, err = s.status(f, options.ReturnStatus); err != nil {
				return err
			}
		}
		if err := w.WriteList(data); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) Status(name string, options *imap.StatusOptions) (*imap.StatusData, error) {
	folder, err := s.access.Folder(s.ctx, folderName(name))
	if err != nil {
		return nil, imapError(err)
	}
	return s.status(folder, options)
}

func (s *session) status(f *store.FolderState, options *imap.StatusOptions) (*imap.StatusData, error) {
	messages, err := s.access.Messages(s.ctx, f)
	if err != nil {
		return nil, err
	}
	var unseen, deleted, recent uint32
	var size int64
	for _, m := range messages {
		size += m.Size
		if !slices.Contains(m.Flags, flagSeen) {
			unseen++
		}
		if slices.Contains(m.Flags, flagDeleted) {
			deleted++
		}
	}
	total := uint32(len(messages))
	data := &imap.StatusData{Mailbox: f.Name}
	if options.NumMessages {
		data.NumMessages = &total
	}
	if options.NumRecent {
		data.NumRecent = &recent
	}
	if options.NumUnseen {
		data.NumUnseen = &unseen
	}
	if options.NumDeleted {
		data.NumDeleted = &deleted
	}
	if options.Size {
		data.Size = &size
	}
	if options.UIDNext {
		data.UIDNext = imap.UID(f.UIDNext)
	}
	if options.UIDValidity {
		data.UIDValidity = f.UIDValidity
	}
	return data, nil
}

func (s *session) Append(name string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	folder, err := s.access.Folder(s.ctx, folderName(name))
	if err != nil {
		return nil, destinationError(err)
	}
	received := options.Time
	if received.IsZero() {
		received = time.Now()
	}
	uid, err := s.access.Append(s.ctx, folder, raw, storedFlags(options.Flags), received)
	if err != nil {
		return nil, destinationError(err)
	}
	return &imap.AppendData{UIDValidity: folder.UIDValidity, UID: imap.UID(uid)}, nil
}

func (s *session) Select(name string, options *imap.SelectOptions) (*imap.SelectData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.changes: // older than the state that is loaded now
	default:
	}
	folder, err := s.access.Folder(s.ctx, folderName(name))
	if err != nil {
		return nil, imapError(err)
	}
	messages, err := s.access.Messages(s.ctx, folder)
	if err != nil {
		return nil, err
	}
	s.view = &view{folder: folder, messages: messages, readOnly: options.ReadOnly}

	flags := slices.Clone(systemFlags)
	for _, m := range messages {
		for _, f := range clientFlags(m.Flags) {
			if !slices.Contains(flags, f) {
				flags = append(flags, f)
			}
		}
	}
	data := &imap.SelectData{
		Flags:          flags,
		PermanentFlags: append(slices.Clone(flags), imap.FlagWildcard),
		NumMessages:    uint32(len(messages)),
		UIDNext:        imap.UID(folder.UIDNext),
		UIDValidity:    folder.UIDValidity,
	}
	if options.ReadOnly {
		data.PermanentFlags = []imap.Flag{}
	}
	unseen := slices.IndexFunc(messages, func(m store.MessageState) bool { return !slices.Contains(m.Flags, flagSeen) })
	data.FirstUnseenSeqNum = uint32(unseen + 1)
	return data, nil
}

func (s *session) Unselect() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view = nil
	return nil
}

func (s *session) Poll(w *imapserver.UpdateWriter, allowExpunge bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view == nil {
		return nil
	}
	select {
	case <-s.changes:
		s.view.stale = true
	default:
	}
	if !s.view.stale {
		return nil
	}
	current, err := s.access.Messages(s.ctx, s.view.folder)
	if err != nil {
		return err
	}
	return s.view.update(w, current, allowExpunge)
}

func (s *session) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	for {
		if err := s.Poll(w, true); err != nil {
			return err
		}
		select {
		case <-stop:
			return nil
		case <-s.changes:
			s.mu.Lock()
			if s.view != nil {
				s.view.stale = true
			}
			s.mu.Unlock()
		}
	}
}
