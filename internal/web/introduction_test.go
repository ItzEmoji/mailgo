package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestIntroduction(t *testing.T) {
	b := newBrowser(t, newServer(t))
	b.setup()
	if _, body := b.get("/"); !strings.Contains(body, "Step 1 of 3") {
		t.Fatal("a user without a mailbox does not see the introduction")
	}
	if res, body := b.post("/introduction", url.Values{"address": {"not valid"}}); res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `value="not valid"`) {
		t.Errorf("invalid address: status = %d, want 422 and the entered value", res.StatusCode)
	}
	res, body := b.post("/introduction", url.Values{"address": {"orders"}})
	step := res.Request.URL.Path
	if !strings.Contains(body, "Step 2 of 3") {
		t.Fatalf("no second step on %s", step)
	}
	_, body = b.post(step, nil)
	for _, want := range []string{"Step 3 of 3", `id="new-password"`, "mail.example.org", "2525", "1430", "orders@test.local", "STARTTLS"} {
		if !strings.Contains(body, want) {
			t.Errorf("the third step does not contain %q", want)
		}
	}
	mailbox := "/mailboxes/" + strings.TrimPrefix(step, "/introduction/")
	if res, body := b.post(mailbox+"/test-email", nil); res.Request.URL.Path != mailbox || !strings.Contains(body, "Test email from mailgo") {
		t.Error("the test email is not in the mailbox")
	}
	if _, body := b.get(mailbox + "/connection"); !strings.Contains(body, "your-app-password") {
		t.Error("the connection settings are not available later")
	}
}

func TestIntroductionCanBeSkippedAndReopened(t *testing.T) {
	b := newBrowser(t, newServer(t))
	b.setup()
	if _, body := b.post("/introduction/skip", nil); strings.Contains(body, "Step 1 of 3") || !strings.Contains(body, `href="/introduction"`) {
		t.Error("skipping does not lead to the normal page with a link back")
	}
	if _, body := b.get("/introduction"); !strings.Contains(body, "Step 1 of 3") {
		t.Error("the introduction cannot be reopened")
	}
}

func TestIntroductionProtectsOtherMailboxes(t *testing.T) {
	admin, svc, mailbox := withMailbox(t)
	admin.post("/admin/users", url.Values{"name": {"eve"}, "password": {testPassword}, "role": {"user"}})
	deliver(t, svc, "orders@test.local", "Subject: one\r\n\r\n")
	eve := newBrowser(t, admin.base)
	eve.post("/sign-in", url.Values{"name": {"eve"}, "password": {testPassword}})
	step := "/introduction/" + strings.TrimPrefix(mailbox, "/mailboxes/")
	for _, path := range []string{step, mailbox + "/connection"} {
		if res, _ := eve.get(path); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, res.StatusCode)
		}
	}
	for _, path := range []string{step, mailbox + "/test-email"} {
		if res, _ := eve.post(path, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s: status = %d, want 404", path, res.StatusCode)
		}
	}
}
