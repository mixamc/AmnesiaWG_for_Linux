// SPDX-License-Identifier: MIT
package routing

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"awgdesktop/internal/engine"
)

const TableName = "awgdesktop_policy"
const Priority = "100"

type Binding struct {
	UID     uint32 `json:"uid"`
	Group   string `json:"group"`
	Profile string `json:"profile"`
	Rule    string `json:"rule"`
	Target  string `json:"target"`
}
type Bypass struct {
	Mark      uint32
	Interface string
}
type Interface struct {
	Name      string   `json:"name"`
	Up        bool     `json:"up"`
	Addresses []string `json:"addresses"`
	Previous  bool     `json:"previous,omitempty"`
}
type Manager struct {
	AdaptiveScope    string
	Protected        bool
	learned          map[leaseKey]lease
	permanentLeases  map[leaseKey]lease
	permanentKey     string
	permanentNetwork string
	permanentActive  bool
	adaptiveHash     [32]byte
	DNSProfile       string
	dnsTargets       map[string]string
	NextMark         uint32
	PacketMarks      map[string]uint32
	MarkOwners       map[uint32]string
	PolicyKey        string
	DNSCapture       []netip.Addr
	DNSIPv6          bool
	Static           map[string][]netip.Addr
	Observed         map[string]map[netip.Addr]time.Time
	Runner           engine.Runner
	Runtime          string
	Bindings         []Binding
	Cache            map[string][]netip.Addr
	Lookup           func(context.Context, string) ([]netip.Addr, error)
	lastHash         [32]byte
	lastResolve      time.Time
	Targets          map[string]bool
	Bypass           []Bypass
}
type route struct {
	Destination string `json:"dst"`
	Gateway     string `json:"gateway"`
	Device      string `json:"dev"`
	Source      string `json:"prefsrc"`
	Scope       string `json:"scope"`
}
type runtimeState struct {
	Targets     map[string]bool
	Bindings    []Binding
	NextMark    uint32
	PacketMarks map[string]uint32
	MarkOwners  map[uint32]string
	PolicyKey   string
}

func (m *Manager) PacketMark(target string) uint32 {
	if m.PacketMarks == nil {
		m.PacketMarks = map[string]uint32{}
	}
	if m.MarkOwners == nil {
		m.MarkOwners = map[uint32]string{}
	}
	if mark, ok := m.PacketMarks[target]; ok {
		return mark
	}
	if m.NextMark >= 0xffffff {
		return 0
	}
	m.NextMark++
	mark := uint32(0x6a000000) | m.NextMark
	m.PacketMarks[target] = mark
	m.MarkOwners[mark] = target
	return mark
}

// UsableInterface excludes disconnected adapters that still have IFF_UP set.
func UsableInterface(flags net.Flags, addresses []net.Addr) bool {
	if flags&net.FlagUp == 0 {
		return false
	}
	for _, address := range addresses {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil && prefix.Addr().IsGlobalUnicast() {
			return true
		}
	}
	return false
}

