// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "encoding/binary"

func iconDirectory(frames []iconFrame) []byte {
	data := []byte{0, 0, 1, 0}
	return binary.LittleEndian.AppendUint16(data, uint16(len(frames)))
}

func appendIconDetails(data []byte, frame iconFrame) []byte {
	le := binary.LittleEndian
	// ICO stores 256 as zero in the one-byte dimensions.
	data = append(data, byte(frame.size), byte(frame.size), 0, 0)
	data = le.AppendUint16(data, 1)
	data = le.AppendUint16(data, 32)
	return le.AppendUint32(data, uint32(len(frame.png)))
}

func encodeICO(frames []iconFrame) []byte {
	data := iconDirectory(frames)
	offset := uint32(len(data) + 16*len(frames))
	for _, frame := range frames {
		data = binary.LittleEndian.AppendUint32(appendIconDetails(data, frame), offset)
		offset += uint32(len(frame.png))
	}
	for _, frame := range frames {
		data = append(data, frame.png...)
	}
	return data
}

func encodeCOFF(frames []iconFrame, arch string) []byte {
	machine, relocation := uint16(0x8664), uint16(0x0003)
	if arch == "arm64" {
		machine, relocation = 0xaa64, 0x0002
	}

	rsrc, addresses := iconResources(frames)
	le := binary.LittleEndian
	const coffHeader, sectionHeader, relocationSize, symbolSize = 20, 40, 10, 18
	const rawStart = coffHeader + sectionHeader
	relocStart := rawStart + uint32(len(rsrc))
	symbolStart := relocStart + uint32(relocationSize*len(addresses))
	data := make([]byte, rawStart)
	le.PutUint16(data[0:], machine)
	le.PutUint16(data[2:], 1)
	le.PutUint32(data[8:], symbolStart)
	le.PutUint32(data[12:], 1)

	section := data[coffHeader:]
	copy(section, ".rsrc")
	le.PutUint32(section[16:], uint32(len(rsrc)))
	le.PutUint32(section[20:], rawStart)
	le.PutUint32(section[24:], relocStart)
	le.PutUint16(section[32:], uint16(len(addresses)))
	le.PutUint32(section[36:], 0x40300040) // Read-only, initialized data, 4-byte alignment.
	data = append(data, rsrc...)
	for _, address := range addresses {
		data = le.AppendUint32(data, address)
		data = le.AppendUint32(data, 0) // Index of the .rsrc section symbol.
		data = le.AppendUint16(data, relocation)
	}

	symbol := make([]byte, symbolSize)
	copy(symbol, ".rsrc")
	le.PutUint16(symbol[12:], 1)
	symbol[16] = 3                                     // Static section symbol.
	return le.AppendUint32(append(data, symbol...), 4) // Empty COFF string table.
}

type resourceEntry struct {
	id, offset uint32
}

func iconResources(frames []iconFrame) ([]byte, []uint32) {
	const iconType, groupIconType, language = 3, 14, 0
	const directoryBit = 1 << 31
	const entrySize = 16
	le := binary.LittleEndian

	group := iconDirectory(frames)
	for i, frame := range frames {
		group = le.AppendUint16(appendIconDetails(group, frame), uint16(i+1))
	}

	data := make([]byte, 0)
	reserveDirectory := func(n int) uint32 {
		offset := uint32(len(data))
		data = append(data, make([]byte, 16+8*n)...)
		le.PutUint16(data[offset+14:], uint16(n))
		return offset
	}
	putEntry := func(dir uint32, index int, entry resourceEntry) {
		at := dir + 16 + uint32(8*index)
		le.PutUint32(data[at:], entry.id)
		le.PutUint32(data[at+4:], entry.offset)
	}

	root := reserveDirectory(2)
	icons := reserveDirectory(len(frames))
	groups := reserveDirectory(1)
	putEntry(root, 0, resourceEntry{iconType, icons | directoryBit})
	putEntry(root, 1, resourceEntry{groupIconType, groups | directoryBit})

	var addresses []uint32
	addResource := func(dir uint32, index int, id uint32, payload []byte) {
		lang := reserveDirectory(1)
		putEntry(dir, index, resourceEntry{id, lang | directoryBit})
		entry := uint32(len(data))
		putEntry(lang, 0, resourceEntry{language, entry})
		data = append(data, make([]byte, entrySize)...)
		// The linker relocates this section offset to a PE relative virtual address.
		le.PutUint32(data[entry:], uint32(len(data)))
		le.PutUint32(data[entry+4:], uint32(len(payload)))
		addresses = append(addresses, entry)
		data = append(data, payload...)
		data = append(data, make([]byte, (4-len(data)%4)%4)...)
	}
	for i, frame := range frames {
		addResource(icons, i, uint32(i+1), frame.png)
	}
	addResource(groups, 0, 1, group)
	return data, addresses
}
