// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"bufio"
	"compress/gzip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func withZone(t *testing.T, name string) {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("zone %s unavailable: %v", name, err)
	}
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
}

func TestStrftimeEarlyYears(t *testing.T) {
	withZone(t, "UTC")
	for _, tt := range []struct {
		year         int
		format, want string
	}{
		{1, "%Y|%y|%C|%04Y|%02C", "1|01|0|0001|00"},
		{1, "%F|%G|%g", "1-01-02|1|01"},
		{99, "%C|%2C|%_2C|%-2C", "0|00| 0| 0"},
		{999, "%Y|%y|%C|%04Y|%02C", "999|99|9|0999|09"},
		{1000, "%F|%y|%C", "1000-01-02|00|10"},
		{2026, "%Y|%y|%C|%04Y|%02C", "2026|26|20|2026|20"},
	} {
		unix := time.Date(tt.year, time.January, 2, 0, 0, 0, 0, time.UTC).Unix()
		if got := FormatDateEx(unix, tt.format, time.Time{}); got != tt.want {
			t.Errorf("year %d, format %q: %q, expected %q", tt.year, tt.format, got, tt.want)
		}
	}
}

func TestStrftimeMatchesGlibc(t *testing.T) {
	f, err := os.Open("testdata/strftime_golden.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	locs := map[string]*time.Location{}
	old := time.Local
	defer func() { time.Local = old }()

	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	n, overflow, bad := 0, 0, 0
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 5 {
			t.Fatalf("invalid line: %q", sc.Text())
		}
		zone := parts[0]
		unix, _ := strconv.ParseInt(parts[1], 10, 64)
		format, err1 := strconv.Unquote(parts[2])
		ret, _ := strconv.Atoi(parts[3])
		want, err2 := strconv.Unquote(parts[4])
		if err1 != nil || err2 != nil {
			t.Fatalf("aspas: %q", sc.Text())
		}
		loc, ok := locs[zone]
		if !ok {
			if loc, err = time.LoadLocation(zone); err != nil {
				t.Skipf("zone %s unavailable: %v", zone, err)
			}
			locs[zone] = loc
		}
		time.Local = loc
		n++
		if got := FormatDateEx(unix, format, time.Time{}); got != want {
			bad++
			if bad <= 25 {
				t.Errorf("%s %d %q:\n got  %q\n want %q", zone, unix, format, got, want)
			}
			continue
		}
		if tm, ok := localtime(unix); ok && want != "" {
			_, fit := strftime(format, dateBufferSize, tm)
			if fit != (ret != 0) {
				t.Errorf("%s %d %q: fit=%v, strftime returned %d", zone, unix, format, fit, ret)
			}
			if ret == 0 {
				overflow++
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 10000 || overflow < 100 {
		t.Errorf("small golden extra: %d cases, %d overflows", n, overflow)
	}
	if bad > 0 {
		t.Errorf("%d of %d cases differ from glibc", bad, n)
	}
}

func FuzzDateFormat(f *testing.F) {
	for _, format := range []string{"%F %T", "%% %Y %z", "%20j", "%Q", "%99999999999999Y", "%"} {
		f.Add(format, int64(0))
	}
	now := time.Date(2024, 2, 29, 12, 34, 56, 0, time.UTC)
	f.Fuzz(func(t *testing.T, format string, unix int64) {
		if len(format) > 512 {
			t.Skip()
		}
		got := FormatDateEx(unix, format, now)
		if got != FormatDateEx(unix, format, now) || len(got) >= dateBufferSize {
			t.Fatalf("unstable or oversized date: %q", got)
		}
		want := now.Local().Format("2006-01-02 15:04:05")
		if got := FormatDateEx(0, "%F %T", now); got != want {
			t.Fatalf("known date = %q, want %q", got, want)
		}
	})
}
