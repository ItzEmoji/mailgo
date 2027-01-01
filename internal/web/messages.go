package web

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/itzemoji/mailgo/internal/message"
	"github.com/itzemoji/mailgo/internal/store"
)

const (
	pageSize        = 50
	keepAlive       = 30 * time.Second
	maxInlineImages = 10 << 20
)

type listData struct {
	Mailbox  *store.Mailbox
	Folders  []store.FolderInfo
	Folder   string
	Query    string
	Messages []*store.MessageInfo
	Total    int
	Page     int
	Pages    int
}

// PageURL returns the address of another page of the same list.
func (d listData) PageURL(offset int) string {
	return listPath(d.Mailbox.ID, d.Folder, d.Query, d.Page+offset)
}

// FolderURL returns the address of a folder.
func (d listData) FolderURL(folder string) string { return listPath(d.Mailbox.ID, folder, "", 1) }

type messageData struct {
	Mailbox *store.Mailbox
	Info    *store.MessageInfo
	Message *message.Message
	Tab     string
	Source  string // headers or raw message
	Remote  bool
	BackURL string
}

func listPath(mailboxID int64, folder, query string, page int) string {
	values := url.Values{}
	if folder != store.Inbox {
		values.Set("folder", folder)
	}
	if query != "" {
		values.Set("q", query)
	}
	if page > 1 {
		values.Set("page", strconv.Itoa(page))
	}
	path := fmt.Sprintf("/mailboxes/%d", mailboxID)
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	return path
}

func (s *Server) showMessages(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	d := listData{Folder: r.FormValue("folder"), Query: strings.TrimSpace(r.FormValue("q")), Page: 1}
	if d.Folder == "" {
		d.Folder = store.Inbox
	}
	if page, err := strconv.Atoi(r.FormValue("page")); err == nil && page > 1 && page < 1_000_000 {
		d.Page = page
	}
	if d.Mailbox, err = s.service.ReadableMailbox(r.Context(), user, id); err != nil {
		return err
	}
	if d.Folders, err = s.service.Folders(r.Context(), user, id); err != nil {
		return err
	}
	if !slices.ContainsFunc(d.Folders, func(f store.FolderInfo) bool { return f.Name == d.Folder }) {
		return store.ErrNotFound
	}
	d.Messages, d.Total, err = s.service.SearchMessages(r.Context(), user, id, d.Folder, d.Query, pageSize, (d.Page-1)*pageSize)
	if err != nil {
		return err
	}
	d.Pages = max(1, (d.Total+pageSize-1)/pageSize)
	if d.Page > d.Pages { // for example after deleting the last message of a page
		http.Redirect(w, r, listPath(id, d.Folder, d.Query, d.Pages), http.StatusSeeOther)
		return nil
	}
	return s.render(w, http.StatusOK, "messages", view{Title: mailboxTitle(d.Mailbox), User: user, Data: d})
}

func mailboxTitle(m *store.Mailbox) string {
	if m.Address == "" {
		return m.DisplayName
	}
	return m.Address
}

// loadMessage reads the message that the path names.
func (s *Server) loadMessage(r *http.Request, user *store.User) (*store.MessageInfo, []byte, error) {
	mailboxID, err := pathID(r, "id")
	if err != nil {
		return nil, nil, err
	}
	id, err := pathID(r, "message")
	if err != nil {
		return nil, nil, err
	}
	return s.service.Message(r.Context(), user, mailboxID, id)
}

func (s *Server) showMessage(w http.ResponseWriter, r *http.Request, user *store.User) error {
	info, raw, err := s.loadMessage(r, user)
	if err != nil {
		return err
	}
	mailboxID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	mailbox, err := s.service.ReadableMailbox(r.Context(), user, mailboxID)
	if err != nil {
		return err
	}
	if !info.Seen {
		if err := s.service.SetSeen(r.Context(), user, mailboxID, info.ID, true); err != nil {
			return err
		}
	}
	d := messageData{
		Mailbox: mailbox, Info: info, Message: message.Parse(raw),
		Tab: r.FormValue("view"), Remote: r.FormValue("remote") == "1",
		BackURL: listPath(mailboxID, info.Folder, "", 1),
	}
	switch d.Tab {
	case "html", "text":
	case "headers":
		d.Source = sourceText(headerBlock(raw))
	case "raw":
		d.Source = sourceText(raw)
	default:
		d.Tab = "text"
		if d.Message.HTML != "" {
			d.Tab = "html"
		}
	}
	title := info.Subject
	if title == "" {
		title = "(no subject)"
	}
	return s.render(w, http.StatusOK, "message", view{Title: title, User: user, Data: d})
}

func sourceText(raw []byte) string { return strings.ToValidUTF8(string(raw), "\uFFFD") }

func headerBlock(raw []byte) []byte {
	for _, separator := range []string{"\r\n\r\n", "\n\n"} {
		if header, _, ok := bytes.Cut(raw, []byte(separator)); ok {
			return header
		}
	}
	return raw
}

