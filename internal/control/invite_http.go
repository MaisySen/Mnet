package control

import (
	"log"
	"net/http"
	"strings"
	"time"

	"fintex.au/mnet/internal/invite"
	"fintex.au/mnet/internal/netmap"
)

// inviteLifetime is how long an invite can be used. The dashboard says
// "Works once, for 24 hours" beside every invite it shows.
const inviteLifetime = 24 * time.Hour

// inviteNote marks an invite's key in the auth key list.
const inviteNote = "invite"

// handleAdminInvite makes the one thing a person needs to add a device: a
// link that names this server and the network and carries a one-time key.
// The key is an ordinary auth key, so joining with it is unchanged.
func (s *Server) handleAdminInvite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NetworkID string `json:"network_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	// Apps and the command line accept an invite only for an https server
	// or one on this machine. Refuse before a key exists, with what to
	// change, instead of answering with a link nobody can use.
	if _, _, _, err := invite.Parse(invite.Link(s.publicBase, "home", "mnet_"+strings.Repeat("0", 32))); err != nil {
		writeErr(w, http.StatusConflict, "invites need this server's public address to start with https; restart it with an https -base-url, then try again")
		return
	}
	k, ok := s.createAuthKey(w, r, "invite_create", body.NetworkID, inviteNote, false, inviteLifetime)
	if !ok {
		return
	}
	link, rows, err := s.inviteLink(k)
	if err != nil {
		// Not reachable with a valid store. Leave no key behind that nobody
		// was given, and keep the cause out of the answer.
		log.Printf("create invite: %v", err)
		if err := s.store.DeleteAuthKey(k.ID); err != nil {
			log.Printf("create invite: unused key %s was not removed: %v", k.ID, err)
		}
		writeErr(w, http.StatusInternalServerError, "the invite could not be made; check the server log")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Link      string    `json:"link"`
		ExpiresAt time.Time `json:"expires_at"`
		QR        []string  `json:"qr"`
	}{link, *k.ExpiresAt, rows})
}

// inviteLink builds the link for a freshly made invite key and its QR code,
// and checks the link is one every client will accept.
func (s *Server) inviteLink(k *netmap.AuthKey) (string, []string, error) {
	network := s.store.Network(k.NetworkID)
	if network == nil || k.ExpiresAt == nil {
		return "", nil, ErrNotFound
	}
	link := invite.Link(s.publicBase, network.Name, k.Key)
	if _, _, _, err := invite.Parse(link); err != nil {
		return "", nil, err
	}
	rows, err := inviteQR(link)
	return link, rows, err
}
