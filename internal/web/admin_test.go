package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestAdminManagesUsersAndMailboxes(t *testing.T) {
	b, svc, mailbox := withMailbox(t)
	if _, body := b.post("/admin/users", url.Values{"name": {"ada"}, "password": {testPassword}, "role": {"user"}}); !strings.Contains(body, `<a href="/admin/users/2">ada</a>`) {
		t.Fatal("the new user is not listed")
	}
	if _, body := b.post("/admin/mailboxes", url.Values{"address": {"ada"}, "owner": {"2"}}); !strings.Contains(body, "ada@test.local") {
		t.Error("the new mailbox is not listed")
	}
	deliver(t, svc, "ada@test.local", "Subject: private\r\n\r\n")
	ada := newBrowser(t, b.base)
	if res, _ := ada.post("/sign-in", url.Values{"name": {"ada"}, "password": {testPassword}}); res.Request.URL.Path != "/" {
		t.Fatal("the new user cannot sign in")
	}
	// Managing a mailbox does not include reading it.
	for _, path := range []string{"/mailboxes/3", "/mailboxes/3/messages/1", "/mailboxes/3/messages/1/eml"} {
		if res, _ := b.get(path); res.StatusCode != http.StatusNotFound {
			t.Errorf("admin opens %s of another user: status = %d, want 404", path, res.StatusCode)
		}
	}

	if _, body := b.post("/admin/users/2/password", url.Values{"password": {"changed password"}}); !strings.Contains(body, "The password was changed") {
		t.Error("no confirmation after the password reset")
	}
	if res, _ := ada.get("/"); res.Request.URL.Path != "/sign-in" {
		t.Error("the session survived the password reset")
	}
	b.post("/admin/users/2", url.Values{"name": {"ada"}, "role": {"user"}, "disabled": {"1"}})
	if res, _ := ada.post("/sign-in", url.Values{"name": {"ada"}, "password": {"changed password"}}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("sign-in of a disabled user: status = %d, want 401", res.StatusCode)
	}
	if _, body := b.get("/admin/users/2"); !strings.Contains(body, "deletes the 1 mailboxes") {
		t.Error("the page does not explain what deleting the user destroys")
	}
	b.post("/admin/users/2/delete", nil)
	if _, body := b.get("/admin/mailboxes"); strings.Contains(body, "ada@test.local") {
		t.Error("the mailbox of the deleted user is still listed")
	}
	b.post("/admin/mailboxes/2/delete", nil)
	if res, _ := b.get(mailbox); res.StatusCode != http.StatusNotFound {
		t.Errorf("deleted mailbox: status = %d, want 404", res.StatusCode)
	}
}

func TestLastAdminCannotBeRemovedInTheWebUI(t *testing.T) {
	b := newBrowser(t, newServer(t))
	b.setup()
	for name, form := range map[string]url.Values{
		"demote":  {"name": {"admin"}, "role": {"user"}},
		"disable": {"name": {"admin"}, "role": {"admin"}, "disabled": {"1"}},
	} {
		if res, body := b.post("/admin/users/1", form); res.StatusCode != http.StatusConflict || !strings.Contains(body, "last active admin") {
			t.Errorf("%s: status = %d, want 409 with an explanation", name, res.StatusCode)
		}
	}
	if res, _ := b.post("/admin/users/1/delete", nil); res.StatusCode != http.StatusConflict {
		t.Errorf("delete: status = %d, want 409", res.StatusCode)
	}
}

func TestCatchAllStore(t *testing.T) {
	b, svc, _ := withMailbox(t)
	deliver(t, svc, "nobody@example.org", "Subject: caught\r\n\r\n")
	if _, body := b.get("/admin"); !strings.Contains(body, "1 messages") || !strings.Contains(body, "test version") {
		t.Error("the status page does not show the catch-all store and the version")
	}
	if _, body := b.post("/mailboxes/1/empty", url.Values{"folder": {"INBOX"}}); !strings.Contains(body, "INBOX is empty") {
		t.Error("the catch-all store was not emptied")
	}
	if res, _ := b.post("/admin/mailboxes/1/delete", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("deleting the catch-all store: status = %d, want 404", res.StatusCode)
	}
}

func TestAdminPagesRefuseUsers(t *testing.T) {
	b := newBrowser(t, newServer(t))
	b.setup()
	b.post("/admin/users", url.Values{"name": {"eve"}, "password": {testPassword}, "role": {"user"}})
	eve := newBrowser(t, b.base)
	eve.post("/sign-in", url.Values{"name": {"eve"}, "password": {testPassword}})
	for _, path := range []string{"/admin", "/admin/users", "/admin/users/1", "/admin/mailboxes"} {
		if res, _ := eve.get(path); res.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s: status = %d, want 403", path, res.StatusCode)
		}
	}
	for _, path := range []string{"/admin/users", "/admin/users/2", "/admin/users/1/password", "/admin/users/1/delete", "/admin/mailboxes", "/admin/mailboxes/1/delete"} {
		if res, _ := eve.post(path, url.Values{"name": {"eve"}, "role": {"admin"}, "password": {testPassword}, "owner": {"1"}}); res.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s: status = %d, want 403", path, res.StatusCode)
		}
	}
	if _, body := eve.get("/"); strings.Contains(body, `href="/admin"`) {
		t.Error("the navigation shows the admin panel to a user")
	}
}
