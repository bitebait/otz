// SPDX-License-Identifier: GPL-3.0-or-later

package textlog

import (
	"bytes"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixedNow() time.Time { return time.Date(2026, time.March, 5, 9, 4, 7, 0, time.Local) }

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFormats(t *testing.T) {
	midnight := time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	endOfDay := time.Date(2026, 1, 1, 23, 59, 59, 0, time.Local)
	for _, tc := range []struct {
		name   string
		format func(time.Time) string
		at     time.Time
		want   string
	}{
		{"FormatDate single digits", FormatDate, fixedNow(), "05/03/2026 09:04:07"},
		{"FormatDate midnight", FormatDate, midnight, "01/01/2027 00:00:00"},
		{"FormatDate end of day", FormatDate, endOfDay, "01/01/2026 23:59:59"},
		{"FormatLegacyDate single digits", FormatLegacyDate, fixedNow(), "5/3/2026 9:4:7"},
		{"FormatLegacyDate midnight", FormatLegacyDate, midnight, "1/1/2027 0:0:0"},
		{"FormatLegacyDate end of day", FormatLegacyDate, endOfDay, "1/1/2026 23:59:59"},
		{"CurrentTimeString single digits", CurrentTimeString, fixedNow(), "09:04:07"},
		{"CurrentTimeString midnight", CurrentTimeString, midnight, "00:00:00"},
		{"CurrentTimeString end of day", CurrentTimeString, endOfDay, "23:59:59"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.format(tc.at); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLogAndFiles(t *testing.T) {
	dir := t.TempDir() + "/logs/"
	l := New(Options{LogsDir: dir, OutputLog: "output.log", Console: &bytes.Buffer{}, Now: fixedNow})
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	l.Log("ServicePort::open", LogTypeError, "bind failed", "NETWORK")
	l.Log("f", LogTypeNotice, "no channel", "")
	l.Log("g", LogTypeEvent, "e", "C")
	l.Log("h", LogTypeWarning, "w", "C")
	want := "[05/03/2026 09:04:07] (Error - ServicePort::open) NETWORK: bind failed\n" +
		"[05/03/2026 09:04:07] (Notice - f) no channel\n" +
		"[05/03/2026 09:04:07] (Event - g) C: e\n" +
		"[05/03/2026 09:04:07] (Warning - h) C: w\n"
	if got := read(t, dir+"admin.log"); got != want {
		t.Fatalf("admin.log:\n%q\nwant\n%q", got, want)
	}

	l.IFile(LogFileAssertions, "raw", false)
	l.IFile(LogFileAssertions, "line", true)
	if got := read(t, dir+"client_assertions.log"); got != "rawline\n" {
		t.Fatalf("client_assertions.log = %q", got)
	}

	l.EFile("extra.log", "hi", true)
	if got := read(t, dir+"extra.log"); got != "[05/03/2026 09:04:07] hi\n" {
		t.Fatalf("eFile = %q", got)
	}
}

func TestLogger_OpenCreatesLogDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	l := New(Options{LogsDir: dir + string(os.PathSeparator)})
	t.Cleanup(l.Close)
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bots", "talkactions"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", path)
		}
	}
}

func TestLogger_EFileCreatesParentDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	l := New(Options{LogsDir: dir, Now: fixedNow})
	file := filepath.Join("talkactions", "staff", "Test Player.log")
	l.EFile(file, "/save", true)
	l.EFile(file, "/status", false)
	want := "[05/03/2026 09:04:07] /save\n[05/03/2026 09:04:07] /status"
	if got := read(t, filepath.Join(dir, file)); got != want {
		t.Fatalf("log content = %q, want %q", got, want)
	}
}

