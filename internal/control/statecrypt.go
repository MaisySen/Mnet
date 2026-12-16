package control

// The registry kept in Multies (-state-store multies) travels as one sealed
// blob. Multies stores the text and never reads it; only a control server
// holding MNET_STATE_KEY can open it.
//
// Blob: "MNS1", the 8-byte key id (the first 8 bytes of SHA-256 of the key),
// a 12-byte random nonce, then AES-256-GCM ciphertext and tag. Associated
// data: "mnet-state-v2|", the scope, "|" and the generation the blob is
// stored as, so a blob opens only as the generation it was written for: an
// old blob stored again as a newer generation does not open. Plaintext:
// gzip of the compact JSON envelope, whose generation must match too. On
// the wire it is base64url without padding.

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
)

const (
	stateBlobMagic = "MNS1"
	stateADPrefix  = "mnet-state-v2|"
	// stateMaxChars is the longest blob Multies accepts, in characters of
	// its base64url form. A larger one is never sent.
	stateMaxChars = 900_000
	// stateWarnChars is where a warning is logged: 70% of the limit.
	stateWarnChars = 630_000
	// maxStatePlain bounds the opened JSON, far above any real registry.
	maxStatePlain = 64 << 20
	stateKeyIDLen = 8
	stateNonceLen = 12
)

// statePattern is the form of a state scope, as Multies checks it.
var statePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,62}$`)

// ValidStateScope reports whether scope may name a stored state.
func ValidStateScope(scope string) bool { return statePattern.MatchString(scope) }

var (
	// errStateKeyMismatch: the blob was sealed with a key this server does
	// not hold (neither MNET_STATE_KEY nor MNET_STATE_KEY_PREVIOUS).
	errStateKeyMismatch = errors.New("the state key does not match the stored state")
	// errStateUnreadable: the blob is not a sealed state for this scope.
	errStateUnreadable = errors.New("the stored state could not be read")
)

// stateKey is one 32-byte AES-256 key and its id. It never prints the key.
type stateKey struct {
	aead cipher.AEAD
	id   [stateKeyIDLen]byte
}

func (*stateKey) String() string   { return "state key" }
func (*stateKey) GoString() string { return "state key" }

// parseStateKey reads 32 random bytes written as base64url without padding
// (43 characters). Errors never repeat the value.
func parseStateKey(text string) (*stateKey, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(text) != 43 || len(raw) != 32 {
		return nil, errors.New("the state key must be 32 random bytes written as base64url without padding (43 characters)")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, errors.New("the state key could not be used")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("the state key could not be used")
	}
	sum := sha256.Sum256(raw)
	k := &stateKey{aead: aead}
	copy(k.id[:], sum[:stateKeyIDLen])
	return k, nil
}

// stateKeys are the key every write uses and, during a rotation, the one
// before it, accepted for reading only.
type stateKeys struct {
	current  *stateKey
	previous *stateKey // nil when none
}

// stateUsage is the awake-time meter carried across restarts.
type stateUsage struct {
	Month  string `json:"month"`
	AwakeS int64  `json:"awake_s"`
}

// stateEnvelope is the sealed plaintext. Data is exactly the object the
// state file holds.
type stateEnvelope struct {
	V          int             `json:"v"`
	Scope      string          `json:"scope"`
	Generation int64           `json:"generation"`
	SavedAt    int64           `json:"saved_at"`
	Usage      stateUsage      `json:"usage"`
	Data       json.RawMessage `json:"data"`
}

func stateAD(scope string, generation int64) []byte {
	return []byte(stateADPrefix + scope + "|" + strconv.FormatInt(generation, 10))
}

// sealState returns the blob text for env, sealed with key for scope and
// for the generation env names.
func sealState(key *stateKey, scope string, env stateEnvelope) (string, error) {
	if key == nil {
		return "", errors.New("no state key")
	}
	env.V, env.Scope = 1, scope
	plain, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	if _, err = zw.Write(plain); err != nil {
		return "", err
	}
	if err = zw.Close(); err != nil {
		return "", err
	}
	blob := make([]byte, 0, len(stateBlobMagic)+stateKeyIDLen+stateNonceLen+packed.Len()+key.aead.Overhead())
	blob = append(blob, stateBlobMagic...)
	blob = append(blob, key.id[:]...)
	nonce := make([]byte, stateNonceLen)
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	blob = append(blob, nonce...)
	blob = key.aead.Seal(blob, nonce, packed.Bytes(), stateAD(scope, env.Generation))
	return base64.RawURLEncoding.EncodeToString(blob), nil
}

// openState opens a blob for scope stored as generation, with the current
// key or the previous one, and reports whether it took the previous one. A
// key id that matches neither is errStateKeyMismatch; anything else wrong,
// a blob sealed for another generation included, is errStateUnreadable.
func openState(keys stateKeys, scope, text string, generation int64) (stateEnvelope, bool, error) {
	var env stateEnvelope
	blob, err := base64.RawURLEncoding.Strict().DecodeString(text)
	head := len(stateBlobMagic) + stateKeyIDLen + stateNonceLen
	if err != nil || len(blob) < head+16 || string(blob[:len(stateBlobMagic)]) != stateBlobMagic {
		return env, false, errStateUnreadable
	}
	id := blob[len(stateBlobMagic) : len(stateBlobMagic)+stateKeyIDLen]
	key, previous := keys.current, false
	if key == nil || !bytes.Equal(id, key.id[:]) {
		key, previous = keys.previous, true
		if key == nil || !bytes.Equal(id, key.id[:]) {
			return env, false, errStateKeyMismatch
		}
	}
	nonce := blob[len(stateBlobMagic)+stateKeyIDLen : head]
	packed, err := key.aead.Open(nil, nonce, blob[head:], stateAD(scope, generation))
	if err != nil {
		return env, false, errStateUnreadable
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return env, false, errStateUnreadable
	}
	plain, err := io.ReadAll(io.LimitReader(zr, maxStatePlain+1))
	if err != nil || len(plain) > maxStatePlain {
		return env, false, errStateUnreadable
	}
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&env); err != nil || dec.More() {
		return stateEnvelope{}, false, errStateUnreadable
	}
	if env.V != 1 || env.Scope != scope || env.Generation != generation || len(bytes.TrimSpace(env.Data)) == 0 || bytes.TrimSpace(env.Data)[0] != '{' {
		return stateEnvelope{}, false, errStateUnreadable
	}
	return env, previous, nil
}

// newStateID is 22 random characters from [A-Za-z0-9_-]: a write id or a
// writer id.
func newStateID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// stateChecksum is base64url without padding of SHA-256 over the blob text.
func stateChecksum(blob string) string {
	sum := sha256.Sum256([]byte(blob))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
