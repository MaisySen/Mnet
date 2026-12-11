package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"fintex.au/mnet/internal/invite"
)

// flagsStillWork ends every refusal of a word that is not an invite, for
// the person who meant the longer form.
const flagsStillWork = "The --server, --network and --auth-key flags still work, see `mnet help`."

// upRequest turns the words after `mnet up` into the local Up request, plus
// one line to show the person when an invite link chose the target. The
// line names the network and the server's host, never the key. No refusal
// repeats a word that was given where an invite belongs: it may hold a key.
func upRequest(args []string) (request map[string]any, notice string, err error) {
	request = map[string]any{}
	var link string
	replaced := map[string]bool{} // flags given that an invite already answers
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--server", arg == "--network", arg == "--name", arg == "--auth-key", arg == "--exit-node":
			if i+1 >= len(args) {
				return nil, "", errors.New(arg + " needs a value")
			}
			if _, _, _, inviteErr := invite.Parse(args[i+1]); inviteErr == nil {
				// Saved as it stands, the link would show its key in status.
				return nil, "", fmt.Errorf("%s was given an invite link; give the link on its own instead: mnet up \"INVITE-LINK\"", arg)
			}
			key := strings.TrimPrefix(arg, "--")
			request[strings.ReplaceAll(key, "-", "_")] = args[i+1]
			replaced[arg] = true
			i++
		case arg == "--advertise-routes":
			if i+1 >= len(args) {
				return nil, "", errors.New("--advertise-routes needs a value")
			}
			request["advertise_routes"] = strings.Split(args[i+1], ",")
			i++
		case arg == "--reset-routing":
			request["reset_routing"] = true
		case arg == "--advertise-exit-node":
			request["advertise_exit_node"] = true
		case strings.HasPrefix(arg, "-"):
			return nil, "", errors.New("unknown flag " + arg)
		case link != "":
			return nil, "", errors.New("mnet up takes one invite link")
		default:
			link = arg
		}
	}
	if link == "" {
		return request, "", nil
	}
	server, network, key, err := invite.Parse(link)
	if err != nil {
		if looksLikeCutInvite(link) {
			return nil, "", fmt.Errorf("%w. If it was pasted without quotes, the shell cut it short at the & sign: put the whole link in double quotes. %s", err, flagsStillWork)
		}
		return nil, "", fmt.Errorf("%w. %s", err, flagsStillWork)
	}
	var given []string
	for _, flag := range []string{"--server", "--network", "--auth-key"} {
		if replaced[flag] {
			given = append(given, flag)
		}
	}
	if len(given) > 0 {
		return nil, "", fmt.Errorf("an invite link already carries the server, network and key, so it cannot be combined with %s; --name NAME may still be added", strings.Join(given, ", "))
	}
	request["server"], request["network"], request["auth_key"] = server, network, key
	return request, "Joining " + network + " on " + serverHost(server), nil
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

// serverHost is the part of a control server address a person recognises.
func serverHost(server string) string {
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		return u.Host
	}
	return server
}
