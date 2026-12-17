// SPDX-License-Identifier: MIT
package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostsReplaceKeepsBackupPermissionsAndRejectsStaleRevision(t *testing.T) {
	dir := t.TempDir()
	path, backup := filepath.Join(dir, "hosts"), filepath.Join(dir, "hosts.previous")
	old := []byte("# local entries\n127.0.0.1 localhost\n")
	if err := os.WriteFile(path, old, 0644); err != nil {
		t.Fatal(err)
	}
	next := "# local entries\n127.0.0.1 localhost\n192.0.2.5 app.example alias\n::1 localhost\n"
	revision, err := replaceHosts(path, backup, hostsRevision(old), next)
	if err != nil || revision != hostsRevision([]byte(next)) {
		t.Fatal(revision, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != next {
		t.Fatal(string(got), err)
	}
	recovered, err := os.ReadFile(backup)
	if err != nil || string(recovered) != string(old) {
		t.Fatal(string(recovered), err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0644 {
		t.Fatal(info, err)
	}
	if _, err := replaceHosts(path, backup, hostsRevision(old), "192.0.2.3 new.example\n"); err == nil {
		t.Fatal("stale edit overwrote external content")
	}
	if _, err := replaceHosts(path, backup, revision, "bad-address new.example\n"); err == nil {
		t.Fatal("accepted invalid mapping")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := replaceHosts(link, backup, revision, next); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestHostsContentLimitsAndAliases(t *testing.T) {
	for _, invalid := range []string{"127.0.0.1\n", "127.0.0.1 https://example.org\n", "\x00",
		strings.Repeat("#", maxHostsSize+1)} {
		if err := validateHosts(invalid); err == nil {
			t.Errorf("accepted invalid hosts input of length %d", len(invalid))
		}
	}
	if err := validateHosts("# comment\r\n::1\tlocalhost ip6-localhost # comment\n"); err != nil {
		t.Fatal(err)
	}
}
