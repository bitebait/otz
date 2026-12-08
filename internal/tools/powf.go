// SPDX-License-Identifier: GPL-3.0-or-later

// Derived from glibc e_powf.c and Arm optimized routines (Copyright (c) 2017-2018, Arm Limited), LGPL-2.1+.

package tools

import "math"

const (
	powfLogTableBits = 4
	exp2fTableBits   = 5
	powfOff          = 0x3f330000
	powfSignBias     = 1 << (exp2fTableBits + 11)
)

func powfD(bits uint64) float64 { return math.Float64frombits(bits) }

func powfCheckint(iy uint32) int {
	e := int(iy >> 23 & 0xff)
	if e < 0x7f {
		return 0
	}
	if e > 0x7f+23 {
		return 2
	}
	if iy&(1<<(0x7f+23-e)-1) != 0 {
		return 0
	}
	if iy&(1<<(0x7f+23-e)) != 0 {
		return 1
	}
	return 2
}

func powfZeroinfnan(i uint32) bool { return 2*i-1 >= 2*0x7f800000-1 }

func powfIssignaling(x float32) bool {
	ix := math.Float32bits(x)
	return 2*(ix^0x00400000) > 2*0x7fc00000
}

func powfOflow(signBias bool) float32 {
	if signBias {
		return float32(math.Inf(-1))
	}
	return float32(math.Inf(1))
}

func powfUflow(signBias bool) float32 {
	if signBias {
		return float32(math.Copysign(0, -1))
	}
	return 0
}

func log2Inline(ix uint32) float64 {
	a0, a1, a2, a3, a4 := powfD(powfLogPoly[0]), powfD(powfLogPoly[1]), powfD(powfLogPoly[2]), powfD(powfLogPoly[3]), powfD(powfLogPoly[4])
	tmp := ix - powfOff
	i := int(tmp>>(23-powfLogTableBits)) % (1 << powfLogTableBits)
	top := tmp & 0xff800000
	iz := ix - top
	k := int32(top) >> 23
	invc, logc := powfD(powfLogTab[2*i]), powfD(powfLogTab[2*i+1])
	z := float64(math.Float32frombits(iz))

	r := math.FMA(z, invc, -1.0)
	y0 := logc + float64(k)

	r2 := float64(r * r)
	y := math.FMA(a0, r, a1)
	p := math.FMA(a2, r, a3)
	r4 := float64(r2 * r2)
	q := math.FMA(a4, r, y0)
	q = math.FMA(p, r2, q)
	return math.FMA(y, r4, q)
}

func exp2Inline(xd float64, signBias uint32) float32 {
	shift := powfD(exp2fHead[0])
	c0, c1, c2 := powfD(exp2fHead[1]), powfD(exp2fHead[2]), powfD(exp2fHead[3])
	kd := xd + shift
	ki := math.Float64bits(kd)
	kd -= shift
	r := xd - kd
	t := exp2fTab[ki%(1<<exp2fTableBits)]
	ski := ki + uint64(signBias)
	t += ski << (52 - exp2fTableBits)
	s := powfD(t)
	z := math.FMA(c0, r, c1)
	r2 := float64(r * r)
	y := math.FMA(r, c2, 1.0)
	y = math.FMA(z, r2, y)
	return float32(float64(y * s))
}

// PowfGlibc raises a base to a power using glibc-compatible single-precision rounding.
func PowfGlibc(x, y float32) float32 {
	var signBias uint32
	ix, iy := math.Float32bits(x), math.Float32bits(y)
	if ix-0x00800000 >= 0x7f800000-0x00800000 || powfZeroinfnan(iy) {

		if powfZeroinfnan(iy) {
			if 2*iy == 0 {
				if powfIssignaling(x) {
					return x + y
				}
				return 1.0
			}
			if ix == 0x3f800000 {
				if powfIssignaling(y) {
					return x + y
				}
				return 1.0
			}
			if 2*ix > 2*0x7f800000 || 2*iy > 2*0x7f800000 {
				return x + y
			}
			if 2*ix == 2*0x3f800000 {
				return 1.0
			}
			if (2*ix < 2*0x3f800000) == (iy&0x80000000 == 0) {
				return 0.0
			}
			return y * y
		}
		if powfZeroinfnan(ix) {
			x2 := x * x
			if ix&0x80000000 != 0 && powfCheckint(iy) == 1 {
				x2 = -x2
				signBias = 1
			}
			if iy&0x80000000 != 0 {
				if 2*ix == 0 {
					return powfOflow(signBias != 0)
				}
				return 1 / x2
			}
			return x2
		}

		if ix&0x80000000 != 0 {
			yint := powfCheckint(iy)
			if yint == 0 {
				return float32(math.Float32frombits(0xffc00000))
			}
			if yint == 1 {
				signBias = powfSignBias
			}
			ix &= 0x7fffffff
		}
		if ix < 0x00800000 {

			ix = math.Float32bits(x * 0x1p23)
			ix &= 0x7fffffff
			ix -= 23 << 23
		}
	}
	logx := log2Inline(ix)
	ylogx := float64(float64(y) * logx)
	if (math.Float64bits(ylogx) >> 47 & 0xffff) >= math.Float64bits(126.0)>>47 {

		switch {
		case ylogx <= -150.0:
			return powfUflow(signBias != 0)
		case ylogx < -149.0:

			r := float32(0x1.4p-75)
			if signBias != 0 {
				return -(r * r)
			}
			return r * r
		case ylogx > 0x1.fffffffa3aae2p+6:
			if ylogx > 0x1.fffffffd1d571p+6 {
				return powfOflow(signBias != 0)
			}
			if ylogx == 0x1.fffffffa3aae3p+6 {
				if signBias == 0 {
					return math.MaxFloat32
				}
				return -math.MaxFloat32
			}

			one := float32(1.0)
			if signBias != 0 {
				one = -1.0
			}
			tiny := float32(0x1p-25)
			if (signBias == 0 && one+tiny == one) || (signBias != 0 && one-tiny == one) {
				if signBias == 0 {
					return math.MaxFloat32
				}
				return -math.MaxFloat32
			}
			return powfOflow(signBias != 0)
		}
	}
	return exp2Inline(ylogx, signBias)
}
