# SPDX-License-Identifier: GPL-3.0-or-later

from pathlib import Path
from struct import pack


def node(kind, properties=b"", children=b""):
    # The OTBM node markers must be escaped inside properties.
    for marker in (b"\xfd", b"\xfe", b"\xff"):
        properties = properties.replace(marker, b"\xfd" + marker)
    return bytes((0xfe, kind)) + properties + children + b"\xff"


def string(text):
    data = text.encode("utf-8")
    return pack("<H", len(data)) + data


def starter_map():
    tiles = []
    for y in range(42, 59):
        for x in range(40, 61):
            temple = abs(x - 50) <= 3 and abs(y - 50) <= 3
            tile_flags = 1 if temple else 0
            ground_id = 351 if temple else 4526
            tiles.append(node(5, pack("<BBBIBH", x, y, 3, tile_flags, 9, ground_id)))

    area = node(4, pack("<HHB", 0, 0, 7), b"".join(tiles))
    town = node(13, pack("<I", 1) + string("Starter Town") + pack("<HHB", 50, 50, 7))
    map_properties = b"\x01" + string("OTZ starter map")
    map_properties += b"\x0b" + string("forgotten-spawn.xml")
    map_properties += b"\x0d" + string("forgotten-house.xml")
    data = node(2, map_properties, area + node(12, children=town))
    return bytes(4) + node(1, pack("<IHHII", 3, 64, 64, 3, 20), data)


if __name__ == "__main__":
    Path(__file__).with_name("forgotten.otbm").write_bytes(starter_map())
