package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// Travel (1.20): how an NPC gets somewhere. Close (under 250 m): they walk (or run). Further: in the car they're in;
// on foot, their own car (the one in their record: model, colour, plate) is spawned on the road next to them, they
// walk over, get in and drive there. The spawned car stays theirs this session and is reused. If it can't be
// spawned, they take whatever car is closest (the old way) or walk.

const travelWalkMax = 250.0

var (
	travelMu      sync.Mutex
	ownCars       = map[string]string{} // NPC key -> their spawned car's entity (this session)
	travelPending = map[string]bool{}
)

// travel sends n to (x,y,z). run: hurry on foot. Safe to call again while they're on their way.
func travel(n NPC, x, y, z float64, run bool) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	p, ok := s.ped(n.ID)
	if !ok {
		return ""
	}
	// (2.0.41) your companion stays with you: no driving off to a meet-up, their usual day, an errand (that's
	// what had a companion following you in her car turn off and drive somewhere else). Only with you in their
	// car do they drive somewhere (they're taking you).
	if (n.Following || n.Guard || p.Follower || p.Guard || carFollowing(n.Key)) && !(p.Veh && p.Inpv) {
		docWrite("travel", n.Name+" is your companion: stays with you instead of going off somewhere")
		return ""
	}
	// (2.1.62) an employee on their hours goes nowhere but work: already there, they stay put
	// (2.2.24) not while a mission needs them somewhere: Esther, sent to Ajeja's Cafe for her part of a job, was
	// turned round toward her work every few seconds ("due at work: heads to Rico's instead"), so she walked off as
	// you arrived and wandered back and forth through the whole step
	if e, ok := employeeStays(n); ok && math.Hypot(x-e.WorkX, y-e.WorkY) > 60 && !questKeepsThem(n.VNID) {
		if math.Hypot(p.X-e.WorkX, p.Y-e.WorkY) < 60 {
			docWrite("travel", n.Name+" is at work ("+e.WorkName+") on their hours: stays instead of going off somewhere")
			return ""
		}
		x, y, z = e.WorkX, e.WorkY, e.WorkZ
		docWrite("travel", n.Name+" is due at work: heads to "+e.WorkName+" instead")
	}
	arg := fmt.Sprintf("%.1f,%.1f,%.1f", x, y, z)
	d := math.Hypot(p.X-x, p.Y-y)
	switch {
	case p.Veh:
		driveParkWalk(n, x, y, z, "", true) // (2.0.9) park on the street in front, then walk in
		return "driving"
	case d < travelWalkMax:
		if run {
			arg += ",run"
		}
		act("goto", n, "", arg)
		navStart(n, x, y, z, run, "travel") // (2.2.38) supervised: retried, then their car, never a teleport
		return "walking"
	}
	travelMu.Lock()
	busy := travelPending[n.Key]
	travelPending[n.Key] = true
	travelMu.Unlock()
	if !busy {
		go fetchOwnCarAndDrive(n, x, y, z)
	}
	return "getting their car"
}

