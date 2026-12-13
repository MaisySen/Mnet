package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// The Android service publishes Status while Prepare blocks, so that the
// approval link reaches the page. That only works if Status stays readable
// during a pending join and Close ends the wait.
func TestStatusReportsPendingApprovalWhilePrepareBlocks(t *testing.T) {
	const link = "https://control.invalid/approve/fixture"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "pending", NodeToken: "fixture-token", ApprovalURL: link})
	}))
	defer srv.Close()
	n, err := NewNode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := n.Prepare(srv.URL, "home", "phone", "")
		done <- err
	}()
	var st struct {
		Status      string `json:"status"`
		ApprovalURL string `json:"approval_url"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st.Status, st.ApprovalURL = "", ""
		if err := json.Unmarshal([]byte(n.Status()), &st); err != nil {
			t.Fatal(err)
		}
		if st.Status == "waiting-approval" {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Prepare returned before approval: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	if st.Status != "waiting-approval" || st.ApprovalURL != link {
		n.Close()
		<-done
		t.Fatalf("status during pending Prepare = %q, approval_url = %q", st.Status, st.ApprovalURL)
	}
	n.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled Prepare reported success")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not end the pending Prepare")
	}
	if err := json.Unmarshal([]byte(n.Status()), &st); err != nil {
		t.Fatal(err)
	}
	if st.Status != "down" {
		t.Fatalf("status after canceled Prepare = %q", st.Status)
	}
}
