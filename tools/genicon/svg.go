// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
)

type point struct{ x, y float64 }

type svgElement struct {
	XMLName  xml.Name
	Attrs    []xml.Attr   `xml:",any,attr"`
	Children []svgElement `xml:",any"`
}

func (e svgElement) attr(name string) string {
	for _, attr := range e.Attrs {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

type layer struct {
	fill     color.NRGBA
	contains func(point) bool
}

func parseMark(data []byte) (float64, []layer, error) {
	var root svgElement
	if err := xml.Unmarshal(data, &root); err != nil {
		return 0, nil, fmt.Errorf("read SVG: %w", err)
	}
	viewBox, err := numbers(strings.Fields(root.attr("viewBox")), 4)
	if root.XMLName.Local != "svg" || err != nil || viewBox[0] != 0 || viewBox[1] != 0 ||
		viewBox[2] <= 0 || viewBox[2] != viewBox[3] {
		return 0, nil, fmt.Errorf("expected a square SVG viewBox at the origin")
	}
	layers, err := parseLayers(root.Children, "")
	return viewBox[2], layers, err
}

func parseLayers(elements []svgElement, inheritedFill string) ([]layer, error) {
	var layers []layer
	for _, e := range elements {
		fill := e.attr("fill")
		if fill == "" {
			fill = inheritedFill
		}
		if e.XMLName.Local == "g" {
			children, err := parseLayers(e.Children, fill)
			if err != nil {
				return nil, err
			}
			transform := strings.NewReplacer("translate(", "", "scale(", "", ")", "", ",", " ")
			raw := e.attr("transform")
			if !strings.HasPrefix(raw, "translate(") || !strings.Contains(raw, ") scale(") || !strings.HasSuffix(raw, ")") {
				return nil, fmt.Errorf("expected translate followed by scale, got %q", raw)
			}
			params, err := numbers(strings.Fields(transform.Replace(raw)), 3)
			if err != nil || params[2] <= 0 {
				return nil, fmt.Errorf("invalid transform %q", raw)
			}
			for _, child := range children {
				layers = append(layers, layer{child.fill, func(p point) bool {
					return child.contains(point{(p.x - params[0]) / params[2], (p.y - params[1]) / params[2]})
				}})
			}
			continue
		}

		var contains func(point) bool
		var err error
		switch e.XMLName.Local {
		case "rect":
			contains, err = rectangle(e)
		case "path":
			contains, err = path(e.attr("d"))
		default:
			return nil, fmt.Errorf("unsupported SVG element <%s>", e.XMLName.Local)
		}
		if err != nil {
			return nil, fmt.Errorf("<%s>: %w", e.XMLName.Local, err)
		}
		rgb, err := strconv.ParseUint(strings.TrimPrefix(fill, "#"), 16, 24)
		if err != nil || len(fill) != 7 || fill[0] != '#' {
			return nil, fmt.Errorf("expected a six-digit SVG fill, got %q", fill)
		}
		layers = append(layers, layer{color.NRGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255}, contains})
	}
	return layers, nil
}

func rectangle(e svgElement) (func(point) bool, error) {
	attrs := []string{e.attr("x"), e.attr("y"), e.attr("width"), e.attr("height"), e.attr("rx")}
	for _, i := range [...]int{0, 1, 4} {
		if attrs[i] == "" {
			attrs[i] = "0"
		}
	}
	v, err := numbers(attrs, 5)
	if err != nil || v[2] <= 0 || v[3] <= 0 || v[4] < 0 {
		return nil, fmt.Errorf("invalid rectangle geometry")
	}
	radius := min(v[4], v[2]/2, v[3]/2)
	return func(p point) bool {
		x, y := p.x-v[0], p.y-v[1]
		if x < 0 || y < 0 || x >= v[2] || y >= v[3] {
			return false
		}
		dx := max(radius-x, x-(v[2]-radius), 0)
		dy := max(radius-y, y-(v[3]-radius), 0)
		return dx*dx+dy*dy <= radius*radius
	}, nil
}

func numbers(fields []string, count int) ([]float64, error) {
	if len(fields) != count {
		return nil, fmt.Errorf("expected %d numbers, got %v", count, fields)
	}
	values := make([]float64, count)
	for i, field := range fields {
		v, err := strconv.ParseFloat(field, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("invalid number %q", field)
		}
		values[i] = v
	}
	return values, nil
}

// The mark uses absolute line commands and pairs of circular half-arcs.
func path(data string) (func(point) bool, error) {
	split := strings.NewReplacer("M", " M ", "L", " L ", "H", " H ", "V", " V ", "A", " A ", "Z", " Z ", ",", " ")
	var contours [][]point
	var contour []point
	for fields := strings.Fields(split.Replace(data)); len(fields) > 0; {
		cmd := fields[0]
		fields = fields[1:]
		if (cmd == "M") != (len(contour) == 0) {
			return nil, fmt.Errorf("invalid path contour at %q", cmd)
		}
		if cmd == "Z" {
			if len(contour) < 3 {
				return nil, fmt.Errorf("path contour needs at least three points")
			}
			contours = append(contours, contour)
			contour = nil
			continue
		}

		arity := map[string]int{"M": 2, "L": 2, "H": 1, "V": 1, "A": 7}[cmd]
		if arity == 0 || len(fields) < arity {
			return nil, fmt.Errorf("invalid path command %q", cmd)
		}
		v, err := numbers(fields[:arity], arity)
		if err != nil {
			return nil, err
		}
		fields = fields[arity:]
		switch cmd {
		case "M", "L":
			contour = append(contour, point{v[0], v[1]})
		case "H":
			contour = append(contour, point{v[0], contour[len(contour)-1].y})
		case "V":
			contour = append(contour, point{contour[len(contour)-1].x, v[0]})
		case "A":
			contour, err = appendHalfArc(contour, v)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(contour) != 0 || len(contours) == 0 {
		return nil, fmt.Errorf("expected closed path contours")
	}
	lo, hi := contours[0][0], contours[0][0]
	for _, polygon := range contours {
		for _, p := range polygon {
			lo.x, lo.y = min(lo.x, p.x), min(lo.y, p.y)
			hi.x, hi.y = max(hi.x, p.x), max(hi.y, p.y)
		}
	}
	return func(p point) bool {
		if p.x < lo.x || p.x >= hi.x || p.y < lo.y || p.y >= hi.y {
			return false
		}
		inside := false
		for _, polygon := range contours {
			prev := polygon[len(polygon)-1]
			for _, next := range polygon {
				if (prev.y > p.y) != (next.y > p.y) &&
					p.x < prev.x+(next.x-prev.x)*(p.y-prev.y)/(next.y-prev.y) {
					inside = !inside
				}
				prev = next
			}
		}
		return inside
	}, nil
}

func appendHalfArc(contour []point, v []float64) ([]point, error) {
	start, end := contour[len(contour)-1], point{v[5], v[6]}
	radius := v[0]
	if radius <= 0 || v[1] != radius || v[2] != 0 || (v[3] != 0 && v[3] != 1) ||
		(v[4] != 0 && v[4] != 1) || math.Abs(math.Hypot(end.x-start.x, end.y-start.y)-2*radius) > 1e-6 {
		return nil, fmt.Errorf("expected a circular path arc spanning half a circle")
	}
	center := point{(start.x + end.x) / 2, (start.y + end.y) / 2}
	angle := math.Atan2(start.y-center.y, start.x-center.x)
	const segments = 64
	step := (2*v[4] - 1) * math.Pi / segments
	for i := 1; i < segments; i++ {
		sin, cos := math.Sincos(angle + float64(i)*step)
		contour = append(contour, point{center.x + radius*cos, center.y + radius*sin})
	}
	return append(contour, end), nil
}

func renderMark(width float64, layers []layer, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const samples = 4
	scale := width / float64(size*samples)
	for y := range size {
		for x := range size {
			var red, green, blue, count int
			for dy := range samples {
				for dx := range samples {
					p := point{(float64(x*samples+dx) + 0.5) * scale, (float64(y*samples+dy) + 0.5) * scale}
					for i := len(layers) - 1; i >= 0; i-- {
						if layers[i].contains(p) {
							c := layers[i].fill
							red += int(c.R)
							green += int(c.G)
							blue += int(c.B)
							count++
							break
						}
					}
				}
			}
			if count > 0 {
				img.SetNRGBA(x, y, color.NRGBA{
					R: uint8(red / count), G: uint8(green / count), B: uint8(blue / count),
					A: uint8((255*count + samples*samples/2) / (samples * samples)),
				})
			}
		}
	}
	return img
}
