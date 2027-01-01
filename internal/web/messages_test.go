package web

import (
	"bufio"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

const hostileMail = "From: Eve <eve@evil.test>\r\nTo: orders@test.local\r\nSubject: <script>alert(1)</script>\r\n" +
	"Content-Type: multipart/mixed; boundary=x\r\n\r\n" +
	"--x\r\nContent-Type: text/html\r\n\r\n<script>alert(2)</script><img src=\"cid:pic\"><img src=\"https://evil.test/p.png\">\r\n" +
	"--x\r\nContent-Type: image/png\r\nContent-ID: <pic>\r\nContent-Transfer-Encoding: base64\r\n\r\nAAAA\r\n" +
	"--x\r\nContent-Type: text/html; name=\"..\\\\x.html\"\r\nContent-Disposition: attachment\r\n\r\n<script>alert(3)</script>\r\n--x--\r\n"

// withMailbox returns a signed-in browser and the path of its mailbox.
func withMailbox(t *testing.T) (*browser, *service.Service, string) {
	t.Helper()
	base, svc := newServerWithService(t)
	b := newBrowser(t, base)
	b.setup()
	res, _ := b.post("/mailboxes", url.Values{"address": {"orders"}})
	return b, svc, strings.TrimSuffix(res.Request.URL.Path, "/settings")
}

func deliver(t *testing.T, svc *service.Service, to, raw string) {
	t.Helper()
	if err := svc.Deliver(t.Context(), "app@example.org", []string{to}, []byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func TestHostileMessage(t *testing.T) {
	b, svc, mailbox := withMailbox(t)
	deliver(t, svc, "orders@test.local", hostileMail)
	for _, path := range []string{mailbox, mailbox + "/messages/1", mailbox + "/messages/1?view=headers", mailbox + "/messages/1?view=raw"} {
		res, body := b.get(path)
		if res.StatusCode != http.StatusOK || strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;alert(1)") {
			t.Errorf("%s: status = %d, or the subject is not escaped", path, res.StatusCode)
		}
	}
	_, page := b.get(mailbox + "/messages/1")
	if !strings.Contains(page, "<iframe") || strings.Contains(page, "allow-scripts") || strings.Contains(page, "allow-same-origin") {
		t.Error("the HTML part must be in a frame without scripts and without the origin of mailgo")
	}

	res, body := b.get(mailbox + "/messages/1/html")
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "sandbox ") || strings.Contains(csp, "allow-scripts") || strings.Contains(csp, "https:") {
		t.Errorf("policy without remote content = %q", csp)
	}
	if !strings.Contains(body, "data:image/png;base64,AAAA") {
		t.Error("the inline image is missing")
	}
	res, _ = b.get(mailbox + "/messages/1/html?remote=1")
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "img-src data: http: https:") || !strings.HasPrefix(csp, "sandbox ") {
		t.Errorf("policy with remote content = %q", csp)
	}

	res, _ = b.get(mailbox + "/messages/1/attachments/1")
	if d := res.Header.Get("Content-Disposition"); d != "attachment; filename=x.html" || res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("attachment is served as %q, %q", d, res.Header.Get("Content-Type"))
	}
	if res, _ := b.get(mailbox + "/messages/1/attachments/9"); res.StatusCode != http.StatusNotFound {
		t.Errorf("missing attachment: status = %d, want 404", res.StatusCode)
	}
	if _, body := b.get(mailbox + "/messages/1/eml"); body != hostileMail {
		t.Error("the .eml file differs from the received message")
	}
}

func TestReadUnreadDeleteAndEmpty(t *testing.T) {
	b, svc, mailbox := withMailbox(t)
	for i := range 3 {
		deliver(t, svc, "orders@test.local", fmt.Sprintf("Subject: Mail %d\r\n\r\nbody", i))
	}
	unread := func(want int) {
		t.Helper()
		if _, body := b.get(mailbox); strings.Count(body, `class="unread"`) != want {
			t.Errorf("unread messages = %d, want %d", strings.Count(body, `class="unread"`), want)
		}
	}
	unread(3)
	b.get(mailbox + "/messages/1")
	unread(2)
	b.post(mailbox+"/messages/1/seen", url.Values{"seen": {"0"}})
	unread(3)
	b.post(mailbox+"/messages/1/delete", nil)
	if res, _ := b.get(mailbox + "/messages/1"); res.StatusCode != http.StatusNotFound {
		t.Errorf("deleted message: status = %d, want 404", res.StatusCode)
	}
	if _, body := b.post(mailbox+"/empty", url.Values{"folder": {"INBOX"}}); !strings.Contains(body, "INBOX is empty") {
		t.Error("the folder is not empty")
	}
}

