package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"
)

// Visits (1.16.2): a persistent NPC comes to see the player (or another person near the player). One sequence
// for every way a visit starts (the VisitPlayer phone action, a meeting "here", the dashboard, the GoSee
// action):
//   1. find who plays them: their own ped if it's still in the game; else an ambient ped of the same model
//      (one who is driving and out of view first: they drive up). VISE gives plugins no way to create a ped yet,
//      so when nobody of their look is around, the visit can't happen and the player is told why.
//   2. a text to the player when they set off from further away ("I'm close, be there in a minute").
//   3. in a car: drive up, stop near the target, get out. On foot: walk over (run only when it's urgent).
//   4. within shouting range: they call out to the target.
//   5. at talking distance: the visit has arrived; they stand and talk.

// visitOnWay (2.2.21): visitors still walking over to the player (entity -> last seen walking).
var visitOnWay sync.Map

// visitorWalking: they're a visitor on their way over right now.
func visitorWalking(id string) bool {
	t, ok := visitOnWay.Load(id)
	return ok && time.Since(t.(time.Time)) < 4*time.Second
}

type Visit struct {
	sideN                              int // (2.2.21) sidesteps tried
	Key, Name, Target, TargetName, Ent string
	Why                                string // 1.21: why they came ("texted": the phone conversation is the reason)
	Bring                              string // 1.23: a friend they bring along ("one of my girlfriends")
	brought                            bool
	Urgent                             bool
	State                              string // setting_off, driving, walking, arrived, failed
	Started                            time.Time
	texted, called, outOfCar           bool
	leaveTries                         int       // (2.1.61) times told to get out of the car at the end
	stuckD                             float64   // (2.1.64) walking up: the closest they'd got, and when
	stuckT, sideUntil                  time.Time // ... and a sidestep around what they're walking into
	stuckX, stuckY                     float64   // (2.1.85) where they were when the stuck clock started (moving = not stuck)
	lastCmd                            time.Time
	walkBest                           float64   // (2.1.28) closest they've got on foot
	walkProg                           time.Time // when they last got closer
	walkTX, walkTY                     float64   // where the last walk order pointed
	backedOff                          time.Time // stuck: they stepped back to try the door again
	By                                 string    // 1.29: "car" (spawned in their car out of sight, park, get out), "foot" or "" (auto)
	chasing                            bool      // 1.29: driving after the player, who's driving
	lastShout                          time.Time
	slowSince                          time.Time
	parkX, parkY, parkZ                float64
	parkSet                            bool
	From                               string // 1.29: where they came from (their schedule)
	Hostile                            bool   // 2.0.2: they come to hurt the player
	Style                              string // (2.2.6) a hostile visit: "gun" (guns out, shooting) or "fists" (fists first)
	companion                          bool   // 2.0.32: became the player's companion within 100 m
	attacked                           bool
	DestX, DestY, DestZ                float64   // 2.0.59: where they drive to: where the target was when the visit was set up
	Crew                               int       // (2.1.28) a hostile visitor's crew, spawned with them when they go for it
	crewSent                           bool      // (2.2.18) the crew is on its way (sent off while the leader was still coming)
	crewAt                             time.Time // when
	CrewIDs                            []string  // the crew's people, as they're made
	carTries                           int       // (2.1.28) times they were sent to their car and didn't get in
	carRescues                         int       // (2.4.2) times their car was set down behind the player (after 2: on foot)
	awayAt                             time.Time // (2.2.1) last time they were caught driving away
	awayN                              int
	destSet                            bool
	// (2.1.31)
	Asked              bool      // they asked by text first, and the player said yes
	Reason, Expect     string    // why they're coming, what to expect (friendly visits from the Director)
	driveBest          float64   // the closest their car got while out of sight
	driveBestAt        time.Time // when it last got closer
	cancel, bring, say bool      // from the IntelEngine page: call it off, bring them closer, have them speak now
	greeted            bool      // they said their arrival line
	arrivalSaid        bool      // (2.1.50) the arrival line (with why they came) has been asked for
	prepped            bool      // (2.1.53) their first line is being made ahead
	QuestID, ObjID     string    // (2.2.36) a VisitPlayer quest step runs this visit: they never become a companion from it
	Left               bool      // (2.2.36) they've headed off at the end of a short visit
	WantReply          bool      // (2.2.36) the step wants your answer to why they came
}

var (
	visitMu       sync.Mutex
	visits        = map[string]*Visit{}
	visitStarting = map[string]bool{}
)

// startVisit begins the visit sequence. target: "player" or a ped/NPC id near the player.
func startVisit(n NPC, target string, urgent bool, why string) (string, error) {
	return startVisitB(n, target, urgent, why, "")
}

// startVisitB: a visit, bringing someone along (bring: what kind of friend; "" nobody).
func startVisitB(n NPC, target string, urgent bool, why, bring string) (string, error) {
	return startVisitHow(n, target, urgent, why, bring, "")
}

// startVisitHow (1.29): by "car": they come in their own car (spawned out of sight unless they're already within
// 250 m), park near the player, get out and walk up; "foot": on foot; "": whatever fits. Whatever was asked, a
// player driving faster than 10 mph gets a visitor in a car who drives after them.
func startVisitHow(n NPC, target string, urgent bool, why, bring, by string) (string, error) {
	return startVisitFull(n, target, urgent, why, bring, by, false)
}

// startHostileVisit (2.0.2): they come after the player to hurt them: spawned further off (in their car or on
// foot), no friendly text, and they attack when they get close.
func startHostileVisit(n NPC, by, why string) (string, error) {
	return startVisitFull(n, "player", true, firstNonEmpty(why, "coming after them"), "", by, true)
}

func startVisitFull(n NPC, target string, urgent bool, why, bring, by string, hostile bool) (string, error) {
	return startVisitPrep(n, target, urgent, why, bring, by, hostile, nil)
}

// startVisitPrep: the same; prep fills in the visit before it's stored and their first line is made.
func startVisitPrep(n NPC, target string, urgent bool, why, bring, by string, hostile bool, prep func(*Visit)) (string, error) {
	if n.Deceased {
		return "", errors.New(n.Name + " is dead")
	}
	if hostile { // (2.2.39) never someone protected (a friendly contact, a companion): the caller picks someone else
		if ok, whyNot := canActorAttackTarget(firstNonEmpty(n.ID, n.Key), "player", "hostile visit"); !ok {
			noteCombat(firstNonEmpty(n.ID, n.Key), "refused", "not sent after you: "+whyNot)
			return "", errors.New(n.Name + " won't come after you (" + whyNot + ")")
		}
	}
	// (2.2.11) someone in a running mission stays where the mission has them: Esther, who'd texted she couldn't
	// leave her post, drove 3 km to come and see Kavya and turned up in front of you as you texted her. Only the
	// dashboard, or someone coming after you, gets past this.
	if why != "dashboard" && !hostile && questKeepsThem(n.VNID) {
		return "", errors.New(n.Name + " is part of a mission you're on and stays where it has them")
	}
	s := currentWorld()
	if s == nil || !isConnected() {
		// (2.0.30) a visit is never called off: it waits for the game and starts once it's there
		go func() {
			for i := 0; i < 2400; i++ { // up to an hour of the game being away
				time.Sleep(1500 * time.Millisecond)
				if w := currentWorld(); w != nil && isConnected() && gameState() != "paused" {
					if _, err := startVisitPrep(n, target, urgent, why, bring, by, hostile, prep); err != nil {
						docWrite("visit", n.Name+": "+err.Error())
					}
					return
				}
			}
		}()
		return n.Name + " is on the way (once the game is back)", nil
	}
	if target == "" || target == "player" {
		encounterHow(n.Key, "visit")
		// (1.23) coming over replaces any meeting somewhere else that was still open
		if m := pendingMeeting(n.Key); m != nil && m.State != "scheduled" && math.Hypot(m.X-s.Player.X, m.Y-s.Player.Y) > 60 {
			setMeeting(m, "cancelled", "replaced by a visit")
			addMemory(n.Key, "The plan changed: instead of meeting at "+m.Place+", you're going over to where "+playerName()+" is.")
		}
	}
	if target == "" {
		target = "player"
	}
	tname := playerName()
	if target != "player" {
		tname = npcName(target)
		if _, ok := s.ped(target); !ok {
			return "", errors.New(tname + " isn't near the player, so nobody would see the visit")
		}
	}
	if r := activeRide(n.Key); r != nil && target == "player" {
		// (2.0.31) waiting in the car for the player, or on the way to pick them up: the new visit replaces it
		// (they drive over to where the player is now)
		rideMu.Lock()
		r.State = "failed"
		rideMu.Unlock()
		docWrite("visit", n.Name+": stopped waiting in the car; drives over to "+tname+" instead")
	}
	visitMu.Lock()
	v1 := visits[n.Key]
	if visitStarting[n.Key] || (v1 != nil && v1.State != "arrived" && v1.State != "failed") {
		visitMu.Unlock()
		return n.Name + " is already on the way", nil
	}
	visitStarting[n.Key] = true
	visitMu.Unlock()
	defer func() {
		visitMu.Lock()
		delete(visitStarting, n.Key)
		visitMu.Unlock()
	}()
	if target == "player" && s.Player.Veh && s.Player.Speed > 4.47 {
		by = "car" // you're driving: they come by car and drive after you
	}
	started := time.Now()
	ent, how, err := visitorEntityFull(n, s, by, hostile)
	if err != nil {
		// (2.0.30) nobody to play them right now: the visit still happens, runVisit keeps trying to spawn them
		docWrite("visit", n.Name+": not in the world yet ("+err.Error()+"); trying again")
		ent, how = "", "being brought into the world"
	}
	v := &Visit{Key: n.Key, Name: n.Name, Target: target, TargetName: tname, Ent: ent, Urgent: urgent, State: "setting_off", Started: started, Why: why, Bring: bring, By: by, From: comingFrom(n), Hostile: hostile}
	if hostile { // (2.2.6) guns out or fists first: a roll (Settings: hostile_gun_pct), never what the player is holding
		v.Style = "fists"
		if rand.Float64()*100 < float64(C().HostileGunPct) {
			v.Style = "gun"
		}
	}
	// (2.0.59) the destination: where the player (or the person visited) is right now
	if target == "player" {
		v.DestX, v.DestY, v.DestZ, v.destSet = s.Player.X, s.Player.Y, s.Player.Z, true
	} else if t, ok := s.ped(target); ok {
		v.DestX, v.DestY, v.DestZ, v.destSet = t.X, t.Y, t.Z, true
	}
	if prep != nil {
		prep(v)
	}
	visitMu.Lock()
	visits[n.Key] = v
	visitMu.Unlock()
	if target == "player" && !hostile { // (2.2.61) they keep why they came
		go setCameWhy(n.Key, visitWhyWords(v))
	}
	if ent != "" {
		keepAlive(ent)
	}
	ensureCar(n.Key)
	docWrite("visit", fmt.Sprintf("%s visits %s (%s; %s)", n.Name, tname, how, why))
	publish("action", n.Name, fmt.Sprintf("%s is coming to see %s (%s)", n.Name, tname, how), nil)
	if ent != "" { // (2.1.59) their first line made now, as they set off; (2.1.61) whoever they're visiting
		v.prepped = true
		if hostile {
			go prepArrival(ent, hostileTrig(v), true)
		} else {
			visitConvIntent(v)
			go prepArrival(ent, arrivalTrig(v), false)
		}
	}
	go runVisit(v)
	return n.Name + " is on the way", nil
}

