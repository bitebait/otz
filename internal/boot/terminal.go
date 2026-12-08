// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bufio"
	"io"
	"os"
	"strings"
)

func pauseIfStandaloneConsole(stdin io.Reader, stdout io.Writer, isStandalone func(*os.File, *os.File) bool) {
	in, inOK := stdin.(*os.File)
	out, outOK := stdout.(*os.File)
	if !inOK || !outOK || in == nil || out == nil || !isStandalone(in, out) {
		return
	}
	if _, err := io.WriteString(out, "\nPress Enter to exit..."); err == nil {
		_, _ = bufio.NewReader(in).ReadString('\n')
	}
}

func cliOutput(out io.Writer, noColor bool) (io.Writer, func()) {
	if file, ok := out.(*os.File); ok && !noColor && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		if restore, ok := enableANSI(file); ok {
			return ansiOutput{out}, restore
		}
	}
	return out, func() {}
}

// ANSI escapes only reach the console, never the output log.
type ansiOutput struct{ out io.Writer }

// Write writes console output through the terminal color adapter.
func (o ansiOutput) Write(p []byte) (int, error) {
	const cyan, gray, reset = "\x1b[36m", "\x1b[90m", "\x1b[0m"
	var buf strings.Builder
	logo := bannerLogo()
	bannerRow := 0
	for line := range strings.SplitAfterSeq(string(p), "\n") {
		var timestamp string
		if strings.HasPrefix(line, "[") {
			if before, after, ok := strings.Cut(line, "] "); ok {
				timestamp, line = before+"] ", after
			}
		}
		buf.WriteString(timestamp)
		content := strings.TrimSuffix(line, "\n")
		switch {
		case content == logo[0]:
			bannerRow = 1
			buf.WriteString(cyan + content + reset + line[len(content):])
			continue
		case bannerRow > 0 && bannerRow < len(logo) && strings.HasPrefix(line, logo[bannerRow]+"|"):
			bannerRow++
			buf.WriteString(cyan + line[:bannerDivider] + reset + gray + "|" + reset + line[bannerDivider+1:])
			continue
		case bannerRow == len(logo) && len(content) >= bannerMinWidth && len(content) <= bannerMaxWidth && strings.Trim(content, "-") == "":
			bannerRow = 0
			buf.WriteString(gray + content + reset + line[len(content):])
			continue
		}
		bannerRow = 0
		for _, mark := range [...]struct{ prefix, style string }{
			{"OTZ ", cyan}, {"> ERROR:", "\x1b[31m"}, {"> WARNING:", "\x1b[33m"},
			{"ERROR ", "\x1b[31m"}, {"WARN ", "\x1b[33m"}, {"SUMMARY ", cyan},
		} {
			if rest, ok := strings.CutPrefix(line, mark.prefix); ok {
				line = mark.style + mark.prefix + reset + rest
				break
			}
		}
		buf.WriteString(line)
	}
	n, err := io.WriteString(o.out, buf.String())
	if err != nil {
		return 0, err
	}
	if n != buf.Len() {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}
