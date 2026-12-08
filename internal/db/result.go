// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"bytes"
	"database/sql"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// bufferedResult owns all rows so callers can release the connection.
type bufferedResult struct {
	name   string
	log    *slog.Logger
	cols   map[string]int
	names  []string // Narrow results use a linear column lookup.
	rows   [][]any
	first  [1][]any // The first row avoids a separate row-slice allocation.
	pos    int
	closed bool
}

// readResult closes rows and returns nil when no rows match.
func readResult(rows *sql.Rows, name string, log *slog.Logger) (*bufferedResult, error) {
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if !rows.Next() {
		return nil, rows.Err()
	}
	r := &bufferedResult{name: name, log: log}
	r.rows = r.first[:0]
	if len(names) <= 4 {
		r.names = slices.Clone(names)
	} else {
		r.cols = make(map[string]int, len(names))
		for i, n := range names {
			r.cols[n] = i // The last duplicate column name wins, as in the C++ map.
		}
	}
	var smallScan [16]any
	ptrs := smallScan[:]
	if len(names) > len(ptrs) {
		ptrs = make([]any, len(names))
	}
	ptrs = ptrs[:len(names)]
	for {
		vals := make([]any, len(names))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		r.rows = append(r.rows, vals)
		if !rows.Next() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return r, nil
}

// Next advances from the current buffered row and reports whether another row is available.
func (r *bufferedResult) Next() bool {
	if r.closed || r.pos+1 >= len(r.rows) {
		r.pos = len(r.rows)
		return false
	}
	r.pos++
	return true
}

func (r *bufferedResult) cell(col, fn string) (any, bool) {
	var i int
	var ok bool
	if r.cols != nil {
		i, ok = r.cols[col]
	} else {
		for j := len(r.names) - 1; j >= 0; j-- {
			if r.names[j] == col {
				i, ok = j, true
				break
			}
		}
	}
	if !ok {
		r.log.Error("Error during " + fn + "(" + col + ").")
		return nil, false
	}
	if r.closed || r.pos >= len(r.rows) {
		return nil, false
	}
	return r.rows[r.pos][i], true
}

// Int reads a column as a signed integer using the driver's conversion rules.
func (r *bufferedResult) Int(col string) int64 {
	v, ok := r.cell(col, "getDataLong")
	if !ok {
		return 0
	}
	return toInt64(v)
}

// String reads a column as text up to the first NUL to match the legacy accessor.
func (r *bufferedResult) String(col string) string {
	v, ok := r.cell(col, "getDataString")
	if !ok {
		return ""
	}
	// Both original drivers construct std::string from a NUL-terminated char*.
	if data, ok := v.([]byte); ok {
		if end := bytes.IndexByte(data, 0); end >= 0 {
			data = data[:end]
		}
		return string(data)
	}
	text, _, _ := strings.Cut(r.toString(v), "\x00")
	return text
}

// Blob returns a copy of a column's bytes so callers can retain the value after closing the result.
func (r *bufferedResult) Blob(col string) []byte {
	v, ok := r.cell(col, "getDataStream")
	if !ok {
		return nil
	}
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		// SQLite can represent an empty BLOB as a typed nil slice.
		return append([]byte{}, x...)
	}
	return []byte(r.toString(v))
}

// Close releases the buffered rows and reports repeated closes to the log.
func (r *bufferedResult) Close() {
	if r.closed {
		r.log.Error("[Critical - " + r.name + "::free] Trying to free already freed result!!!")
		return
	}
	r.closed = true
	r.rows, r.cols, r.names, r.first[0] = nil, nil, nil, nil
}

// toInt64 follows sqlite3_column_int64 and MySQL's atoll conversion.
func toInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case uint64:
		if x > math.MaxInt64 {
			return math.MaxInt64
		}
		return int64(x)
	case float64:
		switch {
		case x != x:
			return 0
		case x >= math.MaxInt64:
			return math.MaxInt64
		case x <= math.MinInt64:
			return math.MinInt64
		}
		return int64(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case []byte:
		return atoll(x)
	case string:
		return atoll(x)
	}
	return 0
}

func (r *bufferedResult) toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		if r.name == (sqliteDialect{}).resultName() {
			return sqliteRealText(x)
		}
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatFloat(x, 'f', 1, 64)
		}
		return strconv.FormatFloat(x, 'g', 15, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case time.Time:
		return x.Format("2006-01-02 15:04:05")
	}
	return ""
}

// atoll reads the signed decimal prefix and saturates on overflow.
func sqliteRealText(v float64) string {
	// Use SQLite's numeric rendering and its default floating-point precision.
	const format = "%!.17g\x00"
	const bufferSize = 32
	const argSize = 8
	const scratchSize = bufferSize + argSize + len(format)
	tls := libc.NewTLS()
	defer tls.Close()
	buffer := tls.Alloc(scratchSize)
	defer tls.Free(scratchSize)
	arg := buffer + bufferSize
	formatPtr := arg + argSize
	copy(libc.GoBytes(formatPtr, len(format)), format)
	sqlite3.Xsqlite3_snprintf(tls, bufferSize, buffer, formatPtr, libc.VaList(arg, v))
	return libc.GoString(buffer)
}

func atoll[T ~string | ~[]byte](s T) int64 {
	i := 0
	for i < len(s) && (s[i] == ' ' || (s[i] >= '\t' && s[i] <= '\r')) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	var n uint64
	over := false
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := uint64(s[i] - '0')
		if n > (math.MaxUint64-d)/10 {
			over = true
			continue
		}
		n = n*10 + d
	}
	if neg {
		if over || n > 1<<63 {
			return math.MinInt64
		}
		return -int64(n)
	}
	if over || n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n)
}
