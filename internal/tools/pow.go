// SPDX-License-Identifier: GPL-3.0-or-later

// Derived from glibc e_pow.c and Arm optimized routines (Copyright (c) 2018, Arm Limited), LGPL-2.1+.

package tools

import "math"

const (
	powOff       = 0x3fe6955500000000
	powSignBias  = 0x800 << expTableBits
	powInfBits   = 0x7ff0000000000000
	powOneBits   = 0x3ff0000000000000
	powDefaultNa = 0xfff8000000000000
)

func powF(bits uint64) float64 { return math.Float64frombits(bits) }

func top12(x float64) uint32 { return uint32(math.Float64bits(x) >> 52) }

func checkint(iy uint64) int {
	e := int(iy >> 52 & 0x7ff)
	if e < 0x3ff {
		return 0
	}
	if e > 0x3ff+52 {
		return 2
	}
	if iy&(1<<(0x3ff+52-e)-1) != 0 {
		return 0
	}
	if iy&(1<<(0x3ff+52-e)) != 0 {
		return 1
	}
	return 2
}

func zeroinfnan(i uint64) bool { return 2*i-1 >= 2*powInfBits-1 }

func issignaling(x float64) bool {
	ix := math.Float64bits(x)
	return 2*(ix^0x0008000000000000) > 2*0x7ff8000000000000
}

func powOflow(sign bool) float64 {
	if sign {
		return math.Inf(-1)
	}
	return math.Inf(1)
}

func powUflow(sign bool) float64 {
	if sign {
		return math.Copysign(0, -1)
	}
	return 0
}

func logInline(ix uint64) (y, tail float64) {
	ln2hi, ln2lo := powF(powLogHead[0]), powF(powLogHead[1])
	a0, a1, a2, a3, a4, a5, a6 := powF(powLogHead[2]), powF(powLogHead[3]), powF(powLogHead[4]), powF(powLogHead[5]),
		powF(powLogHead[6]), powF(powLogHead[7]), powF(powLogHead[8])

	tmp := ix - powOff
	i := int(tmp>>(52-powLogTableBits)) % (1 << powLogTableBits)
	k := int64(tmp) >> 52
	iz := ix - (tmp & (0xfff << 52))
	z := powF(iz)
	kd := float64(k)

	invc, logc, logctail := powF(powLogTab[4*i]), powF(powLogTab[4*i+2]), powF(powLogTab[4*i+3])
	r := math.FMA(z, invc, -1.0)

	t1 := math.FMA(kd, ln2hi, logc)
	t2 := t1 + r
	lo1 := math.FMA(kd, ln2lo, logctail)
	lo2 := t1 - t2 + r

	ar := float64(a0 * r)
	ar2 := float64(r * ar)
	ar3 := float64(r * ar2)
	hi := t2 + ar2
	lo3 := math.FMA(ar, r, -ar2)
	lo4 := t2 - hi + ar2

	q1 := math.FMA(r, a6, a5)
	q2 := math.FMA(r, a4, a3)
	q3 := math.FMA(ar2, q1, q2)
	q4 := math.FMA(r, a2, a1)
	q5 := math.FMA(ar2, q3, q4)
	lo := math.FMA(ar3, q5, lo1+lo2+lo3+lo4)
	y = hi + lo
	tail = hi - y + lo
	return y, tail
}

func expSpecialcase(tmp float64, sbits, ki uint64) float64 {
	if ki&0x80000000 == 0 {

		sbits -= 1009 << 52
		scale := powF(sbits)
		return 0x1p1009 * math.FMA(scale, tmp, scale)
	}

	sbits += 1022 << 52
	scale := powF(sbits)
	prod := float64(scale * tmp)
	y := scale + prod
	if math.Abs(y) < 1.0 {
		one := 1.0
		if y < 0.0 {
			one = -1.0
		}
		lo := scale - y + prod
		hi := one + y
		lo = one - hi + y + lo
		y = (hi + lo) - one
		if y == 0 {
			y = powF(sbits & 0x8000000000000000)
		}
	}
	return 0x1p-1022 * y
}

