// SPDX-License-Identifier: MIT
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"awgdesktop/internal/config"
	"awgdesktop/internal/engine"
	"awgdesktop/internal/routing"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

const BusName = "org.amneziawg.Desktop1"
const ObjectPath = dbus.ObjectPath("/org/amneziawg/Desktop1")
const Interface = BusName

type Profile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	UID    uint32 `json:"uid"`
	Config string `json:"config"`
}
type Settings struct {
	RoutingProfile string            `json:"routing_profile,omitempty"`
	KillSwitch     bool              `json:"kill_switch"`
	Owner          uint32            `json:"owner"`
	Autoconnect    string            `json:"autoconnect"`
	Cache          map[string]string `json:"endpoint_cache"`
	Remotes        []engine.Remote   `json:"remotes"`
}
type ProfileInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Snapshot struct {
	RoutingAvailable bool                `json:"routing_available"`
	Version          string              `json:"version"`
	Status           string              `json:"status"`
	ActiveID         string              `json:"active_id"`
	ActiveName       string              `json:"active_name"`
	KillSwitch       bool                `json:"kill_switch"`
	Protected        bool                `json:"protected"`
	Autoconnect      string              `json:"autoconnect"`
	BusyOther        bool                `json:"busy_other"`
	Profiles         []ProfileInfo       `json:"profiles"`
	Peers            []engine.PeerStatus `json:"peers"`
	Logs             []string            `json:"logs"`
	Error            string              `json:"error"`
}
type Service struct {
	hostsMu          sync.Mutex
	interfaceHistory []string
	adaptive         *decisionStore
	adaptiveEpoch    uint64
	stopping         bool
	DNS              *routing.DNSProxy
	dnsSnapshot      routing.DNSState
	Routing          *routing.Manager
	mu               sync.Mutex
	Conn             *dbus.Conn
	Engine           *engine.Engine
	Data             string
	settings         Settings
	active           *Profile
	desired          *Profile
	lastAttempt      time.Time
	logs             []string
	lastError        string
}

var validID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *Service) note(message string) {
	s.logs = append(s.logs, time.Now().Format(time.RFC3339)+"  "+message)
	if len(s.logs) > 150 {
		s.logs = s.logs[len(s.logs)-150:]
	}
}
func (s *Service) persist() error {
	return engine.AtomicJSON(filepath.Join(s.Data, "settings.json"), s.settings)
}
func (s *Service) Initialize(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Join(s.Data, "profiles"), 0700); err != nil {
		return err
	}
	s.settings.Cache = map[string]string{}
	b, err := os.ReadFile(filepath.Join(s.Data, "settings.json"))
	if err == nil {
		if err = json.Unmarshal(b, &s.settings); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if s.settings.Cache == nil {
		s.settings.Cache = map[string]string{}
	}
	// Restore protection before recovering stale network resources.
	if s.settings.KillSwitch {
		if err = s.Engine.ApplyFirewall(ctx, true, s.settings.Remotes); err != nil {
			return fmt.Errorf("restore kill switch: %w", err)
		}
	} else {
		if err = s.Engine.ApplyFirewall(ctx, false, nil); err != nil {
			return fmt.Errorf("reconcile disabled kill switch: %w", err)
		}
	}
	if err = s.Engine.Recover(ctx); err != nil {
		return fmt.Errorf("recover previous network state: %w", err)
	}
	s.note("Service started; no private keys are logged")
	s.rememberInterfaces()
	if s.Routing != nil {
		if err = s.syncRouting(ctx, false); err != nil {
			return fmt.Errorf("restore routing: %w", err)
		}
	}
	if s.settings.Autoconnect != "" {
		p, err := s.read(s.settings.Autoconnect, s.settings.Owner)
		if err != nil {
			s.lastError = err.Error()
		} else {
			s.desired = p
		}
	}
	return nil
}
func (s *Service) Export() error {
	if err := s.Conn.Export(s, ObjectPath, Interface); err != nil {
		return err
	}
	node := &introspect.Node{Name: string(ObjectPath), Interfaces: []introspect.Interface{introspect.IntrospectData, {Name: Interface, Methods: introspect.Methods(s)}}}
	if err := s.Conn.Export(introspect.NewIntrospectable(node), ObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}
	reply, err := s.Conn.RequestName(BusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return errors.New("another awgdesktop service is already running")
	}
	return nil
}
func (s *Service) uid(sender dbus.Sender) (uint32, error) {
	var uid uint32
	err := s.Conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixUser", 0, string(sender)).Store(&uid)
	return uid, err
}
func (s *Service) authorize(sender dbus.Sender, secret bool) (uint32, error) {
	action := "org.amneziawg.desktop.manage"
	if secret {
		action = "org.amneziawg.desktop.secrets"
	}
	return s.authorizeAction(sender, action)
}

