package main

import (
	"fmt"
	"math"
	"sync"
	"time"
)

// Driving sense (2.0.9).
//
// 1. Crashing over and over: every time a driver's car hits something (the snapshot's "vc" flag) is counted per
//    driver. Two or more in the last 90 s is something they know about (it's in their prompt: crashNote), and
//    the third one in a short stretch makes them say something about it (npc_keeps_crashing event).
//
// 2. "Close enough": distances the way a person judges them. 100 ft (about 30 m) from a place is there; 200 ft
//    (about 61 m) is close, and good enough once the car's been crawling for a few seconds; 300 ft (about 91 m)
//    is good enough when the traffic ahead is bad (lots of cars around and they're barely moving).
//
// 3. Park, then walk: a place's point is often inside the building, so driving AT it put cars on the sidewalk
//    and into the front door. Drivers now aim for the road in front of the place (the nearest road node), call
//    it arrived by the distances above, pull over (brake to a stop), get out and walk the rest.

const (
	ftClose   = 30.5 // 100 ft
	ftSorta   = 61.0 // 200 ft
	ftTraffic = 91.4 // 300 ft
)

// ---------------------------------------------------------------- crashing over and over

var (
	crMu     sync.Mutex
	crHits   = map[string][]time.Time{} // driver ped id -> hits
	crWas    = map[string]bool{}        // vc flag last snapshot
	crSpoken = map[string]time.Time{}
)

func detectDriving(prev, cur *Snapshot) {
	now := time.Now()
	crMu.Lock()
	var speak []string
	seen := map[string]bool{}
	for _, p := range cur.Peds {
		if !p.Veh || !p.Drv || p.Dead {
			continue
		}
		seen[p.ID] = true
		was := crWas[p.ID]
		hit := carTouched(cur, p) // the player's car: not a curb
		crWas[p.ID] = hit
		if !hit || was {
			continue // only a new hit counts, not the same one held over several snapshots
		}
		l := crHits[p.ID]
		if len(l) > 0 && now.Sub(l[len(l)-1]) < 1500*time.Millisecond {
			continue
		}
		var keep []time.Time
		for _, t := range l {
			if now.Sub(t) < 90*time.Second {
				keep = append(keep, t)
			}
		}
		keep = append(keep, now)
		crHits[p.ID] = keep
		if len(keep) >= 3 && now.Sub(crSpoken[p.ID]) > 2*time.Minute {
			crSpoken[p.ID] = now
			speak = append(speak, p.ID)
		}
	}
	for id := range crWas {
		if !seen[id] {
			delete(crWas, id)
		}
	}
	crMu.Unlock()
	for _, id := range speak {
		p, _ := cur.ped(id)
		n := npcSnapshot(id)
		known := n.VNID != "" || p.Follower || p.Guard || p.Inpv
		addEventData(cur, "npc_keeps_crashing", "keepscrash-"+id, 2*time.Minute, 2, npcName(id)+" keeps crashing into things while driving", p.X, p.Y, p.Z, []string{id}, false, map[string]any{"hits": 3})
		if known {
			addMemory(id, "You kept crashing into things while driving.")
			trig := "(You've crashed into things three times in the last minute or so while driving. You know it. React right now, as the driver: own it, blame the traffic or the car, or get rattled - whatever's you.)"
			tgt := "player"
			if !p.Inpv { // (2.2.39) the player isn't in their car: whoever's riding with them, or to themselves (was: the player anyway)
				tgt = autoRecipient("", "")
				if cs := recipientCandidates(cur, id); len(cs) == 0 || (len(cs) == 1 && cs[0] == "player") {
					tgt = "self"
				}
			}
			pid := id
			go requestSpeak(P2Urgent, "keeps-crashing", trig, 0, func(t *SpeechTurn) { npcRespondT(pid, tgt, trig, 1, t) })
		}
	}
}

// crashNote: for their prompt, while it's fresh.
func crashNote(id string) []string {
	crMu.Lock()
	defer crMu.Unlock()
	n := 0
	for _, t := range crHits[id] {
		if time.Since(t) < 90*time.Second {
			n++
		}
	}
	switch {
	case n >= 3:
		return []string{fmt.Sprintf("You've hit things %d times in the last minute and a half while driving. You know you keep crashing.", n)}
	case n == 2:
		return []string{"You've bumped into things twice in the last minute or so while driving."}
	}
	return nil
}

// ---------------------------------------------------------------- close enough

// trafficAround: other cars within 45 m of (x,y), from the vehicles the game reports around the player (so it's
// only known near the player: elsewhere it reads as light traffic).
func trafficAround(s *Snapshot, x, y float64, self string) int {
	if s == nil {
		return 0
	}
	c := 0
	for _, v := range s.Vehs {
		if v.Driver != "" && v.Driver == self {
			continue
		}
		if math.Hypot(v.X-x, v.Y-y) < 45 {
			c++
		}
	}
	return c
}

// closeEnough: arrived, by how a person judges it.
func closeEnough(d float64, slowFor time.Duration, traffic int) bool {
	switch {
	case d <= ftClose:
		return true
	case d <= ftSorta && slowFor >= 4*time.Second:
		return true
	case d <= ftTraffic && traffic >= 6 && slowFor >= 3*time.Second:
		return true
	}
	return false
}

// proximityText: how close a place is, in a person's words (for prompts).
func proximityText(d float64, traffic int) string {
	ft := d * 3.281
	switch {
	case d <= ftClose:
		return fmt.Sprintf("about %.0f ft away: you're there", ft)
	case d <= ftSorta:
		return fmt.Sprintf("about %.0f ft away: close", ft)
	case d <= ftTraffic && traffic >= 6:
		return fmt.Sprintf("about %.0f ft away, and traffic's bad: close enough to park and walk", ft)
	case d <= ftTraffic:
		return fmt.Sprintf("about %.0f ft away: nearly there", ft)
	case d < 800:
		return fmt.Sprintf("about %.0f ft away", math.Round(ft/50)*50)
	}
	return fmt.Sprintf("about %.1f miles away", d/1609)
}