// visitorEntity: the ped who plays the visitor, and how they were found.
func visitorEntity(n NPC, s *Snapshot) (string, string, error) { return visitorEntityBy(n, s, "") }

func visitorEntityBy(n NPC, s *Snapshot, by string) (string, string, error) {
	return visitorEntityFull(n, s, by, false)
}

func visitorEntityFull(n NPC, s *Snapshot, by string, hostile bool) (string, string, error) {
	if n.ID != "" {
		if id, ok := inWorld(s, n); ok {
			linkEntity(n.Key, id)
			// within 120 m (or 250 m already in a car, or you're inside): they come as they are, nobody is spawned
			if p, ok := s.ped(id); ok && (s.distToPlayer(p) <= 120 || (s.distToPlayer(p) <= 250 && (p.Veh || s.Player.Interior != 0))) {
				return id, "already around", nil
			}
		}
	}
	// (2.0.34) still in the game somewhere (an errand, out of range): THEM, never a second copy. Driving: they
	// drive over; on foot far off: brought up out of sight behind you.
	if id, how, ok := existingVisitor(n, s); ok {
		linkEntity(n.Key, id)
		withNPC(n.Key, func(x *NPC) { x.Despawned = false })
		return id, how, nil
	}
	if n.ModelKey == "" || strings.Trim(n.ModelKey, "0") == "" {
		return "", "", errors.New(n.Name + "'s look (ped model) wasn't recorded, so nobody can play them")
	}
	// (2.0.13) a story / unique character exists once: if they're anywhere in the loaded world they're moved
	// here (out of view behind the player) instead of a second copy being spawned
	if uniqueCharacter(n) {
		if id, how, done, err := moveUniqueHere(n, s, hostile); done {
			return id, how, err
		}
	}
	// (1.19) their own self, spawned: in their own car out of sight, else on foot behind the player
	ensureCar(n.Key)
	n = npcSnapshot(n.Key)
	// (2.0.31) always in their car, driving up and getting out, unless the player is inside a building (then on
	// foot). A failed car spawn is tried once more before they walk.
	if s.Player.Interior != 0 && by != "car" {
		// inside: on foot, out of sight behind the player
	} else {
		var lastErr error
		for try := 0; try < 2; try++ {
			if try > 0 {
				if w := currentWorld(); w != nil {
					s = w
				}
			}
			// (2.3.8) at the wheel of their car out of sight, driving straight over (walking a few hundred metres
			// to a car first took minutes); on foot by their car only when that can't be done
			id, how, err := spawnVisitorInCarD(n, s, hostile)
			if err != nil {
				docWrite("visit", n.Name+": not at the wheel ("+err.Error()+"); on foot by their car instead")
				id, how, err = spawnVisitorOnFootFar(n, s, hostile)
			}
			if err == nil {
				linkEntity(n.Key, id)
				withNPC(n.Key, func(x *NPC) { x.Despawned = false })
				return id, how, nil
			}
			lastErr = err
			if err.Error() == "no car on record" {
				break
			}
		}
		docWrite("visit", n.Name+": no car spawn ("+lastErr.Error()+")")
	}
	{
		dist := 30.0
		if hostile {
			dist = 95 // (2.0.2) someone coming to hurt you starts further off ((2.1.74) 95 m, was 65)
		}
		x, y, z := spawnBehind(s, dist)
		if id, err := spawnPersonAt(n, x, y, z, s.Player.H); err == nil {
			linkEntity(n.Key, id)
			withNPC(n.Key, func(x *NPC) { x.Despawned = false })
			return id, "spawned out of view, on foot", nil
		} else {
			docWrite("visit", n.Name+": spawn failed ("+err.Error()+"), a passer-by of the same look plays them")
		}
	}
	taken := map[string]bool{}
	for _, o := range personas() {
		if o.ID != "" {
			taken[o.ID] = true
		}
	}
	// a same-model ambient ped: driving and out of view first (they drive up), then on foot out of view
	best, bestScore := Ped{}, math.MaxFloat64
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || p.PC != 0 || p.Follower || p.Guard || taken[p.ID] || p.Inpv {
			continue
		}
		if !strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) {
			continue
		}
		d := s.distToPlayer(p)
		if d > 250 {
			continue
		}
		score := d
		if p.Veh && p.Drv {
			score -= 200 // a driver: arrives by car
		}
		if p.SX != nil && *p.SX > 0 && *p.SX < 1 && d < 30 {
			score += 100 // right in view: a stranger suddenly being them looks odd
		}
		if score < bestScore {
			best, bestScore = p, score
		}
	}
	if best.ID != "" {
		linkEntity(n.Key, best.ID)
		withNPC(n.Key, func(x *NPC) { x.Despawned = false })
		how := "a passer-by of the same look takes their place"
		if best.Veh {
			how = "they drive up (a driver of the same look takes their place)"
		}
		return best.ID, how, nil
	}
	return "", "", errors.New("they couldn't be spawned and nobody who looks like " + n.Name + " is around to play them")
}

