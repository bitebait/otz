// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/bitebait/otz/internal/position"
)

type realisticReport struct {
	Missing []string `json:"missing_confirmations,omitempty"`
	report
	Profiles                map[profile]int    `json:"profiles"`
	Conservation            ledger             `json:"conservation"`
	LatencyMS               map[string]float64 `json:"latency_ms"`
	ErrorRate               float64            `json:"error_rate"`
	FailureDetails          []failureDetail    `json:"failure_details,omitempty"`
	FailureDetailsTruncated int                `json:"failure_details_truncated,omitempty"`
	Xlog                    xlogCount          `json:"xlog"`
	// Names still dead when the run stops. The next login is what counts a return.
	DeadAtDeadline []string `json:"dead_at_deadline,omitempty"`
	// SourceIPs is set only when the run was given a source range and at least one dial was counted.
	SourceIPs []sourceIPReport `json:"source_ips,omitempty"`
	// NoEffect counts an action the server refused or that ended before it could land.
	NoEffect map[string]int `json:"no_effect,omitempty"`
	// NoEffectReason splits NoEffect by why that action closed.
	NoEffectReason map[string]map[string]int `json:"no_effect_reason,omitempty"`
	// DeadlineApt counts an action whose deadline passed while the session could still receive.
	// That wait is not a refusal. A gate that allows only an inapt residue requires this map to stay empty.
	DeadlineApt map[string]int `json:"deadline_apt,omitempty"`
	// DeadlineNotes names each apt wait. The count above stays the gate.
	DeadlineNotes []deadlineAptNote `json:"deadline_notes,omitempty"`
	// NPCMessages counts NPC speech after a shop miss, one entry per text.
	NPCMessages map[string]int `json:"npc_messages,omitempty"`
	// Churn records hunt-stand returns, logins, deaths, and closes without logout.
	Churn *churnTelemetry `json:"churn_telemetry,omitempty"`
}

// churnTelemetry is the churn record the checker reads. Absent when nothing happened.
type churnTelemetry struct {
	StandLost     int            `json:"stand_lost"`
	Deaths        int            `json:"deaths"`
	Logins        []churnLogin   `json:"logins,omitempty"`
	UncleanCloses []uncleanClose `json:"unclean_closes,omitempty"`
}

type churnLogin struct {
	Character string  `json:"character"`
	Pos       tilePos `json:"pos"`
	AtSeconds float64 `json:"at_seconds"`
}

type uncleanClose struct {
	Character string  `json:"character"`
	Kind      string  `json:"kind"`
	AtSeconds float64 `json:"at_seconds"`
}

type xlogCount struct {
	Eligible        int           `json:"eligible"`
	TargetVisible   int           `json:"target_visible"`
	DamageConfirmed int           `json:"damage_confirmed"`
	Executed        int           `json:"executed"`
	Confirmed       int           `json:"confirmed"`
	Attempts        []xlogAttempt `json:"attempts,omitempty"`
}

// tilePos is the bot's tile at an exit. The checker reads x, y and z.
type tilePos struct {
	X uint16 `json:"x"`
	Y uint16 `json:"y"`
	Z uint16 `json:"z"`
}

// xlogAttempt is one exit. Deadline means the attack was sent and the hit text did not arrive.
// VisibleRotworms counts living creatures of the configured target name on the
// 8 by 6 screen. TargetDist is -1 when none is on that screen.
// InRange is melee reach. Eligible is the number of attempts with InRange set.
type xlogAttempt struct {
	Character       string  `json:"character"`
	Pos             tilePos `json:"pos"`
	TargetDist      int     `json:"target_dist"`
	VisibleRotworms int     `json:"visible_rotworms"`
	InRange         bool    `json:"in_range"`
	TargetVisible   bool    `json:"target_visible"`
	AttackSent      bool    `json:"attack_sent"`
	Damage          bool    `json:"damage"`
	Deadline        bool    `json:"deadline"`
}

func (r *realisticRun) secondsSinceStart() float64 {
	if r.start.IsZero() {
		return 0
	}
	return float64(time.Since(r.start).Milliseconds()) / 1000
}

func (r *realisticRun) churnRecord() *churnTelemetry {
	if r.result.Churn == nil {
		r.result.Churn = &churnTelemetry{}
	}
	return r.result.Churn
}

func (r *realisticRun) noteChurnLogin(character string, pos position.Position) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tel := r.churnRecord()
	tel.Logins = append(tel.Logins, churnLogin{
		Character: character,
		Pos:       tilePos{X: pos.X, Y: pos.Y, Z: pos.Z},
		AtSeconds: r.secondsSinceStart(),
	})
}

