// SPDX-License-Identifier: MIT
package routing

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const MaxRules = 128

var identifier = regexp.MustCompile(`^[0-9a-f]{32}$`)
var ifaceName = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,15}$`)
var domainName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)

type Rule struct {
	ID          string   `json:"id"`
	Enabled     bool     `json:"enabled"`
	Kind        string   `json:"kind"`
	Value       string   `json:"value"`
	Target      string   `json:"target"`
	Arguments   []string `json:"arguments,omitempty"`
	OnDemandDNS bool     `json:"-"`
	ExactDomain bool     `json:"exact_domain,omitempty"`
}
type Policy struct {
	ModeProfiles    map[string]ModeProfile `json:"mode_profiles"`
	DomainGroups    []DomainGroup          `json:"domain_groups,omitempty"`
	Adaptive        *AdaptiveConfig        `json:"adaptive,omitempty"`
	Enabled         bool                   `json:"enabled"`
	Mode            string                 `json:"mode"`
	DirectInterface string                 `json:"direct_interface"`
	Rules           []Rule                 `json:"rules"`
}

// Inactive profiles are stored separately. The selected mode continues to
// use the top-level policy, including when reading older files.
type ModeProfile struct {
	Enabled         bool            `json:"enabled"`
	DirectInterface string          `json:"direct_interface"`
	Rules           []Rule          `json:"rules"`
	DomainGroups    []DomainGroup   `json:"domain_groups,omitempty"`
	Adaptive        *AdaptiveConfig `json:"adaptive,omitempty"`
}
type Store struct {
	Scope    string            `json:"scope"`
	Global   Policy            `json:"global"`
	Profiles map[string]Policy `json:"profiles"`
}

func DefaultPolicy() Policy {
	return Policy{Mode: "exceptions", DirectInterface: "auto", Rules: []Rule{}}
}

func modeDefaults(mode string) Policy {
	p := DefaultPolicy()
	p.Mode = mode
	if mode == "adaptive" {
		p.Adaptive = &AdaptiveConfig{Order: []string{"auto", "vpn"}, Hours: 24,
			TimeoutMS: 1500, Attempts: 1, AllSites: true, Persist: true, Retry: true}
	}
	return p
}

func (p Policy) modeSettings() ModeProfile {
	return ModeProfile{Enabled: p.Enabled, DirectInterface: p.DirectInterface,
		Rules: p.Rules, DomainGroups: p.DomainGroups, Adaptive: p.Adaptive}
}

func (p *Policy) SeparateModes() {
	if p.ModeProfiles != nil {
		return
	}
	p.ModeProfiles = map[string]ModeProfile{}
	var ordinary, adaptive []DomainGroup
	for _, group := range p.DomainGroups {
		if group.AdaptiveOnly {
			adaptive = append(adaptive, group)
		} else {
			ordinary = append(ordinary, group)
		}
	}
	if p.Mode != "exceptions" {
		settings := p.modeSettings()
		settings.Adaptive = nil
		settings.DomainGroups = ordinary
		p.ModeProfiles["exceptions"] = settings
	}
	if p.Mode != "adaptive" {
		if p.Adaptive != nil || len(adaptive) > 0 {
			settings := modeDefaults("adaptive").modeSettings()
			if p.Adaptive != nil {
				settings.Adaptive = p.Adaptive
			}
			settings.DomainGroups = adaptive
			p.ModeProfiles["adaptive"] = settings
		}
		p.Adaptive = nil
		p.DomainGroups = ordinary
	}
}

func (s *Store) SeparateModes() {
	s.Global.SeparateModes()
	for id, policy := range s.Profiles {
		policy.SeparateModes()
		s.Profiles[id] = policy
	}
}

func (p *Policy) ResetMode(mode string) error {
	if mode != "exceptions" && mode != "whitelist" && mode != "adaptive" {
		return errors.New("неизвестный режим маршрутизации")
	}
	p.SeparateModes()
	if p.Mode != mode {
		delete(p.ModeProfiles, mode)
		return nil
	}
	profiles := p.ModeProfiles
	*p = modeDefaults(mode)
	p.ModeProfiles = profiles
	return nil
}
func DefaultStore() Store {
	return Store{Scope: "global", Global: DefaultPolicy(), Profiles: map[string]Policy{}}
}
func (s Store) Clone() Store {
	b, _ := json.Marshal(s)
	var c Store
	_ = json.Unmarshal(b, &c)
	return c
}
func (s Store) Policy(profile string) Policy {
	p := s.Global
	if s.Scope == "profile" {
		if selected, ok := s.Profiles[profile]; ok {
			p = selected
		}
	}
	p.ModeProfiles = nil
	return p
}
func (s *Store) SetScope(scope string, profiles []string) error {
	if scope != "global" && scope != "profile" {
		return errors.New("неизвестная область правил")
	}
	if s.Profiles == nil {
		s.Profiles = map[string]Policy{}
	}
	if s.Scope == "global" && scope == "profile" {
		for _, id := range profiles {
			b, _ := json.Marshal(s.Global)
			var p Policy
			_ = json.Unmarshal(b, &p)
			s.Profiles[id] = p
		}
	}
	s.Scope = scope
	return nil
}
func validTarget(s string) bool {
	return s == "vpn" || s == "auto" || (ifaceName.MatchString(s) && s != "lo" && s != "blocked")
}
func (p *Policy) Validate() error {
	if len(p.ModeProfiles) > 2 {
		return errors.New("слишком много наборов для режимов маршрутизации")
	}
	for mode, saved := range p.ModeProfiles {
		if mode == p.Mode {
			return errors.New("настройки текущего режима дублируются")
		}
		other := Policy{Mode: mode, Enabled: saved.Enabled, DirectInterface: saved.DirectInterface,
			Rules: saved.Rules, DomainGroups: saved.DomainGroups, Adaptive: saved.Adaptive}
		if err := other.Validate(); err != nil {
			return fmt.Errorf("настройки режима %s: %w", mode, err)
		}
		p.ModeProfiles[mode] = other.modeSettings()
	}
	if p.Mode != "exceptions" && p.Mode != "whitelist" && p.Mode != "adaptive" {
		return errors.New("неизвестный режим маршрутизации")
	}
	if p.Mode == "adaptive" && p.Adaptive == nil {
		return errors.New("настройте порядок интерфейсов")
	}
	if p.Adaptive != nil {
		if err := p.Adaptive.validate(); err != nil {
			return err
		}
	}
	if err := validateDomainGroups(p.DomainGroups); err != nil {
		return err
	}
	if !validTarget(p.DirectInterface) || p.DirectInterface == "vpn" || p.DirectInterface == "awgd0" {
		return errors.New("выберите обычный выходной интерфейс")
	}
	if len(p.Rules) > MaxRules {
		return fmt.Errorf("разрешено не более %d правил", MaxRules)
	}
	seen := map[string]bool{}
	destinations := map[string]bool{}
	for i := range p.Rules {
		r := &p.Rules[i]
		if r.Target == "awgd0" {
			r.Target = "vpn"
		}
		if !identifier.MatchString(r.ID) || seen[r.ID] {
			return errors.New("неверный или повторяющийся идентификатор правила")
		}
		seen[r.ID] = true
		if !validTarget(r.Target) {
			return errors.New("неверный выходной интерфейс")
		}
		if len(r.Value) > 4096 || strings.IndexFunc(r.Value, unicode.IsControl) >= 0 {
			return errors.New("неверное значение правила")
		}
		switch r.Kind {
		case "ip":
			if a, err := netip.ParseAddr(r.Value); err == nil {
				if a.Zone() != "" {
					return errors.New("адреса с зоной не поддерживаются")
				}
				r.Value = netip.PrefixFrom(a, a.BitLen()).String()
			}
			a, err := netip.ParsePrefix(r.Value)
			if err != nil || a.Addr().Zone() != "" || a.Addr().Is4In6() {
				return errors.New("укажите IP или подсеть CIDR")
			}
			r.Value = a.Masked().String()
		case "domain":
			r.Value = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Value)), ".")
			if !domainName.MatchString(r.Value) || strings.Contains(r.Value, "..") || !strings.Contains(r.Value, ".") {
				return errors.New("укажите домен без протокола, пути и звёздочек")
			}
			if _, err := netip.ParseAddr(r.Value); err == nil {
				return errors.New("для числового адреса используйте правило IP")
			}
			for _, label := range strings.Split(r.Value, ".") {
				if len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
					return errors.New("неверный домен")
				}
			}
		case "application":
			if !filepath.IsAbs(r.Value) || filepath.Clean(r.Value) != r.Value || len(r.Arguments) > 64 {
				return errors.New("выберите абсолютный путь к исполняемому файлу")
			}
			for _, a := range r.Arguments {
				if len(a) > 8192 || strings.ContainsRune(a, 0) {
					return errors.New("неверные аргументы приложения")
				}
			}
		default:
			return errors.New("неизвестный тип правила")
		}
		if r.Kind != "application" && len(r.Arguments) > 0 {
			return errors.New("аргументы доступны только приложениям")
		}
		key := r.Kind + ":" + r.Value
		if r.Kind == "domain" && r.ExactDomain {
			key = r.Kind + ":" + r.dnsKey()
		}
		if r.Kind == "application" {
			arguments, _ := json.Marshal(r.Arguments)
			key += string(arguments)
		}
		if r.Enabled && destinations[key] {
			return errors.New("один адрес или приложение не должны иметь два включённых правила")
		}
		if r.Enabled {
			destinations[key] = true
		}
	}
	return nil
}
func (s *Store) Validate() error {
	if s.Profiles == nil {
		s.Profiles = map[string]Policy{}
	}
	if s.Scope != "global" && s.Scope != "profile" {
		return errors.New("неверная область правил")
	}
	if err := s.Global.Validate(); err != nil {
		return err
	}
	if len(s.Profiles) > 256 {
		return errors.New("слишком много профилей")
	}
	for id, p := range s.Profiles {
		if !identifier.MatchString(id) {
			return errors.New("неверный профиль маршрутизации")
		}
		if err := p.Validate(); err != nil {
			return err
		}
		s.Profiles[id] = p
	}
	return nil
}
