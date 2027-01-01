package message

import (
	"strings"
	"testing"
)

func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

func TestParseMultipart(t *testing.T) {
	m := Parse(crlf(`From: =?UTF-8?Q?J=C3=BCrg?= <juerg@test.local>
To: a@test.local, "B, C" <b@test.local>
Subject: =?ISO-8859-1?Q?Gr=FCezi?=
Date: Fri, 01 Jan 2027 10:00:00 +0100
Content-Type: multipart/mixed; boundary=outer

--outer
Content-Type: multipart/alternative; boundary=inner

--inner
Content-Type: text/plain; charset=iso-8859-1
Content-Transfer-Encoding: quoted-printable

Gr=FCezi
--inner
Content-Type: text/html; charset=utf-8

<p>Hi</p>
--inner--
--outer
Content-Type: application/pdf
Content-Disposition: attachment; filename="../../in:voice.pdf"
Content-Transfer-Encoding: base64

aGVsbG8=
--outer--
`))
	if m.Subject != "Grüezi" || m.From != "Jürg <juerg@test.local>" || m.To != "a@test.local, B, C <b@test.local>" {
		t.Errorf("headers = %q, %q, %q", m.Subject, m.From, m.To)
	}
	if strings.TrimSpace(m.Text) != "Grüezi" || strings.TrimSpace(m.HTML) != "<p>Hi</p>" || m.Date.IsZero() {
		t.Errorf("text = %q, html = %q, date = %v", m.Text, m.HTML, m.Date)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Filename != "in_voice.pdf" || string(m.Attachments[0].Data) != "hello" {
		t.Errorf("attachments = %+v", m.Attachments)
	}
}

func TestParseKeepsWhatIsReadable(t *testing.T) {
	tests := []struct{ name, raw, subject, text string }{
		{"empty", "", "", ""},
		{"no header", "just some text", "", ""},
		{"binary", "\x00\xff\xfe\r\n\r\n\x80", "", ""},
		{"unknown charset", "Subject: a\nContent-Type: text/plain; charset=nope\n\nbody", "a", "body"},
		{"broken content type", "Subject: a\nContent-Type: ;;;\n\nbody", "a", "body"},
		{"multipart without boundary", "Subject: a\nContent-Type: multipart/mixed\n\nbody", "a", ""},
		{"multipart cut off", "Subject: a\nContent-Type: multipart/mixed; boundary=x\n\n--x\n\nbody", "a", "body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Parse(crlf(tt.raw))
			if m.Subject != tt.subject || !strings.Contains(m.Text, tt.text) {
				t.Errorf("subject = %q, text = %q", m.Subject, m.Text)
			}
		})
	}
}

func TestSafeFilename(t *testing.T) {
	tests := map[string]string{
		"report.pdf": "report.pdf", `C:\temp\a.txt`: "a.txt", "../../etc/passwd": "passwd",
		"..": "attachment.bin", "": "attachment.bin", "a\r\nb.txt": "a  b.txt", "x\u202Efdp.exe": "x_fdp.exe",
	}
	for name, want := range tests {
		if got := SafeFilename(name, "x/unknown"); got != want {
			t.Errorf("SafeFilename(%q) = %q, want %q", name, got, want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("Subject: a\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\n\r\nbody\r\n--x--"))
	f.Fuzz(func(_ *testing.T, raw []byte) { Parse(raw) })
}
