package web

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/itzemoji/mailgo/internal/store"
)

type homeData struct {
	Mailboxes            []*store.Mailbox
	Address, DisplayName string // entered values, shown again after an error
}

type settingsData struct {
	Mailbox     *store.Mailbox
	Passwords   []*store.AppPassword
	NewPassword string // shown exactly once
}

func (s *Server) home(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.renderHome(w, r, user, http.StatusOK, "", homeData{})
}

func (s *Server) renderHome(w http.ResponseWriter, r *http.Request, user *store.User, status int, message string, data homeData) error {
	mailboxes, err := s.service.Mailboxes(r.Context(), user)
	if err != nil {
		return err
	}
	if len(mailboxes) == 0 && !user.IntroDone && message == "" {
		return s.renderIntroduction(w, r, user, http.StatusOK, "", "")
	}
	data.Mailboxes = mailboxes
	return s.render(w, status, "home", view{Title: "Mailboxes", User: user, Error: message, Data: data})
}

func (s *Server) createMailbox(w http.ResponseWriter, r *http.Request, user *store.User) error {
	address, name := r.PostFormValue("address"), r.PostFormValue("display_name")
	mailbox, err := s.service.CreateMailbox(r.Context(), user, address, name)
	if message, ok := inputMessage(err); ok {
		return s.renderHome(w, r, user, http.StatusUnprocessableEntity, message, homeData{Address: address, DisplayName: name})
	} else if err != nil {
		return err
	}
	http.Redirect(w, r, settingsPath(mailbox.ID), http.StatusSeeOther)
	return nil
}

func (s *Server) showSettings(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.renderSettings(w, r, user, http.StatusOK, view{}, "")
}

func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, user *store.User, status int, v view, newPassword string) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	mailbox, err := s.service.Mailbox(r.Context(), user, id)
	if err != nil {
		return err
	}
	passwords, err := s.service.AppPasswords(r.Context(), user, id)
	if err != nil {
		return err
	}
	v.Title, v.User = mailbox.Address, user
	v.Data = settingsData{Mailbox: mailbox, Passwords: passwords, NewPassword: newPassword}
	return s.render(w, status, "settings", v)
}

// finishSettings shows an input error on the settings page or goes back to it.
func (s *Server) finishSettings(w http.ResponseWriter, r *http.Request, user *store.User, id int64, err error) error {
	if message, ok := inputMessage(err); ok {
		return s.renderSettings(w, r, user, http.StatusUnprocessableEntity, view{Error: message}, "")
	} else if err != nil {
		return err
	}
	http.Redirect(w, r, settingsPath(id), http.StatusSeeOther)
	return nil
}

func (s *Server) renameMailbox(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.finishSettings(w, r, user, id, s.service.RenameMailbox(r.Context(), user, id, r.PostFormValue("display_name")))
}

func (s *Server) deleteMailbox(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.service.DeleteMailbox(r.Context(), user, id); err != nil {
		return err
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}

func (s *Server) createAppPassword(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	smtp, imap := r.PostFormValue("smtp") != "", r.PostFormValue("imap") != ""
	password, err := s.service.CreateAppPassword(r.Context(), user, id, r.PostFormValue("label"), smtp, imap)
	if err != nil {
		return s.finishSettings(w, r, user, id, err)
	}
	// No redirect here: the password must not be stored to show it later.
	return s.renderSettings(w, r, user, http.StatusOK, view{}, password)
}

func (s *Server) revokeAppPassword(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	passwordID, err := pathID(r, "password")
	if err != nil {
		return err
	}
	return s.finishSettings(w, r, user, id, s.service.RevokeAppPassword(r.Context(), user, id, passwordID))
}

func settingsPath(id int64) string { return fmt.Sprintf("/mailboxes/%d/settings", id) }

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0, store.ErrNotFound
	}
	return id, nil
}
