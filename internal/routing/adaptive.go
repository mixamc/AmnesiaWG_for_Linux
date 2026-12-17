// SPDX-License-Identifier: MIT
package routing

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
)

type Chain struct {
	Domain      string   `json:"domain"`
	Order       []string `json:"order"`
	Protocol    string   `json:"protocol"`
	Port        uint16   `json:"port"`
	DNSVia      string   `json:"dns_via,omitempty"`
	ExactDomain bool     `json:"exact_domain,omitempty"`
}

type PinnedDomain struct {
	Domain      string `json:"domain"`
	Target      string `json:"target"`
	ExactDomain bool   `json:"exact_domain,omitempty"`
}

type AdaptiveConfig struct {
	Order       []string       `json:"order"`
	Chains      []Chain        `json:"chains"`
	AllSites    bool           `json:"all_sites"`
	Hours       int            `json:"hours"` // zero: keep the successful interface until manually forgotten
	TimeoutMS   int            `json:"timeout_ms"`
	Attempts    int            `json:"attempts"`
	Retry       bool           `json:"retry"`
	OnChange    bool           `json:"on_change"`
	Persist     bool           `json:"persist"`
	AllowDirect bool           `json:"allow_direct"`
	Pins        []PinnedDomain `json:"pins,omitempty"`
}

func (p Policy) IsAdaptive() bool { return p.Enabled && p.Mode == "adaptive" && p.Adaptive != nil }
func validateOrder(order []string) error {
	if len(order) == 0 || len(order) > 8 {
		return errors.New("укажите от 1 до 8 интерфейсов в цепочке")
	}
	for i, v := range order {
		if !validTarget(v) || v == "awgd0" || slices.Contains(order[:i], v) {
			return errors.New("недопустимый или повторный интерфейс в цепочке")
		}
	}
	return nil
}
func (a *AdaptiveConfig) validate() error {
	if a.Hours < 0 || a.Hours > 8760 || a.TimeoutMS < 250 || a.TimeoutMS > 5000 || a.Attempts < 1 || a.Attempts > 3 || len(a.Chains) > 128 || len(a.Pins) > 128 {
		return errors.New("проверьте параметры адаптивной маршрутизации")
	}
	if a.AllSites || len(a.Order) > 0 {
		if err := validateOrder(a.Order); err != nil {
			return err
		}
	}
	if !a.AllSites && len(a.Chains) == 0 && len(a.Pins) == 0 {
		return errors.New("добавьте цепочку или закрепление домена либо включите проверку всех сайтов")
	}
	seen := map[string]bool{}
	for i := range a.Chains {
		c := &a.Chains[i]
		c.Domain = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(c.Domain)), "."), "*.")
		if !validHost(c.Domain) || seen[c.Domain] {
			return fmt.Errorf("неверный или повторный домен цепочки: %s", c.Domain)
		}
		seen[c.Domain] = true
		if c.Port == 0 || (c.Protocol != "https" && c.Protocol != "tcp") {
			return errors.New("выберите HTTPS или TCP и порт от 1 до 65535")
		}
		if err := validateOrder(c.Order); err != nil {
			return err
		}
		if c.DNSVia != "" && (!validTarget(c.DNSVia) || c.DNSVia == "awgd0") {
			return errors.New("недопустимый интерфейс DNS")
		}
	}
	clear(seen)
	for i := range a.Pins {
		pin := &a.Pins[i]
		pin.Domain = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(pin.Domain)), "."), "*.")
		if !validHost(pin.Domain) || seen[pin.Domain] {
			return fmt.Errorf("неверный или повторный закреплённый домен: %s", pin.Domain)
		}
		if !validTarget(pin.Target) || pin.Target == "awgd0" {
			return errors.New("недопустимый интерфейс закреплённого домена")
		}
		seen[pin.Domain] = true
	}
	return nil
}