func runVisit(v *Visit) {
	n, _ := personaByKey(v.Key)
	failWhy := "they didn't get there in time"
	defer func() {
		visitBlip(v, false) // (2.0.59)
		visitMu.Lock()
		failed := v.State != "arrived"
		if failed {
			v.State = "failed"
		}
		visitMu.Unlock()
		if failed && v.Ent != "" {
			endIntent(v.Ent, "cancelled", "the visit didn't happen: "+failWhy) // (2.2.36)
		}
		if failed {
			// (1.31) a visit that doesn't happen is said, never left as "I'm here, waiting" with nobody there
			publish("action", v.Name, v.Name+"'s visit didn't happen: "+failWhy, nil)
			addMemory(v.Key, "You meant to go see "+v.TargetName+" but didn't make it ("+failWhy+"). You are NOT there waiting.")
			if v.Target == "player" && hasContact(v.Key) && !v.Hostile {
				npcTexts(v.Key, visitFailText(), "", "visit")
			}
		}
	}()
	var seenAt, lastTry, bestAt, lastSeen, lastRecovery, recBestAt, farCheckAt, statusAt time.Time
	recBest := math.MaxFloat64
	best := math.MaxFloat64
	tries := 0
	respawn := func(s *Snapshot, why string) {
		lastTry = time.Now()
		tries++
		pn, ok2 := personaByKey(v.Key)
		if !ok2 || pn.Deceased {
			return
		}
		// (2.0.34) the one already out there (driving over from far, on foot somewhere) is used: a respawn made a
		// second (third...) copy of the same person while the first still existed
		if v.Ent != "" {
			if e, ok := entityInfo(v.Ent); ok && e.Exists && sameModel(e.MK, pn.ModelKey) {
				if fightingNow(s, v.Ent) {
					return // (2.0.34) a fight on: they stay where they are (no moving them to you mid-shootout)
				}
				d := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y)
				if e.Veh && d < 800 {
					// (2.1.31) driving over out of sight but getting no closer (Julio: 400-680 m for 20 minutes): after
					// 2.5 minutes without coming 40 m closer, the car (with them at the wheel) is set down on a road
					// out of sight behind you, about 160 m off, and drives the rest
					visitMu.Lock()
					if v.driveBest == 0 || d < v.driveBest-40 {
						v.driveBest, v.driveBestAt = d, time.Now()
					}
					stuck := time.Since(v.driveBestAt) > 60*time.Second // (2.2.1) was 2.5 min
					visitMu.Unlock()
					if stuck && s.Player.Interior == 0 {
						bx, by, bz := spawnBehind(s, 160)
						if rx, ry, rz, _, ok := roadNode(bx, by, bz); ok {
							sendCmd("ACT", "relocate_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f", rx, ry, rz+0.5))
							visitMu.Lock()
							v.driveBest, v.driveBestAt = math.Hypot(rx-s.Player.X, ry-s.Player.Y), time.Now()
							visitMu.Unlock()
							go func(ent string) {
								time.Sleep(time.Second)
								sendCmd("ACT", "drive_car", ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", s.Player.X, s.Player.Y, s.Player.Z))
							}(v.Ent)
							docWrite("visit", v.Name+": "+why+fmt.Sprintf("; no closer for 2.5 min (%.0f m): their car was set down on a road out of sight behind you", d))
							return
						}
					}
					sendCmd("ACT", "drive_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", s.Player.X, s.Player.Y, s.Player.Z))
					docWrite("visit", v.Name+": "+why+"; still driving over ("+fmt.Sprintf("%.0f", d)+" m)")
					return
				}
				if s.Player.Interior == 0 && d > 120 { // (2.0.34b) outdoors: their car comes to them, they drive over
					if veh, _ := ownCarNearAt(pn, Ped{ID: v.Ent, X: e.X, Y: e.Y, Z: e.Z}, s); veh != "" {
						visitMu.Lock()
						v.carTries++
						n := v.carTries
						visitMu.Unlock()
						if n > 1 {
							// (2.2.1) Elena: "seated in it to drive over" every 40 s for minutes, never coming. Out of
							// range, a second failure: they're taken away there and put at the wheel of their car on a
							// road out of sight 120-320 m from you, and drive the rest (in range from the start)
							if id, how, err := spawnInCarMin(pn, s, false, 120); err == nil {
								if id != v.Ent { // (2.3.1) their own body put in the car: nothing to remove
									despawnPed(v.Ent) // (2.2.10) checked: never two of them
								}
								linkReplace(v.Key, id)
								keepAlive(id)
								visitMu.Lock()
								v.Ent, v.By, v.parkSet, v.outOfCar, v.carTries = id, "car", false, false, 0
								v.driveBest, v.driveBestAt = 0, time.Now()
								visitMu.Unlock()
								seenAt, best, bestAt = time.Time{}, math.MaxFloat64, time.Now()
								go driveOverWhenIn(pn.Key, id)
								docWrite("visit", v.Name+": "+why+"; never got going: at the wheel of their car out of sight nearer you now ("+how+")")
								return
							}
							sendCmd("ACT", "seat_in_car", v.Ent, veh, "")
							docWrite("visit", v.Name+": "+why+"; couldn't get into their car twice, seated in it to drive over")
						} else {
							sendCmd("ACT", "take_car", v.Ent, veh, "run")
							docWrite("visit", v.Name+": "+why+"; getting in their car to drive over")
						}
						go driveOverWhenIn(pn.Key, v.Ent)
						return
					}
				}
				x, y, z := spawnBehind(s, 28)
				placePed(v.Ent, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
				visitMu.Lock()
				v.By, v.parkSet, v.outOfCar = "foot", false, true
				visitMu.Unlock()
				seenAt, best, bestAt = time.Time{}, math.MaxFloat64, time.Now()
				docWrite("visit", v.Name+": "+why+"; the same person brought up behind you")
				return
			}
		}
		dist := 28.0
		if tries > 2 {
			dist = 18 // closer each time, still behind you
		}
		var id string
		var err error
		carNow := false
		if s.Player.Interior == 0 && !v.Hostile && tries <= 2 {
			// (2.0.31) outside: in their car again (the one they came in, if it's still there)
			if cid, _, cerr := spawnVisitorInCarD(pn, s, false); cerr == nil { // (2.3.8) at the wheel first
				id, carNow = cid, true
			} else if cid, _, cerr := spawnVisitorOnFootFar(pn, s, false); cerr == nil {
				id, carNow = cid, true
			}
		}
		if carNow {
			// spawned in their car
		} else if pn.ModelKey != "" {
			x, y, z := spawnBehind(s, dist)
			id, err = spawnPersonAt(pn, x, y, z, s.Player.H)
		} else {
			err = errors.New("no ped model recorded")
		}
		if err != nil {
			// anyone who can play them (their own self within 250 m, a passer-by of the same look)
			id, _, err = visitorEntityFull(pn, s, "foot", v.Hostile)
		}
		if err != nil {
			docWrite("visit", v.Name+": "+why+"; bringing them in failed ("+err.Error()+"), trying again")
			return
		}
		if old := v.Ent; old != "" && old != id {
			sendCmd("ACT", "release", old, noID, "") // the body that never made it goes back to the game
		}
		linkEntity(v.Key, id)
		withNPC(v.Key, func(x *NPC) { x.Despawned = false })
		visitMu.Lock()
		v.Ent, v.By, v.parkSet, v.outOfCar, v.chasing = id, map[bool]string{true: "car", false: "foot"}[carNow], false, false, false
		visitMu.Unlock()
		keepAlive(id)
		seenAt, best, bestAt = time.Time{}, math.MaxFloat64, time.Now()
		docWrite("visit", v.Name+": "+why+"; brought in again "+map[bool]string{true: "in their car", false: "on foot out of sight"}[carNow])
	}
	for {
		time.Sleep(1500 * time.Millisecond)
		bounded := !v.Hostile
		elapsed := time.Since(v.Started)
		// (2.3.8) a visit never ends on a timer (it used to give up after three minutes, with the visitor still
		// on the way): only arriving, dying, or you calling it off ends it
		s := currentWorld()
		if s == nil || !isConnected() {
			continue
		}
		if st := gameState(); st == "paused" || st == "in the background" {
			continue
		}
		if pn, ok := personaByKey(v.Key); ok && pn.Deceased {
			failWhy = v.Name + " died"
			return
		}
		visitMu.Lock()
		cancel, bring, say := v.cancel, v.bring, v.say
		v.bring, v.say = false, false
		visitMu.Unlock()
		if cancel { // (2.1.31) called off from the IntelEngine page (the only way a visit ends early)
			failWhy = "you called it off from the dashboard"
			if v.Ent != "" {
				sendCmd("ACT", "release", v.Ent, noID, "")
			}
			return
		}
		// (2.3.8) progress for the recovery: a visitor still getting closer (driving over) is left to it; one who
		// stopped getting closer for 15 s (parked short, walk refused, stuck) is brought the rest of the way
		if lp, ok := s.ped(v.Ent); ok {
			if dd := s.distToPlayer(lp); dd < recBest-5 {
				recBest, recBestAt = dd, time.Now()
			}
		} else if v.Ent != "" && time.Since(farCheckAt) >= 5*time.Second {
			// (2.4.2) driving over from beyond what the game reports around you: their progress from where their
			// body is (Yaneisy, 773 m off, counted as stuck: told to leave her car every 12 s while told to drive)
			farCheckAt = time.Now()
			if e, ok := entityInfo(v.Ent); ok && e.Exists {
				if dd := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y); dd < recBest-5 {
					recBest, recBestAt = dd, time.Now()
				}
			}
		}
		if recBestAt.IsZero() {
			recBestAt = time.Now()
		}
		if time.Since(statusAt) >= 2*time.Minute && recBest < math.MaxFloat64 { // (2.4.2) a visit on its way says so in the log
			statusAt = time.Now()
			docWrite("visit", fmt.Sprintf("%s: still on the way (closest %.1f mi; %s since they set off)", v.Name, recBest/1609.34, elapsed.Round(time.Second)))
		}
		if bounded && elapsed >= visitRecoveryDelay && time.Since(recBestAt) >= 15*time.Second && time.Since(lastRecovery) >= 12*time.Second {
			lastRecovery = time.Now()
			if recoverVisitArrival(v, n, s) {
				recBest, recBestAt = math.MaxFloat64, time.Now()
				continue
			}
		}
		if bring && v.Ent != "" {
			respawn(s, "brought closer from the dashboard")
		}
		if say && v.Ent != "" {
			visitMu.Lock()
			v.greeted = true
			visitMu.Unlock()
			arrivalLine(v)
		}
		// (2.1.61) their record moved to another body (something else brought them into the world): the visit
		// goes on with that one, and the old body is taken away (out of sight) instead of driving on as a stranger
		if f := npcSnapshot(v.Key); f.ID != "" && v.Ent != "" && f.ID != v.Ent && !f.Despawned {
			old := v.Ent
			if e, ok := entityInfo(old); ok && e.Exists {
				if math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y) > 80 {
					despawnPed(old) // (2.2.10) checked: never two of them
				} else {
					sendCmd("ACT", "release", old, noID, "")
				}
			}
			visitMu.Lock()
			v.Ent = f.ID
			visitMu.Unlock()
			seenAt, best, bestAt = time.Time{}, math.MaxFloat64, time.Now()
			docWrite("visit", v.Name+": now played by the body their record points to; the old one was taken away")
		}
		if v.Ent == "" {
			// (2.0.92) every 10 s, again and again, made a pile of half-made people and cars while the spawner
			// kept saying "failed" (a lag spike): now 10 s, 20 s, 40 s... up to 2 minutes between tries. The visit
			// still never gives up.
			wait := 10 * time.Second
			for k := 1; k < tries && wait < 2*time.Minute; k++ {
				wait *= 2
			}
			if wait > 2*time.Minute {
				wait = 2 * time.Minute
			}
			if (!bounded || elapsed < visitRecoveryDelay) && time.Since(lastTry) > wait {
				respawn(s, "not in the world yet")
			}
			continue
		}
		p, ok := s.ped(v.Ent)
		if !ok || p.Dead {
			// never showed up (a spawn the game culled), gone for good (40 s unseen), or the body playing them
			// died: again. (2.0.31) one missed snapshot isn't "gone": that respawned a visitor who was driving up
			lost := (seenAt.IsZero() && time.Since(v.Started) > 25*time.Second && time.Since(lastTry) > 25*time.Second) ||
				(!seenAt.IsZero() && time.Since(lastSeen) > 40*time.Second && time.Since(lastTry) > 40*time.Second) || (ok && p.Dead)
			if lost && (!bounded || elapsed < visitRecoveryDelay) {
				respawn(s, "not in the game near you")
			}
			continue
		}
		lastSeen = time.Now()
		visitBlip(v, !v.companion && !p.Follower && !p.Guard) // (2.0.59) the moving map icon while on the way
		// (2.0.44) they're your companion now and sitting in your car (or on your tail as one): the visit is
		// over - nothing here tells them to get out and walk up any more (that was the in-and-out every 30 s)
		if f := npcSnapshot(v.Key); v.Target == "player" && (f.Following || f.Guard || p.Follower || p.Guard) && (p.Inpv || (v.companion && observedTextPresence(s, n).near)) {
			visitMu.Lock()
			v.State = "arrived"
			visitOnWay.Delete(v.Ent)
			visitMu.Unlock()
			docWrite("visit", v.Name+": with you now as your companion; the visit is done")
			// (2.1.31) they became your companion on the way (within 100 m): they still walk up and say why they
			// came (Madison and Dex never did: the visit ended here, before they were close)
			if !v.greeted && !v.Hostile {
				v.greeted = true
				go greetWhenClose(v)
			}
			return
		}
		if seenAt.IsZero() {
			seenAt, bestAt = time.Now(), time.Now()
		}
		// (2.2.1) driving AWAY from you: 50 m further than the closest they got, told again at once where you are;
		// a second time, their car is set down on a road out of sight 120 m behind you and they drive the rest
		if dd := math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y); v.Target == "player" && p.Veh && !v.chasing && !v.companion && best < math.MaxFloat64 && dd > best+50 && time.Since(v.awayAt) > 15*time.Second {
			v.awayAt = time.Now()
			v.awayN++
			if v.awayN >= 2 && s.Player.Interior == 0 {
				bx, by, bz := spawnBehind(s, 120)
				if rx, ry, rz, _, ok := roadNode(bx, by, bz); ok {
					sendCmd("ACT", "relocate_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f", rx, ry, rz+0.5))
					v.awayN = 0
					docWrite("visit", fmt.Sprintf("%s: driving away from you (%.0f m, was %.0f): set down on a road out of sight behind you", v.Name, dd, best))
				}
			} else {
				docWrite("visit", fmt.Sprintf("%s: driving away from you (%.0f m, was %.0f): told again where you are", v.Name, dd, best))
			}
			best, bestAt = dd, time.Now()
			v.parkSet, v.lastCmd = false, time.Now()
			v.DestX, v.DestY, v.DestZ = s.Player.X, s.Player.Y, s.Player.Z // where you are now, not where you were
			ent := v.Ent
			go func() {
				time.Sleep(time.Second)
				if w := currentWorld(); w != nil {
					sendCmd("ACT", "drive_car", ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", w.Player.X, w.Player.Y, w.Player.Z))
				}
			}()
			continue
		}
		// stuck: no closer for 90 s (blocked path, wrong side of a wall, lost in traffic): brought in again
		if dd := math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y); v.Target == "player" && !v.chasing && !v.companion {
			if dd < best-3 {
				best, bestAt = dd, time.Now()
			} else if time.Since(bestAt) > 90*time.Second && dd > 100 && time.Since(lastTry) > 60*time.Second && !fightingNow(s, v.Ent) { // (2.0.33) only far off (was 6 m: companions were "teleported" next to you)
				// moved out of sight behind you (the same person, no second copy), and they walk the rest
				x, y, z := spawnBehind(s, 18)
				if p.Veh {
					sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
				}
				placePed(v.Ent, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
				visitMu.Lock()
				v.By, v.parkSet, v.outOfCar, v.lastCmd = "foot", false, true, time.Time{}
				visitMu.Unlock()
				lastTry, best, bestAt = time.Now(), math.MaxFloat64, time.Now()
				docWrite("visit", v.Name+": stuck on the way; moved out of sight behind you to walk the rest")
				continue
			}
		}
		if v.Bring != "" && !v.brought {
			v.brought = true
			go func(ent, ask string) {
				if _, err := bringAlong(n, ent, ask, ""); err != nil { // (2.0.68) someone you know, or someone new
					publish("system", n.Name, "bring a friend: "+err.Error(), nil)
				}
			}(v.Ent, v.Bring)
		}
		tx, ty, tz := s.Player.X, s.Player.Y, s.Player.Z
		if v.Target != "player" {
			t, ok := s.ped(v.Target)
			if !ok {
				continue // (2.0.30) the person they're visiting is out of range for now: they wait for them
			}
			tx, ty, tz = t.X, t.Y, t.Z
		}
		d := math.Hypot(p.X-tx, p.Y-ty)
		if math.Abs(p.Z-tz) > 2.5 || v.Target == "player" && p.Int != nil && *p.Int >= 0 && *p.Int != s.Player.Interior {
			d = math.Max(d, 31)
		}
		// (2.0.59) where they drive to: where you were when the visit was set up. Got there (or close) and you've
		// moved on more than 250 m: where you are now becomes the destination
		if !v.destSet {
			v.DestX, v.DestY, v.DestZ, v.destSet = tx, ty, tz, true
		}
		if math.Hypot(p.X-v.DestX, p.Y-v.DestY) < 60 && math.Hypot(tx-v.DestX, ty-v.DestY) > 250 {
			v.DestX, v.DestY, v.DestZ = tx, ty, tz
			v.parkSet, v.outOfCar = false, false
			docWrite("visit", v.Name+": you've moved on; heading for where you are now")
		}
		// (2.1.53) on their way and within 300 m: their first line is made now (text and voice), so it's said the
		// moment they're within earshot
		if !v.prepped { // (2.1.59) at any distance: made long before they get there; (2.1.61) whoever they're visiting
			v.prepped = true
			if v.Hostile {
				go prepArrival(v.Ent, hostileTrig(v), true)
			} else {
				visitConvIntent(v)
				go prepArrival(v.Ent, arrivalTrig(v), false)
			}
		}
		// (2.1.53) a friend on foot within earshot (15 m): their line now, not once they're at 4 m
		// (2.1.61) whoever they came to see (you, or someone else for IntelEngine), on foot within 18 m: the line now,
		// the way a hostile visitor speaks the moment they've found you. Still in their car after being told twice to
		// get out: said from the car (never sitting there saying nothing)
		// (2.1.85) face to face only: 6 m, on foot. Miller Pruitt said his piece from 32 m off by his car and then
		// had nothing left when he reached you. (Still in their car after two tells: from the car, once close.)
		if !v.Hostile && !v.greeted && d <= 6 && (!p.Veh || v.leaveTries >= 2) && !combatActive(p.ID) {
			v.greeted = true
			arrivalLine(v)
		}
		// (2.1.61) a friendly visitor by car, 30 m off: out of the car now (the way a hostile one gets out), not
		// after parking at the curb; you driving off is the chase below
		if !v.Hostile && p.Veh && d <= 30 && !v.chasing && !(v.Target == "player" && s.Player.Veh && s.Player.Speed > 4.47) && time.Since(v.lastCmd) > 5*time.Second {
			v.outOfCar, v.lastCmd = true, time.Now()
			v.leaveTries++
			sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
			continue
		}
		dx, dy, dz := v.DestX, v.DestY, v.DestZ
		// the text, when they set off from further away
		// (2.0.2) a hostile visit: no texts, no friendly call; close enough, they get out and attack
		if v.Hostile {
			v.texted, v.called = true, true
			// (2.2.18) the crew comes WITH the leader: sent off while the leader is still 220 m out, and the leader
			// holds back (30 m off, saying nothing) until they're all there, up to a minute. One man showed up,
			// said his line, and the rest arrived 1-2 minutes later.
			if v.Crew > 0 && !v.crewSent && d <= 220 {
				v.crewSent, v.crewAt = true, time.Now()
				go spawnCrew(v, p)
			}
			// (2.2.41) up to 20 s (was a minute): an encounter that's already started doesn't stand waiting
			if d <= 30 && !v.attacked && v.Crew > 0 && !crewReady(v, s) && time.Since(v.crewAt) < 20*time.Second {
				if !p.Veh && time.Since(v.lastCmd) > 4*time.Second {
					v.lastCmd = time.Now()
					sendCmd("ACT", "goto", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f", p.X, p.Y, p.Z)) // stay put
				}
				continue
			}
			if d <= 30 && !v.attacked {
				if p.Veh {
					// (2.2.52) told again every 4 s (one order wasn't enough: Eliezer sat in his car 2 m from Jason
					// and the fight never started); after three tries the game's own combat takes them out of the
					// car, or at you from it
					if time.Since(v.lastCmd) > 4*time.Second {
						v.lastCmd = time.Now()
						v.leaveTries++
						if v.leaveTries <= 3 {
							v.outOfCar = true
							sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
						} else {
							tg := v.Target
							if tg == "player" {
								tg = noID
							}
							sendCmd("ACT", "arm_if_unarmed", v.Ent, noID, "")
							sendCmd("ACT", "attack", v.Ent, tg, "")
							if v.leaveTries == 4 {
								docWrite("visit", v.Name+": wouldn't get out of their car: the attack starts anyway (the game's combat brings them out)")
							}
						}
					}
					continue
				}
				v.attacked = true
				v.State = "arrived"
				visitOnWay.Delete(v.Ent)
				markAggressor(v.Ent, v.Target, v.Why) // (2.1.50) they know THEY came for them
				if v.Style == "fists" {
					// (2.2.6) fists first: weapons away, straight into a fist fight
					tg := v.Target
					if tg == "player" {
						tg = noID
					}
					sendCmd("ACT", "brawl", v.Ent, tg, "")
					hostileStyle.Store(v.Ent, "fists")
				} else {
					// (2.2.6) guns out: armed if they had no gun of their own (the game's police-officer loadout), then
					// the gun on them, their piece said, and they open fire
					sendCmd("ACT", "arm_if_unarmed", v.Ent, noID, "")
					hostileStyle.Store(v.Ent, "gun")
					aimThenAttack(v.Ent, v.Target)
				}
				go pressAttack(v.Ent, v.Target) // (2.2.4) and they keep at it
				if v.Crew > 0 && !v.crewSent {
					v.crewSent = true
					go spawnCrew(v, p) // (2.1.28) their crew piles out with them
				}
				trig := hostileTrig(v)
				speakWhenClose(v.Ent, v.Target, trig, "visit-hostile") // (2.1.28) said once they're close, not dropped from 27 m
				emitEvent("npc_visit_arrived", map[string]any{"vn_id": n.VNID, "target": v.TargetName, "hostile": true}, v.Ent, v.Target, EmitOpts{Text: v.Name + " came after " + v.TargetName + " to hurt them", Importance: 4})
				addMemory(v.Key, "You went after "+v.TargetName+" to hurt them.")
				if v.Why != "" && v.Why != "texted" && v.Why != "coming after them" {
					go companionsLearnWhy(v.Name, v.TargetName, v.Why) // (2.1.49)
				}
				return
			}
		}
		if !v.texted && v.Target == "player" && d > 35 && hasContact(v.Key) {
			v.texted = true
			go visitHeadsUp(v, n, p.Veh, d) // (2.2.69) what they're coming about (or a discreet word), not just "almost there"
		}
		v.texted = true
		// (1.29) the player is driving (faster than 10 mph): the visitor drives after them and shouts out of the
		// window to get them to pull over; once the player slows down they pull up next to them and get out
		if v.Target == "player" && p.Veh && s.Player.Veh {
			if s.Player.Speed > 4.47 {
				v.State, v.chasing, v.slowSince = "chasing", true, time.Time{}
				if time.Since(v.lastCmd) > 6*time.Second {
					v.lastCmd = time.Now()
					sendCmd("ACT", "car_follow", v.Ent, noID, "")
				}
				if d < 45 && time.Since(v.lastShout) > 14*time.Second {
					v.lastShout = time.Now()
					trig := "(You're driving right behind " + v.TargetName + ", who's driving and hasn't noticed you" + visitFrom(v) + ". SHOUT out of your window to get their attention (by name if you know it) so they pull over: short, loud.)"
					if v.Hostile {
						trig = "(You're right behind " + v.TargetName + "'s car, coming for them. SHOUT a threat out of your window: short, loud.)"
					}
					ent := v.Ent
					requestSpeak(P1Directed, "visit-chase", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, "player", trig, 1, t) })
				}
				continue
			}
			if v.chasing {
				if v.slowSince.IsZero() {
					v.slowSince = time.Now()
				}
				if time.Since(v.slowSince) < 3*time.Second {
					continue
				}
				if d > 12 && time.Since(v.lastCmd) > 5*time.Second {
					v.lastCmd = time.Now()
					sendCmd("ACT", "drive_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", tx, ty, tz))
					continue
				}
				if d <= 12 {
					v.chasing = false
					v.outOfCar, v.lastCmd = true, time.Now()
					sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
				}
				continue
			}
		}
		// (1.29) by car: a parking spot at the curb near the player, driven to and stopped at; then they get out
		if p.Veh && !v.parkSet {
			v.parkSet = true
			if x, y, z, h, ok := roadNode(dx, dy, dz); ok && math.Hypot(x-dx, y-dy) < 45 {
				hr := h * math.Pi / 180
				v.parkX, v.parkY, v.parkZ = x+math.Cos(hr)*3, y+math.Sin(hr)*3, z // the right-hand curb
			} else {
				v.parkX, v.parkY, v.parkZ = dx, dy, dz
			}
		}
		atPark := v.parkSet && math.Hypot(p.X-v.parkX, p.Y-v.parkY) < 7
		switch {
		case v.Target == "player" && !v.Hostile && !v.companion && !p.Veh && d <= 100 && !isBriefVisit(v.Key) && v.QuestID == "" && visitInvited(v):
			// (2.0.32) on foot within 100 m of you: they're your companion from here (the companion package, the
			// map icon); the follow brings them the rest of the way. Everyone else of the same group meet joins too.
			v.companion = true
			sendCmd("ACT", companionCmd(), v.Ent, noID, "")
			setFollowing(v.Ent, true, true)
			publish("action", v.Name, v.Name+" is walking over to join you", nil)
			go companionGroupOf(v.Key, v.Started)
			continue
		case d <= 6 && v.companion:
			v.State = "arrived"
			visitOnWay.Delete(v.Ent)
			if !v.greeted {
				v.greeted = true
				arrivalLine(v)
			}
			emitEvent("npc_visit_arrived", map[string]any{"vn_id": n.VNID, "target": v.TargetName}, v.Ent, v.Target, EmitOpts{Text: v.Name + " came to see " + v.TargetName, Importance: 3})
			addMemory(v.Key, "You went to see "+v.TargetName)
			return
		case v.companion && !p.Veh:
			continue // following you: the follow task brings them over
		case !p.Veh && (d <= 4 || (v.Target == "player" && d <= approachArriveM())): // (2.2.51) they stop further off from you
			// (2.2.62) on foot: pulling up beside you isn't arriving. Priya said her piece from the driver's seat as
			// she pulled up; now they get out first (the cases below), walk up, then talk
			v.State = "arrived"
			visitOnWay.Delete(v.Ent)
			// (1.21) they say something about why they came (the texts), then stay with the player
			if !v.greeted {
				v.greeted = true
				arrivalLine(v)
			}
			if isBriefVisit(v.Key) {
				// (2.1.32) an IntelEngine visit is a short one: they talk, then get back in their car and leave.
				// Nobody becomes your companion from it.
				applyTalkPackage(v.Ent, v.Target)
				go briefStay(v)
			} else if v.Target == "player" && v.QuestID == "" && visitInvited(v) {
				ent := v.Ent
				go func() {
					time.Sleep(4 * time.Second)
					sendCmd("ACT", companionCmd(), ent, noID, "")
					setFollowing(ent, true, true)
					publish("action", v.Name, v.Name+" is with you now (following)", nil)
				}()
			} else {
				applyTalkPackage(v.Ent, v.Target)
			}
			emitEvent("npc_visit_arrived", map[string]any{"vn_id": n.VNID, "target": v.TargetName}, v.Ent, v.Target, EmitOpts{Text: v.Name + " came to see " + v.TargetName, Importance: 3})
			addMemory(v.Key, "You went to see "+v.TargetName)
			return
		case p.Veh && d > 30 && !atPark:
			v.State = "driving"
			if time.Since(v.lastCmd) > 8*time.Second {
				v.lastCmd = time.Now()
				sendCmd("ACT", "drive_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,3", v.parkX, v.parkY, v.parkZ))
			}
		case p.Veh:
			// (2.1.61) told again every 5 s while they're still in it: once wasn't always enough, and a visitor
			// sat in their car for good
			if time.Since(v.lastCmd) > 5*time.Second {
				v.outOfCar, v.lastCmd = true, time.Now()
				v.leaveTries++
				sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
			}
		default:
			v.State = "walking"
			visitOnWay.Store(v.Ent, time.Now()) // (2.2.21) their lines on the way don't stop and turn them
			// (2.2.21) stopped on purpose (a conversation package on them, a line being said): not stuck. Vanessa
			// went back and forth: her call-out line stopped her and turned her to you, the stuck check took that
			// for being caught on something and sent her 5 m to the side (toward a building), and so on.
			if inTalk(v.Ent) {
				dropTalk(v.Ent) // still on their way: they keep walking over
				v.stuckT, v.walkProg = time.Time{}, time.Now()
			} else if pedSpeakingNow(v.Ent) {
				v.stuckT, v.walkProg = time.Time{}, time.Now()
			}
			// (2.1.64) close, on foot, no closer for 8 s (walking into a pole, a wall): a step to the side, then on.
			// Stuck 12 s within 35 m: their first line is said from there, never nothing
			if d < 60 {
				// (2.1.85) stuck = they themselves haven't moved 2.5 m in 8 s and got no closer (walking round their
				// own car is moving, not stuck); after a sidestep the clock starts again (it fired every 3 s: Miller
				// walked back and forth by his car)
				moved := math.Hypot(p.X-v.stuckX, p.Y-v.stuckY) > 2.5
				if v.stuckT.IsZero() || d < v.stuckD-1.5 || moved {
					v.stuckD, v.stuckT, v.stuckX, v.stuckY = d, time.Now(), p.X, p.Y
				} else if time.Since(v.stuckT) > 12*time.Second && time.Now().After(v.sideUntil) {
					// (2.2.21) the same side each time (it was a random side every try: back and forth), the other
					// side only after two tries there got nowhere
					v.sideN++
					sgn := 1.0
					if (v.sideN/2)%2 == 1 {
						sgn = -1
					}
					a := math.Atan2(ty-p.Y, tx-p.X) + math.Pi/2*sgn
					sendCmd("ACT", "goto", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f", p.X+5*math.Cos(a), p.Y+5*math.Sin(a), p.Z))
					v.sideUntil, v.lastCmd = time.Now().Add(3*time.Second), time.Now()
					v.stuckD, v.stuckT, v.stuckX, v.stuckY = d, time.Now().Add(3*time.Second), p.X, p.Y
					docWrite("visit", fmt.Sprintf("%s: stuck %.0f m off; a step to the side", v.Name, d))
				}
				if time.Now().Before(v.sideUntil) {
					continue
				}
			}
			if time.Since(v.lastCmd) > 2*time.Second {
				v.lastCmd = time.Now()
				pace := ""
				if v.Urgent {
					pace = ",run"
				}
				if dd := math.Hypot(p.X-dx, p.Y-dy); dd > travelWalkMax && d > 100 {
					travel(npcSnapshot(v.Key), dx, dy, dz, v.Urgent) // (1.20) far away on foot: their own car, to the destination
				} else if d > travelWalkMax {
					travel(npcSnapshot(v.Key), tx, ty, tz, v.Urgent)
				} else {
					walkOrder(v, p, tx, ty, tz, pace, d)
				}
			}
		}
		// within shouting range: call out to the target
		if !v.called && d <= 22 && !p.Veh {
			v.called = true
			trig := "(You've just arrived to see " + v.TargetName + " and you can see them from here, a way off. Call out to get their attention (by name if you know it) and that you're coming over: a few words, not why you came; that's for when you're with them.)"
			ent, tgt := v.Ent, v.Target
			requestSpeak(P1Directed, "visit-call", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, tgt, trig, 1, t) })
		}
	}
}

