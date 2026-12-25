package main

import (
	"fmt"
	"math"
	rnd "math/rand"
	"regexp"
	"strings"
	"sync"
	"time"
)

// (2.1.95) In-game mood. The game has no "how does this ped feel" to read (it only lets scripts push a mood onto a
// face), so it's read from what the game says is happening to them, twice a second, for people within 30 m:
// a gun pointed at them, running for their life, knocked down, writhing, hit by a car, stunned, just hurt, in a
// fight, reacting to a threat, gunshots right by them, a friend going down, a car crash. A change is:
//   - their mood (what the dashboard shows, and what their prompts say),
//   - their tone of voice while it lasts,
//   - an event ("mood_change") the trigger "vicenet_mood_reacts" makes them say something on, once per change,
//     only when nobody else has them saying something already (one line per thing that happens).
// 20 seconds of nothing: they calm down, back to the mood they had.

type gameMoodState struct {
	mood, why string
	since     time.Time
	calmSince time.Time
	lastReact time.Time
	prevMood  string // their mood from before it started
	lastEmit  string
	// (sticky flags from the game: only the moment they turn on counts) and the health they had
	hitvAt, vcAt, hurtAt time.Time
	movedAt              time.Time // when the car they're in last drove: carhits.go
	prevHitv, prevVc     bool
	hitN                 int64 // the last hit of the player's car they know of, and how it's told: carhits.go
	vcWhy, hitvWhy       string
	vcPerson, vcSmall    bool
	prevWat              bool
	watAt                time.Time
	face                 string // (2.2.1) the facial mood on them now
	lastHP               int
	hurtByYou            bool
	fleeSeen, fleeing    bool      // (2.2.4) the game's flee flag, as last seen
	fleeAt               time.Time // when it last changed
	frightAt             time.Time // the last moment they were frightened, and of what: aftershock.go
	fright, frightWhy    string
	frightRide           bool
}

var lastPlayerShot, lastAnyShot time.Time // (2.1.96) when the player / anyone near last fired

var (
	gmoodMu  sync.Mutex
	gmoods   = map[string]*gameMoodState{}
	talkReq  sync.Map // ped id -> time something asked them to speak (any path)
	gmoodTon = map[string]string{
		"threatened": "terrified", "terrified": "terrified", "in pain": "pleading", "hurt": "pleading",
		"shocked": "surprised", "angry": "furious", "scared": "scared", "worried": "nervous",
		"shaken": "nervous", "alarmed": "nervous", "panicked": "terrified",
		"startled": "surprised", "suspicious": "suspicious", "nervous": "nervous",
	}
)

// noteTalkRequest: something is making this ped speak now (a reaction, a trigger, an answer).
func noteTalkRequest(id string) {
	if id != "" && id != "player" {
		talkReq.Store(id, time.Now())
	}
}

func talkRequestedWithin(id string, d time.Duration) bool {
	if v, ok := talkReq.Load(id); ok {
		return time.Since(v.(time.Time)) < d
	}
	return false
}

