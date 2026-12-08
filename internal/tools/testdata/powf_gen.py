#!/usr/bin/env python3
"""Generate the PowfGlibc cases for powf_golden.txt.gz with powf_oracle.c, as "xbits ybits result" rows of 32-bit hex values.

Usage: gcc -O2 powf_oracle.c -o powf_oracle -lm && python3 powf_gen.py ./powf_oracle | gzip -9 > powf_golden.txt.gz
Pass a count as the second argument to generate only random float multipliers in [0.5, 5] and integer exponents from 0 to 300, matching
the getReqMana range for the scale check (POWF_SCALE_FILE). A fixed seed makes the output deterministic.
"""
import math, random, struct, subprocess, sys

def bits(x): return struct.unpack('<I', struct.pack('<f', x))[0]
def f32(x): return struct.unpack('<f', struct.pack('<f', x))[0]
def fb(b): return struct.unpack('<f', struct.pack('<I', b))[0]

rng = random.Random(3777)
cases = []
if len(sys.argv) > 2:
    cases = [(f32(rng.uniform(0.5, 5.0)), float(rng.randint(0, 300))) for _ in range(int(sys.argv[2]))]
else:
    mults = [f32(v) for v in (1.1, 1.2, 1.4, 1.5, 1.8, 2.0, 3.0, 4.0, 1.0)]
    for m in mults:                                       # getReqMana uses (float)(magLevel - 1) for levels 0 through 260 (0 wraps at 32 bits).
        cases.append((m, 4294967296.0))
        for ml in range(1, 261):
            cases.append((m, float(ml - 1)))
    for _ in range(40):
        m = f32(rng.uniform(0.5, 5.0))
        for n in range(0, 261, 5):
            cases.append((m, float(n)))
    for _ in range(3000):                                 # Random float bit patterns and values.
        r = rng.random()
        x = fb(rng.getrandbits(32)) if r < 0.3 else f32(math.exp(rng.uniform(-80, 80)) * rng.choice([1, 1, -1]))
        r = rng.random()
        y = fb(rng.getrandbits(32)) if r < 0.2 else (float(rng.randint(-200, 200)) if r < 0.6 else f32(rng.uniform(-40, 40)))
        cases.append((x, y))
    special = [0.0, -0.0, 1.0, -1.0, math.inf, -math.inf, math.nan, fb(1), fb(0x007fffff), fb(0x00800000), fb(0x7f7fffff), 0.5, 2.0, 3.0,
               -2.0, -3.0, 0.1, 1e-40, 1e30, -1e30, 1e-30, 0.99999994, 1.0000001, 2.0 ** 23, 2.0 ** 24 + 2, 2.0 ** 31, 2.0 ** 32, 1.5, -1.5,
               0.25, -0.25, 1e-10, 2.0 ** -25, 2.0 ** -26, 126.0, 127.0, 128.0, -126.0, -149.0, -150.0]
    special = [f32(v) if not (isinstance(v, float) and (math.isinf(v) or math.isnan(v))) else v for v in special]
    for x in special:
        for y in special:
            cases.append((x, y))
    for _ in range(1500):                                 # Near float overflow and underflow.
        x = f32(rng.uniform(1.0001, 10.0)) * rng.choice([1, 1, -1])
        e = rng.choice([rng.uniform(120, 130), rng.uniform(-155, -140), rng.uniform(127.9, 128.1), rng.uniform(-150.5, -148.5)])
        y = f32(e / math.log2(abs(x)))
        if rng.random() < 0.5:
            y = float(round(y))
        cases.append((x, y))

inp = ''.join('%08x %08x\n' % (bits(x), bits(y)) for x, y in cases)
out = subprocess.run([sys.argv[1]], input=inp.encode(), capture_output=True, check=True).stdout.decode()
sys.stdout.write(out)
