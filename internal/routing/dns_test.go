package routing

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

type dnsWriter struct {
	reply       *dns.Msg
	beforeWrite func()
}

func (w *dnsWriter) LocalAddr() net.Addr  { return &net.UDPAddr{} }
func (w *dnsWriter) RemoteAddr() net.Addr { return &net.UDPAddr{} }
func (w *dnsWriter) WriteMsg(m *dns.Msg) error {
	if w.beforeWrite != nil {
		w.beforeWrite()
	}
	w.reply = m
	return nil
}
func (w *dnsWriter) Write(b []byte) (int, error) { return len(b), nil }
func (w *dnsWriter) Close() error                { return nil }
func (w *dnsWriter) TsigStatus() error           { return nil }
func (w *dnsWriter) TsigTimersOnly(bool)         {}
func (w *dnsWriter) Hijack()                     {}
func TestDNSAnswerWaitsForRouting(t *testing.T) {
	prepared := false
	proxy := DNSProxy{slots: make(chan struct{}, 1), Snapshot: func() (DNSState, error) { return DNSState{}, nil }, Exchange: func(_ context.Context, m *dns.Msg, _ DNSRoute) (*dns.Msg, error) {
		response := new(dns.Msg)
		response.SetReply(m)
		response.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: m.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("203.0.113.1")}}
		return response, nil
	}, Observe: func(_ DNSState, name string, ips []DNSAddress) error {
		if name != "www.example.com" || len(ips) != 1 {
			t.Fatal(name, ips)
		}
		prepared = true
		return nil
	}}
	request := new(dns.Msg)
	request.SetQuestion("www.example.com.", dns.TypeA)
	writer := &dnsWriter{beforeWrite: func() {
		if !prepared {
			t.Fatal("DNS response preceded routing installation")
		}
	}}
	proxy.ServeDNS(writer, request)
	if writer.reply == nil || writer.reply.Rcode != dns.RcodeSuccess {
		t.Fatal("no DNS response")
	}
	proxy.Observe = func(DNSState, string, []DNSAddress) error { return errors.New("route install failed") }
	writer = &dnsWriter{}
	proxy.ServeDNS(writer, request)
	if writer.reply.Rcode != dns.RcodeServerFailure || len(writer.reply.Answer) != 0 {
		t.Fatal("address leaked after routing installation failed")
	}
}
func TestDomainSubdomainsHintsAndExpiry(t *testing.T) {
	if !DomainMatches("www.example.com", "example.com") || DomainMatches("badexample.com", "example.com") {
		t.Fatal("domain suffix boundary")
	}
	response := new(dns.Msg)
	response.Answer = []dns.RR{&dns.HTTPS{SVCB: dns.SVCB{Hdr: dns.RR_Header{Ttl: 30}, Value: []dns.SVCBKeyValue{&dns.SVCBIPv4Hint{Hint: []net.IP{net.ParseIP("203.0.113.1")}}}}}}
	addresses := DNSAddresses(response)
	if len(addresses) != 1 || addresses[0].IP.String() != "203.0.113.1" {
		t.Fatal("HTTPS hint was not routed", addresses)
	}
	manager := Manager{}
	policy := DefaultPolicy()
	policy.Enabled = true
	policy.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "domain", Value: "example.com", Target: "vpn"}}
	if err := manager.ObserveDNS(policy, "www.example.com", addresses); err != nil {
		t.Fatal(err)
	}
	if len(manager.Cache["example.com"]) != 1 {
		t.Fatal("subdomain observation lost")
	}
	manager.Observed["example.com"][addresses[0].IP] = time.Now().Add(-time.Second)
	manager.rebuildDNS("example.com")
	if len(manager.Cache["example.com"]) != 0 {
		t.Fatal("expired address retained")
	}
}
func TestPolicyChangesRotateMarksButDNSRefreshDoesNot(t *testing.T) {
	manager := Manager{Runner: &recordingRunner{}}
	policy := DefaultPolicy()
	policy.Enabled = true
	policy.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "domain", Value: "example.com", Target: "vpn"}}
	ctx := context.Background()
	if err := manager.Apply(ctx, policy, true, firstID, nil); err != nil {
		t.Fatal(err)
	}
	first := manager.PacketMark("vpn")
	manager.Cache["example.com"] = []netip.Addr{netip.MustParseAddr("203.0.113.1")}
	if err := manager.Apply(ctx, policy, true, firstID, nil); err != nil {
		t.Fatal(err)
	}
	if manager.PacketMark("vpn") != first {
		t.Fatal("DNS address update invalidated existing connections")
	}
	policy.Rules[0].Target = "eth0"
	if err := manager.Apply(ctx, policy, true, firstID, nil); err != nil {
		t.Fatal(err)
	}
	if manager.PacketMark("eth0") == first {
		t.Fatal("new policy reused an old connection mark")
	}
	rules, _, err := manager.Rules(ctx, policy, true, firstID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rules, "ct mark { "+fmtMark(first)+" }") {
		t.Fatal("stale connection mark accepted")
	}
}
func fmtMark(mark uint32) string { return strconv.FormatUint(uint64(mark), 10) }

