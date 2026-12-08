// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

const (
	// SoftwareName is the engine name shown in the console banner.
	SoftwareName  = enums.SoftwareName
	compatibility = "8.60 / TFS 0.4 r3777"
)

func configProblem(err error) string {
	var loadErr *config.LoadError
	if !errors.As(err, &loadErr) {
		return err.Error()
	}
	if _, statErr := os.Stat(loadErr.Path); errors.Is(statErr, os.ErrNotExist) {
		if loadErr.Path == config.DefaultFile {
			return err.Error() + " Copy config.lua.dist to config.lua and review the settings."
		}
		return err.Error() + " Check the --config path."
	}
	detail, _, _ := strings.Cut(loadErr.Detail(), "\n")
	return err.Error() + " " + detail
}

// StartupError reports a startup failure already formatted for the console.
type StartupError struct{ Msg string }

// Error returns the startup diagnostic.
func (e *StartupError) Error() string {
	if e.Msg == "" {
		return "startup aborted"
	}
	return e.Msg
}

type console struct {
	mu sync.Mutex
	w  io.Writer
}

func newConsole(w io.Writer) *console { return &console{w: w} }

// Write forwards script output through the serialized server console.
func (c *console) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.w.Write(p)
}

func (c *console) set(w io.Writer) {
	c.mu.Lock()
	c.w = w
	c.mu.Unlock()
}

func (c *console) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(c, format, args...)
}

func (c *console) line(s string) { _, _ = io.WriteString(c, s+"\n") }

func (c *console) lines(msgs ...string) {
	for _, m := range msgs {
		c.line(m)
	}
}

type clogHandler struct {
	c     *console
	attrs []slog.Attr
}

func newLogger(c *console) *slog.Logger { return slog.New(&clogHandler{c: c}) }

// Enabled reports whether the console accepts records at the given level.
func (h *clogHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelInfo }

// Handle writes a structured log record to the startup console.
func (h *clogHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	add := func(a slog.Attr) bool {
		b.WriteByte(' ')
		b.WriteString(a.Key)
		b.WriteByte('=')
		b.WriteString(a.Value.String())
		return true
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(add)
	b.WriteByte('\n')
	_, err := io.WriteString(h.c, b.String())
	return err
}

// WithAttrs returns a handler carrying additional attributes.
func (h *clogHandler) WithAttrs(as []slog.Attr) slog.Handler {
	n := *h
	n.attrs = append(append([]slog.Attr(nil), h.attrs...), as...)
	return &n
}

// WithGroup returns the handler without introducing a log group.
func (h *clogHandler) WithGroup(string) slog.Handler { return h }

func (s *Server) startupError(msg string) error {
	if len(msg) > 0 {
		s.out.printf("\n> ERROR: %s\n", msg)
	}
	return &StartupError{Msg: msg}
}

func (s *Server) confirm() bool {
	if s.stdin == nil {
		return false
	}
	b, err := s.stdin.ReadByte()
	return err == nil && (b == 'y' || b == 'Y')
}

func newStdin(r io.Reader) *bufio.Reader {
	if r == nil {
		return nil
	}
	return bufio.NewReader(r)
}
