package imapd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

const accountPassword = "account password"

type fixture struct {
	t         *testing.T
	dir       string
	service   *service.Service
	admin     *store.User
	mailboxID int64
	password  string
	addr      string
	stop      func()
}

func start(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir()}
	f.run()
	var err error
	if f.admin, err = f.service.Setup(t.Context(), "admin", accountPassword); err != nil {
		t.Fatal(err)
	}
	mailbox, err := f.service.CreateMailbox(t.Context(), f.admin, "orders", "")
	if err != nil {
		t.Fatal(err)
	}
	f.mailboxID = mailbox.ID
	if f.password, err = f.service.CreateAppPassword(t.Context(), f.admin, mailbox.ID, "imap", false, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.stop() })
	return f
}

// run starts a server on the data directory. Call stop first to restart it.
func (f *fixture) run() {
	f.t.Helper()
	st, err := store.Open(f.t.Context(), f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	f.service = service.New(st, "test.local", false)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		f.t.Fatal(err)
	}
	server := New(context.Background(), f.service, slog.New(slog.DiscardHandler), Options{MaxMessageSize: 1 << 20, InsecureAuth: true})
	go func() { _ = server.Serve(l) }()
	f.addr = l.Addr().String()
	f.stop = func() { _ = server.Close(); _ = st.Close() }
}

func (f *fixture) deliver(subject string) {
	f.t.Helper()
	raw := fmt.Sprintf("From: app@example.org\r\nTo: orders@test.local\r\nSubject: %s\r\n\r\nbody of %s\r\n", subject, subject)
	if err := f.service.Deliver(f.t.Context(), "app@example.org", []string{"orders@test.local"}, []byte(raw)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) connect(options *imapclient.Options) *imapclient.Client {
	f.t.Helper()
	c, err := imapclient.DialInsecure(f.addr, options)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = c.Close() })
	return c
}

func (f *fixture) signIn(options *imapclient.Options) *imapclient.Client {
	f.t.Helper()
	c := f.connect(options)
	must(f.t, c.Login("orders@test.local", f.password).Wait())
	return c
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func selectFolder(t *testing.T, c *imapclient.Client, name string) *imap.SelectData {
	t.Helper()
	data, err := c.Select(name, nil).Wait()
	must(t, err)
	return data
}

func searchUIDs(t *testing.T, c *imapclient.Client, criteria *imap.SearchCriteria) []imap.UID {
	t.Helper()
	data, err := c.UIDSearch(criteria, nil).Wait()
	must(t, err)
	return data.AllUIDs()
}

func storeFlags(t *testing.T, c *imapclient.Client, uid imap.UID, op imap.StoreFlagsOp, flags ...imap.Flag) {
	t.Helper()
	must(t, c.Store(imap.UIDSetNum(uid), &imap.StoreFlags{Op: op, Flags: flags, Silent: true}, nil).Close())
}

func wantUIDs(t *testing.T, got []imap.UID, want ...imap.UID) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("UIDs = %v, want %v", got, want)
	}
}

func TestSignIn(t *testing.T) {
	f := start(t)
	smtpOnly, err := f.service.CreateAppPassword(t.Context(), f.admin, f.mailboxID, "smtp", true, false)
	must(t, err)
	for name, login := range map[string][2]string{
		"wrong password":   {"orders@test.local", "wrong"},
		"SMTP password":    {"orders@test.local", smtpOnly},
		"account password": {"orders@test.local", accountPassword},
		"account name":     {"admin", accountPassword},
	} {
		var imapErr *imap.Error
		err := f.connect(nil).Login(login[0], login[1]).Wait()
		if !errors.As(err, &imapErr) || imapErr.Code != imap.ResponseCodeAuthenticationFailed {
			t.Errorf("%s: error = %v, want AUTHENTICATIONFAILED", name, err)
		}
	}
	f.signIn(nil)
}