func visitFailText() string {
	return []string{"ugh can't make it after all, something came up. sorry", "change of plans, can't come by rn. my bad", "not gonna make it, sorry. another time?"}[rand.Intn(3)]
}

// visitHeadsUp (2.2.69): the text a visitor sends as they get close: what they want to talk about, in a sentence, or
// a discreet "tell you when I see you" when that's how they'd play it (something touchy, something they'd rather say
// face to face, someone who's guarded by nature). The canned line only when the AI can't be reached.
func visitHeadsUp(v *Visit, n NPC, driving bool, dist float64) {
	why := strings.TrimSpace(visitWhyWords(v))
	thread := ""
	if v.Why == "texted" || v.Why == "invited" || why == "" {
		thread = phoneThreadText(v.Key, 6)
	}
	how := map[bool]string{true: "driving", false: "walking"}[driving]
	prompt := renderPrompt("setting", nil) + "\n\n" + fmt.Sprintf(`You are %s.
%s
How you stand with %s: %s.

You're on your way to see %s, %s, about %s away. Text them a heads-up that you're close.
Why you're coming: %s
%s
In the same text, say what you want to talk about or why you're coming, in your own words and specifics (one short sentence), OR, if it's touchy, private, or the kind of thing you'd rather say face to face (or you're just guarded like that), keep it discreet: a hint or a "tell you when I see you". You decide, as yourself. 1-2 short sentences, how you really text. Only the text, nothing else.`,
		n.Name, truncate(bioText(n), 700), playerName(), playerRelationWords(n.Key), playerName(), how, distWords(dist), firstNonEmpty(why, "the texts below"), map[bool]string{true: "The texts so far (newest last):\n" + thread, false: ""}[thread != ""])
	out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), n.Name+" (visit heads-up)")
	text := strings.Trim(strings.TrimSpace(stripThinking(out)), `"`)
	if err != nil || text == "" || len(text) > 400 {
		text = visitText(n, driving)
	}
	npcTexts(v.Key, text, "", "visit")
}