func fetchOwnCarAndDrive(n NPC, x, y, z float64) {
	defer func() { travelMu.Lock(); delete(travelPending, n.Key); travelMu.Unlock() }()
	arg := fmt.Sprintf("%.1f,%.1f,%.1f", x, y, z)
	veh, how := ownCarNear(n)
	if veh == "" {
		time.Sleep(1500 * time.Millisecond) // (1.26) a second try: streaming, a busy spawner
		veh, how = ownCarNear(n)
	}
	if veh == "" {
		// (1.26) never someone else's car (it used to be the closest one: often the player's). They walk.
		docWrite("travel", n.Name+": couldn't get their own car ("+how+"); walking")
		publish("action", n.Name, n.Name+" couldn't get their car ("+how+") and walks", nil)
		act("goto", n, "", arg)
		return
	}
	act("take_car", n, veh, "")
	publish("action", n.Name, n.Name+" goes to their car ("+how+")", nil)
	for t0 := time.Now(); time.Since(t0) < 35*time.Second; time.Sleep(time.Second) {
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok || p.Dead || p.Combat {
			return
		}
		if travelAbort(n, p) { // (2.2.13) became your companion meanwhile: they stay with you
			return
		}
		if p.Veh {
			travelMu.Lock()
			delete(travelCarFails, n.Key)
			travelMu.Unlock()
			driveParkWalk(n, x, y, z, "", true) // (2.0.9) park on the street in front, then walk in
			docWrite("travel", n.Name+" drives off in their own car")
			return
		}
	}
	// (2.1.31) the second time they walked to their car and didn't get in (Julio: five rounds of it, 3 minutes),
	// and out of sight (100 m+ from you): they're put in its driver's seat and drive off
	travelMu.Lock()
	travelCarFails[n.Key]++
	fails := travelCarFails[n.Key]
	travelMu.Unlock()
	if s := currentWorld(); s != nil && fails >= 2 {
		if p, ok := s.ped(n.ID); ok && s.distToPlayer(p) > 100 && !p.Dead {
			sendCmd("ACT", "seat_in_car", n.ID, veh, "")
			for t0 := time.Now(); time.Since(t0) < 6*time.Second; time.Sleep(500 * time.Millisecond) {
				if w := currentWorld(); w != nil {
					if q, ok := w.ped(n.ID); ok && q.Veh {
						travelMu.Lock()
						delete(travelCarFails, n.Key)
						travelMu.Unlock()
						driveParkWalk(n, x, y, z, "", true)
						docWrite("travel", n.Name+" couldn't get into their car twice: seated in it (out of sight) and drives off")
						return
					}
				}
			}
		}
	}
	// (2.1.77) they came in that car, so they leave in it: Flor walked off into a bush after 35 s. Walked right
	// up to the car and told to get in once more; still not in: they wait by it and are seated once you're 60 m
	// off (never in front of you), and only walk if the car's gone.
	if carGetIn(n, veh, 30*time.Second, true) {
		driveParkWalk(n, x, y, z, "", true)
		docWrite("travel", n.Name+" got into their car on the second try and drives off")
		return
	}
	for t0 := time.Now(); time.Since(t0) < 4*time.Minute; time.Sleep(2 * time.Second) {
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok || p.Dead || p.Combat {
			return
		}
		if travelAbort(n, p) { // (2.2.13) became your companion meanwhile: they stay with you
			return
		}
		if p.Veh {
			driveParkWalk(n, x, y, z, "", true)
			docWrite("travel", n.Name+" got into their car and drives off")
			return
		}
		v, have := vehByID(s, veh)
		if !have {
			break // the car's gone (out of range, or wrecked): they walk
		}
		if s.distToPlayer(p) > 60 {
			sendCmd("ACT", "seat_in_car", n.ID, veh, "")
			if carGetIn(n, veh, 6*time.Second, false) {
				driveParkWalk(n, x, y, z, "", true)
				docWrite("travel", n.Name+" couldn't get into their car: seated in it once you were 60 m off, and drives off")
				return
			}
		} else if dist(p.X, p.Y, p.Z, v.X, v.Y, v.Z) > 4 {
			act("goto", n, "", besideCar(p, v)) // wait by the car (beside it: its own spot had them climb onto the roof), not in a bush
		}
	}
	if w := currentWorld(); w != nil {
		if p, ok := w.ped(n.ID); ok && travelAbort(n, p) {
			return
		}
	}
	docWrite("travel", n.Name+" didn't get into their car in time (and it's gone); walking")
	act("goto", n, "", arg)
}

// vehByID (2.1.77): a vehicle near the player by its entity.
func vehByID(s *Snapshot, id string) (VehInfo, bool) {
	for _, v := range s.Vehs {
		if v.ID == id {
			return v, true
		}
	}
	return VehInfo{}, false
}

// carGetIn (2.1.77): walks them to the car first (walk true) and has them get in; true once they're in.
func carGetIn(n NPC, veh string, wait time.Duration, walk bool) bool {
	if walk {
		if s := currentWorld(); s != nil {
			if v, ok := vehByID(s, veh); ok {
				if p0, ok0 := s.ped(n.ID); ok0 {
					act("goto", n, "", besideCar(p0, v))
				}
				for t0 := time.Now(); time.Since(t0) < 15*time.Second; time.Sleep(time.Second) {
					w := currentWorld()
					if w == nil {
						continue
					}
					p, ok1 := w.ped(n.ID)
					v2, ok2 := vehByID(w, veh)
					if ok1 && travelAbort(n, p) {
						return false
					}
					if !ok1 || !ok2 || dist(p.X, p.Y, p.Z, v2.X, v2.Y, v2.Z) < 3.5 {
						break
					}
				}
			}
		}
		act("take_car", n, veh, "")
	}
	for t0 := time.Now(); time.Since(t0) < wait; time.Sleep(500 * time.Millisecond) {
		if w := currentWorld(); w != nil {
			if p, ok := w.ped(n.ID); ok && p.Veh {
				return true
			} else if !ok || p.Dead || travelAbort(n, p) {
				return false
			}
		}
	}
	return false
}

