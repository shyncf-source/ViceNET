package main

// (2.2.29) Employee sandboxing: what your staff do at work when nothing else needs them.
//
// Priorities (highest first): danger and fights (the game's own combat, staffTick in the asi), your orders and
// being your companion, a customer at their counter, being part of a job, talking with you, their duties, then
// idle activity. Only the last two are run here, and only for staff on the clock, at their workplace, within
// 150 m of you (the ones you can see; the rest keep the game's own spots and walks from the asi). No model calls.
//
// Every 25-60 s an idle employee picks one activity by weight (Settings → Staff: occupation, environment spots,
// coworkers, standing and watching, walking around, phone), shaped by their role:
//   occupation   (2.2.35, interaction-based) a real spot at the workplace where that work was seen done (a
//                counter, the bar, a shelf, a wall), reserved and walked to; the game's own scenario point plays
//                the animation. A scenario that needs furniture is never played in place: with no learned spot,
//                the game's nearest point by their work spot is used (none there: they just stand). Only
//                free-standing ones (arms crossed, inspecting, sweeping, clipboard) play where they stand.
//   environment  a spot ViceNet has seen someone actually use at this workplace (the scenario registry below),
//                free and not reserved, walked to and used; none known: the game's own nearest spot
//   coworker     turning to a coworker on shift close by (the GameMaster gives them shop talk)
//   observe      standing and watching (arms crossed, inspecting)
//   walk         left to the asi's walk around the place
//   phone        on the phone (rare now)
// The same scenario isn't picked twice in a row. Someone standing in a lane of the road at work is walked back to
// their work spot. Registry spots come from watching: any ped seen using a scenario within the workplace area is
// noted (where, which scenario, who's on it); one is reserved before an employee is sent and released when they
// leave it or after 90 s; three failures and it's skipped.

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"
)

type scenPoint struct {
	ID        string    `json:"id"`
	Work      string    `json:"workplace"`
	X         float64   `json:"x"`
	Y         float64   `json:"y"`
	Z         float64   `json:"z"`
	Scen      uint32    `json:"scenario"`
	Occupant  string    `json:"occupant,omitempty"`
	OccAt     time.Time `json:"occupied_seen,omitempty"`
	Reserved  string    `json:"reserved_by,omitempty"`
	ResAt     time.Time `json:"reserved_at,omitempty"`
	LastOK    time.Time `json:"last_success,omitempty"`
	Fails     int       `json:"failures"`
	FirstSeen time.Time `json:"first_seen"`
	Archived  bool      `json:"archived,omitempty"` // (2.2.38) set aside on the dashboard: never used, never re-learned
}

type wpBoundary struct {
	Place  string  `json:"place"`
	Radius float64 `json:"radius"`
}

type staffAct struct {
	next     time.Time
	lastScen uint32
	lastCat  string
	resPoint string
	sentAt   time.Time
	laneAt   time.Time
}

var (
	wplMu     sync.Mutex
	wpPoints  = map[string]*scenPoint{}
	wpBounds  = map[string]wpBoundary{}
	wpState   = map[string]*staffAct{}
	wpLog     []string
	wpProfile = map[string][]string{} // custom occupation behaviours: role word -> scenario name words
)

func wpNote(s string) {
	wpLog = append(wpLog, time.Now().Format("15:04:05")+" "+s)
	if len(wpLog) > 120 {
		wpLog = wpLog[len(wpLog)-120:]
	}
}

// wpRadius: the workplace's activity radius (Settings / API; 15 m by default, as before).
func wpRadius(place string) float64 {
	wplMu.Lock()
	defer wplMu.Unlock()
	if b, ok := wpBounds[strings.ToLower(place)]; ok && b.Radius > 0 {
		return b.Radius
	}
	return 15
}

