// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestClientEncodingDistributionUsesLatin1(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ClientEncoding(); got != ClientEncodingLatin1 {
		t.Fatalf("distribution encoding = %v, want latin1", got)
	}
}

func TestClientEncodingDefaultRaw(t *testing.T) {
	cfg, err := Load(writeCfg(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range []*Config{cfg, nil} {
		if got := snapshot.ClientEncoding(); got != ClientEncodingRaw || got.String() != "raw" {
			t.Fatalf("default encoding = %v, want raw", got)
		}
	}
}

func TestClientEncodingValidValues(t *testing.T) {
	for _, tc := range []struct {
		name, value, normalized string
		want                    ClientEncoding
	}{
		{"raw", "raw", "raw", ClientEncodingRaw},
		{"latin1", "latin1", "latin1", ClientEncodingLatin1},
		{"normalized", " LATIN1 ", "latin1", ClientEncodingLatin1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Load(writeCfg(t, fmt.Sprintf("clientEncoding = %q", tc.value)))
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.ClientEncoding(); got != tc.want || got.String() != tc.normalized {
				t.Fatalf("encoding = %v, want %s", got, tc.normalized)
			}
		})
	}
}

func TestClientEncodingInvalidValues(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		isString    bool
	}{
		{"empty", `""`, true},
		{"utf8", `"utf8"`, true},
		{"unrecognized alias", `"iso-8859-1"`, true},
		{"boolean", "true", false},
		{"number", "1", false},
		{"table", "{}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeCfg(t, "clientEncoding = "+tc.value)
			_, err := Load(path)
			want := "clientEncoding: expected a string"
			if tc.isString {
				want = fmt.Sprintf("clientEncoding: invalid value %s (expected \"raw\" or \"latin1\")", tc.value)
			}
			var loadErr *LoadError
			if !errors.As(err, &loadErr) || loadErr.Path != path || loadErr.Err.Error() != want {
				t.Fatalf("load diagnostic = %+v, want %q for %s", errors.Unwrap(err), want, path)
			}
		})
	}
}

func TestClientEncodingReload(t *testing.T) {
	path := writeCfg(t, `clientEncoding = "raw"`)
	initial, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	holder := NewHolder(initial)
	for _, tc := range []struct {
		source string
		want   ClientEncoding
		reject bool
	}{
		{`clientEncoding = "latin1"`, ClientEncodingLatin1, false},
		{`clientEncoding = "utf8"`, ClientEncodingLatin1, true},
		{`clientEncoding = "raw"`, ClientEncodingRaw, false},
		{`clientEncoding = "latin1"`, ClientEncodingLatin1, false},
		{"", ClientEncodingRaw, false},
	} {
		writeFile(t, path, tc.source)
		current := holder.Load()
		next, err := current.Reload()
		if tc.reject {
			if err == nil || next != nil || holder.Load() != current {
				t.Fatalf("reload of %q did not reject the change and retain the snapshot", tc.source)
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			holder.Store(next)
		}
		if got := holder.Load().ClientEncoding(); got != tc.want {
			t.Fatalf("after reload of %q, encoding = %v, want %v", tc.source, got, tc.want)
		}
		if initial.ClientEncoding() != ClientEncodingRaw {
			t.Fatal("reload mutated the initial snapshot")
		}
	}
}

func TestValidateAcceptsClientEncoding(t *testing.T) {
	cfg, err := Load(writeCfg(t, `clientEncoding = "latin1"`))
	if err != nil {
		t.Fatal(err)
	}
	if got := Validate(cfg); len(got) != 0 {
		t.Fatalf("Validate = %+v, want no diagnostics", got)
	}
}
