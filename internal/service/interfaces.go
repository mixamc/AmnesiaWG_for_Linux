// SPDX-License-Identifier: MIT
package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"awgdesktop/internal/engine"
	"awgdesktop/internal/routing"
)

const interfaceHistoryLimit = 128

// Called with the service lock or during initialization.
func (s *Service) rememberInterfaces() {
	current, err := routing.Interfaces()
	if err != nil {
		return
	}
	path := filepath.Join(s.Data, "interfaces.json")
	if s.interfaceHistory == nil {
		s.interfaceHistory = []string{}
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &s.interfaceHistory)
		}
	}
	recent := make([]string, 0, interfaceHistoryLimit)
	for _, entry := range current {
		if len(recent) == interfaceHistoryLimit {
			break
		}
		recent = append(recent, entry.Name)
	}
	for _, name := range s.interfaceHistory {
		if len(recent) == interfaceHistoryLimit {
			break
		}
		if !slices.Contains(recent, name) {
			recent = append(recent, name)
		}
	}
	if !slices.Equal(recent, s.interfaceHistory) {
		s.interfaceHistory = recent
		if err := engine.AtomicJSON(path, recent); err != nil {
			s.note("Не удалось сохранить список сетевых интерфейсов")
		}
	}
}

func interfaceChoices(current []routing.Interface, history []string, store routing.Store) []routing.Interface {
	result := slices.Clone(current)
	seen := map[string]bool{"": true, "lo": true, "awgd0": true, "auto": true, "vpn": true, "blocked": true}
	for _, entry := range current {
		seen[entry.Name] = true
	}
	remember := func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		result = append(result, routing.Interface{Name: name, Previous: true})
	}
	for _, name := range history {
		remember(name)
	}
	policies := []routing.Policy{store.Global}
	for _, policy := range store.Profiles {
		policies = append(policies, policy)
	}
	for _, policy := range policies {
		settings := []routing.ModeProfile{{DirectInterface: policy.DirectInterface, Rules: policy.Rules,
			DomainGroups: policy.DomainGroups, Adaptive: policy.Adaptive}}
		for _, stored := range policy.ModeProfiles {
			settings = append(settings, stored)
		}
		for _, mode := range settings {
			remember(mode.DirectInterface)
			for _, group := range mode.DomainGroups {
				remember(group.Target)
			}
			for _, rule := range mode.Rules {
				remember(rule.Target)
			}
			a := mode.Adaptive
			if a == nil {
				continue
			}
			for _, pin := range a.Pins {
				remember(pin.Target)
			}
			for _, target := range a.Order {
				remember(target)
			}
			for _, chain := range a.Chains {
				remember(chain.DNSVia)
				for _, target := range chain.Order {
					remember(target)
				}
			}
		}
	}
	slices.SortFunc(result, func(a, b routing.Interface) int {
		if a.Up != b.Up {
			if a.Up {
				return -1
			}
			return 1
		}
		if a.Previous != b.Previous {
			if b.Previous {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return result
}
