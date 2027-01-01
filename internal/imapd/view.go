package imapd

import (
	"slices"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"github.com/itzemoji/mailgo/internal/store"
)

// view is the selected folder exactly as the client knows it. The position of
// a message is its sequence number minus one. The view changes only when the
// client is told about it, so sequence numbers always mean the same on both
// sides, no matter what other clients or the web UI do.
type view struct {
	folder   *store.FolderState
	messages []store.MessageState
	readOnly bool
	stale    bool        // the folder may have changed since the last update
	saved    imap.UIDSet // the last search result, for the marker "$"
}

// update tells the client how the folder has changed.
func (v *view) update(w *imapserver.UpdateWriter, current []store.MessageState, allowExpunge bool) error {
	byUID := make(map[uint32]store.MessageState, len(current))
	for _, m := range current {
		byUID[m.UID] = m
	}
	v.stale = false
	for i := len(v.messages) - 1; i >= 0; i-- { // from the end, so that the other numbers stay valid
		if _, ok := byUID[v.messages[i].UID]; ok {
			continue
		}
		if !allowExpunge {
			v.stale = true // try again after the next command
			continue
		}
		v.messages = slices.Delete(v.messages, i, i+1)
		if err := w.WriteExpunge(uint32(i + 1)); err != nil {
			return err
		}
	}
	for i := range v.messages {
		m, ok := byUID[v.messages[i].UID]
		if !ok || sameFlags(m.Flags, v.messages[i].Flags) {
			continue
		}
		v.messages[i].Flags = m.Flags
		if err := w.WriteMessageFlags(uint32(i+1), imap.UID(m.UID), clientFlags(m.Flags)); err != nil {
			return err
		}
	}
	// UIDs only grow, so new messages are the ones after the last known UID.
	known := len(v.messages)
	last := uint32(0)
	if known > 0 {
		last = v.messages[known-1].UID
	}
	for _, m := range current {
		if m.UID > last {
			v.messages = append(v.messages, m)
		}
	}
	if len(v.messages) > known {
		return w.WriteNumMessages(uint32(len(v.messages)))
	}
	return nil
}

// find returns the positions of the messages in a number set.
func (v *view) find(set imap.NumSet) []int {
	contains := v.matcher(set)
	var found []int
	for i, m := range v.messages {
		if contains(uint32(i+1), m.UID) {
			found = append(found, i)
		}
	}
	return found
}

// matcher returns a function that checks the sequence number or the UID of a
// message. In a set, 0 stands for "*", the last message.
func (v *view) matcher(set imap.NumSet) func(seq, uid uint32) bool {
	if imap.IsSearchRes(set) {
		return func(_, uid uint32) bool { return v.saved.Contains(imap.UID(uid)) }
	}
	type span struct{ start, stop uint32 }
	var spans []span
	add := func(start, stop, last uint32) {
		if start == 0 {
			start = last
		}
		if stop == 0 {
			stop = last
		}
		spans = append(spans, span{min(start, stop), max(start, stop)})
	}
	inSpans := func(n uint32) bool {
		return slices.ContainsFunc(spans, func(s span) bool { return s.start <= n && n <= s.stop })
	}
	switch set := set.(type) {
	case imap.SeqSet:
		for _, r := range set {
			add(r.Start, r.Stop, uint32(len(v.messages)))
		}
		return func(seq, _ uint32) bool { return inSpans(seq) }
	case imap.UIDSet:
		last := uint32(0)
		if n := len(v.messages); n > 0 {
			last = v.messages[n-1].UID
		}
		for _, r := range set {
			add(uint32(r.Start), uint32(r.Stop), last)
		}
		return func(_, uid uint32) bool { return inSpans(uid) }
	}
	return func(_, _ uint32) bool { return false }
}

func (v *view) uids(positions []int) []uint32 {
	uids := make([]uint32, len(positions))
	for i, p := range positions {
		uids[i] = v.messages[p].UID
	}
	return uids
}

// remove drops messages from the view and reports each one to the client.
func (v *view) remove(uids []uint32, report func(seq uint32) error) error {
	for i := len(v.messages) - 1; i >= 0; i-- {
		if !slices.Contains(uids, v.messages[i].UID) {
			continue
		}
		v.messages = slices.Delete(v.messages, i, i+1)
		if err := report(uint32(i + 1)); err != nil {
			return err
		}
	}
	return nil
}
