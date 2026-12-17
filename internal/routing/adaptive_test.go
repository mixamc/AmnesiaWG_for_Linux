// SPDX-License-Identifier: MIT
package routing

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func adaptiveFixture() (DNSState, Chain, *dns.Msg) {
	route := func(dev string, id uint32) DNSRoute {
		return DNSRoute{Servers: []netip.Addr{netip.MustParseAddr("192.0.2.1")}, Device: dev, Mark: 0x6a000000 + id}
	}
	chain := Chain{Domain: "db.example", Order: []string{"wifi0", "vpn", "ppp0"}, Protocol: "tcp", Port: 8123}
	s := DNSState{Connected: true, Network: "one", VPN: route("awgd0", 1), Direct: map[string]DNSRoute{"wifi0": route("wifi0", 2), "ppp0": route("ppp0", 3)},
		Adaptive: &AdaptiveConfig{Order: []string{"wifi0", "vpn"}, Chains: []Chain{chain}, TimeoutMS: 1000, Attempts: 1, Retry: true, AllSites: true}}
	q := new(dns.Msg)
	q.SetQuestion("db.example.", dns.TypeA)
	return s, chain, q
}
func mockResolver(_ context.Context, q *dns.Msg, _ DNSRoute) (*dns.Msg, error) {
	r := new(dns.Msg)
	r.SetReply(q)
	if q.Question[0].Qtype == dns.TypeA {
		r.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Ttl: 2}, A: net.ParseIP("203.0.113.1")}}
	}
	return r, nil
}
func TestAdaptiveStickyExpiryAndRecovery(t *testing.T) {
	s, c, q := adaptiveFixture()
	var calls []string
	var mu sync.Mutex
	reachable := "ppp0"
	p := Prober{Exchange: mockResolver, Check: func(_ context.Context, name string, ip netip.Addr, rule Chain, r DNSRoute) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Device)
		if name != "db.example" || rule.Port != 8123 || r.Device != reachable {
			return errors.New("unavailable")
		}
		return nil
	}}
	check := func(old Decision, want string, paths ...string) Decision {
		t.Helper()
		d, _, err := p.Select(context.Background(), s, c, q, old)
		mu.Lock()
		defer mu.Unlock()
		if d.Target != want || (err != nil) != (want == "") || !slices.Equal(calls, paths) {
			t.Fatalf("got %+v %v via %v, want %s via %v", d, err, calls, want, paths)
		}
		calls = nil
		return d
	}
	first := check(Decision{}, "ppp0", "wifi0", "awgd0", "ppp0")
	first.Chosen = 1
	check(first, "ppp0")
	s.Adaptive.Retry = false
	first.Checked = 1
	check(first, "ppp0")
	s.Adaptive.Retry = true
	reachable = "awgd0"
	check(first, "vpn", "ppp0", "wifi0", "awgd0")
	s.Adaptive.Hours = 1
	check(first, "vpn", "wifi0", "awgd0")
	s.Adaptive.Hours = 0
	s.Network = "two"
	s.Adaptive.OnChange = true
	check(first, "vpn", "wifi0", "awgd0")
	s.Protected = true
	check(Decision{}, "vpn", "awgd0")
	s.Connected = false
	check(Decision{}, "")
	s.Adaptive.AllowDirect = true
	reachable = "ppp0"
	check(Decision{}, "ppp0", "wifi0", "ppp0")
}
func TestAdaptiveValidationPriorityAndPrivateDNS(t *testing.T) {
	s, c, q := adaptiveFixture()
	s.Adaptive.Chains = append(s.Adaptive.Chains, Chain{Domain: "*.example.org", Order: []string{"ppp0"}, Protocol: "tcp", Port: 5432})
	if err := s.Adaptive.validate(); err != nil {
		t.Fatal(err)
	}
	if chain, ok := s.ChainFor("db.example.org", dns.TypeAAAA); !ok || !slices.Equal(chain.Order, []string{"ppp0"}) {
		t.Fatal(chain)
	}
	s.Domains = []Rule{{Enabled: true, Kind: "domain", Value: "db.example.org", Target: "vpn"}}
	for _, name := range []string{"sub.db.example.org", "not.local", "home", "1.0.0.127.in-addr.arpa", "x.internal", "a..b"} {
		if _, ok := s.ChainFor(name, dns.TypeA); ok {
			t.Fatal(name)
		}
	}
	for _, order := range [][]string{{}, {"vpn", "vpn"}, {"awgd0"}, {"lo"}, {"wifi;bad"}} {
		if validateOrder(order) == nil {
			t.Fatal(order)
		}
	}
	for _, ip := range []string{"10.0.0.1", "169.254.169.254", "127.0.0.1", "::1", "fc00::1", "100.64.0.1"} {
		if usableProbeIP(netip.MustParseAddr(ip), false) {
			t.Fatal(ip)
		}
	}
	s.Protected = true
	c.Order = []string{"ppp0"}
	p := Prober{Exchange: func(context.Context, *dns.Msg, DNSRoute) (*dns.Msg, error) {
		t.Error("private query left chain")
		return nil, errors.New("leak")
	}}
	if _, _, err := p.Select(context.Background(), s, c, q, Decision{}); err == nil {
		t.Fatal("bypassed protection")
	}
}
func TestAdaptiveLeasesExpireIndependently(t *testing.T) {
	m := Manager{Runner: &recordingRunner{}}
	m.PacketMark("wifi0")
	m.PacketMark("vpn")
	ip := netip.MustParseAddr("203.0.113.3")
	add := func(name, target string, ttl time.Duration) error {
		return m.Learn(context.Background(), Decision{Name: name, Target: target}, []DNSAddress{{ip, ttl}})
	}
	if err := add("a.example", "wifi0", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := add("b.example", "wifi0", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := m.Forget(context.Background(), "a.example"); err != nil || len(m.learned) != 1 {
		t.Fatal(err, m.learned)
	}
	if err := add("c.example", "vpn", time.Hour); err == nil {
		t.Fatal("silently changed a shared address")
	}
	if err := add("b.example", "wifi0", -time.Second); err != nil || len(m.learned) != 0 {
		t.Fatal(err, m.learned)
	}
}

func TestAdaptiveUnknownServiceAndPinnedFailure(t *testing.T) {
	s, _, q := adaptiveFixture()
	q.SetQuestion("mail.example.", dns.TypeA)
	c, ok := s.ChainFor("mail.example", dns.TypeA)
	if !ok {
		t.Fatal("missing global HTTPS chain")
	}
	p := Prober{Exchange: mockResolver, Check: func(context.Context, string, netip.Addr, Chain, DNSRoute) error {
		return errors.New("no HTTPS")
	}}
	decision, reply, err := p.Select(context.Background(), s, c, q, Decision{})
	if err != nil || reply == nil || len(reply.Answer) != 1 || decision.Target != "" {
		t.Fatal("non-web service lost DNS or learned an unverified route", err)
	}
	s.Adaptive.Retry = false
	pinned := Decision{Name: "mail.example", Target: "wifi0", Fingerprint: c.Key(), Chosen: 1}
	delete(s.Direct, "wifi0")
	if _, _, err := p.Select(context.Background(), s, c, q, pinned); err == nil {
		t.Fatal("unavailable pinned interface silently used another route")
	}
	c.Order = []string{"wifi0"}
	if _, _, err := p.Select(context.Background(), s, c, q, Decision{}); err == nil {
		t.Fatal("implicit fallback outside the chain")
	}
}

func TestAdaptiveFixedResolver(t *testing.T) {
	s, chain, q := adaptiveFixture()
	chain.Order = []string{"vpn"}
	chain.DNSVia = "ppp0"
	s.Adaptive.Chains = []Chain{chain}
	if err := s.Adaptive.validate(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.Adaptive.Targets(false), "ppp0") {
		t.Fatal("missing route for the dedicated resolver")
	}
	// The selected traffic exit can lack a resolver of its own.
	s.VPN.Servers = nil
	corporate := netip.MustParseAddr("10.77.0.11")
	p := Prober{
		Exchange: func(ctx context.Context, q *dns.Msg, r DNSRoute) (*dns.Msg, error) {
			if r.Device != "ppp0" {
				t.Error("query left the configured DNS interface", r.Device)
			}
			reply, err := mockResolver(ctx, q, r)
			if len(reply.Answer) != 0 {
				reply.Answer[0].(*dns.A).A = corporate.AsSlice()
			}
			return reply, err
		},
		Check: func(_ context.Context, _ string, ip netip.Addr, _ Chain, route DNSRoute) error {
			if route.Device != "awgd0" || ip != corporate {
				t.Error("unexpected probe route or address", route.Device, ip)
			}
			return nil
		},
	}
	d, answer, err := p.Select(context.Background(), s, chain, q, Decision{})
	if err != nil || d.Target != "vpn" || DNSAddresses(answer)[0].IP != corporate {
		t.Fatal("failed to combine corporate DNS with the selected exit", d, err)
	}
	s.Protected = true
	if _, _, err := p.Select(context.Background(), s, chain, q, d); err == nil {
		t.Fatal("cached choice bypassed kill switch for DNS")
	}
	s.Protected = false
	delete(s.Direct, "ppp0")
	if _, _, err := p.Select(context.Background(), s, chain, q, d); err == nil {
		t.Fatal("fell back when corporate DNS was unavailable")
	}
}

func TestAdaptivePinsUseManualDomainRouting(t *testing.T) {
	s, _, _ := adaptiveFixture()
	s.Adaptive.Pins = []PinnedDomain{
		{Domain: "*.site.example", Target: "ppp0"},
		{Domain: "priority.example", Target: "ppp0"},
	}
	if err := s.Adaptive.validate(); err != nil {
		t.Fatal(err)
	}
	p := Policy{Enabled: true, Mode: "adaptive", Adaptive: s.Adaptive, Rules: []Rule{
		{Enabled: true, Kind: "domain", Value: "priority.example", Target: "wifi0"},
	}}
	s.Domains = p.WithAdaptivePins(false).Rules
	resolver, err := s.Route("sub.site.example")
	if err != nil || resolver.Device != "ppp0" {
		t.Fatal("pinned domain did not use the interface DNS", resolver, err)
	}
	if _, ok := s.ChainFor("sub.site.example", dns.TypeA); ok {
		t.Fatal("pinned domain triggered an automatic check")
	}
	if len(s.Domains) != 2 || matchingDomain(s.Domains, "priority.example").Target != "wifi0" {
		t.Fatal("pin replaced an explicit domain rule", s.Domains)
	}
	s.Domains = p.WithAdaptivePins(true).Rules
	if _, err := s.Route("sub.site.example"); err == nil {
		t.Fatal("pinned direct DNS bypassed kill switch")
	}
	p.Mode = "whitelist"
	if got := p.WithAdaptivePins(false); len(got.Rules) != 1 || len(got.Adaptive.Pins) != 2 {
		t.Fatal("pins must be preserved but inactive in other modes", got)
	}
}

func TestAdaptiveExactChainAndPin(t *testing.T) {
	s, chain, _ := adaptiveFixture()
	chain.ExactDomain = true
	s.Adaptive.Chains = []Chain{chain}
	s.Adaptive.AllSites = false
	if _, ok := s.ChainFor("sub."+chain.Domain, dns.TypeA); ok {
		t.Fatal("exact chain matched a subdomain")
	}
	if _, ok := s.ChainFor(chain.Domain, dns.TypeA); !ok {
		t.Fatal("exact chain did not match its domain")
	}
	s.Adaptive.Pins = []PinnedDomain{{Domain: chain.Domain, Target: "ppp0", ExactDomain: true}}
	p := Policy{Enabled: true, Mode: "adaptive", Adaptive: s.Adaptive}.WithAdaptivePins(false)
	s.Domains = p.Rules
	if s.Matches("sub."+chain.Domain) || !s.Matches(chain.Domain) {
		t.Fatal("exact pin matched incorrectly")
	}
}
