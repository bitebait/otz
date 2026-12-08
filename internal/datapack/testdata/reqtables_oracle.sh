#!/bin/sh
# Generate reqtables.txt on stdout from the original getReqSkillTries and getReqMana.
# Run: sh reqtables_oracle.sh <work directory> (requires g++ and python3).
# The caller removes the work directory.
# Extracts unchanged source from reference/3777/src: skills_t (enums.h);
# multiplier_t and private Vocation fields (vocation.h); and the relevant
# Vocation::reset initializers and the two methods (vocation.cpp).
# Builds with the original flags: g++ -std=c++11 -Ofast -DNDEBUG.
# Uses vocations.xml and the default vocation from Vocation::reset.
# Output records: V (inputs), S (skill tries, levels 10-200), M (mana, levels 0-200).
set -e
HERE=$(cd "$(dirname "$0")" && pwd)
SRC=$HERE/../../../reference/3777/src
W=${1:?diretório de trabalho}
mkdir -p "$W"
{
  cat <<'EOT'
#include <map>
#include <string>
#include <cmath>
#include <cstring>
#include <cstdio>
#include <cstdlib>
#include <stdint.h>
EOT
  sed -n '/^enum skills_t/,/^};/p' "$SRC/enums.h"
  sed -n '/^enum multiplier_t/,/^};/p' "$SRC/vocation.h"
  cat <<'EOT'
class Vocation
{
	public:
		void reset();
		void setSkillMultiplier(skills_t s, float v) {skillMultipliers[s] = v;}
		void setSkillBase(skills_t s, uint32_t v) {skillBase[s] = v;}
		void setMultiplier(multiplier_t m, float v) {formulaMultipliers[m] = v;}
		uint32_t getSkillBase(int s) const {return skillBase[s];}
		float getSkillMultiplier(int s) const {return skillMultipliers[s];}
		float getMultiplier(int m) const {return formulaMultipliers[m];}
EOT
  sed -n '/uint32_t getReqSkillTries(int32_t skill, int32_t level);/,/uint64_t getReqMana(uint32_t magLevel);/p' "$SRC/vocation.h" | sed 's/^/\t\t/'
  echo '	private:'
  sed -n '/typedef std::map<uint32_t, uint32_t> cacheMap;/,/cacheMap cacheMana;/p' "$SRC/vocation.h"
  sed -n '/uint32_t gain\[GAIN_LAST + 1\], gainTicks/,/float skillMultipliers/p' "$SRC/vocation.h" | sed 's/uint32_t gain\[GAIN_LAST + 1\], gainTicks\[GAIN_LAST + 1\], gainAmount\[GAIN_LAST + 1\], /uint32_t /'
  echo '};'
  echo 'void Vocation::reset()'
  echo '{'
  sed -n '/^	skillBase\[SKILL_SHIELD\] = 100;/,/^		formulaMultipliers\[i\] = 1.0f;/p' "$SRC/vocation.cpp"
  echo '}'
  sed -n '/^uint32_t Vocation::getReqSkillTries/,/^}/p' "$SRC/vocation.cpp"
  sed -n '/^uint64_t Vocation::getReqMana/,/^}/p' "$SRC/vocation.cpp"
  cat <<'EOT'
int main(int argc, char** argv)
{
	// Tab-separated XML values: id, mana, fist, club, sword, axe, dist, shield, fish, exp. A "-" means absent.
	char line[1024];
	while(fgets(line, sizeof line, stdin))
	{
		char* f[10]; int n = 0;
		for(char* p = strtok(line, "\t\n"); p && n < 10; p = strtok(NULL, "\t\n")) f[n++] = p;
		if(n != 10) return 1;
		Vocation voc; voc.reset();
		if(strcmp(f[1], "-")) voc.setMultiplier(MULTIPLIER_MANA, atof(f[1]));   // readXMLFloat: atof -> float
		const skills_t order[8] = {SKILL_FIST, SKILL_CLUB, SKILL_SWORD, SKILL_AXE, SKILL_DIST, SKILL_SHIELD, SKILL_FISH, SKILL__LEVEL};
		for(int i = 0; i < 8; i++) if(strcmp(f[2 + i], "-")) voc.setSkillMultiplier(order[i], atof(f[2 + i]));
		printf("V\t%s\t%s", f[0], f[1]);
		for(int i = 0; i < 8; i++) printf("\t%s", f[2 + i]);
		printf("\t%.9g\n", voc.getMultiplier(MULTIPLIER_MANA));
		for(int s = SKILL_FIRST; s <= SKILL_LAST; s++)
		{
			printf("S\t%s\t%d", f[0], s);
			for(int32_t level = 10; level <= 200; level++) printf(" %u", voc.getReqSkillTries(s, level));
			printf("\n");
		}
		printf("M\t%s", f[0]);
		for(uint32_t ml = 0; ml <= 200; ml++) printf(" %llu", (unsigned long long)voc.getReqMana(ml));
		printf("\n");
	}
	return 0;
}
EOT
} > "$W/oracle.cpp"
g++ -std=c++11 -Ofast -DNDEBUG -w -o "$W/oracle" "$W/oracle.cpp"
python3 -I "$HERE/reqtables_inputs.py" "$SRC/../data/XML/vocations.xml" | "$W/oracle"
