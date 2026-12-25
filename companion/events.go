package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Event is a short-lived thing that happened: NPCs nearby get it as context until it expires.
type Event struct {
	ID         int64     `json:"id"`
	Time       time.Time `json:"time"`
	Kind       string    `json:"kind"`
	Text       string    `json:"text"`       // third person, for prompts: "Someone fired a gun nearby"
	Importance int       `json:"importance"` // 1 small .. 5 big
	X, Y, Z    float64   `json:"-"`
	Actors     []string  `json:"actors,omitempty"`
	Witnesses  []string  `json:"witnesses,omitempty"`
	Expires    time.Time `json:"expires"`
	Narrate    bool      `json:"narrate"` // gets a direct narration
	// v1.2 event bus (SkyrimNet event schema registry)
	Type       string         `json:"type"`
	Data       map[string]any `json:"data,omitempty"`
	Originator string         `json:"originator,omitempty"`
	Target     string         `json:"target,omitempty"`
	ShortLived bool           `json:"short_lived"`
	Source     string         `json:"source,omitempty"` // builtin or the mod that sent it
}

// public is the event as templates and the API see it.
func (e Event) public() map[string]any {
	m := map[string]any{"id": e.ID, "type": e.Type, "kind": e.Kind, "text": e.Text, "importance": e.Importance,
		"time": e.Time.Format(time.RFC3339), "ago": ago(e.Time), "originator": e.Originator, "target": e.Target,
		"originator_name": nameOrEmpty(e.Originator), "target_name": nameOrEmpty(e.Target), "data": e.Data,
		"expires": e.Expires.Format(time.RFC3339), "short_lived": e.ShortLived, "witnesses": len(e.Witnesses), "source": e.Source}
	return m
}

func nameOrEmpty(id string) string {
	if id == "" {
		return ""
	}
	return npcName(id)
}

var (
	evMu      sync.Mutex
	events    []Event
	evID      int64
	cooldowns = map[string]time.Time{}
	aimStart  = map[string]time.Time{}
	dmgSeen   = map[string]bool{}
)

func (s *Snapshot) witnessesOf(x, y, z, radius float64) []string {
	return s.witnessesOfKind("", x, y, z, radius)
}

// witnessesOfKind (2.2.4): the same, knowing what happened (loud things carry whatever the hearing check says).
func (s *Snapshot) witnessesOfKind(kindNow string, x, y, z, radius float64) []string {
	var w []string
	for _, p := range s.Peds {
		if p.Dead || !p.Human {
			continue
		}
		d := dist(p.X, p.Y, p.Z, x, y, z)
		// (2.1.51) someone in a different place than where it happened (inside a building while it's out on the
		// street, by the player's interior) only gets it from right by the wall
		if p.Int != nil && *p.Int >= 0 && *p.Int != s.Player.Interior && math.Hypot(s.Player.X-x, s.Player.Y-y) < 15 {
			if d > 8 {
				continue
			}
		}
		// (2.2.4) something the player did quietly, right where they are: someone who can't hear them (the game's
		// own hearing check) and can't see them doesn't know it happened, so they can't talk about it or pass it on
		if d > 8 && p.Hr != nil && !*p.Hr && (p.Los == nil || !*p.Los) && math.Hypot(s.Player.X-x, s.Player.Y-y) < 6 && !loudKind(kindNow) {
			continue
		}
		// (2.2.9) something the player did that's seen, not heard (paying at a counter, an ATM): only who has a
		// clear line of sight to them, or is right next to them
		if seenKind(kindNow) && !(d <= 3 || (d <= 25 && p.Los != nil && *p.Los)) {
			continue
		}
		if d <= radius {
			w = append(w, p.ID)
		}
	}
	return w
}

// addEvent records an event; key limits repeats (same key within cooldown is dropped).
func addEvent(s *Snapshot, kind, key string, cooldown time.Duration, importance int, text string, x, y, z float64, actors []string, narrate bool) {
	addEventData(s, kind, key, cooldown, importance, text, x, y, z, actors, narrate, nil)
}

