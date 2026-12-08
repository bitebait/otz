// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"bufio"
	"compress/gzip"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

func checkPowFile(t *testing.T, r io.Reader, minCases int) {
	t.Helper()
	sc := bufio.NewScanner(r)
	n, bad := 0, 0
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 {
			t.Fatalf("invalid line: %q", sc.Text())
		}
		xb, _ := strconv.ParseUint(f[0], 16, 64)
		yb, _ := strconv.ParseUint(f[1], 16, 64)
		wb, _ := strconv.ParseUint(f[2], 16, 64)
		x, y, want := math.Float64frombits(xb), math.Float64frombits(yb), math.Float64frombits(wb)
		got := PowGlibc(x, y)
		n++
		if got == want && math.Signbit(got) == math.Signbit(want) || math.IsNaN(got) && math.IsNaN(want) {
			continue
		}
		bad++
		if bad <= 10 {
			t.Errorf("PowGlibc(%v [%016x], %v [%016x]) = %v [%016x], libm %v [%016x]", x, xb, y, yb, got, math.Float64bits(got), want, wb)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n < minCases {
		t.Errorf("only %d cases", n)
	}
	if bad > 0 {
		t.Errorf("%d of %d cases differ from libm", bad, n)
	}
}

func TestPowGlibcMatchesLibm(t *testing.T) {
	f, err := os.Open("testdata/pow_golden.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	checkPowFile(t, zr, 6000)
}

func TestPowGlibcScale(t *testing.T) {
	path := os.Getenv("POW_SCALE_FILE")
	if path == "" {
		t.Skip("POW_SCALE_FILE is unset")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	checkPowFile(t, f, 1000000)
}

func checkPowfFile(t *testing.T, r io.Reader, minCases int) {
	t.Helper()
	sc := bufio.NewScanner(r)
	n, bad := 0, 0
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 {
			t.Fatalf("invalid line: %q", sc.Text())
		}
		xb, _ := strconv.ParseUint(f[0], 16, 32)
		yb, _ := strconv.ParseUint(f[1], 16, 32)
		wb, _ := strconv.ParseUint(f[2], 16, 32)
		x, y, want := math.Float32frombits(uint32(xb)), math.Float32frombits(uint32(yb)), math.Float32frombits(uint32(wb))
		got := PowfGlibc(x, y)
		n++
		if got == want && math.Signbit(float64(got)) == math.Signbit(float64(want)) || got != got && want != want {
			continue
		}
		bad++
		if bad <= 10 {
			t.Errorf("PowfGlibc(%v [%08x], %v [%08x]) = %v [%08x], libm %v [%08x]", x, xb, y, yb, got, math.Float32bits(got), want, wb)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n < minCases {
		t.Errorf("only %d cases", n)
	}
	if bad > 0 {
		t.Errorf("%d of %d cases differ from libm", bad, n)
	}
}

func TestPowfGlibcMatchesLibm(t *testing.T) {
	f, err := os.Open("testdata/powf_golden.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	checkPowfFile(t, zr, 10000)
}

func TestPowfGlibcScale(t *testing.T) {
	path := os.Getenv("POWF_SCALE_FILE")
	if path == "" {
		t.Skip("POWF_SCALE_FILE is unset")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	checkPowfFile(t, f, 1000000)
}