func TestSearchAndPages(t *testing.T) {
	b, svc, mailbox := withMailbox(t)
	for i := range pageSize + 1 {
		deliver(t, svc, "orders@test.local", fmt.Sprintf("From: app@example.org\r\nSubject: Mail %d\r\n\r\n", i))
	}
	deliver(t, svc, "orders@test.local", "From: app@example.org\r\nSubject: 100% Grüezi_x\r\n\r\n")
	const row = `<span class="subject">`
	if _, body := b.get(mailbox); strings.Count(body, row) != pageSize || !strings.Contains(body, "Page 1 of 2") {
		t.Errorf("page 1 shows %d messages", strings.Count(body, row))
	}
	if _, body := b.get(mailbox + "?page=2"); strings.Count(body, row) != 2 {
		t.Errorf("page 2 shows %d messages, want 2", strings.Count(body, row))
	}
	if res, _ := b.get(mailbox + "?page=99"); res.Request.URL.Query().Get("page") != "2" {
		t.Errorf("page 99 ended at %s", res.Request.URL)
	}
	for query, want := range map[string]int{"100%": 1, "GRÜ": 0, "grüezi_": 1, "_": 1, "nothing": 0, "mail 7": 1} {
		if _, body := b.get(mailbox + "?q=" + url.QueryEscape(query)); strings.Count(body, row) != want {
			t.Errorf("search %q shows %d messages, want %d", query, strings.Count(body, row), want)
		}
	}
}

func TestMessagesAreNotReachableByOthers(t *testing.T) {
	b, svc, mailbox := withMailbox(t)
	deliver(t, svc, "orders@test.local", hostileMail)
	deliver(t, svc, "unknown@example.org", "Subject: caught\r\n\r\n")
	admin, err := svc.Users(t.Context(), &store.User{Role: store.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(t.Context(), admin[0], "eve", testPassword, store.RoleUser); err != nil {
		t.Fatal(err)
	}
	eve := newBrowser(t, b.base)
	eve.post("/sign-in", url.Values{"name": {"eve"}, "password": {testPassword}})
	res, _ := eve.post("/mailboxes", url.Values{"address": {"eve"}})
	own := strings.TrimSuffix(res.Request.URL.Path, "/settings")
	// The catch-all store has ID 1. A foreign message behind an own mailbox must fail, too.
	for _, path := range []string{mailbox, mailbox + "/events", mailbox + "/messages/1", mailbox + "/messages/1/html",
		mailbox + "/messages/1/eml", mailbox + "/messages/1/attachments/0", own + "/messages/1", "/mailboxes/1", "/mailboxes/1/messages/2"} {
		if res, _ := eve.get(path); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, res.StatusCode)
		}
	}
	for _, path := range []string{mailbox + "/messages/1/delete", own + "/messages/1/delete", mailbox + "/messages/1/seen", mailbox + "/empty"} {
		if res, _ := eve.post(path, url.Values{"folder": {"INBOX"}}); res.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s: status = %d, want 404", path, res.StatusCode)
		}
	}
	if _, body := b.get("/mailboxes/1"); !strings.Contains(body, "caught") {
		t.Error("an admin cannot read the catch-all store")
	}
}

func TestEventsReportNewMessages(t *testing.T) {
	b, svc, mailbox := withMailbox(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, b.base+mailbox+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	lines := make(chan string, 10)
	go func() {
		for scanner := bufio.NewScanner(res.Body); scanner.Scan(); {
			lines <- scanner.Text()
		}
	}()
	waitFor := func(want string) {
		t.Helper()
		for {
			select {
			case line := <-lines:
				if line == want {
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("did not receive %q", want)
			}
		}
	}
	waitFor(": connected")
	deliver(t, svc, "orders@test.local", "Subject: new\r\n\r\n")
	waitFor("data: changed")
}