var travelCarFails = map[string]int{} // (2.1.31) under travelMu

// ownCarNear: their car's entity near them: the one spawned earlier if it's still close, else a new one on the
// closest road.
func ownCarNear(n NPC) (string, string) {
	s := currentWorld()
	if s == nil {
		return "", "no game"
	}
	p, ok := s.ped(n.ID)
	if !ok {
		return "", "not in the world"
	}
	return ownCarNearAt(n, p, s)
}

// (2.0.90) one car per person: two callers at once (a companion let go who both "leaves by car" and goes to get
// their car, a visit and a ride...) each found no car yet and each spawned one: two cars. Now the second waits for
// the first and then finds the car it got.
var (
	ownCarLocksMu sync.Mutex
	ownCarLocks   = map[string]*sync.Mutex{}
)

func ownCarLock(key string) *sync.Mutex {
	ownCarLocksMu.Lock()
	defer ownCarLocksMu.Unlock()
	m := ownCarLocks[key]
	if m == nil {
		m = &sync.Mutex{}
		ownCarLocks[key] = m
	}
	return m
}

// ownCarNearAt (2.0.34b): their car near where they are (p can be made from EXISTS for someone out of range).
func ownCarNearAt(n NPC, p Ped, s *Snapshot) (string, string) {
	l := ownCarLock(n.Key)
	l.Lock()
	defer l.Unlock()
	if fresh := npcSnapshot(n.Key); fresh.Key != "" {
		n = fresh // what the caller before us noted (their car's entity)
	}
	if ns := currentWorld(); ns != nil {
		s = ns
	}
	return ownCarNearAt0(n, p, s)
}

