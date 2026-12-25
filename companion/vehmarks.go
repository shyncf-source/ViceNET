package main

import "sync/atomic"

// "Hit by a vehicle" is a mark the game never takes off a person, and the plugin reads it only within 60 m of the
// player. Two companions, both run over once, were "hit by a car" and in a fight for eight seconds every time the player came back
// to their street; and whoever had the mark cried "hit by a car" at any wound at all.

const vehMarkRange = 55 // the plugin's 60 m, less what somebody moves between two readings

var lateVehMarks atomic.Pointer[map[string]bool]

// noteLateVehMarks: whose mark shows now only because they were too far off to read it the time before.
func noteLateVehMarks(prev, cur *Snapshot) {
	late := map[string]bool{}
	if prev != nil && cur != nil {
		far := map[string]bool{}
		for _, o := range prev.Peds {
			far[o.ID] = !o.Hitv && prev.distToPlayer(o) >= vehMarkRange
		}
		for _, p := range cur.Peds {
			if p.Hitv && far[p.ID] {
				late[p.ID] = true
			}
		}
	}
	lateVehMarks.Store(&late)
}

func lateVehMark(id string) bool {
	m := lateVehMarks.Load()
	return m != nil && (*m)[id]
}

// hitByRide: "Jason's bike", when what the player is in hit them a moment ago; "" = it didn't.
func hitByRide(s *Snapshot, p Ped) string {
	if _, ok := carHitOn(s, p.ID, 0); !ok {
		return ""
	}
	if s.Player.Drv {
		return playerName() + "'s " + playerRide(s)
	}
	return "the " + playerRide(s) + " " + playerName() + " is riding " + map[bool]string{true: "on", false: "in"}[playerOnBike(s)]
}

// carMovingBy: a car on the move right where they are.
func carMovingBy(s *Snapshot, p Ped) bool {
	for _, q := range s.Peds {
		if q.ID != p.ID && q.Veh && q.Drv && q.Vs > 3 && pedDist(p, q) < 6 {
			return true
		}
	}
	return false
}
