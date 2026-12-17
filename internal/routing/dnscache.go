package routing

import (
	"errors"
	"net/netip"
	"sort"
	"time"
)

// A VPN-only answer must not follow a domain when it moves to a direct
// link. Preserve unrelated answers, including protected names while offline.
func (m *Manager) ResetDNS(profile string, domains []Rule) {
	if m.DNSProfile != profile {
		m.DNSProfile = profile
		m.Cache = map[string][]netip.Addr{}
		m.Static = map[string][]netip.Addr{}
		m.Observed = map[string]map[netip.Addr]time.Time{}
		m.dnsTargets = nil
		m.lastResolve = time.Time{}
	}
	next := make(map[string]string, len(domains))
	for _, r := range domains {
		key := r.dnsKey()
		if _, exists := next[key]; exists {
			continue
		}
		next[key] = r.Target
		if m.dnsTargets[key] != r.Target {
			m.lastResolve = time.Time{}
		}
	}
	for name, target := range m.dnsTargets {
		if next[name] != target {
			delete(m.Cache, name)
			delete(m.Static, name)
			delete(m.Observed, name)
		}
	}
	m.dnsTargets = next
}

func (m *Manager) rebuildDNS(domain string) {
	if m.Cache == nil {
		m.Cache = map[string][]netip.Addr{}
	}
	set := map[netip.Addr]bool{}
	for _, ip := range m.Static[domain] {
		set[ip] = true
	}
	for ip, expiry := range m.Observed[domain] {
		if time.Now().Before(expiry) {
			set[ip] = true
		} else {
			delete(m.Observed[domain], ip)
		}
	}
	ips := make([]netip.Addr, 0, len(set))
	for ip := range set {
		ips = append(ips, ip)
	}
	sort.Slice(ips, func(i, j int) bool { return ips[i].Less(ips[j]) })
	m.Cache[domain] = ips
}
func (m *Manager) ObserveDNS(p Policy, name string, addresses []DNSAddress) error {
	if m.Observed == nil {
		m.Observed = map[string]map[netip.Addr]time.Time{}
	}
	count := 0
	for domain, items := range m.Observed {
		m.rebuildDNS(domain)
		count += len(items)
	}
	if r := matchingDomain(p.Rules, name); r.Value != "" {
		key := r.dnsKey()
		items := m.Observed[key]
		if items == nil {
			items = map[netip.Addr]time.Time{}
		}
		for _, address := range addresses {
			if _, ok := items[address.IP]; !ok {
				count++
				if count > 4096 {
					return errors.New("слишком много DNS-адресов в правилах маршрутизации")
				}
			}
			items[address.IP] = time.Now().Add(address.TTL)
		}
		m.Observed[key] = items
		m.rebuildDNS(key)
	}
	return nil
}