func (s *Service) authorizeAction(sender dbus.Sender, action string) (uint32, error) {
	uid, err := s.uid(sender)
	if err != nil {
		return 0, err
	}
	// system-bus-name binds authorization to the actual unique D-Bus connection,
	// avoiding untrusted UID/PID arguments and PID reuse races.
	subject := struct {
		Kind    string
		Details map[string]dbus.Variant
	}{"system-bus-name", map[string]dbus.Variant{"name": dbus.MakeVariant(string(sender))}}
	var result struct {
		Authorized bool
		Challenge  bool
		Details    map[string]string
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	err = s.Conn.Object("org.freedesktop.PolicyKit1", "/org/freedesktop/PolicyKit1/Authority").CallWithContext(ctx, "org.freedesktop.PolicyKit1.Authority.CheckAuthorization", 0, subject, action, map[string]string{}, uint32(1), "").Store(&result)
	if err != nil {
		return 0, fmt.Errorf("system authorization failed: %w", err)
	}
	if !result.Authorized {
		if result.Details["polkit.dismissed"] == "true" {
			return 0, errors.New("системный запрос пароля отменён; операция не выполнена")
		}
		return 0, errors.New("polkit не подтвердил права администратора: проверьте пароль в системном диалоге и настройки агента авторизации; операция не выполнена")
	}
	return uid, nil
}
func failure(err error) *dbus.Error { return dbus.NewError(Interface+".Error", []any{err.Error()}) }
func (s *Service) owns(uid uint32) error {
	if (s.active != nil || s.settings.KillSwitch || s.settings.Autoconnect != "") && s.settings.Owner != uid {
		return errors.New("another user owns the active VPN/protection session")
	}
	return nil
}
func (s *Service) read(id string, uid uint32) (*Profile, error) {
	if !validID.MatchString(id) {
		return nil, errors.New("invalid profile ID")
	}
	b, err := os.ReadFile(filepath.Join(s.Data, "profiles", id+".json"))
	if err != nil {
		return nil, errors.New("profile not found")
	}
	var p Profile
	if err = json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if p.UID != uid || p.ID != id {
		return nil, errors.New("profile not found")
	}
	return &p, nil
}
func (s *Service) profiles(uid uint32) []ProfileInfo {
	result := []ProfileInfo{}
	files, _ := os.ReadDir(filepath.Join(s.Data, "profiles"))
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		p, err := s.read(strings.TrimSuffix(f.Name(), ".json"), uid)
		if err == nil {
			result = append(result, ProfileInfo{p.ID, p.Name})
		}
	}
	sort.Slice(result, func(i, j int) bool { return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name) })
	return result
}