// occupationOf: the behaviour profile for a role.
func occupationOf(role string) string {
	r := strings.ToLower(role)
	switch {
	case strings.Contains(r, "guard") || strings.Contains(r, "security") || strings.Contains(r, "bouncer"):
		return "guard"
	case strings.Contains(r, "cashier") || strings.Contains(r, "clerk") || strings.Contains(r, "shopkeeper") || strings.Contains(r, "sales"):
		return "cashier"
	case strings.Contains(r, "bartender") || strings.Contains(r, "barman") || strings.Contains(r, "barmaid") || strings.Contains(r, "waiter") || strings.Contains(r, "waitress"):
		return "bartender"
	case strings.Contains(r, "manager") || strings.Contains(r, "boss") || strings.Contains(r, "supervisor"):
		return "manager"
	case strings.Contains(r, "mechanic") || strings.Contains(r, "garage"):
		return "mechanic"
	case strings.Contains(r, "janitor") || strings.Contains(r, "cleaner") || strings.Contains(r, "maid"):
		return "cleaner"
	}
	return "general"
}

// occupationScenarios: scenario name words per profile (matched against the game's scenario list).
var occupationScenarios = map[string][]string{
	"guard":     {"Arms Crossed (Female, Male) #1", "Arms Crossed (Female, Male) #2", "Stand Inspect (Female, Male)", "Wall Back (Female, Male)"},
	"cashier":   {"Stand Counter Shopkeeper", "Stand Shopkeeper", "Counter (Female, Male)", "Stand Clipboard Inventory", "Browse Medium Shelf"},
	"bartender": {"Stand Clean Bar", "Stand Clean Glass", "Stand Clean Counter (Male)", "Bar Front (Female, Male)", "Stand Clean Table (Male)"},
	"manager":   {"Stand Clipboard Inventory", "Stand Inspect (Female, Male)", "Lean Wall Back Clipboard", "Arms Crossed (Female, Male) #3"},
	"mechanic":  {"Stand Inspect Caronlift Undercarriage", "Stand Workbench Clean Carpart", "Stand Weld Counter", "Stand Inspect (Female, Male)"},
	"cleaner":   {"Stand Mop Floor Bucket Work (Male) #1", "Stand Sweep with Push Broom (Male) #1", "Stand Clean Window", "Stand Sweep with Dustpan"},
	"general":   {"Browse Medium Shelf", "Browse Low Shelf", "Stand Clipboard Inventory", "Stand Clean Counter Spray Bottle", "Stand Sweep with Dustpan"},
}

// scenFor: a scenario of the profile that fits their sex (the game's list says which), not the last one.
func scenFor(profile string, male bool, not uint32) (uint32, string) {
	words := occupationScenarios[profile]
	wplMu.Lock()
	for k, v := range wpProfile {
		if profile == k {
			words = v
		}
	}
	wplMu.Unlock()
	var pool []emoteRow
	for _, w := range words {
		for _, r := range emoteRows {
			if !strings.HasPrefix(r.Name, w) {
				continue
			}
			sexOK := strings.Contains(r.Name, "(Female, Male)") || (male && strings.Contains(r.Name, "(Male)")) || (!male && strings.Contains(r.Name, "(Female)")) || !strings.Contains(r.Name, "(")
			if sexOK && r.Hash != not {
				pool = append(pool, r)
			}
		}
	}
	if len(pool) == 0 {
		return 0, ""
	}
	r := pool[rand.Intn(len(pool))]
	return r.Hash, r.Name
}

func staffWeights(profile string) map[string]float64 {
	w := map[string]float64{"occupation": 40, "environment": 25, "coworker": 15, "observe": 10, "walk": 7, "phone": 3}
	for k, v := range C().StaffActivityWeights {
		w[k] = v
	}
	switch profile {
	case "guard":
		w["observe"] += 15
		w["phone"] = math.Min(w["phone"], 1)
	case "manager":
		w["walk"] += 8
		w["coworker"] += 5
	case "cashier", "bartender":
		w["walk"] = math.Max(0, w["walk"]-4)
	}
	return w
}

func pickWeighted(w map[string]float64, avoid string) string {
	tot := 0.0
	for k, v := range w {
		if k != avoid {
			tot += math.Max(0, v)
		}
	}
	if tot <= 0 {
		return "occupation"
	}
	r := rand.Float64() * tot
	for _, k := range []string{"occupation", "environment", "coworker", "observe", "walk", "phone"} {
		if k == avoid {
			continue
		}
		r -= math.Max(0, w[k])
		if r <= 0 {
			return k
		}
	}
	return "occupation"
}

