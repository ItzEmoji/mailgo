package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

const testPassword = "correct horse"

type browser struct {
	t      *testing.T
	base   string
	client *http.Client
}

func newServer(t *testing.T) string {
	t.Helper()
	url, _ := newServerWithService(t)
	return url
}

func newServerWithService(t *testing.T) (string, *service.Service) {
	t.Helper()
	st, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := service.New(st, "test.local", false)
	s, err := New(svc, Info{
		Version: "test version", SMTPAuth: true,
		SMTP: Endpoint{Host: "mail.example.org", Port: 2525, TLS: true},
		IMAP: Endpoint{Host: "mail.example.org", Port: 1430, InsecureAuth: true},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	return server.URL, svc
}

func newBrowser(t *testing.T, base string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, base: base, client: &http.Client{Jar: jar}}
}

func (b *browser) do(req *http.Request) (*http.Response, string) {
	b.t.Helper()
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return res, string(body)
}

func (b *browser) get(path string) (*http.Response, string) {
	b.t.Helper()
	req, err := http.NewRequestWithContext(b.t.Context(), http.MethodGet, b.base+path, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.do(req)
}

func (b *browser) post(path string, form url.Values, headers ...string) (*http.Response, string) {
	b.t.Helper()
	req, err := http.NewRequestWithContext(b.t.Context(), http.MethodPost, b.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return b.do(req)
}

func (b *browser) setup() {
	b.t.Helper()
	res, body := b.post("/setup", url.Values{"name": {"admin"}, "password": {testPassword}, "confirm": {testPassword}})
	if res.Request.URL.Path != "/" || !strings.Contains(body, "admin") {
		b.t.Fatalf("setup ended at %s with status %d", res.Request.URL.Path, res.StatusCode)
	}
}

func TestSetupSignOutAndSignIn(t *testing.T) {
	b := newBrowser(t, newServer(t))
	if res, _ := b.get("/"); res.Request.URL.Path != "/setup" {
		t.Fatalf("first visit ended at %s, want /setup", res.Request.URL.Path)
	}
	b.setup()
	if res, _ := b.get("/setup"); res.Request.URL.Path == "/setup" {
		t.Error("the setup page is still available")
	}
	if res, _ := b.post("/setup", url.Values{"name": {"eve"}, "password": {testPassword}, "confirm": {testPassword}}); res.StatusCode != http.StatusConflict {
		t.Errorf("second setup: status = %d, want 409", res.StatusCode)
	}
	b.post("/sign-out", nil)
	if res, _ := b.get("/account"); res.Request.URL.Path != "/sign-in" {
		t.Errorf("account page after sign-out ended at %s", res.Request.URL.Path)
	}
	if res, _ := b.post("/sign-in", url.Values{"name": {"admin"}, "password": {"wrong"}}); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong password: status = %d, want 401", res.StatusCode)
	}
	if res, _ := b.post("/sign-in", url.Values{"name": {"admin"}, "password": {testPassword}}); res.Request.URL.Path != "/" {
		t.Errorf("sign-in ended at %s, want /", res.Request.URL.Path)
	}
}

func TestChangePasswordKeepsThisSession(t *testing.T) {
	b := newBrowser(t, newServer(t))
	b.setup()
	res, _ := b.post("/account/password", url.Values{"current": {"wrong"}, "new": {"new password"}, "confirm": {"new password"}})
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("wrong current password: status = %d, want 422", res.StatusCode)
	}
	b.post("/account/password", url.Values{"current": {testPassword}, "new": {"new password"}, "confirm": {"new password"}})
	if res, _ := b.get("/account"); res.Request.URL.Path != "/account" {
		t.Errorf("session was lost, ended at %s", res.Request.URL.Path)
	}
}

func TestCrossOriginPostIsRefused(t *testing.T) {
	b := newBrowser(t, newServer(t))
	b.setup()
	for _, h := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Origin", "http://evil.test"}} {
		if res, _ := b.post("/sign-out", nil, h...); res.StatusCode != http.StatusForbidden {
			t.Errorf("%v: status = %d, want 403", h, res.StatusCode)
		}
	}
	if res, _ := b.get("/account"); res.Request.URL.Path != "/account" {
		t.Error("a cross-origin request signed the user out")
	}
}

func TestSignInIsRateLimited(t *testing.T) {
	b := newBrowser(t, newServer(t))
	b.setup()
	b.post("/sign-out", nil)
	for range maxFailures {
		b.post("/sign-in", url.Values{"name": {"admin"}, "password": {"wrong"}})
	}
	if res, _ := b.post("/sign-in", url.Values{"name": {"admin"}, "password": {testPassword}}); res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", res.StatusCode)
	}
}

func TestLimiterResetsAfterTheWindow(t *testing.T) {
	now := time.Unix(0, 0)
	l := newLimiter()
	l.now = func() time.Time { return now }
	for range maxFailures {
		l.start("a")
	}
	if l.start("a") || !l.start("b") {
		t.Error("the limit must apply to one key only")
	}
	now = now.Add(failureWindow)
	if !l.start("a") {
		t.Error("the limit must end after the window")
	}
}

func TestSecurityAttributes(t *testing.T) {
	b := newBrowser(t, newServer(t))
	res, _ := b.get("/setup")
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe") {
		t.Errorf("Content-Security-Policy = %q", csp)
	}
	b.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, _ = b.post("/setup", url.Values{"name": {"<b>admin"}, "password": {testPassword}, "confirm": {testPassword}})
	cookies := res.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Errorf("session cookie = %v, want HttpOnly and SameSite=Lax", cookies)
	}
	if _, body := b.get("/"); strings.Contains(body, "<b>admin") || !strings.Contains(body, "&lt;b&gt;admin") {
		t.Error("the user name is not escaped")
	}
}
