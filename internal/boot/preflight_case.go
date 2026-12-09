// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/bitebait/otz/internal/config"
)

type caseFix struct {
	source, target string
	rename         func() error
}

func (r *preflightReport) suggestCase(root, path string, err error) string {
	if !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	fix, ok := findCaseFix(root, path)
	if !ok {
		return ""
	}
	for _, old := range r.fixes {
		if old.target == fix.target {
			return fmt.Sprintf("; found %q", old.source)
		}
	}
	r.fixes = append(r.fixes, fix)
	return fmt.Sprintf("; found %q", fix.source)
}

func preflightFixCase(ctx context.Context, ov config.Overrides, in io.Reader, out io.Writer) int {
	report := inspectPreflight(ctx, ov)
	if len(report.fixes) == 0 {
		return report.write(out)
	}
	if _, err := fmt.Fprintln(out, "Datapack filename changes:"); err != nil {
		return 1
	}
	for _, fix := range report.fixes {
		if _, err := fmt.Fprintf(out, "  %q -> %q\n", fix.source, fix.target); err != nil {
			return 1
		}
	}
	failed := false
	input := bufio.NewReader(in)
	for _, fix := range report.fixes {
		if _, err := fmt.Fprintf(out, "Rename %q to %q? Type yes to confirm: ", fix.source, fix.target); err != nil {
			return 1
		}
		answer, err := input.ReadString('\n')
		if err != nil || ctx.Err() != nil {
			break
		}
		if strings.TrimSpace(answer) != "yes" {
			continue
		}
		if err := fix.rename(); err != nil {
			failed = true
			if _, err := fmt.Fprintf(out, "ERROR cannot rename %q: %v\n", fix.source, err); err != nil {
				return 1
			}
		}
	}
	status := PreflightCheck(ctx, ov, out)
	if failed {
		return 1
	}
	return status
}