// readGameMood: their mood from what's happening to them right now ("" = nothing out of the ordinary).
func readGameMood(s *Snapshot, p Ped, st *gameMoodState, shots [][2]float64, downNear map[string]string) (string, string) {
	now := time.Now()
	hitv, vc, hurt := now.Sub(st.hitvAt) < 4*time.Second, now.Sub(st.vcAt) < carHitFresh, now.Sub(st.hurtAt) < 5*time.Second
	pn := playerName()
	aimed := s.Player.Aim == p.ID && s.Player.Armed
	switch {
	case p.Down || p.DS >= 4:
		return "in pain", "you're down on the ground, badly hurt"
	case p.Wr:
		return "in pain", "you're on the ground, hurt, trying to crawl"
	case aimed && !p.Combat:
		return "threatened", pn + " is pointing a gun at you"
	case p.Vf:
		return "panicked", "your car is on fire"
	case jackedNow(s, p.ID) != "":
		return "shocked", jackedNow(s, p.ID)
	case hitv && !p.Veh: // in a car it was the car that was hit
		return "shocked", firstNonEmpty(st.hitvWhy, "a car just hit you")
	case p.Vr:
		return "shocked", "your car just rolled over"
	case p.Flee:
		return "terrified", "you're running for your life"
	case p.Stun:
		return "in pain", "you've been stunned"
	case p.Ragdoll && !p.Veh:
		return "shocked", "you just got knocked off your feet"
	case hurt && st.hurtByYou:
		return "hurt", playerName() + " just hurt you"
	case hurt:
		return "hurt", "you just got hurt"
	case aimed:
		return "angry", pn + " is pointing a gun at you in a fight"
	case p.Combat && p.Tgt == "player":
		return "angry", "you're fighting " + pn
	case p.Combat || p.Mel:
		return "angry", "you're in a fight"
	}
	for _, sh := range shots {
		if math.Hypot(sh[0]-p.X, sh[1]-p.Y) < 30 {
			if p.Follower {
				return "alarmed", "shots are being fired right by you"
			}
			return "scared", "someone is shooting right by you"
		}
	}
	if who, ok := downNear[p.ID]; ok {
		return "worried", who
	}
	if p.Thr != nil && *p.Thr {
		return "alarmed", "something threatening is going on around you"
	}
	if vc && p.Veh {
		if st.vcPerson {
			return "shocked", st.vcWhy
		}
		if st.vcSmall {
			return "jolted", st.vcWhy
		}
		return "shaken", firstNonEmpty(st.vcWhy, "your car just hit something")
	}
	return readStateMood(s, p, st)
}

// readStateMood (2.2.1): the rest of what the game shows about them, after the sudden things above: fear without
// running, a ride with you going wrong, falling, ending up in the water, being spotted, guns, the cops after you,
// the horn, how they drive, what they're doing, how they feel about you.
func readStateMood(s *Snapshot, p Ped, st *gameMoodState) (string, string) {
	pn := playerName()
	now := time.Now()
	if p.Wat && !st.prevWat {
		st.watAt = now
	}
	st.prevWat = p.Wat
	switch {
	case p.Cow:
		return "terrified", "you're cowering, scared out of your mind"
	case p.Inpv && s.Player.Vroll && p.Drv: // their own doing
		return "terrified", "your car just rolled over"
	case p.Inpv && s.Player.Vroll:
		return "terrified", rideDriver(s) + " just rolled the car with you in it"
	case p.Inpv && !carHitsKnown(s) && s.Player.Vcol && s.Player.Speed > 8: // known: told above, with what it was
		return "shaken", pn + " just crashed the car with you in it"
	case p.Inpv && !p.Drv && s.Player.Speed > 38 && likesSpeed(npcSnapshot(p.ID), s.Player.Speed): // ridetraits.go
		return "excited", fmt.Sprintf("%s is driving really fast (%.0f mph) with you in the car", rideDriver(s), s.Player.Speed*2.237)
	case p.Inpv && !p.Drv && s.Player.Speed > 38: // not the one at the wheel: "reckless" below
		return "scared", fmt.Sprintf("%s is driving way too fast (%.0f mph) with you in the car", rideDriver(s), s.Player.Speed*2.237)
	case p.Mv == "underwater":
		return "panicked", "you're underwater"
	case p.Mv == "fall":
		return "startled", "you're falling"
	case p.Wat && now.Sub(st.watAt) < 6*time.Second:
		return "startled", "you suddenly ended up in the water"
	case p.Sees != nil && *p.Sees && s.Player.Stealth && !p.Follower:
		return "suspicious", pn + " is sneaking around and you've spotted him"
	case p.Aimg && !p.Combat:
		return "tense", "you've got your gun up, aiming"
	case (p.Follower || p.Guard) && s.Player.Wanted > 0:
		return "nervous", fmt.Sprintf("the cops are after %s (%d stars) and you're with him", pn, s.Player.Wanted)
	case p.Hn:
		return "impatient", "you're leaning on your horn"
	case p.Bo:
		return "excited", "you're doing a burnout"
	case p.Veh && p.Drv && p.Vs > 35:
		return "reckless", fmt.Sprintf("you're driving way too fast (%.0f mph)", p.Vs*2.237)
	case p.Mv == "sprint" && !p.Flee:
		return "hurried", "you're sprinting somewhere"
	case p.Ph:
		return "distracted", "you're busy on your phone"
	}
	if sc := strings.ToLower(scenarioName(p.Scnt)); sc != "" {
		switch {
		case strings.Contains(sc, "drink") || strings.Contains(sc, "beer") || strings.Contains(sc, "drunk"):
			return "tipsy", "you're drinking"
		case strings.Contains(sc, "smok") || strings.Contains(sc, "drug") || strings.Contains(sc, "joint"):
			return "relaxed", "you're having a smoke"
		case strings.Contains(sc, "party") || strings.Contains(sc, "danc"):
			return "excited", "you're partying"
		case strings.Contains(sc, "musc") || strings.Contains(sc, "yoga") || strings.Contains(sc, "jog") || strings.Contains(sc, "push") || strings.Contains(sc, "chin") || strings.Contains(sc, "exerc"):
			return "busy", "you're working out"
		case strings.Contains(sc, "beg"):
			return "desperate", "you're begging for change"
		}
	}
	if p.Armed && !p.Combat && !p.Follower && !p.Guard {
		return "tense", "you've got a weapon in your hand"
	}
	switch p.Rel {
	case 5:
		return "hostile", "you hate " + pn
	case 4:
		return "wary", "you don't like " + pn
	case 1, 2:
		if !p.Follower && !p.Guard {
			return "friendly", "you like " + pn
		}
	}
	return "", ""
}

