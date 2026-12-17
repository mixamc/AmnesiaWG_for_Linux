package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"awgdesktop/internal/engine"
)

// DisableStores preserves rules and their independent profile copies. Only
// activation is cleared, so an administrator can recover without losing work.
func DisableStores(directory string) error {
	files, err := filepath.Glob(filepath.Join(directory, "routing-*.json"))
	if err != nil {
		return err
	}
	stores := map[string]Store{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var store Store
		if err = json.Unmarshal(data, &store); err != nil {
			return err
		}
		stores[file] = store
	}
	for file, store := range stores {
		if err = engine.AtomicJSON(file+".bak", store); err != nil {
			return err
		}
		store.Global.Enabled = false
		for id, policy := range store.Profiles {
			policy.Enabled = false
			store.Profiles[id] = policy
		}
		if err = engine.AtomicJSON(file, store); err != nil {
			return err
		}
	}
	return nil
}
func (m *Manager) Reset(ctx context.Context) error {
	if err := m.load(); err != nil {
		return err
	}
	output, err := m.run(ctx, "nft", []string{"-j", "list", "tables"}, "")
	if err != nil {
		return err
	}
	var tables struct {
		Items []struct {
			Table struct {
				Family string `json:"family"`
				Name   string `json:"name"`
			} `json:"table"`
		} `json:"nftables"`
	}
	if err = json.Unmarshal([]byte(output), &tables); err != nil {
		return err
	}
	for _, item := range tables.Items {
		if item.Table.Family == "inet" && item.Table.Name == TableName {
			if _, err = m.run(ctx, "nft", []string{"delete", "table", "inet", TableName}, ""); err != nil {
				return err
			}
		}
	}
	for mark, target := range m.MarkOwners {
		for _, family := range []string{"-4", "-6"} {
			_, _ = m.run(ctx, "ip", []string{family, "rule", "del", "priority", Priority, "fwmark", fmt.Sprint(mark), "lookup", fmt.Sprint(Mark(target))}, "")
		}
	}
	var errs []error
	for target := range m.Targets {
		for _, family := range []string{"-4", "-6"} {
			if _, e := m.run(ctx, "ip", []string{family, "route", "flush", "table", fmt.Sprint(Mark(target))}, ""); e != nil {
				errs = append(errs, e)
			}
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	m.Targets = map[string]bool{}
	m.PacketMarks = map[string]uint32{}
	m.MarkOwners = map[uint32]string{}
	m.Bindings = nil
	m.PolicyKey = ""
	m.Bypass = nil
	m.ForceRefresh()
	return m.save()
}
