// Prints glibc atof results in the C locale. Run gcc -O0 atof_oracle.c -o atof -lm && ./atof.
// The index and hexadecimal IEEE-754 bits populate the atofOracle table.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <math.h>
int main(void){
  const char* cases[] = {
    "0x1p3","0X1.8p1","0x10","0xff","0xFFp-4","0x.8","0x1.","0x","0xg","0x.p1","0x1p","0x1p+","0x1p+2","-0x1.8p1","+0x2","  0x10 ",
    "inf","INF","Inf","-inf","+inf","infinity","INFINITY","infinit","infx","in","-infinity",
    "nan","NAN","-nan","nan(123)","nan(abc_9)","nan(","nan(!)","nancy","+nan",
    "1.5","  -2.5e3x",".5","5.","1e5","1e","1E+","1e+3",".","-",".e3","1e400","-1e400","1e-400","0x1p2000","0x1p-2000","0x1.fffffffffffffp1023","0x1.fffffffffffff8p1023",
    "0x123456789abcdef0123","0x0.0000000000001p-1022","","abc","\t\n 7","1_0","1,5","0b1","00x10","0x0x1","1.7976931348623157e308","4.9e-324","2.2250738585072014e-308",
    "1.5e2x","  -2.25","3.","1e-2"
  };
  for (size_t i=0;i<sizeof(cases)/sizeof(*cases);i++){
    double d = atof(cases[i]);
    unsigned long long b; memcpy(&b,&d,8);
    printf("%zu\t%016llx\n", i, b);
  }
  return 0;
}
