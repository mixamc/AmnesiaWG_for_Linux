// SPDX-License-Identifier: MIT
package routing

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestDomainGroupRoutingAndPriority(t *testing.T) {
	s, _, _ := adaptiveFixture()
	p := Policy{
		Mode: "adaptive", Enabled: true, DirectInterface: "auto", Adaptive: s.Adaptive,
		DomainGroups: []DomainGroup{
			{Name: "Work", Enabled: true, Target: "ppp0", Domains: []string{" *.Corp.Example. ", "app.example"}},
			{Name: "Manual", Enabled: true, Target: "vpn", AdaptiveOnly: true, Domains: []string{"video.example"}},
		},
		Rules: []Rule{{ID: "1234567890abcdef1234567890abcdef", Kind: "domain", Enabled: true, Value: "app.example", Target: "wifi0"}},
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	active := p.WithDomainGroups(false)
	if len(active.Rules) != 3 || len(p.Rules) != 1 {
		t.Fatal("groups should expand without changing stored rules or replacing explicit duplicates", active.Rules)
	}
	s.Domains = active.Rules
	route, err := s.Route("sub.corp.example")
	if err != nil || route.Mark != s.Direct["ppp0"].Mark {
		t.Fatal("group did not use the interface's DNS", route, err)
	}
	if _, ok := s.ChainFor("sub.corp.example", dns.TypeA); ok {
		t.Fatal("group should bypass adaptive probes")
	}
	m := Manager{Lookup: func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "app.example" {
			t.Errorf("group names should only resolve on demand: %s", host)
		}
		return []netip.Addr{netip.MustParseAddr("203.0.113.12")}, nil
	}}
	if err := m.Resolve(context.Background(), active, true); err != nil {
		t.Fatal(err)
	}
	p.Mode = "whitelist"
	rules := p.WithDomainGroups(false).Rules
	if len(rules) != 2 || matchingDomain(rules, "video.example").Value != "" || len(p.DomainGroups) != 2 {
		t.Fatal("adaptive-only groups must be inactive but remain configured", rules)
	}
}

func TestDomainGroupValidation(t *testing.T) {
	for _, invalid := range []string{"bad domain.example", "https://corp.example", "127.1", "10.0.0.1", "bad-.example", "corp..example"} {
		p := DefaultPolicy()
		p.DomainGroups = []DomainGroup{{Name: "Work", Target: "ppp0", Enabled: true, Domains: []string{invalid}}}
		if err := p.Validate(); err == nil {
			t.Errorf("accepted invalid hostname %q", invalid)
		}
	}
	p := DefaultPolicy()
	p.DomainGroups = []DomainGroup{
		{Name: "One", Target: "ppp0", Enabled: true, Domains: []string{"a.example"}},
		{Name: "Two", Target: "vpn", Enabled: true, Domains: []string{"*.A.EXAMPLE."}},
	}
	if err := p.Validate(); err == nil {
		t.Fatal("accepted the same name in two enabled groups")
	}
	p.DomainGroups[1].Enabled = false
	if err := p.Validate(); err != nil {
		t.Fatal("a disabled group may share entries", err)
	}
}

func TestExactDomainRoutesKeepSeparateDNSAddresses(t *testing.T) {
	p := DefaultPolicy()
	p.Enabled = true
	p.DomainGroups = []DomainGroup{
		{Name: "Whole domain", Target: "ppp0", Domains: []string{"work.example"}, Enabled: true},
		{Name: "Exact host", Target: "vpn", Domains: []string{"solo.example"}, Enabled: true, ExactDomain: true},
	}
	p.Rules = []Rule{
		{ID: "1234567890abcdef1234567890abcdef", Kind: "domain", Enabled: true, Value: "work.example", Target: "vpn", ExactDomain: true},
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p = p.WithDomainGroups(false)
	root, sub := "work.example", "sub.work.example"
	specific, broader := matchingDomain(p.Rules, root), matchingDomain(p.Rules, sub)
	if specific.Target != "vpn" || !specific.ExactDomain || broader.Target != "ppp0" {
		t.Fatal("exact override must affect only the exact domain", specific, broader)
	}
	if matchingDomain(p.Rules, "sub.solo.example").Value != "" || matchingDomain(p.Rules, "solo.example").Target != "vpn" {
		t.Fatal("exact group matched incorrectly")
	}
	m := Manager{}
	rootIP, subIP := netip.MustParseAddr("203.0.113.1"), netip.MustParseAddr("203.0.113.2")
	if err := m.ObserveDNS(p, root, []DNSAddress{{IP: rootIP, TTL: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	if err := m.ObserveDNS(p, sub, []DNSAddress{{IP: subIP, TTL: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	if a, b := m.Cache[specific.dnsKey()], m.Cache[broader.dnsKey()]; len(a) != 1 || len(b) != 1 || a[0] != rootIP || b[0] != subIP {
		t.Fatal("root and subdomain answers crossed domain scopes", m.Cache)
	}
}

func TestNetworkGroupsValidateAndRespectOverrides(t *testing.T) {
	s, _, _ := adaptiveFixture()
	p := Policy{
		Mode: "adaptive", Enabled: true, DirectInterface: "auto", Adaptive: s.Adaptive,
		DomainGroups: []DomainGroup{{Name: "Work", Enabled: true, Target: "ppp0", AdaptiveOnly: true,
			Networks: []string{"192.0.2.88/24", "2001:db8::8", "198.51.100.27"}}},
		Rules: []Rule{{ID: "1234567890abcdef1234567890abcdef", Kind: "ip", Enabled: true,
			Value: "198.51.100.27/32", Target: "vpn"}},
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	rules := p.WithDomainGroups(false).Rules
	if len(rules) != 3 || rules[1].Value != "192.0.2.0/24" || rules[2].Value != "2001:db8::8/128" ||
		rules[1].Target != "ppp0" || rules[0].Target != "vpn" {
		t.Fatal("address normalization or override order failed", rules)
	}
	if got := p.WithDomainGroups(true).Rules[1].Target; got != "blocked" {
		t.Fatal("adaptive-only group bypassed kill switch", got)
	}
	p.Mode = "exceptions"
	if got := len(p.WithDomainGroups(false).Rules); got != 1 {
		t.Fatal("adaptive-only group remained active", got)
	}
}
