// SPDX-License-Identifier: GPL-3.0-or-later
// Complements the math oracle with binary64 boundary cases.

#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

static unsigned long long bits(double x) {
	uint64_t u;
	memcpy(&u, &x, sizeof u);
	return (unsigned long long)u;
}

static void emit(uint64_t u) {
	double x;
	memcpy(&x, &u, sizeof x);
	printf("asin %016llx %016llx\n", (unsigned long long)u, bits(asin(x)));
	printf("acos %016llx %016llx\n", (unsigned long long)u, bits(acos(x)));
}

int main(void) {
	const uint64_t one = UINT64_C(0x3ff0000000000000);
	const uint64_t sign = UINT64_C(0x8000000000000000);
	for (uint64_t i = 0; i < 20000; i++) {
		emit(one - i);
		emit(sign | (one - i));
	}
	for (uint64_t i = 0; i <= 16; i++) {
		emit(one + i);
		emit(sign | (one + i));
		emit(i);
		emit(sign | i);
	}
	emit(UINT64_C(0x7ff0000000000000));
	emit(UINT64_C(0xfff0000000000000));
	emit(UINT64_C(0x7ff8000000000000));

	uint64_t s = UINT64_C(0x9e3779b97f4a7c15);
	for (int i = 0; i < 200000; i++) {
		s ^= s >> 12;
		s ^= s << 25;
		s ^= s >> 27;
		emit((s * UINT64_C(0x2545f4914f6cdd1d)) & UINT64_C(0xbfffffffffffffff));
	}
	return 0;
}
