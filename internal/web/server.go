// Package web serves the web UI.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"

	"github.com/itzemoji/mailgo/internal/health"
	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

//go:embed templates static
var assets embed.FS

const (
	sessionCookie = "mailgo_session"
	maxFormBytes  = 64 << 10

	contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
		"connect-src 'self'; frame-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

// Info describes the running program.
type Info struct {
	Version   string
	DataDir   string
	Listeners []health.Service

	// For the connection settings of the mailboxes.
	SMTP, IMAP Endpoint
	SMTPAuth   bool
}

// Server is the HTTP handler of the web UI.
type Server struct {
	service *service.Service
	info    Info
	log     *slog.Logger
	pages   map[string]*template.Template
	signIns *limiter
	handler http.Handler
	stopped chan struct{}
}

// New creates the web UI.
func New(svc *service.Service, info Info, log *slog.Logger) (*Server, error) {
	pages, err := parsePages()
	if err != nil {
		return nil, err
	}
	static, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	s := &Server{service: svc, info: info, log: log, pages: pages, signIns: newLimiter(), stopped: make(chan struct{})}

	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /setup", s.public(s.showSetup))
	mux.Handle("POST /setup", s.public(s.setup))
	mux.Handle("GET /sign-in", s.public(s.showSignIn))
	mux.Handle("POST /sign-in", s.public(s.signIn))
	mux.Handle("POST /sign-out", s.signedIn(s.signOut))
	mux.Handle("GET /account", s.signedIn(s.showAccount))
	mux.Handle("POST /account/password", s.signedIn(s.changePassword))
	mux.Handle("GET /{$}", s.signedIn(s.home))
	mux.Handle("POST /mailboxes", s.signedIn(s.createMailbox))
	mux.Handle("GET /mailboxes/{id}", s.signedIn(s.showMessages))
	mux.Handle("GET /mailboxes/{id}/events", s.signedIn(s.events))
	mux.Handle("POST /mailboxes/{id}/empty", s.signedIn(s.emptyFolder))
	mux.Handle("GET /mailboxes/{id}/messages/{message}", s.signedIn(s.showMessage))
	mux.Handle("GET /mailboxes/{id}/messages/{message}/html", s.signedIn(s.showHTML))
	mux.Handle("GET /mailboxes/{id}/messages/{message}/eml", s.signedIn(s.downloadMessage))
	mux.Handle("GET /mailboxes/{id}/messages/{message}/attachments/{attachment}", s.signedIn(s.downloadAttachment))
	mux.Handle("POST /mailboxes/{id}/messages/{message}/seen", s.signedIn(s.setSeen))
	mux.Handle("POST /mailboxes/{id}/messages/{message}/delete", s.signedIn(s.deleteMessage))
	mux.Handle("GET /mailboxes/{id}/settings", s.signedIn(s.showSettings))
	mux.Handle("POST /mailboxes/{id}/rename", s.signedIn(s.renameMailbox))
	mux.Handle("POST /mailboxes/{id}/delete", s.signedIn(s.deleteMailbox))
	mux.Handle("POST /mailboxes/{id}/app-passwords", s.signedIn(s.createAppPassword))
	mux.Handle("POST /mailboxes/{id}/app-passwords/{password}/revoke", s.signedIn(s.revokeAppPassword))
	mux.Handle("GET /about", s.signedIn(s.showAbout))
	mux.Handle("GET /introduction", s.signedIn(s.showIntroduction))
	mux.Handle("POST /introduction", s.signedIn(s.introductionMailbox))
	mux.Handle("GET /introduction/{id}", s.signedIn(s.introductionPassword))
	mux.Handle("POST /introduction/{id}", s.signedIn(s.introductionPassword))
	mux.Handle("POST /introduction/skip", s.signedIn(s.skipIntroduction))
	mux.Handle("GET /mailboxes/{id}/connection", s.signedIn(s.showConnection))
	mux.Handle("POST /mailboxes/{id}/test-email", s.signedIn(s.sendTestEmail))
	mux.Handle("GET /admin", s.admin(s.showStatus))
	mux.Handle("GET /admin/users", s.admin(s.showUsers))
	mux.Handle("POST /admin/users", s.admin(s.createUser))
	mux.Handle("GET /admin/users/{id}", s.admin(s.showUser))
	mux.Handle("POST /admin/users/{id}", s.admin(s.updateUser))
	mux.Handle("POST /admin/users/{id}/password", s.admin(s.resetPassword))
	mux.Handle("POST /admin/users/{id}/delete", s.admin(s.deleteUser))
	mux.Handle("GET /admin/mailboxes", s.admin(s.showAllMailboxes))
	mux.Handle("POST /admin/mailboxes", s.admin(s.createMailboxFor))
	mux.Handle("POST /admin/mailboxes/{id}/delete", s.admin(s.deleteAnyMailbox))
	mux.Handle("/", s.signedIn(func(http.ResponseWriter, *http.Request, *store.User) error { return store.ErrNotFound }))

	// CrossOriginProtection rejects state-changing requests from other sites.
	s.handler = secureHeaders(http.NewCrossOriginProtection().Handler(mux))
	return s, nil
}

// Stop ends the open event streams, which would otherwise block a shutdown.
// Call it once.
func (s *Server) Stop() { close(s.stopped) }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func parsePages() (map[string]*template.Template, error) {
	names, err := fs.Glob(assets, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}
	pages := map[string]*template.Template{}
	for _, name := range names {
		page, err := template.New("").Funcs(template.FuncMap{"size": formatSize}).ParseFS(assets, "templates/*.html", name)
		if err != nil {
			return nil, err
		}
		pages[name[len("templates/pages/"):len(name)-len(".html")]] = page
	}
	return pages, nil
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		next.ServeHTTP(w, r)
	})
}

