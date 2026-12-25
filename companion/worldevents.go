package main

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// World events (1.13): the things that happen on Vice City's streets, detected from what ViceNet.asi reads every
// snapshot (vehicle speeds, collisions, burnouts, horns, fires, rollovers, people hit by cars, bikers coming off).
// Each becomes an event NPCs around witness and may react to; the serious ones the player causes (a crash, running
// someone over) are narrated, and whoever rides with the player reacts.

type worldEventDef struct {
	ID, Name, Description string
	Importance            int
	Narrate               bool // direct narration (serious)
}

var worldEventCatalog = []worldEventDef{
	{"player_crash", "Player crash", "The player's vehicle hits something hard (a sudden stop at speed).", 4, true},
	{"player_big_crash", "Player big crash", "A high-speed crash, a rollover or the engine wrecked.", 5, true},
	{"player_hit_ped", "Player hits someone", "The player runs into or over a person with a vehicle.", 5, true},
	{"player_vehicle_fire", "Player's vehicle on fire", "The player's vehicle catches fire.", 5, true},
	{"player_burnout", "Player burnout", "The player does a burnout (tires screeching).", 2, false},
	{"car_crash", "Car crash nearby", "A vehicle nearby stops dead at speed: a crash.", 3, true},
	{"bike_crash", "Biker wipes out", "Someone on a motorbike or bicycle comes off it at speed.", 3, true},
	{"ped_hit_by_car", "Someone hit by a car", "A person nearby gets hit by a vehicle.", 4, true},
	{"burnout", "Burnout nearby", "A driver nearby does a burnout: tires screeching, smoke.", 2, false},
	{"horn", "Horn", "A driver nearby leans on the horn.", 1, false},
	{"vehicle_fire", "Vehicle on fire", "A vehicle nearby is on fire.", 4, true},
	{"rollover", "Vehicle rolled over", "A vehicle nearby rolled over.", 4, true},
	{"speeding", "Speeding past", "A vehicle tears past very fast close by.", 1, false},
	{"player_in_their_car", "Player takes someone's car", "The player gets into a car that belongs to someone (a companion's own car).", 3, false},
}

func worldEventOn(id string) bool {
	c := C()
	if !c.WorldEvents {
		return false
	}
	for _, x := range c.WorldEventsOff {
		if x == id {
			return false
		}
	}
	return true
}

func worldEventDefOf(id string) worldEventDef {
	for _, d := range worldEventCatalog {
		if d.ID == id {
			return d
		}
	}
	return worldEventDef{ID: id, Importance: 2}
}

func fireWorldEvent(s *Snapshot, id, key string, cooldown time.Duration, text string, x, y, z float64, actors []string) {
	if !worldEventOn(id) {
		return
	}
	d := worldEventDefOf(id)
	addEvent(s, "world_"+id, key, cooldown, d.Importance, text, x, y, z, actors, d.Narrate && C().Narration)
	switch id {
	case "car_crash", "bike_crash", "rollover", "vehicle_fire":
		// (2.0.4) an accident scene: the people who saw it say something
		ex := ""
		if len(actors) > 0 {
			ex = actors[0]
		}
		go func() {
			if v, ok := accidentAt.Load("scene|" + key); ok && time.Since(v.(time.Time)) < 30*time.Second {
				return
			}
			accidentAt.Store("scene|"+key, time.Now())
			time.Sleep(1500 * time.Millisecond)
			witnessesReact(x, y, z, ex, text)
		}()
	}
	if len(actors) > 0 && actors[0] == "player" {
		go passengersReact(text, d.Importance)
	}
}

// passengersReact: whoever rides in the player's vehicle says something about what just happened.
func passengersReact(what string, importance int) {
	s := currentWorld()
	if s == nil || importance < 3 {
		return
	}
	var riders []Ped
	for _, p := range s.Peds {
		if p.Inpv && !p.Dead && p.Human {
			riders = append(riders, p)
		}
	}
	if len(riders) == 0 {
		return
	}
	sort.Slice(riders, func(i, j int) bool { return riders[i].Follower && !riders[j].Follower })
	r := riders[0]
	getNPC(r.ID)
	trig := fmt.Sprintf("You're riding in %s's vehicle, %s is driving, and this just happened: %s. React to it right now, to %s.", playerName(), playerName(), what, playerName())
	if !s.Player.Drv {
		trig = fmt.Sprintf("You're riding in a car %s is NOT driving (%s is a passenger too) and this just happened: %s. React to it right now.", playerName(), playerName(), what)
		if r.Drv {
			return // the driver is handled by npcDriverCrashReact
		}
	}
	trig += crashSeenNote(s, what)
	requestSpeak(P2Urgent, "passenger", trig, 0, func(t *SpeechTurn) { npcRespondT(r.ID, "player", trig, 0, t) })
}