func TestOfflineDNSBlocksVPNNamesBeforeForwarding(t *testing.T) {
	forwarded := 0
	proxy := DNSProxy{slots: make(chan struct{}, 1), Snapshot: func() (DNSState, error) {
		return DNSState{Connected: false, Direct: map[string]DNSRoute{"auto": {Servers: []netip.Addr{netip.MustParseAddr("192.0.2.1")}, Device: "wan0", Mark: 0x6a000001}}, Domains: []Rule{{Enabled: true, Kind: "domain", Value: "example.com", Target: "vpn"}, {Enabled: true, Kind: "domain", Value: "direct.example.com", Target: "auto"}}}, nil
	}, Exchange: func(_ context.Context, request *dns.Msg, _ DNSRoute) (*dns.Msg, error) {
		forwarded++
		response := new(dns.Msg)
		response.SetReply(request)
		return response, nil
	}, Observe: func(DNSState, string, []DNSAddress) error { return nil }}
	for _, name := range []string{"example.com.", "www.example.com."} {
		request := new(dns.Msg)
		request.SetQuestion(name, dns.TypeA)
		writer := &dnsWriter{}
		proxy.ServeDNS(writer, request)
		if writer.reply.Rcode != dns.RcodeServerFailure || forwarded != 0 {
			t.Fatal("VPN domain forwarded while tunnel offline")
		}
	}
	for _, name := range []string{"direct.example.com.", "other.net."} {
		request := new(dns.Msg)
		request.SetQuestion(name, dns.TypeA)
		writer := &dnsWriter{}
		proxy.ServeDNS(writer, request)
		if writer.reply.Rcode != dns.RcodeSuccess {
			t.Fatal("ordinary DNS unavailable offline")
		}
	}
	if forwarded != 2 {
		t.Fatal(forwarded)
	}
}

func TestSplitDNSSelectionAndCache(t *testing.T) {
	rules := []Rule{
		{Enabled: true, Kind: "domain", Value: "example.com", Target: "vpn"},
		{Enabled: true, Kind: "domain", Value: "tracker.example.com", Target: "wifi0"},
		{Enabled: false, Kind: "domain", Value: "sub.tracker.example.com", Target: "vpn"},
	}
	synthetic := netip.MustParseAddr("198.18.44.9")
	dnsVPN := netip.MustParseAddr("192.0.2.53")
	dnsWAN := netip.MustParseAddr("192.0.2.1")
	state := DNSState{Connected: true, Servers: []netip.Addr{dnsVPN}, Domains: rules, Direct: map[string]DNSRoute{}}
	if _, err := state.Route("tracker.example.com"); err == nil {
		t.Fatal("missing link fell back to VPN DNS")
	}
	state.Direct["wifi0"] = DNSRoute{Servers: []netip.Addr{dnsWAN}, Device: "wifi0", Mark: 0x6a000003}
	for name, want := range map[string]netip.Addr{"sub.tracker.example.com": dnsWAN, "tracker.example.com": dnsWAN, "nottracker.example.com": dnsVPN, "unrelated.test": dnsVPN} {
		route, err := state.Route(name)
		if err != nil || len(route.Servers) != 1 || route.Servers[0] != want {
			t.Fatal(name, route, err)
		}
	}
	m := Manager{}
	m.ResetDNS("profile", rules[:2])
	for _, name := range []string{"sub.tracker.example.com", "other.example.com"} {
		if err := m.ObserveDNS(Policy{Rules: rules}, name, []DNSAddress{{synthetic, time.Minute}}); err != nil {
			t.Fatal(err)
		}
		if name == "sub.tracker.example.com" && len(m.Cache["example.com"]) != 0 {
			t.Fatal("parent rule captured child answer")
		}
	}
	m.Static["tracker.example.com"] = []netip.Addr{synthetic}
	rules[1].Target = "vpn"
	m.ResetDNS("profile", rules[:2])
	m.rebuildDNS("tracker.example.com")
	if len(m.Cache["tracker.example.com"]) != 0 || len(m.Cache["example.com"]) != 1 {
		t.Fatal("incorrect invalidation", m.Cache)
	}
}