func ownCarNearAt0(n NPC, p Ped, s *Snapshot) (string, string) {
	if n.Police { // (2.0.66) an officer's own car is a police car
		ensurePoliceCar(n.Key)
		n = npcSnapshot(n.Key)
	}
	// (2.0.46) a car of theirs standing empty right by them (the one they just got out of, even if ViceNet lost
	// track of it or took it for yours): that one - not a second car spawned up the road
	if n.Car != nil && carMK(n.Car) != "" {
		for _, v := range s.Vehs {
			if v.Driver == "" && v.Pax == 0 && v.MK != "" && sameModel(v.MK, carMK(n.Car)) && math.Hypot(v.X-p.X, v.Y-p.Y) < 12 { // (2.0.90) 12 m, was 30: a parked stranger's car of the same model got taken
				noteOwnCar(n.Key, v.ID)
				return v.ID, "right here"
			}
		}
	}
	old := ownCarEnt(n)
	if old != "" {
		for _, v := range s.Vehs {
			if v.ID == old && math.Hypot(v.X-p.X, v.Y-p.Y) < 80 && v.Driver == "" {
				return old, "parked nearby"
			}
		}
		// (2.0.31) not in the nearby-cars list (busy street, a crowd): asked about directly. A second car of
		// theirs was spawned while the one they came in was still parked there: two cars, the "wrong" one used.
		if e, ok := entityInfo(old); ok && e.Exists && (n.Car == nil || e.MK == "" || strings.EqualFold(strings.TrimLeft(e.MK, "0"), strings.TrimLeft(carMK(n.Car), "0"))) &&
			math.Hypot(e.X-p.X, e.Y-p.Y) < 300 && (e.Drv == "" || e.Drv == n.ID) {
			return old, "where they left it"
		}
	}
	ensureCarAny(n.Key) // (1.21) a basic car for people from before cars were assigned
	n = npcSnapshot(n.Key)
	if n.Car == nil || carMK(n.Car) == "" {
		return "", "no car on record"
	}
	// (2.1.10) a car spawn for them that answered "unknown" in the last 40 s may still turn up (adoptLateCar
	// is watching for it): no second spawn. A visit asked again every 12 s and made three cars.
	if carSpawnPending(n.Key) {
		return "", "spawn unclear: their car may still be on its way"
	}
	// a road spot a little away from them, not on top of them; (1.26) several tries, then right beside them
	h := p.H * math.Pi / 180
	type spot struct{ x, y, z, h float64 }
	var spots []spot
	// (2.0.34) on a road only (the game's road nodes), at least 8 m from them: never right next to them, never
	// on a sidewalk, a lawn or in a building's doorway
	// (2.2.29) first through the spawn placement service: beside the road, not in a lane, not on another car
	if sp, ok := vehParkSpot(p.X, p.Y, p.Z, 8, 35, "own car of "+n.Name, nil); ok {
		spots = append(spots, spot{sp.X, sp.Y, sp.Z, sp.H})
	}
	for _, off := range [][2]float64{{0, 15}, {15, 0}, {-15, 0}, {0, -15}, {0, 30}, {30, 0}, {-30, 0}, {0, -30}} {
		if len(spots) > 0 {
			break
		}
		ox := p.X - math.Sin(h)*off[1] + math.Cos(h)*off[0]
		oy := p.Y + math.Cos(h)*off[1] + math.Sin(h)*off[0]
		if x, y, z, hd, ok := roadNode(ox, oy, p.Z); ok {
			if d := math.Hypot(x-p.X, y-p.Y); d >= 8 && d <= 80 {
				spots = append(spots, spot{x, y, z, hd})
				break
			}
		}
	}
	if len(spots) == 0 {
		// (2.0.34b) a car always appears: somewhere cars have driven near them this session, else a little way
		// off them (12 m, away from you), wherever that is
		if x, y, z, hd, ok := trailSpot(p.X, p.Y, 8, 90, 18, math.NaN(), 0, 0); ok {
			spots = append(spots, spot{x, y, z, hd})
		}
		// (2.0.91) indoors (a lobby, a shop, a home): never "a little way off them" - that put her car inside the
		// building. Then it's no road close to them, and they say so (or go outside first)
		indoors := (p.Int != nil && *p.Int > 0) || (s.Player.Interior > 0 && s.distToPlayer(p) < 30)
		ax, ay := p.X-s0PlayerX(), p.Y-s0PlayerY()
		if l := math.Hypot(ax, ay); l > 0.5 {
			ax, ay = ax/l, ay/l
		} else {
			ax, ay = -math.Sin(h), math.Cos(h)
		}
		for _, d := range []float64{12, 9, 15} {
			if indoors {
				break
			}
			spots = append(spots, spot{p.X + ax*d, p.Y + ay*d, p.Z, p.H})
		}
		if len(spots) == 0 {
			docWrite("spawn", n.Name+": indoors with no road answering: no car spawned inside")
			return "", "indoors"
		}
		docWrite("spawn", n.Name+": no road node answered near them; their car goes on a driven-on spot or a little way off them")
	}
	var id string
	err := fmt.Errorf("no spot")
	for _, sp := range spots {
		if id, err = spawnVehAt(carMK(n.Car), sp.x, sp.y, sp.z+0.4, sp.h); err == nil {
			go fitOwnCar(n, id) // (2.0.20) its colour; (2.0.67) a police build, or the parts of their real car
			break
		}
		if !spawnSurelyNothing(err) {
			// (2.0.90) no answer in time; (2.0.91) or a failure that doesn't say nothing was made ("unknown", "it
			// didn't show up"): the car may well be there. Another spot or a basic car made it two cars (one
			// inside the other), so no more tries; if it turns up, it's theirs (adoptLateCar)
			go adoptLateCar(n.Key, carMK(n.Car), sp.x, sp.y)
			return "", "spawn unclear: " + err.Error()
		}
	}
	if err != nil && spawnSurelyNothing(err) {
		// their model wouldn't spawn: a basic car of their tier instead (still theirs)
		if mk := basicCarMK(); mk != "" && mk != carMK(n.Car) {
			for _, sp := range spots {
				if id, err = spawnVehAt(mk, sp.x, sp.y, sp.z+0.4, sp.h); err == nil {
					break
				}
				if !spawnSurelyNothing(err) { // (2.0.91) maybe made: no second one
					go adoptLateCar(n.Key, mk, sp.x, sp.y)
					break
				}
			}
		}
	}
	if err != nil {
		return "", "spawn failed: " + err.Error()
	}
	noteOwnCar(n.Key, id)
	scooterDelivered(n) // (2.1.50) a car brought in next to them came by Scooter Bros
	if n.Car.Police {
		return id, "their " + n.Car.Name
	}
	return id, "their " + firstNonEmpty(n.Car.Color+" "+n.Car.Name, "car")
}