func TestFolders(t *testing.T) {
	f := start(t)
	c := f.signIn(nil)
	list := func() []string {
		t.Helper()
		folders, err := c.List("", "*", nil).Collect()
		must(t, err)
		var names []string
		for _, folder := range folders {
			names = append(names, folder.Mailbox)
			if folder.Mailbox == "Sent" && !slices.Contains(folder.Attrs, imap.MailboxAttrSent) {
				t.Errorf("Sent has attributes %v", folder.Attrs)
			}
		}
		return names
	}
	if got, want := list(), []string{"Drafts", "INBOX", "Junk", "Sent", "Trash"}; !slices.Equal(got, want) {
		t.Errorf("folders = %v, want %v", got, want)
	}
	must(t, c.Create("Projects/Größe", nil).Wait())
	must(t, c.Rename("Projects", "Work", nil).Wait())
	if got := list(); !slices.Contains(got, "Work/Größe") || slices.Contains(got, "Projects") {
		t.Errorf("folders after renaming = %v", got)
	}
	before, err := c.Status("Work/Größe", &imap.StatusOptions{UIDValidity: true}).Wait()
	must(t, err)
	must(t, c.Delete("Work/Größe").Wait())
	must(t, c.Create("Work/Größe", nil).Wait())
	after, err := c.Status("Work/Größe", &imap.StatusOptions{UIDValidity: true}).Wait()
	must(t, err)
	if after.UIDValidity <= before.UIDValidity {
		t.Errorf("UIDVALIDITY of the new folder = %d, want more than %d", after.UIDValidity, before.UIDValidity)
	}
	for name, err := range map[string]error{
		"delete INBOX": c.Delete("inbox").Wait(), "create existing": c.Create("Sent", nil).Wait(),
		"select missing": func() error { _, err := c.Select("Nope", nil).Wait(); return err }(),
	} {
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestFetchKeepsTheMessageAndMarksItAsRead(t *testing.T) {
	f := start(t)
	f.deliver("one")
	c := f.signIn(nil)
	if data := selectFolder(t, c, "inbox"); data.NumMessages != 1 {
		t.Fatalf("messages = %d, want 1", data.NumMessages)
	}
	section := &imap.FetchItemBodySection{}
	messages, err := c.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{
		UID: true, Flags: true, Envelope: true, RFC822Size: true, InternalDate: true,
		BodyStructure: &imap.FetchItemBodyStructure{}, BodySection: []*imap.FetchItemBodySection{section},
	}).Collect()
	must(t, err)
	want := "From: app@example.org\r\nTo: orders@test.local\r\nSubject: one\r\n\r\nbody of one\r\n"
	if len(messages) != 1 || string(messages[0].FindBodySection(section)) != want {
		t.Fatalf("fetched %+v", messages)
	}
	m := messages[0]
	if m.Envelope.Subject != "one" || m.RFC822Size != int64(len(want)) || m.UID != 1 || !slices.Contains(m.Flags, imap.FlagSeen) {
		t.Errorf("fetched %+v", m)
	}
	infos, _, err := f.service.SearchMessages(t.Context(), f.admin, f.mailboxID, store.Inbox, "", 10, 0)
	must(t, err)
	if !infos[0].Seen {
		t.Error("the web UI still shows the message as unread")
	}
}

func TestMalformedMessagesCanBeFetched(t *testing.T) {
	f := start(t)
	raws := []string{"", "no header at all", "\x00\xff\r\n\r\n\x80", "Content-Type: multipart/mixed\r\n\r\nx", "Content-Type: ;;\r\nSubject: =?x?y?z?=\r\n\r\nx",
		"Content-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: message/rfc822\r\n\r\nContent-Type: multipart/mixed\r\n\r\n\r\n--x--\r\n"}
	for _, raw := range raws {
		must(t, f.service.Deliver(t.Context(), "", []string{"orders@test.local"}, []byte(raw)))
	}
	c := f.signIn(nil)
	selectFolder(t, c, "INBOX")
	section := &imap.FetchItemBodySection{Peek: true}
	messages, err := c.Fetch(imap.SeqSet{{Start: 1, Stop: 0}}, &imap.FetchOptions{
		Envelope: true, BodyStructure: &imap.FetchItemBodyStructure{Extended: true}, BodySection: []*imap.FetchItemBodySection{section},
	}).Collect()
	must(t, err)
	if len(messages) != len(raws) {
		t.Fatalf("fetched %d messages, want %d", len(messages), len(raws))
	}
	for i, m := range messages {
		if got := string(m.FindBodySection(section)); got != raws[i] {
			t.Errorf("message %d = %q, want %q", i, got, raws[i])
		}
	}
	_, err = c.Search(&imap.SearchCriteria{Text: []string{"x"}}, nil).Wait()
	must(t, err)
}

func TestAppendCopyMoveExpunge(t *testing.T) {
	f := start(t)
	for _, subject := range []string{"one", "two", "three"} {
		f.deliver(subject)
	}
	c := f.signIn(nil)
	selectFolder(t, c, "INBOX")

	raw := []byte("Subject: draft\r\n\r\ntext")
	cmd := c.Append("Drafts", int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagDraft}})
	_, err := cmd.Write(raw)
	must(t, err)
	must(t, cmd.Close())
	appended, err := cmd.Wait()
	must(t, err)
	if appended.UID != 1 {
		t.Errorf("UID of the appended message = %d, want 1", appended.UID)
	}

	copied, err := c.Copy(imap.UIDSetNum(1), "Sent").Wait()
	must(t, err)
	if nums, _ := copied.DestUIDs.Nums(); !slices.Equal(nums, []imap.UID{1}) {
		t.Errorf("UIDs of the copy = %v, want [1]", nums)
	}
	_, err = c.Move(imap.UIDSetNum(2), "Trash").Wait()
	must(t, err)
	wantUIDs(t, searchUIDs(t, c, &imap.SearchCriteria{}), 1, 3)

	storeFlags(t, c, 1, imap.StoreFlagsAdd, imap.FlagDeleted)
	must(t, c.Expunge().Close())
	wantUIDs(t, searchUIDs(t, c, &imap.SearchCriteria{}), 3)
	f.deliver("four")
	must(t, c.Noop().Wait())
	wantUIDs(t, searchUIDs(t, c, &imap.SearchCriteria{}), 3, 4)

	for folder, want := range map[string]uint32{"Sent": 1, "Trash": 1, "Drafts": 1, "INBOX": 2} {
		status, err := c.Status(folder, &imap.StatusOptions{NumMessages: true}).Wait()
		must(t, err)
		if *status.NumMessages != want {
			t.Errorf("%s has %d messages, want %d", folder, *status.NumMessages, want)
		}
	}
}

