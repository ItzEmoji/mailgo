// Package message reads MIME messages for display. Every email is hostile
// input, so parsing never fails: it returns whatever could be read.
package message

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"path"
	"strings"
	"time"
	"unicode"

	gomessage "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // reads text that is not UTF-8
	"github.com/emersion/go-message/mail"
)

// Limits that keep a hostile message from using too much memory or time.
const (
	maxParts      = 500
	maxHeaderText = 1000
)

var errTooManyParts = errors.New("too many parts")

// Message is the readable content of an email.
type Message struct {
	Subject     string
	From        string
	To          string
	Cc          string
	Date        time.Time // zero if missing or invalid
	Text        string
	HTML        string
	Attachments []Attachment
}

// Attachment is a part that is not shown as the message text.
type Attachment struct {
	Filename  string
	Type      string
	ContentID string
	Data      []byte
}

// Parse reads a raw message.
func Parse(raw []byte) *Message {
	m := &Message{}
	entity, err := gomessage.Read(bytes.NewReader(raw))
	if entity == nil || err != nil && !isUnknownEncoding(err) {
		return m
	}
	header := mail.Header{Header: entity.Header}
	m.Subject = headerText(header, "Subject")
	m.From = addressText(header, "From")
	m.To = addressText(header, "To")
	m.Cc = addressText(header, "Cc")
	if date, err := header.Date(); err == nil {
		m.Date = date
	}
	parts := 0
	// An error only means that the rest of the message is unreadable.
	_ = entity.Walk(func(_ []int, part *gomessage.Entity, err error) error {
		if parts++; parts > maxParts {
			return errTooManyParts
		}
		if part == nil || err != nil && !isUnknownEncoding(err) {
			return err
		}
		if part.MultipartReader() == nil {
			m.addPart(part)
		}
		return nil
	})
	return m
}

func isUnknownEncoding(err error) bool {
	return gomessage.IsUnknownCharset(err) || gomessage.IsUnknownEncoding(err)
}

func (m *Message) addPart(part *gomessage.Entity) {
	body, _ := io.ReadAll(part.Body) // a damaged part is shown as far as it goes
	contentType, typeParams, err := part.Header.ContentType()
	if err != nil {
		contentType = "text/plain"
	}
	disposition, params, _ := part.Header.ContentDisposition()
	filename := params["filename"]
	if filename == "" {
		filename = typeParams["name"]
	}
	if disposition != "attachment" && filename == "" {
		switch {
		case contentType == "text/plain":
			m.Text += strings.ToValidUTF8(string(body), "\uFFFD")
			return
		case contentType == "text/html" && m.HTML == "":
			m.HTML = strings.ToValidUTF8(string(body), "\uFFFD")
			return
		}
	}
	m.Attachments = append(m.Attachments, Attachment{
		Filename:  SafeFilename(filename, contentType),
		Type:      contentType,
		ContentID: strings.Trim(part.Header.Get("Content-Id"), "<> "),
		Data:      body,
	})
}

func headerText(h mail.Header, key string) string {
	text, err := h.Text(key)
	if err != nil {
		text = h.Get(key)
	}
	return clean(text)
}

func addressText(h mail.Header, key string) string {
	addresses, err := h.AddressList(key)
	if err != nil || len(addresses) == 0 {
		return headerText(h, key)
	}
	texts := make([]string, len(addresses))
	for i, a := range addresses {
		texts[i] = a.Address
		if a.Name != "" {
			texts[i] = a.Name + " <" + a.Address + ">"
		}
	}
	return clean(strings.Join(texts, ", "))
}

// clean makes header text safe to show in one line.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	if runes := []rune(s); len(runes) > maxHeaderText {
		s = string(runes[:maxHeaderText]) + "…"
	}
	return strings.TrimSpace(s)
}

// SafeFilename removes everything from an attachment name that could point to
// another directory or that Windows or Linux does not accept.
func SafeFilename(name, contentType string) string {
	name = path.Base(strings.ReplaceAll(clean(name), `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/|?*`, r) || unicode.Is(unicode.Bidi_Control, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	if runes := []rune(name); len(runes) > 120 {
		name = string(runes[len(runes)-120:]) // keeps the extension
	}
	if name != "" && name != "_" {
		return name
	}
	if contentType == "message/rfc822" {
		return "message.eml"
	}
	if extensions, _ := mime.ExtensionsByType(contentType); len(extensions) > 0 {
		return "attachment" + extensions[0]
	}
	return "attachment.bin"
}
