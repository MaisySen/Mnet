package control

import (
	"bytes"
	"encoding/base64"
	"errors"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// A stored device token or enrollment key is a bearer secret. Comparing it
// with == or != stops at the first differing byte, which Join already
// avoids. No timing measurement is attempted here: this holds the rule in
// the source, where a later edit would otherwise bring the operator back.
func TestStoredCredentialsAreNeverComparedWithEquality(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	text := func(n ast.Node) string {
		var b bytes.Buffer
		printer.Fprint(&b, fset, n)
		return b.String()
	}
	secret := func(e ast.Expr) bool {
		// The result of a comparison function is not the credential.
		if _, call := e.(*ast.CallExpr); call {
			return false
		}
		s := text(e)
		return strings.Contains(s, "NodeTokens[") || strings.HasSuffix(s, ".Key") || strings.HasSuffix(s, ".NodeToken") || strings.HasSuffix(s, ".AuthKey") || s == "adminPassword" || strings.HasSuffix(s, ".adminPassword")
	}
	constantTime := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BinaryExpr:
					if x.Op != token.EQL && x.Op != token.NEQ {
						return true
					}
					// Presence checks against the empty string reveal nothing.
					if text(x.X) == `""` || text(x.Y) == `""` {
						return true
					}
					if secret(x.X) || secret(x.Y) {
						t.Errorf("%s: %s compares a stored credential with %s in %s", fset.Position(x.Pos()), text(x), x.Op, fn.Name.Name)
					}
				case *ast.CallExpr:
					if text(x.Fun) == "subtle.ConstantTimeCompare" {
						constantTime[fn.Name.Name] = true
					}
				}
				return true
			})
		}
	}
	for _, fn := range []string{"AuthorizeNode", "Join", "findAuthKeyLocked", "handleAdminLogin"} {
		if !constantTime[fn] {
			t.Errorf("%s does not use subtle.ConstantTimeCompare for its credential", fn)
		}
	}
}

// The comparison rule must not change what is accepted.
func TestAuthorizeNodeAcceptsOnlyTheExactToken(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	network, err := st.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	joined, err := st.Join(netmap.JoinRequest{Network: "home", Name: "device", PubKey: base64.StdEncoding.EncodeToString(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := st.AuthorizeNode(joined.NodeID, joined.NodeToken); err != nil || n.ID != joined.NodeID {
		t.Fatalf("exact token refused: %v", err)
	}
	for _, bad := range []string{"", joined.NodeToken[:len(joined.NodeToken)-1], joined.NodeToken + "x", strings.ToUpper(joined.NodeToken), "x" + joined.NodeToken[1:]} {
		if _, err := st.AuthorizeNode(joined.NodeID, bad); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("token %q: %v", bad, err)
		}
	}
	if _, err := st.AuthorizeNode("node-missing", joined.NodeToken); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown node: %v", err)
	}
	// A record that lost its token must not be opened by an empty one.
	st.mu.Lock()
	delete(st.data.NodeTokens, joined.NodeID)
	st.mu.Unlock()
	if _, err := st.AuthorizeNode(joined.NodeID, ""); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("empty token against a missing stored token: %v", err)
	}
	// Enrollment keys: exact match only, through the same join path.
	key, err := st.CreateAuthKey(network.ID, "", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	pk := make([]byte, 32)
	for i, bad := range []string{key.Key[:len(key.Key)-1], key.Key + "x", strings.ToUpper(key.Key)} {
		pk[0] = byte(i + 1)
		if _, err := st.Join(netmap.JoinRequest{Network: "home", Name: "keyed", PubKey: base64.StdEncoding.EncodeToString(pk), AuthKey: bad}); !errors.Is(err, ErrBadAuthKey) {
			t.Errorf("auth key %q: %v", bad, err)
		}
	}
	pk[0] = 9
	if resp, err := st.Join(netmap.JoinRequest{Network: "home", Name: "keyed", PubKey: base64.StdEncoding.EncodeToString(pk), AuthKey: key.Key}); err != nil || !resp.Approved {
		t.Errorf("exact auth key refused: %v", err)
	}
}
