package web

import (
	"errors"
	"net/http"

	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

func (s *Server) showSetup(w http.ResponseWriter, r *http.Request) error {
	needed, err := s.service.SetupNeeded(r.Context())
	if err != nil {
		return err
	}
	if !needed {
		http.Redirect(w, r, "/sign-in", http.StatusSeeOther)
		return nil
	}
	return s.render(w, http.StatusOK, "setup", view{Title: "Create the admin account"})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) error {
	name, password := r.PostFormValue("name"), r.PostFormValue("password")
	if password != r.PostFormValue("confirm") {
		return s.render(w, http.StatusUnprocessableEntity, "setup",
			view{Title: "Create the admin account", Error: "The passwords are different. Enter the same password twice.", Data: name})
	}
	_, err := s.service.Setup(r.Context(), name, password)
	if message, ok := inputMessage(err); ok {
		return s.render(w, http.StatusUnprocessableEntity, "setup",
			view{Title: "Create the admin account", Error: message, Data: name})
	}
	if errors.Is(err, store.ErrSetupDone) {
		return s.render(w, http.StatusConflict, "sign-in",
			view{Title: "Sign in", Error: "An admin account already exists. Sign in with it."})
	} else if err != nil {
		return err
	}
	token, err := s.service.SignIn(r.Context(), name, password)
	if err != nil {
		return err
	}
	setSession(w, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}

func (s *Server) showSignIn(w http.ResponseWriter, r *http.Request) error {
	if needed, err := s.service.SetupNeeded(r.Context()); err != nil {
		return err
	} else if needed {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return nil
	}
	return s.render(w, http.StatusOK, "sign-in", view{Title: "Sign in"})
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) error {
	name := r.PostFormValue("name")
	key := clientIP(r)
	if !s.signIns.start(key) {
		s.log.Warn("too many failed sign-ins", "client", key)
		return s.render(w, http.StatusTooManyRequests, "sign-in",
			view{Title: "Sign in", Error: "Too many failed attempts. Wait five minutes, then try again.", Data: name})
	}
	token, err := s.service.SignIn(r.Context(), name, r.PostFormValue("password"))
	if errors.Is(err, service.ErrBadCredentials) {
		return s.render(w, http.StatusUnauthorized, "sign-in",
			view{Title: "Sign in", Error: "The user name or password is wrong. Check both and try again.", Data: name})
	} else if err != nil {
		return err
	}
	s.signIns.succeed(key)
	setSession(w, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := s.service.SignOut(r.Context(), cookie.Value); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/sign-in", http.StatusSeeOther)
	return nil
}

func (s *Server) home(w http.ResponseWriter, _ *http.Request, user *store.User) error {
	return s.render(w, http.StatusOK, "home", view{Title: "Mailboxes", User: user})
}

func (s *Server) showAccount(w http.ResponseWriter, _ *http.Request, user *store.User) error {
	return s.render(w, http.StatusOK, "account", view{Title: "Account", User: user})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, user *store.User) error {
	v := view{Title: "Account", User: user}
	replacement := r.PostFormValue("new")
	if replacement != r.PostFormValue("confirm") {
		v.Error = "The new passwords are different. Enter the same password twice."
		return s.render(w, http.StatusUnprocessableEntity, "account", v)
	}
	token, err := s.service.ChangePassword(r.Context(), user, r.PostFormValue("current"), replacement)
	if message, ok := inputMessage(err); ok {
		v.Error = message
		return s.render(w, http.StatusUnprocessableEntity, "account", v)
	} else if err != nil {
		return err
	}
	setSession(w, token)
	v.Notice = "Your password was changed. All other sessions were signed out."
	return s.render(w, http.StatusOK, "account", v)
}

// setSession stores the token in a cookie. It has no Secure attribute, because
// the web UI is served over plain HTTP.
func setSession(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: int(service.SessionLifetime.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}
