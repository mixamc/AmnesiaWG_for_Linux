// SPDX-License-Identifier: MIT
package service

import (
	"os"
	"testing"
	"time"

	"awgdesktop/internal/routing"
)

func TestDecisionsSurviveRestartAndRespectScope(t *testing.T) {
	dir := t.TempDir()
	a := &routing.AdaptiveConfig{Persist: true, Hours: 0}
	c := routing.Chain{Order: []string{"wifi0", "vpn"}, Protocol: "https", Port: 443}
	s := Service{Data: dir}
	s.openDecisions("global", a)
	d := routing.Decision{Name: "site.example", Chosen: 1, Checked: 1, Target: "wifi0", Fingerprint: c.Key()}
	if err := s.adaptive.put(d); err != nil {
		t.Fatal(err)
	}
	path := s.adaptive.path
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private cache permissions", err)
	}
	after := Service{Data: dir}
	after.openDecisions("global", a)
	if !after.adaptive.entries[d.Name].Valid(c, a, time.Now().Unix()) {
		t.Fatal("lost permanent decision")
	}
	after.openDecisions("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", a)
	if len(after.adaptive.entries) != 0 {
		t.Fatal("global leaked into profile")
	}
	after.settings.Owner = 123
	after.openDecisions("global", a)
	if len(after.adaptive.entries) != 0 {
		t.Fatal("cache crossed users")
	}
	a.Persist = false
	s.openDecisions("global", a)
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("old cache still present")
	}
}

func TestInMemoryDecisionsSurviveModeSwitch(t *testing.T) {
	s := Service{Data: t.TempDir()}
	a := &routing.AdaptiveConfig{}
	s.openDecisions("global", a)
	decision := routing.Decision{Name: "site.example", Target: "wifi0"}
	if err := s.adaptive.put(decision); err != nil {
		t.Fatal(err)
	}
	generation := s.adaptive.generation
	s.openDecisions("global", nil)
	if !s.adaptive.suspended || s.adaptive.generation == generation {
		t.Fatal("leaving adaptive mode must invalidate pending requests")
	}
	s.openDecisions("global", a)
	if s.adaptive.suspended || s.adaptive.entries[decision.Name] != decision {
		t.Fatal("returning to adaptive mode lost the in-memory decision")
	}
}