func (s *Service) GetState(sender dbus.Sender) (string, *dbus.Error) {
	uid, err := s.uid(sender)
	if err != nil {
		return "", failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	protected, fwErr := s.Engine.FirewallEnabled(ctx)
	state := Snapshot{RoutingAvailable: true, Version: "1.0.0", Status: "disconnected", KillSwitch: s.settings.KillSwitch, Protected: protected, Profiles: s.profiles(uid), Peers: []engine.PeerStatus{}, Logs: []string{}, Error: s.lastError}
	if fwErr != nil {
		state.Error = "Cannot verify firewall: " + fwErr.Error()
	}
	state.BusyOther = s.owns(uid) != nil
	if !state.BusyOther {
		state.Logs = s.logs
		state.Autoconnect = s.settings.Autoconnect
		if s.active != nil {
			state.ActiveID = s.active.ID
			state.ActiveName = s.active.Name
			state.Status = "connected"
			if peers, err := s.Engine.Status(ctx); err == nil {
				state.Peers = peers
			} else {
				state.Status = "error"
				state.Error = "VPN engine stopped; recovering network"
			}
		}
	} else {
		state.Status = "other-user"
		state.Error = "Another user owns the VPN session"
	}
	b, err := json.Marshal(state)
	if err != nil {
		return "", failure(err)
	}
	return string(b), nil
}
func (s *Service) GenerateKey(sender dbus.Sender) (string, *dbus.Error) {
	if _, err := s.authorize(sender, true); err != nil {
		return "", failure(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	private, err := s.Engine.Runner.Run(ctx, "awg", []string{"genkey"}, "")
	if err != nil {
		return "", failure(err)
	}
	public, err := s.Engine.Runner.Run(ctx, "awg", []string{"pubkey"}, private)
	if err != nil {
		return "", failure(err)
	}
	b, _ := json.Marshal(map[string]string{"private_key": strings.TrimSpace(private), "public_key": strings.TrimSpace(public)})
	return string(b), nil
}
func (s *Service) SaveProfile(sender dbus.Sender, id, name, text string) (string, *dbus.Error) {
	if _, err := config.Parse(text); err != nil {
		return "", failure(err)
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", failure(errors.New("profile name must contain 1–80 printable characters"))
	}
	uid, err := s.authorize(sender, false)
	if err != nil {
		return "", failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil && s.active.ID == id {
		return "", failure(errors.New("disconnect before editing the active profile"))
	}
	if id == "" {
		if len(s.profiles(uid)) >= 256 {
			return "", failure(errors.New("profile limit reached"))
		}
		b := make([]byte, 16)
		if _, err = rand.Read(b); err != nil {
			return "", failure(err)
		}
		id = hex.EncodeToString(b)
	} else {
		if _, err = s.read(id, uid); err != nil {
			return "", failure(err)
		}
	}
	if err = engine.AtomicJSON(filepath.Join(s.Data, "profiles", id+".json"), Profile{id, name, uid, text}); err != nil {
		return "", failure(err)
	}
	s.note("Profile saved")
	return id, nil
}
func (s *Service) ReadProfile(sender dbus.Sender, id string) (string, *dbus.Error) {
	uid, err := s.authorize(sender, true)
	if err != nil {
		return "", failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.read(id, uid)
	if err != nil {
		return "", failure(err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		return "", failure(err)
	}
	return string(b), nil
}
func (s *Service) DeleteProfile(sender dbus.Sender, id string) *dbus.Error {
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err = s.read(id, uid); err != nil {
		return failure(err)
	}
	if s.active != nil && s.active.ID == id {
		return failure(errors.New("disconnect before deleting the active profile"))
	}
	if s.settings.Autoconnect == id || s.settings.RoutingProfile == id {
		old := s.settings
		if s.settings.Autoconnect == id {
			s.settings.Autoconnect = ""
		}
		if s.settings.RoutingProfile == id {
			s.settings.RoutingProfile = ""
		}
		if err = s.persist(); err != nil {
			s.settings = old
			return failure(err)
		}
	}
	if s.desired != nil && s.desired.ID == id {
		s.desired = nil
	}
	if err = os.Remove(filepath.Join(s.Data, "profiles", id+".json")); err != nil {
		return failure(err)
	}
	if store, e := s.routingStore(uid); e == nil {
		delete(store.Profiles, id)
		if e = engine.AtomicJSON(s.routingPath(uid), store); e != nil {
			return failure(e)
		}
	}
	s.note("Profile deleted")
	return nil
}
func (s *Service) connect(ctx context.Context, p *Profile) error {
	s.lastAttempt = time.Now()
	c, err := config.Parse(p.Config)
	if err != nil {
		return err
	}
	remotes, cache, err := engine.Resolve(ctx, c, s.settings.Cache, s.settings.KillSwitch)
	if err != nil {
		return err
	}
	old := s.settings
	s.settings.Owner = p.UID
	s.settings.RoutingProfile = p.ID
	s.settings.Remotes = remotes
	newCache := map[string]string{}
	for k, v := range s.settings.Cache {
		newCache[k] = v
	}
	for k, v := range cache {
		newCache[k] = v
	}
	s.settings.Cache = newCache
	if err = s.persist(); err != nil {
		s.settings = old
		return err
	}
	if s.settings.KillSwitch {
		if err = s.Engine.ApplyFirewall(ctx, true, remotes); err != nil {
			return err
		}
	}
	s.note("Starting tunnel")
	if err = s.Engine.Up(ctx, c, remotes); err != nil {
		s.note("Connection failed; kill switch preference was preserved")
		s.lastError = err.Error()
		return err
	}
	s.active = p
	if err = s.syncRouting(ctx, true); err != nil {
		s.active = nil
		return errors.Join(err, s.Engine.Down(context.Background()))
	}
	s.lastError = ""
	s.note("Tunnel started; waiting for peer handshake")
	return nil
}
func (s *Service) Connect(sender dbus.Sender, id string) *dbus.Error {
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.owns(uid); err != nil {
		return failure(err)
	}
	if s.active != nil {
		return failure(errors.New("disconnect the current tunnel first"))
	}
	p, err := s.read(id, uid)
	if err != nil {
		return failure(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err = s.connect(ctx, p); err != nil {
		return failure(err)
	}
	s.desired = p
	return nil
}
func (s *Service) Disconnect(sender dbus.Sender) *dbus.Error {
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.owns(uid); err != nil {
		return failure(err)
	}
	s.desired = nil
	if err = s.Engine.Down(context.Background()); err != nil {
		s.lastError = err.Error()
		return failure(err)
	}
	s.active = nil
	if err = s.syncRouting(context.Background(), false); err != nil {
		return failure(err)
	}
	s.lastError = ""
	s.note("Tunnel disconnected; kill switch remains in its selected state")
	return nil
}
func (s *Service) SetKillSwitch(sender dbus.Sender, enabled bool) *dbus.Error {
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.owns(uid); err != nil {
		return failure(err)
	}
	old := s.settings
	s.settings.KillSwitch = enabled
	s.settings.Owner = uid
	// Persist intent first. If nft fails the old intent is restored and the UI
	// reports an error instead of presenting unverified protection as enabled.
	if err = s.persist(); err != nil {
		s.settings = old
		return failure(err)
	}
	if s.dnsSnapshot.Adaptive != nil {
		err = s.syncRouting(context.Background(), false)
	}
	if err == nil {
		err = s.Engine.ApplyFirewall(context.Background(), enabled, s.settings.Remotes)
	}
	if err != nil {
		s.settings = old
		restoreErr := s.persist()
		if s.Routing != nil {
			restoreErr = errors.Join(restoreErr, s.syncRouting(context.Background(), false), s.Engine.ApplyFirewall(context.Background(), old.KillSwitch, old.Remotes))
		}
		s.lastError = errors.Join(err, restoreErr).Error()
		return failure(errors.New(s.lastError))
	}
	s.lastError = ""
	if enabled {
		s.note("Kill switch enabled (IPv4 + IPv6)")
	} else {
		s.note("Kill switch disabled; ordinary network access is allowed")
	}
	return nil
}
func (s *Service) SetAutoconnect(sender dbus.Sender, id string) *dbus.Error {
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.owns(uid); err != nil {
		return failure(err)
	}
	if id != "" {
		if _, err = s.read(id, uid); err != nil {
			return failure(err)
		}
	}
	old := s.settings
	s.settings.Autoconnect = id
	s.settings.Owner = uid
	if err = s.persist(); err != nil {
		s.settings = old
		return failure(err)
	}
	s.note("Autoconnect preference updated")
	return nil
}
func (s *Service) Monitor(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			s.rememberInterfaces()
			if s.settings.KillSwitch {
				enabled, err := s.Engine.FirewallEnabled(ctx)
				if err != nil {
					s.lastError = "Cannot verify kill switch: " + err.Error()
				} else if !enabled {
					if err = s.Engine.ApplyFirewall(ctx, true, s.settings.Remotes); err != nil {
						s.lastError = "Kill switch restoration failed: " + err.Error()
					} else {
						s.note("Kill switch restored after external firewall change")
					}
				}
			}
			if s.active != nil {
				if _, err := s.Engine.Status(ctx); err != nil {
					s.note("Engine stopped unexpectedly; restoring network")
					if err = s.Engine.Down(ctx); err != nil {
						s.lastError = err.Error()
					} else {
						s.active = nil
						s.lastError = "Engine stopped; reconnecting"
					}
				}
			}
			if s.active == nil && s.desired != nil && time.Since(s.lastAttempt) > 10*time.Second {
				// Reload the saved profile so edits made while disconnected take effect.
				if p, err := s.read(s.desired.ID, s.desired.UID); err == nil {
					attempt, cancel := context.WithTimeout(ctx, 60*time.Second)
					err = s.connect(attempt, p)
					cancel()
					if err != nil {
						s.lastError = err.Error()
					}
				} else {
					s.desired = nil
					s.lastError = err.Error()
				}
			}
			s.refreshRouting(ctx)
			s.mu.Unlock()
		}
	}
}
func (s *Service) Shutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note("Service stopping")
	s.stopping = true
	s.active = nil
	routingErr := s.syncRouting(context.Background(), false)
	return errors.Join(routingErr, s.Engine.Down(context.Background()))
}