// wpObserve: every snapshot: scenario use seen within your workplaces goes in the registry (cheap: a few
// workplaces, the peds the snapshot already has).
func wpObserve(s *Snapshot) {
	if s == nil || !C().StaffSandbox {
		return
	}
	loadStaff()
	staffMu.Lock()
	type wk struct {
		name    string
		x, y, r float64
	}
	var works []wk
	seenW := map[string]bool{}
	for _, e := range staff.Employees {
		if e.Status == "active" && e.WorkName != "" && !seenW[e.WorkName] {
			seenW[e.WorkName] = true
			works = append(works, wk{e.WorkName, e.WorkX, e.WorkY, 0})
		}
	}
	staffMu.Unlock()
	if len(works) == 0 {
		return
	}
	wplMu.Lock()
	defer wplMu.Unlock()
	for i := range works {
		r := 15.0
		if b, ok := wpBounds[strings.ToLower(works[i].name)]; ok && b.Radius > 0 {
			r = b.Radius
		}
		works[i].r = math.Max(r, 40) + 8
	}
	now := time.Now()
	for _, p := range s.Peds {
		if !p.Scen || p.Scnt == 0 || p.Dead || !p.Human {
			continue
		}
		for _, w := range works {
			if math.Hypot(p.X-w.x, p.Y-w.y) > w.r {
				continue
			}
			id := fmt.Sprintf("%s@%d,%d", w.name, int(math.Round(p.X)), int(math.Round(p.Y)))
			pt := wpPoints[id]
			if pt == nil {
				pt = &scenPoint{ID: id, Work: w.name, X: p.X, Y: p.Y, Z: p.Z, Scen: uint32(p.Scnt), FirstSeen: now}
				wpPoints[id] = pt
				wpNote(fmt.Sprintf("spot seen at %s: scenario %08X (%.0f,%.0f)", w.name, uint32(p.Scnt), p.X, p.Y))
			}
			pt.Occupant, pt.OccAt = p.ID, now
			if pt.Reserved == p.ID {
				pt.LastOK, pt.Fails = now, 0
			}
		}
	}
	for _, pt := range wpPoints { // reservations end: they left it, or 90 s passed
		if pt.Reserved != "" && now.Sub(pt.ResAt) > 90*time.Second {
			if pt.LastOK.Before(pt.ResAt) {
				pt.Fails++
			}
			pt.Reserved = ""
		}
		if pt.Occupant != "" && now.Sub(pt.OccAt) > 6*time.Second {
			pt.Occupant = ""
		}
	}
}

// (2.2.35) Interaction-based sandboxing. Furniture words in a scenario's name: those animations only make sense
// at the thing (a counter, a bar, a shelf, a wall, a seat, a desk, a workbench, a car lift, a window).
var wpFurnitureWords = []string{"counter", "bar ", "bar front", "clean bar", "shelf", "wall", "lean", "table", "desk",
	"workbench", "caronlift", "car on lift", "window", "seat", "sit", "chair", "bench", "stool", "computer", "atm",
	"shopkeeper", "railing", "weld"}

