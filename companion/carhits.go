package main

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"time"
)

// What the player's car hit. "Your car just hit something" came for a curb and a bump in the road, and
// was all a passenger got for a run-over too. The plugin (carhit.h) now tells who or what the car touched in the last 3 s;
// here is which of it people in the car feel, and how it is said. With an older ViceNet.asi there is no list (nil) and
// everything goes by the game's bare flag, as before.

type CarHit struct {
	N    int64   `json:"n"`    // its number, always going up
	K    string  `json:"k"`    // p a person, v a vehicle, o an object, f something fixed (a wall)
	ID   string  `json:"id"`   // who (p, v)
	MK   string  `json:"mk"`   // the model (v, o)
	Sp   float64 `json:"sp"`   // the car's speed as it hit, m/s
	F    float64 `json:"f"`    // the game's own strength of it: a chair 53, a trash can 503, a dumpster 2107, a car 7482, a wall 14978
	Hurt bool    `json:"hurt"` // they lost health or went down
	Dead bool    `json:"dead"` // was dead already
}

const (
	hitForceSolid = 100  // a sign, a trash can
	hitForceLight = 300  // a chair, a cone: only a hard one
	hitForceFixed = 500  // no entity to go by
	hitForceOther = 1000 // a model not in the list: litter otherwise
	hitForceRam   = 1000 // another car into one standing still
)

// The game's own names of what stands in the streets, by what people call it ("=" solid, "~" light). Names, not keys:
// the key is worked out from the name.
//
//go:embed carhit_props.txt
var carHitPropsText string

type hitProp struct {
	noun  string
	light bool
}

var carHitProps = sync.OnceValue(func() map[string]hitProp {
	m := map[string]hitProp{}
	var p hitProp
	for _, l := range strings.Split(carHitPropsText, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if l[0] == '=' || l[0] == '~' {
			p = hitProp{l[1:], l[0] == '~'}
			continue
		}
		for _, n := range strings.Fields(l) {
			m[modelKeyOf(n)] = p
		}
	}
	return m
})

// carHitsKnown: the plugin tells what the player's car hits.
func carHitsKnown(s *Snapshot) bool { return s != nil && s.Player.Chits != nil }

// felt: a hit someone in the car notices.
func (h CarHit) felt() bool {
	moving := h.Sp >= carShoved
	switch h.K {
	case "p":
		return moving || h.Hurt
	case "v":
		return moving && h.F >= hitForceSolid || h.F >= hitForceRam
	case "f":
		return moving && h.F >= hitForceFixed
	case "o":
		p, ok := carHitProps()[normKey(h.MK)]
		need := float64(hitForceSolid)
		if !ok {
			need = hitForceOther
		} else if p.light {
			need = hitForceLight
		}
		return moving && h.F >= need
	}
	return false
}

// what: "a man", "another car", "a trash can", "something solid".
func (h CarHit) what(s *Snapshot) string {
	switch h.K {
	case "p":
		who := "a person"
		if p, ok := s.ped(h.ID); ok {
			who = pedLabel(p)
		}
		if h.Dead {
			return who + " who was already lying dead"
		}
		return who
	case "v":
		return "another vehicle"
	case "o":
		if p, ok := carHitProps()[normKey(h.MK)]; ok {
			return p.noun
		}
		return "some object"
	}
	return "something solid" // a wall, a barrier
}

// did: how it went, said of the car: "hit a trash can", "bumped into another vehicle".
func (h CarHit) did(s *Snapshot) string {
	w := h.what(s)
	switch {
	case h.K == "p" && h.Dead:
		return "ran over " + w
	case h.K == "p" && !h.Hurt && h.Sp < 5:
		return "bumped into " + w
	case h.K == "p" && h.Sp >= 10:
		return "hit " + w + " hard"
	case h.K != "p" && h.Sp < 5:
		return "bumped into " + w
	case h.K != "p" && h.Sp >= 15 && !h.small(playerOnBike(s)):
		return "crashed hard into " + w
	}
	return "hit " + w
}