// Pins use the ordinary domain routing path, including DNS on the chosen
// interface. The persistent rules are untouched and take precedence on a tie.
func (p Policy) WithAdaptivePins(protected bool) Policy {
	if !p.IsAdaptive() || len(p.Adaptive.Pins) == 0 {
		return p
	}
	p.Rules = slices.Clone(p.Rules)
	for _, pin := range p.Adaptive.Pins {
		if slices.ContainsFunc(p.Rules, func(r Rule) bool {
			return r.Enabled && r.Kind == "domain" && r.Value == pin.Domain && r.ExactDomain == pin.ExactDomain
		}) {
			continue
		}
		target := pin.Target
		if protected && !p.Adaptive.AllowDirect && target != "vpn" {
			target = "blocked"
		}
		p.Rules = append(p.Rules, Rule{Enabled: true, Kind: "domain", Value: pin.Domain, Target: target, ExactDomain: pin.ExactDomain})
	}
	return p
}
func validHost(name string) bool {
	if !domainName.MatchString(name) || !strings.Contains(name, ".") {
		return false
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return false
	}
	for _, l := range strings.Split(name, ".") {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
	}
	return true
}
func (a *AdaptiveConfig) Targets(protected bool) []string {
	var all []string
	add := func(order []string) {
		for _, v := range order {
			if (v == "vpn" || !protected || a.AllowDirect) && !slices.Contains(all, v) {
				all = append(all, v)
			}
		}
	}
	if a.AllSites {
		add(a.Order)
	}
	for _, c := range a.Chains {
		add(c.Order)
		if c.DNSVia != "" {
			add([]string{c.DNSVia})
		}
	}
	return all
}
func (s DNSState) ChainFor(name string, qtype uint16) (Chain, bool) {
	var best Chain
	if s.Adaptive == nil || s.Matches(name) || !validHost(name) {
		return best, false
	}
	for _, c := range s.Adaptive.Chains {
		if matchesDomain(name, c.Domain, c.ExactDomain) && len(c.Domain) > len(best.Domain) {
			best = c
		}
	}
	if best.Domain != "" {
		return best, true
	}
	if !s.Adaptive.AllSites || (qtype != dns.TypeA && qtype != dns.TypeAAAA && qtype != dns.TypeHTTPS && qtype != dns.TypeSVCB) {
		return best, false
	}
	for _, suffix := range []string{"arpa", "local", "localhost", "internal", "lan", "home", "onion", "invalid"} {
		if DomainMatches(name, suffix) {
			return best, false
		}
	}
	return Chain{Order: s.Adaptive.Order, Protocol: "https", Port: 443}, true
}

type Decision struct {
	Name        string `json:"name"`
	Target      string `json:"target"`
	Device      string `json:"device"`
	Protocol    string `json:"protocol"`
	Port        uint16 `json:"port"`
	Latency     int64  `json:"latency_ms"`
	Chosen      int64  `json:"chosen"`
	Checked     int64  `json:"checked"`
	Network     string `json:"network"`
	Fingerprint string `json:"fingerprint"`
}

