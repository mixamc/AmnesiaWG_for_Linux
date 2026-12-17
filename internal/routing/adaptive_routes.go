// SPDX-License-Identifier: MIT
package routing

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// IP leases are strictly in memory, separate from the durable domain preference.
type leaseKey struct {
	ip   netip.Addr
	name string
}
type lease struct {
	target  string
	expires time.Time
}

func (m *Manager) adaptiveRules() string {
	var b strings.Builder
	fmt.Fprintf(&b, "flush chain inet %s adaptive\n", TableName)
	byMark := map[string][]string{}
	now := time.Now()
	for ip, l := range m.learned {
		mark := m.PacketMarks[l.target]
		if mark == 0 || !now.Before(l.expires) {
			delete(m.learned, ip)
			continue
		}
		family := "ip"
		if ip.ip.Is6() {
			family = "ip6"
		}
		key := fmt.Sprintf("%s daddr { %%s } meta mark set %d return", family, mark)
		byMark[key] = append(byMark[key], ip.ip.String())
	}
	var keys []string
	for key := range byMark {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		items := byMark[key]
		slices.Sort(items)
		items = slices.Compact(items)
		fmt.Fprintf(&b, "add rule inet %s adaptive %s\n", TableName, fmt.Sprintf(key, strings.Join(items, ", ")))
	}
	return b.String()
}

func (m *Manager) updateAdaptive(ctx context.Context, rules string) error {
	digest := sha256.Sum256([]byte(rules))
	if digest == m.adaptiveHash {
		return nil
	}
	if _, err := m.run(ctx, "nft", []string{"-f", "-"}, rules); err != nil {
		return err
	}
	m.adaptiveHash = digest
	return nil
}

// Caller holds the service mutex. Install one atomic transaction before
// releasing the DNS response, without rebuilding routes for every new hostname.
func (m *Manager) Learn(ctx context.Context, d Decision, addrs []DNSAddress) error {
	if m.PacketMarks[d.Target] == 0 {
		return errors.New("маршрут больше не активен")
	}
	if m.learned == nil {
		m.learned = make(map[leaseKey]lease)
	}
	now := time.Now()
	for key, l := range m.learned {
		if key.name == d.Name || l.target == d.Target || !now.Before(l.expires) {
			continue
		}
		for _, a := range addrs {
			if a.IP == key.ip {
				return errors.New("общий IP уже направлен через другой интерфейс")
			}
		}
	}
	prev := m.learned
	m.learned = make(map[leaseKey]lease, len(prev)+len(addrs))
	for ip, l := range prev {
		if now.Before(l.expires) && (ip.name != d.Name || l.target == d.Target) {
			m.learned[ip] = l
		}
	}
	for _, a := range addrs {
		if !a.IP.IsGlobalUnicast() {
			continue
		}
		m.learned[leaseKey{a.IP, d.Name}] = lease{d.Target, now.Add(a.TTL)}
	}
	if len(m.learned) > 8192 {
		m.learned = prev
		return errors.New("лимит автоматических IP-маршрутов")
	}
	if err := m.updateAdaptive(ctx, m.adaptiveRules()); err != nil {
		m.learned = prev
		return err
	}
	return nil
}
func (m *Manager) Forget(ctx context.Context, name string) error {
	prev := m.learned
	m.learned = map[leaseKey]lease{}
	for ip, l := range prev {
		if name != "" && ip.name != name {
			m.learned[ip] = l
		}
	}
	if err := m.updateAdaptive(ctx, m.adaptiveRules()); err != nil {
		m.learned = prev
		return err
	}
	return nil
}
