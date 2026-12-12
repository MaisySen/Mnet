package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// The phone apps choose their wording from LastFailureCode. These cases run
// the real engine against a control server that answers the way the real one
// does, so a reworded engine error cannot silently change what a person reads.
func TestPrepareFailureCodes(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
	}
	cases := []struct {
		name    string
		handler http.HandlerFunc
		key     string
		want    string
	}{
		{"wrong network name", status(http.StatusNotFound), "", FailureNetworkNotFound},
		{"enrollment key refused", status(http.StatusForbidden), "fixture-key", FailureKeyRejected},
		{"device refused without a key", status(http.StatusForbidden), "", FailureDeviceRefused},
		{"saved device credential refused", status(http.StatusUnauthorized), "", FailureDeviceRefused},
		{"server rate limit", status(http.StatusTooManyRequests), "", FailureServerBusy},
		{"server fault", status(http.StatusInternalServerError), "", FailureServerError},
		{"request refused as malformed", status(http.StatusBadRequest), "", FailureRequestRejected},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(c.handler)
			defer srv.Close()
			n, err := NewNode(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			if n.LastFailureCode() != FailureNone {
				t.Fatalf("new node reports failure %q", n.LastFailureCode())
			}
			_, err = n.Prepare(srv.URL, "home", "phone", c.key)
			if err == nil {
				t.Fatal("Prepare succeeded against a refusing server")
			}
			if got := n.LastFailureCode(); got != c.want {
				t.Fatalf("failure code = %q, want %q (error: %v)", got, c.want, err)
			}
		})
	}
}

func TestPrepareFailureCodeForUnreachableServer(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	address := srv.URL
	srv.Close()
	n, err := NewNode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	_, err = n.Prepare(address, "home", "phone", "fixture-key")
	if err == nil {
		t.Fatal("Prepare reached a closed server")
	}
	if got := n.LastFailureCode(); got != FailureServerUnreachable {
		t.Fatalf("failure code = %q, want %q (error: %v)", got, FailureServerUnreachable, err)
	}
	// The address can carry a credential. It must not come back in the text.
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "http") {
		t.Fatalf("error text names the server address: %v", err)
	}
}

func TestPrepareFailureCodeWhenApprovalIsDenied(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/join" {
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "pending", NodeToken: "fixture-token", ApprovalURL: "https://control.invalid/approve/fixture"})
			return
		}
		// The administrator denied the request: its pending record is gone.
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	n, err := NewNode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err = n.Prepare(srv.URL, "home", "phone", ""); err == nil {
		t.Fatal("Prepare succeeded after denial")
	}
	if got := n.LastFailureCode(); got != FailureApprovalDenied {
		t.Fatalf("failure code = %q, want %q (error: %v)", got, FailureApprovalDenied, err)
	}
}

func TestClosingDuringPrepareIsNotReportedAsAFault(t *testing.T) {
	entered := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "pending", NodeToken: "fixture-token", ApprovalURL: "https://control.invalid/approve/fixture"})
		select {
		case entered <- struct{}{}:
		default:
		}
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
	<-entered
	n.Close()
	if err := <-done; err == nil {
		t.Fatal("canceled Prepare reported success")
	}
	if got := n.LastFailureCode(); got != FailureCanceled {
		t.Fatalf("failure code = %q, want %q", got, FailureCanceled)
	}
}

func TestSuccessfulPrepareClearsAnEarlierFailureCode(t *testing.T) {
	refuse := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path == "/api/join" {
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "approved", NodeToken: "fixture-token", Approved: true})
			return
		}
		json.NewEncoder(w).Encode(netmap.Map{Version: 1, Self: netmap.Node{IPv4: "100.64.0.2"}})
	}))
	defer srv.Close()
	n, err := NewNode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.Prepare(srv.URL, "home", "phone", ""); err == nil {
		t.Fatal("Prepare succeeded against a refusing server")
	}
	if n.LastFailureCode() != FailureNetworkNotFound {
		t.Fatalf("failure code = %q", n.LastFailureCode())
	}
	refuse = false
	ip, err := n.Prepare(srv.URL, "home", "phone", "")
	if err != nil || ip != "100.64.0.2" {
		t.Fatalf("Prepare = %q, %v", ip, err)
	}
	if got := n.LastFailureCode(); got != FailureNone {
		t.Fatalf("failure code after success = %q", got)
	}
}
