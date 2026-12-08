// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountKeyColumnFitsLongestDigest(t *testing.T) {
	root := filepath.Join("..", "..", "schemas")
	for _, name := range []string{"sqlite.sql", "mysql.sql"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		width := accountKeyWidth(string(raw))
		if width != 128 {
			t.Errorf("%s accounts.key width = %d, want 128", name, width)
		}
	}
	if got := len(hashHex(EncryptionSHA512, "")); got > 128 {
		t.Fatalf("sha512 digest is %d characters", got)
	}
}

func accountKeyWidth(schema string) int {
	lower := strings.ToLower(schema)
	start := strings.Index(lower, "create table")
	for start >= 0 {
		rest := schema[start:]
		head := rest
		if len(head) > 80 {
			head = head[:80]
		}
		if strings.Contains(strings.ToLower(head), "accounts") {
			end := strings.Index(rest, ");")
			if end < 0 {
				end = len(rest)
			}
			body := rest[:end]
			for _, line := range strings.Split(body, "\n") {
				trim := strings.TrimSpace(line)
				if !strings.HasPrefix(strings.ToLower(trim), `"key"`) && !strings.HasPrefix(trim, "`key`") {
					continue
				}
				if i := strings.Index(strings.ToUpper(trim), "VARCHAR("); i >= 0 {
					n := 0
					for _, c := range trim[i+len("VARCHAR("):] {
						if c < '0' || c > '9' {
							break
						}
						n = n*10 + int(c-'0')
					}
					return n
				}
			}
		}
		next := strings.Index(lower[start+1:], "create table")
		if next < 0 {
			break
		}
		start += 1 + next
	}
	return 0
}

func TestStoredDigestIsNotHashedAgain(t *testing.T) {
	for _, enc := range []int32{EncryptionMD5, EncryptionSHA1, EncryptionSHA256, EncryptionSHA512} {
		name := encryptionNames[enc]
		t.Run(name, func(t *testing.T) {
			h, _, _ := newSQLite(t, false)
			for _, q := range []string{
				"CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL, `value` VARCHAR(255) NOT NULL)",
				"INSERT INTO `server_config` VALUES ('encryption', '0')",
				"CREATE TABLE `accounts` (`id` INTEGER PRIMARY KEY, `name` VARCHAR(255) NOT NULL, `password` VARCHAR(255) NOT NULL, `salt` VARCHAR(40) NOT NULL DEFAULT '', `key` VARCHAR(32) NOT NULL DEFAULT '0')",
			} {
				if err := h.Query(q); err != nil {
					t.Fatal(err)
				}
			}
			plainPass, plainKey := "secret", "recover"
			donePass, doneKey := hashHex(enc, "already"), hashHex(enc, "kept")
			upperKey := strings.ToUpper(hashHex(enc, "upper"))
			rows := []struct {
				id       int
				pass     string
				key      string
				salt     string
				wantPass string
				wantKey  string
			}{
				{1, plainPass, plainKey, "", hashHex(enc, plainPass), hashHex(enc, plainKey)},
				{2, donePass, doneKey, "aabbccdd", donePass, doneKey},
				{3, donePass, "plainkey", "", donePass, hashHex(enc, "plainkey")},
				{4, "other", upperKey, "", hashHex(enc, "other"), upperKey},
			}
			for _, row := range rows {
				if _, err := h.Exec("INSERT INTO `accounts` (`id`, `name`, `password`, `salt`, `key`) VALUES (?, ?, ?, ?, ?)",
					row.id, "a", row.pass, row.salt, row.key); err != nil {
					t.Fatal(err)
				}
			}
			if err := NewManager(h, ManagerConfig{Encryption: enc}, quiet).CheckEncryption(); err != nil {
				t.Fatal(err)
			}
			if v, ok := NewManager(h, ManagerConfig{}, quiet).GetDatabaseConfigInt("encryption"); !ok || v != enc {
				t.Fatalf("encryption = %d, %v", v, ok)
			}
			for _, row := range rows {
				r, err := h.StoreQuery("SELECT `password`, `salt`, `key` FROM `accounts` WHERE `id` = ?", int64(row.id))
				if err != nil || r == nil {
					t.Fatalf("id %d: %v", row.id, err)
				}
				if r.String("password") != row.wantPass || r.String("key") != row.wantKey || (row.id == 2 && r.String("salt") != "aabbccdd") {
					t.Errorf("id %d: password=%q salt=%q key=%q", row.id, r.String("password"), r.String("salt"), r.String("key"))
				}
				r.Close()
			}
		})
	}
}

func TestRecoveryKeyColumnWidensOrRefuses(t *testing.T) {
	newFake := func(width string) *fakeDB {
		f := &fakeDB{engine: EngineMySQL}
		f.store = func(q string) Result {
			if strings.Contains(q, "`config` = 'encryption'") {
				return rowsResult(map[string]string{"value": "0"})
			}
			if strings.Contains(q, "CHARACTER_MAXIMUM_LENGTH") {
				return rowsResult(map[string]string{"key_len": width})
			}
			return nil
		}
		return f
	}
	t.Run("widen before update", func(t *testing.T) {
		f := newFake("32")
		if err := NewManager(f, ManagerConfig{Encryption: EncryptionSHA1}, quiet).CheckEncryption(); err != nil {
			t.Fatal(err)
		}
		alterAt, updateAt := -1, -1
		for i, q := range f.queries {
			switch {
			case strings.HasPrefix(q, "ALTER TABLE `accounts` MODIFY `key` VARCHAR(128)"):
				alterAt = i
			case strings.HasPrefix(q, "UPDATE `accounts`"):
				updateAt = i
			}
		}
		if alterAt < 0 || updateAt < alterAt {
			t.Fatalf("alter=%d update=%d\n%s", alterAt, updateAt, strings.Join(f.queries, "\n"))
		}
	})
	t.Run("refuse before update", func(t *testing.T) {
		f := newFake("32")
		f.queryErr = func(q string) error {
			if strings.HasPrefix(q, "ALTER TABLE `accounts` MODIFY `key`") {
				return errTestAlter
			}
			return nil
		}
		err := NewManager(f, ManagerConfig{Encryption: EncryptionSHA1}, quiet).CheckEncryption()
		if err == nil || !strings.Contains(err.Error(), "accounts.key must hold at least 40 characters") {
			t.Fatalf("err = %v", err)
		}
		for _, q := range f.queries {
			if strings.HasPrefix(q, "UPDATE `accounts`") {
				t.Fatalf("hashed before the column was widened: %s", q)
			}
		}
	})
}

type alterError struct{}

func (alterError) Error() string { return "alter failed" }

var errTestAlter = alterError{}
