//go:build multiesrig

package multiesrig

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"
)

// floodClient is shared by every flood call, with a bounded number of
// connections, so the flood stays a flood of requests and not of sockets.
var floodClient = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxConnsPerHost: 16, MaxIdleConnsPerHost: 16}}

// postFrom posts JSON to control through the phones' tap as a client at addr.
func postFrom(url, addr string, body any) (int, []byte) {
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if addr != "" {
		req.Header.Set("X-Forwarded-For", addr)
	}
	res, err := floodClient.Do(req)
	if err != nil {
		return -1, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

// floodEnroll is one enrollment with a made-up add code from addr, done
// properly otherwise (a real key and a correct proof), as anyone who
// reaches control can. It returns control's answer to the enrollment, or
// to the begin when that was refused.
func (r *rig) floodEnroll(addr string) int {
	priv := make([]byte, 32)
	rand.Read(priv)
	pub, err := curve25519.X25519(priv, curve25519.Basepoint)
	if err != nil {
		return -2
	}
	pubKey := base64.StdEncoding.EncodeToString(pub)
	st, body := postFrom(r.phoneControl()+"/api/multies/enroll/begin", addr, map[string]string{"pubkey": pubKey})
	if st != 200 {
		return st
	}
	var begun struct {
		Nonce     string `json:"nonce"`
		ServerKey string `json:"server_key"`
	}
	json.Unmarshal(body, &begun)
	nonce, _ := base64.RawURLEncoding.DecodeString(begun.Nonce)
	server, _ := base64.RawURLEncoding.DecodeString(begun.ServerKey)
	shared, err := curve25519.X25519(priv, server)
	if err != nil {
		return -2
	}
	mac := hmac.New(sha256.New, shared)
	mac.Write(nonce)
	st, _ = postFrom(r.phoneControl()+"/api/multies/enroll", addr, map[string]any{
		"pubkey": pubKey, "name": "flood", "device_name": "Flood", "platform": "android",
		"nonce": begun.Nonce, "proof": base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), "add_code": randomText(),
	})
	return st
}

// flood runs floodEnroll par at a time until stop is closed, with addr
// choosing each attempt's address, and counts the answers.
func (r *rig) flood(par int, addr func(n int) string, stop <-chan struct{}) func() string {
	var mu sync.Mutex
	counts := map[int]int{}
	var order []int
	var wg sync.WaitGroup
	n := 0
	for w := 0; w < par; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				mu.Lock()
				n++
				i := n
				mu.Unlock()
				st := r.floodEnroll(addr(i))
				// About 60 attempts a second at most: 30 times control's cap
				// on joins, without exhausting this process.
				time.Sleep(100 * time.Millisecond)
				mu.Lock()
				if _, ok := counts[st]; !ok {
					order = append(order, st)
				}
				counts[st]++
				mu.Unlock()
			}
		}()
	}
	return func() string {
		wg.Wait()
		var parts []string
		for _, s := range order {
			parts = append(parts, fmt.Sprintf("%d x%d", s, counts[s]))
		}
		return fmt.Sprintf("%d attempts: %s", n, strings.Join(parts, ", "))
	}
}

// stateRow is one stored generation of control's state in Multies.
type stateRow struct {
	Generation int    `json:"generation"`
	Epoch      int    `json:"epoch"`
	WriteID    string `json:"write_id"`
}

func (r *rig) stateRows() []stateRow {
	var rows []stateRow
	json.Unmarshal([]byte(r.sql(`SELECT generation, epoch, write_id FROM mnet_control_state WHERE scope = ? ORDER BY generation DESC`, stateScope)), &rows)
	return rows
}

// firstGood is how long after from the phone with nodeID first got a map.
func (r *rig) firstGood(nodeID string, from time.Time, limit time.Duration) (time.Duration, bool) {
	return eventually(limit, func() bool {
		for _, ex := range r.app.since(from, both(byNode(nodeID), pathIs("GET", "/api/map"))) {
			if ex.Status == 200 {
				return true
			}
		}
		return false
	})
}
