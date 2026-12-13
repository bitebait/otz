// SPDX-License-Identifier: GPL-3.0-or-later

package textlog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExternalRotationAcrossMidnight(t *testing.T) {
	dir := t.TempDir() + "/"
	path := dir + "out.log"
	now := time.Date(2026, time.December, 31, 23, 59, 59, 0, time.UTC)
	var console bytes.Buffer
	l := New(Options{LogsDir: dir, OutputLog: "out.log", Console: &console, Now: func() time.Time { return now }, ConfigLoaded: true})
	t.Cleanup(l.Close)
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(l, "before midnight\n")
	now = now.Add(time.Second)
	io.WriteString(l, "after midnight\n")
	wantArchive := "[31/12/2026 23:59:59] before midnight\n[01/01/2027 00:00:00] after midnight\n"
	if got := read(t, path); got != wantArchive {
		t.Fatalf("output across midnight = %q, want %q", got, wantArchive)
	}

	l.Close()
	l.Close()
	archive := path + ".1"
	if err := os.Rename(path, archive); err != nil {
		t.Fatal(err)
	}
	console.Reset()
	io.WriteString(l, "while closed\n")
	if got := console.String(); got != "[00:00:00] while closed\n" {
		t.Fatalf("console while closed = %q", got)
	}
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(l, "after rotation\n")
	if got := read(t, archive); got != wantArchive {
		t.Fatalf("archive after reopen = %q, want %q", got, wantArchive)
	}
	if got := read(t, path); got != "[01/01/2027 00:00:00] after rotation\n" {
		t.Fatalf("new output after reopen = %q", got)
	}
}

func TestReopenTruncatesOnlyOutputLog(t *testing.T) {
	dir := t.TempDir() + "/"
	l := New(Options{LogsDir: dir, OutputLog: "out.log", TruncateLog: true, Console: io.Discard, Now: fixedNow, ConfigLoaded: true})
	t.Cleanup(l.Close)
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	l.IFile(LogFileAdmin, "before", true)
	l.IFile(LogFileAssertions, "before", true)
	io.WriteString(l, "before\n")
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	l.IFile(LogFileAdmin, "after", true)
	l.IFile(LogFileAssertions, "after", true)
	io.WriteString(l, "after\n")
	if got := read(t, dir+"out.log"); got != "[05/03/2026 09:04:07] after\n" {
		t.Fatalf("reopened output = %q", got)
	}
	for _, name := range []string{"admin.log", "client_assertions.log"} {
		if got := read(t, dir+name); got != "before\nafter\n" {
			t.Errorf("reopened %s = %q", name, got)
		}
	}
}

func TestWriteLongRecordsWithMixedLineEndings(t *testing.T) {
	dir := t.TempDir() + "/"
	var console bytes.Buffer
	l := New(Options{LogsDir: dir, OutputLog: "out.log", Console: &console, Now: fixedNow, ConfigLoaded: true})
	t.Cleanup(l.Close)
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	var hooked []string
	l.SetOutputHook(func(s string) { hooked = append(hooked, s) })

	const boundary = 64 * 1024
	short := strings.Repeat("a", boundary-1)
	exact := strings.Repeat("b", boundary-len("界")) + "界"
	long := strings.Repeat("c", boundary+1)
	first := short + "\n" + exact[:len(exact)-1]
	if n, err := io.WriteString(l, first); n != len(first) || err != nil {
		t.Fatalf("first write = (%d, %v), want (%d, nil)", n, err, len(first))
	}
	if got := read(t, dir+"out.log"); got != "[05/03/2026 09:04:07] "+short+"\n" {
		t.Fatalf("output before second line ended has %d bytes", len(got))
	}
	second := exact[len(exact)-1:] + "\r\n" + long + "\rnext\n\n"
	if n, err := io.WriteString(l, second); n != len(second) || err != nil {
		t.Fatalf("second write = (%d, %v), want (%d, nil)", n, err, len(second))
	}
	const filePrefix = "[05/03/2026 09:04:07] "
	const consolePrefix = "[09:04:07] "
	wantFile := filePrefix + short + "\n" + filePrefix + exact + "\r\n" + filePrefix + long + "\r" + filePrefix + "next\n\n"
	if got := read(t, dir+"out.log"); got != wantFile {
		t.Errorf("output differs; got %d bytes, want %d", len(got), len(wantFile))
	}
	wantConsole := consolePrefix + short + "\n" + consolePrefix + exact + "\r\n" + consolePrefix + long + "\r" + consolePrefix + "next\n\n"
	if got := console.String(); got != wantConsole {
		t.Errorf("console differs; got %d bytes, want %d", len(got), len(wantConsole))
	}
	wantHook := []string{short + "\n", exact + "\r", "\n", long + "\r", "next\n", "\n"}
	if !slices.Equal(hooked, wantHook) {
		t.Errorf("hook records differ; got %d records, want %d", len(hooked), len(wantHook))
	}
}

