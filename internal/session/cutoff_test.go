package session

import (
	"net"
	"testing"
	"time"
)

// With the system's own TCP: a viewer that takes nothing more, with a full
// queue of pictures behind it, still hears of the end at once.
func TestCutOffDoesNotWaitForWhatIsQueued(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	viewer, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	host, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		for b := make([]byte, 1<<20); ; {
			if _, err := host.Write(b); err != nil {
				return
			}
		}
	}()
	time.Sleep(200 * time.Millisecond) // the buffers are full
	began := time.Now()
	CutOff(host)
	host.Close()
	<-wrote
	// Writing finds out without reading what is queued.
	_ = viewer.SetWriteDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, err = viewer.Write([]byte("ping")); err != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("heard after %s: %v", took, err)
	}
	CutOff(nil) // nothing to cut
}