func (r *realisticRun) noteChurnDeath() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.churnRecord().Deaths++
}

func (r *realisticRun) noteStandLost() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.churnRecord().StandLost++
}

func (r *realisticRun) noteUnclean(character, kind string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tel := r.churnRecord()
	tel.UncleanCloses = append(tel.UncleanCloses, uncleanClose{
		Character: character, Kind: kind, AtSeconds: r.secondsSinceStart(),
	})
}

func (r *realisticRun) noteNoEffect(action, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.result.NoEffect == nil {
		r.result.NoEffect = make(map[string]int)
	}
	r.result.NoEffect[action]++
	if reason == "" {
		reason = "unspecified"
	}
	if r.result.NoEffectReason == nil {
		r.result.NoEffectReason = make(map[string]map[string]int)
	}
	if r.result.NoEffectReason[action] == nil {
		r.result.NoEffectReason[action] = make(map[string]int)
	}
	r.result.NoEffectReason[action][reason]++
}

// deadlineAptNote is one apt wait. Ops is the recent actions plus the opcodes
// still in hand. Recording the wait does not extend it.
type deadlineAptNote struct {
	Character string   `json:"character"`
	Action    string   `json:"action"`
	AtSeconds float64  `json:"at_seconds"`
	Ops       []string `json:"ops,omitempty"`
}

func (r *realisticRun) noteDeadlineApt(character, action string, ops []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.result.DeadlineApt == nil {
		r.result.DeadlineApt = make(map[string]int)
	}
	r.result.DeadlineApt[action]++
	note := deadlineAptNote{Character: character, Action: action, AtSeconds: r.secondsSinceStart()}
	if len(ops) > 0 {
		note.Ops = append([]string(nil), ops...)
	}
	r.result.DeadlineNotes = append(r.result.DeadlineNotes, note)
}

func (r *realisticRun) noteNPCMessage(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.result.NPCMessages == nil {
		r.result.NPCMessages = make(map[string]int)
	}
	r.result.NPCMessages[text]++
}

func inRangeCount(attempts []xlogAttempt) int {
	n := 0
	for _, attempt := range attempts {
		if attempt.InRange {
			n++
		}
	}
	return n
}

func (r *realisticRun) completeRun(parent context.Context, ops bool) realisticReport {
	r.result.DurationSeconds = min(r.duration, time.Since(r.start)).Seconds()
	r.result.Admitted = len(r.admitted)
	r.result.MinActive = min(r.result.MinActive, r.result.PeakActive)
	return r.finishReport(parent, ops)
}

func (r *realisticRun) finishReport(parent context.Context, ops bool) realisticReport {
	r.result.Conservation.finish()
	buckets := sortedBuckets(r.latency)
	for key, q := range map[string]float64{"p50": 0.50, "p95": 0.95, "p99": 0.99} {
		if ms, ok := percentileMS(buckets, r.latency, r.samples, q); ok {
			r.result.LatencyMS[key] = ms
		}
	}
	for name, n := range r.result.Actions {
		stats := latencyStatsOf(r.actionLatency[name])
		if stats == nil {
			continue
		}
		n.LatencyMS = stats
		r.result.Actions[name] = n
	}
	if err := parent.Err(); err != nil {
		r.noteCancelled(err)
	}
	var sent, failures int
	for _, action := range r.result.Actions {
		sent += action.Sent
	}
	for _, count := range r.result.Failures {
		failures += count
	}
	r.result.ErrorRate = float64(failures) / float64(max(sent, 1))
	r.result.Missing = r.missing(ops)
	if rows := r.sources.snapshot(); len(rows) > 0 {
		r.result.SourceIPs = rows
	}
	r.result.Complete = parent.Err() == nil && r.result.DurationSeconds == r.duration.Seconds() &&
		r.result.Admitted == r.bots && failures == 0 && r.result.Conservation.clean() && len(r.result.Missing) == 0
	return r.result
}

