package imapd

import (
	"bytes"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
)

// bodyStructure describes the parts of a message. go-imap panics when it writes
// a multipart without parts, which malformed messages can have.
func bodyStructure(raw []byte) imap.BodyStructure {
	return repairStructure(imapserver.ExtractBodyStructure(bytes.NewReader(raw)))
}

func repairStructure(structure imap.BodyStructure) imap.BodyStructure {
	switch s := structure.(type) {
	case *imap.BodyStructureMultiPart:
		if len(s.Children) == 0 {
			return &imap.BodyStructureSinglePart{
				Type: "text", Subtype: "plain",
				Text: &imap.BodyStructureText{}, Extended: &imap.BodyStructureSinglePartExt{},
			}
		}
		for i := range s.Children {
			s.Children[i] = repairStructure(s.Children[i])
		}
	case *imap.BodyStructureSinglePart:
		if s.Type == "" || s.Subtype == "" {
			s.Type, s.Subtype, s.Text = "application", "octet-stream", nil
		}
		if s.MessageRFC822 != nil {
			s.MessageRFC822.BodyStructure = repairStructure(s.MessageRFC822.BodyStructure)
		}
	}
	return structure
}
