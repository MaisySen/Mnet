//go:build linux

package daemon

// Roaming support: subscribe to kernel link and address events over
// rtnetlink, so the daemon learns that the machine changed networks when
// it happens.

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// watchNetwork reports each change of the machine's addresses until ctx
// ends. The kernel says when to look; many of its events (a Wi-Fi scan, a
// counter) change nothing, so the addresses decide. Where the kernel feed
// is refused, as it may be inside an app sandbox, it polls instead.
func watchNetwork(ctx context.Context, w *addressWatch, changed func()) {
	w.rebase()
	fed := watchNetlink(ctx, func() {
		if w.changed() {
			changed()
		}
	})
	if !fed {
		pollAddresses(ctx, addressPollInterval, w, changed)
	}
}

// watchNetlink calls event for every batch of link or address events until
// ctx ends, and then returns true. It returns false when the feed is not
// available or broke.
func watchNetlink(ctx context.Context, event func()) bool {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_ROUTE)
	if err != nil {
		return false
	}
	sa := &unix.SockaddrNetlink{
		Family: unix.AF_NETLINK,
		Groups: unix.RTMGRP_LINK | unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV6_IFADDR,
	}
	if err := unix.Bind(fd, sa); err != nil {
		unix.Close(fd)
		return false
	}
	// As a file the socket waits in the runtime's poller, where closing it
	// ends a read at once.
	f := os.NewFile(uintptr(fd), "rtnetlink")
	defer f.Close()
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	buf := make([]byte, 8192)
	for {
		n, err := f.Read(buf)
		switch {
		case ctx.Err() != nil:
			return true
		case err == nil && n > 0:
			event()
		case errors.Is(err, unix.ENOBUFS):
			// The kernel dropped events this socket was too slow for.
			event()
		default:
			return false
		}
	}
}
