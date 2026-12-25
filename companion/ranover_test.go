package main

import (
	"strings"
	"testing"
)

func TestPlayerRanOver(t *testing.T) {
	other := Ped{ID: "m", Human: true, Veh: true, Drv: true, Vc: true, X: 4}
	calm := other
	calm.Vc = false
	rider := Ped{ID: "r", Human: true, Veh: true, Inpv: true, Vc: true, X: 1} // in the player's own car
	for name, c := range map[string]struct {
		was, dmg, drv bool
		speed, x      float64
		others        []Ped
		want          bool
	}{
		"the other car, the player 3 m away":       {drv: true, speed: 12, x: 3, others: []Ped{other, rider}},
		"the player's car":                         {dmg: true, drv: true, speed: 12, x: 3, others: []Ped{calm, rider}, want: true},
		"the player's car, another one hit it too": {dmg: true, drv: true, speed: 12, x: 3, others: []Ped{other}, want: true},
		"hurt by the player before, now the other": {was: true, dmg: true, drv: true, speed: 12, x: 3, others: []Ped{other}},
		"hurt by the player before, and again":     {was: true, dmg: true, drv: true, speed: 12, x: 3, others: []Ped{calm, rider}, want: true},
		"the player is only riding along":          {dmg: true, speed: 12, x: 3},
		"far off":                                  {dmg: true, drv: true, speed: 12, x: 20},
		"standing still":                           {dmg: true, drv: true, x: 3},
	} {
		prev := &Snapshot{Player: Player{Veh: true, Drv: c.drv, Speed: c.speed}}
		cur := &Snapshot{Player: Player{Veh: true, Drv: c.drv, Speed: c.speed}, Peds: c.others}
		o, p := Ped{ID: "d", Human: true, HP: 200, Dmg: c.was, X: c.x}, Ped{ID: "d", Human: true, HP: 150, Dmg: c.dmg, Hitv: true, X: c.x}
		if got := playerRanOver(prev, cur, o, p); got != c.want {
			t.Error(name, got)
		}
	}
}

func TestHitByCarText(t *testing.T) {
	p := Ped{ID: "d", X: 5}
	if s := hitByCar(&Snapshot{Player: Player{Veh: true, Drv: true}}, p); !strings.Contains(s, "another car") {
		t.Fatal(s)
	}
	if s := hitByCar(&Snapshot{Player: Player{Veh: true}}, p); s != "got hit by a car" { // riding along: may be this very car
		t.Fatal(s)
	}
	if s := hitByCar(&Snapshot{}, p); s != "got hit by a car" {
		t.Fatal(s)
	}
}
