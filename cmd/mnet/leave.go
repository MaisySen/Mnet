package main

import "fintex.au/mnet/internal/daemon"

// leaveLine is the one sentence `mnet leave` prints.
func leaveLine(result daemon.LeaveResult) string {
	if !result.Left {
		return "This device is not on a network."
	}
	name := result.Network
	if name == "" {
		name = "the network"
	}
	if !result.ServerTold {
		return "Left " + name + " on this device, but the server could not be told. Remove this device in the dashboard if it is still listed."
	}
	return "Left " + name + ". This device is no longer on it."
}
