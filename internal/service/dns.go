package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"awgdesktop/internal/routing"
)

// systemResolvers keeps the original stub destinations for interception, while
// preferring resolved's real upstreams to avoid forwarding back into the stub.
func systemResolvers() (servers, capture []netip.Addr) {
	read := func(path string) []netip.Addr {
		data, _ := os.ReadFile(path)
		var result []netip.Addr
		for _, line := range strings.Split(string(data), "\n") {
			parts := strings.Fields(line)
			if len(parts) >= 2 && parts[0] == "nameserver" {
				if ip, err := netip.ParseAddr(parts[1]); err == nil && !ip.IsUnspecified() {
					result = append(result, ip)
				}
			}
		}
		return result
	}
	servers = read("/etc/resolv.conf")
	capture = append(capture, servers...)
	onlyLocal := len(servers) > 0
	for _, ip := range servers {
		if !ip.IsLoopback() {
			onlyLocal = false
		}
	}
	if onlyLocal {
		upstreams := read("/run/systemd/resolve/resolv.conf")
		var external []netip.Addr
		for _, ip := range upstreams {
			if !ip.IsLoopback() {
				external = append(external, ip)
			}
		}
		if len(external) > 0 {
			servers = external
			capture = append(capture, external...)
		}
	}
	return
}

// Called with the service lock. Publish immutable snapshots only after the
// policy routes and kill-switch exceptions for their socket marks exist.
func (s *Service) configureDNS(p routing.Policy, connected bool, profileDNS []netip.Addr) (routing.DNSState, error) {
	var state routing.DNSState
	s.Routing.DNSCapture = nil
	s.Routing.Lookup = nil
	if s.stopping || !routing.HasDomains(p) {
		s.dnsSnapshot = state
		return state, nil
	}
	state.Connected = connected
	if p.IsAdaptive() {
		state.Adaptive = p.Adaptive
		state.Protected = s.settings.KillSwitch
		for _, rule := range p.Rules {
			if rule.Enabled && rule.Kind == "ip" {
				prefix, _ := netip.ParsePrefix(rule.Value)
				state.ManualIPs = append(state.ManualIPs, prefix)
			}
		}
	}
	if connected {
		for _, ip := range profileDNS {
			if ip.IsValid() && !ip.IsLoopback() && !ip.IsUnspecified() {
				state.Servers = append(state.Servers, ip)
			}
		}
		if len(state.Servers) == 0 {
			return state, errors.New("для доменных правил укажите DNS-сервер в VPN-профиле; локальный DNS-адрес не подходит")
		}
		s.Routing.DNSCapture = append(s.Routing.DNSCapture, state.Servers...)
		for _, address := range []string{"127.0.0.1", "127.0.0.53", "127.0.0.54", "::1"} {
			s.Routing.DNSCapture = append(s.Routing.DNSCapture, netip.MustParseAddr(address))
		}
	} else {
		state.Servers, s.Routing.DNSCapture = systemResolvers()
		if len(state.Servers) == 0 {
			return state, errors.New("нет системного DNS-сервера")
		}
	}
	for _, rule := range p.Rules {
		if rule.Enabled && rule.Kind == "domain" {
			state.Domains = append(state.Domains, rule)
		}
	}
	if s.DNS == nil {
		s.DNS = &routing.DNSProxy{Adaptive: s.adaptiveDNS,
			Snapshot: func() (routing.DNSState, error) {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.stopping || s.dnsSnapshot.Revision == "" {
					return routing.DNSState{}, errors.New("доменные правила выключены")
				}
				return s.dnsSnapshot, nil
			},
			Observe: func(previous routing.DNSState, name string, addresses []routing.DNSAddress) error {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.stopping || s.dnsSnapshot.Revision != previous.Revision {
					return errors.New("маршрутизация изменилась во время DNS-запроса")
				}
				if len(addresses) == 0 || !previous.Matches(name) {
					return nil
				}
				if err := s.Routing.ObserveDNS(routing.Policy{Rules: previous.Domains}, name, addresses); err != nil {
					return err
				}
				// Install routes before releasing the answer to the application.
				return s.syncRouting(context.Background(), false)
			},
		}
	}
	if err := s.DNS.Start(); err != nil {
		return state, err
	}
	s.Routing.DNSIPv6 = s.DNS.IPv6
	return state, nil
}

func (s *Service) publishDNS(ctx context.Context, state routing.DNSState, profile string, p routing.Policy, refresh bool) {
	if len(state.Domains) == 0 && state.Adaptive == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	state.Direct = map[string]routing.DNSRoute{}
	var targets []string
	for _, rule := range state.Domains {
		targets = append(targets, rule.Target)
	}
	if state.Adaptive != nil {
		targets = append(targets, state.Adaptive.Targets(state.Protected)...)
		if state.Connected {
			state.VPN = routing.DNSRoute{Device: "awgd0", Servers: state.Servers, Mark: s.Routing.PacketMarks["vpn"]}
		}
	}
	for _, target := range targets {
		if _, ok := state.Direct[target]; ok || target == "vpn" {
			continue
		}
		mark := s.Routing.PacketMarks[target]
		route := routing.DNSRoute{Mark: mark}
		for _, b := range s.Routing.Bypass {
			if b.Mark == mark {
				route.Device = b.Interface
				break
			}
		}
		if route.Device != "" {
			old := s.dnsSnapshot.Direct[target]
			if !refresh && old.Device == route.Device && old.Mark == mark {
				route.Servers = old.Servers
			} else {
				// An unavailable link fails only its own names, never the VPN connection.
				route.Servers, _ = routing.InterfaceDNS(ctx, s.Conn, route.Device)
			}
		}
		state.Direct[target] = route
	}
	if state.Adaptive != nil {
		// Exclude transient packet marks from the network signature.
		links := map[string]any{}
		for target, r := range state.Direct {
			var addresses []string
			if intf, e := net.InterfaceByName(r.Device); e == nil {
				ips, _ := intf.Addrs()
				for _, ip := range ips {
					addresses = append(addresses, ip.String())
				}
			}
			links[target] = []any{r.Device, r.Servers, addresses}
		}
		raw, _ := json.Marshal([]any{profile, state.Connected, state.Servers, links})
		state.Network = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	data, _ := json.Marshal([]any{profile, p, state, s.settings.Owner, s.adaptiveEpoch})
	state.Revision = fmt.Sprintf("%x", sha256.Sum256(data))
	s.dnsSnapshot = state
	s.Routing.Lookup = state.Lookup
}