func (c Chain) Key() string {
	data, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func (d Decision) Valid(c Chain, a *AdaptiveConfig, now int64) bool {
	return d.Target != "" && d.Fingerprint == c.Key() && slices.Contains(c.Order, d.Target) && (a.Hours == 0 || now < d.Chosen+int64(a.Hours)*3600)
}
func (s DNSState) Candidate(target string) (DNSRoute, bool) {
	r, ok := s.exitRoute(target)
	return r, ok && len(r.Servers) > 0
}

func (s DNSState) exitRoute(target string) (DNSRoute, bool) {
	r := s.Direct[target]
	if target == "vpn" {
		if !s.Connected {
			return DNSRoute{}, false
		}
		r = s.VPN
	} else if s.Protected && !s.Adaptive.AllowDirect {
		return DNSRoute{}, false
	}
	return r, r.Device != "" && r.Mark&0xff000000 == 0x6a000000
}

type Prober struct {
	Exchange func(context.Context, *dns.Msg, DNSRoute) (*dns.Msg, error)
	Check    func(context.Context, string, netip.Addr, Chain, DNSRoute) error
}

// An ordinary DNS lookup must not turn a privileged service into a client of
// local daemons. Allow private destinations only for explicitly configured names.
func usableProbeIP(ip netip.Addr, explicit bool) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return false
	}
	if !explicit && (ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("0.0.0.0/8").Contains(ip)) {
		return false
	}
	return true
}
func checkEndpoint(ctx context.Context, name string, ip netip.Addr, c Chain, r DNSRoute) error {
	address := net.JoinHostPort(ip.String(), strconv.Itoa(int(c.Port)))
	dialer := markedDialer(r)
	if c.Protocol == "tcp" {
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err == nil {
			conn.Close()
		}
		return err
	}
	// No proxy environment, redirect following, cookies, credentials or body.
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32768,
		TLSClientConfig: &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", address)
		}}
	defer tr.CloseIdleConnections()
	host := name
	if c.Port != 443 {
		host = net.JoinHostPort(name, strconv.Itoa(int(c.Port)))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://"+host+"/", nil)
	if err != nil {
		return err
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 500 {
		return errors.New("сервис не отвечает")
	}
	return nil
}

// Query both families via the same bound resolver. Never let the OS resolve
// the probe hostname through its default DNS path.
func (p Prober) probe(ctx context.Context, s DNSState, name string, c Chain, r, resolver DNSRoute) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan bool, 2)
	for _, kind := range []uint16{dns.TypeA, dns.TypeAAAA} {
		go func() {
			ok := false
			defer func() { result <- ok }()
			q := new(dns.Msg)
			q.SetQuestion(dns.Fqdn(name), kind)
			msg, err := p.Exchange(ctx, q, resolver)
			if err != nil || msg.Rcode != dns.RcodeSuccess {
				return
			}
			tried := 0
			for _, a := range DNSAddresses(msg) {
				if !usableProbeIP(a.IP, c.Domain != "") || ctx.Err() != nil {
					continue
				}
				manual := false
				for _, prefix := range s.ManualIPs {
					if prefix.Contains(a.IP) {
						manual = true
						break
					}
				}
				if manual {
					continue
				}
				if p.Check(ctx, name, a.IP, c, r) == nil {
					ok = true
					return
				}
				tried++
				if tried >= 2 {
					return
				}
			}
		}()
	}
	for range 2 {
		select {
		case ok := <-result:
			if ok {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New("проверка не прошла")
}

// Select only within the configured chain. A cached preference is independent
// of DNS TTL; retrying it does not extend its user-defined lifetime.
func (p Prober) Select(ctx context.Context, s DNSState, c Chain, q *dns.Msg, old Decision) (Decision, *dns.Msg, error) {
	if p.Exchange == nil {
		p.Exchange = MarkedDNSExchange
	}
	if p.Check == nil {
		p.Check = checkEndpoint
	}
	a := s.Adaptive
	var fixedDNS DNSRoute
	if c.DNSVia != "" {
		var ok bool
		fixedDNS, ok = s.Candidate(c.DNSVia)
		if !ok {
			return Decision{}, nil, errors.New("выбранный DNS-интерфейс недоступен")
		}
	}
	candidate := func(target string) (DNSRoute, DNSRoute, bool) {
		if c.DNSVia != "" {
			// A traffic exit does not need its own resolver with a fixed DNS interface.
			r, ok := s.exitRoute(target)
			return r, fixedDNS, ok
		}
		r, ok := s.Candidate(target)
		return r, r, ok
	}
	name := strings.TrimSuffix(strings.ToLower(q.Question[0].Name), ".")
	now := time.Now().Unix()
	valid := old.Name == name && old.Valid(c, a, now)
	order := slices.Clone(c.Order)
	if valid && !(a.OnChange && old.Network != s.Network) {
		order = append([]string{old.Target}, slices.DeleteFunc(order, func(x string) bool { return x == old.Target })...)
		if !a.Retry {
			order = order[:1]
		}
		if route, resolver, ok := candidate(old.Target); ok && (!a.Retry || now-old.Checked < 60) {
			answer, err := p.Exchange(ctx, q.Copy(), resolver)
			if err == nil && answer.Rcode == dns.RcodeSuccess {
				old.Device = route.Device
				return old, answer, nil
			}
			if !a.Retry {
				return Decision{}, nil, errors.New("сохранённый маршрут недоступен")
			}
			order = order[1:]
		}
	}
	for i, target := range order {
		route, resolver, ok := candidate(target)
		if !ok {
			continue
		}
		for attempt := 0; attempt < a.Attempts; attempt++ {
			if ctx.Err() != nil {
				return Decision{}, nil, ctx.Err()
			}
			timeout := time.Duration(a.TimeoutMS) * time.Millisecond
			if deadline, ok := ctx.Deadline(); ok {
				left := time.Until(deadline) / time.Duration((len(order)-i)*a.Attempts-attempt+1)
				if left < timeout {
					timeout = left
				}
			}
			start := time.Now()
			trial, cancel := context.WithTimeout(ctx, timeout)
			err := p.probe(trial, s, name, c, route, resolver)
			cancel()
			if err != nil {
				continue
			}
			elapsed := time.Since(start).Milliseconds()
			answer, err := p.Exchange(ctx, q.Copy(), resolver)
			if err != nil || answer.Rcode != dns.RcodeSuccess {
				continue
			}
			d := Decision{Name: name, Target: target, Device: route.Device, Protocol: c.Protocol, Port: c.Port, Latency: elapsed, Chosen: now, Checked: now, Network: s.Network, Fingerprint: c.Key()}
			if valid && old.Target == target {
				d.Chosen = old.Chosen
			}
			return d, answer, nil
		}
	}
	// An arbitrary DNS question can also be from SSH, mail or NTP.
	// If HTTPS is absent, preserve ordinary resolution only when the default
	// path is allowed. Never fall back for an explicit or pinned chain.
	if c.Domain == "" && !valid && ctx.Err() == nil {
		fallback := "vpn"
		if !s.Connected {
			fallback = "auto"
		}
		if slices.Contains(c.Order, fallback) {
			if route, ok := s.Candidate(fallback); ok {
				reply, err := p.Exchange(ctx, q.Copy(), route)
				return Decision{}, reply, err
			}
		}
	}
	return Decision{}, nil, errors.New("нет доступного маршрута")
}
