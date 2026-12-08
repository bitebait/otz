// Builds digest fixtures with OpenSSL. Save the output to refresh the expected hashes.
//   gcc -O0 encrypt_oracle.c -o enc -lcrypto && ./enc
// Each digest row contains the input index and uppercase hexadecimal MD5, SHA-1, SHA-256, and SHA-512.
// The final U row records the uppercase mapping for all 256 byte values.
// Cross-checked against md5sum, sha1sum, sha256sum, and sha512sum.
// Write uppercase digits without overlapping the output buffer.
#include <stdio.h>
#include <string.h>
#include <stdint.h>
#include <openssl/md5.h>
#include <openssl/sha.h>

static char upchar(char character)
{
	if((character >= 97 && character <= 122) || (character <= -1 && character >= -32))
		character -= 32;

	return character;
}

static void hex(const uint8_t* md, int n) { for (int i = 0; i < n; i++) printf("%.2X", md[i]); }

int main(void) {
  static char big[1001];
  memset(big, 'a', 1000); big[1000] = 0;
  struct { const char* d; size_t n; } in[] = {
    {"", 0},
    {"1", 1},
    {"abc", 3},
    {"The quick brown fox jumps over the lazy dog", 43},
    {"senha\xe7\xe3o\xff\xf7", 10},
    {"a\0b", 3},
    {"abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq", 56},
    {big, 1000},
  };
  for (size_t i = 0; i < sizeof in / sizeof *in; i++) {
    uint8_t md[64];
    MD5_CTX m; MD5_Init(&m); MD5_Update(&m, in[i].d, in[i].n); MD5_Final(md, &m);
    printf("%zu ", i); hex(md, MD5_DIGEST_LENGTH);
    SHA_CTX s1; SHA1_Init(&s1); SHA1_Update(&s1, in[i].d, in[i].n); SHA1_Final(md, &s1);
    printf(" "); hex(md, SHA_DIGEST_LENGTH);
    SHA256_CTX s2; SHA256_Init(&s2); SHA256_Update(&s2, in[i].d, in[i].n); SHA256_Final(md, &s2);
    printf(" "); hex(md, SHA256_DIGEST_LENGTH);
    SHA512_CTX s5; SHA512_Init(&s5); SHA512_Update(&s5, in[i].d, in[i].n); SHA512_Final(md, &s5);
    printf(" "); hex(md, SHA512_DIGEST_LENGTH);
    printf("\n");
  }
  printf("U ");
  for (int c = 0; c < 256; c++) printf("%.2X", (uint8_t)upchar((char)c));
  printf("\n");
  return 0;
}