// view is the data that every page gets.
type view struct {
	Title  string
	User   *store.User
	Error  string
	Notice string
	Data   any
}

func (s *Server) render(w http.ResponseWriter, status int, page string, v view) error {
	var buf bytes.Buffer // a template error must not leave half a page
	if err := s.pages[page].ExecuteTemplate(&buf, "layout", v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w) // the client may be gone
	return nil
}

type (
	publicHandler   func(http.ResponseWriter, *http.Request) error
	signedInHandler func(http.ResponseWriter, *http.Request, *store.User) error
)

// public serves pages that need no account.
func (s *Server) public(h publicHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			s.fail(w, r, nil, err)
		}
	})
}

// signedIn serves pages that need an account and sends everybody else to the
// sign-in page, or to the setup page while no admin exists.
func (s *Server) signedIn(h signedInHandler) http.Handler {
	return s.public(func(w http.ResponseWriter, r *http.Request) error {
		user, err := s.currentUser(r)
		if errors.Is(err, store.ErrNotFound) {
			http.Redirect(w, r, "/sign-in", http.StatusSeeOther)
			return nil
		} else if err != nil {
			return err
		}
		if err := h(w, r, user); err != nil {
			s.fail(w, r, user, err)
		}
		return nil
	})
}

func (s *Server) currentUser(r *http.Request) (*store.User, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, store.ErrNotFound
	}
	return s.service.SessionUser(r.Context(), cookie.Value)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, user *store.User, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	status, title, text := http.StatusInternalServerError, "Something went wrong", "mailgo could not finish this request. Try again, and check the mailgo log if it keeps happening."
	switch {
	case errors.Is(err, store.ErrNotFound):
		status, title, text = http.StatusNotFound, "Not found", "This page does not exist, or it was deleted."
	case errors.Is(err, service.ErrForbidden):
		status, title, text = http.StatusForbidden, "Not allowed", "Your account is not allowed to open this page. Ask an admin for access."
	default:
		s.log.Error("web request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	if err := s.render(w, status, "error", view{Title: title, User: user, Error: text}); err != nil {
		s.log.Error("render error page", "error", err)
		http.Error(w, text, status)
	}
}

// inputMessage returns the text for an error that the user can correct.
func inputMessage(err error) (string, bool) {
	var inputErr service.InputError
	if errors.As(err, &inputErr) {
		return inputErr.Error(), true
	}
	return "", false
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
