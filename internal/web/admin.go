package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/itzemoji/mailgo/internal/health"
	"github.com/itzemoji/mailgo/internal/service"
	"github.com/itzemoji/mailgo/internal/store"
)

type listenerStatus struct {
	health.Service
	Err error
}

type statusData struct {
	Listeners []listenerStatus
	Info      Info
	CatchAll  *store.Mailbox
}

type usersData struct {
	Users []*store.User
	Name  string // entered value, shown again after an error
}

type userData struct {
	Target    *store.User
	Mailboxes int
	IsSelf    bool
}

type allMailboxesData struct {
	Mailboxes []*store.Mailbox
	Users     []*store.User
	Address   string
}

// admin serves pages for admins only.
func (s *Server) admin(h signedInHandler) http.Handler {
	return s.signedIn(func(w http.ResponseWriter, r *http.Request, user *store.User) error {
		if user.Role != store.RoleAdmin {
			return service.ErrForbidden
		}
		return h(w, r, user)
	})
}

func (s *Server) showStatus(w http.ResponseWriter, r *http.Request, user *store.User) error {
	catchAll, err := s.service.CatchAll(r.Context(), user)
	if err != nil {
		return err
	}
	d := statusData{Info: s.info, CatchAll: catchAll}
	services := s.info.Listeners
	for i, err := range health.Check(r.Context(), services) {
		d.Listeners = append(d.Listeners, listenerStatus{services[i], err})
	}
	return s.render(w, http.StatusOK, "admin-status", view{Title: "Status", User: user, Data: d})
}

func (s *Server) showUsers(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.renderUsers(w, r, user, http.StatusOK, "", "")
}

func (s *Server) renderUsers(w http.ResponseWriter, r *http.Request, user *store.User, status int, message, name string) error {
	users, err := s.service.Users(r.Context(), user)
	if err != nil {
		return err
	}
	return s.render(w, status, "admin-users", view{Title: "Users", User: user, Error: message, Data: usersData{users, name}})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, user *store.User) error {
	name := r.PostFormValue("name")
	_, err := s.service.CreateUser(r.Context(), user, name, r.PostFormValue("password"), store.Role(r.PostFormValue("role")))
	if message, ok := inputMessage(err); ok {
		return s.renderUsers(w, r, user, http.StatusUnprocessableEntity, message, name)
	} else if err != nil {
		return err
	}
	http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
	return nil
}

func (s *Server) showUser(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.renderUser(w, r, user, http.StatusOK, view{})
}

func (s *Server) renderUser(w http.ResponseWriter, r *http.Request, user *store.User, status int, v view) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	target, err := s.service.User(r.Context(), user, id)
	if err != nil {
		return err
	}
	mailboxes, err := s.service.AllMailboxes(r.Context(), user)
	if err != nil {
		return err
	}
	d := userData{Target: target, IsSelf: target.ID == user.ID}
	for _, m := range mailboxes {
		if m.OwnerID == target.ID {
			d.Mailboxes++
		}
	}
	v.Title, v.User, v.Data = target.Name, user, d
	return s.render(w, status, "admin-user", v)
}

// changeUser runs a change and shows problems on the page of the user.
func (s *Server) changeUser(w http.ResponseWriter, r *http.Request, user *store.User, notice string, change func(id int64) error) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	err = change(id)
	if errors.Is(err, store.ErrLastAdmin) {
		return s.renderUser(w, r, user, http.StatusConflict, view{
			Error: "This is the last active admin, who cannot be deleted, disabled or demoted. Make another user an admin first."})
	}
	if message, ok := inputMessage(err); ok {
		return s.renderUser(w, r, user, http.StatusUnprocessableEntity, view{Error: message})
	} else if err != nil {
		return err
	}
	// The admin may have changed their own account.
	current, err := s.currentUser(r)
	if notice == "" || errors.Is(err, store.ErrNotFound) || err == nil && current.Role != store.RoleAdmin {
		target := "/admin/users"
		if err != nil || current.Role != store.RoleAdmin {
			target = "/"
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return nil
	} else if err != nil {
		return err
	}
	return s.renderUser(w, r, current, http.StatusOK, view{Notice: notice})
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.changeUser(w, r, user, "The changes were saved.", func(id int64) error {
		return s.service.UpdateUser(r.Context(), user, id, r.PostFormValue("name"), store.Role(r.PostFormValue("role")), r.PostFormValue("disabled") != "")
	})
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.changeUser(w, r, user, "The password was changed. All sessions of this user were signed out.", func(id int64) error {
		return s.service.ResetPassword(r.Context(), user, id, r.PostFormValue("password"))
	})
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.changeUser(w, r, user, "", func(id int64) error { return s.service.DeleteUser(r.Context(), user, id) })
}

func (s *Server) showAllMailboxes(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.renderAllMailboxes(w, r, user, http.StatusOK, "", "")
}

func (s *Server) renderAllMailboxes(w http.ResponseWriter, r *http.Request, user *store.User, status int, message, address string) error {
	mailboxes, err := s.service.AllMailboxes(r.Context(), user)
	if err != nil {
		return err
	}
	users, err := s.service.Users(r.Context(), user)
	if err != nil {
		return err
	}
	return s.render(w, status, "admin-mailboxes",
		view{Title: "All mailboxes", User: user, Error: message, Data: allMailboxesData{mailboxes, users, address}})
}

func (s *Server) createMailboxFor(w http.ResponseWriter, r *http.Request, user *store.User) error {
	owner, err := strconv.ParseInt(r.PostFormValue("owner"), 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	address := r.PostFormValue("address")
	_, err = s.service.CreateMailboxFor(r.Context(), user, owner, address, "")
	if message, ok := inputMessage(err); ok {
		return s.renderAllMailboxes(w, r, user, http.StatusUnprocessableEntity, message, address)
	} else if err != nil {
		return err
	}
	http.Redirect(w, r, "/admin/mailboxes", http.StatusSeeOther)
	return nil
}

func (s *Server) deleteAnyMailbox(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.service.DeleteAnyMailbox(r.Context(), user, id); err != nil {
		return err
	}
	http.Redirect(w, r, "/admin/mailboxes", http.StatusSeeOther)
	return nil
}

// formatSize shows bytes in the largest unit that fits.
func formatSize(bytes int64) string {
	const unit = 1024
	switch {
	case bytes < unit:
		return fmt.Sprintf("%d B", bytes)
	case bytes < unit*unit:
		return fmt.Sprintf("%.1f KB", float64(bytes)/unit)
	case bytes < unit*unit*unit:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(unit*unit))
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/(unit*unit*unit))
}
