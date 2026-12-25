package daemon

// movedServers are control servers that live at a new address: the same
// server, with the same devices and credentials. A device that joined at the
// old address goes on at the new one without joining again. Only addresses
// built in here count: nothing a server or a person says can move a device's
// credential to another server.
var movedServers = map[string]string{
	"https://mnet-control.onrender.com": "https://mnet.multies.si",
}

// CurrentServer is the address where the control server at server is now:
// server itself unless it moved.
func CurrentServer(server string) string {
	for old, now := range movedServers {
		if sameAddress(server, old) {
			return now
		}
	}
	return server
}