var (
	lastVs   = map[string]float64{}
	lastBike = map[string]bool{}
)

func detectWorldEvents(prev, cur *Snapshot) {
	if prev == nil || cur == nil || !C().WorldEvents {
		return
	}
	pl, pp := cur.Player, prev.Player
	near := nearbyR() * 2.5
	// (2.1.49) the player got into someone's own car (a companion's that ViceNet spawned for them): everyone
	// around knows whose car that is
	if pl.Veh && !pp.Veh {
		if own, ok := playerCarOwner(cur); ok {
			fireWorldEvent(cur, "player_in_their_car", "pown-"+own.Key, 2*time.Minute, playerName()+" got into "+own.Name+"'s own car"+map[bool]string{true: " and is driving it", false: ""}[pl.Drv], pl.X, pl.Y, pl.Z, []string{"player"})
		}
	}
	// the player's vehicle: driven by the player, or (2.0.6) by an NPC with the player as a passenger
	if pl.Veh && pp.Veh {
		drop := pp.Speed - pl.Speed
		driver, dname := "player", playerName()
		if !pl.Drv {
			driver, dname = "", "the driver"
			for _, q := range cur.Peds {
				if q.Inpv && q.Drv && !q.Dead {
					driver, dname = q.ID, npcName(q.ID)
				}
			}
		}
		whose := playerName() + "'s vehicle"
		if driver != "player" {
			whose = "the car " + dname + " was driving (" + playerName() + " riding along)"
		}
		crashed := false
		switch {
		case (drop > 14 && pp.Speed > 18) || (pl.Vroll && !pp.Vroll) || (pl.Veng != nil && pp.Veng != nil && *pp.Veng-*pl.Veng > 300):
			crashed = true
			fireWorldEvent(cur, "player_big_crash", "pcrash", 15*time.Second, fmt.Sprintf("%s smashed %s%s at %.0f mph", dname, map[bool]string{true: "their vehicle", false: "the car with " + playerName() + " in it"}[driver == "player"], crashInto(cur), pp.Speed*2.237), pl.X, pl.Y, pl.Z, []string{firstNonEmpty(driver, "player")})
		case drop > 7 && pp.Speed > 9 && (playerCarTouched(cur) || drop > 10):
			crashed = true
			fireWorldEvent(cur, "player_crash", "pcrash", 15*time.Second, fmt.Sprintf("%s crashed %s%s at %.0f mph", dname, map[bool]string{true: "their vehicle", false: "the car"}[driver == "player"], firstNonEmpty(crashInto(cur), " into something"), pp.Speed*2.237), pl.X, pl.Y, pl.Z, []string{firstNonEmpty(driver, "player")})
		}
		if crashed {
			lastOwnCrash = time.Now() // (2.0.6) the other car in it is part of this crash, not a new one
			if driver != "player" && driver != "" {
				go npcDriverCrashReact(driver, pp.Speed*2.237)
			}
		}
		if pl.Vfire && !pp.Vfire {
			fireWorldEvent(cur, "player_vehicle_fire", "pfire", 30*time.Second, whose+" caught fire", pl.X, pl.Y, pl.Z, []string{"player"})
		}
		if pl.Vbo && !pp.Vbo && pl.Drv {
			fireWorldEvent(cur, "player_burnout", "pburn", 20*time.Second, playerName()+" did a burnout, tires screaming", pl.X, pl.Y, pl.Z, []string{"player"})
		}
	}
	old := map[string]Ped{}
	for _, p := range prev.Peds {
		old[p.ID] = p
	}
	for _, p := range cur.Peds {
		o, seen := old[p.ID]
		if !seen || !p.Human || cur.distToPlayer(p) > near {
			continue
		}
		who := pedLabel(p)
		// hit by a vehicle: by the player's (driving close and fast) or someone else's
		// (2.1.49) only someone on foot who really went down or lost health: a passenger in a car (yours included:
		// "you hit me with the car" from Camila riding with you) or someone the game flags without anything
		// happening isn't hit by a car
		// by the player's car, also a second time (the game's own mark never goes)
		touched, first := playerCarHit(prev, cur, p)
		if (p.Hitv && !o.Hitv && !lateVehMark(p.ID) || first) && !p.Wrp && !o.Wrp && !p.Veh && !o.Veh && !p.Inpv && !o.Inpv && (first || p.Ragdoll || (o.HP > 0 && p.HP < o.HP)) && (!touched || runOverNew(p.ID)) { // (2.0.89) not from a ViceNet teleport into a car
			if playerRanOver(prev, cur, o, p) { // ranover.go: not another car close by
				fireWorldEvent(cur, "player_hit_ped", "phit-"+p.ID, map[bool]time.Duration{true: 5 * time.Second, false: time.Minute}[touched], fmt.Sprintf("%s hit %s with their vehicle", playerName(), who), p.X, p.Y, p.Z, []string{"player", p.ID})
				noteOrdeal(p.ID, "got hit by "+playerName()+"'s car") // (2.1.91)
				go accidentReact(p.ID, fmt.Sprintf("%s hit %s with their vehicle", playerName(), who), true)
			} else {
				fireWorldEvent(cur, "ped_hit_by_car", "hit-"+p.ID, time.Minute, who+" "+hitByCar(cur, p), p.X, p.Y, p.Z, []string{p.ID})
				noteOrdeal(p.ID, "got hit by a car") // (2.1.91)
				go accidentReact(p.ID, who+" "+hitByCar(cur, p), false)
			}
		}
		if p.Inpv {
			continue // the player's own vehicle is handled above
		}
		// vehicles around (2.0.6: not the other car in the player's own crash, a moment ago and right there)
		if pl.Veh && time.Since(lastOwnCrash) < 4*time.Second && dist(p.X, p.Y, p.Z, pl.X, pl.Y, pl.Z) < 20 {
			continue
		}
		if p.Veh && o.Veh && o.Vs > 12 && o.Vs-p.Vs > 9 {
			if o.Bike || p.Bike {
				fireWorldEvent(cur, "bike_crash", "bcrash-"+p.ID, time.Minute, who+" crashed their bike", p.X, p.Y, p.Z, []string{p.ID})
			} else {
				fireWorldEvent(cur, "car_crash", "crash-"+p.ID, time.Minute, "A car crashed nearby ("+who+" was driving)", p.X, p.Y, p.Z, []string{p.ID})
			}
		}
		if o.Veh && o.Bike && !p.Veh && (p.Ragdoll || o.Vs > 8) {
			fireWorldEvent(cur, "bike_crash", "bcrash-"+p.ID, time.Minute, who+" came off their bike", p.X, p.Y, p.Z, []string{p.ID})
		}
		if p.Bo && !o.Bo {
			fireWorldEvent(cur, "burnout", "burn-"+p.ID, 45*time.Second, who+" is doing a burnout, tires screeching and smoking", p.X, p.Y, p.Z, []string{p.ID})
		}
		if p.Hn && !o.Hn {
			fireWorldEvent(cur, "horn", "horn-"+p.ID, 30*time.Second, who+" is leaning on the horn", p.X, p.Y, p.Z, []string{p.ID})
		}
		if p.Vf && !o.Vf {
			fireWorldEvent(cur, "vehicle_fire", "vfire-"+p.ID, 2*time.Minute, "A vehicle is on fire ("+who+"'s)", p.X, p.Y, p.Z, []string{p.ID})
		}
		if p.Vr && !o.Vr {
			fireWorldEvent(cur, "rollover", "roll-"+p.ID, 2*time.Minute, who+"'s vehicle rolled over", p.X, p.Y, p.Z, []string{p.ID})
		}
		if p.Veh && p.Vs > 30 && cur.distToPlayer(p) < 15 && !pl.Veh {
			fireWorldEvent(cur, "speeding", "speed-"+p.ID, time.Minute, fmt.Sprintf("A car tore past at about %.0f mph", p.Vs*2.237), p.X, p.Y, p.Z, []string{p.ID})
		}
	}
	_ = math.Abs
	_ = strings.TrimSpace
}

