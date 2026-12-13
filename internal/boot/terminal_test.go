// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/textlog"
)

func TestPauseIfStandaloneConsole(t *testing.T) {
	for _, tc := range []struct {
		name, input                string
		standalone, reader, writer bool
		wantProbe                  bool
	}{
		{name: "enter in standalone console", input: "\n", standalone: true, wantProbe: true},
		{name: "EOF in standalone console", standalone: true, wantProbe: true},
		{name: "shared console", wantProbe: true},
		{name: "alternate input", standalone: true, reader: true},
		{name: "alternate output", standalone: true, writer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, err := os.CreateTemp(t.TempDir(), "input")
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			if _, err := in.WriteString(tc.input); err != nil {
				t.Fatal(err)
			}
			if _, err := in.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			out, err := os.CreateTemp(t.TempDir(), "output")
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			var stdin io.Reader = in
			var stdout io.Writer = out
			var alternate strings.Builder
			if tc.reader {
				stdin = strings.NewReader(tc.input)
			}
			if tc.writer {
				stdout = &alternate
			}
			probed := false
			pauseIfStandaloneConsole(stdin, stdout, func(gotIn, gotOut *os.File) bool {
				probed = true
				if gotIn != in || gotOut != out {
					t.Fatal("probe received different files")
				}
				return tc.standalone
			})
			var want string
			if tc.standalone && tc.wantProbe {
				want = "\nPress Enter to exit..."
			}
			if got, err := os.ReadFile(out.Name()); err != nil || string(got) != want || probed != tc.wantProbe || alternate.Len() != 0 {
				t.Fatalf("prompt = %q, error = %v, probed = %t, alternate output = %q", got, err, probed, &alternate)
			}
		})
	}
}

func TestANSIOutputStylesAndPreservesText(t *testing.T) {
	const cyan, gray, green, yellow, red, reset = "\x1b[36m", "\x1b[90m", "\x1b[32m", "\x1b[33m", "\x1b[31m", "\x1b[0m"
	sgr := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	for _, tc := range []struct {
		name, line, styled, style string
	}{
		{"ok status", "OK paths\n", "OK ", green},
		{"skip status", "SKIP sqlite\n", "SKIP ", gray},
		{"summary clean with timestamp and CRLF", "[time] SUMMARY errors=0 warnings=0\r\n", "SUMMARY ", green},
		{"summary warnings only", "SUMMARY errors=00 warnings=1\n", "SUMMARY ", yellow},
		{"summary errors", "SUMMARY errors=14 warnings=2\n", "SUMMARY ", red},
		{"summary negative count", "SUMMARY errors=-1 warnings=0\n", "", ""},
		{"summary missing warnings value", "SUMMARY errors=0 warnings=\n", "", ""},
		{"summary trailing text", "SUMMARY errors=0 warnings=0 extra\n", "", ""},
		{"summary missing warnings", "SUMMARY errors=0\n", "", ""},
		{"summary double space", "SUMMARY  errors=0 warnings=0\n", "", ""},
		{"ok prefix of longer word", "OKAY paths\n", "", ""},
		{"skip prefix of longer word", "SKIPPED sqlite\n", "", ""},
		{"help usage heading", "Usage:\n", "Usage:", cyan},
		{"help modes heading", "Modes:\n", "Modes:", cyan},
		{"help configuration heading", "Configuration:\n", "Configuration:", cyan},
		{"help network heading", "Network:\n", "Network:", cyan},
		{"help output heading", "Output & Runtime:\n", "Output & Runtime:", cyan},
		{"help environment heading", "Environment:\n", "Environment:", cyan},
		{"help first run heading", "First run:\n", "First run:", cyan},
		{"help examples heading", "Examples:\n", "Examples:", cyan},
		{"heading with description", "Modes: description\n", "", ""},
		{"online banner", "[time] >> OTZ server Online!\n\n", ">> OTZ server Online!", green},
		{"offline banner", ">> OTZ server Offline! No services available...\r\n", ">> OTZ server Offline! No services available...", red},
		{"online banner trailing text", ">> OTZ server Online! extra\n", "", ""},
		{"online banner without name", ">>  server Online!\n", "", ""},
		{"warning prefix", "[time] > WARNING: original style\n", "> WARNING:", yellow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			n, err := (ansiOutput{&out}).Write([]byte(tc.line))
			want := tc.line
			if tc.styled != "" {
				want = strings.Replace(tc.line, tc.styled, tc.style+tc.styled+reset, 1)
			}
			if n != len(tc.line) || err != nil || out.String() != want || sgr.ReplaceAllString(out.String(), "") != tc.line {
				t.Errorf("write %q: bytes = %d, error = %v, output = %q, want %q", tc.line, n, err, &out, want)
			}
		})
	}
}

type terminalWriteResult struct {
	n   int
	err error
}

func (r terminalWriteResult) Write([]byte) (int, error) { return r.n, r.err }

func TestANSIOutputPropagatesWriteErrors(t *testing.T) {
	failed := errors.New("console failed")
	for _, tc := range []struct {
		name   string
		writer terminalWriteResult
		want   error
	}{
		{"short write", terminalWriteResult{n: 1}, io.ErrShortWrite},
		{"console error", terminalWriteResult{n: 1, err: failed}, failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if n, err := (ansiOutput{tc.writer}).Write([]byte("OK paths\n")); n != 0 || !errors.Is(err, tc.want) {
				t.Errorf("bytes = %d, error = %v, want %v", n, err, tc.want)
			}
		})
	}
}

func TestCLIOutputLeavesNonTerminalsPlain(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("CI", "")
	t.Setenv("TERM", "xterm")
	file, err := os.CreateTemp(t.TempDir(), "console")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	for _, tc := range []struct {
		name string
		out  io.Writer
	}{
		{"builder", &strings.Builder{}},
		{"regular file", file},
		{"pipe", writer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, restore := cliOutput(tc.out, false)
			restore()
			if got != tc.out {
				t.Errorf("writer %T was wrapped as %T", tc.out, got)
			}
		})
	}
}

func TestANSIOutputKeepsFileAndHookPlain(t *testing.T) {
	dir := t.TempDir()
	var console strings.Builder
	logger := textlog.New(textlog.Options{
		LogsDir: dir + string(os.PathSeparator), OutputLog: "console.log", Console: ansiOutput{&console}, ConfigLoaded: true,
	})
	if err := logger.Open(); err != nil {
		t.Fatal(err)
	}
	defer logger.Close()
	var hook strings.Builder
	logger.SetOutputHook(func(line string) { hook.WriteString(line) })
	const line = "OK paths\n"
	if n, err := io.WriteString(logger, line); n != len(line) || err != nil {
		t.Fatalf("write: bytes = %d, error = %v", n, err)
	}
	logger.Close()
	log, err := os.ReadFile(filepath.Join(dir, "console.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(console.String(), "\x1b[32mOK \x1b[0mpaths\n") ||
		strings.ContainsRune(string(log), '\x1b') || !strings.HasSuffix(string(log), line) || hook.String() != line {
		t.Errorf("console = %q, log = %q, hook = %q", &console, log, &hook)
	}
}
