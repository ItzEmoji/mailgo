package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

var newPasswordPattern = regexp.MustCompile(`<code id="new-password">([^<]+)</code>`)

func TestMailboxAndAppPasswordPages(t *testing.T) {
	base, svc := newServerWithService(t)
	b := newBrowser(t, base)
	b.setup()
	res, _ := b.post("/mailboxes", url.Values{"address": {"orders"}, "display_name": {"Orders"}})
	settings := res.Request.URL.Path
	if !strings.HasSuffix(settings, "/settings") {
		t.Fatalf("creating a mailbox ended at %s", settings)
	}
	mailbox := strings.TrimSuffix(settings, "/settings")

	if res, body := b.post(mailbox+"/app-passwords", url.Values{"label": {"app"}}); res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "Choose SMTP, IMAP or both") {
		t.Errorf("app password without scope: status = %d, want 422 with an explanation", res.StatusCode)
	}
	_, body := b.post(mailbox+"/app-passwords", url.Values{"label": {"app"}, "smtp": {"1"}})
	match := newPasswordPattern.FindStringSubmatch(body)
	if match == nil {
		t.Fatal("the new password is not shown")
	}
	if _, err := svc.SignInMailbox(t.Context(), "orders@test.local", match[1], service.ScopeSMTP); err != nil {
		t.Errorf("the shown password does not work: %v", err)
	}
	if _, body := b.get(settings); strings.Contains(body, match[1]) {
		t.Error("the password is shown a second time")
	}

	if res, _ := b.post(mailbox+"/delete", nil); res.Request.URL.Path != "/" {
		t.Errorf("deleting ended at %s, want /", res.Request.URL.Path)
	}
	if res, _ := b.get(settings); res.StatusCode != http.StatusNotFound {
		t.Errorf("deleted mailbox: status = %d, want 404", res.StatusCode)
	}
}

func TestMailboxPagesRefuseOtherUsers(t *testing.T) {
	base, svc := newServerWithService(t)
	admin := newBrowser(t, base)
	admin.setup()
	res, _ := admin.post("/mailboxes", url.Values{"address": {"orders"}})
	mailbox := strings.TrimSuffix(res.Request.URL.Path, "/settings")

	users, err := svc.Users(t.Context(), &store.User{Role: store.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(t.Context(), users[0], "eve", testPassword, store.RoleUser); err != nil {
		t.Fatal(err)
	}
	eve := newBrowser(t, base)
	eve.post("/sign-in", url.Values{"name": {"eve"}, "password": {testPassword}})
	if res, _ := eve.get(mailbox + "/settings"); res.StatusCode != http.StatusNotFound {
		t.Errorf("settings: status = %d, want 404", res.StatusCode)
	}
	for _, path := range []string{"/rename", "/delete", "/app-passwords", "/app-passwords/1/revoke"} {
		if res, _ := eve.post(mailbox+path, url.Values{"label": {"x"}, "smtp": {"1"}}); res.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s: status = %d, want 404", path, res.StatusCode)
		}
	}
	if res, _ := admin.get(mailbox + "/settings"); res.StatusCode != http.StatusOK {
		t.Errorf("owner: status = %d, want 200", res.StatusCode)
	}
}
