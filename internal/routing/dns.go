// SPDX-License-Identifier: MIT
package routing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/netutil"
)

const DNSPort = 53535
const DNSMark = 0x6b000001

type DNSRoute struct {
	Servers []netip.Addr
	Device  string
	Mark    uint32
}

type DNSState struct {
	Adaptive  *AdaptiveConfig
	Network   string
	VPN       DNSRoute
	Protected bool
	ManualIPs []netip.Prefix
	Direct    map[string]DNSRoute
	Revision  string
	Servers   []netip.Addr
	Connected bool
	Domains   []Rule
}
type DNSAddress struct {
	IP  netip.Addr
	TTL time.Duration
}
type DNSProxy struct {
	Adaptive func(context.Context, DNSState, Chain, *dns.Msg) (*dns.Msg, error)
	Snapshot func() (DNSState, error)
	Observe  func(DNSState, string, []DNSAddress) error
	Exchange func(context.Context, *dns.Msg, DNSRoute) (*dns.Msg, error)
	servers  []*dns.Server
	IPv6     bool
	slots    chan struct{}
}

func matchingDomain(rules []Rule, name string) Rule {
	var best Rule
	for _, r := range rules {
		if r.Enabled && r.Kind == "domain" && matchesDomain(name, r.Value, r.ExactDomain) &&
			(len(r.Value) > len(best.Value) || (r.Value == best.Value && r.ExactDomain && !best.ExactDomain)) {
			best = r
		}
	}
	return best
}

func (s DNSState) Matches(name string) bool { return matchingDomain(s.Domains, name).Value != "" }

// Both interactive queries and background refresh must use the same resolver.
// A missing direct link must never cause a retry over the tunnel or vice versa.
func (s DNSState) Route(name string) (DNSRoute, error) {
	target := matchingDomain(s.Domains, name).Target
	switch target {
	case "vpn":
		if !s.Connected {
			return DNSRoute{}, errors.New("VPN отключён")
		}
	case "":
	default:
		route, ok := s.Direct[target]
		if !ok || route.Device == "" || len(route.Servers) == 0 || route.Mark&0xff000000 != 0x6a000000 {
			return DNSRoute{}, fmt.Errorf("нет DNS для интерфейса %s", target)
		}
		return route, nil
	}
	return DNSRoute{Servers: s.Servers, Mark: DNSMark}, nil
}

