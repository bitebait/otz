// Reads pairs of hexadecimal binary64 inputs and prints the input and result bits from glibc pow.
//   gcc -O2 pow_oracle.c -o pow_oracle -lm && python3 pow_gen.py ./pow_oracle | gzip -9 > pow_golden.txt.gz
#include <stdio.h>
#include <stdint.h>
#include <string.h>
#include <math.h>
int main(void) {
  unsigned long long xb, yb;
  while (scanf("%llx %llx", &xb, &yb) == 2) {
    double x, y; memcpy(&x, &xb, 8); memcpy(&y, &yb, 8);
    volatile double vx = x, vy = y;
    double r = pow(vx, vy);
    unsigned long long rb; memcpy(&rb, &r, 8);
    printf("%016llx %016llx %016llx\n", xb, yb, rb);
  }
  return 0;
}