func Interfaces() ([]Interface, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := []Interface{}
	for _, i := range all {
		if i.Name == "lo" || i.Name == engine.Interface {
			continue
		}
		addresses, _ := i.Addrs()
		item := Interface{Name: i.Name, Up: UsableInterface(i.Flags, addresses), Addresses: []string{}}
		for _, a := range addresses {
			item.Addresses = append(item.Addresses, a.String())
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func Mark(target string) uint32 {
	return 0x6a000000 | (crc32.ChecksumIEEE([]byte(target)) & 0x00ffffff)
}
func (m *Manager) run(ctx context.Context, name string, args []string, input string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return m.Runner.Run(c, name, args, input)
}
func (m *Manager) routes(ctx context.Context, family, device string) ([]route, error) {
	args := []string{family, "-j", "route", "show", "table", "main"}
	if device != "" {
		args = append(args, "dev", device)
	}
	out, err := m.run(ctx, "ip", args, "")
	if err != nil {
		return nil, err
	}
	var rows []route
	err = json.Unmarshal([]byte(out), &rows)
	return rows, err
}
func (m *Manager) automatic(ctx context.Context) string {
	for _, family := range []string{"-4", "-6"} {
		rows, _ := m.routes(ctx, family, "")
		for _, r := range rows {
			if r.Destination == "default" && r.Device != engine.Interface && r.Device != "lo" && ifaceName.MatchString(r.Device) {
				return r.Device
			}
		}
	}
	return ""
}
func (m *Manager) device(ctx context.Context, target string) string {
	if target == "vpn" {
		return engine.Interface
	}
	if target == "auto" {
		return m.automatic(ctx)
	}
	if target == "blocked" {
		return ""
	}
	return target
}
func (m *Manager) Resolve(ctx context.Context, p Policy, force bool) error {
	if !p.Enabled {
		return nil
	}
	if !force && time.Since(m.lastResolve) < 30*time.Second {
		return nil
	}
	if m.Cache == nil {
		m.Cache = map[string][]netip.Addr{}
	}
	lookup := m.Lookup
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	var errs []error
	// Bounded total time prevents a list of unavailable domains from monopolizing
	// the privileged service. Existing addresses stay in use on refresh failure.
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for _, r := range p.Rules {
		if !r.Enabled || r.Kind != "domain" || r.OnDemandDNS {
			continue
		}
		key := r.dnsKey()
		if matchingDomain(p.Rules, r.Value).dnsKey() != key {
			continue
		}
		ips, err := lookup(c, r.Value)
		if err != nil {
			if len(m.Cache[key]) == 0 {
				errs = append(errs, fmt.Errorf("не удалось разрешить %s: %w", r.Value, err))
			}
			continue
		}
		clean := []netip.Addr{}
		seen := map[netip.Addr]bool{}
		for _, ip := range ips {
			ip = ip.Unmap()
			if ip.IsValid() && ip.Zone() == "" && !ip.IsUnspecified() && !ip.IsMulticast() && !seen[ip] {
				seen[ip] = true
				clean = append(clean, ip)
			}
		}
		if len(clean) > 64 {
			clean = clean[:64]
		}
		sort.Slice(clean, func(i, j int) bool { return clean[i].Less(clean[j]) })
		if len(clean) > 0 {
			if m.Static == nil {
				m.Static = map[string][]netip.Addr{}
			}
			m.Static[key] = clean
			m.rebuildDNS(key)
		} else if len(m.Cache[key]) == 0 {
			errs = append(errs, fmt.Errorf("у домена %s нет адресов", r.Value))
		}
	}
	m.lastResolve = time.Now()
	return errors.Join(errs...)
}
func GroupPath(pid uint32) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "0::/") {
			continue
		}
		group := strings.TrimPrefix(line, "0::/")
		parts := strings.Split(group, "/")
		last := parts[len(parts)-1]
		if !strings.HasPrefix(last, "app-awgdesktop-") || !strings.HasSuffix(last, ".scope") {
			return "", errors.New("запуск должен выполняться через управляемый ярлык")
		}
		token := strings.TrimSuffix(strings.TrimPrefix(last, "app-awgdesktop-"), ".scope")
		if !identifier.MatchString(token) {
			return "", errors.New("неверная группа запуска")
		}
		for _, part := range parts {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\"\\\n\r\x00") {
				return "", errors.New("неверный путь cgroup")
			}
		}
		return group, nil
	}
	return "", errors.New("для управляемого запуска нужен cgroup v2")
}
func (m *Manager) load() error {
	if m.Targets != nil {
		return nil
	}
	m.Targets = map[string]bool{}
	if m.Cache == nil {
		m.Cache = map[string][]netip.Addr{}
	}
	if m.Runtime == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(m.Runtime, "routing.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var state runtimeState
	if err = json.Unmarshal(b, &state); err != nil {
		return err
	}
	if state.NextMark > 0xffffff {
		return errors.New("неверный счётчик маршрутизации")
	}
	m.NextMark = state.NextMark
	m.PolicyKey = state.PolicyKey
	for target, mark := range state.PacketMarks {
		if (!validTarget(target) && target != "blocked") || mark&0xff000000 != 0x6a000000 || mark&0x00ffffff == 0 || mark&0x00ffffff > state.NextMark {
			return errors.New("неверные метки маршрутизации в журнале")
		}
		if state.MarkOwners[mark] != target {
			return errors.New("неверный владелец текущей метки маршрутизации")
		}
	}
	for mark, target := range state.MarkOwners {
		if (!validTarget(target) && target != "blocked") || mark&0xff000000 != 0x6a000000 || mark&0x00ffffff == 0 || mark&0x00ffffff > state.NextMark {
			return errors.New("неверные владельцы меток в журнале")
		}
	}
	m.PacketMarks = state.PacketMarks
	m.MarkOwners = state.MarkOwners
	for target := range state.Targets {
		if validTarget(target) || target == "blocked" {
			m.Targets[target] = true
		}
	}
	for _, binding := range state.Bindings {
		if validTarget(binding.Target) && !strings.ContainsAny(binding.Group, "\"\\\n\r\x00") && !strings.Contains(binding.Group, "..") && strings.HasPrefix(filepath.Base(binding.Group), "app-awgdesktop-") {
			m.Bindings = append(m.Bindings, binding)
		}
	}
	return nil
}
func (m *Manager) save() error {
	if m.Runtime == "" {
		return nil
	}
	return engine.AtomicJSON(filepath.Join(m.Runtime, "routing.json"), runtimeState{m.Targets, m.Bindings, m.NextMark, m.PacketMarks, m.MarkOwners, m.PolicyKey})
}
func (m *Manager) prepareTarget(ctx context.Context, target string, connected bool) error {
	mark := strconv.FormatUint(uint64(Mark(target)), 10)
	packetMark := strconv.FormatUint(uint64(m.PacketMark(target)), 10)
	device := m.device(ctx, target)
	live := false
	point := false
	if i, err := net.InterfaceByName(device); err == nil {
		live = i.Flags&net.FlagUp != 0
		point = i.Flags&net.FlagPointToPoint != 0
	}
	if target == "vpn" && !connected {
		live = false
	}
	if !m.Targets[target] {
		for _, family := range []string{"-4", "-6"} {
			out, err := m.run(ctx, "ip", []string{family, "-j", "route", "show", "table", "all"}, "")
			if err != nil {
				return err
			}
			var existing []struct {
				Table any `json:"table"`
			}
			if err = json.Unmarshal([]byte(out), &existing); err != nil {
				return err
			}
			for _, r := range existing {
				n := uint32(0)
				switch value := r.Table.(type) {
				case float64:
					n = uint32(value)
				case string:
					v, _ := strconv.ParseUint(value, 0, 32)
					n = uint32(v)
				}
				if n == Mark(target) {
					return errors.New("таблица маршрутизации уже занята другим компонентом")
				}
			}
		}
		m.Targets[target] = true
		if err := m.save(); err != nil {
			return err
		}
	}
	for _, family := range []string{"-4", "-6"} {
		if _, err := m.run(ctx, "ip", []string{family, "route", "replace", "unreachable", "default", "metric", "32767", "table", mark}, ""); err != nil {
			return err
		}
		out, err := m.run(ctx, "ip", []string{family, "-j", "rule", "show"}, "")
		if err != nil {
			return err
		}
		var rules []struct {
			Priority int `json:"priority"`
			Fwmark   any `json:"fwmark"`
			Table    any `json:"table"`
		}
		if err = json.Unmarshal([]byte(out), &rules); err != nil {
			return err
		}
		number := func(value any) uint32 {
			switch v := value.(type) {
			case float64:
				return uint32(v)
			case string:
				n, _ := strconv.ParseUint(v, 0, 32)
				return uint32(n)
			}
			return 0
		}
		found := false
		for _, rule := range rules {
			if rule.Priority == 100 && number(rule.Fwmark) == m.PacketMark(target) && number(rule.Table) == Mark(target) {
				found = true
			}
		}
		if !found {
			if _, err = m.run(ctx, "ip", []string{family, "rule", "add", "priority", Priority, "fwmark", packetMark, "lookup", mark}, ""); err != nil {
				return err
			}
		}
		// Only this table's usable default is replaced. Its unreachable default is
		// permanent so a missing interface never falls through to another tunnel.
		_, _ = m.run(ctx, "ip", []string{family, "route", "del", "default", "metric", "100", "table", mark}, "")
		if !live || device == "" {
			continue
		}
		rows, err := m.routes(ctx, family, device)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Destination == "default" || r.Gateway != "" {
				continue
			}
			prefix, e := netip.ParsePrefix(r.Destination)
			if e != nil {
				if ip, e2 := netip.ParseAddr(r.Destination); e2 == nil {
					prefix = netip.PrefixFrom(ip, ip.BitLen())
					e = nil
				}
			}
			if e != nil || prefix.Bits() == 0 {
				continue
			}
			if _, e = m.run(ctx, "ip", []string{family, "route", "replace", prefix.String(), "dev", device, "table", mark}, ""); e != nil {
				return e
			}
		}
		gateway := ""
		for _, r := range rows {
			if r.Destination == "default" {
				if a, e := netip.ParseAddr(r.Gateway); e == nil {
					gateway = a.String()
					break
				}
			}
		}
		if gateway == "" && target != "vpn" && !point {
			continue
		}
		args := []string{family, "route", "replace", "default"}
		if gateway != "" {
			args = append(args, "via", gateway, "onlink")
		}
		args = append(args, "dev", device, "metric", "100", "table", mark)
		if _, err = m.run(ctx, "ip", args, ""); err != nil {
			return err
		}
	}
	return nil
}
func (m *Manager) Rules(ctx context.Context, p Policy, connected bool, profile string, dns []netip.Addr) (string, map[string]string, error) {
	targets := map[string]string{}
	use := func(target string) uint32 {
		if _, ok := targets[target]; !ok {
			targets[target] = m.device(ctx, target)
		}
		return m.PacketMark(target)
	}
	var b strings.Builder
	b.WriteString("add table inet " + TableName + "\nflush table inet " + TableName + "\nadd chain inet " + TableName + " output { type route hook output priority -160; policy accept; }\nadd chain inet " + TableName + " post { type nat hook postrouting priority srcnat; policy accept; }\nadd chain inet " + TableName + " incoming { type filter hook prerouting priority -190; policy accept; }\nadd chain inet " + TableName + " track { type filter hook postrouting priority mangle; policy accept; }\nadd rule inet " + TableName + " incoming ct mark & 0xff000000 == 0x6a000000 meta mark set ct mark\nadd rule inet " + TableName + " track meta mark & 0xff000000 == 0x6a000000 ct mark set meta mark\n")
	line := func(match, target string) {
		fmt.Fprintf(&b, "add rule inet %s output %s meta mark set %d return\n", TableName, match, use(target))
	}
	b.WriteString("add rule inet " + TableName + " output meta mark " + engine.Table + " return\nadd rule inet " + TableName + " output fib daddr type local return\n")
	b.WriteString("add rule inet " + TableName + " output meta nfproto ipv4 udp sport 68 udp dport 67 return\nadd rule inet " + TableName + " output meta nfproto ipv6 udp sport 546 udp dport 547 return\nadd rule inet " + TableName + " output meta nfproto ipv6 icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } return\n")
	// Preserve the marked probe even when an older decision covers its address.
	if p.IsAdaptive() {
		fmt.Fprintf(&b, "add rule inet %s output meta skuid 0 socket mark & 0xff000000 == 0x6a000000 return\n", TableName)
	}
	capture := p.Enabled && len(m.DNSCapture) > 0
	if capture {
		// Only the proxy sets SO_MARK. A packet mark assigned later by an
		// ordinary domain/IP rule must not bypass DNS interception.
		b.WriteString("add rule inet " + TableName + " output meta l4proto { tcp, udp } th dport 53 socket mark & 0xff000000 == 0x6a000000 return\n")
		b.WriteString("add chain inet " + TableName + " dns { type nat hook output priority dstnat; policy accept; }\nadd rule inet " + TableName + " dns meta mark " + engine.Table + " return\nadd rule inet " + TableName + " dns socket mark 0x6b000001 return\n")
		b.WriteString("add rule inet " + TableName + " dns socket mark & 0xff000000 == 0x6a000000 return\n")
	}
	for _, binding := range m.Bindings {
		if _, err := os.Stat(filepath.Join("/sys/fs/cgroup", binding.Group)); err != nil {
			continue
		}
		target := binding.Target
		if target == "vpn" && binding.Profile != "global" && binding.Profile != profile {
			target = "blocked"
		}
		level := len(strings.Split(binding.Group, "/"))
		match := fmt.Sprintf("meta skuid %d socket cgroupv2 level %d %q", binding.UID, level, binding.Group)
		// The launcher's private resolver must win even if it shares an
		// address with the profile or a domain has the opposite direction.
		if capture {
			fmt.Fprintf(&b, "add rule inet %s dns %s return\n", TableName, match)
		}
		line(match, target)
	}
	if capture {
		for _, ip := range m.DNSCapture {
			family, destination := "ip", "127.0.0.153:53535"
			if ip.Is6() {
				if !m.DNSIPv6 {
					continue
				}
				family = "ip6"
				destination = "[::1]:53535"
			}
			fmt.Fprintf(&b, "add rule inet %s dns %s daddr %s meta l4proto { tcp, udp } th dport 53 dnat %s to %s\n", TableName, family, ip, family, destination)
		}
	}
	if p.Enabled {
		for _, ip := range dns {
			family := "ip"
			if ip.Is6() {
				family = "ip6"
			}
			line(fmt.Sprintf("%s daddr %s", family, ip), "vpn")
		}
	}
	if p.Enabled {
		for _, rule := range p.Rules {
			if rule.Enabled && rule.Kind != "application" {
				use(rule.Target)
			}
		}
		if p.IsAdaptive() {
			for _, target := range p.Adaptive.Targets(m.Protected) {
				use(target)
			}
		}
		if p.Mode == "whitelist" {
			use(p.DirectInterface)
		}
	}
	if p.Enabled {
		values := []uint32{}
		for target := range targets {
			values = append(values, m.PacketMark(target))
		}
		sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
		if len(values) > 0 {
			parts := []string{}
			for _, v := range values {
				parts = append(parts, fmt.Sprint(v))
			}
			fmt.Fprintf(&b, "add rule inet %s output ct mark { %s } meta mark set ct mark return\n", TableName, strings.Join(parts, ", "))
		}
		ipRules := []Rule{}
		domainRules := []Rule{}
		for _, r := range p.Rules {
			if r.Enabled && r.Kind == "domain" {
				domainRules = append(domainRules, r)
			}
		}
		sort.SliceStable(domainRules, func(i, j int) bool {
			a, b := domainRules[i], domainRules[j]
			return len(a.Value) > len(b.Value) || (len(a.Value) == len(b.Value) && a.ExactDomain && !b.ExactDomain)
		})
		for _, r := range p.Rules {
			if r.Enabled && r.Kind == "ip" {
				ipRules = append(ipRules, r)
			}
		}
		sort.SliceStable(ipRules, func(i, j int) bool {
			a, _ := netip.ParsePrefix(ipRules[i].Value)
			c, _ := netip.ParsePrefix(ipRules[j].Value)
			return a.Bits() > c.Bits()
		})
		for _, r := range ipRules {
			prefix, _ := netip.ParsePrefix(r.Value)
			family := "ip"
			if prefix.Addr().Is6() {
				family = "ip6"
			}
			line(family+" daddr "+r.Value, r.Target)
		}
		for _, r := range domainRules {
			for _, ip := range m.Cache[r.dnsKey()] {
				family := "ip"
				if ip.Is6() {
					family = "ip6"
				}
				line(family+" daddr "+ip.String(), r.Target)
			}
		}
		if p.IsAdaptive() {
			fmt.Fprintf(&b, "add chain inet %s adaptive\nadd rule inet %s output jump adaptive\n", TableName, TableName)
		}
		if p.Mode == "whitelist" {
			// Preserve the host's specific LAN/corporate routes unless a rule above
			// explicitly overrides them. This keeps independent Work VPN routes usable.
			for _, family := range []string{"-4", "-6"} {
				rows, err := m.routes(ctx, family, "")
				if err != nil {
					return "", nil, err
				}
				for _, r := range rows {
					prefix, err := netip.ParsePrefix(r.Destination)
					if err != nil {
						if a, e := netip.ParseAddr(r.Destination); e == nil {
							prefix = netip.PrefixFrom(a, a.BitLen())
							err = nil
						}
					}
					if err != nil || prefix.Bits() == 0 {
						continue
					}
					kind := "ip"
					if family == "-6" {
						kind = "ip6"
					}
					if r.Device != "" && r.Device != "lo" && ifaceName.MatchString(r.Device) {
						target := r.Device
						if target == engine.Interface {
							target = "vpn"
						}
						line(kind+" daddr "+prefix.Masked().String(), target)
					} else {
						fmt.Fprintf(&b, "add rule inet %s output %s daddr %s return\n", TableName, kind, prefix.Masked())
					}
				}
			}
			line("", p.DirectInterface)
		}
	}
	names := make([]string, 0, len(targets))
	for target := range targets {
		names = append(names, target)
	}
	sort.Strings(names)
	for _, target := range names {
		device := targets[target]
		if device != "" {
			fmt.Fprintf(&b, "add rule inet %s post meta mark %d oifname %q masquerade\n", TableName, m.PacketMark(target), device)
		}
	}
	return b.String(), targets, nil
}
func (m *Manager) Apply(ctx context.Context, p Policy, connected bool, profile string, dns []netip.Addr) error {
	if err := m.load(); err != nil {
		return err
	}
	live := m.Bindings[:0]
	for _, binding := range m.Bindings {
		if _, err := os.Stat(filepath.Join("/sys/fs/cgroup", binding.Group)); err == nil {
			live = append(live, binding)
		}
	}
	m.Bindings = live
	policyJSON, _ := json.Marshal(p)
	key := fmt.Sprintf("%s:%t:%x", profile, connected, sha256.Sum256(policyJSON))
	if p.IsAdaptive() {
		key += ":" + m.AdaptiveScope + ":" + strconv.FormatBool(m.Protected)
	}
	if key != m.PolicyKey {
		if m.permanentActive {
			m.permanentLeases = m.learned
			m.permanentKey = m.PolicyKey
		}
		m.learned = nil
		m.permanentActive = false
		m.adaptiveHash = [32]byte{}
		m.PolicyKey = key
		m.PacketMarks = map[string]uint32{}
	}
	for domain := range m.Observed {
		m.rebuildDNS(domain)
	}
	rules, targets, err := m.Rules(ctx, p, connected, profile, dns)
	if err != nil {
		return err
	}
	if len(targets) > 64 {
		return errors.New("слишком много выходных интерфейсов в правилах маршрутизации")
	}
	for target := range targets {
		if m.PacketMark(target) == 0 {
			return errors.New("исчерпан диапазон меток маршрутизации")
		}
	}
	network := strconv.FormatBool(connected) + fmt.Sprint(dns)
	for _, family := range []string{"-4", "-6"} {
		routes, _ := m.routes(ctx, family, "")
		data, _ := json.Marshal(routes)
		network += string(data)
	}
	names := make([]string, 0, len(targets))
	for target := range targets {
		names = append(names, target)
	}
	sort.Strings(names)
	for _, target := range names {
		device := targets[target]
		if i, err := net.InterfaceByName(device); err == nil {
			addresses, _ := i.Addrs()
			network += fmt.Sprint(target, device, i.Index, i.Flags, addresses)
		}
	}
	if p.IsAdaptive() && p.Adaptive.Hours == 0 {
		if m.permanentActive && m.permanentNetwork != network {
			m.learned = nil
		}
		if !m.permanentActive && m.permanentKey == key && m.permanentNetwork == network {
			m.learned = m.permanentLeases
		}
		m.permanentLeases = nil
		m.permanentKey = ""
		m.permanentNetwork = network
		m.permanentActive = true
	}
	digest := sha256.Sum256([]byte(rules + network))
	automatic := ""
	if p.IsAdaptive() {
		automatic = m.adaptiveRules()
	}
	if digest == m.lastHash {
		if p.IsAdaptive() {
			return m.updateAdaptive(ctx, automatic)
		}
		return nil
	}
	if err = m.save(); err != nil {
		return err
	}
	marks := map[uint32]string{}
	for target := range targets {
		mark := Mark(target)
		if old, ok := marks[mark]; ok && old != target {
			return errors.New("конфликт таблиц маршрутизации")
		}
		marks[mark] = target
		if err = m.prepareTarget(ctx, target, connected); err != nil {
			return err
		}
	}
	if _, err = m.run(ctx, "nft", []string{"-f", "-"}, rules+automatic); err != nil {
		return fmt.Errorf("не удалось применить правила маршрутизации: %w", err)
	}
	m.adaptiveHash = sha256.Sum256([]byte(automatic))
	m.lastHash = digest
	m.Bypass = nil
	for target, device := range targets {
		if target != "vpn" && target != "blocked" && device != "" {
			m.Bypass = append(m.Bypass, Bypass{m.PacketMark(target), device})
		}
	}
	current := map[uint32]bool{}
	for target := range targets {
		current[m.PacketMark(target)] = true
	}
	for packet, target := range m.MarkOwners {
		if current[packet] {
			continue
		}
		for _, family := range []string{"-4", "-6"} {
			_, _ = m.run(ctx, "ip", []string{family, "rule", "del", "priority", Priority, "fwmark", fmt.Sprint(packet), "lookup", fmt.Sprint(Mark(target))}, "")
		}
		delete(m.MarkOwners, packet)
	}
	for target, packet := range m.PacketMarks {
		if !current[packet] {
			delete(m.PacketMarks, target)
		}
	}
	return m.save()
}
func (m *Manager) ForceRefresh() { m.lastHash = [32]byte{} }
