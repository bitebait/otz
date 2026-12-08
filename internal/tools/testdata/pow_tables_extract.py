#!/usr/bin/env python3
"""Extract the pow() and powf() tables from glibc's libm into ../pow_tables.go.

Usage: python3 -I pow_tables_extract.py /usr/lib/libm.so.6 > ../pow_tables.go
The extractor identifies structures by their contents. __pow_log_data starts with ln2hi, ln2lo, and a -0.5 coefficient.
__exp_data starts with invln2N and negln2hiN, and __exp_data.tab starts with 0, 1.0, and 0x3c9b3b4f1a88bf6e.
__powf_log2_data holds 16 {invc, logc} pairs and 5 coefficients. __exp2f_data holds tab[32], shift_scaled, and 3 coefficients.
glibc 2.44 adds exp10_poly fields between the header and the table. The table contents match glibc 2.31.
"""
import struct, sys

d = open(sys.argv[1], 'rb').read()

def find_one(pat, what):
    i = d.find(pat)
    if i < 0 or d.find(pat, i + 1) >= 0:
        sys.exit("not found, or found more than once: " + what)
    return i

def u64(off, n):
    return struct.unpack('<%dQ' % n, d[off:off + 8 * n])

def dbl(x):
    return struct.pack('<d', float.fromhex(x))

# __pow_log_data: ln2hi, ln2lo, poly[7] (starts with -0.5), tab[128]{invc, pad, logc, logctail}
pl = None
i = 0
while True:
    i = d.find(struct.pack('<2Q', 0x3fe62e42fefa3800, 0x3d2ef35793c76730), i)
    if i < 0:
        break
    if u64(i + 16, 1)[0] == 0xbfe0000000000000 and u64(i + 24, 1)[0] == 0xbfe5555555555560:
        pl = i
        break
    i += 1
if pl is None:
    sys.exit("did not find __pow_log_data")
log_head = u64(pl, 9)
log_tab = u64(pl + 72, 512)
assert all(log_tab[k * 4 + 1] == 0 for k in range(128)), "log table pad should be 0"

# __exp_data: invln2N, negln2hiN, negln2loN, poly[4], shift, exp2_shift, exp2_poly[5]
eh = find_one(struct.pack('<d', float.fromhex('0x1.71547652b82fep0') * 128) + dbl('-0x1.62e42fefa0000p-8'), "exp_data")
exp_head = u64(eh, 14)
assert exp_head[7] == struct.unpack('<Q', dbl('0x1.8p52'))[0], "shift"
# __exp_data.tab holds 2*128 uint64 values, starting with 0, 0x3ff0000000000000, 0x3c9b3b4f1a88bf6e, 0x3feff63da9fb3335.
t = find_one(struct.pack('<2Q', 0x3c9b3b4f1a88bf6e, 0x3feff63da9fb3335), "exp_data.tab") - 16
exp_tab = u64(t, 256)
assert exp_tab[0] == 0 and exp_tab[1] == 0x3ff0000000000000

# __powf_log2_data holds tab[16]{invc, logc} followed by poly[5]. The first pair is invc = 0x1.661ec79f8f3bep+0, logc = -0x1.efec65b963019p-2.
pf = None
i = 0
pat = dbl('0x1.661ec79f8f3bep+0') + dbl('-0x1.efec65b963019p-2')
while True:
    i = d.find(pat, i)
    if i < 0:
        break
    if d[i + 0x100:i + 0x108] == dbl('0x1.27616c9496e0bp-2'):   # poly[0] distinguishes the log2f table from the logf table.
        pf = i
        break
    i += 1
if pf is None:
    sys.exit("did not find powf_log2_data")
powf_log = u64(pf, 32)
powf_poly = u64(pf + 0x100, 5)
assert powf_poly[4] == struct.unpack('<Q', dbl('0x1.71547652ab82bp+0'))[0], "log2f poly"

# __exp2f_data holds tab[32] (starting with 1.0 and 0x3fefd9b0d3158574), shift_scaled, and poly[3].
ef = find_one(struct.pack('<2Q', 0x3ff0000000000000, 0x3fefd9b0d3158574), "exp2f_data")
exp2f_tab = u64(ef, 32)
exp2f_head = u64(ef + 0x100, 4)
assert exp2f_head[0] == struct.unpack('<Q', dbl('0x1.8p47'))[0], "shift_scaled"

def lit(name, vals, per):
    s = 'var %s = [...]uint64{\n' % name
    for k in range(0, len(vals), per):
        s += '\t' + ', '.join('0x%016x' % v for v in vals[k:k + per]) + ',\n'
    return s + '}\n'

print('''// SPDX-License-Identifier: GPL-3.0-or-later

// Port of glibc sysdeps/ieee754/dbl-64/e_pow_log_data.c (__pow_log_data), e_exp_data.c (__exp_data), flt-32/e_powf_log2_data.c and
// e_exp2f_data.c,
// derived from the ARM optimized routines (Copyright (c) 2018, Arm Limited); LGPL-2.1+, compatible with this project's GPLv3+.
//
// pow() tables as IEEE-754 bits, read from glibc libm by testdata/pow_tables_extract.py (do not edit by hand):
// TestPowGlibcMatchesLibm checks the result against libm.

package tools

// powLogTableBits is POW_LOG_TABLE_BITS (N = 128 subintervals); expTableBits is EXP_TABLE_BITS.
const (
	powLogTableBits = 7
	expTableBits    = 7
)

// powLogHead holds ln2hi, ln2lo and the 7 coefficients of __pow_log_data.poly (double bits).''')
print(lit('powLogHead', log_head, 3))
print('// powLogTab is __pow_log_data.tab: 128 entries {invc, pad, logc, logctail}, double bits.')
print(lit('powLogTab', log_tab, 4))
print('// expHead holds invln2N, negln2hiN, negln2loN, poly[4], shift, exp2_shift and exp2_poly[5] of __exp_data (double bits).')
print(lit('expHead', exp_head, 3))
print('// expTab is __exp_data.tab: 256 values (tail and scale bits of 2^(k/N)).')
print(lit('expTab', exp_tab, 4).rstrip('\n'))
print()
print('// powfLogTab is __powf_log2_data.tab: 16 pairs {invc, logc} (double bits); powfLogPoly holds the 5 coefficients.')
print(lit('powfLogTab', powf_log, 2))
print(lit('powfLogPoly', powf_poly, 5).rstrip('\n'))
print()
print('// exp2fTab is __exp2f_data.tab (32 values); exp2fHead holds shift_scaled and the 3 poly coefficients (double bits).')
print(lit('exp2fTab', exp2f_tab, 4))
print(lit('exp2fHead', exp2f_head, 4).rstrip('\n'))
