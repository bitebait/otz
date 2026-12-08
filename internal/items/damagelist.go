// SPDX-License-Identifier: GPL-3.0-or-later

package items

import "math"

// GenerateDamageList matches the float arithmetic of the original damage schedule.
func GenerateDamageList(amount, start int32) []int32 {
	var list []int32
	var sum int32
	if amount < 0 {
		amount = -amount
	}
	for i := start; i > 0; i-- {
		med := ((start + 1 - i) * amount) / start
		for {
			sum += i
			list = append(list, i)
			// Keep the quotient in float32 and the subtraction in float64.
			x1 := float32(math.Abs(1.0 - float64((float32(sum)+float32(i))/float32(med))))
			x2 := float32(math.Abs(1.0 - float64(float32(sum)/float32(med))))
			if !(x1 < x2) {
				break
			}
		}
	}
	return list
}
