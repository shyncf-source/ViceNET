package main

// (2.2.29) Situational awareness: activity recognition, activity sessions, companion involvement, organic
// relationship rewards and shared-experience memories.
//
// Facts come from the game (the snapshot every tick, the events ViceNet already gets); the rules that turn them
// into "what's going on" are deterministic and cheap (no model call): each piece of evidence adds to a session's
// confidence once (by event id or by rule name), contradicting evidence takes some away, and a session goes
// suspected (<0.4) → recognized (0.4) → active (0.7). Sessions survive short interruptions (a stop for gas on the
// way to dinner): interrupted, then resumed if the condition comes back within its grace time, else completed
// (when it ran long enough) or abandoned. Several run at once (time together around a dinner, say).
//
// What's recognised, and from what:
//   time_together     a companion with you (within 40 m) for 10 minutes, out of a fight
//   dining / drinks   you on foot at a food place (or a bar / club) with a companion close; a while there; health
//                     going up there (eating or drinking: an inference the game backs, not a confirmed meal)
//   shopping          you at a shop with a companion close; changing clothes there
//   transport         someone riding in your car while you drive
//   combat            you or a companion in a fight
//   suspected_robbery you at a business or bank with a gun out, aiming at someone there, people fleeing or putting
//                     their hands up, your wanted level going up there
//   business          you at a place you own with your staff, talking with them
// Each companion's part is worked out (participant, passenger, witness, unaware...), and their prompt gets the
// situation as THEY know it: only what they were there for. A completed session that meant something gives the
// relationship reward once (and never on top of a planned activity that already gave it), and a shared memory,
// one per kind per person per day (repeats are counted, not stored again).

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type actEvidence struct {
	Key    string    `json:"key"` // event id or rule name (counted once)
	Text   string    `json:"text"`
	Weight float64   `json:"weight"`
	At     time.Time `json:"at"`
	Source string    `json:"source"` // snapshot | event:<type> | offer
	Seen   []string  `json:"seen_by,omitempty"`
}

type ActivitySession struct {
	ID           string            `json:"id"`
	Type         string            `json:"type"`
	Status       string            `json:"status"` // suspected recognized active interrupted resumed completed abandoned
	Confidence   float64           `json:"confidence"`
	Place        string            `json:"place,omitempty"`
	PlaceClass   string            `json:"place_class,omitempty"`
	X            float64           `json:"x"`
	Y            float64           `json:"y"`
	Initiator    string            `json:"initiator"`
	Involvement  map[string]string `json:"involvement"` // entity -> role
	Names        map[string]string `json:"names"`
	Evidence     []actEvidence     `json:"evidence"`
	Contra       []actEvidence     `json:"contradicting,omitempty"`
	Started      time.Time         `json:"started"`
	Last         time.Time         `json:"last_update"`
	Interrupted  time.Time         `json:"interrupted_at,omitempty"`
	Ended        time.Time         `json:"ended,omitempty"`
	Parent       string            `json:"parent,omitempty"`
	OfferID      string            `json:"offer_id,omitempty"` // planned (an accepted invitation or favor)
	Significance float64           `json:"significance"`
	Rewarded     bool              `json:"rewarded"`
	Outcome      string            `json:"outcome,omitempty"`
	seenKeys     map[string]bool
	condSince    time.Time
	prevStatus   string
}

var (
	actsMu   sync.Mutex
	actsLive = map[string]*ActivitySession{} // by type|place
	actsDone []*ActivitySession
	actsSeq  int
	actsLog  []string
	obsLog   []string
)

func actsNote(s string) {
	actsLog = append(actsLog, time.Now().Format("15:04:05")+" "+s)
	if len(actsLog) > 120 {
		actsLog = actsLog[len(actsLog)-120:]
	}
}

// placeClass: what kind of place (x,y) is, from ViceNet's place list (and your businesses).
func placeClass(x, y float64) (class, name string) {
	if e, ok := ownBusinessAt(x, y, 45); ok {
		return "own_business", e
	}
	l := nearestPlaces(x, y, 1, func(p Place) bool { return p.Category != "home" })
	if len(l) == 0 || math.Hypot(l[0].X-x, l[0].Y-y) > 40 {
		return "", ""
	}
	return classifyPlace(l[0]), l[0].Name
}