func markedDialer(route DNSRoute) *net.Dialer {
	return &net.Dialer{Timeout: 2 * time.Second, Control: func(_, _ string, conn syscall.RawConn) error {
		var socketErr error
		err := conn.Control(func(fd uintptr) {
			if route.Device != "" {
				socketErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, route.Device)
				if socketErr != nil {
					return
				}
			}
			socketErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, int(route.Mark))
		})
		return errors.Join(err, socketErr)
	}}
}
func MarkedDNSExchange(ctx context.Context, request *dns.Msg, route DNSRoute) (*dns.Msg, error) {
	dialer := markedDialer(route)
	var last error
	for _, server := range route.Servers {
		if !server.IsValid() || server.IsUnspecified() {
			continue
		}
		client := &dns.Client{Net: "udp", UDPSize: 4096, Timeout: 2 * time.Second, Dialer: dialer}
		response, _, err := client.ExchangeContext(ctx, request, net.JoinHostPort(server.String(), "53"))
		if err == nil && response.Truncated {
			client.Net = "tcp"
			response, _, err = client.ExchangeContext(ctx, request, net.JoinHostPort(server.String(), "53"))
		}
		if err == nil {
			return response, nil
		}
		last = err
	}
	if last == nil {
		last = errors.New("нет доступных DNS-серверов для выбранного маршрута")
	}
	return nil, last
}
func DNSAddresses(response *dns.Msg) []DNSAddress {
	addresses := []DNSAddress{}
	add := func(ip net.IP, seconds uint32) {
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			return
		}
		a = a.Unmap()
		if a.IsUnspecified() || a.IsMulticast() {
			return
		}
		ttl := time.Duration(seconds) * time.Second
		if ttl < time.Second {
			ttl = time.Second
		}
		if ttl > 24*time.Hour {
			ttl = 24 * time.Hour
		}
		addresses = append(addresses, DNSAddress{a, ttl})
	}
	hints := func(values []dns.SVCBKeyValue, ttl uint32) {
		for _, value := range values {
			switch v := value.(type) {
			case *dns.SVCBIPv4Hint:
				for _, ip := range v.Hint {
					add(ip, ttl)
				}
			case *dns.SVCBIPv6Hint:
				for _, ip := range v.Hint {
					add(ip, ttl)
				}
			}
		}
	}
	for _, answer := range response.Answer {
		switch r := answer.(type) {
		case *dns.A:
			add(r.A, r.Hdr.Ttl)
		case *dns.AAAA:
			add(r.AAAA, r.Hdr.Ttl)
		case *dns.HTTPS:
			hints(r.Value, r.Hdr.Ttl)
		case *dns.SVCB:
			hints(r.Value, r.Hdr.Ttl)
		}
	}
	return addresses
}
func (p *DNSProxy) ServeDNS(writer dns.ResponseWriter, request *dns.Msg) {
	fail := func(code int) {
		response := new(dns.Msg)
		response.SetRcode(request, code)
		_ = writer.WriteMsg(response)
	}
	if request.Opcode != dns.OpcodeQuery || len(request.Question) != 1 || request.Question[0].Qtype == dns.TypeAXFR || request.Question[0].Qtype == dns.TypeIXFR {
		fail(dns.RcodeRefused)
		return
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		fail(dns.RcodeServerFailure)
		return
	}
	state, err := p.Snapshot()
	if err != nil {
		fail(dns.RcodeServerFailure)
		return
	}
	name := strings.TrimSuffix(strings.ToLower(request.Question[0].Name), ".")
	if chain, ok := state.ChainFor(name, request.Question[0].Qtype); ok {
		if p.Adaptive == nil {
			fail(dns.RcodeServerFailure)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
		defer cancel()
		answer, e := p.Adaptive(ctx, state, chain, request.Copy())
		if e != nil || answer == nil {
			fail(dns.RcodeServerFailure)
			return
		}
		_ = writer.WriteMsg(answer)
		return
	}
	route, err := state.Route(name)
	if err != nil {
		fail(dns.RcodeServerFailure)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	exchange := p.Exchange
	if exchange == nil {
		exchange = MarkedDNSExchange
	}
	response, err := exchange(ctx, request.Copy(), route)
	if err != nil {
		fail(dns.RcodeServerFailure)
		return
	}
	if err = p.Observe(state, name, DNSAddresses(response)); err != nil {
		fail(dns.RcodeServerFailure)
		return
	}
	_ = writer.WriteMsg(response)
}
func (p *DNSProxy) Start() error {
	if len(p.servers) > 0 {
		return nil
	}
	if p.slots == nil {
		p.slots = make(chan struct{}, 64)
	}
	p.IPv6 = false
	for _, spec := range []struct{ network, address string }{{"udp4", "127.0.0.153:53535"}, {"tcp4", "127.0.0.153:53535"}, {"udp6", "[::1]:53535"}, {"tcp6", "[::1]:53535"}} {
		server := &dns.Server{Handler: p, UDPSize: 4096, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, MaxTCPQueries: 100}
		var err error
		if strings.HasPrefix(spec.network, "udp") {
			server.PacketConn, err = net.ListenPacket(spec.network, spec.address)
			server.Net = "udp"
		} else {
			server.Listener, err = net.Listen(spec.network, spec.address)
			if err == nil {
				server.Listener = netutil.LimitListener(server.Listener, 128)
			}
			server.Net = "tcp"
		}
		if err != nil {
			if strings.HasSuffix(spec.network, "6") && (errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT)) {
				continue
			}
			for _, s := range p.servers {
				if s.PacketConn != nil {
					_ = s.PacketConn.Close()
				}
				if s.Listener != nil {
					_ = s.Listener.Close()
				}
			}
			p.servers = nil
			return fmt.Errorf("не удалось открыть локальный DNS маршрутизации: %w", err)
		}
		if spec.network == "udp6" {
			p.IPv6 = true
		}
		p.servers = append(p.servers, server)
		go func() { _ = server.ActivateAndServe() }()
	}
	return nil
}
func HasDomains(p Policy) bool {
	if p.IsAdaptive() {
		return true
	}
	if !p.Enabled {
		return false
	}
	for _, r := range p.Rules {
		if r.Enabled && r.Kind == "domain" {
			return true
		}
	}
	return false
}
func DomainMatches(name, rule string) bool { return name == rule || strings.HasSuffix(name, "."+rule) }

func matchesDomain(name, domain string, exact bool) bool {
	if exact {
		return name == domain
	}
	return DomainMatches(name, domain)
}

func (r Rule) dnsKey() string {
	if r.ExactDomain {
		return "=" + r.Value
	}
	return r.Value
}
func (s DNSState) Lookup(ctx context.Context, domain string) ([]netip.Addr, error) {
	route, err := s.Route(domain)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	var last error
	for _, kind := range []uint16{dns.TypeA, dns.TypeAAAA} {
		request := new(dns.Msg)
		request.SetQuestion(dns.Fqdn(domain), kind)
		response, err := MarkedDNSExchange(ctx, request, route)
		if err != nil {
			last = err
			continue
		}
		for _, a := range DNSAddresses(response) {
			ips = append(ips, a.IP)
		}
	}
	return ips, last
}
