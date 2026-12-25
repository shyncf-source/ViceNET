package main

import (
	"strings"
	"testing"
)

func TestNarratorKnowsHowHardItWas(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	world := func(p Ped, car float64, hits ...CarHit) *Snapshot {
		s := snap(p)
		s.Player.Veh, s.Player.Drv, s.Player.Chits = true, true, append([]CarHit{}, hits...)
		s.Player.VCare = &VehCare{In: true, BH: f(car), EH: f(1)}
		return s
	}
	man := func(change func(*Ped)) Ped {
		p := Ped{ID: "m", Human: true, Male: true, HP: 200}
		if change != nil {
			change(&p)
		}
		return p
	}
	fell := man(func(p *Ped) { p.Ragdoll = true })
	dead := man(func(p *Ped) { p.Dead = true })
	hitMan := Event{Kind: "world_player_hit_ped", Text: "Jason hit a man with their vehicle", Originator: "player", Target: "m"}
	crash := Event{Kind: "world_player_crash", Text: "Jason crashed their vehicle into another vehicle at 31 mph", Originator: "player"}
	touch := func(sp float64) CarHit { return CarHit{N: 1, K: "p", ID: "m", Sp: sp, F: 900, Hurt: true} }
	car := func(sp, force float64) CarHit { return CarHit{N: 1, K: "v", ID: "x", Sp: sp, F: force} }
	quiet := func(what string, e Event, s, later *Snapshot) {
		t.Helper()
		if facts, tell := impactFacts(e, s, later); tell {
			t.Errorf("%s: told (%s)", what, facts)
		}
	}
	told := func(what string, e Event, s, later *Snapshot, want ...string) {
		t.Helper()
		facts, tell := impactFacts(e, s, later)
		if !tell {
			t.Errorf("%s: not told", what)
		}
		for _, w := range want {
			if !strings.Contains(facts, w) {
				t.Errorf("%s: no %q in %q", what, w, facts)
			}
		}
	}

	quiet("a man brushed at 7 mph who stumbles", hitMan, world(fell, 1, touch(3)), world(fell, 1))
	quiet("a man who keeps his feet", hitMan, world(man(nil), 1, touch(7)), world(man(nil), 1))
	told("a man thrown over at 45 mph", hitMan, world(fell, 1, touch(20)), world(fell, 0.95), "45 mph", "knocked over, alive", "Nobody died", "hardly a scratch")
	told("killed, also slowly", hitMan, world(fell, 1, touch(3)), world(dead, 1), "is dead", "No gore")
	if facts, _ := impactFacts(hitMan, world(fell, 1, touch(20)), world(dead, 1)); strings.Contains(facts, "Nobody died") {
		t.Error("he did die: ", facts)
	}

	ram := Event{Kind: "car_hit", Text: "a man's car was hit by Jason's car", Originator: "player", Target: "m"}
	driver := man(func(p *Ped) { p.Veh = true })
	quiet("a tap on a bumper", ram, world(driver, 1, car(3, 900)), world(driver, 1))
	told("a real ram", ram, world(driver, 1, car(16, 9000)), world(driver, 0.7), "36 mph", "still in their seat", "dented")

	quiet("a wall touched at 9 mph", crash, world(man(nil), 1, CarHit{N: 1, K: "f", Sp: 4, F: 900}), nil)
	told("31 mph", crash, world(man(nil), 1, car(14, 9000)), world(man(nil), 0.8), "another vehicle", "dented but drives fine", "no wrecked")
	told("a wreck stays a wreck", crash, world(man(nil), 1, car(40, 90000)), world(man(nil), 0.1), "close to a wreck")

	taxi := Event{Kind: "world_ped_hit_by_car", Text: "a man got hit by a car", Originator: "m"}
	quiet("another car, still standing", taxi, world(fell, 1), world(man(nil), 1))
	told("another car, down", taxi, world(fell, 1), world(fell, 1), "knocked over")
	if facts, _ := impactFacts(taxi, world(fell, 1), world(fell, 1)); strings.Contains(facts, "scratch") {
		t.Error("the player's car has no part in it: ", facts)
	}
	if facts, tell := impactFacts(Event{Kind: "death", Originator: "player", Target: "m"}, world(dead, 1), nil); facts != "" || !tell {
		t.Error("only car hits")
	}
}