// accidentReact (2.0.4): someone near the player got hit by a car. It's never left as just a memory:
//   - the narrator says it (direct narration, from the world event), when narration is on;
//   - the one who was hit, if they're conscious and someone the player knows (a follower, a companion, anyone
//     ViceNet knows), ALWAYS says something;
//   - the people who saw it (the player's companions first, then the closest) react out loud: the first always,
//     a second one now and then.
var accidentAt sync.Map

func accidentReact(victim, what string, byPlayer bool) {
	if v, ok := accidentAt.Load(victim); ok && time.Since(v.(time.Time)) < 20*time.Second {
		return
	}
	accidentAt.Store(victim, time.Now())
	noteHurt(victim, "your legs, hip and ribs (a car hit you)")
	time.Sleep(1200 * time.Millisecond) // the hit lands
	s := currentWorld()
	if s == nil {
		return
	}
	vp, ok := s.ped(victim)
	if !ok {
		return
	}
	known := vp.Follower || vp.Guard || npcSnapshot(victim).VNID != "" || relationLevel(getRelation(npcSnapshot(victim).Key, "player")) != "stranger"
	if !vp.Dead && vp.Human && known && s.distToPlayer(vp) <= nearbyR()+3 {
		trig := "(You just got hit by a car" + map[bool]string{true: " that " + playerName() + " was driving", false: ""}[byPlayer] + ". It hurts. React out loud right now, in pain and shock" + map[bool]string{true: ", at " + playerName(), false: ""}[byPlayer] + ". Only that: whatever you were talking about before can wait.)"
		allowHurtLine(victim) // (2.1.40) the game counts the hit as a fight: their line comes anyway
		requestSpeak(P1Directed, "accident-victim", trig, 0, func(t *SpeechTurn) { npcRespondT(victim, "player", trig, 1, t) })
	}
	state := "they're down"
	if vp.Dead {
		state = "they're not moving"
	}
	witnessesReact(vp.X, vp.Y, vp.Z, victim, what+" ("+state+")")
}