func visitText(n NPC, driving bool) string {
	lines := []string{"I'm close, be there in a minute", "almost there", "pulling up in a sec", "on my way, nearly there", "around the corner, don't go anywhere"}
	if !driving {
		lines = []string{"I'm close, be there in a minute", "almost there, walking over", "nearly there", "round the corner, don't go anywhere"}
	}
	return lines[rand.Intn(len(lines))]
}

func visitStatus() []map[string]any {
	visitMu.Lock()
	defer visitMu.Unlock()
	var out []map[string]any
	for _, v := range visits {
		if time.Since(v.Started) < 10*time.Minute {
			out = append(out, map[string]any{"name": v.Name, "target": v.TargetName, "state": v.State, "started": v.Started})
		}
	}
	return out
}

// visitReason: what brought them, for their lines: the phone conversation when they came because of texts.
func visitReason(v *Visit) string {
	if v.Target != "player" {
		return ""
	}
	th := phoneThreadText(v.Key, 8)
	if strings.TrimSpace(th) == "" {
		return ""
	}
	loc := ""
	if s := currentWorld(); s != nil {
		loc = locationAt(s.Player.X, s.Player.Y, s.Player.Interior, s.Player.Street, s.Player.Cross).Text()
	}
	return ". You came over to where " + v.TargetName + " is (" + firstNonEmpty(loc, "here") + "): THAT is the plan you two settled on; any other place mentioned earlier in the texts was replaced by it. The text conversation (newest last):\n" + th + "\nWhat you say follows from the newest messages (if they were hurt, in trouble, stranded: check on them first). Don't bring up going somewhere else unless the newest texts say so"
}

