// SPDX-License-Identifier: GPL-3.0-or-later

// Match libstdc++ ordering for equal delays: insertion sort is stable only through 16 events.

package datapack

import "math/bits"

const raidSortThreshold = 16

func raidStdSort[T any](a []T, less func(x, y T) bool) {
	n := len(a)
	if n == 0 {
		return
	}
	raidIntrosortLoop(a, 0, n, (bits.Len(uint(n))-1)*2, less)
	raidFinalInsertionSort(a, 0, n, less)
}

func raidHeapSort[T any](a []T, less func(x, y T) bool) {
	raidMakeHeap(a, less)
	raidSortHeap(a, less)
}

func raidIntrosortLoop[T any](a []T, first, last, depthLimit int, less func(x, y T) bool) {
	for last-first > raidSortThreshold {
		if depthLimit == 0 {
			raidHeapSort(a[first:last], less)
			return
		}
		depthLimit--
		cut := raidUnguardedPartitionPivot(a, first, last, less)
		raidIntrosortLoop(a, cut, last, depthLimit, less)
		last = cut
	}
}

func raidUnguardedPartitionPivot[T any](a []T, first, last int, less func(x, y T) bool) int {
	mid := first + (last-first)/2
	raidMoveMedianToFirst(a, first, first+1, mid, last-1, less)
	return raidUnguardedPartition(a, first+1, last, first, less)
}

func raidMoveMedianToFirst[T any](a []T, result, x, y, z int, less func(x, y T) bool) {
	if less(a[x], a[y]) {
		if less(a[y], a[z]) {
			a[result], a[y] = a[y], a[result]
		} else if less(a[x], a[z]) {
			a[result], a[z] = a[z], a[result]
		} else {
			a[result], a[x] = a[x], a[result]
		}
	} else if less(a[x], a[z]) {
		a[result], a[x] = a[x], a[result]
	} else if less(a[y], a[z]) {
		a[result], a[z] = a[z], a[result]
	} else {
		a[result], a[y] = a[y], a[result]
	}
}

func raidUnguardedPartition[T any](a []T, first, last, pivot int, less func(x, y T) bool) int {
	for {
		for less(a[first], a[pivot]) {
			first++
		}
		last--
		for less(a[pivot], a[last]) {
			last--
		}
		if !(first < last) {
			return first
		}
		a[first], a[last] = a[last], a[first]
		first++
	}
}

func raidFinalInsertionSort[T any](a []T, first, last int, less func(x, y T) bool) {
	if last-first > raidSortThreshold {
		raidInsertionSort(a, first, first+raidSortThreshold, less)
		for i := first + raidSortThreshold; i != last; i++ {
			raidUnguardedLinearInsert(a, i, less)
		}
	} else {
		raidInsertionSort(a, first, last, less)
	}
}

func raidInsertionSort[T any](a []T, first, last int, less func(x, y T) bool) {
	if first == last {
		return
	}
	for i := first + 1; i != last; i++ {
		if less(a[i], a[first]) {
			val := a[i]
			copy(a[first+1:i+1], a[first:i])
			a[first] = val
		} else {
			raidUnguardedLinearInsert(a, i, less)
		}
	}
}

func raidUnguardedLinearInsert[T any](a []T, last int, less func(x, y T) bool) {
	val := a[last]
	next := last - 1
	for less(val, a[next]) {
		a[last] = a[next]
		last = next
		next--
	}
	a[last] = val
}

func raidMakeHeap[T any](h []T, less func(x, y T) bool) {
	n := len(h)
	if n < 2 {
		return
	}
	parent := (n - 2) / 2
	for {
		raidAdjustHeap(h, parent, n, h[parent], less)
		if parent == 0 {
			return
		}
		parent--
	}
}

func raidSortHeap[T any](h []T, less func(x, y T) bool) {
	for end := len(h); end > 1; {
		end--
		value := h[end]
		h[end] = h[0]
		raidAdjustHeap(h, 0, end, value, less)
	}
}

func raidAdjustHeap[T any](h []T, hole, n int, value T, less func(x, y T) bool) {
	top := hole
	second := hole
	for second < (n-1)/2 {
		second = 2 * (second + 1)
		if less(h[second], h[second-1]) {
			second--
		}
		h[hole] = h[second]
		hole = second
	}
	if n&1 == 0 && second == (n-2)/2 {
		second = 2 * (second + 1)
		h[hole] = h[second-1]
		hole = second - 1
	}

	parent := (hole - 1) / 2
	for hole > top && less(h[parent], value) {
		h[hole] = h[parent]
		hole = parent
		parent = (hole - 1) / 2
	}
	h[hole] = value
}