// noteOwnCar: a car spawned for them elsewhere (a visit) is theirs too.
func noteOwnCar(key, veh string) {
	travelMu.Lock()
	ownCars[key] = veh
	travelMu.Unlock()
	// (2.0.2) kept on their persistent record too, so they know which car is theirs to go back to
	withNPC(key, func(n *NPC) { n.CarEnt, n.CarEntAt = veh, time.Now() })
}

type entInfo struct {
	Exists  bool
	X, Y, Z float64
	MK      string
	Drv     string
	Veh     bool // a ped: in a vehicle
}

// entityInfo (2.0.31): does this entity still exist, where, its model and (a car) who drives it.
func entityInfo(id string) (entInfo, bool) {
	var e entInfo
	if id == "" || !isConnected() {
		return e, false
	}
	req, ch := newReq()
	sendCmd("EXISTS", req, id)
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		return e, false
	}
	_ = json.Unmarshal(b, &e) // exists, x, y, z, mk, drv (field names match case-insensitively)
	return e, true
}

// ownCarEnt: the entity of their car this session (from memory, or their record).
func ownCarEnt(n NPC) string {
	travelMu.Lock()
	v := ownCars[n.Key]
	travelMu.Unlock()
	if v == "" && n.CarEnt != "" && time.Since(n.CarEntAt) < 12*time.Hour {
		v = n.CarEnt
	}
	return v
}

func s0PlayerX() float64 {
	if s := currentWorld(); s != nil {
		return s.Player.X
	}
	return 0
}

func s0PlayerY() float64 {
	if s := currentWorld(); s != nil {
		return s.Player.Y
	}
	return 0
}

// leaveByCar (2.0.46): someone leaving (done with you, got out of your car, stopped following) goes by car, in
// the direction of where their day has them now (their schedule's place for this hour, else home): the car
// they're at the wheel of, else their own (the one right there, else brought to the road by them). Never on foot.
// false when there's nowhere on record to go.
func leaveByCar(n NPC) bool {
	if e, ok := employeeStays(n); ok { // (2.1.62) on their hours: to work (or staying there), not off by car
		travel(n, e.WorkX, e.WorkY, e.WorkZ, false)
		return true
	}
	dest, ok := ownDestination(n)
	if !ok {
		if h := homeOf(n); h != nil && (h.X != 0 || h.Y != 0) {
			dest, ok = Place{X: h.X, Y: h.Y, Z: h.Z, Name: firstNonEmpty(h.Text, "home")}, true
		}
	}
	if !ok {
		return false
	}
	s := currentWorld()
	if s == nil {
		return false
	}
	p, here := s.ped(n.ID)
	if !here || p.Dead {
		return false
	}
	docWrite("travel", n.Name+" leaves by car for "+dest.Name)
	if p.Veh && p.Drv && !p.Inpv {
		driveParkWalk(n, dest.X, dest.Y, dest.Z, "", true)
		return true
	}
	if p.Veh {
		sendCmd("ACT", "leave_vehicle", n.ID, noID, "")
	}
	travelMu.Lock()
	busy := travelPending[n.Key]
	travelPending[n.Key] = true
	travelMu.Unlock()
	if !busy {
		go func() {
			time.Sleep(2 * time.Second)
			fetchOwnCarAndDrive(npcSnapshot(n.Key), dest.X, dest.Y, dest.Z)
		}()
	}
	return true
}

// isTimeout: awaitReply gave up waiting.
func isTimeout(err error) bool {
	return err != nil && strings.Contains(err.Error(), "didn't answer")
}

