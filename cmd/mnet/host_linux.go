package main

import "errors"

// runSessionHost: Linux desktops are shared by the daemon itself, which runs
// in the desktop session for that.
func runSessionHost(hostOptions) error {
	return errors.New("mnet session host is for Windows. On a Linux X11 desktop, run the daemon with its own attended host instead: mnetd -session-host -session-attended -session-allow PEER (see docs/desktop-attended-host.md)")
}
