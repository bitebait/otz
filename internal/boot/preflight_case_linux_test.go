// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
)

func caseTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func preflightTreeHash(t *testing.T) [sha256.Size]byte {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %v\n", path, entry.Type())
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%x\n", sha256.Sum256(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return [sha256.Size]byte(h.Sum(nil))
}

func TestPreflightFilenameCase(t *testing.T) {
	preflightFixture(t, "sqlType='sqlite'\nsqlFile='database/example.sqlite'")
	db := preflightSeedSQLite(t, "CREATE TABLE accounts (id integer); CREATE TABLE players (id integer)")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("data/items/items.xml", "data/items/Items.xml"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"data/actions", "data/actions/scripts"} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	caseTestFile(t, "data/actions/actions.xml", `<actions><action itemid="1" event="script" value="Action.lua"/></actions>`)
	caseTestFile(t, "data/actions/scripts/action.lua", "return true")
	before := preflightTreeHash(t)
	preflightRun(t, 1, `ERROR paths data/items/items.xml: cannot read items XML; found "data/items/Items.xml"`)
	if after := preflightTreeHash(t); after != before {
		t.Fatalf("read-only check changed the tree: %x -> %x", before, after)
	}
	var out strings.Builder
	if code := preflightFixCase(t.Context(), config.Overrides{ConfigFile: "entry.lua"}, strings.NewReader("yes\nno\n"), &out); code != 1 {
		t.Fatalf("exit = %d, want 1 after declining one file:\n%s", code, out.String())
	}
	output := out.String()
	if plan := strings.Index(output, `"data/actions/scripts/action.lua" -> "data/actions/scripts/Action.lua"`); plan < 0 || plan >= strings.Index(output, "Type yes to confirm") {
		t.Fatalf("plan did not precede confirmation:\n%s", output)
	}
	if data, err := os.ReadFile("data/items/items.xml"); err != nil || string(data) != "<items/>" {
		t.Fatalf("renamed file = %q, %v", data, err)
	}
	if _, err := os.Lstat("data/actions/scripts/Action.lua"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("declined file changed: %v", err)
	}
	out.Reset()
	if code := preflightFixCase(t.Context(), config.Overrides{ConfigFile: "entry.lua"}, strings.NewReader("yes\n"), &out); code != 0 {
		t.Fatalf("exit = %d, want 0 after rechecking:\n%s", code, out.String())
	}
	if data, err := os.ReadFile("data/actions/scripts/Action.lua"); err != nil || string(data) != "return true" {
		t.Fatalf("renamed Lua file = %q, %v", data, err)
	}
}

func TestCaseFixRefusesUnsafePaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	caseTestFile(t, filepath.Join(root, "One.xml"), "one")
	caseTestFile(t, filepath.Join(root, "ONE.xml"), "two")
	outside := filepath.Join(filepath.Dir(root), "Outside.xml")
	caseTestFile(t, outside, "outside")
	if err := os.Symlink(outside, filepath.Join(root, "Link.xml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(root), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "Directory.xml"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(root, "one.xml"),
		filepath.Join(root, "One.xml"),
		filepath.Join(root, "link.xml"),
		filepath.Join(root, "linked", "outside.xml"),
		filepath.Join(root, "directory.xml"),
		filepath.Join(filepath.Dir(root), "outside.xml"),
	} {
		if _, found := findCaseFix(root, path); found {
			t.Errorf("planned an unsafe rename to %q", path)
		}
	}
}

func TestCaseFixRevalidatesAfterPreview(t *testing.T) {
	for _, tc := range []struct {
		name, changedName, contents, want string
	}{
		{"destination appeared", "missing.xml", "keep", "destination already exists"},
		{"second case match appeared", "MISSING.xml", "keep", "more than one filename matches"},
		{"source edited", "Missing.xml", "new contents", "source changed after preview"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "Missing.xml")
			caseTestFile(t, source, "original")
			fix, found := findCaseFix(dir, filepath.Join(dir, "missing.xml"))
			if !found {
				t.Fatal("case match was not found")
			}
			changed := filepath.Join(dir, tc.changedName)
			caseTestFile(t, changed, tc.contents)
			if err := fix.rename(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("rename error = %v, want %q", err, tc.want)
			}
			if got, err := os.ReadFile(changed); err != nil || string(got) != tc.contents {
				t.Fatalf("concurrent change was lost: %q, %v", got, err)
			}
			if _, err := os.Lstat(source); err != nil {
				t.Fatal(err)
			}
		})
	}
}