// adoptLateCar (2.0.90): a spawn that answered late: the empty car of their model that turned up at that spot in
// the next 15 s is noted as theirs, so the next "get your car" uses it instead of spawning another.
func adoptLateCar(key, mk string, x, y float64) {
	notePendingCar(key, true)
	defer notePendingCar(key, false)
	for t0 := time.Now(); time.Since(t0) < 40*time.Second; time.Sleep(time.Second) {
		s := currentWorld()
		if s == nil {
			continue
		}
		for _, v := range s.Vehs {
			if v.Driver == "" && v.MK != "" && sameModel(v.MK, mk) && math.Hypot(v.X-x, v.Y-y) < 6 {
				noteOwnCar(key, v.ID)
				docWrite("spawn", npcName(key)+": their car turned up late; it's theirs")
				// (2.1.5) and made to look like theirs: a late car (ViceHook answering without the entity, the usual
				// case) kept the random look the game spawned it in
				if n := npcSnapshot(key); n.Car != nil && sameModel(mk, carMK(n.Car)) {
					go fitOwnCar(n, v.ID)
				}
				return
			}
		}
	}
}

// spawnSurelyNothing (2.0.91): the spawner's failure says no vehicle was created (busy, refused, model not loaded,
// can't run here): safe to try again elsewhere. Anything else (no answer, "unknown", "didn't show up") may have
// made one.
func spawnSurelyNothing(err error) bool {
	if err == nil {
		return false
	}
	e := strings.ToLower(err.Error())
	for _, w := range []string{"too many at once", "is busy", "didn't load", "refused it", "queue stayed busy", "didn't take it",
		"game image", "only build", "no script program", "no model key", "no spot"} {
		if strings.Contains(e, w) {
			return true
		}
	}
	return false
}

// (2.1.10) one car spawn in doubt per person at a time
var (
	pendCarMu sync.Mutex
	pendCar   = map[string]bool{}
)

func notePendingCar(key string, on bool) {
	pendCarMu.Lock()
	defer pendCarMu.Unlock()
	if on {
		pendCar[key] = true
	} else {
		delete(pendCar, key)
	}
}

func carSpawnPending(key string) bool {
	pendCarMu.Lock()
	defer pendCarMu.Unlock()
	return pendCar[key]
}

// scooterDelivered (2.1.50): a car ViceNet brings in next to someone (theirs, which wasn't anywhere near) is
// understood as delivered by Scooter Bros, the service that drops your car off near you.
func scooterDelivered(n NPC) {
	car := "car"
	if n.Car != nil {
		car = firstNonEmpty(strings.TrimSpace(n.Car.Color+" "+n.Car.Name), "car")
	}
	withNPC(n.Key, func(x *NPC) { x.ScooterAt = time.Now() })
	addMemory(n.Key, "You had Scooter Bros deliver your "+car+" to you; it was dropped off nearby.")
}

// ownCarWhere (2.1.50): whether their own car is really nearby (spawned in the game, how far), or not here.
func ownCarWhere(n NPC, s *Snapshot) (near bool, d float64) {
	ent := ownCarEnt(n)
	if ent == "" || s == nil {
		return false, 0
	}
	px, py := s.Player.X, s.Player.Y
	if p, ok := s.ped(n.ID); ok {
		px, py = p.X, p.Y
	}
	for _, v := range s.Vehs {
		if v.ID == ent {
			d = math.Hypot(v.X-px, v.Y-py)
			return d < 200, d
		}
	}
	return false, 0
}

// travelAbort (2.2.13): they've become your companion (or bodyguard) since the trip started: the trip is off.
// Kavya, asked to go somewhere before she joined you, kept walking back to "her car" for minutes (climbing onto
// its roof) while the companion follow put her back by you each time.
func travelAbort(n NPC, p Ped) bool {
	cur := npcSnapshot(n.Key)
	if cur.Following || cur.Guard || p.Follower || p.Guard || carFollowing(n.Key) {
		if !(p.Veh && p.Inpv) {
			docWrite("travel", n.Name+" is your companion now: the trip to their car is off")
			return true
		}
	}
	return false
}

// besideCar (2.2.13): a spot 2.5 m from the car on their side of it (walking to the car's own spot put them on
// its roof).
func besideCar(p Ped, v VehInfo) string {
	dx, dy := p.X-v.X, p.Y-v.Y
	l := math.Hypot(dx, dy)
	if l < 0.5 {
		dx, dy, l = 1, 0, 1
	}
	return fmt.Sprintf("%.1f,%.1f,%.1f", v.X+dx/l*2.5, v.Y+dy/l*2.5, v.Z)
}
