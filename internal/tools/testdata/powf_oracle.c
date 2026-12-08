// Reads pairs of hexadecimal binary32 inputs and prints the input and result bits from glibc powf.
//   gcc -O2 powf_oracle.c -o powf_oracle -lm && python3 powf_gen.py ./powf_oracle | gzip -9 > powf_golden.txt.gz
#include <stdio.h>
#include <stdint.h>
#include <string.h>
#include <math.h>
int main(void) {
  unsigned xb, yb;
  while (scanf("%x %x", &xb, &yb) == 2) {
    float x, y; memcpy(&x, &xb, 4); memcpy(&y, &yb, 4);
    volatile float vx = x, vy = y;
    float r = powf(vx, vy);
    unsigned rb; memcpy(&rb, &r, 4);
    printf("%08x %08x %08x\n", xb, yb, rb);
  }
  return 0;
}