// arrivalLine: right there with them: the first thing they say in person.
func arrivalTrig(v *Visit) string {
	if strings.HasPrefix(v.Why, "you're the ") { // (2.4.4) a business's owner or manager called over at work
		return "(You just walked up in person: " + v.Why + ". Say what you'd say right now, to them.)"
	}
	own := ""
	if v.Reason != "" { // (2.1.31) a Director visit: their own idea, for a reason
		own = ". You came on your own: nobody called or invited you. Why you came: " + v.Reason + ". Open with that, in your own words (say why you're here), don't ask them what's going on or act like they called you"
		if v.Asked { // they asked first
			own = ". You texted to ask if you could come, and " + playerName() + " said yes: it was your idea, they didn't text you first. Why you came: " + v.Reason + ". Open with that, in your own words, and don't ask them why they texted or called"
		}
		own += ". Be specific: name the actual thing that brought you (what happened, who, where), not a vague hello"
	}
	return "(You just walked up to " + v.TargetName + " in person" + visitFrom(v) + own + visitReason(v) + ". Say what you'd say right now.)"
}

// visitConvIntent (2.2.36): why they came, as a conversation intent: owed until a line that carries it is actually
// played to whoever they came to see (arrivalSaid is set then, not when the line is asked for). A visit with no
// stated reason (an invite, the texts) has no set topic: any line to them counts.
func visitConvIntent(v *Visit) {
	if v.Ent == "" || v.Hostile {
		return
	}
	if ci, ok := openIntent(v.Ent); ok && ci.VisitID == visitIDOf(v) {
		return
	}
	topic := v.Reason
	if topic == "" && v.Why != "" && v.Why != "texted" && v.Why != "coming after them" && v.Why != "invited" {
		topic = v.Why
	}
	vv := v
	registerIntent(convIntent{Live: v.Ent, Target: firstNonEmpty(v.Target, "player"), Opening: arrivalTrig(v), Source: "visit",
		Reason: firstNonEmpty(v.Reason, v.Why), Topic: topic, AnyLine: topic == "", Required: true, VisitID: visitIDOf(v), QuestID: v.QuestID, ObjectiveID: v.ObjID, WantReply: v.WantReply,
		onDelivered: func(convIntent) { visitMu.Lock(); vv.arrivalSaid = true; visitMu.Unlock() },
		onEnd: func(ci convIntent) {
			if ci.State == "failed" || ci.State == "cancelled" { // never holds their other lines back for good
				visitMu.Lock()
				vv.arrivalSaid = true
				visitMu.Unlock()
			}
		}})
}

func visitIDOf(v *Visit) string { return v.Key + "@" + v.Started.Format("150405") }

func arrivalLine(v *Visit) {
	ent, tgt := v.Ent, v.Target
	if v.Hostile {
		v.arrivalSaid = true
	} else {
		visitConvIntent(v)
		noteIntentTry(ent)
		if !intentPendingFor(ent, "") { // (2.2.36) already said (you spoke first and their answer carried it)
			dropPrepped(ent)
			return
		}
	}
	if speakPrepped(ent, tgt) { // (2.1.53) made on their way over: said at once
		return
	}
	trig := arrivalTrig(v)
	// (2.5.5) they already called out to them on the way over ("Yo, Felicia?"): one greeting, not two. What's
	// said now carries on from it: why they came, no second hello.
	if prev := recentLineTo(ent, tgt, 90*time.Second); prev != "" {
		trig += " (You already greeted them a moment ago: \"" + truncate(prev, 120) + "\". No second greeting or hello: carry straight on to why you came.)"
	}
	requestSpeak(P1Directed, "visit-arrive", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, tgt, trig, 1, t) })
}

// hostileTrig: what a hostile visitor says once they've found who they came for.
func hostileTrig(v *Visit) string {
	why := ""
	if v.Why != "" && v.Why != "texted" && v.Why != "coming after them" {
		why = ". Why you're here, which you make clear in your own words: " + v.Why // (2.1.28) they say why
	}
	return "(You came here to hurt " + v.TargetName + " and you've found them. You're holding your gun on them right now, and in a few seconds you open fire. Before that, one or two lines, to them: who you are to them and exactly why you're here (the actual thing they did: what, who, when), so there's no mistake about it" + why + visitReason(v) + ".)"
}

// visitFrom (1.29): where they came from (their usual day at the hour they set off).
func visitFrom(v *Visit) string {
	if v.From == "" {
		return ""
	}
	return ", coming from " + v.From
}

// visitOf: their current (or last) visit.
func visitOf(key string) *Visit {
	visitMu.Lock()
	defer visitMu.Unlock()
	return visits[key]
}

// hostileToPlayer (2.0.2): someone who'd come after the player: an enemy, or someone who really dislikes them.
func hostileToPlayer(n NPC) bool {
	r := getRelation(n.Key, "player")
	return relationLevel(r) == "enemy" || r.Affinity <= -20
}

// uniqueCharacter (2.0.13): a story / cutscene / unique character (cs_jada_watts...) or a named game character:
// there's only one of them, so they're moved, never duplicated.
func uniqueCharacter(n NPC) bool {
	// (2.1.10) a game character id alone (PCHash) doesn't make them one of a kind: plenty of ordinary people the
	// game made (dancers, bank tellers) carry one. Only a known story character's does. Treating Wanda Washington
	// (a dancer) as unique moved any dancer of her model into her place instead of spawning her.
	return n.GameName != "" || (n.PCHash != "" && knownCharacter(parsePC(n.PCHash)) != "") || nonAmbientModel(n.ModelName)
}

