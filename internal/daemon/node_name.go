package daemon

import "strings"

// maxJoinName is the longest device name the control plane accepts.
const maxJoinName = 32

// joinName turns a device label into the form the control plane accepts
// for a device name: lowercase ASCII letters, digits and dashes, starting
// and ending with a letter or digit, at most 32 characters. The label
// usually comes from the machine (a hostname, a phone model, the name its
// owner gave the phone), so it is fitted to the rule here instead of being
// sent as it is and refused at the first join. A name already in that form
// is returned unchanged.
func joinName(raw string) string {
	var b strings.Builder
	dash := false
	for _, c := range raw {
		switch {
		case c >= 'A' && c <= 'Z':
			c += 'a' - 'A'
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
		default:
			// Any run of other characters becomes one dash between words.
			dash = b.Len() > 0
			continue
		}
		if dash {
			b.WriteByte('-')
			dash = false
		}
		b.WriteRune(c)
	}
	name := b.String()
	if len(name) > maxJoinName {
		name = strings.TrimRight(name[:maxJoinName], "-")
	}
	if name == "" {
		return "device"
	}
	return name
}

// defaultJoinName is the name for a device whose owner gave none: the first
// label of the machine's own name.
func defaultJoinName(host string) string {
	host, _, _ = strings.Cut(host, ".")
	return joinName(host)
}
