// SPDX-License-Identifier: MIT
package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
)

const Interface = "awgd0"
const Table = "47321"
const MainPriority = "10321"
const VPNPriority = "10322"

type Remote struct {
	IP   netip.Addr `json:"ip"`
	Port uint16     `json:"port"`
}
type RouteBypass struct {
	Mark      uint32
	Interface string
}

// Every replacement is one nft transaction. There is deliberately no general
// established/related or LAN bypass: existing TCP connections must not leak.
func FirewallRules(remotes []Remote) string {
	return FirewallRulesWithRouting(remotes, nil)
}
func FirewallRulesWithRouting(remotes []Remote, bypass []RouteBypass) string {
	var b strings.Builder
	b.WriteString("add table inet awgdesktop\nflush table inet awgdesktop\n")
	b.WriteString("add chain inet awgdesktop output { type filter hook output priority -150; policy drop; }\n")
	b.WriteString("add chain inet awgdesktop forward { type filter hook forward priority -150; policy drop; }\n")
	// OUTPUT's oif can describe the initial route even after a route-chain mark
	// changes it. Verify the actual egress again after rerouting and source NAT.
	b.WriteString("add chain inet awgdesktop egress { type filter hook postrouting priority 150; policy drop; }\n")
	for _, chain := range []string{"output", "egress"} {
		fmt.Fprintf(&b, "add rule inet awgdesktop %s oifname %q accept\n", chain, "lo")
		fmt.Fprintf(&b, "add rule inet awgdesktop %s oifname %q accept\n", chain, Interface)
		if chain == "output" {
			b.WriteString("add rule inet awgdesktop output meta mark & 0xff000000 == 0x6a000000 accept\n")
		}
		for _, r := range bypass {
			valid := len(r.Interface) > 0 && len(r.Interface) <= 15
			for _, c := range r.Interface {
				if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.ContainsRune("_.:-", c)) {
					valid = false
				}
			}
			if valid && r.Mark&0xff000000 == 0x6a000000 {
				fmt.Fprintf(&b, "add rule inet awgdesktop %s meta mark %d oifname %q accept\n", chain, r.Mark, r.Interface)
			}
		}
		fmt.Fprintf(&b, "add rule inet awgdesktop %s meta nfproto ipv4 udp sport 68 udp dport 67 accept\n", chain)
		fmt.Fprintf(&b, "add rule inet awgdesktop %s meta nfproto ipv6 udp sport 546 udp dport 547 accept\n", chain)
		fmt.Fprintf(&b, "add rule inet awgdesktop %s ip6 hoplimit 255 icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept\n", chain)
		for _, r := range remotes {
			if !r.IP.IsValid() || r.IP.Zone() != "" || r.Port == 0 {
				continue
			}
			family := "ip"
			if r.IP.Is6() {
				family = "ip6"
			}
			fmt.Fprintf(&b, "add rule inet awgdesktop %s meta skuid 0 meta mark %s %s daddr %s udp dport %d accept\n", chain, Table, family, r.IP, r.Port)
		}
	}
	b.WriteString("add rule inet awgdesktop forward oifname \"" + Interface + "\" accept\n")
	b.WriteString("add rule inet awgdesktop forward iifname \"" + Interface + "\" ct state established,related accept\n")
	b.WriteString("add rule inet awgdesktop egress iifname \"" + Interface + "\" ct state established,related accept\n")
	return b.String()
}

func (e *Engine) ApplyFirewall(ctx context.Context, enabled bool, remotes []Remote) error {
	if enabled {
		_, err := e.run(ctx, "nft", []string{"-f", "-"}, FirewallRulesWithRouting(remotes, e.RouteBypass))
		if err != nil {
			return err
		}
		digest, err := e.firewallHash(ctx)
		if err != nil {
			return err
		}
		e.firewallDigest = digest
		e.firewallVerified = true
		return nil
	}
	exists, err := e.firewallExists(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	_, err = e.run(ctx, "nft", []string{"delete", "table", "inet", "awgdesktop"}, "")
	if err == nil {
		e.firewallVerified = false
	}
	return err
}

func (e *Engine) FirewallEnabled(ctx context.Context) (bool, error) {
	exists, err := e.firewallExists(ctx)
	if err != nil || !exists {
		return exists, err
	}
	if !e.firewallVerified {
		return true, nil
	}
	digest, err := e.firewallHash(ctx)
	if err != nil {
		return false, err
	}
	return digest == e.firewallDigest, nil
}
func (e *Engine) firewallHash(ctx context.Context) ([32]byte, error) {
	out, err := e.run(ctx, "nft", []string{"-j", "list", "table", "inet", "awgdesktop"}, "")
	if err != nil {
		return [32]byte{}, err
	}
	var data map[string]any
	if err = json.Unmarshal([]byte(out), &data); err != nil {
		return [32]byte{}, err
	}
	// Handles are assigned by the kernel and do not describe rule semantics.
	var clean func(any) any
	clean = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, value := range x {
				if k == "handle" || k == "index" || k == "position" {
					delete(x, k)
				} else {
					x[k] = clean(value)
				}
			}
			return x
		case []any:
			result := []any{}
			for _, item := range x {
				if m, ok := item.(map[string]any); ok {
					if _, meta := m["metainfo"]; meta {
						continue
					}
				}
				result = append(result, clean(item))
			}
			return result
		default:
			return v
		}
	}
	b, err := json.Marshal(clean(data))
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(b), nil
}
func (e *Engine) firewallExists(ctx context.Context) (bool, error) {
	out, err := e.run(ctx, "nft", []string{"-j", "list", "tables"}, "")
	if err != nil {
		return false, err
	}
	var data struct {
		NFTables []struct {
			Table struct {
				Family string `json:"family"`
				Name   string `json:"name"`
			} `json:"table"`
		} `json:"nftables"`
	}
	if err = json.Unmarshal([]byte(out), &data); err != nil {
		return false, err
	}
	for _, entry := range data.NFTables {
		if entry.Table.Family == "inet" && entry.Table.Name == "awgdesktop" {
			return true, nil
		}
	}
	return false, nil
}
