#!/bin/sh
# The getReason/getAction oracle compiles lines 1321-1419 of reference/3777/src/tools.cpp as-is with the ViolationAction_t
# enum from enums.h and prints "r<TAB>id<TAB>text" and "a<TAB>id<TAB>ip<TAB>text". This script generated the table in ../reasons_test.go.
# Usage: sh reasons_oracle.sh <working directory>
set -e
SRC=$(dirname "$0")/../../../reference/3777/src
W=${1:?diretório de trabalho}
{
  echo '#include <string>'
  echo '#include <cstdio>'
  echo '#include <stdint.h>'
  sed -n '/^enum ViolationAction_t/,/^};/p' "$SRC/enums.h"
  sed -n '/^std::string getReason(int32_t reasonId)/,/^std::string getAction/p' "$SRC/tools.cpp" | sed '$d'
  sed -n '/^std::string getAction(ViolationAction_t actionId, bool ipBanishment)/,/^}/p' "$SRC/tools.cpp"
  cat <<'EOT'
int main() {
  for (int32_t id = -2; id <= 24; id++) printf("r\t%d\t%s\n", id, getReason(id).c_str());
  for (int a = -1; a <= 13; a++) for (int ip = 0; ip < 2; ip++)
    printf("a\t%d\t%d\t%s\n", a, ip, getAction((ViolationAction_t)a, ip != 0).c_str());
  return 0;
}
EOT
} > "$W/reasons.cpp"
g++ -O0 -w -o "$W/reasons" "$W/reasons.cpp"
"$W/reasons"