// quietMoods (2.2.1): states that last (what they're doing, how they feel about you): they set the mood and
// their prompt, but the voice keeps its own tone and their own mood from talking isn't overridden.
var quietMoods = map[string]bool{"impatient": true, "excited": true, "reckless": true, "hurried": true, "distracted": true,
	"tipsy": true, "relaxed": true, "busy": true, "desperate": true, "tense": true, "hostile": true, "wary": true, "friendly": true,
	"jolted": true} // a small bump in the car: carhits.go

// gameFaceMood (2.2.1): the face for the mood (the game's facial moods, by name).
var gameFaceMood = map[string]string{"threatened": "mood_stressed_1", "terrified": "mood_stressed_1", "in pain": "mood_injured_1",
	"hurt": "mood_injured_1", "shocked": "mood_stressed_1", "panicked": "mood_stressed_1", "angry": "mood_angry_1",
	"scared": "mood_stressed_1", "worried": "mood_stressed_1", "shaken": "mood_stressed_1", "alarmed": "mood_stressed_1",
	"startled": "mood_stressed_1", "suspicious": "mood_frustrated_1", "nervous": "mood_stressed_1", "impatient": "mood_frustrated_1",
	"excited": "mood_excited_1", "reckless": "mood_excited_1", "tipsy": "mood_drunk_1", "relaxed": "mood_happy_1",
	"friendly": "mood_happy_1", "hostile": "mood_angry_1", "wary": "mood_frustrated_1", "tense": "mood_aiming_1",
	"desperate": "mood_sulk_1"}

