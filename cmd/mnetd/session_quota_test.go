package main

import (
	"testing"

	"fintex.au/mnet/internal/session"
)

// MNET_RECEIVE_QUOTA_MIB sizes the received-files quota. Anything that is
// not a plain positive size keeps the safe default rather than disabling the
// limit or making it unbounded.
func TestSessionReceiveQuotaSetting(t *testing.T) {
	for _, c := range []struct {
		value string
		bytes int64
		ok    bool
	}{
		{"", session.DefaultReceiveQuotaBytes, true},
		{"1", 1 << 20, true},
		{"512", 512 << 20, true},
		{"1048576", 1 << 40, true},
		{"0", session.DefaultReceiveQuotaBytes, false},
		{"-5", session.DefaultReceiveQuotaBytes, false},
		{"1048577", session.DefaultReceiveQuotaBytes, false},
		{"99999999999999999999", session.DefaultReceiveQuotaBytes, false},
		{"12GB", session.DefaultReceiveQuotaBytes, false},
		{" 64", session.DefaultReceiveQuotaBytes, false},
		{"unlimited", session.DefaultReceiveQuotaBytes, false},
	} {
		quota, err := sessionReceiveQuota(c.value)
		if quota == nil {
			t.Fatalf("%q: no quota at all", c.value)
		}
		got := quota.Bytes
		if got <= 0 {
			got = session.DefaultReceiveQuotaBytes
		}
		if got != c.bytes || (err == nil) != c.ok {
			t.Errorf("MNET_RECEIVE_QUOTA_MIB=%q: %d bytes, err=%v; want %d bytes, accepted=%v", c.value, got, err, c.bytes, c.ok)
		}
	}
}
