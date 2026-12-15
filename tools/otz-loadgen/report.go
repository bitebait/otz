// SPDX-License-Identifier: GPL-3.0-or-later

package main

type actionCount struct {
	Sent      int           `json:"sent"`
	Confirmed int           `json:"confirmed"`
	LatencyMS *latencyStats `json:"latency_ms,omitempty"`
}

// latencyStats is one action's sample total and millisecond percentiles.
// Count stays an integer so it is not read as another percentile.
type latencyStats struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50"`
	P95   float64 `json:"p95"`
	P99   float64 `json:"p99"`
}

type report struct {
	Seed            int64                     `json:"seed"`
	DurationSeconds float64                   `json:"duration_seconds"`
	Requested       int                       `json:"bots_requested"`
	Admitted        int                       `json:"bots_admitted"`
	PeakActive      int                       `json:"peak_active"`
	MinActive       int                       `json:"min_active"`
	Losses          int                       `json:"losses"`
	Refusals        int                       `json:"refusals"`
	Actions         map[string]actionCount    `json:"actions"`
	Failures        map[string]int            `json:"failures,omitempty"`
	FirstFailure    *failureDetail            `json:"first_failure,omitempty"`
	FailureDetails  map[string]map[string]int `json:"failure_details,omitempty"`
	Complete        bool                      `json:"complete"`
}

type failureDetail struct {
	Category     string  `json:"category"`
	Phase        string  `json:"phase"`
	Profile      profile `json:"profile,omitempty"`
	Character    string  `json:"character,omitempty"`
	Operation    string  `json:"operation,omitempty"`
	Error        string  `json:"error,omitempty"`
	ErrorClass   string  `json:"error_class,omitempty"`
	Detail       string  `json:"detail,omitempty"`
	AtSeconds    float64 `json:"at_seconds,omitempty"`
	LastOpcode   int     `json:"last_opcode,omitempty"`
	LastOpcodeAt float64 `json:"last_opcode_at_seconds,omitempty"`
	LocalPort    int     `json:"local_port,omitempty"`
}

func (r *report) recordRefusal(category, detail string) {
	r.Refusals++
	if r.FailureDetails == nil {
		r.FailureDetails = make(map[string]map[string]int)
	}
	if r.FailureDetails[category] == nil {
		r.FailureDetails[category] = make(map[string]int)
	}
	r.FailureDetails[category][detail]++
}

// runCancelled is the report row for a run that stopped before it finished.
// An earlier failure stays the first one.
func runCancelled(category string, err error) failureDetail {
	return failureDetail{
		Category: category,
		Phase:    "shutdown",
		Error:    err.Error(),
		Detail:   "The run was cancelled before it finished.",
	}
}

func (r *round) collectResults(out *report, results <-chan outcome, bots int) {
	for range bots {
		out.addOutcome(<-results)
	}
	if out.PeakActive != 0 {
		out.MinActive = out.PeakActive - out.Losses
	}
	out.FirstFailure = r.firstFailure
	if err := r.ctx.Err(); err != nil {
		out.Failures["round_cancelled"]++
		if out.FirstFailure == nil {
			detail := runCancelled("round_cancelled", err)
			out.FirstFailure = &detail
		}
	}
	out.Complete = r.ctx.Err() == nil && out.MinActive == r.bots && out.DurationSeconds == r.duration.Seconds()
	for _, name := range actionNames {
		if out.Actions[name].Confirmed == 0 {
			out.Complete = false
		}
	}
}

func (out *report) addOutcome(res outcome) {
	if res.admitted {
		out.Admitted++
	}
	if res.lost {
		out.Losses++
	}
	if res.refusal != "" {
		out.recordRefusal(res.failure, res.refusal)
	}
	if res.failure != "" {
		out.Failures[res.failure]++
	}
	for i, name := range actionNames {
		n := out.Actions[name]
		n.Sent += res.actions[i].Sent
		n.Confirmed += res.actions[i].Confirmed
		out.Actions[name] = n
	}
}
