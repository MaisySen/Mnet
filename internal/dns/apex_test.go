package dns

import (
	"sync/atomic"
	"testing"

	"github.com/miekg/dns"
)

// The zone test matched names ending in ".mnet." only, so the bare zone name
// was not ours: it went to the upstream resolver, which told an outside
// party that this machine uses the private zone and let that party answer.
func TestZoneApexIsAnsweredLocallyNotForwarded(t *testing.T) {
	var forwarded atomic.Int32
	useTestUpstream(t, dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		forwarded.Add(1)
		reply := new(dns.Msg)
		reply.SetReply(r)
		reply.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 30}, A: []byte{203, 0, 113, 9}}}
		_ = w.WriteMsg(reply)
	}))
	s, _ := New("127.0.0.1")
	s.Update(testMap())
	for _, name := range []string{"mnet.", "MNET.", "Mnet."} {
		for _, kind := range []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeSOA, dns.TypeNS, dns.TypeANY} {
			r := new(dns.Msg)
			r.SetQuestion(name, kind)
			w := new(responseCapture)
			s.handle(w, r)
			// The zone exists and has names below it, so this is an empty
			// answer rather than the denial an unknown name below it gets.
			if w.reply == nil || w.reply.Rcode != dns.RcodeSuccess || len(w.reply.Answer) != 0 {
				t.Fatalf("%s type %d: %+v", name, kind, w.reply)
			}
		}
	}
	if forwarded.Load() != 0 {
		t.Fatalf("zone apex was forwarded upstream %d times", forwarded.Load())
	}
	// A name that only ends in the same letters is not in the zone.
	r := new(dns.Msg)
	r.SetQuestion("notmnet.", dns.TypeA)
	w := new(responseCapture)
	s.handle(w, r)
	if forwarded.Load() != 1 || w.reply == nil || len(w.reply.Answer) != 1 {
		t.Fatal("a different top-level name was not forwarded")
	}
}