// moveUniqueHere: finds the one copy of them in the loaded world and puts it out of view behind the player.
// done=false: they aren't around anywhere, so spawning them makes no duplicate.
func moveUniqueHere(n NPC, s *Snapshot, hostile bool) (string, string, bool, error) {
	var found Ped
	ok := false
	if n.ID != "" {
		if id, in := inWorld(s, n); in {
			found, ok = s.ped(id)
		}
	}
	if !ok {
		for _, p := range s.Peds {
			if p.Dead || !p.Human || p.Follower || p.Guard || p.Inpv {
				continue
			}
			if strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) {
				found, ok = p, true
				break
			}
		}
	}
	if !ok {
		return "", "", false, nil
	}
	if found.Prot || found.Conv && found.PC != 0 {
		return "", "", true, errors.New(n.Name + " is tied up in the story right now (a mission character): they can't come")
	}
	dist := 30.0
	if hostile {
		dist = 65
	}
	x, y, z := spawnBehind(s, dist)
	sendCmd("ACT", "clear", found.ID, noID, "")
	placePed(found.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	linkEntity(n.Key, found.ID)
	withNPC(n.Key, func(x *NPC) { x.Despawned = false })
	docWrite("visit", fmt.Sprintf("%s: moved from %.0f m away instead of spawned (there's only one of them)", n.Name, s.distToPlayer(found)))
	return found.ID, "moved in from elsewhere (not spawned: there's only one of them)", true, nil
}

// spawnPersonAt (2.0.13): spawns this person at a spot, unless they're a unique character who's already somewhere
// in the loaded world: then that one copy is moved there (no duplicate Jada Watts).
//
// (2.3.1) every persistent person's spawn goes through their one lifecycle (lifecycle.go): a body that still exists
// is theirs and is used; a companion with you is never given a second one.
func spawnPersonAt(n NPC, x, y, z, h float64) (string, error) {
	return spawnPersonGuarded(n, x, y, z, h, callerOf(2), false)
}

func spawnPersonRaw(n NPC, x, y, z, h float64) (string, error) {
	if uniqueCharacter(n) {
		if s := currentWorld(); s != nil {
			for _, p := range s.Peds {
				if p.Dead || !p.Human || p.Follower || p.Guard || p.Inpv || p.Prot {
					continue
				}
				if (n.ID != "" && p.ID == n.ID) || strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) {
					sendCmd("ACT", "clear", p.ID, noID, "")
					placePed(p.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
					docWrite("visit", n.Name+": moved here instead of spawned (there's only one of them)")
					return p.ID, nil
				}
			}
		}
	}
	return spawnAt("SPAWN", n.ModelKey, x, y, z, h, outfitFor(n)) // (2.0.67) in their own outfit
}

