// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func caseFixTerminal(in io.Reader, out io.Writer) bool {
	input, inOK := in.(*os.File)
	output, outOK := out.(*os.File)
	if !inOK || !outOK || input == nil || output == nil {
		return false
	}
	_, inErr := unix.IoctlGetTermios(int(input.Fd()), unix.TCGETS)
	_, outErr := unix.IoctlGetTermios(int(output.Fd()), unix.TCGETS)
	return inErr == nil && outErr == nil
}

func missingLuaCasePath(err error) (string, bool) {
	// The Lua chunk reader converts open failures into diagnostic text.
	cause := errors.Unwrap(err)
	if cause == nil {
		return "", false
	}
	path, ok := strings.CutPrefix(cause.Error(), "cannot open ")
	if !ok {
		return "", false
	}
	return strings.CutSuffix(path, ": No such file or directory")
}

func findCaseFix(root, path string) (caseFix, bool) {
	root, err := filepath.Abs(root)
	if err != nil {
		return caseFix{}, false
	}
	target, err := filepath.Abs(path)
	if err != nil {
		return caseFix{}, false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return caseFix{}, false
	}
	dir, name := filepath.Dir(target), filepath.Base(target)
	parent, err := openCaseDirectory(dir)
	if err != nil {
		return caseFix{}, false
	}
	defer parent.Close()
	var directory unix.Stat_t
	if err := unix.Fstat(int(parent.Fd()), &directory); err != nil {
		return caseFix{}, false
	}
	source, observed, err := caseSource(parent, name)
	if err != nil {
		return caseFix{}, false
	}
	return caseFix{
		source: filepath.Join(filepath.Dir(path), source),
		target: filepath.Clean(path),
		rename: func() error {
			current, err := openCaseDirectory(dir)
			if err != nil {
				return fmt.Errorf("reopen datapack directory: %w", err)
			}
			defer current.Close()
			fd := int(current.Fd())
			var parentNow unix.Stat_t
			if err := unix.Fstat(fd, &parentNow); err != nil {
				return fmt.Errorf("check datapack directory: %w", err)
			}
			if directory.Dev != parentNow.Dev || directory.Ino != parentNow.Ino {
				return errors.New("datapack directory changed after preview")
			}
			candidate, latest, err := caseSource(current, name)
			if err != nil {
				return err
			}
			if candidate != source || latest.Dev != observed.Dev || latest.Ino != observed.Ino ||
				latest.Mode != observed.Mode || latest.Size != observed.Size ||
				latest.Mtim != observed.Mtim || latest.Ctim != observed.Ctim {
				return errors.New("source changed after preview")
			}
			if err := unix.Renameat2(fd, source, fd, name, unix.RENAME_NOREPLACE); err != nil {
				return fmt.Errorf("rename without overwriting: %w", err)
			}
			return nil
		},
	}, true
}

func openCaseDirectory(path string) (*os.File, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func caseSource(dir *os.File, target string) (string, unix.Stat_t, error) {
	var st unix.Stat_t
	fd := int(dir.Fd())
	if err := unix.Fstatat(fd, target, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return "", st, errors.New("destination already exists or the filesystem ignores filename case")
	} else if !errors.Is(err, unix.ENOENT) {
		return "", st, fmt.Errorf("check destination: %w", err)
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return "", st, fmt.Errorf("list datapack directory: %w", err)
	}
	var source string
	for _, name := range names {
		if strings.EqualFold(name, target) {
			if source != "" {
				return "", st, errors.New("more than one filename matches")
			}
			source = name
		}
	}
	if source == "" {
		return "", st, errors.New("matching filename is missing")
	}
	if err := unix.Fstatat(fd, source, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", st, fmt.Errorf("check source: %w", err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", st, errors.New("matching filename is not a regular file")
	}
	return source, st, nil
}
