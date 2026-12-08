// ConfigManager::reload oracle (reference/3777/src/configmanager.cpp:337-351).
// Recalculates house prices and rents after housePriceEachSquare changes.
// Uses the original C++ types: uint32_t for tiles, price and rent, int32_t for
// m_confNumber, and bool for flags.
// Run: gcc -std=c99 -O2 houseprice_oracle.c -o hp && ./hp > houseprice.txt
// Columns: tiles perSquare currentPrice currentRent rentAsPrice priceAsRent -> price rent
#include <stdio.h>
#include <stdint.h>
int main(void){
  uint32_t tilesV[]={0,1,7,100,65536,1048576};
  int32_t sqV[]={-1,0,1000,2147483647,(int32_t)0x80000000};
  uint32_t curV[]={0,5000,7000};
  for(int a=0;a<6;a++) for(int b=0;b<5;b++) for(int c=0;c<3;c++) for(int d=0;d<3;d++)
  for(int e=0;e<2;e++) for(int f=0;f<2;f++){
    uint32_t tiles=tilesV[a]; int32_t sq=sqV[b]; uint32_t curPrice=curV[c], curRent=curV[d];
    int rentAsPrice=e, priceAsRent=f;
    uint32_t price = tiles * sq;
    if(rentAsPrice){
      uint32_t rent = curRent;
      if(!priceAsRent && curPrice != rent) price = rent;
    }
    uint32_t newRent = curRent;
    if(priceAsRent) newRent = price;
    printf("%u %d %u %u %d %d %u %u\n", tiles, sq, curPrice, curRent, e, f, price, newRent);
  }
  return 0;}
