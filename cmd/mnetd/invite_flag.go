package main

import (
	"fmt"
	"net/url"
	"strings"

	"fintex.au/mnet/internal/invite"
)

// useInvite fills the join target from the -invite link, so that the rest
// of the daemon, the service start and its retries included, sees exactly
// what -server, -network and -auth-key would have set. Giving an invite
// means joining: -up need not be typed as well.
//
// No refusal repeats the word that was given: it may hold a key. The line
// kept for the log names the network and the server's host only.
func (o *options) useInvite(link string) error {
	if link == "" {
		for _, flag := range []struct{ name, value string }{{"-server", o.server}, {"-network", o.network}, {"-name", o.name}, {"-auth-key", o.authKey}} {
			if _, _, _, err := invite.Parse(flag.value); err == nil {
				// Saved as it stands, the link would show its key in status.
				return fmt.Errorf("%s was given an invite link; give the link to -invite instead: mnetd -up -invite \"INVITE-LINK\"", flag.name)
			}
		}
		return nil
	}
	server, network, key, err := invite.Parse(link)
	if err != nil {
		const flagsStillWork = "The -server, -network and -auth-key flags still work, see `mnetd -h`."
		if looksLikeCutInvite(link) {
			return fmt.Errorf("-invite: %w. If it was pasted without quotes, the shell cut it short at the & sign: put the whole link in double quotes. %s", err, flagsStillWork)
		}
		return fmt.Errorf("-invite: %w. %s", err, flagsStillWork)
	}
	var given []string
	for _, flag := range []struct{ name, value string }{{"-server", o.server}, {"-network", o.network}, {"-auth-key", o.authKey}} {
		if flag.value != "" {
			given = append(given, flag.name)
		}
	}
	if len(given) > 0 {
		return fmt.Errorf("an invite link already carries the server, network and key, so -invite cannot be combined with %s; -name NAME may still be added", strings.Join(given, ", "))
	}
	host := server
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		host = u.Host
	}
	o.server, o.network, o.authKey, o.up = server, network, key, true
	o.joinNotice = "joining " + network + " on " + host
	return nil
}

// looksLikeCutInvite reports whether a word that is not an invite starts
// the way one does and stops before the first '&'. That is what arrives
// when the link was not quoted.
func looksLikeCutInvite(word string) bool {
	word = strings.ToLower(strings.TrimSpace(word))
	if strings.Contains(word, "&") {
		return false
	}
	if strings.HasPrefix(word, "mnet://invite") {
		return true
	}
	u, err := url.Parse(word)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Path == "/invite"
}