// unnamed: the model of an object that carhit_props.txt doesn't have, "" = it has.
func (h CarHit) unnamed() string {
	if h.K != "o" {
		return ""
	}
	k := normKey(h.MK)
	if _, ok := carHitProps()[k]; ok {
		return ""
	}
	return k
}

// unnamedHits: a line for the log about each new hit on an object carhit_props.txt has no name for, to name it later: a tree at
// 32 mph was "some object". From the hits themselves, not from what a passenger feels: with nobody else in the car,
// "some object" at 44 mph left no model behind.
func unnamedHits(prev, cur *Snapshot) (lines []string) {
	if cur == nil {
		return
	}
	old := map[int64]bool{}
	if prev != nil {
		for _, h := range prev.Player.Chits {
			old[h.N] = true
		}
	}
	for _, h := range cur.Player.Chits {
		if k := h.unnamed(); k != "" && !old[h.N] && h.felt() {
			lines = append(lines, fmt.Sprintf("hit an object without a name here: model %s, %.1f m/s, strength %.0f, near %.1f, %.1f, %.1f",
				k, h.Sp, h.F, cur.Player.X, cur.Player.Y, cur.Player.Z))
		}
	}
	return
}

// "Your car just hit something" needs a car that moves. The game's flag means the car touched anything at all: someone sitting
// in the player's parked car asked "did we hit somebody?". A hit counts when the car was driving (3 m/s) in the last 3 seconds,
// or is moving as the flag comes on (2 m/s: a parked car that was rammed).
const (
	carDriving = 3.0
	carShoved  = 2.0
)

func carHitFelt(speed float64, movedAt, now time.Time) bool {
	return speed >= carShoved || now.Sub(movedAt) < 3*time.Second
}

// carHitFresh: how long a hit is what they feel (readGameMood).
const carHitFresh = 4 * time.Second

// small: a jolt, no accident. A passenger gasped for breath over a trash can:
// any hit at all made them "shaken", which is told to them as fear. Never a person, never another car running into this one.
// By the strength of it, which goes with the weight of what is moving, and by speed: less of both is enough on a bike.
func (h CarHit) small(bike bool) bool {
	fast, strong := 25.0, 10000.0 // a car into a fence 9312, into a parked car at 5 m/s 7482, into a barrier 14978
	if bike {
		fast, strong = 15, 2500
	}
	switch h.K {
	case "o":
		if carHitProps()[normKey(h.MK)].light {
			return true // a cone at 90 mph is still a cone
		}
		return h.Sp < 5 || h.Sp < fast && h.F < strong
	case "v", "f":
		return h.Sp >= carShoved && h.Sp < 5
	}
	return false
}

func (h CarHit) rank() float64 {
	switch {
	case h.K == "p" && !h.Dead:
		return 2e9
	case h.K == "p":
		return 1e9
	}
	return h.F
}

// carHitNow: of the player's car's hits after number `after`, the one that matters most (a person before a car, the
// harder one before the other); last is the newest number among them.
func carHitNow(s *Snapshot, after int64) (best CarHit, last int64, ok bool) {
	last = after
	if s == nil {
		return
	}
	for _, h := range s.Player.Chits {
		if h.N <= after || !h.felt() {
			continue
		}
		if !ok || h.rank() > best.rank() {
			best, ok = h, true
		}
		last = max(last, h.N)
	}
	return
}

// carHitOn: the player's car touched this person (alive) in the last seconds, and they felt it.
func carHitOn(s *Snapshot, id string, after int64) (CarHit, bool) {
	var best CarHit
	if s != nil {
		for _, h := range s.Player.Chits {
			if h.K == "p" && h.ID == id && h.N > after && h.N > best.N && !h.Dead && h.felt() {
				best = h
			}
		}
	}
	return best, best.N > 0
}