func TestConcurrentWritePreservesRecords(t *testing.T) {
	dir := t.TempDir() + "/"
	var console bytes.Buffer
	l := New(Options{LogsDir: dir, OutputLog: "out.log", Console: &console, Now: fixedNow, ConfigLoaded: true})
	t.Cleanup(l.Close)
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	var hookMu sync.Mutex
	var hooked []string
	l.SetOutputHook(func(line string) {
		hookMu.Lock()
		hooked = append(hooked, line)
		hookMu.Unlock()
	})

	const workers, records = 8, 20
	var wg sync.WaitGroup
	start := make(chan struct{})
	want := make([]string, 0, workers*records)
	for worker := range workers {
		batch := make([]string, records)
		for record := range batch {
			batch[record] = fmt.Sprintf("worker=%d record=%d %s\n", worker, record, strings.Repeat("x", 128))
		}
		want = append(want, batch...)
		wg.Go(func() {
			<-start
			for _, line := range batch {
				if n, err := io.WriteString(l, line); n != len(line) || err != nil {
					t.Errorf("concurrent write = (%d, %v), want (%d, nil)", n, err, len(line))
				}
			}
		})
	}
	close(start)
	wg.Wait()

	const filePrefix = "[05/03/2026 09:04:07] "
	const consolePrefix = "[09:04:07] "
	file := read(t, dir+"out.log")
	if got := console.String(); got != strings.ReplaceAll(file, filePrefix, consolePrefix) {
		t.Error("file and console differ in record order or content")
	}
	var fileRecords []string
	for line := range strings.SplitAfterSeq(file, "\n") {
		if line == "" {
			continue
		}
		record, found := strings.CutPrefix(line, filePrefix)
		if !found {
			t.Fatalf("file record missing timestamp: %q", line)
		}
		fileRecords = append(fileRecords, record)
	}
	slices.Sort(want)
	slices.Sort(fileRecords)
	slices.Sort(hooked)
	if !slices.Equal(fileRecords, want) {
		t.Errorf("file records differ; got %d records, want %d", len(fileRecords), len(want))
	}
	if !slices.Equal(hooked, want) {
		t.Errorf("hook records differ; got %d records, want %d", len(hooked), len(want))
	}
}

func TestOpenInvalidOutputPathKeepsOtherLogs(t *testing.T) {
	dir := t.TempDir() + "/"
	blocker := dir + "blocked"
	if err := os.WriteFile(blocker, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := New(Options{LogsDir: dir, OutputLog: "blocked/out.log", Console: io.Discard, Now: fixedNow, ConfigLoaded: true})
	t.Cleanup(l.Close)
	err := l.Open()
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != blocker+"/out.log" {
		t.Fatalf("Open() = %v, want a path error for blocked/out.log", err)
	}
	l.IFile(LogFileAdmin, "admin", true)
	l.IFile(LogFileAssertions, "assertion", true)
	io.WriteString(l, "discarded output\n")
	if got := read(t, dir+"admin.log"); got != "admin\n" {
		t.Errorf("admin log after partial open = %q", got)
	}
	if got := read(t, dir+"client_assertions.log"); got != "assertion\n" {
		t.Errorf("assertions log after partial open = %q", got)
	}
	if got := read(t, blocker); got != "original" {
		t.Errorf("blocking file = %q", got)
	}
}

func TestOpenOutputPermissionDeniedAndRecovery(t *testing.T) {
	dir := t.TempDir() + "/"
	path := dir + "out.log"
	if err := os.WriteFile(path, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err == nil {
		f.Close()
		t.Skip("filesystem permits writes to a read-only file")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}

	l := New(Options{LogsDir: dir, OutputLog: "out.log", Console: io.Discard, Now: fixedNow, ConfigLoaded: true})
	t.Cleanup(l.Close)
	err = l.Open()
	var pathErr *os.PathError
	if !errors.Is(err, os.ErrPermission) || !errors.As(err, &pathErr) || pathErr.Path != path {
		t.Fatalf("Open() = %v, want permission denied for %s", err, path)
	}
	io.WriteString(l, "while denied\n")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.Open(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(l, "after recovery\n")
	if got := read(t, path); got != "original\n[05/03/2026 09:04:07] after recovery\n" {
		t.Fatalf("output after permission recovery = %q", got)
	}
}