func addEventData(s *Snapshot, kind, key string, cooldown time.Duration, importance int, text string, x, y, z float64, actors []string, narrate bool, extra map[string]any) {
	// stealth: what the hidden player does to someone who hasn't seen them reaches them without the name
	if len(actors) > 1 && actors[0] == "player" {
		text = hidePlayerName(text, actors[1])
	}
	evMu.Lock()
	if key != "" {
		if t, ok := cooldowns[key]; ok && time.Since(t) < cooldown {
			evMu.Unlock()
			return
		}
		cooldowns[key] = time.Now()
	}
	evID++
	ttl := time.Duration(C().EventTTLMinutes) * time.Minute
	if ttl <= 0 {
		ttl = 8 * time.Minute
	}
	radius := 25.0 + float64(importance)*12
	if kind == "gunfire" {
		radius = 150 // (2.0.53) gunshots carry: everyone around hears them, not only who sees the shooter
		if cur := currentWorld(); cur != nil && dist(x, y, z, cur.Player.X, cur.Player.Y, cur.Player.Z) < 80 {
			noteGunfireNear() // (2.1.40) a fight around: talk stays on it
		}
	}
	e := Event{ID: evID, Time: time.Now(), Kind: kind, Text: text, Importance: importance, X: x, Y: y, Z: z,
		Actors: actors, Expires: time.Now().Add(ttl * time.Duration(importance+1) / 3), Narrate: narrate,
		Type: kindToType(kind), ShortLived: true, Source: "builtin"}
	if len(actors) > 0 {
		e.Originator = actors[0]
	}
	if len(actors) > 1 {
		e.Target = actors[1]
	}
	e.Data = map[string]any{"text": text, "importance": importance, "originator": e.Originator, "target": e.Target,
		"originator_name": nameOrEmpty(e.Originator), "target_name": nameOrEmpty(e.Target)}
	for k, v := range extra {
		e.Data[k] = v
	}
	if s != nil {
		e.Witnesses = s.witnessesOfKind(kind, x, y, z, radius)
		if sil, _ := extra["silenced"].(bool); sil { // (2.1.91) a silenced gun: companions, and anyone within 6 m
			keep := e.Witnesses[:0]
			for _, w := range e.Witnesses {
				if p, ok := s.ped(w); ok && (p.Follower || p.Guard || dist(p.X, p.Y, p.Z, x, y, z) <= 6) {
					keep = append(keep, w)
				}
			}
			e.Witnesses = keep
		}
	}
	events = append(events, e)
	if len(events) > 300 {
		events = events[len(events)-300:]
	}
	evMu.Unlock()
	for _, w := range e.Witnesses {
		if importance >= 3 {
			addMemory(w, "witnessed: "+text)
		}
	}
	publish("event", "", text, map[string]any{"kind": kind, "importance": importance, "witnesses": len(e.Witnesses)})
	go noteTogether(e) // (2.1.90)
	go wmNote(e)       // (2.2.28) working memory: who saw it, who was in it
	dispatchEvent(e)
	if narrate {
		go onBigEvent(e)
	}
}

