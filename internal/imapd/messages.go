package imapd

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"slices"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-message/textproto"

	"github.com/itzemoji/mailgo/internal/store"
)

var errReadOnly = no(imap.ResponseCodeCannot, "This folder was opened read-only")

func (s *session) Fetch(w *imapserver.FetchWriter, set imap.NumSet, options *imap.FetchOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetch(w, s.view.find(set), options)
}

func (s *session) fetch(w *imapserver.FetchWriter, positions []int, options *imap.FetchOptions) error {
	v := s.view
	needsRaw := options.Envelope || options.BodyStructure != nil ||
		len(options.BodySection)+len(options.BinarySection)+len(options.BinarySectionSize) > 0
	marksSeen := !v.readOnly && (slices.ContainsFunc(options.BodySection, func(b *imap.FetchItemBodySection) bool { return !b.Peek }) ||
		slices.ContainsFunc(options.BinarySection, func(b *imap.FetchItemBinarySection) bool { return !b.Peek }))

	if marksSeen {
		unseen := slices.DeleteFunc(slices.Clone(positions), func(p int) bool { return slices.Contains(v.messages[p].Flags, flagSeen) })
		if len(unseen) > 0 {
			updated, err := s.access.UpdateFlags(s.ctx, v.folder, v.uids(unseen), flagUpdate(imap.StoreFlagsAdd, []string{flagSeen}))
			if err != nil {
				return err
			}
			if options.Flags { // otherwise the next poll reports the new flags
				v.setFlags(updated)
			}
		}
	}
	for _, p := range positions {
		m := v.messages[p]
		var raw []byte
		if needsRaw {
			var err error
			if raw, err = s.access.Raw(s.ctx, v.folder, m.UID); errors.Is(err, store.ErrNotFound) {
				continue // deleted by somebody else, the client learns it soon
			} else if err != nil {
				return err
			}
		}
		if err := writeMessage(w.CreateMessage(uint32(p+1)), m, raw, options); err != nil {
			return err
		}
	}
	return nil
}

func (v *view) setFlags(updated map[uint32][]string) {
	for i := range v.messages {
		if flags, ok := updated[v.messages[i].UID]; ok {
			v.messages[i].Flags = flags
		}
	}
}

func writeMessage(w *imapserver.FetchResponseWriter, m store.MessageState, raw []byte, options *imap.FetchOptions) error {
	w.WriteUID(imap.UID(m.UID))
	if options.Flags {
		w.WriteFlags(clientFlags(m.Flags))
	}
	if options.InternalDate {
		w.WriteInternalDate(m.ReceivedAt)
	}
	if options.RFC822Size {
		w.WriteRFC822Size(m.Size)
	}
	if options.Envelope {
		// For a malformed message, this is the envelope of the readable part.
		header, _ := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
		w.WriteEnvelope(imapserver.ExtractEnvelope(header))
	}
	if options.BodyStructure != nil {
		w.WriteBodyStructure(bodyStructure(raw))
	}
	for _, section := range options.BodySection {
		content := raw
		if section.Specifier != imap.PartSpecifierNone || len(section.Part) > 0 || section.Partial != nil {
			content = imapserver.ExtractBodySection(bytes.NewReader(raw), section)
		}
		if err := writeLiteral(w.WriteBodySection(section, int64(len(content))), content); err != nil {
			return err
		}
	}
	for _, section := range options.BinarySection {
		content := imapserver.ExtractBinarySection(bytes.NewReader(raw), section)
		if err := writeLiteral(w.WriteBinarySection(section, int64(len(content))), content); err != nil {
			return err
		}
	}
	for _, section := range options.BinarySectionSize {
		w.WriteBinarySectionSize(section, imapserver.ExtractBinarySectionSize(bytes.NewReader(raw), section))
	}
	return w.Close()
}

func writeLiteral(w io.WriteCloser, content []byte) error {
	_, err := w.Write(content)
	return errors.Join(err, w.Close())
}

func (s *session) Store(w *imapserver.FetchWriter, set imap.NumSet, change *imap.StoreFlags, _ *imap.StoreOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view.readOnly {
		return errReadOnly
	}
	positions := s.view.find(set)
	updated, err := s.access.UpdateFlags(s.ctx, s.view.folder, s.view.uids(positions), flagUpdate(change.Op, storedFlags(change.Flags)))
	if err != nil {
		return err
	}
	s.view.setFlags(updated)
	if change.Silent {
		return nil
	}
	return s.fetch(w, positions, &imap.FetchOptions{Flags: true})
}

func (s *session) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view.readOnly {
		return errReadOnly
	}
	set := imap.UIDSet{{Start: 1, Stop: 0}} // all messages that the client knows
	if uids != nil {
		set = *uids
	}
	deleted, err := s.access.Expunge(s.ctx, s.view.folder, s.view.uids(s.view.find(set)))
	if err != nil {
		return err
	}
	return s.view.remove(deleted, w.WriteExpunge)
}

func (s *session) Copy(set imap.NumSet, dest string) (*imap.CopyData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, _, err := s.copy(set, dest, false)
	return data, err
}

func (s *session) Move(w *imapserver.MoveWriter, set imap.NumSet, dest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view.readOnly {
		return errReadOnly
	}
	data, moved, err := s.copy(set, dest, true)
	if err != nil {
		return err
	}
	if data != nil {
		if err := w.WriteCopyData(data); err != nil {
			return err
		}
	}
	return s.view.remove(moved, w.WriteExpunge)
}

// copy returns no data if nothing was copied.
func (s *session) copy(set imap.NumSet, dest string, move bool) (*imap.CopyData, []uint32, error) {
	target, err := s.access.Folder(s.ctx, folderName(dest))
	if err != nil {
		return nil, nil, destinationError(err)
	}
	pairs, err := s.access.Copy(s.ctx, s.view.folder, s.view.uids(s.view.find(set)), target, move)
	if err != nil || len(pairs) == 0 {
		return nil, nil, destinationError(err)
	}
	data := &imap.CopyData{UIDValidity: target.UIDValidity}
	var sources []uint32
	for _, p := range pairs {
		data.SourceUIDs.AddNum(imap.UID(p.Source))
		data.DestUIDs.AddNum(imap.UID(p.Dest))
		sources = append(sources, p.Source)
	}
	return data, sources, nil
}