func wpNeedsFurniture(name string) bool {
	n := strings.ToLower(name) + " "
	for _, w := range wpFurnitureWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// Kind: what the spot is, from the scenario seen used there (the game's list names it).
func (pt scenPoint) Kind() string {
	n := strings.ToLower(emoteName(pt.Scen))
	for _, k := range []string{"counter", "bar", "shelf", "wall", "table", "desk", "workbench", "window", "seat", "bench", "chair", "stool", "computer"} {
		if strings.Contains(n, k) {
			return k
		}
	}
	if strings.Contains(n, "sit") {
		return "seat"
	}
	if n == "" {
		return "activity"
	}
	return "activity"
}

func emoteName(h uint32) string {
	for _, r := range emoteRows {
		if r.Hash == h {
			return r.Name
		}
	}
	return ""
}

// wpRolePoint: a free, unreserved spot at the workplace whose seen scenario fits the role profile (its name
// starts with one of the profile's scenario words, or shares its furniture), reserved for id. Nearest first.
func wpRolePoint(work, id, profile string, x, y float64) *scenPoint {
	words := occupationScenarios[profile]
	wplMu.Lock()
	defer wplMu.Unlock()
	if v, ok := wpProfile[profile]; ok {
		words = v
	}
	var best *scenPoint
	bd := 1e9
	for _, pt := range wpPoints {
		if pt.Work != work || pt.Occupant != "" || pt.Reserved != "" || pt.Fails >= 3 || pt.Archived {
			continue
		}
		name := emoteName(pt.Scen)
		fit := false
		for _, w := range words {
			if name != "" && (strings.HasPrefix(name, w) || wpNeedsFurniture(w) && pt.Kind() != "activity" && strings.Contains(strings.ToLower(w), pt.Kind())) {
				fit = true
				break
			}
		}
		if !fit {
			continue
		}
		if d := math.Hypot(pt.X-x, pt.Y-y); d < bd {
			best, bd = pt, d
		}
	}
	if best != nil {
		best.Reserved, best.ResAt = id, time.Now()
		c := *best
		return &c
	}
	return nil
}

// wpFreePoint: a known, free, unreserved spot at the workplace near (x,y), reserved for id.
func wpFreePoint(work, id string, x, y float64) *scenPoint {
	wplMu.Lock()
	defer wplMu.Unlock()
	var best *scenPoint
	bd := 1e9
	for _, pt := range wpPoints {
		if pt.Work != work || pt.Occupant != "" || pt.Reserved != "" || pt.Fails >= 3 || pt.Archived {
			continue
		}
		d := math.Hypot(pt.X-x, pt.Y-y) + rand.Float64()*10
		if d < bd {
			best, bd = pt, d
		}
	}
	if best != nil {
		best.Reserved, best.ResAt = id, time.Now()
		c := *best
		return &c
	}
	return nil
}

// staffSandboxTick: idle activity for the staff you can see (every 5 s; each one picks every 25-60 s).
func staffSandboxTick() {
	c := C()
	if !c.StaffSandbox {
		return
	}
	s := currentWorld()
	if s == nil || s.Player.Combat {
		return
	}
	loadStaff()
	staffMu.Lock()
	emps := make([]Employee, 0, len(staff.Employees))
	for _, e := range staff.Employees {
		if e.Status == "active" && e.WorkName != "" {
			emps = append(emps, *e)
		}
	}
	staffMu.Unlock()
	for _, e := range emps {
		n := npcSnapshot(entOf(e.Key))
		if n.ID == "" || isCompanionNPC(n) {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok || p.Dead || p.Combat || p.Veh || s.distToPlayer(p) > 150 {
			continue
		}
		if !onShift(e, s) || math.Hypot(p.X-e.WorkX, p.Y-e.WorkY) > math.Max(wpRadius(e.WorkName), 40)+8 {
			continue
		}
		wplMu.Lock()
		st := wpState[e.Key]
		if st == nil {
			st = &staffAct{next: time.Now().Add(time.Duration(5+rand.Intn(20)) * time.Second)}
			wpState[e.Key] = st
		}
		wplMu.Unlock()
		// boundary: never standing in a lane of the road at work (checked every 30 s)
		if time.Since(st.laneAt) > 30*time.Second {
			st.laneAt = time.Now()
			if vsInLane(p.X, p.Y, p.Z) {
				sendCmd("ACT", "goto", n.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f", e.WorkX, e.WorkY, e.WorkZ))
				wpNote(n.Name + " was standing in the road: walked back to " + e.WorkName)
				st.next = time.Now().Add(20 * time.Second)
				continue
			}
		}
		if time.Now().Before(st.next) {
			continue
		}
		// higher priorities: a customer with them, you talking with them, a job, busy, mid-emote
		if customerAt(n.ID) != nil || inPlayerConvo(s, n.ID) || p.Scen && time.Since(st.sentAt) > 3*time.Minute || emotedRecently(n.ID) {
			st.next = time.Now().Add(20 * time.Second)
			continue
		}
		if !claim(n.ID) {
			st.next = time.Now().Add(15 * time.Second)
			continue
		}
		prof := occupationOf(e.Role)
		cat := pickWeighted(staffWeights(prof), map[bool]string{true: st.lastCat, false: ""}[st.lastCat == "coworker" || st.lastCat == "phone"])
		dur := 25 + rand.Intn(35)
		did := ""
		switch cat {
		case "occupation", "observe":
			pr := prof
			if cat == "observe" {
				pr = "guard"
			}
			// (2.2.35) interaction first: a real spot at this workplace where that kind of work has been seen
			// done (a counter, a bar, a shelf, a wall), reserved and walked to; the game's own scenario point
			// plays the animation there. A scenario that needs furniture is never played where they stand.
			if pt := wpRolePoint(e.WorkName, n.ID, pr, p.X, p.Y); pt != nil {
				sendCmd("ACT", "use_near", n.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f", pt.X, pt.Y, pt.Z))
				st.resPoint, did = pt.ID, fmt.Sprintf("walked to a %s spot (%s, scenario %08X)", pt.Kind(), pt.ID, pt.Scen)
				break
			}
			if h, name := scenFor(pr, n.Male, st.lastScen); h != 0 {
				if wpNeedsFurniture(name) {
					// the game's nearest real point around their work spot (the counter they work at): if it has
					// none within 6 m nothing plays and they keep standing (no counter-wiping in thin air)
					sendCmd("ACT", "use_near", n.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f", e.WorkX, e.WorkY, e.WorkZ))
					st.lastScen, did = h, "the game's nearest point by their work spot (wanted: "+name+", which needs furniture)"
				} else {
					sendCmd("ACT", "scenario", n.ID, noID, fmt.Sprintf("%d:%d", h, dur*1000))
					st.lastScen, did = h, name+" (free-standing, played where they stand)"
				}
			}
		case "environment":
			if pt := wpFreePoint(e.WorkName, n.ID, p.X, p.Y); pt != nil {
				sendCmd("ACT", "use_near", n.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f", pt.X, pt.Y, pt.Z))
				st.resPoint, did = pt.ID, "a spot seen used here ("+pt.ID+")"
			} else {
				did = "the game's own nearest spot (none learned here yet)"
				cat = "walk"
			}
		case "coworker":
			for _, o := range emps {
				if o.Key == e.Key || o.WorkName != e.WorkName {
					continue
				}
				on := npcSnapshot(entOf(o.Key))
				if op, ok := s.ped(on.ID); ok && math.Hypot(op.X-p.X, op.Y-p.Y) < 15 && !op.Combat {
					sendCmd("ACT", "face", n.ID, on.ID, "")
					sendCmd("ACT", "face", on.ID, n.ID, "")
					triggerGameMasterTopic("", n.ID, on.ID)
					did = "talking with " + on.Name
					break
				}
			}
		case "phone":
			// (2.2.35) the standing phone scenario: "counter texting" needs a counter to lean on
			sendCmd("ACT", "scenario", n.ID, noID, fmt.Sprintf("%d:%d", uint32(0xA98783F1), dur*1000)) // stand_cellphone
			did = "on the phone"
		}
		release(n.ID)
		st.lastCat, st.sentAt = cat, time.Now()
		st.next = time.Now().Add(time.Duration(dur+5+rand.Intn(20)) * time.Second)
		if did != "" {
			wpNote(fmt.Sprintf("%s (%s, %s): %s → %s", n.Name, e.Role, prof, cat, did))
		}
	}
}

// onShift: their hours cover the game time now.
func onShift(e Employee, s *Snapshot) bool {
	if e.AllDay {
		return true
	}
	h := float64(s.Clock.H) + float64(s.Clock.M)/60
	if e.Start <= e.End {
		return h >= e.Start && h < e.End
	}
	return h >= e.Start || h < e.End
}

func staffSandboxLoop() {
	for range time.Tick(5 * time.Second) {
		staffSandboxTick()
	}
}

// ---------------------------------------------------------------- business visits through their lifecycle

// bizLifecycle: where a business visit is (the spec's lifecycle), from what ViceNet tracks of it.
func bizLifecycle(ev *bizEvent) string {
	switch {
	case ev.Hostile:
		return "Failed"
	case ev.Result != nil && ev.Result.Load() != 0:
		return "Resolved"
	case ev.ToYou != nil && ev.ToYou.Load():
		if ev.Amount > 0 || ev.Deal != "" {
			return "Awaiting Decision"
		}
		return "In Conversation"
	case ev.Met:
		return "In Conversation (with your staff)"
	case ev.Stage == "waiting":
		return "Waiting"
	case ev.Stage == "arrived":
		return "Arrived"
	}
	return "Traveling"
}

func webWorkplace(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/workplace", func(w http.ResponseWriter, r *http.Request) {
		wplMu.Lock()
		pts := make([]scenPoint, 0, len(wpPoints))
		for _, p := range wpPoints {
			pts = append(pts, *p)
		}
		b := wpBounds
		lg := append([]string(nil), wpLog...)
		wplMu.Unlock()
		writeJSON(w, map[string]any{"scenario_points": pts, "boundaries": b, "log": lg, "profiles": occupationScenarios})
	})
	// (2.2.38) a spot: removed (it can be learned again when someone uses it), archived (never used or learned
	// again), restored (back in use, failures cleared)
	mux.HandleFunc("POST /api/v1/workplace/spot", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID string `json:"id"`
			Do string `json:"do"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ID == "" {
			fail(w, 400, "id and do (remove, archive, restore)")
			return
		}
		wplMu.Lock()
		defer wplMu.Unlock()
		pt := wpPoints[in.ID]
		if pt == nil {
			fail(w, 404, "no such spot")
			return
		}
		switch in.Do {
		case "remove":
			delete(wpPoints, in.ID)
		case "archive":
			pt.Archived, pt.Reserved = true, ""
		case "restore":
			pt.Archived, pt.Fails = false, 0
		default:
			fail(w, 400, "do is remove, archive or restore")
			return
		}
		wpLog = append(wpLog, time.Now().Format("15:04:05")+" spot "+in.ID+": "+in.Do)
		writeJSON(w, map[string]any{"ok": true})
	})
	// a workplace's activity radius
	mux.HandleFunc("POST /api/v1/workplace/boundary", func(w http.ResponseWriter, r *http.Request) {
		var in wpBoundary
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Place == "" || in.Radius < 5 || in.Radius > 120 {
			fail(w, 400, "place and a radius of 5-120 m are needed")
			return
		}
		wplMu.Lock()
		wpBounds[strings.ToLower(in.Place)] = in
		wplMu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
	})
	// a custom occupation behaviour: a profile name and the scenario names (prefixes from the game's list)
	mux.HandleFunc("POST /api/v1/workplace/occupation", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Profile   string   `json:"profile"`
			Scenarios []string `json:"scenarios"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Profile == "" || len(in.Scenarios) == 0 {
			fail(w, 400, "profile and scenarios are needed")
			return
		}
		wplMu.Lock()
		wpProfile[strings.ToLower(in.Profile)] = in.Scenarios
		wplMu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/v1/business/visits", func(w http.ResponseWriter, r *http.Request) {
		seen := map[*bizEvent]bool{}
		var out []map[string]any
		bizLive.Range(func(_, v any) bool {
			ev, ok := v.(*bizEvent)
			if !ok || ev == nil || seen[ev] {
				return true
			}
			seen[ev] = true
			out = append(out, map[string]any{"place": ev.Place, "kind": ev.Kind, "group": ev.Group, "purpose": ev.Purpose, "lifecycle": bizLifecycle(ev), "stage": ev.Stage, "people": len(ev.IDs), "since": ev.At})
			return true
		})
		writeJSON(w, map[string]any{"visits": out})
	})
}