func TestSearch(t *testing.T) {
	f := start(t)
	for _, subject := range []string{"one", "two", "three"} {
		f.deliver(subject)
	}
	c := f.signIn(nil)
	selectFolder(t, c, "INBOX")
	storeFlags(t, c, 2, imap.StoreFlagsAdd, imap.FlagSeen, "$Custom")

	today := time.Now().UTC().Truncate(24 * time.Hour)
	header := func(key, value string) imap.SearchCriteria {
		return imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: key, Value: value}}}
	}
	tests := []struct {
		name     string
		criteria imap.SearchCriteria
		want     []imap.UID
	}{
		{"all", imap.SearchCriteria{}, []imap.UID{1, 2, 3}},
		{"unseen", imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}, []imap.UID{1, 3}},
		{"keyword", imap.SearchCriteria{Flag: []imap.Flag{"$custom"}}, []imap.UID{2}},
		{"subject", header("Subject", "TWO"), []imap.UID{2}},
		{"body", imap.SearchCriteria{Body: []string{"of three"}}, []imap.UID{3}},
		{"text in header", imap.SearchCriteria{Text: []string{"app@example.org"}}, []imap.UID{1, 2, 3}},
		{"body does not include headers", imap.SearchCriteria{Body: []string{"app@example.org"}}, nil},
		{"not", imap.SearchCriteria{Not: []imap.SearchCriteria{header("Subject", "two")}}, []imap.UID{1, 3}},
		{"or", imap.SearchCriteria{Or: [][2]imap.SearchCriteria{{header("Subject", "one"), header("Subject", "three")}}}, []imap.UID{1, 3}},
		{"UID range to the end", imap.SearchCriteria{UID: []imap.UIDSet{{{Start: 3, Stop: 0}}}}, []imap.UID{3}},
		{"before yesterday", imap.SearchCriteria{Before: today.AddDate(0, 0, -1)}, nil},
		{"since yesterday", imap.SearchCriteria{Since: today.AddDate(0, 0, -1)}, []imap.UID{1, 2, 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { wantUIDs(t, searchUIDs(t, c, &tt.criteria), tt.want...) })
	}
}