func TestLogger_EFileRejectsPathsOutsideLogsDir(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "logs")
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	l := New(Options{LogsDir: dir + string(os.PathSeparator), Now: fixedNow})
	for _, tc := range []struct {
		name string
		file string
	}{
		{"parent directory", filepath.Join("..", "outside", "test.log")},
		{"absolute path", filepath.Join(outside, "test.log")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l.EFile(tc.file, "entry", true)
			if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("directory outside logs: stat = %v, want not exist", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("log directory contains unexpected entries: %v", entries)
			}
		})
	}
}

func TestLogger_EFileRejectsSymlinksOutsideLogsDir(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target string
		file   string
	}{
		{"parent", "", filepath.Join("link", "nested", "test.log")},
		{"file", "test.log", "link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, outside := t.TempDir(), t.TempDir()
			if err := os.Symlink(filepath.Join(outside, tc.target), filepath.Join(dir, "link")); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("creating symlink: %v", err)
				}
				t.Fatal(err)
			}
			l := New(Options{LogsDir: dir, Now: fixedNow})
			l.EFile(tc.file, "entry", true)
			entries, err := os.ReadDir(outside)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("directory outside logs contains unexpected entries: %v", entries)
			}
		})
	}
}

func TestOutputLogPathAndTruncate(t *testing.T) {
	dir := t.TempDir() + "/"
	abs := filepath.Join(dir, "abs.log")
	if err := os.WriteFile(abs, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := New(Options{LogsDir: dir + "logs/", OutputLog: abs, TruncateLog: true, Console: &bytes.Buffer{}, Now: fixedNow, ConfigLoaded: true})
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	l.Write([]byte("x\n"))
	l.Close()
	if got := read(t, abs); got != "[05/03/2026 09:04:07] x\n" {
		t.Fatalf("truncated + line = %q", got)
	}

	l = New(Options{LogsDir: dir + "logs/", OutputLog: abs, Console: &bytes.Buffer{}, Now: fixedNow, ConfigLoaded: true})
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	l.Write([]byte("y\n"))
	l.Close()
	if got := read(t, abs); got != "[05/03/2026 09:04:07] x\n[05/03/2026 09:04:07] y\n" {
		t.Fatalf("append = %q", got)
	}

}

// The outputLog rule is shared by the logger and the preflight check.
func TestOutputLogPath(t *testing.T) {
	for _, tc := range []struct {
		name, value, want string
		enabled           bool
	}{
		{"empty", "", "", false},
		{"zero", "0", "", false},
		{"false", "false", "", false},
		{"no", "no", "", false},
		{"one character", "x", "logs/x", true},
		{"two characters", "ab", "logs/ab", true},
		{"word yes", "yes", "logs/yes", true},
		{"case is kept", "False", "logs/False", true},
		{"spaces are kept", " 0", "logs/ 0", true},
		{"relative", "out.log", "logs/out.log", true},
		{"absolute", "/var/log/otz.log", "/var/log/otz.log", true},
		{"drive path", "C:/otz.log", "C:/otz.log", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := OutputLogPath("logs/", tc.value)
			if ok != tc.enabled || got != tc.want {
				t.Fatalf("OutputLogPath(%q) = %q, %v; want %q, %v", tc.value, got, ok, tc.want, tc.enabled)
			}
		})
	}
}