// bonePart (2.2.4): where a hit landed. The game hands back the hash of the bone's NAME (joaat), not the GTA V
// skeleton ids 2.2.1 looked it up by: that's why a shot in the hand came out as "hip" and a kick to the right foot as
// "jaw". Checked against this session's logs: -2127307239 is skel_pelvis, 911114022 skel_r_thigh, 86943994
// skel_l_forearm, 862184825 skel_l_upperarm, -1351644736 skel_l_calf, -1274431331 skel_r_forearm, -99825948
// skel_spine4, 1594195302 skel_neck1. A bone that isn't named here is logged and the line says nothing about where.
var bonePartByHash = func() map[uint32]string {
	m := map[uint32]string{}
	add := func(part string, names ...string) {
		for _, n := range names {
			m[joaat(n)] = part
		}
	}
	add("head", "skel_head", "skel_head0", "skel_head1", "fb_brow", "facial_facialroot")
	add("face", "fb_jaw")
	add("neck", "skel_neck", "skel_neck0", "skel_neck1", "skel_neck2", "skel_neck_1", "skel_neck_2")
	add("stomach", "skel_spine0", "skel_spine1", "skel_spine2", "skel_spine_0", "skel_spine_1", "skel_spine_2")
	add("chest", "skel_spine3", "skel_spine4", "skel_spine5", "skel_spine6", "skel_spine_3", "skel_spine_4")
	add("hip", "skel_pelvis", "skel_pelvis1", "skel_root", "skel_spine_root")
	for _, sd := range []struct{ k, w string }{{"l", "left"}, {"r", "right"}} {
		add(sd.w+" shoulder", "skel_"+sd.k+"_clavicle")
		add(sd.w+" upper arm", "skel_"+sd.k+"_upperarm", "rb_"+sd.k+"_upperarm_roll", "rb_"+sd.k+"_armroll")
		add(sd.w+" forearm", "skel_"+sd.k+"_forearm", "rb_"+sd.k+"_forearm_roll", "rb_"+sd.k+"_forearmroll")
		add(sd.w+" hand", "skel_"+sd.k+"_hand", "ik_"+sd.k+"_hand", "rb_"+sd.k+"_hand_roll")
		for _, f := range []string{"00", "01", "02", "10", "11", "12", "20", "21", "22", "30", "31", "32", "40", "41", "42"} {
			add(sd.w+" hand", "skel_"+sd.k+"_finger"+f)
		}
		add(sd.w+" thigh", "skel_"+sd.k+"_thigh", "rb_"+sd.k+"_thigh_roll", "rb_"+sd.k+"_thighroll")
		add(sd.w+" knee", "mh_"+sd.k+"_knee", "skel_"+sd.k+"_knee")
		add(sd.w+" leg", "skel_"+sd.k+"_calf", "rb_"+sd.k+"_calf_roll", "rb_"+sd.k+"_calfroll")
		add(sd.w+" foot", "skel_"+sd.k+"_foot", "skel_"+sd.k+"_toe0", "skel_"+sd.k+"_toe1", "ik_"+sd.k+"_foot")
		add(sd.w+" buttock", "skel_"+sd.k+"_buttock", "rb_"+sd.k+"_buttock")
		add(sd.w+" breast", "skel_"+sd.k+"_breast", "rb_"+sd.k+"_breast")
	}
	return m
}()

func bonePart(bn int) string {
	if bn == 0 {
		return ""
	}
	return bonePartByHash[uint32(int32(bn))]
}

func gameMoodLoop() {
	for {
		time.Sleep(500 * time.Millisecond)
		func() {
			defer func() { recover() }() // never takes ViceNet down
			gameMoodTick()
		}()
	}
}