func (r *realisticRun) missing(ops bool) []string {
	required := map[profile][]string{
		hunter:   {"walk", "attack", "heal", "potion", "loot", "experience", "level", "death", "return"},
		merchant: {"purchase", "sell", "deposit", "withdraw", "depot_store", "depot_take"},
		social:   {"chat", "channel_chat", "guild_chat", "guild_commands"},
		churn:    {"logout", "reconnect", "xlog", "drop"},
	}
	if r.result.Profiles[merchant] >= 2 {
		required[merchant] = append(required[merchant], "trade")
	}
	if r.result.Profiles[social] >= 2 {
		required[social] = append(required[social], "open_private", "private", "party_invite", "party_join", "party_leave")
	}
	var missing []string
	for p, actions := range required {
		if r.result.Profiles[p] == 0 {
			continue
		}
		for _, action := range actions {
			if r.result.Actions[action].Confirmed == 0 {
				missing = append(missing, action)
			}
		}
	}
	if ops {
		if r.result.Actions["save"].Sent == 0 {
			missing = append(missing, "save")
		}
		if r.result.Actions["reload"].Confirmed == 0 {
			missing = append(missing, "reload")
		}
		if r.raid != "" && r.result.Actions["raid"].Confirmed == 0 {
			missing = append(missing, "raid")
		}
	}
	sort.Strings(missing)
	return missing
}

func (r *realisticRun) action(name string, sent, confirmed bool, elapsed time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.result.Actions[name]
	if sent {
		n.Sent++
		// A refusal stamped at 0 ms has no clock reading. Leaving it in the
		// histogram pulls every percentile of that action down to zero.
		if bucket := elapsed.Round(time.Millisecond); confirmed || bucket != 0 {
			if r.actionLatency == nil {
				r.actionLatency = make(map[string]map[time.Duration]int)
			}
			hist := r.actionLatency[name]
			if hist == nil {
				hist = make(map[time.Duration]int)
				r.actionLatency[name] = hist
			}
			hist[bucket]++
		}
	}
	if confirmed {
		n.Confirmed++
		if sent {
			r.latency[elapsed.Round(time.Millisecond)]++
			r.samples++
		}
	}
	r.result.Actions[name] = n
	if name == "xlog" {
		r.result.Xlog.Executed = n.Sent
		r.result.Xlog.Confirmed = n.Confirmed
	}
}

func sortedBuckets(hist map[time.Duration]int) []time.Duration {
	buckets := make([]time.Duration, 0, len(hist))
	for bucket := range hist {
		buckets = append(buckets, bucket)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i] < buckets[j] })
	return buckets
}

func percentileMS(buckets []time.Duration, hist map[time.Duration]int, samples int, q float64) (float64, bool) {
	if samples <= 0 {
		return 0, false
	}
	want, seen := int(math.Ceil(float64(samples)*q)), 0
	for _, bucket := range buckets {
		seen += hist[bucket]
		if seen >= want {
			return float64(bucket) / float64(time.Millisecond), true
		}
	}
	return 0, false
}

func latencyStatsOf(hist map[time.Duration]int) *latencyStats {
	if len(hist) == 0 {
		return nil
	}
	samples := 0
	for _, n := range hist {
		samples += n
	}
	buckets := sortedBuckets(hist)
	p50, ok50 := percentileMS(buckets, hist, samples, 0.50)
	p95, ok95 := percentileMS(buckets, hist, samples, 0.95)
	p99, ok99 := percentileMS(buckets, hist, samples, 0.99)
	if !ok50 || !ok95 || !ok99 {
		return nil
	}
	return &latencyStats{Count: samples, P50: p50, P95: p95, P99: p99}
}

const maxFailureDetails = 256

// noteCancelled counts a run that stopped early. An earlier failure stays first.
func (r *realisticRun) noteCancelled(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.result.Failures["run_cancelled"]++
	if r.result.FirstFailure != nil {
		return
	}
	detail := runCancelled("run_cancelled", err)
	detail.AtSeconds = time.Since(r.start).Seconds()
	r.result.FirstFailure = &detail
}

func (r *realisticRun) recordFailure(failure failureDetail) {
	r.mu.Lock()
	defer r.mu.Unlock()

	failure.AtSeconds = time.Since(r.start).Seconds()
	r.result.Failures[failure.Category]++
	if r.result.FirstFailure == nil {
		r.result.FirstFailure = &failure
	}
	if len(r.result.FailureDetails) < maxFailureDetails {
		r.result.FailureDetails = append(r.result.FailureDetails, failure)
	} else {
		r.result.FailureDetailsTruncated++
	}
	switch failure.Category {
	case "login_refused", "game_refused", "ops_login_refused", "ops_game_refused":
		r.result.Refusals++
	case "unexpected_disconnect":
		r.result.Losses++
	}
}

func (r *realisticRun) activePlayer(index, delta int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if delta > 0 {
		r.admitted[index] = true
	}
	r.active += delta
	r.result.PeakActive = max(r.result.PeakActive, r.active)
	if delta < 0 && r.pacer.ctx.Err() == nil {
		r.result.MinActive = min(r.result.MinActive, r.active)
	}
}