func TestOpenHonorsShortAndDisabledOutputLog(t *testing.T) {
	for _, tc := range []struct {
		name, value, file string
		opens             bool
	}{
		{"short name", "ab", "ab", true},
		{"one character", "x", "x", true},
		{"yes", "yes", "yes", true},
		{"zero", "0", "0", false},
		{"false", "false", "false", false},
		{"no", "no", "no", false},
		{"empty", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir() + string(filepath.Separator)
			l := New(Options{LogsDir: dir, OutputLog: tc.value, Console: &bytes.Buffer{}, Now: fixedNow, ConfigLoaded: true})
			if err := l.Open(); err != nil {
				t.Fatal(err)
			}
			if opened := l.files[LogFileOutput] != nil; opened != tc.opens {
				t.Fatalf("output file open = %v, want %v", opened, tc.opens)
			}
			l.Write([]byte("line\n"))
			l.Close()
			if l.files[LogFileOutput] != nil {
				t.Fatal("output file must be released after Close")
			}
			if tc.opens {
				if got := read(t, filepath.Join(dir, tc.file)); got != "[05/03/2026 09:04:07] line\n" {
					t.Fatalf("%s = %q", tc.file, got)
				}
				return
			}
			if tc.file != "" {
				if _, err := os.Stat(filepath.Join(dir, tc.file)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("%q must not be created, stat error = %v", tc.file, err)
				}
			}
			// Only the always-present logs and directories may exist.
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range entries {
				got = append(got, e.Name())
			}
			want := []string{"admin.log", "bots", "client_assertions.log", "talkactions"}
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("logs directory = %v, want %v", got, want)
			}
		})
	}
}

func TestWriteLinesAndHook(t *testing.T) {
	dir := t.TempDir() + "/"
	var con bytes.Buffer
	l := New(Options{LogsDir: dir, OutputLog: "out.log", Console: &con, Now: fixedNow})
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var hooked []string
	l.SetOutputHook(func(s string) { hooked = append(hooked, s) })

	l.Write([]byte("before\n"))
	if read(t, dir+"out.log") != "" || len(hooked) != 0 {
		t.Fatal("before the config loaded should not go to the file or hook")
	}

	l.SetLoaded(true)
	l.Write([]byte("par"))
	l.Write([]byte("tial\nx\r"))
	l.Write([]byte("\n"))
	wantCon := "[09:04:07] before\n[09:04:07] partial\n[09:04:07] x\r\n"
	if con.String() != wantCon {
		t.Fatalf("console = %q", con.String())
	}
	wantFile := "[05/03/2026 09:04:07] partial\n[05/03/2026 09:04:07] x\r\n"
	if got := read(t, dir+"out.log"); got != wantFile {
		t.Fatalf("outputLog = %q", got)
	}
	if strings.Join(hooked, "|") != "partial\n|x\r|\n" {
		t.Fatalf("hook = %q", hooked)
	}
}

func TestRedirectStdLog(t *testing.T) {
	var con bytes.Buffer
	l := New(Options{Console: &con, Now: fixedNow})
	restore := l.RedirectStdLog()
	log.Print("via log")
	restore()
	if con.String() != "[09:04:07] via log\n" {
		t.Fatalf("console = %q", con.String())
	}
	log.SetOutput(os.Stderr)
}

func TestNilLogger(t *testing.T) {
	var l *Logger
	l.Log("f", LogTypeError, "m", "c")
	l.IFile(LogFileAdmin, "x", true)
	l.EFile("x", "y", true)
	l.SetLoaded(true)
	if n, err := l.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	l.Close()
	if l.Open() != nil {
		t.Fatal("Open with nil")
	}
}

func TestOpenFailureIsSilentPerFile(t *testing.T) {

	base := t.TempDir()
	blocker := filepath.Join(base, "f")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l := New(Options{LogsDir: blocker + "/logs/", Console: &bytes.Buffer{}})
	if l.Open() == nil {
		t.Fatal("I expected error")
	}
	l.Log("f", LogTypeError, "m", "c")
	l.Close()
}

func TestOpenReportsBlockedBotsDirectory(t *testing.T) {
	dir := t.TempDir()
	bots := filepath.Join(dir, "bots")
	if err := os.WriteFile(bots, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l := New(Options{LogsDir: dir + string(filepath.Separator), Console: &bytes.Buffer{}})
	defer l.Close()
	err := l.Open()
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != bots {
		t.Fatalf("Open() = %v, expected error in directory %s", err, bots)
	}
	if _, err := os.Stat(filepath.Join(dir, "admin.log")); err != nil {
		t.Fatalf("admin.log should open even with bot failure: %v", err)
	}
}
