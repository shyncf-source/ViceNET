package main

import (
	"fmt"
	"time"
)

// (2.1.78) Talking to someone who's a way off, out of a fight: the speaker walks over to them first (runs when
// they're more than 20 m off, or it's urgent) and starts talking once they're there (within 3.5 m, or after
// 15 s at most). Not on the phone, not to themselves, not in a car (either of them), not in a fight, and not
// across more than 60 m (that's a shout, not a walk). A companion is held from following you while they walk
// over, and goes back to it once they're there.
// (2.2.36) the approach result, so a failed walk is never taken for being there: AlreadyInRange, Arrived, Failed,
// Cancelled, Suspended, TargetUnavailable, TimedOut, NotApplicable (no walk: together, in a car, too far...).
const (
	apInRange  = "AlreadyInRange"
	apArrived  = "Arrived"
	apFailed   = "Failed"
	apCancel   = "Cancelled"
	apSuspend  = "Suspended"
	apGone     = "TargetUnavailable"
	apTimedOut = "TimedOut"
	apNA       = "NotApplicable"
)

func walkOverToTalk(speaker, target string) string {
	if target == "" || target == "self" || target == "phone" || speaker == target {
		return apNA
	}
	s := currentWorld()
	if s == nil {
		return apNA
	}
	p, ok := s.ped(speaker)
	if !ok || p.Dead || p.Veh || p.Combat || p.Shoot || p.Flee || unconscious(p) || aimingAt(speaker) != "" {
		return apNA
	}
	pos := func(w *Snapshot) (float64, float64, float64, bool) {
		if target == "player" {
			return w.Player.X, w.Player.Y, w.Player.Z, !w.Player.Veh
		}
		t, ok := w.ped(target)
		return t.X, t.Y, t.Z, ok && !t.Dead && !t.Veh
	}
	tx, ty, tz, ok := pos(s)
	if !ok {
		return apGone
	}
	// (2.1.78) not when they're together: the people they're with ("Who they're with"), the same crew, or you
	// and your companions (a companion talking to you or to another companion)
	if target == "player" {
		if isCompanionID(speaker) {
			return apNA
		}
	} else {
		if isTogether(speaker, target) || (isCompanionID(speaker) && isCompanionID(target)) {
			return apNA
		}
		if t, ok := s.ped(target); ok && crewPair(p, t) {
			return apNA
		}
	}
	d := dist(p.X, p.Y, p.Z, tx, ty, tz)
	if d <= 5 {
		return apInRange
	}
	if d > 60 {
		return apNA
	}
	run := d > 20 || talkUrgent(speaker)
	if inTalk(speaker) {
		dropTalk(speaker) // its stop-and-face would cancel the walk; it's put back on arrival
	}
	// (2.2.26) a companion isn't made "busy" for the walk and freed on arrival any more (that sent them straight back
	// to you once they got there, mid-conversation): walking over to someone gives them a talk hold in ViceNet.asi
	// (the follow waits; every line to that person renews it; over when you're 50 m from where you stood)
	how := "walks"
	if run {
		how = "runs"
	}
	docWrite("turn", fmt.Sprintf("%s %s over to %s (%.0f m) to talk", npcName(speaker), how, npcName(target), d))
	var lastGo time.Time
	for t0 := time.Now(); time.Since(t0) < 15*time.Second; time.Sleep(400 * time.Millisecond) {
		w := currentWorld()
		if w == nil {
			continue
		}
		q, ok1 := w.ped(speaker)
		tx, ty, tz, ok2 := pos(w)
		if !ok2 {
			return apGone
		}
		if !ok1 || q.Dead || q.Combat || q.Veh {
			return apCancel
		}
		dd := dist(q.X, q.Y, q.Z, tx, ty, tz)
		if dd <= 3.5 {
			return apArrived
		}
		// (2.2.26) the locomotion controller said the walk is over (arrived, or it couldn't get there)
		if st := locoNow(speaker); !lastGo.IsZero() && st.At.After(lastGo) && (st.State == "completed" || st.State == "failed" || st.State == "cancelled" || st.State == "suspended") {
			switch st.State {
			case "completed":
				if dd <= 6 {
					return apArrived
				}
				return apFailed // "done" but not near them (they moved on): not there
			case "failed":
				return apFailed
			case "cancelled":
				return apCancel
			}
			return apSuspend
		}
		if lastGo.IsZero() {
			// (2.2.26) the game's route planner to the person themselves (round furniture, cars and walls; ViceNet.asi
			// stops them short and re-aims if the person moves on). A go-to a spot 2 m short of them, sent again every
			// 2 s, could put the spot inside a table or a car, and every new order made the game plan the route again.
			lastGo = time.Now()
			pace := ""
			if run && dd > 8 {
				pace = "run"
			}
			tid := target
			if tid == "player" {
				tid = noID
			}
			sendCmd("ACT", "approach", speaker, tid, pace)
		}
	}
	return apTimedOut
}
