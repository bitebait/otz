// Generates time formats with localtime and strftime using a 25-byte output buffer.
// Zero the output buffer first. Read tab-separated time zone, timestamp, and hexadecimal format from stdin.
// Print the return value and hexadecimal buffer separated by a tab. A zero return marks overflow for these cases.
//   gcc -O0 strftime_oracle.c -o strftime_oracle && python3 strftime_gen.py ./strftime_oracle | gzip -9 > strftime_golden.txt.gz
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include <time.h>

static int unhex(const char* h, char* out, int max) {
  int n = 0;
  for (; h[0] && h[1] && h[0] != '\n' && n < max - 1; h += 2) {
    unsigned v; sscanf(h, "%2x", &v); out[n++] = (char)v;
  }
  out[n] = 0;
  return n;
}

int main(void) {
  char line[4096];
  while (fgets(line, sizeof line, stdin)) {
    char* zone = strtok(line, "\t");
    char* tm_s = strtok(NULL, "\t");
    char* fmt_h = strtok(NULL, "\t\n");
    char fmt[2048];
    unhex(fmt_h ? fmt_h : "", fmt, sizeof fmt);
    setenv("TZ", zone, 1);
    tzset();
    time_t _time = (time_t)strtoll(tm_s, NULL, 10);
    const struct tm* tms = localtime(&_time);
    char buffer[100];
    memset(buffer, 0, sizeof buffer);
    size_t ret = 0;
    if (tms) ret = strftime(buffer, 25, fmt, tms);
    else sprintf(buffer, "UNIX Time: %d", (int32_t)_time);
    printf("%zu\t", ret);
    for (const unsigned char* p = (const unsigned char*)buffer; *p; p++) printf("%02x", *p);
    printf("\n");
  }
  return 0;
}
