#!/usr/bin/env python3
"""Generate formatDateEx cases in strftime_golden.txt using glibc's output from strftime_oracle.c.

Usage: gcc -O0 strftime_oracle.c -o strftime_oracle && python3 strftime_gen.py ./strftime_oracle | gzip -9 > strftime_golden.txt.gz
Each row contains the time zone, timestamp, Go-quoted format, strftime return value (0 on overflow), and quoted output, separated by tabs.
A fixed seed makes the output deterministic. The cases start at year 1000 because glibc 2.44 and 2.31 (Focal) differ earlier.
"""
import random, subprocess, sys

ZONES = ["America/Sao_Paulo", "Asia/Kolkata", "America/New_York", "UTC", "Pacific/Chatham", "Europe/London"]
TIMES = [1763823785, 946684800, 951825600, 1709251199, 1609459199, 1609632000, 1735516800, 1767225600,
         1798761600, 1546214400, 1451779200, 1741503600, 1762063200, 86400 + 1, 2147483647, 4294967295,
         32503680000, 253402300799, -30610224000 + 172800, 361000000000, 67767976233532799, 1767139200]
NULL_TIMES = [1 << 62, -(1 << 62), 67768036191676800 + 90000, -67768040609740800 - 90000, 9223372036854775807]
SPECS = "abcdeghjklmnprstuwxyzABCDFGHIMPRSTUVWXYZ%fiqovJKLNOQ+:"

def quote(b):
    out = ['"']
    for c in b:
        ch = chr(c)
        if ch == '"': out.append('\\"')
        elif ch == '\\': out.append('\\\\')
        elif 32 <= c < 127: out.append(ch)
        else: out.append('\\x%02x' % c)
    out.append('"')
    return ''.join(out)

def run(oracle, cases):
    inp = ''.join('%s\t%d\t%s\n' % (z, t, f.hex()) for z, t, f in cases)
    out = subprocess.run([oracle], input=inp.encode(), capture_output=True, check=True).stdout.decode().split('\n')
    return [tuple(l.split('\t')) for l in out[:len(cases)]]

def main():
    oracle = sys.argv[1]
    rng = random.Random(3777)
    cases = []
    T0 = TIMES[0]
    # 1) Every conversion with flags and field widths, one timestamp per time zone.
    for z in ZONES[:3]:
        for flag in ["", "_", "-", "0", "^", "#"]:
            for width in ["", "3", "12"]:
                for s in SPECS:
                    cases.append((z, T0, ("%" + flag + width + s).encode()))
    # 2) E and O modifiers.
    for z in ZONES[:2]:
        for mod in "EO":
            for flag in ["", "_", "-", "0", "^"]:
                for s in SPECS:
                    cases.append((z, T0, ("%" + flag + mod + s).encode()))
    # 3) Every conversion at all timestamps in all time zones.
    for z in ZONES:
        for t in TIMES:
            for s in "aAbBcCdDeFgGhHIjklmMnpPrRsStTuUVwWxXyYzZ%":
                if s == "s" and abs(t) > 1 << 40:
                    continue
                cases.append((z, t, ("%" + s).encode()))
            cases.append((z, t, b"%d %b %Y, %H:%M:%S"))
    # 4) Timestamps outside the range of struct tm.
    for z in ZONES[:3]:
        for t in NULL_TIMES:
            cases.append((z, t, b"%d %b %Y, %H:%M:%S"))
    # 5) Random formats.
    lits = list("abc XYZ019:,.-/()[]") + ["Hello", " at ", "\xe7\xe3", "%%"]
    for _ in range(1500):
        f = ""
        for _ in range(rng.randint(1, 5)):
            r = rng.random()
            if r < 0.25:
                f += rng.choice(lits)
            else:
                f += "%"
                for _ in range(rng.choice([0, 0, 0, 1, 1, 2])):
                    f += rng.choice("_-0^#")
                if rng.random() < 0.4:
                    f += str(rng.choice([1, 2, 3, 4, 5, 8, 10, 12, 20, 30]))
                if rng.random() < 0.12:
                    f += rng.choice("EO")
                if rng.random() < 0.97:
                    f += rng.choice(SPECS)
        z = rng.choice(ZONES)
        t = rng.choice(TIMES) if rng.random() < 0.4 else rng.randint(1, 4294967295)
        if "s" in f and abs(t) > 1 << 40:
            t = rng.randint(1, 4294967295)
        cases.append((z, t, f.encode("latin-1")))
    res = run(oracle, cases)
    for (z, t, f), (ret, hexout) in zip(cases, res):
        print("%s\t%d\t%s\t%s\t%s" % (z, t, quote(f), ret, quote(bytes.fromhex(hexout))))

main()
