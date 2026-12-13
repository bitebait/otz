// SPDX-License-Identifier: GPL-3.0-or-later

// RedirectStdLog returns a closure that restores the previous logger.

package textlog

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// LogFile identifies an open internal log destination.
type LogFile uint8

const (
	LogFileAdmin      LogFile = 0
	LogFileOutput     LogFile = 1
	LogFileAssertions LogFile = 2
	LogFileLast               = LogFileAssertions
)

// LogType selects the severity label for an administrative log entry.
type LogType uint8

const (
	LogTypeEvent LogType = iota
	LogTypeNotice
	LogTypeWarning
	LogTypeError
)

// Options configures the logger's destinations and clock.
type Options struct {
	LogsDir      string
	OutputLog    string
	TruncateLog  bool
	Console      io.Writer
	Now          func() time.Time
	ConfigLoaded bool
}

// Logger handles internal files, console output, and administrative log messages.
type Logger struct {
	mu     sync.Mutex
	opts   Options
	files  [LogFileLast + 1]*os.File
	cache  []byte
	loaded bool
	hook   func(line string)
}

// New configures a logger and fills in missing options with defaults.
func New(opts Options) *Logger {
	if opts.Console == nil {
		opts.Console = os.Stdout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Logger{opts: opts, loaded: opts.ConfigLoaded}
}

// FormatDate formats a time as DD/MM/YYYY HH:MM:SS for log files and chat logs.
func FormatDate(t time.Time) string { return t.Format("02/01/2006 15:04:05") }

// FormatLegacyDate formats a time with unpadded fields, as the original server
// wrote item authorship dates. The protocol and item texts depend on this shape.
func FormatLegacyDate(t time.Time) string {
	return strconv.Itoa(t.Day()) + "/" + strconv.Itoa(int(t.Month())) + "/" + strconv.Itoa(t.Year()) + " " +
		strconv.Itoa(t.Hour()) + ":" + strconv.Itoa(t.Minute()) + ":" + strconv.Itoa(t.Second())
}

// CurrentTimeString formats the console clock as HH:MM:SS.
func CurrentTimeString(t time.Time) string { return t.Format("15:04:05") }

// OutputLogPath resolves the outputLog setting against logsDir. It reports false
// when the value disables the file: empty, "0", "false" or "no".
func OutputLogPath(logsDir, value string) (string, bool) {
	switch value {
	case "", "0", "false", "no":
		return "", false
	}
	if value[0] == '/' || (len(value) >= 2 && value[1] == ':') {
		return value, true
	}
	return logsDir + value, true
}

func (l *Logger) path(name string) string { return l.opts.LogsDir + name }

// Open keeps successfully opened files usable if another file fails to open.
func (l *Logger) Open() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	if l.opts.LogsDir != "" {
		note(os.MkdirAll(l.opts.LogsDir, 0o755))
	}
	note(os.MkdirAll(l.path("bots"), 0o755))
	note(os.MkdirAll(filepath.Join(l.opts.LogsDir, "talkactions"), 0o755))
	open := func(file LogFile, path string, flag int) {
		f, err := os.OpenFile(path, flag|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			note(err)
			return
		}
		if l.files[file] != nil {
			_ = l.files[file].Close()
		}
		l.files[file] = f
	}
	out, hasOut := OutputLogPath(l.opts.LogsDir, l.opts.OutputLog)
	open(LogFileAdmin, l.path("admin.log"), os.O_APPEND)
	if hasOut {
		flag := os.O_APPEND
		if l.opts.TruncateLog {
			flag = os.O_TRUNC
		}
		open(LogFileOutput, out, flag)
	}
	open(LogFileAssertions, l.path("client_assertions.log"), os.O_APPEND)
	return first
}

// Close closes the logger's open internal files.
func (l *Logger) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.files {
		if l.files[i] != nil {
			_ = l.files[i].Close()
			l.files[i] = nil
		}
	}
}

// SetLoaded enables file output after the configuration has loaded.
func (l *Logger) SetLoaded(v bool) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.loaded = v
	l.mu.Unlock()
}

// SetOutputHook runs after printing each line, outside the logger lock.
func (l *Logger) SetOutputHook(fn func(line string)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.hook = fn
	l.mu.Unlock()
}

func internal(f *os.File, output string, newLine bool) {
	if newLine {
		output += "\n"
	}
	_, _ = f.WriteString(output)
}

// IFile writes to an open internal destination with an optional trailing newline.
func (l *Logger) IFile(file LogFile, output string, newLine bool) {
	if l == nil || file > LogFileLast {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.iFile(file, output, newLine)
}

func (l *Logger) iFile(file LogFile, output string, newLine bool) {
	if f := l.files[file]; f != nil {
		internal(f, output, newLine)
	}
}

// EFile appends a timestamped message to a log named relative to LogsDir.
func (l *Logger) EFile(file, output string, newLine bool) {
	if l == nil || !filepath.IsLocal(file) {
		return
	}
	file = filepath.Clean(file)
	if file == "." {
		return
	}
	dir := filepath.Clean(l.opts.LogsDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return
	}
	f, err := root.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	internal(f, "["+FormatDate(l.opts.Now())+"] "+output, newLine)
	_ = f.Close()
}

// Log records a timestamped administrative message with a severity and optional channel.
func (l *Logger) Log(fn string, t LogType, message, channel string) {
	if l == nil {
		return
	}
	s := "[" + FormatDate(l.opts.Now()) + "] ("
	switch t {
	case LogTypeEvent:
		s += "Event"
	case LogTypeNotice:
		s += "Notice"
	case LogTypeWarning:
		s += "Warning"
	case LogTypeError:
		s += "Error"
	}
	s += " - " + fn + ") "
	if channel != "" {
		s += channel + ": "
	}
	s += message
	l.IFile(LogFileAdmin, s, true)
}

// Write flushes on either LF or CR and only prefixes lines longer than one byte.
func (l *Logger) Write(p []byte) (int, error) {
	if l == nil {
		return len(p), nil
	}
	var lines []string
	l.mu.Lock()
	for _, c := range p {
		l.cache = append(l.cache, c)
		if c != '\n' && c != '\r' {
			continue
		}
		line := string(l.cache)
		l.cache = l.cache[:0]
		now := l.opts.Now()
		out := line
		if len(line) > 1 {
			out = "[" + CurrentTimeString(now) + "] " + line
		}
		_, _ = io.WriteString(l.opts.Console, out)
		if l.loaded {
			s := line
			if len(line) > 1 {
				s = "[" + FormatDate(now) + "] " + line
			}
			l.iFile(LogFileOutput, s, false)
			if l.hook != nil {
				lines = append(lines, line)
			}
		}
	}
	hook := l.hook
	l.mu.Unlock()
	for _, line := range lines {
		hook(line)
	}
	return len(p), nil
}

// RedirectStdLog returns a closure that restores the previous logger.
func (l *Logger) RedirectStdLog() (restore func()) {
	oldOut, oldFlags := log.Writer(), log.Flags()
	log.SetFlags(0)
	log.SetOutput(l)
	return func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	}
}

// Printf writes a formatted message through the logger.
func (l *Logger) Printf(format string, args ...any) {
	if l == nil {
		return
	}
	_, _ = fmt.Fprintf(l, format, args...)
}