func gameMoodTick() {
	s := currentWorld()
	if s == nil || !C().GameMoods {
		return
	}
	// gunshots: the player's and anyone's within 60 m
	var shots [][2]float64
	if s.Player.Shooting {
		lastPlayerShot, lastAnyShot = time.Now(), time.Now()
	}
	if s.Player.Shooting && !s.Player.Sil {
		shots = append(shots, [2]float64{s.Player.X, s.Player.Y})
	}
	for _, p := range s.Peds {
		if p.Shoot && math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y) < 60 {
			lastAnyShot = time.Now()
		}
		if p.Shoot && !p.Sil && math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y) < 60 {
			shots = append(shots, [2]float64{p.X, p.Y})
		}
	}
	noteDowns(s) // (2.2.21) who saw each one go down
	// companions see one of their own (or you, badly hurt) go down
	downNear := map[string]string{}
	var followers []Ped
	for _, p := range s.Peds {
		if p.Follower && !p.Dead {
			followers = append(followers, p)
		}
	}
	for _, f := range followers {
		if s.Player.MaxHP > 0 && s.Player.HP > 0 && float64(s.Player.HP) < 0.25*float64(s.Player.MaxHP) {
			downNear[f.ID] = playerName() + " is badly hurt"
		}
		for _, o := range followers {
			if o.ID != f.ID && (o.Down || o.Wr || o.Dead) && math.Hypot(o.X-f.X, o.Y-f.Y) < 25 {
				// (2.2.21) "just went down" only for someone who was there when it happened (Yanelis, called over
				// later, said she saw Julie go down hard); anyone else finds them hurt
				if w, ago := downWitnessed(o.ID, f.ID); w && ago < 2*time.Minute {
					downNear[f.ID] = npcName(o.ID) + " just went down"
				} else if w {
					downNear[f.ID] = npcName(o.ID) + " is still down, badly hurt (you saw it happen a few minutes ago)"
				} else {
					downNear[f.ID] = npcName(o.ID) + " is down, badly hurt (you didn't see it happen; you found them like this)"
				}
			}
		}
	}
	now := time.Now()
	seen := map[string]bool{}
	for _, p := range s.Peds {
		if !p.Human || p.Dead || p.Conv || p.PC != 0 || math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y) > 30 {
			continue
		}
		seen[p.ID] = true
		gmoodMu.Lock()
		st := gmoods[p.ID]
		if st == nil {
			st = &gameMoodState{lastHP: p.HP, prevHitv: p.Hitv, prevVc: p.Vc, hitN: lastCarHit(s)}
			gmoods[p.ID] = st
		}
		if p.Hitv && !st.prevHitv {
			if st.hitvAt = now; !carHitRecent(s, p.ID) {
				st.hitvWhy = "" // some other car
			}
		}
		if p.Veh && p.Vs >= carDriving {
			st.movedAt = now
		}
		if p.Vc && !st.prevVc && !(p.Inpv && carHitsKnown(s)) && carHitFelt(p.Vs, st.movedAt, now) { // not a touch on a parked car
			st.vcAt, st.vcWhy, st.vcPerson, st.vcSmall = now, "", false, false
		}
		st.noteCarHits(s, p, now)
		freshHurt := false
		if p.HP > 0 && st.lastHP > 0 && p.HP < st.lastHP-5 && !p.Wrp {
			// (2.1.96) the first hit on someone who wasn't hurt already and isn't fighting you: a line right away
			wasHurt := st.mood == "hurt" || st.mood == "in pain" || now.Sub(st.hurtAt) < 20*time.Second
			freshHurt = !wasHurt && !(p.Combat && p.Tgt == "player")
			st.hurtAt, st.hurtByYou = now, p.Dmg
			if p.Bn != 0 { // (2.2.1) every bone logged: the list is checked against this build of the game
				docWrite("mood", fmt.Sprintf("%s: hit, bone %d (%s)", npcName(p.ID), p.Bn, firstNonEmpty(bonePart(p.Bn), "not a bone ViceNet knows: where isn't said")))
			}
		}
		// (2.2.4) the game's flee flag changed: an event of its own (fleeing true/false), for triggers and mods
		if !st.fleeSeen {
			st.fleeSeen, st.fleeing = true, p.Flee
		} else if p.Flee != st.fleeing && now.Sub(st.fleeAt) > 3*time.Second {
			st.fleeing, st.fleeAt = p.Flee, now
			fl, name := p.Flee, npcName(p.ID)
			go func(id string) {
				txt := name + " stopped running away and is catching their breath"
				if fl {
					txt = name + " is running away in fear"
				}
				emitEvent("npc_flee_changed", map[string]any{"fleeing": fl, "name": name}, id, id, EmitOpts{Text: txt, ShortLived: true, Importance: 2, TTL: 2 * time.Minute})
			}(p.ID)
		}
		st.prevHitv, st.prevVc, st.lastHP = p.Hitv, p.Vc, p.HP
		mood, why := readGameMood(s, p, st, shots, downNear)
		if st.noteFright(p, mood, why, now); brightMoods[mood] && !st.frightAt.IsZero() && now.Sub(st.frightAt) < shakenFor {
			mood, why = "", "" // not cheerful yet
		}
		changed := false
		if mood != "" {
			st.calmSince = time.Time{}
			if mood != st.mood {
				if st.mood == "" {
					st.prevMood = npcSnapshot(p.ID).Mood
				}
				st.mood, st.why, st.since, changed = mood, why, now, true
			} else {
				st.why = why
			}
		} else if st.mood != "" {
			if st.calmSince.IsZero() {
				st.calmSince = now
			} else if now.Sub(st.calmSince) > 20*time.Second {
				prev := st.prevMood
				hadFace := st.face != ""
				st.mood, st.why, st.lastEmit, st.face = "", "", "", ""
				gmoodMu.Unlock()
				if hadFace {
					sendCmd("FACEMOOD", p.ID, "0")
				}
				if k := npcKeyFor(p.ID); k != "" {
					withNPC(k, func(x *NPC) {
						x.GameMood, x.GameMoodWhy = "", ""
						if prev != "" {
							x.Mood = prev
						}
					})
				}
				continue
			}
		}
		react := changed && now.Sub(st.lastReact) > 25*time.Second && st.lastEmit != mood
		if freshHurt { // this one says it now, on the combat model; the slower mood reaction stands aside
			react = false
			st.lastReact, st.lastEmit = now, st.mood
		}
		if react {
			st.lastReact, st.lastEmit = now, mood
		}
		gmoodMu.Unlock()
		if freshHurt && rnd.Float64() < 0.85 {
			go hurtShout(s, p, st.hurtByYou, now.Sub(st.hitvAt) < 3*time.Second)
		}
		if changed && C().GameMoodFaces {
			face := gameFaceMood[mood]
			gmoodMu.Lock()
			old := st.face
			st.face = face
			gmoodMu.Unlock()
			if face != "" && face != old {
				sendCmd("FACEMOOD", p.ID, fmt.Sprintf("%08x", joaat(face)))
			} else if face == "" && old != "" {
				sendCmd("FACEMOOD", p.ID, "0")
			}
		}
		if changed {
			if k := npcKeyFor(p.ID); k != "" {
				withNPC(k, func(x *NPC) {
					x.GameMood, x.GameMoodWhy = mood, why
					if mood != "jolted" { // a small bump leaves them in the mood they were in
						x.Mood = mood
					}
				})
			}
			docWrite("mood", fmt.Sprintf("%s: %s (%s)", npcName(p.ID), mood, why))
		}
		if react {
			go moodReact(p.ID, mood, why)
		}
	}
	gmoodMu.Lock()
	for id, st := range gmoods { // people out of range or gone: forgotten after a minute
		if !seen[id] && now.Sub(st.since) > time.Minute {
			delete(gmoods, id)
		}
	}
	gmoodMu.Unlock()
}

