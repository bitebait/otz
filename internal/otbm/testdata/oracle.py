#!/usr/bin/env python3 -I
"""Independent OTBM loader oracle.

Print the SHA-256 digest and counts of the stream IOMap::loadMap would emit:
tiles in file order, items in IOMap::createTile order (pending ground first),
container children, towns and waypoints. Movable items in houses are omitted.

Run: python3 -I oracle.py <map.otbm> <item-facts.txt>
The Go test writes one row per requested ID: requested ID, creatable (0/1),
resolved ID, ground (0/1), movable (0/1), container or depot (0/1).
The last three flags describe the resolved item.
"""
import hashlib
import struct
import sys

otbm, facts_path = sys.argv[1], sys.argv[2]
facts = {}
for line in open(facts_path):
    i, ok, fin, ground, mov, cont = map(int, line.split())
    facts[i] = (ok, fin, ground, mov, cont)

d = open(otbm, 'rb').read()
assert d[:4] == b'\0\0\0\0' and d[4] == 0xFE


def read_node(pos):
    """Return the type, unescaped properties and next FE/FF offset from the type byte at pos."""
    t = d[pos]
    pos += 1
    props = bytearray()
    while True:
        b = d[pos]
        if b == 0xFD:
            props.append(d[pos + 1])
            pos += 2
            continue
        if b in (0xFE, 0xFF):
            break
        props.append(b)
        pos += 1
    return t, bytes(props), pos


def parse(pos):
    """Read the tree from the type byte at pos and return the node and the offset after FF."""
    t, p, pos = read_node(pos)
    kids = []
    while True:
        if d[pos] == 0xFE:
            k, pos = parse(pos + 1)
            kids.append(k)
        elif d[pos] == 0xFF:
            return (t, p, kids), pos + 1
        else:
            raise Exception('byte inesperado %d em %d' % (d[pos], pos))


root, _ = parse(5)
_, rprops, rkids = root
ver, w, h, major, minor = struct.unpack('<IHHII', rprops[:16])
mapdata = rkids[0]
digest = hashlib.sha256()
counts = dict(tiles=0, house_tiles=0, items=0, dropped=0, towns=0, waypoints=0, containers_with_children=0)
houses = set()


class Item:
    def __init__(self, fin, props, kids, ground, mov):
        self.fin, self.props, self.kids, self.ground, self.mov = fin, props, kids, ground, mov

    def text(self):
        s = '%d:%s' % (self.fin, self.props)
        if self.kids:
            s += '[' + ';'.join(k.text() for k in self.kids) + ']'
        return s


def item_from_node(node):
    t, p, kids = node
    assert t == 6
    (rid,) = struct.unpack('<H', p[:2])
    ok, fin, ground, mov, cont = facts[rid]
    assert ok, rid
    sub = []
    if cont:
        for k in kids:
            sub.append(item_from_node(k))
        if sub:
            counts['containers_with_children'] += 1
    return Item(fin, p[2:].hex(), sub, ground, mov)


for t, p, kids in mapdata[2]:
    if t == 4:
        bx, by, bz = struct.unpack('<HHB', p[:5])
        for tt, tp, tkids in kids:
            counts['tiles'] += 1
            x = (bx + tp[0]) & 0xFFFF
            y = (by + tp[1]) & 0xFFFF
            z = bz
            k = 2
            house = 0
            is_house = tt == 14
            if is_house:
                (house,) = struct.unpack('<I', tp[2:6])
                k = 6
                counts['house_tiles'] += 1
                houses.add(house)
            flags = 0
            st = dict(exists=is_house, ground=None, lst=[])

            def place(item):
                if is_house and item.mov:
                    counts['dropped'] += 1
                elif st['exists']:
                    st['lst'].append(item)
                elif item.ground:
                    st['ground'] = item
                else:
                    st['exists'] = True
                    if st['ground'] is not None:
                        st['lst'].append(st['ground'])
                        st['ground'] = None
                    st['lst'].append(item)

            while k < len(tp):
                a = tp[k]
                k += 1
                if a == 3:
                    (fl,) = struct.unpack('<I', tp[k:k + 4])
                    k += 4
                    if fl & 1:
                        flags |= 1
                    elif fl & 4:
                        flags |= 4
                    elif fl & 16:
                        flags |= 16
                    if fl & 8:
                        flags |= 8
                    if fl & 32:
                        flags |= 32
                elif a == 9:
                    (rid,) = struct.unpack('<H', tp[k:k + 2])
                    k += 2
                    ok, fin, ground, mov, cont = facts[rid]
                    assert ok
                    place(Item(fin, '', [], ground, mov))
                else:
                    raise Exception('atributo de tile %d' % a)
            for ik in tkids:
                place(item_from_node(ik))
            if not st['exists'] and st['ground'] is not None:
                st['lst'].append(st['ground'])
            counts['items'] += len(st['lst'])
            digest.update(('%d,%d,%d,%d,%d|' % (x, y, z, flags, house) + ','.join(i.text() for i in st['lst']) + '\n').encode())
    elif t == 12:
        for tt, tp, _ in kids:
            counts['towns'] += 1
            (tid,) = struct.unpack('<I', tp[:4])
            (ln,) = struct.unpack('<H', tp[4:6])
            name = tp[6:6 + ln].decode('latin-1')
            tx, ty, tz = struct.unpack('<HHB', tp[6 + ln:6 + ln + 5])
            digest.update(('T%d,%s,%d,%d,%d\n' % (tid, name, tx, ty, tz)).encode())
    elif t == 15 and ver > 1:
        for tt, tp, _ in kids:
            counts['waypoints'] += 1
            (ln,) = struct.unpack('<H', tp[:2])
            name = tp[2:2 + ln].decode('latin-1')
            wx, wy, wz = struct.unpack('<HHB', tp[2 + ln:2 + ln + 5])
            digest.update(('W%s,%d,%d,%d\n' % (name, wx, wy, wz)).encode())

counts['houses'] = len(houses)
print(digest.hexdigest())
print(counts)
