// SPDX-License-Identifier: GPL-3.0-or-later

// Package dispatch runs game state mutations on a single ordered queue.
package dispatch

import "time"

// Task is work the queue runs on its owner goroutine.
type Task func()

// EventID identifies a scheduled event. Zero is invalid.
type EventID uint32

const (
	MinTicks       = 50 * time.Millisecond
	TaskExpiration = 2000 * time.Millisecond
)