// hurtShout (2.1.96): someone who just got hit, out of nowhere (not already hurt, not fighting you), cries out
// at once: the quick combat model, one short line about the pain, the shock, begging. How they got hurt, from what
// the game shows that moment: shot (you or someone near fired just now), hit by a car, else punched or beaten.
// Where the hit landed isn't something ViceNet reads from the game: the line names a body part of their choosing.
func hurtShout(s *Snapshot, p Ped, byYou, carNow bool) {
	how := "hit, hard (a punch or a blow)"
	switch {
	case jackedNow(s, p.ID) != "":
		how = "dragged out of your own car (" + jackedNow(s, p.ID) + ")"
	case carNow || hitByRide(s, p) != "": // not p.Hitv: the game never clears it
		how = "hit by " + firstNonEmpty(hitByRide(s, p), "a car")
	case time.Since(lastPlayerShot) < 1500*time.Millisecond && byYou:
		how = "SHOT, by " + playerName()
	case time.Since(lastAnyShot) < 1500*time.Millisecond:
		how = "SHOT"
	case p.Hitv && !byYou && carMovingBy(s, p): // run over a second time: the mark doesn't tell
		how = "hit by a car"
	case byYou:
		how = "hit by " + playerName() + " (a punch or a blow)"
	}
	if part := bonePart(p.Bn); part != "" {
		how += ", in the " + part
	}
	state := ""
	switch {
	case p.Down || p.DS >= 4 || p.Wr:
		state = " You're on the ground."
	case p.Ragdoll:
		state = " You've been knocked off your feet."
	}
	ev := fmt.Sprintf("You just got %s, out of nowhere: you weren't fighting anyone.%s Cry out ONE short line right now, the way someone really would the second it happens: the pain and where it hurts (where you were hit, if it's said here), the shock, begging for your life or for help. Like \"OUCH, MY LEG!\", \"MY CHEST, I'M BLEEDING, HELP ME!\", \"HE ACTUALLY SHOT ME, PLEASE DON'T KILL ME!\" (your own words, not these). Shouted, raw, a few words.", how, state)
	noteTalkRequest(p.ID)
	docWrite("mood", npcName(p.ID)+": hurt out of nowhere ("+how+"): a line right away")
	id := p.ID
	requestSpeak(P2Urgent, "hurt-"+id, ev, 0, func(t *SpeechTurn) {
		if !claim(id) {
			return
		}
		defer release(id)
		w := currentWorld()
		if w == nil {
			return
		}
		q, ok := w.ped(id)
		if !ok || q.Dead || unconscious(q) {
			return
		}
		reactAs(w, q, ev, true)
	})
}

