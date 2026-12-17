// SPDX-License-Identifier: MIT
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"time"

	"awgdesktop/internal/config"
	"awgdesktop/internal/engine"
	"awgdesktop/internal/routing"
	"github.com/godbus/dbus/v5"
)

func (s *Service) routingPath(uid uint32) string {
	return filepath.Join(s.Data, "routing-"+strconv.FormatUint(uint64(uid), 10)+".json")
}
func (s *Service) routingStore(uid uint32) (routing.Store, error) {
	store := routing.DefaultStore()
	data, err := os.ReadFile(s.routingPath(uid))
	if os.IsNotExist(err) {
		return store, nil
	}
	if err != nil {
		return store, err
	}
	if err = json.Unmarshal(data, &store); err != nil {
		return store, err
	}
	if store.Profiles == nil {
		store.Profiles = map[string]routing.Policy{}
	}
	return store, store.Validate()
}
func (s *Service) ensureRouter() {
	if s.Routing == nil {
		s.Routing = &routing.Manager{Runner: s.Engine.Runner, Runtime: s.Engine.Runtime}
	}
}
func (s *Service) routingProfile() string {
	if s.active != nil {
		return s.active.ID
	}
	id := s.settings.RoutingProfile
	if id != "" {
		if _, err := s.read(id, s.settings.Owner); err == nil {
			return id
		}
	}
	return ""
}
func (s *Service) syncRouting(ctx context.Context, resolve bool) error {
	if s.Routing == nil {
		return nil
	}
	store, err := s.routingStore(s.settings.Owner)
	if err != nil {
		return err
	}
	var dns []netip.Addr
	profile := s.routingProfile()
	connected := s.active != nil
	if connected {
		profile = s.active.ID
		c, e := config.Parse(s.active.Config)
		if e != nil {
			return e
		}
		dns = c.DNS
	}
	p := store.Policy(profile).WithDomainGroups(s.settings.KillSwitch).WithAdaptivePins(s.settings.KillSwitch)
	scope := "global"
	if store.Scope == "profile" {
		scope = profile
	}
	s.Routing.AdaptiveScope = fmt.Sprintf("%d:%s", s.settings.Owner, scope)
	s.Routing.Protected = s.settings.KillSwitch
	state, err := s.configureDNS(p, connected, dns)
	if err != nil {
		return err
	}
	s.Routing.ResetDNS(profile, state.Domains)
	if err = s.Routing.Apply(ctx, p, connected, profile, dns); err != nil {
		return err
	}
	previousBypass := s.Engine.RouteBypass
	s.Engine.RouteBypass = nil
	for _, r := range s.Routing.Bypass {
		s.Engine.RouteBypass = append(s.Engine.RouteBypass, engine.RouteBypass{Mark: r.Mark, Interface: r.Interface})
	}
	if s.settings.KillSwitch && !reflect.DeepEqual(previousBypass, s.Engine.RouteBypass) {
		if err = s.Engine.ApplyFirewall(ctx, true, s.settings.Remotes); err != nil {
			return err
		}
	}
	s.openDecisions(scope, state.Adaptive)
	s.publishDNS(ctx, state, profile, p, resolve)
	if connected && resolve && len(state.Domains) > 0 {
		_ = s.Routing.Resolve(ctx, p, false)
		return s.Routing.Apply(ctx, p, connected, profile, dns)
	}
	return nil
}
func (s *Service) GetRouting(sender dbus.Sender) (string, *dbus.Error) {
	uid, err := s.uid(sender)
	if err != nil {
		return "", failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	store, err := s.routingStore(uid)
	if err != nil {
		return "", failure(err)
	}
	store.SeparateModes()
	interfaces, err := routing.Interfaces()
	if err != nil {
		return "", failure(err)
	}
	active := ""
	if s.active != nil && s.active.UID == uid {
		active = s.active.ID
	}
	data, err := json.Marshal(struct {
		AdaptiveSupported bool                `json:"adaptive_supported"`
		AdaptiveDNS       bool                `json:"adaptive_dns_supported"`
		AdaptivePins      bool                `json:"adaptive_pins_supported"`
		DomainGroups      bool                `json:"domain_groups_supported"`
		NetworkGroups     bool                `json:"network_groups_supported"`
		ModeProfiles      bool                `json:"mode_profiles_supported"`
		HostsEditor       bool                `json:"hosts_editor_supported"`
		ResetMode         bool                `json:"reset_mode_supported"`
		Store             routing.Store       `json:"store"`
		Interfaces        []routing.Interface `json:"interfaces"`
		Profiles          []ProfileInfo       `json:"profiles"`
		Active            string              `json:"active_id"`
	}{true, true, true, true, true, true, true, true, store, interfaceChoices(interfaces, s.interfaceHistory, store), s.profiles(uid), active})
	if err != nil {
		return "", failure(err)
	}
	return string(data), nil
}
func (s *Service) SaveRouting(sender dbus.Sender, document string) *dbus.Error {
	if len(document) > 512*1024 {
		return failure(errors.New("слишком большой список правил"))
	}
	var next routing.Store
	if err := json.Unmarshal([]byte(document), &next); err != nil {
		return failure(errors.New("неверный документ маршрутизации"))
	}
	if err := next.Validate(); err != nil {
		return failure(err)
	}
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.owns(uid); err != nil {
		return failure(err)
	}
	old, err := s.routingStore(uid)
	if err != nil {
		return failure(err)
	}
	profiles := s.profiles(uid)
	owned := map[string]bool{}
	for _, profile := range profiles {
		owned[profile.ID] = true
	}
	for id := range next.Profiles {
		if !owned[id] {
			return failure(errors.New("правила относятся к недоступному профилю"))
		}
	}
	if old.Scope == "global" && next.Scope == "profile" {
		for id := range owned {
			if _, ok := next.Profiles[id]; !ok {
				copy := next.Clone()
				next.Profiles[id] = copy.Global
			}
		}
	}
	return s.writeRoutingStore(uid, old, next, true)
}

func (s *Service) ResetRoutingMode(sender dbus.Sender, scope, mode string) *dbus.Error {
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.owns(uid); err != nil {
		return failure(err)
	}
	old, err := s.routingStore(uid)
	if err != nil {
		return failure(err)
	}
	next := old.Clone()
	var selected routing.Policy
	if scope == "global" {
		selected = next.Global
	} else {
		if _, err = s.read(scope, uid); err != nil {
			return failure(err)
		}
		var ok bool
		selected, ok = next.Profiles[scope]
		if !ok {
			return failure(errors.New("у этого профиля нет отдельных настроек маршрутизации"))
		}
	}
	if err = selected.ResetMode(mode); err != nil {
		return failure(err)
	}
	if scope == "global" {
		next.Global = selected
	} else {
		next.Profiles[scope] = selected
	}
	if err = next.Validate(); err != nil {
		return failure(err)
	}
	return s.writeRoutingStore(uid, old, next, selected.Mode == mode)
}

// Caller holds the service mutex.
func (s *Service) writeRoutingStore(uid uint32, old, next routing.Store, apply bool) *dbus.Error {
	var err error
	if err = engine.AtomicJSON(s.routingPath(uid)+".bak", old); err != nil {
		return failure(err)
	}
	if err = engine.AtomicJSON(s.routingPath(uid), next); err != nil {
		return failure(err)
	}
	if !apply {
		return nil
	}
	s.ensureRouter()
	activeProfile := s.routingProfile()
	previousOwner := s.settings.Owner
	previousProfile := s.settings.RoutingProfile
	s.settings.Owner = uid
	if previousOwner != uid {
		s.settings.RoutingProfile = ""
	}
	if previousOwner != uid {
		if err = s.persist(); err != nil {
			s.settings.Owner = previousOwner
			s.settings.RoutingProfile = previousProfile
			return failure(errors.Join(err, engine.AtomicJSON(s.routingPath(uid), old)))
		}
	}
	bindings := append([]routing.Binding(nil), s.Routing.Bindings...)
	kept := s.Routing.Bindings[:0]
	for _, binding := range s.Routing.Bindings {
		context := binding.Profile
		if context == "global" && next.Scope == "profile" {
			context = activeProfile
		}
		policy := next.Policy(context)
		approved := false
		for _, rule := range policy.Rules {
			if rule.ID == binding.Rule && rule.Enabled && rule.Kind == "application" && rule.Target == binding.Target {
				approved = true
			}
		}
		if binding.UID != uid || (policy.Enabled && approved) {
			kept = append(kept, binding)
		}
	}
	s.Routing.Bindings = kept
	s.Routing.ForceRefresh()
	if err = s.syncRouting(context.Background(), true); err != nil {
		s.settings.Owner = previousOwner
		s.settings.RoutingProfile = previousProfile
		s.Routing.Bindings = bindings
		persistErr := engine.AtomicJSON(s.routingPath(uid), old)
		if previousOwner != uid {
			persistErr = errors.Join(persistErr, s.persist())
		}
		s.Routing.ForceRefresh()
		rollbackErr := s.syncRouting(context.Background(), false)
		return failure(errors.Join(err, persistErr, rollbackErr))
	}
	s.note("Routing settings updated")
	return nil
}

type ApplicationRule struct {
	VPNDNS  []netip.Addr `json:"vpn_dns,omitempty"`
	Rule    routing.Rule `json:"rule"`
	Profile string       `json:"profile"`
	Enabled bool         `json:"enabled"`
}

func (s *Service) applicationRule(uid uint32, profile, id string) (ApplicationRule, error) {
	var result ApplicationRule
	if !validID.MatchString(id) || (profile != "global" && !validID.MatchString(profile)) {
		return result, errors.New("неверный ярлык маршрутизации")
	}
	store, err := s.routingStore(uid)
	if err != nil {
		return result, err
	}
	selected := profile
	if store.Scope == "global" {
		selected = "global"
	} else if profile == "global" {
		if s.active == nil || s.active.UID != uid {
			return result, errors.New("подключите профиль для выбора его индивидуальных правил")
		}
		selected = s.active.ID
	}
	if selected != "global" {
		if _, err = s.read(selected, uid); err != nil {
			return result, err
		}
	}
	p := store.Policy(selected)
	for _, r := range p.Rules {
		if r.ID == id && r.Kind == "application" {
			return ApplicationRule{Rule: r, Profile: selected, Enabled: p.Enabled && r.Enabled}, nil
		}
	}
	return result, errors.New("правило приложения не найдено в текущей области маршрутизации")
}
func (s *Service) GetApplicationRule(sender dbus.Sender, profile, id string) (string, *dbus.Error) {
	uid, err := s.uid(sender)
	if err != nil {
		return "", failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rule, err := s.applicationRule(uid, profile, id)
	if err != nil {
		return "", failure(err)
	}
	// A systemd-resolved stub would originate queries outside the app's
	// cgroup. Supply VPN DNS privately when a direct domain could override it.
	if rule.Enabled && rule.Rule.Target == "vpn" && s.active != nil && s.active.UID == uid && len(s.dnsSnapshot.Direct) > 0 {
		rule.VPNDNS = s.dnsSnapshot.Servers
	}
	data, err := json.Marshal(rule)
	if err != nil {
		return "", failure(err)
	}
	return string(data), nil
}
func (s *Service) PrepareApplication(sender dbus.Sender, profile, id string) *dbus.Error {
	// Only previously approved rules can be applied. Identity and cgroup come
	// from the real D-Bus sender, never from untrusted UID/PID arguments.
	uid, err := s.uid(sender)
	if err != nil {
		return failure(err)
	}
	var pid uint32
	if err = s.Conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, string(sender)).Store(&pid); err != nil {
		return failure(err)
	}
	group, err := routing.GroupPath(pid)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.owns(uid); err != nil {
		return failure(err)
	}
	app, err := s.applicationRule(uid, profile, id)
	if err != nil {
		return failure(err)
	}
	if !app.Enabled {
		return failure(errors.New("маршрутизация или правило приложения выключены"))
	}
	if app.Rule.Target == "vpn" && (s.active == nil || s.active.UID != uid || (app.Profile != "global" && s.active.ID != app.Profile)) {
		return failure(errors.New("сначала подключите нужный VPN-профиль"))
	}
	s.ensureRouter()
	before := append([]routing.Binding(nil), s.Routing.Bindings...)
	if len(before) >= 256 {
		return failure(errors.New("слишком много управляемых запусков"))
	}
	s.Routing.Bindings = append(s.Routing.Bindings, routing.Binding{UID: uid, Group: group, Profile: app.Profile, Rule: id, Target: app.Rule.Target})
	s.Routing.ForceRefresh()
	if err = s.syncRouting(context.Background(), false); err != nil {
		s.Routing.Bindings = before
		s.Routing.ForceRefresh()
		rollback := s.syncRouting(context.Background(), false)
		return failure(fmt.Errorf("управляемый запуск не подготовлен (нужны cgroup v2 и nft_socket): %w", errors.Join(err, rollback)))
	}
	return nil
}
func (s *Service) refreshRouting(ctx context.Context) {
	if s.Routing == nil {
		return
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.syncRouting(deadline, true); err != nil {
		s.lastError = "Маршрутизация: " + err.Error()
	}
}
