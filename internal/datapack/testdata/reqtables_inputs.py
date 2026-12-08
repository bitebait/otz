"""Read vocations.xml with the attribute rules of Vocations::parseVocationNode.

Each line contains id, manamultiplier, fist, club, sword, axe, dist, shield,
fish and exp. A "-" uses the Vocation::reset default. The last line gives the
default vocation. Unknown <skill> attributes raise an error.
"""
import sys
import xml.etree.ElementTree as ET

NAMES = [("fist",), ("club",), ("sword",), ("axe",), ("distance", "dist"), ("shielding", "shield"), ("fishing", "fish"), ("experience", "exp")]
KNOWN = {n for names in NAMES for n in names}

root = ET.parse(sys.argv[1]).getroot()
for voc in root.findall("vocation"):
    vals = ["-"] * 8
    for skill in voc.findall("skill"):
        for a in skill.attrib:
            if a not in KNOWN:
                sys.exit("atributo de <skill> desconhecido: %s" % a)
        for i, names in enumerate(NAMES):
            for n in names:
                if n in skill.attrib:
                    vals[i] = skill.attrib[n]
                    break
    print("\t".join([voc.attrib["id"], voc.attrib.get("manamultiplier", "-")] + vals))
print("\t".join(["default", "-"] + ["-"] * 8))
