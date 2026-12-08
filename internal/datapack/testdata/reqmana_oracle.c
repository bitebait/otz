// Generates reqManaOracle in ../datapack_vocations_groups_outfits_test.go.
// Run: gcc -O0 reqmana_oracle.c -o mana -lm && ./mana
// Columns: multiplier, magic level, value, value converted to uint32_t.
#include <stdio.h>
#include <stdint.h>
#include <math.h>
int main(void){
  float ms[]={1.1f,1.4f,1.6f,3.0f,4.0f};
  uint32_t mls[]={1,2,5,10,15,20,25,30,40,60};
  for(int i=0;i<5;i++) for(int j=0;j<10;j++){
    float v = 1600 * powf(ms[i], (float)(mls[j]-1));
    if (v >= 1.8e19f) continue;
    uint64_t full=(uint64_t)v; uint32_t t=(uint32_t)full;
    printf("%.1f %u %llu %u\n", ms[i], mls[j], (unsigned long long)full, t);
  }
  return 0;}
