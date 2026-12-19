package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"fintex.au/mnet/internal/controlclient"
)

// LeaveResult says what a leave did.
type LeaveResult struct {
	// Left is false when the device was on no network: nothing was changed.
	Left bool `json:"left"`
	// Network is the network that was left.
	Network string `json:"network,omitempty"`
	// ServerTold is false when the control server holds this device and
	// could not be asked to remove it. The device left all the same; its
	// entry stays in the dashboard until the owner removes it there.
	ServerTold bool `json:"server_told"`
}

// leaveNotifyTimeout bounds the request that tells the control server. A
// device must be able to leave while it is offline or its server is gone.
var leaveNotifyTimeout = 5 * time.Second

// Leave takes this device out of its network: it stops the mesh, asks the
// control server to remove the device, and removes the saved identity and
// join details, so the next Up may name any server and network and joins
// as a new device with a new key.
//
// Telling the server is best effort. The error is only for a saved identity
// that could not be removed; the device is then still enrolled here.
//
// lifecycleMu is held from the stop to the removal. Every writer of the
// state file runs under it or inside a loop the stop has ended, so nothing
// can save the old identity again once it is gone.
func (d *Daemon) Leave() (LeaveResult, error) {
	d.retire()
	d.lifecycleMu.Lock()
	defer d.lifecycleMu.Unlock()
	d.stopLocked()

	d.mu.Lock()
	server, network := d.state.Server, d.state.Network
	id, token := d.state.NodeID, d.state.NodeToken
	if d.lastMap != nil && d.lastMap.Network.Name != "" {
		network = d.lastMap.Network.Name
	}
	d.mu.Unlock()
	if server == "" && network == "" && id == "" && token == "" {
		return LeaveResult{}, nil
	}
	result := LeaveResult{Left: true, Network: network, ServerTold: true}
	if id != "" && token != "" {
		ctx, cancel := context.WithTimeout(context.Background(), leaveNotifyTimeout)
		err := (&controlclient.Client{Base: server, NodeID: id, Token: token}).Leave(ctx)
		cancel()
		if err != nil {
			result.ServerTold = false
			log.Printf("mnetd: leave: the control server was not told (%v); leaving on this device only", err)
		}
	}

	d.mu.Lock()
	if err := os.Remove(statePath(d.cfg.StateDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		d.mu.Unlock()
		return LeaveResult{Network: network, ServerTold: result.ServerTold}, fmt.Errorf("remove saved identity: %w", err)
	}
	*d.state = State{}
	d.workspace = false
	d.cc = nil
	d.lastMap = nil
	d.lastErr = ""
	d.dnsErr = ""
	d.mu.Unlock()
	d.sharing.Reset()
	// What the stopped loops remembered about the old network.
	d.peersMu.Lock()
	d.peers = map[string]*peerTrack{}
	d.peersMu.Unlock()
	d.stunMu.Lock()
	d.stunResult, d.stunResult6 = "", ""
	d.stunMu.Unlock()
	d.lan.Store(nil)
	d.endpoints = endpointReports{now: d.endpoints.now}
	log.Printf("mnetd: left the network; the saved identity was removed")
	return result, nil
}
