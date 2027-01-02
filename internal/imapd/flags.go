package imapd

import (
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// Flags are stored in lower case, because IMAP ignores their case.
const (
	flagSeen    = `\seen`
	flagDeleted = `\deleted`
)

var systemFlags = []imap.Flag{imap.FlagSeen, imap.FlagAnswered, imap.FlagFlagged, imap.FlagDeleted, imap.FlagDraft}

// storedFlags converts flags from a client. Clients cannot set unknown system
// flags such as \Recent.
func storedFlags(flags []imap.Flag) []string {
	stored := []string{}
	for _, f := range flags {
		isSystem := slices.ContainsFunc(systemFlags, func(s imap.Flag) bool { return strings.EqualFold(string(s), string(f)) })
		name := strings.ToLower(string(f))
		if (isSystem || !strings.HasPrefix(name, `\`)) && !slices.Contains(stored, name) {
			stored = append(stored, name)
		}
	}
	return stored
}

// clientFlags restores the usual spelling of the system flags.
func clientFlags(stored []string) []imap.Flag {
	flags := make([]imap.Flag, len(stored))
	for i, name := range stored {
		flags[i] = imap.Flag(name)
		for _, s := range systemFlags {
			if strings.EqualFold(string(s), name) {
				flags[i] = s
			}
		}
	}
	return flags
}

// flagUpdate returns the change that a STORE command asks for.
func flagUpdate(op imap.StoreFlagsOp, flags []string) func([]string) []string {
	return func(old []string) []string {
		switch op {
		case imap.StoreFlagsAdd:
			for _, f := range flags {
				if !slices.Contains(old, f) {
					old = append(old, f)
				}
			}
			return old
		case imap.StoreFlagsDel:
			return slices.DeleteFunc(old, func(f string) bool { return slices.Contains(flags, f) })
		default:
			return slices.Clone(flags)
		}
	}
}

func sameFlags(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(f string) bool { return !slices.Contains(b, f) })
}