// classifyPlace: the kind of place, from its name and category.
func classifyPlace(p Place) string {
	s := strings.ToLower(p.Name + " " + p.Category)
	has := func(w ...string) bool {
		for _, x := range w {
			if strings.Contains(s, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("hospital", "clinic", "medical"):
		return "hospital"
	case has("police", "sheriff"):
		return "police"
	case has("bank", "credit union", "atm"):
		return "bank"
	case has("nightclub", "night club", "strip club") || wordAltRe(`club`).MatchString(s):
		return "nightclub"
	case wordAltRe(`bar|pub|tavern|lounge|saloon|cantina`).MatchString(s):
		return "bar"
	case has("restaurant", "diner", "grill", "taco", "burger", "pizza", "cafe", "café", "coffee", "bakery", "pães", "cuisine", "kitchen", "food", "bbq", "sushi", "chicken", "wings"):
		return "restaurant"
	case has("clothing", "apparel", "boutique", "fashion", "outfitter", "shoes", "jeans"):
		return "clothing"
	case has("gas", "fuel", "petrol"):
		return "gas"
	case has("beach"):
		return "beach"
	case wordAltRe(`park`).MatchString(s):
		return "park"
	case strings.Contains(p.Category, "Shop") || has("store", "market", "shop", "loja", "mart", "liquor", "pharmacy", "zone"):
		return "store"
	case strings.Contains(p.Category, "Business") || strings.Contains(p.Category, "Service"):
		return "business"
	}
	return "place"
}

// ownBusinessAt: one of your places (an active employee works there) within r m.
func ownBusinessAt(x, y, r float64) (string, bool) {
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	for _, e := range staff.Employees {
		if e.Status == "active" && e.WorkName != "" && math.Hypot(e.WorkX-x, e.WorkY-y) <= r {
			return e.WorkName, true
		}
	}
	return "", false
}

func actKey(typ, place string) string { return typ + "|" + place }

// actGet: the live session of this type at this place, made when missing.
func actGetLocked(typ, place, class string, x, y float64) *ActivitySession {
	k := actKey(typ, place)
	if a := actsLive[k]; a != nil {
		return a
	}
	actsSeq++
	a := &ActivitySession{ID: fmt.Sprintf("act_%d_%d", time.Now().Unix()%100000, actsSeq), Type: typ, Status: "suspected", Place: place, PlaceClass: class,
		X: x, Y: y, Initiator: "player", Involvement: map[string]string{}, Names: map[string]string{}, Started: time.Now(), Last: time.Now(), seenKeys: map[string]bool{}}
	actsLive[k] = a
	return a
}

// actEvidenceLocked: evidence counted once per key.
func (a *ActivitySession) addEv(key, text, source string, w float64, seen []string) bool {
	if a.seenKeys[key] {
		return false
	}
	a.seenKeys[key] = true
	ev := actEvidence{Key: key, Text: text, Weight: w, At: time.Now(), Source: source, Seen: seen}
	if w < 0 {
		a.Contra = append(a.Contra, ev)
	} else {
		a.Evidence = append(a.Evidence, ev)
	}
	a.Confidence = clamp01(a.Confidence+w, 0, 1)
	a.Last = time.Now()
	return true
}

// actStatusLocked: status from confidence; announces changes.
func (a *ActivitySession) restatus() {
	old := a.Status
	switch {
	case a.Status == "interrupted" || a.Status == "completed" || a.Status == "abandoned":
		return
	case a.Confidence >= 0.7:
		a.Status = "active"
	case a.Confidence >= 0.4:
		a.Status = "recognized"
	default:
		a.Status = "suspected"
	}
	if old != a.Status {
		typ := map[string]string{"recognized": "activity_recognized", "active": "activity_updated"}[a.Status]
		if old == "suspected" && a.Status == "active" {
			typ = "activity_recognized"
		}
		if typ != "" {
			actsNote(fmt.Sprintf("%s %s at %s: %s (%.2f)", a.ID, a.Type, firstNonEmpty(a.Place, "-"), a.Status, a.Confidence))
			go actEmit(typ, *a)
		}
	}
}

func actEmit(typ string, a ActivitySession) {
	emitEvent(typ, map[string]any{"activity_id": a.ID, "activity": a.Type, "status": a.Status, "confidence": math.Round(a.Confidence*100) / 100, "place": a.Place},
		"player", "", EmitOpts{Text: actDescribe(&a, ""), ShortLived: true, Importance: 1})
}

// actDescribe: the situation in a sentence (for viewer: "" = neutral).
func actDescribe(a *ActivitySession, viewer string) string {
	who := playerName()
	var with []string
	for id, role := range a.Involvement {
		if id != viewer && role != "unaware" {
			with = append(with, firstNonEmpty(a.Names[id], "someone"))
		}
	}
	sort.Strings(with)
	ws := ""
	if len(with) > 0 {
		ws = " with " + strings.Join(with, ", ")
	}
	if viewer != "" && a.Involvement[viewer] != "" && a.Involvement[viewer] != "witness" && a.Involvement[viewer] != "unaware" {
		ws = strings.Replace(ws, " with ", " with you and ", 1)
		if ws == "" {
			ws = " with you"
		}
	}
	at := ""
	if a.Place != "" {
		at = " at " + a.Place
	}
	switch a.Type {
	case "time_together":
		return who + " is spending time" + ws
	case "dining":
		return who + " is out for food" + ws + at
	case "drinks":
		return who + " is out for drinks" + ws + at
	case "shopping":
		return who + " is shopping" + ws + at
	case "transport":
		return who + " is driving" + ws + " somewhere"
	case "combat":
		return who + " is in a fight" + at
	case "suspected_robbery":
		return "it looks like " + who + " may be robbing" + firstNonEmpty(at, " the place")
	case "business":
		return who + " is running their business" + at
	case "medical":
		return who + " brought someone hurt for medical help" + at
	}
	return who + ": " + strings.ReplaceAll(a.Type, "_", " ") + ws + at
}

// actEnd: the session is over: memories, rewards, event.
func actEndLocked(a *ActivitySession, status string) {
	if a.Status == "completed" || a.Status == "abandoned" {
		return
	}
	if a.Confidence < 0.4 && a.OfferID == "" { // never more than a guess (walking past a shop): dropped quietly
		for k, v := range actsLive {
			if v == a {
				delete(actsLive, k)
			}
		}
		return
	}
	a.Status, a.Ended = status, time.Now()
	for k, v := range actsLive {
		if v == a {
			delete(actsLive, k)
		}
	}
	actsDone = append(actsDone, a)
	if len(actsDone) > 80 {
		actsDone = actsDone[len(actsDone)-80:]
	}
	actsNote(fmt.Sprintf("%s %s %s (%.2f)", a.ID, a.Type, status, a.Confidence))
	typ := "activity_completed"
	if status == "abandoned" {
		typ = "activity_abandoned"
	}
	go actEmit(typ, *a)
	if status == "completed" && a.Confidence >= 0.6 {
		go actFinish(*a)
	}
}

// actRewardKind: the relationship reward a completed session earns its participants ("" none).
func actRewardKind(a ActivitySession) (string, string) {
	dur := a.Ended.Sub(a.Started)
	ate := false
	for _, e := range a.Evidence {
		if strings.HasPrefix(e.Key, "ate:") {
			ate = true
		}
	}
	switch a.Type {
	case "dining":
		if ate {
			return "meal_together", "went out to eat together at " + a.Place
		}
		if dur >= 6*time.Minute {
			return "time_together", "spent time together at " + a.Place
		}
	case "drinks":
		if dur >= 5*time.Minute {
			return "drinks_together", "went out for drinks together at " + a.Place
		}
	case "shopping":
		if dur >= 3*time.Minute {
			return "shopping_together", "went shopping together at " + a.Place
		}
	case "time_together":
		if dur >= 10*time.Minute {
			return "time_together", "spent time together"
		}
	case "medical":
		return "medical_help", "got them medical help at " + a.Place
	case "transport":
		if a.OfferID != "" {
			return "ride_given", "gave them the ride they asked for"
		}
	}
	return "", ""
}

// actFinish: rewards and memories for a completed session.
func actFinish(a ActivitySession) {
	kind, reason := actRewardKind(a)
	for id, role := range a.Involvement {
		if role == "unaware" || role == "witness" || role == "refused" || role == "staff" {
			continue
		}
		key := relKey(id)
		if key == "" || key == "player" {
			continue
		}
		if kind != "" && C().RelProgression && a.OfferID == "" && !plannedCovers(a, id) { // a planned one is rewarded by its offer
			applyRel(key, "activity:"+a.ID+":"+key, kind, "activity", reason, nil, RewardCtx{Initiated: a.Initiator == "player", Requested: a.OfferID != ""})
		}
		sharedMemory(key, a, role)
	}
	if a.Type == "suspected_robbery" {
		for id, role := range a.Involvement {
			if role == "witness" || role == "participant" {
				addMemory(id, "You were there when "+playerName()+" seemed to rob "+firstNonEmpty(a.Place, "a place")+" ("+evidenceSummary(a, id)+").")
			}
		}
	}
}

// plannedCovers: a planned activity (an accepted invitation or favor) at the same place with this person
// already gives the reward for this (no double reward).
func plannedCovers(a ActivitySession, id string) bool {
	if a.OfferID != "" {
		return false
	}
	actsMu.Lock()
	defer actsMu.Unlock()
	check := func(x *ActivitySession) bool {
		return x.OfferID != "" && x.Involvement[id] != "" && (x.Place == a.Place || x.Type == "time_together") && x.Started.Before(a.Ended.Add(time.Minute)) && (x.Ended.IsZero() || x.Ended.After(a.Started.Add(-10*time.Minute)))
	}
	for _, x := range actsLive {
		if check(x) {
			return true
		}
	}
	for _, x := range actsDone {
		if check(x) {
			return true
		}
	}
	return false
}

func evidenceSummary(a ActivitySession, viewer string) string {
	var l []string
	for _, e := range a.Evidence {
		if viewer == "" || len(e.Seen) == 0 || inList(e.Seen, viewer) {
			l = append(l, e.Text)
		}
	}
	if len(l) > 4 {
		l = l[len(l)-4:]
	}
	return strings.Join(l, "; ")
}

// ---------------------------------------------------------------- shared experiences

type sharedExp struct {
	NPC          string    `json:"npc"`
	Type         string    `json:"activity"`
	Place        string    `json:"place,omitempty"`
	Summary      string    `json:"summary"`
	Role         string    `json:"role"`
	Initiator    string    `json:"initiated_by"`
	Outcome      string    `json:"outcome"`
	Significance float64   `json:"emotional_significance"`
	Count        int       `json:"count"`
	ActivityID   string    `json:"source_activity_id"`
	First        time.Time `json:"first"`
	Last         time.Time `json:"last"`
}

var (
	sxMu   sync.Mutex
	sxList []sharedExp
)

// sharedMemory: one memory per kind per person per day; repeats are counted on it.
func sharedMemory(key string, a ActivitySession, role string) {
	sig := 0.4
	switch a.Type {
	case "dining", "drinks":
		sig = 0.6
	case "medical", "suspected_robbery":
		sig = 0.85
	case "transport":
		sig = 0.3
	}
	sum := actSummaryFor(a, entOf(key))
	sxMu.Lock()
	for i := range sxList {
		x := &sxList[i]
		if x.NPC == key && x.Type == a.Type && x.Place == a.Place && time.Since(x.Last) < 24*time.Hour {
			x.Count++
			x.Last = time.Now()
			sxDirty = true
			sxMu.Unlock()
			return // the same thing again today: counted, not stored again
		}
	}
	sxList = append(sxList, sharedExp{NPC: key, Type: a.Type, Place: a.Place, Summary: sum, Role: role, Initiator: a.Initiator, Outcome: "completed",
		Significance: sig, Count: 1, ActivityID: a.ID, First: time.Now(), Last: time.Now()})
	if len(sxList) > 400 {
		sxList = sxList[len(sxList)-400:]
	}
	sxDirty = true
	sxMu.Unlock()
	addMemory(entOf(key), sum)
	emitEvent("shared_experience_created", map[string]any{"activity": a.Type, "activity_id": a.ID, "place": a.Place}, entOf(key), "player",
		EmitOpts{Text: sum, ShortLived: true, Importance: 1})
}

func actSummaryFor(a ActivitySession, viewer string) string {
	p := playerName()
	at := ""
	if a.Place != "" {
		at = " at " + a.Place
	}
	how := ""
	if a.OfferID != "" {
		how = " (you suggested it and " + p + " went along)"
		if a.Initiator == "player" {
			how = " (" + p + " invited you)"
		}
	}
	switch a.Type {
	case "dining":
		for _, e := range a.Evidence {
			if strings.HasPrefix(e.Key, "ate:") {
				return "You went out to eat with " + p + at + how + "."
			}
		}
		return "You spent time with " + p + at + how + "."
	case "drinks":
		return "You went out for drinks with " + p + at + how + "."
	case "shopping":
		return "You went shopping with " + p + at + how + "."
	case "time_together":
		return fmt.Sprintf("You spent about %d minutes with %s%s.", int(a.Ended.Sub(a.Started).Minutes()), p, how)
	case "transport":
		return p + " drove you" + how + "."
	case "medical":
		return p + " got someone hurt to medical help" + at + "."
	}
	return actDescribe(&a, viewer) + "."
}

// ---------------------------------------------------------------- the tick

var actsPrevWanted int

// actsTick: every snapshot (cheap; only the player, companions and the place lookups, which are cached).
func actsTick(prev, cur *Snapshot) {
	if !C().SituationalAwareness || cur == nil {
		return
	}
	pl := cur.Player
	class, place := placeClassCached(pl.X, pl.Y)
	var comps []Ped
	for _, p := range cur.Peds {
		if (p.Follower || p.Guard) && !p.Dead {
			comps = append(comps, p)
		}
	}
	near := func(p Ped, r float64) bool { return math.Hypot(p.X-pl.X, p.Y-pl.Y) <= r }
	actsMu.Lock()
	defer actsMu.Unlock()
	now := time.Now()
	touched := map[*ActivitySession]bool{}
	role := func(a *ActivitySession, id, r string) {
		if a.Involvement[id] == "" {
			go emitEvent("activity_participant_added", map[string]any{"activity_id": a.ID, "activity": a.Type, "role": r}, id, "player", EmitOpts{Text: npcName(id) + " is part of " + strings.ReplaceAll(a.Type, "_", " "), ShortLived: true, Importance: 1})
		}
		if a.Involvement[id] != "participant" || r == "participant" { // a participant stays one
			a.Involvement[id] = r
		}
		a.Names[id] = npcName(id)
	}
	// time together (the main one): a companion with you, out of a fight
	for _, c := range comps {
		if near(c, 40) && !pl.Combat {
			a := actGetLocked("time_together", "", "", 0, 0)
			role(a, c.ID, "participant")
			if a.condSince.IsZero() {
				a.condSince = now
			}
			if now.Sub(a.condSince) >= 10*time.Minute {
				a.addEv("together10", "together for 10 minutes", "snapshot", 0.75, nil)
			}
			touched[a] = true
		}
	}
	// place activities, on foot at the place with a companion close
	placeType := map[string]string{"restaurant": "dining", "bar": "drinks", "nightclub": "drinks", "clothing": "shopping", "store": "shopping", "own_business": "business", "hospital": "medical"}[class]
	if placeType != "" && !pl.Veh && place != "" {
		var close []Ped
		for _, c := range comps {
			if near(c, 20) {
				close = append(close, c)
			}
		}
		if len(close) > 0 || placeType == "business" {
			a := actGetLocked(placeType, place, class, pl.X, pl.Y)
			ids := []string{}
			for _, c := range close {
				role(a, c.ID, "participant")
				ids = append(ids, c.ID)
			}
			if placeType == "business" { // your staff there know the owner is in, handling things
				for _, p := range cur.Peds {
					if !p.Dead && !p.Follower && !p.Guard && near(p, 35) && isCrewID(p.ID) {
						role(a, p.ID, "staff")
					}
				}
			}
			if a.condSince.IsZero() {
				a.condSince = now
			}
			if now.Sub(a.condSince) >= 45*time.Second { // passing by isn't going there
				a.addEv("at:"+place, "at "+place+" together", "snapshot", 0.45, ids)
			}
			if now.Sub(a.condSince) >= 90*time.Second {
				a.addEv("stayed:"+place, "stayed there a while", "snapshot", 0.2, ids)
			}
			if t := a.Parent; t == "" {
				if p := actsLive[actKey("time_together", "")]; p != nil {
					a.Parent = p.ID
				}
			}
			touched[a] = true
		}
	}
	// transport: people riding with you while you drive
	if pl.Veh && pl.Speed > 3 {
		for _, p := range cur.Peds {
			if p.Inpv && !p.Dead && p.Human {
				a := actGetLocked("transport", "", "", 0, 0)
				role(a, p.ID, "passenger")
				if a.condSince.IsZero() {
					a.condSince = now
				}
				if now.Sub(a.condSince) >= 45*time.Second {
					a.addEv("driving45", "riding along in "+playerName()+"'s car", "snapshot", 0.75, []string{p.ID})
				}
				touched[a] = true
			}
		}
	} else if a := actsLive[actKey("transport", "")]; a != nil && pl.Veh && pl.Speed <= 3 {
		touched[a] = true // stopped at a light: still the same drive
	}
	// combat
	compFight := false
	for _, c := range comps {
		if c.Combat {
			compFight = true
		}
	}
	if pl.Combat || compFight {
		a := actGetLocked("combat", place, class, pl.X, pl.Y)
		a.addEv("fight", "a fight broke out", "snapshot", 0.8, nil)
		for _, c := range comps {
			switch {
			case c.Combat:
				role(a, c.ID, "participant")
			case near(c, 60):
				role(a, c.ID, "witness")
			}
		}
		touched[a] = true
	}
	// suspected robbery: a gun out at a business or bank, aiming at people there, people fleeing, wanted rising
	if class == "bank" || class == "store" || class == "business" || class == "restaurant" || class == "bar" || class == "gas" || class == "clothing" {
		rob := actsLive[actKey("suspected_robbery", place)]
		gunOut := pl.Armed && pl.Wpn != 0 && !pl.Veh
		aimAt := pl.Aim != "" && pl.Aim != noID && !isCrewID(pl.Aim)
		if gunOut || aimAt || rob != nil {
			a := actGetLocked("suspected_robbery", place, class, pl.X, pl.Y)
			seen := witnessesNear(cur, pl.X, pl.Y, 30, comps)
			if gunOut {
				a.addEv("gun:"+place, playerName()+" has a gun out inside "+place, "snapshot", 0.2, seen)
			}
			if aimAt {
				a.addEv("aim:"+pl.Aim, playerName()+" pointed the gun at someone there", "snapshot", 0.25, seen)
			}
			if pl.Wanted > actsPrevWanted && pl.Wanted > 0 {
				a.addEv(fmt.Sprintf("wanted:%d", pl.Wanted), "the police were called on "+playerName(), "snapshot", 0.25, seen)
			}
			fled := 0
			for _, p := range cur.Peds {
				if p.Flee && !p.Follower && !p.Guard && math.Hypot(p.X-pl.X, p.Y-pl.Y) < 40 {
					fled++
				}
			}
			if fled >= 2 {
				a.addEv("flee:"+place, "people there ran in fear", "snapshot", 0.2, seen)
			}
			if !gunOut && !aimAt && pl.Wanted == 0 && now.Sub(a.Last) > 60*time.Second {
				a.addEv(fmt.Sprintf("calm:%d", now.Unix()/60), "the gun went away and nothing more happened", "snapshot", -0.15, seen)
			}
			for _, c := range comps {
				switch {
				case c.Combat || compChoseHostile(c.ID):
					role(a, c.ID, "participant")
				case near(c, 40):
					role(a, c.ID, "witness")
				default:
					role(a, c.ID, "unaware")
				}
			}
			if a.Confidence > 0 {
				touched[a] = true
			}
		}
	}
	actsPrevWanted = pl.Wanted
	// (2.2.35) the dead and the long gone are no longer part of anything (a dead companion stayed "out for food")
	for _, a := range actsLive {
		for id := range a.Involvement {
			if p, ok := cur.ped(id); (ok && p.Dead) || (!ok && now.Sub(a.Last) > time.Minute) {
				delete(a.Involvement, id)
			}
		}
	}
	// statuses, interruptions, endings
	for k, a := range actsLive {
		if a.OfferID != "" {
			continue // planned (an accepted invitation or favor): its offer runs it
		}
		if touched[a] {
			if a.Status == "interrupted" {
				// (2.2.35) back to where it was, quietly: setting it to "suspected" made every resume announce the
				// activity as newly recognised again (the same "out for food" event, over and over)
				a.Status = firstNonEmpty(a.prevStatus, "recognized")
				actsNote(a.ID + " " + a.Type + " resumed")
				go actEmit("activity_resumed", *a)
			}
			a.Interrupted = time.Time{}
			a.restatus()
			continue
		}
		_ = k
		grace := map[string]time.Duration{"time_together": 10 * time.Minute, "transport": 2 * time.Minute, "combat": 30 * time.Second, "suspected_robbery": 3 * time.Minute}[a.Type]
		if grace == 0 {
			grace = 5 * time.Minute
		}
		if a.Interrupted.IsZero() {
			a.Interrupted = now
			if a.Status != "suspected" {
				a.prevStatus = a.Status
				a.Status = "interrupted"
				actsNote(a.ID + " " + a.Type + " interrupted")
				go actEmit("activity_interrupted", *a)
			}
			continue
		}
		if now.Sub(a.Interrupted) >= grace {
			if a.Confidence >= 0.4 {
				a.Ended = a.Interrupted
				actEndLocked(a, "completed")
			} else {
				actEndLocked(a, "abandoned")
			}
		}
	}
}

// compChoseHostile: the companion pulled a gun or attacked someone lately (their own action).
func compChoseHostile(id string) bool {
	for _, x := range wmOf(id) {
		if x.How == "chose" && time.Since(x.At) < 3*time.Minute && (strings.Contains(x.Text, "attack") || strings.Contains(x.Text, "aim") || strings.Contains(x.Text, "gun")) {
			return true
		}
	}
	return false
}

// witnessesNear: the companions who could see it (within r m).
func witnessesNear(s *Snapshot, x, y, r float64, comps []Ped) []string {
	var out []string
	for _, c := range comps {
		if math.Hypot(c.X-x, c.Y-y) <= r {
			out = append(out, c.ID)
		}
	}
	return out
}

var (
	actPcMu    sync.Mutex
	actPcCache = map[[2]int][2]string{}
)

func placeClassCached(x, y float64) (string, string) {
	k := [2]int{int(math.Floor(x / 10)), int(math.Floor(y / 10))}
	actPcMu.Lock()
	if v, ok := actPcCache[k]; ok {
		actPcMu.Unlock()
		return v[0], v[1]
	}
	actPcMu.Unlock()
	c, n := placeClass(x, y)
	actPcMu.Lock()
	if len(actPcCache) > 20000 {
		actPcCache = map[[2]int][2]string{}
	}
	actPcCache[k] = [2]string{c, n}
	actPcMu.Unlock()
	return c, n
}

// actsOnEvent: game events that are evidence (called from the working-memory hook).
func actsOnEvent(e Event) {
	if !C().SituationalAwareness || strings.HasPrefix(e.Type, "activity_") || e.Type == "relationship_changed" || e.Type == "shared_experience_created" {
		return
	}
	txt := strings.ToLower(e.Text)
	actsMu.Lock()
	defer actsMu.Unlock()
	for _, a := range actsLive {
		switch {
		case (a.Type == "dining" || a.Type == "drinks") && e.Type == "player_activity" && strings.Contains(txt, "ate or drank"):
			a.addEv(fmt.Sprintf("ate:%d", e.ID), playerName()+"'s health went up there (eating or drinking)", "event:player_activity", 0.3, e.Witnesses)
		case a.Type == "shopping" && e.Type == "player_activity" && (strings.Contains(txt, "changed clothes") || strings.Contains(txt, "is wearing")):
			a.addEv(fmt.Sprintf("clothes:%d", e.ID), playerName()+" changed clothes there", "event:player_activity", 0.3, e.Witnesses)
		case a.Type == "suspected_robbery" && (strings.Contains(txt, "hands up") || strings.Contains(txt, "cower") || strings.Contains(txt, "ran away")):
			a.addEv(fmt.Sprintf("fear:%d", e.ID), "someone there "+truncate(e.Text, 80), "event:"+e.Type, 0.15, e.Witnesses)
		case a.Type == "suspected_robbery" && e.Type == "wanted_level_changed":
			a.addEv(fmt.Sprintf("wanted:%d", e.ID), "the police were called", "event:wanted_level_changed", 0.2, e.Witnesses)
		case (a.Type == "dining" || a.Type == "drinks" || a.Type == "time_together") && (e.Type == "item_handed" || e.Type == "item_given") && e.Originator == "player":
			a.addEv(fmt.Sprintf("gift:%d", e.ID), truncate(e.Text, 80), "event:"+e.Type, 0.1, e.Witnesses)
		}
		a.restatus()
	}
}

// situationNote: the situations this person is part of or saw, as they know them, for their prompt.
func situationNote(id string) []string {
	if !C().SituationalAwareness {
		return nil
	}
	actsMu.Lock()
	defer actsMu.Unlock()
	var out []string
	for _, a := range actsLive {
		r := a.Involvement[id]
		if r == "" || r == "unaware" || a.Confidence < 0.4 {
			continue
		}
		conf := "it looks like"
		if a.Confidence >= 0.9 {
			conf = "clearly"
		} else if a.Confidence >= 0.7 {
			conf = "very likely"
		}
		line := "CURRENT SITUATION (" + conf + "): " + actDescribe(a, id) + ". "
		switch r {
		case "participant":
			line += "You're part of it."
		case "passenger":
			line += "You're riding along."
		case "staff":
			line += "You work here: your boss is in, so you're on your best behaviour and ready if they need you."
		case "witness":
			line += "You're only a witness: you didn't agree to it and aren't part of it unless you choose to be."
		}
		if ev := evidenceSummary(*a, id); ev != "" {
			line += " What you saw: " + ev + "."
		}
		if a.Type == "suspected_robbery" {
			line += " Nobody told you this was the plan. React as who you are: object, refuse, keep your head down, or go along: it's your call, and you don't know more than what you saw."
		}
		if a.OfferID != "" {
			line += " This was planned: " + offerLine(a.OfferID) + "."
		}
		out = append(out, line)
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// gmSituationText: the shared situation of two people for a GameMaster scene.
func gmSituationText(a, b string) string {
	la, lb := situationNote(a), situationNote(b)
	if len(la) == 0 && len(lb) == 0 {
		return ""
	}
	var l []string
	for _, x := range la {
		l = append(l, npcName(a)+": "+x)
	}
	for _, x := range lb {
		l = append(l, npcName(b)+": "+x)
	}
	return strings.Join(l, "\n")
}

// ---------------------------------------------------------------- the player observer

var (
	obsMu       sync.Mutex
	obsMoveKind string
	obsMoveAt   time.Time
	obsLastWpn  int64
)

func obsNote(s string) {
	obsLog = append(obsLog, time.Now().Format("15:04:05")+" "+s)
	if len(obsLog) > 150 {
		obsLog = obsLog[len(obsLog)-150:]
	}
}

// observePlayer: state changes of the player that aren't events yet (from the snapshot pair): how they move on
// foot, going into or out of a building, the gun in hand drawn, put away or changed.
func observePlayer(prev, cur *Snapshot) {
	if prev == nil || cur == nil || !C().SituationalAwareness {
		return
	}
	pl, pp := cur.Player, prev.Player
	obsMu.Lock()
	defer obsMu.Unlock()
	if !pl.Veh {
		k := "stopped"
		switch {
		case pl.Speed > 5.6:
			k = "sprinting"
		case pl.Speed > 3.0:
			k = "running"
		case pl.Speed > 0.8:
			k = "walking"
		}
		if k != obsMoveKind && time.Since(obsMoveAt) > 4*time.Second {
			if k == "sprinting" || k == "running" || (k == "stopped" && (obsMoveKind == "running" || obsMoveKind == "sprinting")) {
				obsNote("movement: " + k + " (GET_ENTITY_SPEED)")
				go emitEvent("player_movement", map[string]any{"movement": k}, "player", "", EmitOpts{Text: playerName() + " is " + k, ShortLived: true, Importance: 1})
			}
			obsMoveKind, obsMoveAt = k, time.Now()
		}
	}
	if pl.Interior != pp.Interior {
		if pp.Interior == 0 && pl.Interior != 0 {
			_, name := placeClassCached(pl.X, pl.Y)
			obsNote("building: entered " + firstNonEmpty(name, "a building") + " (GET_INTERIOR_FROM_ENTITY)")
			go emitEvent("player_building", map[string]any{"change": "entered", "place": name}, "player", "", EmitOpts{Text: playerName() + " went inside " + firstNonEmpty(name, "a building"), ShortLived: true, Importance: 1})
		} else if pp.Interior != 0 && pl.Interior == 0 {
			obsNote("building: went outside")
			go emitEvent("player_building", map[string]any{"change": "exited"}, "player", "", EmitOpts{Text: playerName() + " went outside", ShortLived: true, Importance: 1})
		}
	}
	if pl.Wpn != obsLastWpn && !pl.Veh {
		switch {
		case obsLastWpn == 0 && pl.Wpn != 0 && pl.Armed:
			obsNote("weapon: drew " + wpnLabel(pl.Wpn) + " (GET_CURRENT_PED_WEAPON)")
			go emitEvent("player_weapon", map[string]any{"change": "drew", "weapon": wpnLabel(pl.Wpn)}, "player", "", EmitOpts{Text: playerName() + " drew " + wpnLabel(pl.Wpn), ShortLived: true, Importance: 2})
		case obsLastWpn != 0 && pl.Wpn == 0:
			obsNote("weapon: put away")
			go emitEvent("player_weapon", map[string]any{"change": "holstered"}, "player", "", EmitOpts{Text: playerName() + " put the gun away", ShortLived: true, Importance: 1})
		case obsLastWpn != 0 && pl.Wpn != 0:
			obsNote("weapon: switched to " + wpnLabel(pl.Wpn))
			go emitEvent("player_weapon", map[string]any{"change": "changed", "weapon": wpnLabel(pl.Wpn)}, "player", "", EmitOpts{Text: playerName() + " switched to " + wpnLabel(pl.Wpn), ShortLived: true, Importance: 1})
		}
	}
	obsLastWpn = pl.Wpn
}

func webSituations(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/situation", func(w http.ResponseWriter, r *http.Request) {
		actsMu.Lock()
		live := []ActivitySession{}
		for _, a := range actsLive {
			live = append(live, *a)
		}
		done := []ActivitySession{}
		for i := len(actsDone) - 1; i >= 0 && len(done) < 30; i-- {
			done = append(done, *actsDone[i])
		}
		lg := append([]string(nil), actsLog...)
		actsMu.Unlock()
		obsMu.Lock()
		ob := append([]string(nil), obsLog...)
		obsMu.Unlock()
		sort.Slice(live, func(i, j int) bool { return live[i].Started.Before(live[j].Started) })
		writeJSON(w, map[string]any{"active": live, "recent": done, "log": lg, "observer": ob})
	})
	// one person's situational awareness: what they're part of and what they saw
	mux.HandleFunc("GET /api/v1/situation/npc", func(w http.ResponseWriter, r *http.Request) {
		id := resolveWho(r.URL.Query().Get("id"))
		if id == "" {
			fail(w, 400, "id is needed")
			return
		}
		actsMu.Lock()
		var mine []map[string]any
		for _, a := range actsLive {
			if role := a.Involvement[id]; role != "" {
				mine = append(mine, map[string]any{"id": a.ID, "type": a.Type, "role": role, "status": a.Status, "confidence": a.Confidence, "evidence_seen": evidenceSummary(*a, id)})
			}
		}
		actsMu.Unlock()
		sxMu.Lock()
		var exp []sharedExp
		for _, x := range sxList {
			if x.NPC == relKey(id) {
				exp = append(exp, x)
			}
		}
		sxMu.Unlock()
		writeJSON(w, map[string]any{"id": id, "name": npcName(id), "activities": mine, "prompt": situationNote(id), "known_events": wmOf(id), "shared_experiences": exp})
	})
	// an external mod reports an interaction it detected (it goes on the event bus as ext_interaction)
	mux.HandleFunc("POST /api/v1/situation/observe", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Type, Text, Actor, Target string
			Confidence                float64
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Type == "" || in.Text == "" {
			fail(w, 400, "type and text are needed")
			return
		}
		e := emitEvent("ext_interaction", map[string]any{"interaction": in.Type, "confidence": in.Confidence}, firstNonEmpty(in.Actor, "player"), in.Target,
			EmitOpts{Text: in.Text, ShortLived: true, Importance: 2, Source: "api"})
		writeJSON(w, map[string]any{"ok": true, "event_id": e.ID})
	})
}

func wpnLabel(h int64) string {
	if n := weaponName(uint32(h)); n != "" {
		return "a " + n
	}
	return "a weapon"
}

var wordReCache sync.Map

// wordAltRe: a whole-word regexp for alternatives (cached).
func wordAltRe(alts string) *regexp.Regexp {
	if v, ok := wordReCache.Load(alts); ok {
		return v.(*regexp.Regexp)
	}
	re := regexp.MustCompile(`\b(?:` + alts + `)\b`)
	wordReCache.Store(alts, re)
	return re
}

// ---------------------------------------------------------------- shared experiences, kept

var (
	sxPath  string
	sxDirty bool
)

func sxFile() string { return filepath.Join(chainDir(), "sharedexp.json") }

// sxLoadLoop: shared experiences are read for the save chain and written back every minute when changed.
func sxLoadLoop() {
	for {
		f := sxFile()
		sxMu.Lock()
		if f != sxPath {
			sxPath, sxList = f, nil
			if b, err := os.ReadFile(f); err == nil {
				_ = json.Unmarshal(b, &sxList)
			}
			sxDirty = false
		} else if sxDirty {
			if b, err := json.MarshalIndent(sxList, "", " "); err == nil {
				_ = os.WriteFile(f+".tmp", b, 0o644)
				_ = os.Rename(f+".tmp", f)
			}
			sxDirty = false
		}
		sxMu.Unlock()
		time.Sleep(time.Minute)
	}
}