// recentEvents: unexpired events, newest first, optionally only ones a ped witnessed.
func recentEvents(witness string, max int) []Event {
	evMu.Lock()
	defer evMu.Unlock()
	now := time.Now()
	var out []Event
	// (2.1.51) where the witness is: a big event (a crash) isn't heard deep inside a building, or far away; only
	// gunfire and explosions carry through walls and over distance
	var wp Ped
	wpOK := false
	if witness != "" {
		if s := currentWorld(); s != nil {
			wp, wpOK = s.ped(witness)
		}
	}
	for i := len(events) - 1; i >= 0 && len(out) < max; i-- {
		e := events[i]
		if now.After(e.Expires) {
			continue
		}
		if witness != "" && witness != "player" && wantedEvent(e.Type) && !knowsWanted(witness) { // (2.1.58)
			continue
		}
		if witness != "" && e.Importance >= 4 && wpOK && (e.X != 0 || e.Y != 0) && !inList(e.Witnesses, witness) && !inList(e.Actors, witness) {
			loud := strings.Contains(e.Kind, "gun") || strings.Contains(e.Kind, "shot") || strings.Contains(e.Kind, "explo")
			d := math.Hypot(wp.X-e.X, wp.Y-e.Y)
			if (loud && d > 250) || (!loud && (d > 120 || intOf(wp) != 0)) {
				continue
			}
		}
		if witness != "" && e.Importance < 4 {
			seen := false
			for _, w := range e.Witnesses {
				if w == witness {
					seen = true
				}
			}
			for _, a := range e.Actors {
				if a == witness {
					seen = true
				}
			}
			if !seen {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func allEvents() []Event {
	evMu.Lock()
	defer evMu.Unlock()
	out := make([]Event, len(events))
	copy(out, events)
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

var (
	gunKnownMu sync.Mutex
	gunKnownAs string // (2.1.50) the gun everyone's seen the player with, this session
)

func playerGunKnown() bool       { gunKnownMu.Lock(); defer gunKnownMu.Unlock(); return gunKnownAs != "" }
func setPlayerGunKnown(w string) { gunKnownMu.Lock(); gunKnownAs = w; gunKnownMu.Unlock() }

var (
	kdSince = map[string]time.Time{} // (2.1.49) when they went down (ragdoll), for the knockdown event
	kdTold  = map[string]bool{}
)

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < 20*time.Second:
		return "just now"
	case d < 90*time.Second:
		return "a minute ago"
	default:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()+0.5))
	}
}

func pedLabel(p Ped) string {
	n := getNPC(p.ID)
	g := "a man"
	if !p.Male {
		g = "a woman"
	}
	if n != nil && len(n.History) > 0 {
		return n.Name
	}
	return g
}

var (
	locMu        sync.Mutex
	lastLocEvent time.Time
)

// detectEvents compares two snapshots (4 per second) and records what changed.
func detectEvents(prev, cur *Snapshot) {
	if len(kdSince) > 400 { // (2.1.49) people long gone
		kdSince, kdTold = map[string]time.Time{}, map[string]bool{}
	}
	if prev == nil || cur == nil {
		return
	}
	pl, pp := cur.Player, prev.Player
	old := map[string]Ped{}
	for _, p := range prev.Peds {
		old[p.ID] = p
	}
	detectActivities(prev, cur)
	observePlayer(prev, cur) // (2.2.29)
	actsTick(prev, cur)
	wpObserve(cur)
	detectCarStops(cur)                        // (2.0.90) gas, repairs, resprays
	noteLateVehMarks(prev, cur)                // vehmarks.go
	for _, l := range unnamedHits(prev, cur) { // carhits.go
		docWrite("mood", l)
	}
	trackCombat(cur, old) // (2.0.66) fight states: the trigger, the changes, the end
	noteStealth(cur)
	detectWorldEvents(prev, cur)
	detectSenseEvents(prev, cur)
	noteScenarios(cur)
	// World
	if cur.Weather.Prev != 0 {
		// (2.0.88) the real weather (rain actually starting or stopping), not the type names changing; a change
		// counts once it has held for 20 s
		now, _ := weatherNow(cur)
		if from, to, ok := weatherChangeSettled(now); ok {
			emitEvent("weather_change", map[string]any{"from": from, "to": to}, "", "", EmitOpts{Text: "The weather changed from " + strings.ToLower(from) + " to " + strings.ToLower(to), ShortLived: true, Importance: 1})
		}
	}
	if pl.Interior != pp.Interior || int(pl.X/150) != int(pp.X/150) || int(pl.Y/150) != int(pp.Y/150) {
		from, to := describeLocation(pp.X, pp.Y, pp.Interior), describeLocation(pl.X, pl.Y, pl.Interior)
		if from != to {
			locMu.Lock()
			fresh := time.Since(lastLocEvent) > 20*time.Second
			if fresh {
				lastLocEvent = time.Now()
			}
			locMu.Unlock()
			if fresh {
				emitEvent("location_change", map[string]any{"from_location": from, "to_location": to}, "player", "", EmitOpts{Text: playerName() + " arrived: " + to, ShortLived: true, Importance: 1})
			}
		}
	}
	// (2.0.19) more of what VIper's game events cover: drawing / putting away a weapon, switching character,
	// reaching the GPS destination (same approach as VIper: compare with the last snapshot)
	// (2.1.50) a gun the first time only: after that everyone with you knows you carry one, and drawing it again is
	// nothing new (it was a reaction every time). A glass, a bottle, a coffee in your hand isn't a weapon at all.
	if pl.Wpn != pp.Wpn && !pl.Veh {
		w, was := weaponText(pl.Wpn), weaponText(pp.Wpn)
		gun := isGunHash(uint32(pl.Wpn))
		switch {
		case pl.Wpn != 0 && w != "" && pp.Wpn == 0 && (!gun || !playerGunKnown()):
			if gun {
				setPlayerGunKnown(w)
			}
			addEvent(cur, "weapon_out", "wpn-out", 20*time.Second, 3, "The player pulled out a "+w, pl.X, pl.Y, pl.Z, []string{"player"}, false)
		case pl.Wpn == 0 && was != "" && !isGunHash(uint32(pp.Wpn)):
			addEvent(cur, "weapon_away", "wpn-away", 15*time.Second, 1, "The player put the "+was+" away", pl.X, pl.Y, pl.Z, []string{"player"}, false)
		}
	}
	if pl.PC != pp.PC && pl.PC != 0 && pp.PC != 0 {
		emitEvent("player_switched", map[string]any{"to": playerName()}, "player", "", EmitOpts{Text: "Now playing as " + playerName(), Importance: 2})
	}
	if d, ok := lastDest(); ok && d.Set && math.Hypot(pl.X-d.X, pl.Y-d.Y) < 40 && math.Hypot(pp.X-d.X, pp.Y-d.Y) >= 40 {
		addEventData(cur, "player_destination", "dest-reached", 30*time.Second, 2, playerName()+" reached the GPS destination: "+d.Name, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"destination": d.Name, "reached": true})
	}
	// Player
	if pl.Wanted != pp.Wanted {
		if pl.Wanted > pp.Wanted {
			addEventData(cur, "wanted", "wanted", 20*time.Second, 4, fmt.Sprintf("The police are after the player (%d star%s)", pl.Wanted, plural(pl.Wanted)), pl.X, pl.Y, pl.Z, []string{"player"}, true, map[string]any{"stars": pl.Wanted})
		}
		// (2.1) losing the stars: watchWanted (the wanted_lost event, a companion's reaction)
	}
	watchWanted(prev, cur)
	watchArea(cur)   // (2.1.2) county / town / district crossings
	noteHeldGun(cur) // which gun the player means when it is put away
	rearmGiven(cur)  // (2.1.3) given guns back to people who reappear
	groanTick(cur)   // (2.1.9) the unconscious groan (local lines, no AI)
	// (2.1.50) the player opened the trunk of the car they were in: going in for something
	if pl.Trunk && !pp.Trunk && !pl.Veh {
		addEvent(cur, "player_trunk", "trunk", 30*time.Second, 2, playerName()+" opened the trunk of the car to get something out (or put something in)", pl.X, pl.Y, pl.Z, []string{"player"}, false)
	}
	if pl.Shooting && !pp.Shooting {
		// (2.1.50) only a gun fires shots: throwing something (a bottle, a glass, a thrown weapon) isn't shooting
		if isGunHash(uint32(pl.Wpn)) || isGunHash(uint32(pp.Wpn)) {
			if pl.Sil { // (2.1.91) silenced: only your companions (and anyone right next to you) know
				addEventData(cur, "gunfire_silenced", gunfireKey(pl.X, pl.Y)+"-sil", 45*time.Second, 3, "Muffled shots: the player fired a silenced gun", pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"silenced": true})
			} else {
				addEvent(cur, "gunfire", gunfireKey(pl.X, pl.Y), 45*time.Second, 4, "Gunshots: the player fired a gun", pl.X, pl.Y, pl.Z, []string{"player"}, true)
			}
		} else {
			what := firstNonEmpty(foodName(uint32(pp.Wpn)), foodName(uint32(pl.Wpn)), weaponName(uint32(pp.Wpn)), weaponName(uint32(pl.Wpn)), "something")
			addEvent(cur, "player_threw", "threw", 20*time.Second, 1, "The player threw "+what+" (a throw, not a gunshot)", pl.X, pl.Y, pl.Z, []string{"player"}, false)
		}
	}
	if pl.Veh != pp.Veh {
		// (1.27) player_entered_vehicle / player_left_vehicle, with the seat, for triggers
		// (2.0.10) which car, what it is, and whether it looks like theirs
		if pl.Veh {
			seat := seatOf(pl.Drv)
			car := carDesc(pl.Vmk)
			extra := ""
			if pl.Drv {
				if from := csEnteredDriver("player", pl.Vmk, pl.X, pl.Y); from != "" {
					extra = ", right after " + whoName(from) + " got out of it: it doesn't look like theirs"
				}
			}
			addEventData(cur, "player_entered_vehicle", "veh-in", 10*time.Second, 1, playerName()+" got into "+car+" as the "+seat+extra, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"seat": seat, "vehicle": car, "taken": extra != ""})
		} else if pl.Jkd || pp.Jkd {
			// (2.0.6) pulled out, not getting out
			csNoteExit("player", pp.Vmk, pl.X, pl.Y, true)
			addEventData(cur, "player_pulled_out", "veh-jack", 15*time.Second, 4, "Someone pulled "+playerName()+" out of "+carDesc(pp.Vmk), pl.X, pl.Y, pl.Z, []string{"player"}, true, map[string]any{"seat": seatOf(pp.Drv), "vehicle": carDesc(pp.Vmk)})
		} else {
			seat := seatOf(pp.Drv)
			car := carDesc(pp.Vmk)
			extra := ""
			owner := false
			if pp.Drv {
				csNoteExit("player", pp.Vmk, pl.X, pl.Y, false)
				owner = csLeftDriver("player")
				if pp.VStl != nil && *pp.VStl { // (2.0.56) the game's own stolen flag
					owner, extra = false, "; it's a stolen car"
				} else if owner {
					extra = "; nothing suggests it was stolen, so it looks like " + playerName() + "'s own car"
				}
			}
			addEventData(cur, "player_left_vehicle", "veh-out", 10*time.Second, 1, playerName()+" got out of "+car+" (they were the "+seat+")"+extra, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"seat": seat, "vehicle": car, "owner_assumed": owner})
		}
	}
	if pp.HP > 0 && pl.HP < pp.HP-15 && pl.HP > 0 {
		addEvent(cur, "hurt", "player-hurt", 15*time.Second, 3, "The player got hurt", pl.X, pl.Y, pl.Z, []string{"player"}, false)
	}
	if !C().WorldEvents && pl.Veh && pl.Drv && pp.Veh && pp.Speed > 15 && pl.Speed < pp.Speed*0.4 {
		addEvent(cur, "crash", "crash", 20*time.Second, 3, "The player crashed their vehicle", pl.X, pl.Y, pl.Z, []string{"player"}, true)
	}
	if cur.Explosion && !prev.Explosion {
		addEvent(cur, "explosion", "explosion", 15*time.Second, 5, "There was an explosion nearby", pl.X, pl.Y, pl.Z, nil, true)
	}
	// Player aiming a gun at someone for more than a second.
	if pl.Aim != "" && pl.Aim != noID && pl.Armed {
		if t, ok := aimStart[pl.Aim]; !ok {
			aimStart = map[string]time.Time{pl.Aim: time.Now()}
		} else if time.Since(t) > 1200*time.Millisecond {
			if p, ok := cur.ped(pl.Aim); ok && !p.Dead {
				addEvent(cur, "threat", "aim-"+p.ID, 60*time.Second, 4, "The player is pointing a gun at "+pedLabel(p), p.X, p.Y, p.Z, []string{"player", p.ID}, true)
				gunPointedAt(p, "player") // (2.0.6) they respond, right away
			}
		}
	} else {
		aimStart = map[string]time.Time{}
	}

	detectDriving(prev, cur)       // (2.0.9) drivers crashing over and over
	detectPlayerState(prev, cur)   // (2.0.6) carrying, busted, wasted, guns pointed between NPCs
	detectPlayerActions(prev, cur) // (2.2.9) buying, ATMs: small events those who see it know
	detectStandingClose(cur)       // (2.2.10) someone standing within 10 m of a person

	// Peds
	for _, p := range cur.Peds {
		o, seen := old[p.ID]
		if !seen || !p.Human {
			continue
		}
		who := pedLabel(p)
		if p.Dead && !o.Dead {
			txt := who + " was killed"
			if p.Dmg {
				txt = who + " was killed by the player"
			}
			addEvent(cur, "death", "death-"+p.ID, time.Hour, 5, txt, p.X, p.Y, p.Z, []string{p.ID}, true)
			if p.Dmg && (npcSnapshot(p.ID).Police || strings.EqualFold(groupName(uint32(p.Grp)), "COP")) {
				recordCopKill(p) // (2.1.28) for the Director's police hit
			}
			go onPedDied(p.ID, p.Dmg, p.X, p.Y, p.Z) // (2.0.5) a persistent NPC: dead for good
			companionsSeeDeath(p.ID)                 // (2.0.33) the player's companions always react
			continue
		}
		if p.Down && !o.Down && !o.Dead {
			// (2.0.18) knocked out, not dead (the game's own death state says downed)
			addEvent(cur, "downed", "downed-"+p.ID, 10*time.Minute, 4, who+" was knocked out cold (alive, down on the ground)", p.X, p.Y, p.Z, []string{p.ID}, true)
			noteOrdeal(p.ID, "got knocked out cold") // (2.1.91)
			if p.Dmg || dmgSeen[p.ID] {
				recordNemesis(p, "knocked them out cold", 25) // (2.1.28) they'll remember who did it
			}
		}
		if p.Dead {
			continue
		}
		if p.Dmg && !dmgSeen[p.ID] {
			dmgSeen[p.ID] = true
			// (2.1.32) damage from a car (a crash with them riding along, their car hit, run into) isn't the player
			// attacking them: unless there's shooting, it's told as what it was
			if (p.Veh || cur.Player.Veh || p.Hitv) && !shotAt(cur, p.ID) {
				txt := who + " was hit by " + playerName() + "'s car"
				switch {
				case p.Inpv:
					txt = who + " got knocked around riding in " + playerName() + "'s car (it crashed or hit something)"
				case p.Veh:
					txt = who + "'s car was hit by " + playerName() + "'s car"
				}
				addEvent(cur, "car_hit", "dmg-"+p.ID, 2*time.Minute, 3, txt, p.X, p.Y, p.Z, []string{"player", p.ID}, true)
			} else {
				addEvent(cur, "assault", "dmg-"+p.ID, 2*time.Minute, 4, "The player attacked "+who, p.X, p.Y, p.Z, []string{"player", p.ID}, true)
				recordNemesis(p, "attacked them", 10) // (2.1.28)
			}
		}
		if p.Shoot && !o.Shoot {
			// (2.0.53) one gunfire event per 150 m patch per 45 s, however many shoot (a shootout was one event per
			// shooter); heard up to 150 m away
			if p.Sil { // (2.1.91) silenced: only your companions (and anyone right next to the shooter) know
				addEventData(cur, "gunfire_silenced", gunfireKey(p.X, p.Y)+"-sil", 45*time.Second, 3, "Muffled shots: "+who+" fired a silenced gun", p.X, p.Y, p.Z, []string{p.ID}, false, map[string]any{"silenced": true})
			} else {
				addEvent(cur, "gunfire", gunfireKey(p.X, p.Y), 45*time.Second, 4, "Gunshots nearby: "+who+" fired a gun", p.X, p.Y, p.Z, []string{p.ID}, true)
			}
		}
		if p.Combat && p.Rel == 5 && !p.Follower && !p.Guard && s2d(cur, p) < 45 && time.Since(attackNoticeAt[p.ID]) > 2*time.Minute {
			attackNoticeAt[p.ID] = time.Now()
			uiBig("UNDER ATTACK", npcName(p.ID)+" is attacking you.")
		}
		if p.Combat && !o.Combat {
			addEvent(cur, "fight", "combat-"+p.ID, time.Minute, 3, who+" started a fight", p.X, p.Y, p.Z, []string{p.ID}, false)
		}
		if p.Flee && !o.Flee {
			addEvent(cur, "panic", "flee-"+p.ID, time.Minute, 2, who+" ran off in a panic", p.X, p.Y, p.Z, []string{p.ID}, false)
		}
		// (2.1.49) knocked down = on the ground for 1.5 s+ (still ragdolled), not a stumble, a shove or a jolt the
		// game ragdolls for a moment: "you're still on the ground" was said to people who'd only stumbled
		if !p.Ragdoll || p.Veh || p.Wrp {
			delete(kdSince, p.ID)
		} else if _, ok := kdSince[p.ID]; !ok {
			kdSince[p.ID] = time.Now()
		} else if !kdTold[p.ID] && time.Since(kdSince[p.ID]) >= 1500*time.Millisecond && o.Ragdoll {
			kdTold[p.ID] = true
			addEvent(cur, "knockdown", "rag-"+p.ID, 30*time.Second, 2, who+" got knocked to the ground", p.X, p.Y, p.Z, []string{p.ID}, false)
			if o, ok := lastOrdeal(p.ID); !ok || time.Since(o.at) > 10*time.Second { // (2.1.91) not over a car hit a moment ago
				noteOrdeal(p.ID, "got knocked to the ground")
			}
		}
		if !p.Ragdoll {
			delete(kdTold, p.ID)
		}
	}
	// A robbery/mugging look: an armed ped (not police-looking, not the player) near someone panicking.
	for _, a := range cur.Peds {
		if cur.Player.Wanted > 0 || cur.Player.Shooting || cur.Player.Combat {
			break // the player's own trouble, not a street robbery
		}
		if !a.Armed || a.Dead || !a.Human {
			continue
		}
		if n := getNPC(a.ID); n != nil && n.Following {
			continue // the player's own companion
		}
		for _, v := range cur.Peds {
			if v.ID == a.ID || v.Dead || !(v.Flee || v.Ragdoll) {
				continue
			}
			if dist(a.X, a.Y, a.Z, v.X, v.Y, v.Z) < 10 {
				addEvent(cur, "robbery", "rob-"+a.ID, 3*time.Minute, 5,
					fmt.Sprintf("%s is threatening %s with a weapon (it looks like a robbery)", pedLabel(a), pedLabel(v)),
					a.X, a.Y, a.Z, []string{a.ID, v.ID}, true)
			}
		}
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ---------------------------------------------------------------- game scripts (random events)
// ViceNet.asi lists the running script threads every second. A script that starts is logged; the ones
// you label on the dashboard (e.g. "street robbery") become narrated events when they start.

type ScriptSeen struct {
	Hash     string    `json:"hash"`
	Label    string    `json:"label"`
	Running  bool      `json:"running"`
	Starts   int       `json:"starts"`
	LastSeen time.Time `json:"last_start"`
	Where    string    `json:"where"`
}

var (
	scMu        sync.Mutex
	scriptsSeen = map[string]*ScriptSeen{}
	scriptsInit bool
)

func observeScripts(hashes []int64) {
	now := map[string]bool{}
	for _, h := range hashes {
		now[fmt.Sprintf("%08X", uint32(h))] = true
	}
	s := currentWorld()
	scMu.Lock()
	first := !scriptsInit
	scriptsInit = true
	var started []*ScriptSeen
	for h := range now {
		r := scriptsSeen[h]
		if r == nil {
			r = &ScriptSeen{Hash: h}
			scriptsSeen[h] = r
		}
		if !r.Running {
			r.Running = true
			if !first {
				r.Starts++
				r.LastSeen = time.Now()
				if s != nil {
					r.Where = describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
				}
				started = append(started, r)
			}
		}
	}
	for h, r := range scriptsSeen {
		if !now[h] {
			r.Running = false
		}
	}
	scMu.Unlock()
	for _, r := range started {
		cfgMu.RLock()
		label := cfg.ScriptLabels[r.Hash]
		cfgMu.RUnlock()
		if label != "" && scriptActivity(label) {
			continue
		}
		if label != "" {
			pl := Player{}
			if s != nil {
				pl = s.Player
			}
			addEvent(s, "random-event", "script-"+r.Hash, 2*time.Minute, 5, "A random event is happening nearby: "+label, pl.X, pl.Y, pl.Z, nil, true)
		} else {
			publish("script", "", "Game script started: 0x"+r.Hash+" (label it on the Game Scripts page if it's a random event)", nil)
		}
	}
}

func scriptList() []ScriptSeen {
	scMu.Lock()
	defer scMu.Unlock()
	out := []ScriptSeen{}
	for _, r := range scriptsSeen {
		c := *r
		cfgMu.RLock()
		c.Label = cfg.ScriptLabels[r.Hash]
		cfgMu.RUnlock()
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].Hash < out[j].Hash
		}
		return out[i].LastSeen.After(out[j].LastSeen)
	})
	return out
}

