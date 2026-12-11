package main

import (
	"errors"
	"net/url"
	"strings"

	"fintex.au/mnet/internal/invite"
)

// upRequest turns the words after `mnet up` into the local Up request, plus
// one line to show the person when an invite link chose the target. The
// line names the network and the server's host, never the key.
func upRequest(args []string) (request map[string]any, notice string, err error) {
	request = map[string]any{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--server", "--network", "--name", "--auth-key", "--exit-node":
			if i+1 >= len(args) {
				return nil, "", errors.New(args[i] + " needs a value")
			}
			key := strings.TrimPrefix(args[i], "--")
			request[strings.ReplaceAll(key, "-", "_")] = args[i+1]
			i++
		case "--advertise-routes":
			if i+1 >= len(args) {
				return nil, "", errors.New("--advertise-routes needs a value")
			}
			request["advertise_routes"] = strings.Split(args[i+1], ",")
			i++
		case "--reset-routing":
			request["reset_routing"] = true
		case "--advertise-exit-node":
			request["advertise_exit_node"] = true
		default:
			server, network, key, inviteErr := invite.Parse(args[i])
			if inviteErr != nil {
				return nil, "", errors.New("unknown flag " + args[i])
			}
			request["server"], request["network"], request["auth_key"] = server, network, key
			notice = "Joining " + network + " on " + serverHost(server)
		}
	}
	return request, notice, nil
}

// serverHost is the part of a control server address a person recognises.
func serverHost(server string) string {
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		return u.Host
	}
	return server
}