// ---------------------------------------------------------------- park, then walk

type parkRun struct {
	x, y, z    float64
	name       string
	walk       bool
	px, py, pz float64 // where to pull over (the road in front of the place)
	parkFor    [2]float64
	changed    bool
}

var (
	parkMu   sync.Mutex
	parkRuns = map[string]*parkRun{} // NPC key -> drive in progress
)

// parkSpot: the road in front of (x,y,z): the nearest road node, when there's one within 70 m; else the place.
func parkSpot(x, y, z float64) (float64, float64, float64) {
	if rx, ry, rz, _, ok := roadNode(x, y, z); ok && math.Hypot(rx-x, ry-y) < 70 {
		return rx, ry, rz
	}
	return x, y, z
}

// driveParkWalk: n (already in a car) drives to the place, pulls over close to it, and (walk) gets out and
// walks the rest. Calling it again while they're on the way just changes where they're going.
func driveParkWalk(n NPC, x, y, z float64, name string, walk bool) {
	parkMu.Lock()
	if r := parkRuns[n.Key]; r != nil {
		r.x, r.y, r.z, r.name, r.walk, r.changed = x, y, z, name, walk, true
		parkMu.Unlock()
		return
	}
	r := &parkRun{x: x, y: y, z: z, name: name, walk: walk}
	parkRuns[n.Key] = r
	parkMu.Unlock()
	go r.run(n.Key)
}

// drivingTo: where someone is driving right now (for their prompt).
func drivingTo(key string) (*parkRun, bool) {
	parkMu.Lock()
	defer parkMu.Unlock()
	r := parkRuns[key]
	if r == nil {
		return nil, false
	}
	c := *r
	return &c, true
}

func (r *parkRun) run(key string) {
	defer func() { parkMu.Lock(); delete(parkRuns, key); parkMu.Unlock() }()
	var lastCmd time.Time
	var slowSince time.Time
	var lx, ly float64
	var lt time.Time
	for t0 := time.Now(); time.Since(t0) < 12*time.Minute; time.Sleep(time.Second) {
		parkMu.Lock()
		x, y, z, walk, name := r.x, r.y, r.z, r.walk, r.name
		need := r.parkFor != [2]float64{x, y}
		parkMu.Unlock()
		if need {
			px, py, pz := parkSpot(x, y, z)
			parkMu.Lock()
			r.px, r.py, r.pz, r.parkFor = px, py, pz, [2]float64{x, y}
			parkMu.Unlock()
			lastCmd = time.Time{}
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		n := npcSnapshot(key)
		p, ok := s.ped(n.ID)
		if !ok {
			continue // out of the snapshot's range: the driving task keeps them going
		}
		if p.Dead || p.Combat {
			return
		}
		arg := fmt.Sprintf("%.1f,%.1f,%.1f", x, y, z)
		if !p.Veh {
			sendCmd("ACT", "goto", p.ID, noID, arg) // out of the car already: walk the rest
			return
		}
		// speed from how far they moved (the game's speed is only read close to the player)
		now := time.Now()
		sp := 0.0
		if !lt.IsZero() {
			sp = math.Hypot(p.X-lx, p.Y-ly) / now.Sub(lt).Seconds()
		}
		lx, ly, lt = p.X, p.Y, now
		if sp < 2.2 {
			if slowSince.IsZero() {
				slowSince = now
			}
		} else {
			slowSince = time.Time{}
		}
		slowFor := time.Duration(0)
		if !slowSince.IsZero() {
			slowFor = now.Sub(slowSince)
		}
		d := math.Hypot(p.X-x, p.Y-y)
		parkMu.Lock()
		px, py, pz := r.px, r.py, r.pz
		parkMu.Unlock()
		traffic := trafficAround(s, p.X, p.Y, p.ID)
		if closeEnough(d, slowFor, traffic) || math.Hypot(p.X-px, p.Y-py) < 7 {
			sendCmd("ACT", "park", p.ID, noID, "")
			for w := 0; w < 8; w++ {
				time.Sleep(700 * time.Millisecond)
				if w := currentWorld(); w != nil {
					if q, ok := w.ped(p.ID); ok && q.Vs < 0.8 {
						break
					}
				}
			}
			docWrite("travel", fmt.Sprintf("%s pulled over %s from %s", n.Name, proximityText(d, traffic), firstNonEmpty(name, "where they were going")))
			if walk {
				sendCmd("ACT", "leave_vehicle", p.ID, noID, "")
				time.Sleep(3 * time.Second)
				sendCmd("ACT", "goto", p.ID, noID, arg)
			}
			return
		}
		if time.Since(lastCmd) > 12*time.Second {
			lastCmd = time.Now()
			sendCmd("ACT", "drive_car", p.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f,5", px, py, pz))
		}
	}
}

// driveNote: for the driver's prompt: where they're headed and how close it is.
func driveNote(key, id string) []string {
	r, ok := drivingTo(key)
	if !ok {
		return nil
	}
	s := currentWorld()
	if s == nil {
		return nil
	}
	p, ok := s.ped(id)
	if !ok {
		return nil
	}
	d := math.Hypot(p.X-r.x, p.Y-r.y)
	return []string{fmt.Sprintf("You're driving to %s: %s. You'll park on the street nearby and walk in.", firstNonEmpty(r.name, "where you're going"), proximityText(d, trafficAround(s, p.X, p.Y, p.ID)))}
}
