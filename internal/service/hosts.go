// SPDX-License-Identifier: MIT
package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const hostsPath = "/etc/hosts"
const maxHostsSize = 512 * 1024

func validateHosts(text string) error {
	if len(text) > maxHostsSize || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return errors.New("hosts должен быть текстом UTF-8 размером до 512 КиБ")
	}
	for i, line := range strings.Split(text, "\n") {
		before, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(before)
		if len(fields) == 0 {
			continue
		}
		if _, err := netip.ParseAddr(fields[0]); err != nil || len(fields) < 2 {
			return fmt.Errorf("строка %d: укажите IP и хотя бы одно имя", i+1)
		}
		for _, name := range fields[1:] {
			if strings.ContainsAny(name, "/:@[]\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
				return fmt.Errorf("строка %d: неверное имя узла", i+1)
			}
		}
	}
	return nil
}

func readHosts(path string) ([]byte, os.FileInfo, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("hosts должен быть обычным файлом")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxHostsSize+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxHostsSize {
		return nil, nil, errors.New("hosts превышает 512 КиБ")
	}
	return raw, info, nil
}

func hostsRevision(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

func prepareHostsFile(path string, data []byte, original os.FileInfo) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".awgdesktop-hosts-")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if original != nil {
		current, statErr := f.Stat()
		if statErr != nil {
			err = statErr
		} else {
			previous := original.Sys().(*syscall.Stat_t)
			next := current.Sys().(*syscall.Stat_t)
			if previous.Uid != next.Uid || previous.Gid != next.Gid {
				err = f.Chown(int(previous.Uid), int(previous.Gid))
			}
			if err == nil {
				err = f.Chmod(original.Mode().Perm())
			}
		}
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func replaceHosts(path, backup, expected, text string) (string, error) {
	if err := validateHosts(text); err != nil {
		return "", err
	}
	raw, info, err := readHosts(path)
	if err != nil {
		return "", err
	}
	if hostsRevision(raw) != expected {
		return "", errors.New("файл hosts изменился на диске. Откройте свежую копию и повторите правку")
	}
	newData := []byte(text)
	revision := hostsRevision(newData)
	if revision == expected {
		return revision, nil
	}
	tmp, err := prepareHostsFile(path, newData, info)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	previous, err := prepareHostsFile(backup, raw, nil)
	if err != nil {
		return "", err
	}
	defer os.Remove(previous)
	check, checkedInfo, err := readHosts(path)
	if err != nil {
		return "", err
	}
	if hostsRevision(check) != expected || !os.SameFile(info, checkedInfo) {
		return "", errors.New("файл hosts изменился на диске. Откройте свежую копию и повторите правку")
	}
	if err := os.Rename(previous, backup); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return revision, nil
}

func (s *Service) SaveSystemHosts(sender dbus.Sender, expected, text string) (string, *dbus.Error) {
	if err := validateHosts(text); err != nil {
		return "", failure(err)
	}
	if _, err := s.authorizeAction(sender, "org.amneziawg.desktop.hosts"); err != nil {
		return "", failure(err)
	}
	s.hostsMu.Lock()
	defer s.hostsMu.Unlock()
	revision, err := replaceHosts(hostsPath, filepath.Join(s.Data, "hosts.previous"), expected, text)
	if err != nil {
		return "", failure(err)
	}
	return revision, nil
}