func carHitRecent(s *Snapshot, id string) bool {
	_, ok := carHitOn(s, id, 0)
	return ok
}

// playerOnBike: a motorcycle or a bicycle (the game's vehicle classes 8 and 13), or whoever rides with them is on one.
func playerOnBike(s *Snapshot) bool {
	if vi := s.Player.VInfo; vi != nil && vi.Cls != nil && (*vi.Cls == 8 || *vi.Cls == 13) {
		return true
	}
	for _, p := range s.Peds {
		if p.Inpv && p.Bike {
			return true
		}
	}
	return false
}

func playerRide(s *Snapshot) string {
	if playerOnBike(s) {
		return "bike"
	}
	return "car"
}

// crashSeenNote: they were told what was hit, and still said "What the hell was that?!" (a car at
// 49 mph): shock is fine, asking what it was isn't. Only when what they're told says it.
func crashSeenNote(s *Snapshot, told string) string {
	if h, _, ok := carHitNow(s, 0); ok && strings.Contains(told, h.what(s)) {
		return " You saw what it was (" + h.what(s) + "): be as shocked as you like, but don't ask what that was or what you hit."
	}
	return ""
}

// carHitInside: what someone in the player's car knows of it.
func carHitInside(s *Snapshot, p Ped, h CarHit) string {
	car := "the car you're in"
	switch bike := playerOnBike(s); {
	case bike && p.Drv:
		car = "the bike you're riding"
	case bike:
		car = "the bike you're on"
	case p.Drv:
		car = "the car you're driving"
	}
	if h.K == "v" && h.Sp < carShoved {
		return "another vehicle just ran into " + car
	}
	return car + " just " + h.did(s)
}

// carHitVictim: what the person who was hit knows of it.
func carHitVictim(s *Snapshot) string {
	if s.Player.Drv {
		return playerName() + "'s " + playerRide(s) + " just hit you"
	}
	return "the " + playerRide(s) + " " + playerName() + " is riding " + map[bool]string{true: "on", false: "in"}[playerOnBike(s)] + " just hit you"
}

// carTouched: did this one's car hit something? The player's own by what it hit, any other by the game's flag.
func carTouched(s *Snapshot, p Ped) bool {
	if p.Inpv && carHitsKnown(s) {
		_, _, ok := carHitNow(s, 0)
		return ok
	}
	return p.Vc
}

func playerCarTouched(s *Snapshot) bool {
	if carHitsKnown(s) {
		_, _, ok := carHitNow(s, 0)
		return ok
	}
	return s.Player.Vcol
}

// crashInto: " into another vehicle", for the story of a crash; "" = not known.
func crashInto(s *Snapshot) string {
	if h, _, ok := carHitNow(s, 0); ok {
		return " into " + h.what(s)
	}
	return ""
}

// noteCarHits: (gmoodMu held) what the player's car hit, for the mood of someone in it or of the one it hit.
func (st *gameMoodState) noteCarHits(s *Snapshot, p Ped, now time.Time) {
	if p.Inpv {
		if h, last, ok := carHitNow(s, st.hitN); ok {
			st.hitN = last
			small := h.small(playerOnBike(s))
			if small && !st.vcSmall && now.Sub(st.vcAt) < carHitFresh {
				return // bouncing off something right after a crash or a person: that one still counts
			}
			st.vcAt, st.vcWhy = now, carHitInside(s, p, h)
			st.vcPerson, st.vcSmall = h.K == "p" && !h.Dead, small
		}
		return
	}
	if p.Veh {
		return
	}
	if h, ok := carHitOn(s, p.ID, st.hitN); ok {
		st.hitN, st.hitvAt, st.hitvWhy = h.N, now, carHitVictim(s)
	}
}

// lastCarHit: the newest number there is: someone just met isn't told of what was before.
func lastCarHit(s *Snapshot) (n int64) {
	for _, h := range s.Player.Chits {
		n = max(n, h.N)
	}
	return
}
