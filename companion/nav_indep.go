package main

// (2.2.38) Independent NPC navigation: the trips of people who are NOT the player's companions, supervised here on
// top of ViceNet.asi's locomotion controller (route planner, progress-based stuck detection, staged recovery).
// Companion movement is not touched in any way: nothing here runs for a companion, and the companion follow,
// formation, catch-up, car and escort code is separate and unchanged.
//
// A trip ViceNet sends someone on (travel: walking to a spot) is one task with an owner. When the walk fails (no
// progress for 20 s after the asi's own recoveries, or the one they walked to went away), the task:
//   1. waits a cooldown (10 s), then asks for the route again from where they are now (the destination is checked
//      by the asi against the game's safe spots each time);
//   2. a second failure on a far trip (over 60 m left): they take their own car (the travel path), never someone
//      else's; on a short one, one last try to the reachable spot nearest the goal;
//   3. a third failure: given up, said in the log, and left where they are (never teleported).
// Diagnostics: GET /api/v1/navigation/tasks (each task, its attempts, why it failed).

import (
	"fmt"
	"math"
	"sync"
	"time"
)

type navTask struct {
	Key      string    `json:"key"`
	PedID    string    `json:"ped"`
	Name     string    `json:"name"`
	Owner    string    `json:"owner"`
	X        float64   `json:"x"`
	Y        float64   `json:"y"`
	Z        float64   `json:"z"`
	Run      bool      `json:"run"`
	State    string    `json:"state"` // walking, retrying, driving, arrived, gave_up
	Attempts int       `json:"attempts"`
	Why      string    `json:"why,omitempty"`
	Req      int       `json:"req"` // the asi's number for the walk this task is on now (0: not started yet)
	Started  time.Time `json:"started"`
	LastTry  time.Time `json:"last_try"`
	Log      []string  `json:"log,omitempty"`
}

var (
	navMu    sync.Mutex
	navTasks = map[string]*navTask{} // ped id -> their trip
)

func (t *navTask) note(s string) {
	t.Log = append(t.Log, time.Now().Format("15:04:05")+" "+s)
	if len(t.Log) > 12 {
		t.Log = t.Log[len(t.Log)-12:]
	}
}

// navStart: an independent person's walk to x,y,z is supervised (never a companion's).
func navStart(n NPC, x, y, z float64, run bool, owner string) {
	if n.ID == "" || isCompanionNPC(n) {
		return
	}
	navMu.Lock()
	defer navMu.Unlock()
	t := navTasks[n.ID]
	if t != nil && t.State != "arrived" && t.State != "gave_up" && math.Hypot(t.X-x, t.Y-y) < 3 {
		return // the same trip
	}
	t = &navTask{Key: n.Key, PedID: n.ID, Name: n.Name, Owner: owner, X: x, Y: y, Z: z, Run: run, State: "walking", Attempts: 1, Started: time.Now(), LastTry: time.Now()}
	t.note(fmt.Sprintf("walking to %.0f,%.0f (%s)", x, y, owner))
	navTasks[n.ID] = t
	if len(navTasks) > 120 {
		for k, v := range navTasks {
			if time.Since(v.LastTry) > 20*time.Minute {
				delete(navTasks, k)
			}
		}
	}
}

// navOnLoco: the asi's report on a walk, for a supervised trip.
func navOnLoco(id string, req int, owner, ev, why string) {
	if owner != "goto" {
		return
	}
	navMu.Lock()
	t := navTasks[id]
	if t == nil || t.State == "arrived" || t.State == "gave_up" || t.State == "driving" {
		navMu.Unlock()
		return
	}
	if ev == "started" { // the walk this task asked for (the first one started after it)
		if t.Req == 0 {
			t.Req = req
		}
		navMu.Unlock()
		return
	}
	if t.Req == 0 && ev == "completed" && why == "already there" {
		t.Req = req // asked for a spot they were already at: done
	}
	if t.Req == 0 || req != t.Req { // an older walk of theirs ending, not this one
		navMu.Unlock()
		return
	}
	switch ev {
	case "completed":
		t.State = "arrived"
		t.note("arrived")
		navMu.Unlock()
		return
	case "suspended", "cancelled":
		if why != "in a vehicle" {
			t.State, t.Why = "gave_up", "taken over: "+why // someone else's order now: theirs to run
			t.note(t.Why)
		}
		navMu.Unlock()
		return
	case "failed":
	default:
		navMu.Unlock()
		return
	}
	t.Why = why
	t.note("walk failed: " + why)
	attempt := t.Attempts
	cp := *t
	t.State = "retrying"
	navMu.Unlock()
	go navRecover(cp, attempt)
}

func navRecover(t navTask, attempt int) {
	time.Sleep(10 * time.Second) // cooldown: never asked again at once
	s := currentWorld()
	if s == nil {
		return
	}
	p, ok := s.ped(t.PedID)
	n := npcSnapshot(t.PedID)
	if !ok || p.Dead || p.Combat || n.Key == "" || isCompanionNPC(n) || p.Follower || p.Guard {
		navFinish(t.PedID, "gave_up", "not around, down, fighting or now a companion")
		return
	}
	left := math.Hypot(p.X-t.X, p.Y-t.Y)
	if left < 3 {
		navFinish(t.PedID, "arrived", "close enough")
		return
	}
	arg := fmt.Sprintf("%.1f,%.1f,%.1f", t.X, t.Y, t.Z)
	if t.Run {
		arg += ",run"
	}
	switch {
	case attempt == 1:
		navBump(t.PedID, "route asked for again from where they are")
		act("goto", n, "", arg)
	case attempt == 2 && left > 60 && !p.Veh:
		navFinish(t.PedID, "driving", "far to go: their own car")
		travelMu.Lock()
		busy := travelPending[n.Key]
		travelPending[n.Key] = true
		travelMu.Unlock()
		if !busy {
			go fetchOwnCarAndDrive(n, t.X, t.Y, t.Z)
		}
	case attempt == 2:
		// a nearer spot on the way, 3/4 of the way toward the goal: the asi checks it against the game's safe spots
		mx, my := p.X+(t.X-p.X)*0.75, p.Y+(t.Y-p.Y)*0.75
		navBump(t.PedID, "toward a reachable spot nearer the goal")
		act("goto", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", mx, my, t.Z))
	default:
		navFinish(t.PedID, "gave_up", "three walks failed: left where they are")
		docWrite("travel", n.Name+": couldn't get to where they were going (three tries): left where they are")
	}
}

func navBump(id, what string) {
	navMu.Lock()
	defer navMu.Unlock()
	if t := navTasks[id]; t != nil {
		t.Attempts++
		t.LastTry, t.State, t.Req = time.Now(), "walking", 0
		t.note(what)
	}
}

func navFinish(id, state, why string) {
	navMu.Lock()
	defer navMu.Unlock()
	if t := navTasks[id]; t != nil {
		t.State, t.Why = state, why
		t.note(state + ": " + why)
	}
}

func navTaskList() []navTask {
	navMu.Lock()
	defer navMu.Unlock()
	out := make([]navTask, 0, len(navTasks))
	for _, t := range navTasks {
		out = append(out, *t)
	}
	return out
}
