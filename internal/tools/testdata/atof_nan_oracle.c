// Generates atofOracle NaN payload results with glibc. Run gcc -O0 atof_nan_oracle.c -o nan && ./nan.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
int main(void){
  const char* c[]={"nan(0x1f)","nan(017)","nan(12ab)","nan(1_0)","nan(0b11)","nan(99999999999999999999)","nan(0x8000000000000)","nan(0x7ffffffffffff)","nan(0xfffffffffffff)","nan(0x1ffffffffffff)","-nan(5)","nan(0)","nan()","nan( 5)","nan(5 )","nan(08)"};
  for(size_t i=0;i<sizeof c/sizeof *c;i++){ double d=atof(c[i]); unsigned long long b; memcpy(&b,&d,8); printf("%-28s %016llx\n",c[i],b);} return 0;}
