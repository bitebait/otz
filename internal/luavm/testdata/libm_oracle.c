/* Computes Lua 5.1 math results using glibc and prints the name, input bits, and result bits in hex. */
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

static uint64_t s = 0x9E3779B97F4A7C15ULL;
static uint64_t rnd(void) { s ^= s >> 12; s ^= s << 25; s ^= s >> 27; return s * 0x2545F4914F6CDD1DULL; }
static double unif(double lo, double hi) { return lo + (hi - lo) * ((rnd() >> 11) * (1.0 / 9007199254740992.0)); }
static uint64_t bits(double d) { uint64_t u; memcpy(&u, &d, 8); return u; }

#define N 50000
#define UNARY(name, gen) do { \
	for (int i = 0; i < N; i++) { double x = (gen); printf(#name " %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(name(x))); } \
} while (0)

int main(void) {
	/* Sweep small integers and powers of ten through the single-argument functions. */
	for (int k = 0; k <= 1000; k++) {
		double x = k;
		printf("exp %016llx %016llx\n", (unsigned long long)bits(x / 50), (unsigned long long)bits(exp(x / 50)));
		printf("log %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(log(x)));
		printf("log10 %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(log10(x)));
		printf("sqrt %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(sqrt(x)));
		printf("sin %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(sin(x)));
		printf("cos %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(cos(x)));
		printf("tan %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(tan(x)));
	}
	for (int k = -10; k <= 22; k++) {
		double x = pow(10.0, k);
		printf("log10 %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(log10(x)));
	}
	UNARY(exp, unif(-30, 30));
	UNARY(log, exp(unif(-23, 23)));
	UNARY(log10, exp(unif(-23, 23)));
	UNARY(sqrt, exp(unif(-23, 23)));
	UNARY(sin, unif(-100, 100));
	UNARY(cos, unif(-100, 100));
	UNARY(tan, unif(-100, 100));
	UNARY(asin, unif(-1, 1));
	UNARY(acos, unif(-1, 1));
	UNARY(atan, unif(-100, 100));
	UNARY(sinh, unif(-20, 20));
	UNARY(cosh, unif(-20, 20));
	UNARY(tanh, unif(-20, 20));
	for (int i = 0; i < N; i++) {
		double x = unif(-1000, 1000), y = unif(-100, 100);
		printf("fmod %016llx %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(y), (unsigned long long)bits(fmod(x, y)));
		printf("atan2 %016llx %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(y), (unsigned long long)bits(atan2(x, y)));
	}
	for (int i = 0; i < 2000; i++) {
		double x = (double)(int)unif(-100000, 100000), y = (double)(int)unif(1, 1000);
		printf("fmod %016llx %016llx %016llx\n", (unsigned long long)bits(x), (unsigned long long)bits(y), (unsigned long long)bits(fmod(x, y)));
	}
	return 0;
}
