#!/usr/bin/env python3
"""Gera as linhas "xbits ybits resultado" de pow_golden.txt.gz (casos de PowGlibc) com o oráculo pow_oracle.c.

Uso: gcc -O2 pow_oracle.c -o pow_oracle -lm && python3 pow_gen.py ./pow_oracle | gzip -9 > pow_golden.txt.gz
Com um segundo argumento (quantidade) gera só casos aleatórios, para a checagem em escala (POW_SCALE_FILE); com "f32" como
terceiro, só multiplicadores float aleatórios em [0.5, 5] e expoentes inteiros -1..250 (o regime de getReqSkillTries).
Determinístico (semente fixa).
"""
import math, random, struct, subprocess, sys

def bits(x): return struct.unpack('<Q', struct.pack('<d', x))[0]
def dbl(b): return struct.unpack('<d', struct.pack('<Q', b))[0]
def f32(x): return struct.unpack('<f', struct.pack('<f', x))[0]

rng = random.Random(3777)
cases = []

def rand_cases(n):
    out = []
    for _ in range(n):
        r = rng.random()
        if r < 0.5:
            x = math.exp(rng.uniform(-690, 690)) * rng.choice([1, 1, 1, -1])
        elif r < 0.75:
            x = rng.uniform(0.5, 4.0)
        else:
            x = dbl(rng.getrandbits(64))
        r = rng.random()
        if r < 0.4:
            y = float(rng.randint(-300, 300))
        elif r < 0.7:
            y = rng.uniform(-50, 50)
        elif r < 0.85:
            y = rng.uniform(-1100, 1100)
        else:
            y = dbl(rng.getrandbits(64))
        out.append((x, y))
    return out

if len(sys.argv) > 3 and sys.argv[3] == "f32":
    cases = [(f32(rng.uniform(0.5, 5.0)), float(rng.randint(-1, 250))) for _ in range(int(sys.argv[2]))]
elif len(sys.argv) > 2:
    cases = rand_cases(int(sys.argv[2]))
else:
    mults = [f32(v) for v in (1.1, 1.2, 1.4, 1.5, 1.8, 2.0, 3.0, 4.0, 1.0)]
    for m in mults:                                     # Datapack multipliers with integer exponents from -1 through 220.
        for n in range(-1, 221):
            cases.append((m, float(n)))
    for _ in range(25):                                 # Additional float multipliers with integer exponents.
        m = f32(rng.uniform(0.5, 5.0))
        for n in range(0, 201, 7):
            cases.append((m, float(n)))
    cases += rand_cases(1500)
    special = [0.0, -0.0, 1.0, -1.0, math.inf, -math.inf, math.nan, dbl(1), dbl(0x000fffffffffffff), 2.2250738585072014e-308,
               1.7976931348623157e308, 0.5, 2.0, 3.0, -2.0, -3.0, 0.1, 1e-310, 1e300, -1e300, 1e-300, 0.999999999999, 1.000000000001,
               2.0 ** 52, 2.0 ** 53 + 2, 2.0 ** 63, 2.0 ** 64, 1e18, 1.5, -1.5, 0.25, -0.25, 1e-20, 1e-65, 2.0 ** -66]
    for x in special:
        for y in special:
            cases.append((x, y))
    for _ in range(600):                                # Sample near overflow and underflow.
        x = rng.uniform(1.0001, 10.0) * rng.choice([1, 1, -1])
        e = rng.choice([rng.uniform(1000, 1100), rng.uniform(-1100, -1000), rng.uniform(1020, 1030), rng.uniform(-1080, -1070)])
        y = e / math.log2(abs(x))
        if rng.random() < 0.5:
            y = float(round(y))
        cases.append((x, y))

inp = ''.join('%016x %016x\n' % (bits(x), bits(y)) for x, y in cases)
out = subprocess.run([sys.argv[1]], input=inp.encode(), capture_output=True, check=True).stdout.decode()
sys.stdout.write(out)
