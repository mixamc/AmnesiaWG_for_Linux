// SPDX-License-Identifier: MIT
package routing

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxDomainGroups   = 32
	maxGroupedDomains = 512
)

type DomainGroup struct {
	Name         string   `json:"name"`
	Target       string   `json:"target"`
	Enabled      bool     `json:"enabled"`
	Domains      []string `json:"domains"`
	Networks     []string `json:"networks,omitempty"`
	AdaptiveOnly bool     `json:"adaptive_only,omitempty"`
	ExactDomain  bool     `json:"exact_domain,omitempty"`
}

func validateDomainGroups(groups []DomainGroup) error {
	if len(groups) > maxDomainGroups {
		return fmt.Errorf("разрешено не более %d групп доменов", maxDomainGroups)
	}
	names := map[string]bool{}
	active := map[string]string{}
	activeNetworks := map[string]string{}
	total := 0
	for i := range groups {
		group := &groups[i]
		group.Name = strings.TrimSpace(group.Name)
		key := strings.ToLower(group.Name)
		if key == "" || utf8.RuneCountInString(key) > 80 || strings.IndexFunc(key, unicode.IsControl) >= 0 || names[key] {
			return fmt.Errorf("неверное или повторяющееся имя группы: %q", group.Name)
		}
		names[key] = true
		if !validTarget(group.Target) || group.Target == "awgd0" || (len(group.Domains) == 0 && len(group.Networks) == 0) {
			return fmt.Errorf("укажите интерфейс, домены или адреса для группы %q", group.Name)
		}
		total += len(group.Domains) + len(group.Networks)
		if total > maxGroupedDomains {
			return fmt.Errorf("в одном наборе разрешено не более %d записей в группах", maxGroupedDomains)
		}
		seen := map[string]bool{}
		for i, value := range group.Domains {
			host := strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), "."), "*.")
			if !validHost(host) || strings.Trim(host, "0123456789.") == "" || seen[host] {
				return fmt.Errorf("неверный или повторяющийся домен в группе %q: %q", group.Name, value)
			}
			seen[host] = true
			group.Domains[i] = host
			if group.Enabled {
				if other, ok := active[host]; ok {
					return fmt.Errorf("домен %q уже включён в группу %q", host, other)
				}
				active[host] = group.Name
			}
		}
		clear(seen)
		for i, value := range group.Networks {
			value = strings.TrimSpace(value)
			if addr, err := netip.ParseAddr(value); err == nil && addr.Zone() == "" {
				value = netip.PrefixFrom(addr, addr.BitLen()).String()
			}
			prefix, err := netip.ParsePrefix(value)
			if err != nil || prefix.Addr().Is4In6() {
				return fmt.Errorf("неверный IP или CIDR в группе %q: %q", group.Name, value)
			}
			key := prefix.Masked().String()
			if seen[key] {
				return fmt.Errorf("повторяющаяся подсеть в группе %q: %q", group.Name, key)
			}
			seen[key] = true
			group.Networks[i] = key
			if group.Enabled {
				if other, ok := activeNetworks[key]; ok {
					return fmt.Errorf("подсеть %q уже включена в группу %q", key, other)
				}
				activeNetworks[key] = group.Name
			}
		}
	}
	return nil
}

// Keep explicit domain rules ahead of a group for the same name.
// Group routes are learned on demand from the selected interface's DNS.
func (p Policy) WithDomainGroups(protected bool) Policy {
	if !p.Enabled || len(p.DomainGroups) == 0 {
		return p
	}
	explicit := map[string]bool{}
	explicitNetworks := map[string]bool{}
	for _, rule := range p.Rules {
		if rule.Enabled && rule.Kind == "domain" {
			explicit[rule.dnsKey()] = true
		}
		if rule.Enabled && rule.Kind == "ip" {
			explicitNetworks[rule.Value] = true
		}
	}
	p.Rules = slices.Clone(p.Rules)
	for _, group := range p.DomainGroups {
		if !group.Enabled || (group.AdaptiveOnly && !p.IsAdaptive()) {
			continue
		}
		target := group.Target
		if group.AdaptiveOnly && protected && !p.Adaptive.AllowDirect && target != "vpn" {
			target = "blocked"
		}
		for _, host := range group.Domains {
			rule := Rule{Enabled: true, Kind: "domain", Value: host, Target: target, OnDemandDNS: true, ExactDomain: group.ExactDomain}
			if !explicit[rule.dnsKey()] {
				p.Rules = append(p.Rules, rule)
			}
		}
		for _, prefix := range group.Networks {
			if !explicitNetworks[prefix] {
				p.Rules = append(p.Rules, Rule{Enabled: true, Kind: "ip", Value: prefix, Target: target})
			}
		}
	}
	return p
}