// moodReact: the event the mood trigger fires on, unless something else already has them talking about it
// (the gun-pointed reaction, an answer to you, a hit-by-car line): one line per thing that happens.
func moodReact(id, mood, why string) {
	if talkRequestedWithin(id, 8*time.Second) {
		return
	}
	// the others start first: the gun-pointed reaction comes 1.2 s into the aim, a hit-by-car line right away
	wait := 2500 * time.Millisecond
	if mood == "threatened" {
		wait = 3500 * time.Millisecond
	}
	time.Sleep(wait)
	if talkRequestedWithin(id, 10*time.Second) || pedSpeakingNow(id) {
		return
	}
	if cur, _ := gameMoodOf(id); cur != mood {
		return // over already
	}
	name := npcName(id)
	emitEvent("mood_change", map[string]any{"mood": mood, "why": why, "loud": !quietMoods[mood]}, id, id, EmitOpts{
		Text: name + " is suddenly " + mood + ": " + why, Importance: 3, TTL: 30 * time.Second, ShortLived: true})
}

// gameMoodOf: their in-game mood right now and why ("" when there's none).
func gameMoodOf(id string) (string, string) {
	gmoodMu.Lock()
	defer gmoodMu.Unlock()
	if st := gmoods[id]; st != nil {
		return st.mood, st.why
	}
	return "", ""
}

// gameMoodNote: for their prompt, while it lasts.
func gameMoodNote(id string) []string {
	m, why := gameMoodOf(id)
	if m == "" {
		return nil
	}
	if m == "jolted" {
		return []string{fmt.Sprintf("A small bump a moment ago: %s. Nothing worse than that: nobody is hurt and you're not scared. You're in the same mood as before it.", why)}
	}
	if quietMoods[m] {
		return []string{fmt.Sprintf("Right now you're %s (%s): let it color what you say.", m, why)}
	}
	return []string{fmt.Sprintf("RIGHT NOW you're %s: %s. It shows in everything you say and how you say it (your words, your breathing, your voice), the way a real person feeling that would sound. Don't act calm.", m, why)}
}

// gameMoodTone: the voice for a line said in that mood, when the line's own tone doesn't already carry
// something like it.
func gameMoodTone(id, tone string) string {
	m, _ := gameMoodOf(id)
	t, ok := gmoodTon[m]
	if !ok {
		return tone
	}
	switch strings.ToLower(tone) {
	case "", "neutral", "bored", "tired", "happy", "cheerful", "flirty", "amused", "confident", "flat", "sarcastic", "excited", "tipsy", "drunk":
		return t
	}
	return tone
}

// pedSpeakingNow: a line of theirs is playing.
func pedSpeakingNow(id string) bool {
	lineEndMu.Lock()
	defer lineEndMu.Unlock()
	return time.Now().Before(lineEnd[id])
}

// jackedNow (2.2.4): "" or what happened, when they were just carjacked.
func jackedNow(s *Snapshot, id string) string {
	j, byPlayer := jackedJustNow(s, id)
	switch {
	case !j:
		return ""
	case byPlayer:
		return playerName() + " just dragged you out of your car and took it"
	}
	return "someone just dragged you out of your car and took it"
}

