// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"io"
	"os"
	"strings"
	"testing"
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
