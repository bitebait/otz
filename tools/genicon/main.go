// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
)

const markPath = "docs/assets/otz-mark.svg"

type iconFrame struct {
	size int
	png  []byte
}

func main() {
	arch := flag.String("arch", "amd64", "Windows architecture (amd64 or arm64)")
	out := flag.String("out", "", "COFF output path (defaults to the server resource for -arch)")
	ico := flag.String("ico", "", "also write an ICO file to this path")
	flag.Parse()

	if err := generate(*arch, *out, *ico); err != nil {
		fmt.Fprintf(os.Stderr, "genicon: %v\n", err)
		os.Exit(1)
	}
}

func generate(arch, out, ico string) error {
	if arch != "amd64" && arch != "arm64" {
		return fmt.Errorf("unsupported Windows architecture %q (use amd64 or arm64)", arch)
	}
	if out == "" {
		out = filepath.Join("cmd", "otz", "rsrc_windows_"+arch+".syso")
	}
	if ico != "" && filepath.Clean(ico) == filepath.Clean(out) {
		return fmt.Errorf("ICO and COFF output paths must differ")
	}

	svg, err := os.ReadFile(markPath)
	if err != nil {
		return err
	}
	frames, err := makeFrames(svg)
	if err != nil {
		return fmt.Errorf("%s: %w", markPath, err)
	}
	if ico != "" {
		if err := writeOutput(ico, encodeICO(frames)); err != nil {
			return err
		}
	}
	return writeOutput(out, encodeCOFF(frames, arch))
}

func makeFrames(svg []byte) ([]iconFrame, error) {
	width, layers, err := parseMark(svg)
	if err != nil {
		return nil, err
	}
	var frames []iconFrame
	for _, size := range [...]int{16, 32, 48, 256} {
		var data bytes.Buffer
		if err := png.Encode(&data, renderMark(width, layers, size)); err != nil {
			return nil, fmt.Errorf("encode %d-pixel icon: %w", size, err)
		}
		frames = append(frames, iconFrame{size: size, png: data.Bytes()})
	}
	return frames, nil
}

func writeOutput(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".genicon-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())

	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return fmt.Errorf("write %s: %w", path, writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close %s: %w", path, closeErr)
	}
	return os.Rename(file.Name(), path)
}
