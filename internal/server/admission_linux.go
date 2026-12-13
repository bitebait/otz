// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func (m *Manager) enableAdmissionControl(path string, gate AdmissionGate) error {
	if gate == nil {
		return fmt.Errorf("admission control is not enabled: %w", errAdmissionControl)
	}
	if m.stopFlag.Load() {
		return ErrStopped
	}
	if m.admission() != nil {
		return fmt.Errorf("admission control is already enabled: %w", errAdmissionControl)
	}
	dir, err := admissionDir(path)
	if err != nil {
		return err
	}
	a := newAdmission(m, gate)
	a.dir = dir
	if err := a.listenControl(path); err != nil {
		return err
	}
	gate.SetCleanup(func(boot string, epoch, lease uint64) {
		a.scheduleCleanup(boot, epoch, lease)
	})
	m.fence.Store(a)
	if !m.goTracked(a.serveControl) {
		a.shutdown()
		m.fence.Store(nil)
		return ErrStopped
	}
	return nil
}

func admissionDir(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("admission control socket requires an absolute path: %w", errAdmissionControl)
	}
	base := filepath.Base(path)
	if base == "l.sock" || base == "g.sock" {
		return "", fmt.Errorf("admission control socket name is reserved: %w", errAdmissionControl)
	}
	dir := filepath.Dir(path)
	fi, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("admission control directory: %w", err)
	}
	if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		return "", fmt.Errorf("admission control directory must be mode 0700: %w", errAdmissionControl)
	}
	return dir, nil
}

func bindOwnedSocket(path string, class AdmissionClass) (*boundSocket, error) {
	if _, err := os.Lstat(path); err == nil {
		return nil, fmt.Errorf("admission socket is already present: %w", errAdmissionControl)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("admission socket: %w", err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("admission socket: %w", err)
	}
	ul, ok := ln.(*net.UnixListener)
	if !ok {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("admission socket is not a unix listener: %w", errAdmissionControl)
	}
	// Close must not remove the path. Unlink happens after the accept loop exits.
	ul.SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("admission socket mode: %w", err)
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("admission socket must be mode 0600: %w", errAdmissionControl)
	}
	ino, err := socketInode(path)
	if err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return &boundSocket{path: path, ino: ino, class: class, ln: ln}, nil
}

func socketInode(path string) (uint64, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 {
		return 0, fmt.Errorf("admission socket has no inode: %w", errAdmissionControl)
	}
	return uint64(st.Ino), nil
}

func removeOwnedSocket(path string, ino uint64) {
	if path == "" || ino == 0 {
		return
	}
	got, err := socketInode(path)
	if err != nil || got != ino {
		return
	}
	_ = os.Remove(path)
}

func allowPeerOS(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	uid, err := peerUID(uc)
	if err != nil {
		return false
	}
	self := os.Getuid()
	return self >= 0 && uid == self
}

func peerUID(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	var uid int
	var opErr error
	if err := raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err != nil {
			opErr = err
			return
		}
		uid = int(cred.Uid)
	}); err != nil {
		return -1, err
	}
	if opErr != nil {
		return -1, opErr
	}
	return uid, nil
}
