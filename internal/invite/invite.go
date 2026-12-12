// Package invite reads and writes the one link a person needs to add a
// device to a network.
//
// The link people share is
//
//	https://HOST[:PORT]/invite#n=NETWORK&k=KEY
//
// The network and key sit after the '#', so a browser never sends them to
// the server or to another site. The page at /invite hands the same three
// values to an installed app as
//
//	mnet://invite?s=<origin>&n=NETWORK&k=KEY
//
// Both forms mean the same thing on every device. The Android app holds a
// copy of these rules in Invite.java with the same test cases.
package invite

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// maxLink bounds what is parsed at all; a real invite is far shorter.
const maxLink = 512

var (
	networkForm = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
	keyForm     = regexp.MustCompile(`^mnet_[A-Za-z0-9_-]{16,128}$`)
	// The host is shown to the person as the thing to trust: plain ASCII,
	// or an IPv6 address in brackets.
	hostForm = regexp.MustCompile(`^([a-z0-9]([a-z0-9._-]*[a-z0-9.])?|\[[0-9a-f:.]*:[0-9a-f:.]*\])$`)
	portForm = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// ErrNotInvite is returned for anything that is not a usable invite. The
// text is written for the person who pasted or opened the link.
var ErrNotInvite = errors.New("that is not a Mnet invite link; ask whoever invited you to send it again")

// Parse returns the control server origin, network name and one-time key
// an invite carries.
func Parse(link string) (server, network, key string, err error) {
	link = strings.TrimSpace(link)
	if link == "" || len(link) > maxLink {
		return "", "", "", ErrNotInvite
	}
	u, err := url.Parse(link)
	if err != nil {
		return "", "", "", ErrNotInvite
	}
	var values url.Values
	switch strings.ToLower(u.Scheme) {
	case "mnet":
		if u.Host != "invite" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.Fragment != "" {
			return "", "", "", ErrNotInvite
		}
		values, err = url.ParseQuery(u.RawQuery)
		if err != nil || len(values["s"]) != 1 {
			return "", "", "", ErrNotInvite
		}
		origin, perr := url.Parse(values.Get("s"))
		if perr != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
			return "", "", "", ErrNotInvite
		}
		server, err = originOf(origin)
	case "http", "https":
		if u.EscapedPath() != "/invite" || u.RawQuery != "" {
			return "", "", "", ErrNotInvite
		}
		values, err = url.ParseQuery(u.EscapedFragment())
		if err != nil {
			return "", "", "", ErrNotInvite
		}
		server, err = originOf(u)
	default:
		return "", "", "", ErrNotInvite
	}
	if err != nil || len(values["n"]) != 1 || len(values["k"]) != 1 {
		return "", "", "", ErrNotInvite
	}
	network, key = values.Get("n"), values.Get("k")
	if !networkForm.MatchString(network) || !keyForm.MatchString(key) {
		return "", "", "", ErrNotInvite
	}
	return server, network, key, nil
}

// originOf returns scheme://host[:port] for a server an invite may name:
// https anywhere, plain http only on this machine.
func originOf(u *url.URL) (string, error) {
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if u.User != nil || u.Hostname() == "" || u.Opaque != "" {
		return "", ErrNotInvite
	}
	name, port := host, ""
	if colon := strings.LastIndexByte(host, ':'); colon > strings.LastIndexByte(host, ']') {
		name, port = host[:colon], host[colon+1:]
		if n, err := strconv.Atoi(port); !portForm.MatchString(port) || err != nil || n > 65535 {
			return "", ErrNotInvite
		}
	}
	if !hostForm.MatchString(name) {
		return "", ErrNotInvite
	}
	switch scheme {
	case "https":
	case "http":
		name := strings.ToLower(u.Hostname())
		if ip := net.ParseIP(name); name != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", ErrNotInvite
		}
	default:
		return "", ErrNotInvite
	}
	return scheme + "://" + host, nil
}

// Link builds the invite a person shares.
func Link(baseURL, network, key string) string {
	return strings.TrimRight(baseURL, "/") + "/invite#n=" + url.QueryEscape(network) + "&k=" + url.QueryEscape(key)
}

// AppLink builds the form that opens an installed app.
func AppLink(baseURL, network, key string) string {
	return "mnet://invite?s=" + url.QueryEscape(strings.TrimRight(baseURL, "/")) + "&n=" + url.QueryEscape(network) + "&k=" + url.QueryEscape(key)
}
