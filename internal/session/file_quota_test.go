package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// offerFile opens one transfer and reads the receiver's answer.
func offerFile(t *testing.T, client *Mux, name string, payload []byte) (Stream, FileAccept) {
	t.Helper()
	digest := sha256.Sum256(payload)
	s, err := client.Open(PriBulk, FileOffer{Name: name, Size: int64(len(payload)), SHA256: hex.EncodeToString(digest[:])})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.Recv(10 * time.Second)
	if err != nil {
		t.Fatalf("offer %s: %v", name, err)
	}
	var accept FileAccept
	if err = json.Unmarshal(f.Payload, &accept); err != nil {
		t.Fatal(err)
	}
	return s, accept
}

// completeFile sends the payload of an accepted offer and requires publication.
func completeFile(t *testing.T, client *Mux, s Stream, payload []byte) {
	t.Helper()
	if len(payload) > 0 {
		if err := client.SendBytes(s.ID, PriBulk, payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.send(s.ID, msgFin, PriBulk, nil); err != nil {
		t.Fatal(err)
	}
	f, err := s.Recv(10 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ack FileAck
	if err = json.Unmarshal(f.Payload, &ack); err != nil || !ack.OK {
		t.Fatalf("transfer not published: %+v %v", ack, err)
	}
	s.release()
}

func stagedFiles(t *testing.T, dir string) (staged int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".mnet-transfer-") {
			staged++
		}
	}
	return staged
}

// One file is limited to MaxBytes, but nothing limited how many a peer sends:
// distinct names fill the receive directory's disk one maximum-size file at a
// time. A receiver given a quota refuses an offer that would take the
// directory past it, before staging anything, and accepts again once the
// operator has made room.
func TestReceiveQuotaRefusesOffersBeyondCumulativeLimit(t *testing.T) {
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	dir := t.TempDir()
	quota := &ReceiveQuota{Bytes: 10}
	host.OnStream(func(s Stream) { FileReceiver{Mux: host, Dir: dir, MaxBytes: 10, Quota: quota}.Handle(s) })

	s, accept := offerFile(t, client, "a.bin", []byte("sixsix"))
	if !accept.OK {
		t.Fatalf("first file refused: %+v", accept)
	}
	completeFile(t, client, s, []byte("sixsix"))

	s, accept = offerFile(t, client, "b.bin", []byte("sixsix"))
	s.release()
	if accept.OK || !strings.Contains(accept.Reason, "quota") {
		t.Fatalf("12 bytes admitted into a 10 byte quota: %+v", accept)
	}
	if _, err := os.Lstat(filepath.Join(dir, "b.bin")); err == nil || stagedFiles(t, dir) != 0 {
		t.Fatal("refused offer left storage behind")
	}

	s, accept = offerFile(t, client, "c.bin", []byte("four"))
	if !accept.OK {
		t.Fatalf("offer that exactly fills the quota refused: %+v", accept)
	}
	completeFile(t, client, s, []byte("four"))

	s, accept = offerFile(t, client, "d.bin", []byte("x"))
	s.release()
	if accept.OK {
		t.Fatal("offer admitted into a full quota")
	}

	// The quota is what the directory holds now, not a count of past transfers.
	if err := os.Remove(filepath.Join(dir, "a.bin")); err != nil {
		t.Fatal(err)
	}
	s, accept = offerFile(t, client, "e.bin", []byte("sixsix"))
	if !accept.OK {
		t.Fatalf("offer refused after space was freed: %+v", accept)
	}
	completeFile(t, client, s, []byte("sixsix"))
}

// The quota is shared by every session writing to the directory and counts a
// transfer that was admitted but has not arrived yet. Abandoning that
// transfer returns its reservation.
func TestReceiveQuotaCountsInFlightTransfersAcrossSessions(t *testing.T) {
	dir := t.TempDir()
	quota := &ReceiveQuota{Bytes: 10}
	clientA, hostA := pipe(t)
	defer clientA.Close()
	defer hostA.Close()
	clientB, hostB := pipe(t)
	defer clientB.Close()
	defer hostB.Close()
	finishedA := make(chan struct{}, 4)
	hostA.OnStream(func(s Stream) {
		FileReceiver{Mux: hostA, Dir: dir, MaxBytes: 10, Quota: quota}.Handle(s)
		finishedA <- struct{}{}
	})
	hostB.OnStream(func(s Stream) { FileReceiver{Mux: hostB, Dir: dir, MaxBytes: 10, Quota: quota}.Handle(s) })

	pending, accept := offerFile(t, clientA, "slow.bin", []byte("eight..."))
	if !accept.OK {
		t.Fatalf("first offer refused: %+v", accept)
	}
	if err := clientA.SendBytes(pending.ID, PriBulk, []byte("eig")); err != nil {
		t.Fatal(err)
	}
	s, accept := offerFile(t, clientB, "other.bin", []byte("eight..."))
	s.release()
	if accept.OK {
		t.Fatal("a second session was admitted past the quota while the first transfer was in flight")
	}
	// The first sender gives up: its reservation and staged bytes are returned.
	if !clientA.tryReset(pending.ID) {
		t.Fatal("reset not queued")
	}
	pending.release()
	select {
	case <-finishedA:
	case <-time.After(10 * time.Second):
		t.Fatal("abandoned transfer did not finish")
	}
	s, accept = offerFile(t, clientB, "other.bin", []byte("eight..."))
	if !accept.OK {
		t.Fatalf("offer refused after the in-flight transfer was abandoned: %+v", accept)
	}
	completeFile(t, clientB, s, []byte("eight..."))
	if stagedFiles(t, dir) != 0 {
		t.Fatal("staging file left behind")
	}
}

// Empty files cost no bytes, so the quota also bounds how many entries the
// directory may hold.
func TestReceiveQuotaBoundsFileCount(t *testing.T) {
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	dir := t.TempDir()
	quota := &ReceiveQuota{Bytes: 10, Files: 3}
	host.OnStream(func(s Stream) { FileReceiver{Mux: host, Dir: dir, MaxBytes: 10, Quota: quota}.Handle(s) })
	for i, name := range []string{"1.bin", "2.bin", "3.bin", "4.bin"} {
		s, accept := offerFile(t, client, name, nil)
		if i < 3 {
			if !accept.OK {
				t.Fatalf("file %d refused: %+v", i+1, accept)
			}
			completeFile(t, client, s, nil)
			continue
		}
		s.release()
		if accept.OK || !strings.Contains(accept.Reason, "quota") {
			t.Fatalf("a fourth empty file was admitted into a three-file quota: %+v", accept)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatalf("directory holds %d entries (%v), want 3", len(entries), err)
	}
}

// A zero quota value means the documented defaults, never "unlimited".
func TestReceiveQuotaDefaults(t *testing.T) {
	q := &ReceiveQuota{}
	if bytes, files := q.limits(); bytes != DefaultReceiveQuotaBytes || files != DefaultReceiveQuotaFiles {
		t.Fatalf("zero quota resolved to %d bytes, %d files", bytes, files)
	}
	if DefaultReceiveQuotaBytes < DefaultMaxFileBytes {
		t.Fatal("default quota cannot hold one default-size file")
	}
}

// A served host applies its quota to every file stream of the session.
func TestHostOptionsFileQuotaBoundsConfiguredDirectory(t *testing.T) {
	client, hostMux := pipe(t)
	defer client.Close()
	dir := t.TempDir()
	host := ServeHostWithOptions(hostMux, fakeCapturer{img: fixtureJPEG(t, 0)}, nil, 5, HostOptions{FileDir: dir, FileQuota: &ReceiveQuota{Bytes: 10}})
	defer host.Stop()
	source := t.TempDir()
	send := func(name string, size int) error {
		path := filepath.Join(source, name)
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		return SendFile(client, path)
	}
	if err := send("first.bin", 8); err != nil {
		t.Fatal(err)
	}
	if err := send("second.bin", 8); err == nil || !strings.Contains(err.Error(), "quota") {
		t.Fatalf("second file crossed the host quota: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "second.bin")); err == nil {
		t.Fatal("refused file was published")
	}
	if err := send("third.bin", 2); err != nil {
		t.Fatalf("file within the remaining quota refused: %v", err)
	}
}
