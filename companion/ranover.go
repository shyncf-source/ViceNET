package main

import (
	"sync"
	"time"
)

// An NPC's car ran over a man while the player drove past, and everyone in the player's car said the player
// had "flattened" him: anybody hit by a vehicle within 8 m of the player's moving car was put down to the player. The game
// knows who it was: someone the player really ran over is marked as hurt by the player in the same moment (every real case
// in our logs of eleven days), someone another car hit isn't.

// playerRanOver: o is the person a moment ago, p now, just hit by a vehicle. Was it the player's, with the player driving?
func playerRanOver(prev, cur *Snapshot, o, p Ped) bool {
	pl, pp := cur.Player, prev.Player
	if touched, _ := playerCarHit(prev, cur, p); touched { // the game says it was this car (carhits.go)
		return pl.Drv
	}
	if !pl.Veh || !pl.Drv || pp.Speed <= 3 || dist(p.X, p.Y, p.Z, pl.X, pl.Y, pl.Z) >= 8 || !p.Dmg {
		return false
	}
	if !o.Dmg {
		return true
	}
	// hurt by the player before (the game never takes that mark back): theirs, unless another car right there hit something
	for _, q := range cur.Peds {
		if q.Veh && q.Drv && !q.Inpv && q.Vc && q.ID != p.ID && pedDist(p, q) < 10 {
			return false
		}
	}
	return true
}

// playerCarHit: did the player's car hit this person in the last seconds, hurting them; first: seen now for the first time.
func playerCarHit(prev, cur *Snapshot, p Ped) (touched, first bool) {
	h, ok := carHitOn(cur, p.ID, 0)
	if !ok || !h.Hurt {
		return false, false
	}
	for _, q := range prev.Player.Chits {
		if q.N == h.N && q.Hurt {
			return true, false
		}
	}
	return true, true
}

var runOverAt sync.Map // ped id -> when the player's car last hit them

// runOverNew: not the same run-over still going (someone under the car is touched again and again).
func runOverNew(id string) bool {
	now := time.Now()
	if v, ok := runOverAt.Swap(id, now); ok && now.Sub(v.(time.Time)) < 5*time.Second {
		return false
	}
	return true
}

// hitByCar: what the others are told: with the player driving close by and not to blame, that it was another car.
func hitByCar(cur *Snapshot, p Ped) string {
	if _, ok := carHitOn(cur, p.ID, 0); ok && !cur.Player.Drv {
		return "got hit by the " + playerRide(cur) + " " + playerName() + " is riding " + map[bool]string{true: "on", false: "in"}[playerOnBike(cur)]
	}
	if pl := cur.Player; pl.Veh && pl.Drv && !p.Dmg && dist(p.X, p.Y, p.Z, pl.X, pl.Y, pl.Z) < 30 {
		return "got hit by another car (not the one " + playerName() + " is driving)"
	}
	return "got hit by a car"
}