func expInline(x, xtail float64, signBias uint32) float64 {
	invLn2N, negLn2hiN, negLn2loN := powF(expHead[0]), powF(expHead[1]), powF(expHead[2])
	c2, c3, c4, c5 := powF(expHead[3]), powF(expHead[4]), powF(expHead[5]), powF(expHead[6])
	shift := powF(expHead[7])

	abstop := top12(x) & 0x7ff
	if abstop-top12(0x1p-54) >= top12(512.0)-top12(0x1p-54) {
		if abstop-top12(0x1p-54) >= 0x80000000 {

			one := 1.0 + x
			if signBias != 0 {
				return -one
			}
			return one
		}
		if abstop >= top12(1024.0) {
			if math.Float64bits(x)>>63 != 0 {
				return powUflow(signBias != 0)
			}
			return powOflow(signBias != 0)
		}
		abstop = 0
	}

	kd := math.FMA(x, invLn2N, shift)
	ki := math.Float64bits(kd)
	kd -= shift
	r := math.FMA(kd, negLn2hiN, x)
	r = math.FMA(kd, negLn2loN, r)
	r += xtail
	idx := 2 * (ki % (1 << expTableBits))
	top := (ki + uint64(signBias)) << (52 - expTableBits)
	tail := powF(expTab[idx])
	sbits := expTab[idx+1] + top
	r2 := float64(r * r)
	tmp := math.FMA(math.FMA(r, c5, c4), float64(r2*r2), math.FMA(math.FMA(r, c3, c2), r2, tail+r))
	if abstop == 0 {
		return expSpecialcase(tmp, sbits, ki)
	}
	scale := powF(sbits)
	return math.FMA(scale, tmp, scale)
}

// PowGlibc raises a base to a power using glibc-compatible double-precision rounding.
func PowGlibc(x, y float64) float64 {
	var signBias uint32
	ix, iy := math.Float64bits(x), math.Float64bits(y)
	topx, topy := top12(x), top12(y)
	if topx-0x001 >= 0x7ff-0x001 || (topy&0x7ff)-0x3be >= 0x43e-0x3be {

		if zeroinfnan(iy) {
			if 2*iy == 0 {
				if issignaling(x) {
					return x + y
				}
				return 1.0
			}
			if ix == powOneBits {
				if issignaling(y) {
					return x + y
				}
				return 1.0
			}
			if 2*ix > 2*powInfBits || 2*iy > 2*powInfBits {
				return x + y
			}
			if 2*ix == 2*powOneBits {
				return 1.0
			}
			if (2*ix < 2*powOneBits) == (iy>>63 == 0) {
				return 0.0
			}
			return y * y
		}
		if zeroinfnan(ix) {
			x2 := x * x
			if ix>>63 != 0 && checkint(iy) == 1 {
				x2 = -x2
				signBias = 1
			}
			if iy>>63 != 0 {
				return 1 / x2
			}
			return x2
		}

		if ix>>63 != 0 {
			yint := checkint(iy)
			if yint == 0 {
				return powF(powDefaultNa)
			}
			if yint == 1 {
				signBias = powSignBias
			}
			ix &= 0x7fffffffffffffff
			topx &= 0x7ff
		}
		if (topy&0x7ff)-0x3be >= 0x43e-0x3be {

			if ix == powOneBits {
				return 1.0
			}
			if (topy & 0x7ff) < 0x3be {

				if ix > powOneBits {
					return 1.0 + y
				}
				return 1.0 - y
			}
			if (ix > powOneBits) == (topy < 0x800) {
				return powOflow(false)
			}
			return powUflow(false)
		}
		if topx == 0 {

			ix = math.Float64bits(x * 0x1p52)
			ix &= 0x7fffffffffffffff
			ix -= 52 << 52
		}
	}

	hi, lo := logInline(ix)
	ehi := float64(y * hi)
	elo := math.FMA(y, lo, math.FMA(y, hi, -ehi))
	return expInline(ehi, elo, signBias)
}