func sameModel(a, b string) bool {
	return a == "" || b == "" || strings.EqualFold(strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0"))
}

// existingVisitor (2.0.34): this person's own entity, if the game still has it (anywhere): used as is.
func existingVisitor(n NPC, s *Snapshot) (string, string, bool) {
	if n.ID == "" {
		return "", "", false
	}
	e, ok := entityInfo(n.ID)
	if !ok || !e.Exists || !sameModel(e.MK, n.ModelKey) {
		return "", "", false
	}
	d := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y)
	switch {
	case d <= 120 || (d <= 250 && (e.Veh || s.Player.Interior != 0)):
		return n.ID, "already around", true
	case e.Veh:
		sendCmd("ACT", "drive_car", n.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", s.Player.X, s.Player.Y, s.Player.Z))
		return n.ID, fmt.Sprintf("drives over (%.0f m away)", d), true
	}
	// (2.0.34b) on foot far off, you outdoors: their car is brought to where THEY are, they get in and drive
	// over (no moving them anywhere). Inside a building, or no car: brought up out of sight behind you.
	if s.Player.Interior == 0 {
		if veh, _ := ownCarNearAt(n, Ped{ID: n.ID, X: e.X, Y: e.Y, Z: e.Z}, s); veh != "" {
			sendCmd("ACT", "take_car", n.ID, veh, "run")
			go driveOverWhenIn(n.Key, n.ID)
			return n.ID, fmt.Sprintf("gets in their car and drives over (%.0f m away)", d), true
		}
	}
	x, y, z := spawnBehind(s, 30)
	placePed(n.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	return n.ID, "brought up out of sight (they were far off)", true
}

// driveOverWhenIn: once they're at the wheel, they drive to the player (the visit loop keeps it going).
func driveOverWhenIn(key, id string) {
	for t0 := time.Now(); time.Since(t0) < 90*time.Second; time.Sleep(2 * time.Second) {
		e, ok := entityInfo(id)
		if !ok || !e.Exists {
			return
		}
		if e.Veh {
			if s := currentWorld(); s != nil {
				sendCmd("ACT", "drive_car", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", s.Player.X, s.Player.Y, s.Player.Z))
			}
			return
		}
	}
}

// walkOrder (2.1.28): the walk part of a visit. The order used to be sent again every 5 seconds; each one restarts
// the game's route, which cut people off halfway through opening a door, so they stood at it. Now it's sent when
// the target moved (3 m) or they stopped getting closer for 8 s; stuck that long within 15 m (usually a door),
// they first step 2.5 m back, then walk again, so the game opens the door on a fresh approach.
func walkOrder(v *Visit, p Ped, tx, ty, tz float64, pace string, d float64) {
	now := time.Now()
	if v.walkBest == 0 || d < v.walkBest-1 {
		v.walkBest, v.walkProg = d, now
	}
	moved := math.Hypot(tx-v.walkTX, ty-v.walkTY) > 3
	stuck := now.Sub(v.walkProg) > 8*time.Second
	if !moved && !stuck {
		return
	}
	if stuck && d < 15 && now.Sub(v.backedOff) > 20*time.Second {
		v.backedOff = now
		l := math.Max(math.Hypot(tx-p.X, ty-p.Y), 0.1)
		bx, by := p.X-(tx-p.X)/l*2.5, p.Y-(ty-p.Y)/l*2.5
		sendCmd("ACT", "goto", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f", bx, by, p.Z))
		v.walkProg, v.walkBest = now, d
		v.walkTX, v.walkTY = -1e9, -1e9 // the real order goes out right after the step back
		return
	}
	if stuck {
		v.walkProg, v.walkBest = now, d
	}
	v.walkTX, v.walkTY = tx, ty
	if v.Target == "player" {
		sendCmd("ACT", "approach", v.Ent, noID, strings.TrimPrefix(pace, ","))
	} else {
		sendCmd("ACT", "goto", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f%s", tx, ty, tz, pace))
	}
}

// greetWhenClose (2.1.31): a visitor who became your companion on the way says their arrival line once they're
// within 8 m (up to 3 minutes; not while you're both driving off, they say it when you're close on foot or in the car).
func greetWhenClose(v *Visit) {
	for t0 := time.Now(); time.Since(t0) < 3*time.Minute; time.Sleep(time.Second) {
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(v.Ent)
		if !ok || p.Dead {
			return
		}
		if (v.Target == "player" && (s.distToPlayer(p) <= 15 || p.Inpv)) && !combatActive(p.ID) { // (2.1.53) within earshot
			arrivalLine(v)
			return
		}
	}
}

// (2.1.32) IntelEngine visits are brief: a quick talk (news, gossip, whatever brought them), then they leave.
var (
	briefMu     sync.Mutex
	briefVisits = map[string]time.Time{} // NPC key -> when their brief visit was set up
	briefLeave  = map[string]bool{}      // (2.1.32) EndVisit: leave now
)

// onBriefVisit: they're here (arrived) on an IntelEngine visit that hasn't ended.
func onBriefVisit(key string) bool {
	if !isBriefVisit(key) {
		return false
	}
	v := visitOf(key)
	return v != nil && v.State == "arrived"
}

func markBriefVisit(key string) {
	briefMu.Lock()
	briefVisits[key] = time.Now()
	briefMu.Unlock()
}

func isBriefVisit(key string) bool {
	briefMu.Lock()
	defer briefMu.Unlock()
	t, ok := briefVisits[key]
	return ok && time.Since(t) < 90*time.Minute
}

// briefStay: after they arrive, they stay while the talk goes on (at least 45 s); once nobody has said anything
// to or with them for 35 s (or after 5 minutes at most), they say a quick goodbye and leave in their car.
// (2.1.64) who you last said something to, and when (a short visit doesn't end before you've talked to them)
var (
	spokeToMu sync.Mutex
	spokeToAt = map[string]time.Time{} // NPC key -> when you last spoke to them
	briefAt   = map[string]time.Time{} // NPC key -> when their short visit arrived
)

func notePlayerSpokeTo(id string) {
	if k := npcKeyFor(id); k != "" {
		spokeToMu.Lock()
		spokeToAt[k] = time.Now()
		spokeToMu.Unlock()
	}
}

// talkedSinceArrival: you've said something to them since their short visit arrived.
func talkedSinceArrival(key string) bool {
	spokeToMu.Lock()
	defer spokeToMu.Unlock()
	a, ok := briefAt[key]
	return ok && spokeToAt[key].After(a)
}

func briefStay(v *Visit) {
	arrived := time.Now()
	spokeToMu.Lock()
	briefAt[v.Key] = arrived
	spokeToMu.Unlock()
	for {
		time.Sleep(3 * time.Second)
		n := npcSnapshot(v.Key)
		if n.Key == "" || n.Deceased || n.Following || n.Guard {
			break // you made them your companion yourself: that's yours to keep
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(v.Ent)
		if !ok || p.Dead {
			break
		}
		if combatActive(p.ID) {
			continue
		}
		// (2.2.62) quiet: 35 s since the last line either way (theirs, or yours to them), and none of theirs still
		// being written or played. Priya went while her answer to you was still coming.
		spokeToMu.Lock()
		youSpoke := spokeToAt[v.Key]
		spokeToMu.Unlock()
		quiet := time.Since(n.LastTalk) > 35*time.Second && time.Since(youSpoke) > 35*time.Second && !respPending(pkgActor(v.Ent)) && !pedSpeakingNow(v.Ent)
		briefMu.Lock()
		now := briefLeave[v.Key]
		delete(briefLeave, v.Key)
		briefMu.Unlock()
		if now && !talkedSinceArrival(v.Key) {
			docWrite("visit", v.Name+": wanted to head off before you'd said a word to them: stays")
		}
		// (2.1.64) they don't head off before you've talked to them (Vy Wu said her goodbye as her first real line
		// and left): until you do, they stay around up to 3 minutes; after, when it's gone quiet for 35 s
		talked := talkedSinceArrival(v.Key)
		if busy := respPending(pkgActor(v.Ent)) || pedSpeakingNow(v.Ent); busy {
			if now {
				briefMu.Lock()
				briefLeave[v.Key] = true // asked to go: once the line in hand is out
				briefMu.Unlock()
			}
			continue
		}
		if (now && talked) || (talked && time.Since(arrived) > 45*time.Second && quiet) || (!talked && time.Since(arrived) > 3*time.Minute) || time.Since(arrived) > 6*time.Minute {
			if now {
				time.Sleep(4 * time.Second) // their goodbye line (with the EndVisit action) is said first
			}
			ent, tgt := v.Ent, v.Target
			if !now {
				trig := "(You're heading off now: your short visit is done. Say a quick goodbye, a few words.)"
				requestSpeak(P1Directed, "visit-leave", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, tgt, trig, 1, t) })
				time.Sleep(6 * time.Second)
			}
			dropTalk(ent)
			n = npcSnapshot(v.Key)
			if n.Following || n.Guard {
				break
			}
			if !leaveByCar(n) {
				act("wander", n, "", "")
			}
			docWrite("visit", v.Name+": the short visit is over; they leave")
			publish("action", v.Name, v.Name+" heads off", nil)
			visitMu.Lock()
			v.Left = true
			visitMu.Unlock()
			break
		}
	}
	briefMu.Lock()
	delete(briefVisits, v.Key)
	briefMu.Unlock()
}

// saidToGroup: the trigger is the player's own line to their whole group (mygroup.go for the one who answers first,
// answerInTurn for the others). A visitor who still owed an arrival line was held back on it like on an unprompted
// remark, because only " says to you" counted as the player speaking to them.
func saidToGroup(trigger string) bool {
	return strings.Contains(trigger, " says to all of you (the whole group") || strings.Contains(trigger, " says to the whole group (")
}

// visitorHolding (2.1.50): someone on their way to you on a visit says nothing to you before their arrival line
// (it was a passing remark, "you ain't dead yet", and the reason they came never got said).
func visitorHolding(id, trigger string) bool {
	n := npcSnapshot(id)
	if n.Key == "" {
		return false
	}
	v := visitOf(n.Key)
	if v == nil || v.Target != "player" || v.arrivalSaid || v.State == "failed" || v.State == "" || time.Since(v.Started) > 20*time.Minute {
		return false
	}
	if strings.Contains(trigger, " says to you") || strings.Contains(trigger, " whispers to you") || strings.Contains(trigger, "says to you and") || saidToGroup(trigger) {
		return false // the player spoke to them: they answer
	}
	// (2.1.85) calling out to you from a way off is let through too (their piece still waits until they're with you)
	// (2.5.14) nor the retry of why they came (convintent.go): Felicia Freeman's three retries were all held back here,
	// as "a line before their arrival line", so her reason never came out and she walked off after one line
	return !strings.HasPrefix(trigger, "(You just walked up") && !strings.HasPrefix(trigger, "(You came here to hurt") && !strings.HasPrefix(trigger, "(You've just arrived to see") &&
		!strings.HasPrefix(trigger, intentRetryPrefix)
}

// hostileVisitor (2.1.74): id is on (or just made) a visit to hurt someone.
func hostileVisitor(id string) bool {
	n := npcSnapshot(id)
	if n.Key == "" {
		return false
	}
	v := visitOf(n.Key)
	return v != nil && v.Hostile && time.Since(v.Started) < 30*time.Minute
}

// talkedDown (2.2.4): ped id -> when they took the CalmDown action (talked down: they stop pressing an attack).
var talkedDown sync.Map

// hostileStyle (2.2.6): ped id -> "gun" or "fists": how a hostile visitor and their crew came at the player.
var hostileStyle sync.Map

// armForStyle (2.2.6): a crew member set up the way their leader came: armed (if they had no gun) or fists.
func armForStyle(id, style string) {
	hostileStyle.Store(id, style)
	if style == "gun" {
		sendCmd("ACT", "arm_if_unarmed", id, noID, "")
	}
}

// pressAttack (2.2.4): someone who came to hurt the player keeps at it. Shawn Spencer, 06:18: said "I'm here to
// finish it", the game's fight ended 7 s later with nobody hit, and he stood there for good: the visit was over
// for ViceNet once the attack was given once. Now, for 4 minutes: whenever they're not fighting (the game dropped
// it), not fleeing, not down and not holding the player at gunpoint, and the player is within 80 m, the attack is
// given again (every 3 s at most). It stops when they're dead, flee, were talked down (CalmDown), or the player is
// far away.
func pressAttack(id, target string) {
	start := time.Now()
	time.Sleep(12 * time.Second) // their line and the aim first (aimThenAttack)
	idle := 0
	for time.Since(start) < 4*time.Minute {
		time.Sleep(3 * time.Second)
		if v, ok := talkedDown.Load(id); ok && v.(time.Time).After(start) {
			docWrite("visit", npcName(id)+": talked down: no longer pressing the attack")
			return
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(id)
		if !ok || p.Dead {
			return
		}
		if p.Flee {
			return
		}
		tx, ty, alive := s.Player.X, s.Player.Y, s.Player.HP > 0
		t := ""
		if target != "" && target != "player" && target != noID {
			q, ok := s.ped(target)
			if !ok || q.Dead {
				return
			}
			tx, ty, alive, t = q.X, q.Y, true, target
		}
		if !alive {
			continue
		}
		d := math.Hypot(p.X-tx, p.Y-ty)
		if d > 150 {
			return
		}
		if p.Combat || p.Shoot || p.Down || p.Ragdoll || p.Veh || aimingAt(id) != "" || d > 80 {
			idle = 0
			continue
		}
		idle++
		if idle < 2 { // idle on two checks in a row (6 s): not just between the game's own attack moves
			continue
		}
		n := npcSnapshot(id)
		if n.ID == "" {
			n.ID = id
		}
		docWrite("visit", fmt.Sprintf("%s: standing around %.0f m from who they came for: attacking again", npcName(id), d))
		if st, _ := hostileStyle.Load(id); st == "fists" {
			tg := t
			if tg == "" {
				tg = noID
			}
			sendCmd("ACT", "brawl", id, tg, "") // (2.2.6) still with their fists
		} else {
			act("attack", n, t, "")
		}
		idle = 0
		time.Sleep(3 * time.Second)
	}
}

// crewReady (2.2.18): the leader's crew is there: everyone made who's still standing is within 35 m of who they
// came for (and at least one was made, or 10 s passed without any: then they come alone).
func crewReady(v *Visit, s *Snapshot) bool {
	visitMu.Lock()
	ids := append([]string(nil), v.CrewIDs...)
	visitMu.Unlock()
	if len(ids) == 0 {
		return time.Since(v.crewAt) > 10*time.Second
	}
	tx, ty := s.Player.X, s.Player.Y
	if v.Target != "player" {
		if q, ok := s.ped(v.Target); ok {
			tx, ty = q.X, q.Y
		}
	}
	for _, id := range ids {
		if p, ok := s.ped(id); ok && !p.Dead && math.Hypot(p.X-tx, p.Y-ty) > 35 {
			return false
		}
	}
	return true
}

// visitInvited (2.2.34): you asked them to come (texted them over, a plan you made, a meeting, the dashboard, back
// from an errand you sent them on). Someone who came on their own ("decided to"), or because another person sent
// them, doesn't become your companion on arriving: they come, talk, and you can ask them along.
func visitInvited(v *Visit) bool {
	w := strings.ToLower(v.Why)
	switch {
	case w == "decided to" || strings.Contains(w, "asked you to come over"):
		return false
	case w == "texted" || w == "dashboard" || w == "done with the errand" || w == "meeting here" ||
		strings.HasPrefix(w, "late for the meeting") || strings.HasPrefix(w, "the plan for"):
		return true
	}
	return askedAlong(v.Ent)
}

// recentLineTo (2.5.5): the last thing ent said to target within d ("" none).
func recentLineTo(ent, target string, d time.Duration) string {
	n := npcSnapshot(ent)
	tn := npcName(target)
	if target == "player" {
		tn = playerName()
	}
	for i := len(n.History) - 1; i >= 0; i-- {
		l := n.History[i]
		if time.Since(l.Time) > d {
			break
		}
		if l.Speaker == n.Name && (strings.Contains(l.Text, "(to "+tn+")") || !strings.Contains(l.Text, "(to ")) {
			return strings.TrimSpace(strings.Split(l.Text, " (to ")[0])
		}
	}
	return ""
}

// visitReplied (2.5.5): a host who was greeted by their visitor answers once (entity of the visitor -> done).
var visitReplied sync.Map

// visitorGreetingFor: speaker is a visitor who came to see target and has just arrived (the line to answer).
func visitorGreetingFor(speaker, target string) bool {
	if target == "" || target == "player" {
		return false
	}
	visitMu.Lock()
	defer visitMu.Unlock()
	for _, v := range visits {
		if v.Ent == speaker && v.Target == target && !v.Hostile && (v.State == "arrived" || v.greeted) {
			_, done := visitReplied.LoadOrStore(v.Ent+"|"+v.Key, true)
			return !done
		}
	}
	return false
}