// showHTML serves the HTML part for the sandboxed frame. The policy repeats the
// sandbox, so that scripts stay off even if somebody opens this address directly.
func (s *Server) showHTML(w http.ResponseWriter, r *http.Request, user *store.User) error {
	_, raw, err := s.loadMessage(r, user)
	if err != nil {
		return err
	}
	remote := ""
	if r.FormValue("remote") == "1" {
		remote = " http: https:"
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "sandbox allow-popups allow-popups-to-escape-sandbox; default-src 'none'; "+
		"img-src data:"+remote+"; style-src 'unsafe-inline'"+remote+"; font-src data:"+remote+"; media-src data:"+remote+
		"; form-action 'none'; base-uri 'none'; frame-ancestors 'self'")
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, inlineImages(message.Parse(raw)))
	return nil
}

// inlineImages replaces cid: references with data, because the sandboxed frame
// has no session and cannot load attachments.
func inlineImages(m *message.Message) string {
	var pairs []string
	budget := maxInlineImages
	for _, a := range m.Attachments {
		if a.ContentID == "" || !strings.HasPrefix(a.Type, "image/") || len(a.Data) > budget {
			continue
		}
		budget -= len(a.Data)
		pairs = append(pairs, "cid:"+a.ContentID, "data:"+a.Type+";base64,"+base64.StdEncoding.EncodeToString(a.Data))
	}
	return strings.NewReplacer(pairs...).Replace(m.HTML)
}

func (s *Server) downloadMessage(w http.ResponseWriter, r *http.Request, user *store.User) error {
	info, raw, err := s.loadMessage(r, user)
	if err != nil {
		return err
	}
	name := message.SafeFilename(strings.NewReplacer("/", "_", `\`, "_").Replace(info.Subject)+".eml", "message/rfc822")
	return download(w, name, raw)
}

func (s *Server) downloadAttachment(w http.ResponseWriter, r *http.Request, user *store.User) error {
	_, raw, err := s.loadMessage(r, user)
	if err != nil {
		return err
	}
	index, err := pathID(r, "attachment")
	if err != nil {
		return err
	}
	attachments := message.Parse(raw).Attachments
	if index < 0 || index >= int64(len(attachments)) {
		return store.ErrNotFound
	}
	return download(w, attachments[index].Filename, attachments[index].Data)
}

// download never uses the type from the email, so that a browser cannot be
// talked into opening the file.
func download(w http.ResponseWriter, name string, data []byte) error {
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
	return nil
}

func (s *Server) setSeen(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.changeMessage(w, r, user, func(mailboxID, id int64) error {
		return s.service.SetSeen(r.Context(), user, mailboxID, id, r.PostFormValue("seen") == "1")
	})
}

func (s *Server) deleteMessage(w http.ResponseWriter, r *http.Request, user *store.User) error {
	return s.changeMessage(w, r, user, func(mailboxID, id int64) error {
		return s.service.DeleteMessage(r.Context(), user, mailboxID, id)
	})
}

// changeMessage runs a change and returns to the folder of the message.
func (s *Server) changeMessage(w http.ResponseWriter, r *http.Request, user *store.User, change func(mailboxID, id int64) error) error {
	info, _, err := s.loadMessage(r, user)
	if err != nil {
		return err
	}
	mailboxID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := change(mailboxID, info.ID); err != nil {
		return err
	}
	http.Redirect(w, r, listPath(mailboxID, info.Folder, "", 1), http.StatusSeeOther)
	return nil
}

func (s *Server) emptyFolder(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	folder := r.PostFormValue("folder")
	if err := s.service.EmptyFolder(r.Context(), user, id, folder); err != nil {
		return err
	}
	http.Redirect(w, r, listPath(id, folder, "", 1), http.StatusSeeOther)
	return nil
}

// events tells an open page about changes through server-sent events.
func (s *Server) events(w http.ResponseWriter, r *http.Request, user *store.User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.service.ReadableMailbox(r.Context(), user, id); err != nil {
		return err
	}
	changes, unsubscribe := s.service.Subscribe(id)
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	ticker := time.NewTicker(keepAlive)
	defer ticker.Stop()
	text := ": connected\n\n"
	for {
		if _, err := io.WriteString(w, text); err != nil {
			return nil // the client is gone
		}
		if err := controller.Flush(); errors.Is(err, http.ErrNotSupported) {
			return err
		} else if err != nil {
			return nil
		}
		select {
		case <-changes:
			text = "data: changed\n\n"
		case <-ticker.C:
			// The user may have been disabled or signed out in the meantime.
			if _, err := s.currentUser(r); err != nil {
				return nil
			}
			text = ": still here\n\n"
		case <-s.stopped:
			return nil
		case <-r.Context().Done():
			return nil
		}
	}
}