// witnessesReact (2.0.4): the people who saw an accident scene react out loud: the player's companions first,
// then the closest; the first one always, a second one half the time.
func witnessesReact(x, y, z float64, exclude, what string) {
	s := currentWorld()
	if s == nil {
		return
	}
	var w []Ped
	for _, p := range s.Peds {
		// (2.1.51) not someone indoors: a crash out on the street isn't seen from inside a building
		if p.ID == exclude || p.Dead || !p.Human || p.Prot || intOf(p) != 0 || s.distToPlayer(p) > nearbyR()+3 || dist(p.X, p.Y, p.Z, x, y, z) > 35 {
			continue
		}
		w = append(w, p)
	}
	sort.Slice(w, func(i, j int) bool {
		ci, cj := w[i].Follower || w[i].Guard, w[j].Follower || w[j].Guard
		if ci != cj {
			return ci
		}
		return dist(w[i].X, w[i].Y, w[i].Z, x, y, z) < dist(w[j].X, w[j].Y, w[j].Z, x, y, z)
	})
	for i, p := range w {
		if i >= 2 || (i == 1 && rand.Float64() > 0.5) {
			break
		}
		trig := fmt.Sprintf("(You just saw it: %s. React out loud right now: shock, concern, anger at the driver, whatever you'd really say.)", what)
		if p.Follower || p.Guard {
			trig = fmt.Sprintf("(You're with %s and you just saw it: %s. React out loud right now, to %s.)", playerName(), what, playerName())
		}
		id := p.ID
		pri := P2Urgent
		if i > 0 {
			pri = P3Reaction
			time.Sleep(2500 * time.Millisecond)
		}
		addMemory(id, "You saw "+what+".")
		requestSpeak(pri, "accident-witness", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
	}
}

var lastOwnCrash time.Time

// npcDriverCrashReact (2.0.6): the NPC driving the car the player rides in crashed it: they react as the driver.
func npcDriverCrashReact(id string, mph float64) {
	time.Sleep(900 * time.Millisecond)
	trig := fmt.Sprintf("(You were driving and you just crashed the car at about %.0f mph, with %s riding with you. React right now, as the driver: it was you at the wheel.)", mph, playerName())
	requestSpeak(P2Urgent, "driver-crash", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
}
