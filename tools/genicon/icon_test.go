// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func loadMark(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", markPath))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestICONContainsPNGsAtEverySize(t *testing.T) {
	frames, err := makeFrames(loadMark(t))
	if err != nil {
		t.Fatal(err)
	}
	ico := encodeICO(frames)
	le := binary.LittleEndian
	if len(ico) < 70 || le.Uint16(ico) != 0 || le.Uint16(ico[2:]) != 1 || le.Uint16(ico[4:]) != 4 {
		t.Fatal("invalid ICO directory")
	}
	offset := 70
	for i, want := range []int{16, 32, 48, 256} {
		entry := ico[6+i*16:]
		length := int(le.Uint32(entry[8:]))
		if entry[0] != byte(want) || entry[1] != byte(want) ||
			le.Uint16(entry[6:]) != 32 || int(le.Uint32(entry[12:])) != offset || length > len(ico)-offset {
			t.Fatalf("invalid ICO entry for %d pixels", want)
		}
		img := checkPNG(t, ico[offset:offset+length], want)
		if want == 256 {
			checkMarkColors(t, img)
		}
		offset += length
	}
	if offset != len(ico) {
		t.Fatal("unexpected bytes after last ICO image")
	}
}

func TestCOFFContainsReproducibleWindowsResources(t *testing.T) {
	svg := loadMark(t)
	frames, err := makeFrames(svg)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := makeFrames(svg)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct {
		arch       string
		machine    uint16
		relocation uint16
	}{
		{"amd64", pe.IMAGE_FILE_MACHINE_AMD64, 3},
		{"arm64", pe.IMAGE_FILE_MACHINE_ARM64, 2},
	} {
		t.Run(target.arch, func(t *testing.T) {
			data := encodeCOFF(frames, target.arch)
			if !bytes.Equal(data, encodeCOFF(repeated, target.arch)) {
				t.Fatal("generating the same icon twice produced different objects")
			}
			path := filepath.Join("..", "..", "cmd", "otz", "rsrc_windows_"+target.arch+".syso")
			checkedIn, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, checkedIn) {
				t.Fatalf("%s differs from the SVG; run make icon", path)
			}

			f, err := pe.NewFile(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			section := f.Section(".rsrc")
			if f.Machine != target.machine || f.OptionalHeader != nil || section == nil {
				t.Fatal("invalid COFF resource object")
			}
			rsrc, err := section.Data()
			if err != nil {
				t.Fatal(err)
			}
			offsets := checkResourceTree(t, rsrc, frames)
			if len(section.Relocs) != len(offsets) {
				t.Fatalf("resource object has %d relocations, want %d", len(section.Relocs), len(offsets))
			}
			for i, reloc := range section.Relocs {
				if reloc.VirtualAddress != offsets[i] || reloc.Type != target.relocation || reloc.SymbolTableIndex != 0 {
					t.Errorf("invalid relocation for resource entry at %#x: %+v", offsets[i], reloc)
				}
			}
		})
	}
}

func checkResourceTree(t *testing.T, rsrc []byte, frames []iconFrame) []uint32 {
	t.Helper()
	le := binary.LittleEndian
	const directoryBit = 1 << 31
	entry := func(dir, index int, id uint32) uint32 {
		at := dir + 16 + 8*index
		if dir < 0 || at+8 > len(rsrc) || le.Uint16(rsrc[dir+12:]) != 0 ||
			int(le.Uint16(rsrc[dir+14:])) <= index || le.Uint32(rsrc[at:]) != id {
			t.Fatalf("missing resource ID %d in directory %#x", id, dir)
		}
		return le.Uint32(rsrc[at+4:])
	}
	child := func(dir, index int, id uint32) int {
		out := entry(dir, index, id)
		if out&directoryBit == 0 {
			t.Fatalf("resource ID %d has no subdirectory", id)
		}
		return int(out &^ directoryBit)
	}
	var offsets []uint32
	payload := func(lang int) []byte {
		at := entry(lang, 0, 0)
		if at&directoryBit != 0 || int(at)+16 > len(rsrc) {
			t.Fatal("invalid resource data entry")
		}
		lo := int(le.Uint32(rsrc[at:]))
		size := int(le.Uint32(rsrc[at+4:]))
		if lo < int(at)+16 || lo > len(rsrc) || size > len(rsrc)-lo {
			t.Fatal("resource data points outside its section")
		}
		offsets = append(offsets, at)
		return rsrc[lo : lo+size]
	}

	icons := child(0, 0, 3)   // Individual icon images.
	groups := child(0, 1, 14) // Icon group used by Windows to select a size.
	for i, frame := range frames {
		png := payload(child(icons, i, uint32(i+1)))
		if !bytes.Equal(png, frame.png) {
			t.Fatalf("wrong PNG for the %d-pixel icon resource", frame.size)
		}
	}

	group := payload(child(groups, 0, 1))
	if len(group) != 6+14*len(frames) || le.Uint16(group) != 0 ||
		le.Uint16(group[2:]) != 1 || int(le.Uint16(group[4:])) != len(frames) {
		t.Fatal("invalid group icon header")
	}
	for i, frame := range frames {
		p := group[6+14*i:]
		if p[0] != byte(frame.size) || p[1] != byte(frame.size) ||
			le.Uint16(p[6:]) != 32 || int(le.Uint32(p[8:])) != len(frame.png) || int(le.Uint16(p[12:])) != i+1 {
			t.Fatalf("invalid group entry for the %d-pixel icon", frame.size)
		}
	}
	return offsets
}

func checkPNG(t *testing.T, data []byte, size int) image.Image {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("missing PNG signature in %d-pixel icon", size)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, size, size) {
		t.Fatalf("wrong size for %d-pixel icon: %v", size, img.Bounds())
	}
	return img
}

func checkMarkColors(t *testing.T, img image.Image) {
	t.Helper()
	for _, sample := range []struct {
		name string
		x, y int
		want color.NRGBA
	}{
		{"rounded corner", 0, 0, color.NRGBA{}},
		{"background", 128, 30, color.NRGBA{R: 0x11, G: 0x13, B: 0x17, A: 255}},
		{"O edge", 57, 106, color.NRGBA{R: 0xfa, G: 0xfa, B: 0xfa, A: 255}},
		{"O cutout", 57, 128, color.NRGBA{R: 0x11, G: 0x13, B: 0x17, A: 255}},
		{"T stem", 119, 130, color.NRGBA{R: 0xfa, G: 0xfa, B: 0xfa, A: 255}},
		{"Z top", 175, 106, color.NRGBA{R: 0xfa, G: 0xfa, B: 0xfa, A: 255}},
		{"blue dot", 217, 145, color.NRGBA{R: 0x00, G: 0xad, B: 0xd8, A: 255}},
	} {
		if got := color.NRGBAModel.Convert(img.At(sample.x, sample.y)); got != sample.want {
			t.Errorf("%s color = %v, want %v", sample.name, got, sample.want)
		}
	}
}
