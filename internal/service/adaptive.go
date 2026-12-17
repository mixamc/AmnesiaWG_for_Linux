// SPDX-License-Identifier: MIT
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"awgdesktop/internal/engine"
	"awgdesktop/internal/routing"
	"github.com/godbus/dbus/v5"
	"github.com/miekg/dns"
)

const maxDecisions = 4096

type decisionStore struct {
	path, scope string
	persist     bool
	suspended   bool
	entries     map[string]routing.Decision
	pending     map[string]chan struct{}
	generation  uint64
}

func (s *Service) openDecisions(scope string, a *routing.AdaptiveConfig) {
	if a == nil {
		if d := s.adaptive; d != nil && !d.suspended {
			d.suspended = true
			d.generation++
		}
		return
	}
	path := filepath.Join(s.Data, fmt.Sprintf("adaptive-%d-%s.json", s.settings.Owner, scope))
	if d := s.adaptive; d != nil && d.path == path {
		d.suspended = false
		if d.persist != a.Persist {
			d.persist = a.Persist
			var err error
			if a.Persist {
				err = d.save()
			} else {
				err = os.Remove(path)
				if os.IsNotExist(err) {
					err = nil
				}
			}
			if err != nil {
				s.note("Не удалось обновить сохранение кеша маршрутов: " + err.Error())
			}
		}
		return
	}
	d := &decisionStore{path: path, scope: scope, persist: a.Persist, entries: map[string]routing.Decision{}, pending: map[string]chan struct{}{}}
	if a.Persist {
		if raw, err := os.ReadFile(path); err == nil {
			if json.Unmarshal(raw, &d.entries) != nil || d.entries == nil || len(d.entries) > maxDecisions {
				d.entries = map[string]routing.Decision{}
			}
		}
	} else if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		s.note("Не удалось удалить сохранённый кеш маршрутов")
	}
	s.adaptive = d
	s.adaptiveEpoch++
}
func (d *decisionStore) save() error {
	if !d.persist {
		return nil
	}
	return engine.AtomicJSON(d.path, d.entries)
}
func (d *decisionStore) put(decision routing.Decision) error {
	if prev, ok := d.entries[decision.Name]; ok && prev == decision {
		return nil
	}
	if len(d.entries) >= maxDecisions {
		if _, ok := d.entries[decision.Name]; !ok {
			var oldest routing.Decision
			for _, v := range d.entries {
				if oldest.Name == "" || v.Checked < oldest.Checked {
					oldest = v
				}
			}
			delete(d.entries, oldest.Name)
		}
	}
	d.entries[decision.Name] = decision
	return d.save()
}

// Never hold the service mutex over network I/O. Coalesce simultaneous A,
// AAAA and HTTPS queries for a name, then answer each original question.
func (s *Service) adaptiveDNS(ctx context.Context, snap routing.DNSState, c routing.Chain, q *dns.Msg) (*dns.Msg, error) {
	name := strings.TrimSuffix(strings.ToLower(q.Question[0].Name), ".")
	s.mu.Lock()
	d := s.adaptive
	if d == nil || d.suspended || s.stopping || snap.Revision != s.dnsSnapshot.Revision {
		s.mu.Unlock()
		return nil, errors.New("маршрутизация изменилась")
	}
	generation := d.generation
	for d.pending[name] != nil {
		finished := d.pending[name]
		s.mu.Unlock()
		select {
		case <-finished:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		s.mu.Lock()
		if s.adaptive != d || generation != d.generation || snap.Revision != s.dnsSnapshot.Revision {
			s.mu.Unlock()
			return nil, errors.New("маршрутизация изменилась")
		}
	}
	if len(d.pending) >= 16 {
		s.mu.Unlock()
		return nil, errors.New("слишком много одновременных проверок")
	}
	d.pending[name] = make(chan struct{})
	old := d.entries[name]
	s.mu.Unlock()

	decision, response, err := (routing.Prober{}).Select(ctx, snap, c, q, old)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { close(d.pending[name]); delete(d.pending, name) }()
	if s.stopping || d != s.adaptive || generation != d.generation || snap.Revision != s.dnsSnapshot.Revision {
		return nil, errors.New("маршрутизация изменилась")
	}
	if err != nil {
		return nil, err
	}
	if decision.Target == "" {
		return response, nil
	}
	if err = s.Routing.Learn(ctx, decision, routing.DNSAddresses(response)); err != nil {
		return nil, err
	}
	if err = d.put(decision); err != nil {
		s.lastError = "Не удалось записать кеш автомаршрутов: " + err.Error()
	}
	return response, nil
}

func (s *Service) GetAdaptiveCache(sender dbus.Sender) (string, *dbus.Error) {
	uid, err := s.uid(sender)
	if err != nil {
		return "", failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.adaptive
	if uid != s.settings.Owner || d == nil || s.dnsSnapshot.Adaptive == nil {
		return "{}", nil
	}
	entries := []routing.Decision{}
	for _, v := range d.entries {
		chain, ok := s.dnsSnapshot.ChainFor(v.Name, dns.TypeA)
		if ok && v.Valid(chain, s.dnsSnapshot.Adaptive, time.Now().Unix()) {
			entries = append(entries, v)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Checked > entries[j].Checked })
	data, err := json.Marshal(map[string]any{"scope": d.scope, "entries": entries, "hours": s.dnsSnapshot.Adaptive.Hours})
	if err != nil {
		return "", failure(err)
	}
	return string(data), nil
}
func (s *Service) ClearAdaptiveCache(sender dbus.Sender, scope, name string) *dbus.Error {
	uid, err := s.authorize(sender, false)
	if err != nil {
		return failure(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.adaptive
	if d == nil || d.suspended || d.scope != scope || uid != s.settings.Owner {
		return failure(errors.New("набор маршрутов изменился"))
	}
	if err = s.Routing.Forget(context.Background(), name); err != nil {
		return failure(err)
	}
	d.generation++
	if name == "" {
		d.entries = map[string]routing.Decision{}
	} else {
		delete(d.entries, name)
	}
	if err = d.save(); err != nil {
		return failure(err)
	}
	return nil
}