// afraidState (2.2.11): someone is scared right now, or was a moment ago: running for their life, cowering, or in a
// frightened mood from the game (shots, a gun on them), or they stopped running less than 3 minutes ago. While
// that lasts, what's on their mind is the danger: Leslie stopped running, said "you ain't the one shootin', right?",
// and her next line was a joke about a girl's bikini.
func afraidState(id string) (string, bool) {
	gmoodMu.Lock()
	st := gmoods[id]
	var mood, why string
	var since, fleeAt time.Time
	var fleeing bool
	if st != nil {
		mood, why, since, fleeing, fleeAt = st.mood, st.why, st.since, st.fleeing, st.fleeAt
	}
	gmoodMu.Unlock()
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(id); ok {
			if p.Flee {
				return "you're running for your life", true
			}
			if p.Cow {
				return "you're cowering, scared out of your mind", true
			}
		}
	}
	switch mood {
	case "terrified", "threatened", "scared", "panicked", "shaken", "alarmed":
		if time.Since(since) < 4*time.Minute {
			return why, true
		}
	}
	if st != nil && !fleeing && !fleeAt.IsZero() && time.Since(fleeAt) < 3*time.Minute {
		return "you were just running for your life and you've only now stopped", true
	}
	return "", false
}

// fearNote: for the prompt of someone who's scared.
func fearNote(id string) []string {
	why, ok := afraidState(id)
	if !ok {
		return nil
	}
	return []string{fmt.Sprintf("[SCARED] You're frightened right now (%s). That comes before everything: what you say and do is about the danger, getting safe, who's shooting, whether it's over, the people you care about. You don't joke, flirt, gossip or comment on how people look or dress until you've calmed down.", firstNonEmpty(why, "something dangerous just happened"))}
}

// afraidSkip: a reaction or chat that isn't about danger, for someone who's scared: skipped.
func afraidSkip(id, what string) bool {
	if _, ok := afraidState(id); !ok && !stillShaken(id) { // nor right after it
		return false
	}
	if dangerTextRe.MatchString(what) {
		return false
	}
	docWrite("mood", npcName(id)+": scared, so no line about something else ("+truncate(what, 60)+")")
	return true
}

var dangerTextRe = regexp.MustCompile(`(?i)\b(shoot|shot|shots|gun|fire|firing|bullet|kill|dead|die|dying|bleed|blood|hurt|injur|attack|fight|punch|stab|knife|run|running|flee|fled|scream|police|cops?|siren|crash|explo|bomb|threat|danger|hostage|rob|robbery|mug)`)

// (2.2.21) who was there when someone went down: everyone within 25 m (and the player) at the moment they first
// showed as down. Kept until they're up again (or 10 minutes).
var (
	downMu   sync.Mutex
	downAt   = map[string]time.Time{}
	downSeen = map[string]map[string]bool{}
)

func noteDowns(s *Snapshot) {
	downMu.Lock()
	defer downMu.Unlock()
	now := time.Now()
	here := map[string]bool{}
	for _, o := range s.Peds {
		if !o.Human || !(o.Down || o.Wr || o.Dead) {
			continue
		}
		here[o.ID] = true
		if _, ok := downAt[o.ID]; ok {
			continue
		}
		downAt[o.ID] = now
		w := map[string]bool{"player": math.Hypot(o.X-s.Player.X, o.Y-s.Player.Y) < 40}
		for _, p := range s.Peds {
			if p.ID != o.ID && p.Human && !p.Dead && math.Hypot(o.X-p.X, o.Y-p.Y) < 25 {
				w[p.ID] = true
			}
		}
		downSeen[o.ID] = w
	}
	for id, t := range downAt {
		if (!here[id] && now.Sub(t) > 20*time.Second) || now.Sub(t) > 10*time.Minute {
			delete(downAt, id)
			delete(downSeen, id)
		}
	}
}

// downWitnessed: viewer was there when who went down, and how long ago that was.
func downWitnessed(who, viewer string) (bool, time.Duration) {
	downMu.Lock()
	defer downMu.Unlock()
	t, ok := downAt[who]
	return ok && downSeen[who][viewer], time.Since(t)
}
