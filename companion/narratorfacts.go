package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// The narrator only got "Jason hit a man with their vehicle" and made up the rest: "crushed under the chassis",
// "a smear of red on the asphalt", for a man who was brushed at walking pace; a slow bump turned the car into scrap. What was hit, how
// fast, how the person is a second later and what state the car is in are known here: a touch isn't told at all, the rest comes with that.

const narrateTouch = 5.0 // m/s (11 mph): slower than this is a touch

// impactKind: "ped" somebody was hit by a car, "ride" the player's car hit something, "other" somebody else's crash, "" none of these.
func impactKind(e Event) string {
	switch e.Kind {
	case "car_hit", "world_player_hit_ped", "world_ped_hit_by_car":
		return "ped"
	case "crash", "world_player_crash", "world_player_big_crash":
		return "ride"
	case "world_car_crash", "world_bike_crash":
		return "other"
	}
	return ""
}

// impactFacts: what is known of a car hitting something, for the narrator; tell: false = nothing worth a line. s is the world as it
// happened, later the world about a second after.
func impactFacts(e Event, s, later *Snapshot) (facts string, tell bool) {
	kind := impactKind(e)
	if kind == "" || s == nil {
		return "", true
	}
	if later == nil {
		later = s
	}
	var l []string
	died, down := false, false
	person := func(id string) {
		p, ok := later.ped(id)
		if !ok {
			if p, ok = s.ped(id); !ok {
				return
			}
		}
		died, down = p.Dead, p.Down
		state := "is on their feet and not badly hurt"
		switch {
		case p.Dead:
			state = "is dead"
		case p.Down:
			state = "is knocked out, alive"
		case p.Ragdoll || p.Wr:
			state = "was knocked over, alive and conscious"
		case p.Veh:
			state = "is still in their seat, alive"
		}
		l = append(l, "The one it happened to "+state+".")
	}
	onFeet := func() bool { return len(l) > 0 && strings.Contains(l[0], "on their feet") }
	speed := func(sp float64) { l = append(l, fmt.Sprintf("Speed at the moment of the hit: %.0f mph.", sp*2.237)) }
	byPlayer := e.Kind != "world_ped_hit_by_car" && kind != "other"
	switch kind {
	case "ped":
		person(firstNonEmpty(e.Target, e.Originator))
		v, _ := s.ped(firstNonEmpty(e.Target, e.Originator))
		hit, ok := carHitOn(s, v.ID, 0)
		if byPlayer && (v.Veh || v.Inpv) { // their car, or riding along: what counts is the knock the car took
			hit, _, ok = carHitNow(s, 0)
			if ok && !died && !down && hit.small(playerOnBike(s)) {
				return "", false
			}
		} else if !died && !down && (ok && hit.Sp < narrateTouch || onFeet()) {
			return "", false
		}
		if ok {
			speed(hit.Sp)
		}
	case "ride":
		if h, _, ok := carHitNow(s, 0); ok && h.K != "p" {
			if h.small(playerOnBike(s)) {
				return "", false
			}
			l = append(l, "It hit "+h.what(s)+".") // the speed is in the event
		}
	case "other":
		if e.Originator != "" {
			person(e.Originator)
		}
	}
	if byPlayer && later.Player.Veh {
		if c := carShape(later.Player.VCare); c != "" {
			l = append(l, "The "+playerRide(later)+" "+c+".")
		}
	}
	rule := "Nobody died in this. No blood, no body, no massacre, no broken bones"
	if died {
		rule = "No gore"
	}
	return "\n## What is known about it (true, unlike any guess)\n" + strings.Join(append(l, rule+
		", and no wrecked, folded or scrapped car unless it says so above. Keep it as big as it was: a small knock gets a dry shrug, not a disaster."), "\n"), true
}

// carShape: how the player's car is after it, by its bodywork and engine; "" = not known.
func carShape(vc *VehCare) string {
	if vc == nil || !vc.In || vc.BH == nil && vc.EH == nil {
		return ""
	}
	worst := 1.0
	for _, h := range []*float64{vc.BH, vc.EH} {
		if h != nil {
			worst = math.Min(worst, *h)
		}
	}
	switch {
	case worst > 0.9:
		return "has hardly a scratch and drives fine"
	case worst > 0.6:
		return "is dented but drives fine"
	case worst > 0.3:
		return "is badly damaged but in one piece"
	}
	return "is close to a wreck"
}

// impactNote: impactFacts of something that just happened: it looks again a second later, when they've fallen or caught themselves.
func impactNote(e Event) (string, bool) {
	if impactKind(e) == "" {
		return "", true
	}
	s := currentWorld()
	time.Sleep(1200 * time.Millisecond)
	facts, tell := impactFacts(e, s, currentWorld())
	if !tell {
		docWrite("narrator", "a touch, not told: "+truncate(e.Text, 100))
	}
	return facts, tell
}
