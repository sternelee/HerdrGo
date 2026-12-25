package panereaders

// An omp (oh-my-pi) goal that goes on, ported from alma's
// herdrtranscript keepgoing.go (foldPiLine, piOngoing,
// PiGoalBetweenRounds). omp writes a mode_change entry each time its goal
// is set, paused, resumed, met or dropped; while the mode is goal and the
// goal active, omp starts the next round by itself a moment after one ends,
// so a pane the core calls done is only between two rounds.

import (
	"math"
	"strconv"
	"strings"
)

// GoalStaleMs: how long after its last update a goal is still taken as
// running.
const GoalStaleMs = 7 * 24 * 60 * 60 * 1000

// PiGoalGapMs is how long after its transcript was last written an omp pane
// in an ongoing goal is still taken as between two rounds. omp starts the
// next round 800ms after one ends, but holds it back when the round before
// made no progress or something waits in the composer, and then writes
// nothing.
const PiGoalGapMs = 30_000

// Goal is an omp goal as its transcript last said.
type Goal struct {
	Objective string
	Status    string
	Since     float64 // ms
	At        float64 // ms of its last update
}

// Active reports whether the goal goes on now.
func (g *Goal) Active(now float64) bool {
	return g != nil && g.Status == "active" && now-g.At < GoalStaleMs
}

// PiGoalBetweenRounds is piGoalBetweenRounds: an omp (or pi) pane the core
// calls done is only between two rounds of its goal, which goes on, and the
// transcript was written to a moment ago.
func PiGoalBetweenRounds(goalGoesOn bool, writtenAt, now float64) bool {
	return goalGoesOn && now-writtenAt < PiGoalGapMs
}

// PiGoal reads an omp or pi session file's goal: the newest mode_change
// entry's mode and goal. nil when the session is in no goal mode.
func PiGoal(file string, now float64) *Goal {
	s := &piGoalState{now: now}
	for _, line := range TailLines(file, 0) {
		foldPiGoalLine(s, line)
	}
	return s.goal
}

type piGoalState struct {
	now  float64
	mode string
	goal *Goal
}

// foldPiGoalLine folds one omp session line into the state: {type:
// "mode_change", timestamp, mode: "goal"|"goal_paused"|"none"…, data:
// {goal: {objective, status, tokensUsed, …, createdAt, updatedAt}}}.
func foldPiGoalLine(s *piGoalState, line string) {
	if !strings.Contains(line, `"mode_change"`) {
		return
	}
	e := parseLine(line)
	if e == nil || e.Val("type") != "mode_change" {
		return
	}
	s.mode = orBlank(e.Val("mode"))
	at := lineTime(e, s.now)
	g := objOf(objOf(e.Val("data")).Val("goal"))
	switch {
	case g != nil:
		goal := &Goal{Status: "active", Since: at, At: at}
		goal.Objective = orBlank(g.Val("objective"))
		if v := orBlank(g.Val("status")); v != "" {
			goal.Status = v
		}
		if t := msOf(g.Val("createdAt")); t != nil {
			goal.Since = *t
		}
		if t := msOf(g.Val("updatedAt")); t != nil && *t > at {
			goal.At = *t
		}
		s.goal = goal
	case s.goal != nil && s.mode != "goal":
		// Out of goal mode with no goal said: the one there was no longer runs.
		goal := *s.goal
		if goal.Status == "active" {
			goal.Status = "paused"
		}
		goal.At = at
		s.goal = &goal
	}
}

// PiGoalGoesOn reports whether the session's goal mode is on and its goal
// still runs.
func PiGoalGoesOn(file string, now float64) bool {
	return PiGoal(file, now).Active(now)
}

// lineTime is the line's timestamp, else now.
func lineTime(line *Object, now float64) float64 {
	if s, ok := line.Val("timestamp").(string); ok {
		if t, ok := dateParseISO(s); ok {
			return t
		}
	}
	return now
}

// msOf is a time as an agent writes one: ms since the epoch or an ISO
// string; nil unless it is after the epoch.
func msOf(v any) *float64 {
	var t float64
	switch x := v.(type) {
	case float64:
		t = x
	case string:
		if isDigits(x) {
			t, _ = strconv.ParseFloat(x, 64)
		} else if p, ok := dateParseISO(x); ok {
			t = p
		} else {
			return nil
		}
	default:
		return nil
	}
	if math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 {
		return nil
	}
	return &t
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
