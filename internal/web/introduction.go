package web

import (
	"fmt"
	"net/http"

	"github.com/itzemoji/mailgo/internal/store"
)

// Endpoint describes how applications reach the SMTP or the IMAP server.
type Endpoint struct {
	Host         string
	Port         int
	ListenPort   string // for applications in the same container network
	TLS          bool   // the server offers STARTTLS
	InsecureAuth bool   // the server accepts passwords without TLS
}

// Encryption describes the settings in words.
func (e Endpoint) Encryption() string {
	switch {
	case e.TLS && e.InsecureAuth:
		return "STARTTLS or none"
	case e.TLS:
		return "STARTTLS"
	case e.InsecureAuth:
		return "None"
	}
	return "None. Sign-in is refused until the server has a TLS certificate or allow_insecure_auth is on."
}

// connectionData is the data of the template "connection".
type connectionData struct {
	Mailbox    *store.Mailbox
	SMTP, IMAP Endpoint
	SMTPAuth   bool
}

type introductionData struct {
	Mailboxes []*store.Mailbox // step 1: existing mailboxes
	Address   string           // step 1: entered value, shown again after an error

	Connection  *connectionData // steps 2 and 3
	NewPassword string          // step 3, shown exactly once
}

func (s *Server) connection(m *store.Mailbox) *connectionData {
	return &connectionData{Mailbox: m, SMTP: s.info.SMTP, IMAP: s.info.IMAP, SMTPAuth: s.info.SMTPAuth}
}

func (s *Server) showConnection(w http.ResponseWriter, r *http.Request, user *store.User) error {
	mailbox, err := s.pathMailbox(r, user)
	if err != nil {
		return err
	}
	return s.render(w, http.StatusOK, "connection", view{Title: "Connection settings", User: user, Data: s.connection(mailbox)})
}

func (s *Server) pathMailbox(r *http.Request, user *store.User) (*store.Mailbox, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	return s.service.Mailbox(r.Context(), user, id)
}

func (s *Server) sendTestEmail(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.service.SendTestEmail(r.Context(), user, id); err != nil {
		return err
	}
	if err := s.service.FinishIntroduction(r.Context(), user); err != nil {
		return err
	}
	http.Redirect(w, r, fmt.Sprintf("/mailboxes/%d", id), http.StatusSeeOther)
	return nil
}

func (s *Server) showIntroduction(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.renderIntroduction(w, r, user, http.StatusOK, "", "")
}

func (s *Server) renderIntroduction(w http.ResponseWriter, r *http.Request, user *store.User, status int, message, address string) error {
	mailboxes, err := s.service.Mailboxes(r.Context(), user)
	if err != nil {
		return err
	}
	return s.render(w, status, "introduction",
		view{Title: "Set up a mailbox", User: user, Error: message, Data: introductionData{Mailboxes: mailboxes, Address: address}})
}

func (s *Server) introductionMailbox(w http.ResponseWriter, r *http.Request, user *store.User) error {
	address := r.PostFormValue("address")
	mailbox, err := s.service.CreateMailbox(r.Context(), user, address, "")
	if message, ok := inputMessage(err); ok {
		return s.renderIntroduction(w, r, user, http.StatusUnprocessableEntity, message, address)
	} else if err != nil {
		return err
	}
	http.Redirect(w, r, fmt.Sprintf("/introduction/%d", mailbox.ID), http.StatusSeeOther)
	return nil
}

func (s *Server) introductionPassword(w http.ResponseWriter, r *http.Request, user *store.User) error {
	mailbox, err := s.pathMailbox(r, user)
	if err != nil {
		return err
	}
	data := introductionData{Connection: s.connection(mailbox)}
	if r.Method == http.MethodPost {
		data.NewPassword, err = s.service.CreateAppPassword(r.Context(), user, mailbox.ID, "My application", true, true)
		if err != nil {
			return err
		}
	}
	return s.render(w, http.StatusOK, "introduction", view{Title: "Set up " + mailbox.Address, User: user, Data: data})
}

func (s *Server) skipIntroduction(w http.ResponseWriter, r *http.Request, user *store.User) error {
	if err := s.service.FinishIntroduction(r.Context(), user); err != nil {
		return err
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}