func TestReadOnlyFolderCannotBeChanged(t *testing.T) {
	f := start(t)
	f.deliver("one")
	c := f.signIn(nil)
	_, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
	must(t, err)
	if c.Store(imap.SeqSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close() == nil {
		t.Error("STORE succeeded")
	}
	if c.Expunge().Close() == nil {
		t.Error("EXPUNGE succeeded")
	}
	if _, err := c.Move(imap.SeqSetNum(1), "Trash").Wait(); err == nil {
		t.Error("MOVE succeeded")
	}
	_, err = c.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{{}}}).Collect()
	must(t, err)
	wantUIDs(t, searchUIDs(t, c, &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}), 1)
}

func TestUIDsSurviveARestart(t *testing.T) {
	f := start(t)
	f.deliver("one")
	f.deliver("two")
	c := f.signIn(nil)
	before := selectFolder(t, c, "INBOX")
	storeFlags(t, c, 2, imap.StoreFlagsAdd, imap.FlagDeleted)
	must(t, c.Expunge().Close()) // the highest UID must not be used again
	f.stop()
	f.run()
	f.deliver("three")
	c = f.signIn(nil)
	after := selectFolder(t, c, "INBOX")
	if after.UIDValidity != before.UIDValidity || after.UIDNext != 4 {
		t.Errorf("UIDVALIDITY %d -> %d, UIDNEXT %d, want the same and 4", before.UIDValidity, after.UIDValidity, after.UIDNext)
	}
	wantUIDs(t, searchUIDs(t, c, &imap.SearchCriteria{}), 1, 3)
}

func TestIdleReportsChangesFromTheWebUI(t *testing.T) {
	f := start(t)
	f.deliver("one")
	f.deliver("two")
	updates := make(chan string, 10)
	c := f.signIn(&imapclient.Options{UnilateralDataHandler: &imapclient.UnilateralDataHandler{
		Expunge: func(seq uint32) { updates <- fmt.Sprintf("expunge %d", seq) },
		Mailbox: func(data *imapclient.UnilateralDataMailbox) {
			if data.NumMessages != nil {
				updates <- fmt.Sprintf("exists %d", *data.NumMessages)
			}
		},
		Fetch: func(msg *imapclient.FetchMessageData) {
			if data, err := msg.Collect(); err == nil {
				updates <- fmt.Sprintf("fetch %d %v", data.SeqNum, data.Flags)
			}
		},
	}})
	selectFolder(t, c, "INBOX")
	idle, err := c.Idle()
	must(t, err)
	next := func(want string) {
		t.Helper()
		select {
		case got := <-updates:
			if got != want {
				t.Errorf("update = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no update, want %q", want)
		}
	}
	infos, _, err := f.service.SearchMessages(t.Context(), f.admin, f.mailboxID, store.Inbox, "", 10, 0)
	must(t, err)
	newest, oldest := infos[0].ID, infos[1].ID
	must(t, f.service.SetSeen(t.Context(), f.admin, f.mailboxID, newest, true))
	next(`fetch 2 [\Seen]`)
	must(t, f.service.DeleteMessage(t.Context(), f.admin, f.mailboxID, oldest))
	next("expunge 1")
	f.deliver("three")
	next("exists 2")
	must(t, idle.Close())
	must(t, idle.Wait())
}

// Sequence numbers must keep their meaning until the client knows better.
func TestConcurrentExpungeKeepsSequenceNumbers(t *testing.T) {
	f := start(t)
	for _, subject := range []string{"one", "two", "three"} {
		f.deliver(subject)
	}
	first, second := f.signIn(nil), f.signIn(nil)
	selectFolder(t, first, "INBOX")
	selectFolder(t, second, "INBOX")
	storeFlags(t, second, 1, imap.StoreFlagsAdd, imap.FlagDeleted)
	must(t, second.Expunge().Close())

	subject := func(seq uint32) string {
		t.Helper()
		messages, err := first.Fetch(imap.SeqSetNum(seq), &imap.FetchOptions{Envelope: true}).Collect()
		must(t, err)
		if len(messages) == 0 {
			return ""
		}
		return messages[0].Envelope.Subject
	}
	if got := subject(3); got != "three" {
		t.Errorf("message 3 before the client knows = %q, want three", got)
	}
	must(t, first.Noop().Wait()) // delivers the EXPUNGE
	if got := subject(2); got != "three" {
		t.Errorf("message 2 after the client knows = %q, want three", got)
	}
}
