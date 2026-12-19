package bind

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
)

func initiationLike() []byte {
	msg := make([]byte, device.MessageInitiationSize)
	binary.LittleEndian.PutUint32(msg, device.MessageInitiationType)
	rand.Read(msg[4:])
	return msg
}

// A probe sends one handshake initiation to every address of a device, so
// several copies can arrive at once, over IPv4 and IPv6 or at two addresses
// of one socket. wireguard-go checks an initiation for a replay and records
// it in two steps, on several goroutines, so two copies handled together
// can both be taken: the device then answers twice and keeps the keys of
// the second answer, while the sender took the first, and what the sender
// sends is refused until a new handshake. The bind passes on only the
// first copy. Other packets, and a new initiation, pass as before.
func TestOnlyTheFirstCopyOfAnInitiationReachesWireGuard(t *testing.T) {
	needIPv6(t)
	b := New()
	defer b.Close()
	fns, port, err := b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan []byte, 16)
	for _, i := range []int{0, 2} {
		go func(fn func() ([]byte, bool)) {
			for {
				data, ok := fn()
				if !ok {
					return
				}
				got <- data
			}
		}(func() ([]byte, bool) {
			bufs, sizes, eps := [][]byte{make([]byte, 2048)}, make([]int, 1), make([]conn.Endpoint, 1)
			n, err := fns[i](bufs, sizes, eps)
			if err != nil || n != 1 {
				return nil, false
			}
			return append([]byte(nil), bufs[0][:sizes[0]]...), true
		})
	}
	send := func(network, addr string, msg []byte) {
		c, err := net.Dial(network, net.JoinHostPort(addr, strconv.Itoa(int(port))))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write(msg)
	}
	first := initiationLike()
	send("udp4", "127.0.0.1", first)
	send("udp4", "127.0.0.2", first)
	send("udp6", "::1", first)
	transport := []byte{4, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28}
	send("udp4", "127.0.0.1", transport)
	send("udp4", "127.0.0.1", transport)
	second := initiationLike()
	send("udp6", "::1", second)
	var initiations, others int
	deadline := time.After(time.Second)
	for done := false; !done; {
		select {
		case msg := <-got:
			if len(msg) == device.MessageInitiationSize {
				initiations++
			} else {
				others++
			}
		case <-deadline:
			done = true
		}
	}
	if initiations != 2 || others != 2 {
		t.Fatalf("WireGuard got %d initiations (want the first copy of each of 2) and %d other packets (want 2)", initiations, others)
	}
}