// onBigEvent: direct narration (and a witness reacting), rate-limited.
var narrMu sync.Mutex
var lastNarration time.Time

func onBigEvent(e Event) {
	c := C()
	facts, tell := "", c.Narration
	if tell { // a car's touch isn't told, and doesn't use up the narrator's turn
		if facts, tell = impactNote(e); !tell && !c.WitnessReactions {
			return
		}
	}
	narrMu.Lock()
	if time.Since(lastNarration) < 25*time.Second {
		narrMu.Unlock()
		return
	}
	lastNarration = time.Now()
	narrMu.Unlock()
	if tell {
		narrate(e, facts)
	}
	if c.WitnessReactions {
		requestSpeak(P3Reaction, "", e.Text, 0, func(t *SpeechTurn) { witnessReact(e) })
	}
}

func eventLines(evs []Event) string {
	if len(evs) == 0 {
		return "nothing notable"
	}
	var b strings.Builder
	for _, e := range evs {
		fmt.Fprintf(&b, "- %s (%s)\n", e.Text, ago(e.Time))
	}
	return strings.TrimSpace(b.String())
}

var _ = math.Abs

var attackNoticeAt = map[string]time.Time{}

func s2d(s *Snapshot, p Ped) float64 { return s.distToPlayer(p) }

// gunfireKey (2.0.53): the 150 m patch of the map a shot was fired in (the cooldown key for gunfire events).
func gunfireKey(x, y float64) string {
	return fmt.Sprintf("gunfire-%d-%d", int(math.Floor(x/150)), int(math.Floor(y/150)))
}

func inList(l []string, x string) bool {
	for _, v := range l {
		if v == x {
			return true
		}
	}
	return false
}

// loudKind (2.2.4): events everyone around notices whether or not the game says they can hear the player.
func loudKind(kind string) bool {
	switch kind {
	case "gunfire", "explosion", "siren_passing", "crash", "car_crash", "vehicle_fire", "fire", "shout", "horn", "scream":
		return true
	}
	return strings.Contains(kind, "shot") || strings.Contains(kind, "explo") || strings.Contains(kind, "crash")
}
