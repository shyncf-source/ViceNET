package main

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Combat state (2.0.66). The moment someone gets hit or starts fighting (punching, shooting, the game's combat
// task), ViceNet stops treating them as someone in a conversation: they get a fight state of their own, tracked
// from that trigger until they've stopped fighting for a few seconds.
//
//   - While it lasts, the dialogue model isn't used for them: conversation lines, NPC-to-NPC replies and
//     scenes they were in are dropped. What the player says to them gets a short reaction from the combat
//     model instead, about the fight.
//   - They react right away when it starts, and again when it changes (hit again, a new opponent, badly hurt,
//     a gun comes out), at most once every few seconds.
//   - When it ends, it's over for them with a note of what happened (who started it, how often they were hit),
//     kept for their next lines for a few minutes.
//
// (2.1.5) The player's companions are tracked too. In a fight they don't chat (no small talk, no NPC-to-NPC
// replies, no comments on what they see): one of them may shout one quick line when it kicks off, and when the
// player speaks to them they answer at once with one short line (the combat model, like everyone in a fight).
//
// (2.1.5) No reaction spam: everyone reacts when their fight starts; after that, at most two more reactions per
// fight, at least 20 s apart, and only for a real change (hit again, badly hurt, a gun out, a new opponent).

type combatState struct {
	Active  bool
	Since   time.Time // when it started
	Last    time.Time // the last sign of fighting (a hit, an attack, the combat task, running from it)
	Ended   time.Time
	Started string // what set it off ("the player hit you", "you started a fight with Rico")
	Target  string // who they fight: "player", a ped id, "" unknown
	Hits    int
	HP0     int // their health when it started
	Hurt    bool
	Gun     bool
	reactAt time.Time
	reacts  int // (2.1.5) reactions after the first one, this fight
}

const (
	combatQuiet    = 8 * time.Second  // this long without fighting = it's over for them
	combatReactGap = 20 * time.Second // (2.1.5, was 6 s) the shortest time between two reactions of one person
	combatMaxMore  = 2                // (2.1.5) reactions after the first one, per fight
	combatMemory   = 5 * time.Minute  // how long the aftermath stays in their prompt
)

var (
	combatMu     sync.Mutex
	combats      = map[string]*combatState{}
	combatReactT time.Time // the last fight reaction started (anyone): one every 1.5 s at most
	compReactT   time.Time // (2.1.5) the last companion's fight shout: one every 30 s at most
)

func combatWho(id string) string {
	switch id {
	case "player":
		return playerName()
	case "":
		return "someone"
	}
	return npcName(id)
}

// trackCombat runs on every world update (detectEvents): the triggers, the changes, the end.
func trackCombat(cur *Snapshot, old map[string]Ped) {
	now := time.Now()
	if scanRealFight(cur) { // (2.1.74)
		realFightMu.Lock()
		lastRealFight = now
		realFightMu.Unlock()
	}
	type react struct {
		p     Ped
		text  string
		first bool
	}
	var reacts []react
	seen := map[string]bool{}
	combatMu.Lock()
	for _, p := range cur.Peds {
		seen[p.ID] = true
		o, ok := old[p.ID]
		if !ok || !p.Human {
			continue
		}
		st := combats[p.ID]
		if p.Dead {
			if st != nil && st.Active {
				st.Active, st.Ended = false, now
				docWrite("combat", npcName(p.ID)+": fight over (dead)")
			}
			continue
		}
		hitBy, hit := "", false
		switch {
		case p.Wrp || o.Wrp:
			// (2.0.89) just teleported (into your car, aboard, to you): a knock or "hit by a car" from that isn't a
			// fight, a memory or an event
		case p.Dmg && !o.Dmg:
			hit, hitBy = true, "player"
		case o.HP > 0 && p.HP > 0 && p.HP < o.HP-4:
			hit, hitBy = true, p.Tgt
		case p.Hitv && !o.Hitv && !lateVehMark(p.ID):
			hit, hitBy = true, "car"
		case p.Stun && !o.Stun:
			hit, hitBy = true, p.Tgt
		}
		// (2.1.32) hurt while in a car, and nobody shooting at them: a crash or a knock, not someone hitting them.
		// It isn't a fight (riding with you, a crash was "the player hit you").
		if hit && p.Veh && !shotAt(cur, p.ID) {
			hit, hitBy = false, ""
		}
		// (2.2.6) the game's combat flag alone counts only when there's a threat they can see or hear: an
		// employee stood still "about to scrap" for 20 minutes after a fight, with nobody near her fighting
		threat := threatPerceived(cur, p)
		attack := (p.Combat && !o.Combat && (threat || hit)) || (p.Shoot && !o.Shoot) || (p.Mel && !o.Mel)
		fighting := ((p.Combat || p.Flee) && threat) || p.Shoot || p.Mel
		if (p.Follower || p.Guard) && !p.Shoot && !realFightRecent() {
			fighting = false // (2.1.74) a companion's lingering combat flag with nobody after you isn't a fight
		}
		if p.Combat && !threat && !p.Shoot && !p.Mel {
			staleCombat(p)
		}
		if st == nil || !st.Active {
			if !hit && !attack {
				continue
			}
			st = &combatState{Active: true, Since: now, Last: now, Target: p.Tgt, HP0: o.HP, Gun: p.Shoot || p.Aimg}
			if hitBy == "car" {
				st.Target = ""
			} else if hitBy != "" {
				st.Target = hitBy
			}
			fo, ordered := orderedFight(p.ID)
			ag, isAg := aggressorOf(p.ID)
			switch {
			case isAg: // (2.1.50) they came after someone: they started it, whoever landed the first blow
				st.Started = "YOU came after " + combatWho(ag.target) + " to hurt them, because " + ag.why + ". You started this; they're defending themselves"
				st.Target = ag.target
			case ordered && time.Since(fo.at) < 30*time.Second && !hit:
				st.Started = "you went after " + combatWho(fo.target) + " because " + playerName() + " told you to"
				st.Target = fo.target
			case hitBy == "car":
				st.Started, st.Hits = "a car hit you", 1
			case hit:
				st.Started, st.Hits = combatWho(hitBy)+" hit you", 1
			case p.Shoot:
				st.Started = "you opened fire on " + combatWho(p.Tgt)
			default:
				st.Started = "you got into a fight with " + combatWho(p.Tgt)
			}
			combats[p.ID] = st
			docWrite("combat", npcName(p.ID)+": fight started ("+st.Started+")")
			reacts = append(reacts, react{p, "It just kicked off: " + st.Started + ".", true})
			st.reactAt = now
			continue
		}
		// a fight going on: what changed
		what := ""
		if hit {
			st.Hits++
			if hitBy != "" && hitBy != "car" && hitBy != st.Target {
				st.Target = hitBy
			}
			what = combatWho(hitBy) + " hit you again"
			if ag, ok := aggressorOf(p.ID); ok && hitBy == ag.target {
				what = combatWho(hitBy) + " hit you back (you came after them)"
			}
			if hitBy == "car" {
				what = "a car hit you"
			}
		}
		if p.Tgt != "" && p.Tgt != st.Target && p.Combat {
			st.Target = p.Tgt
			if what == "" {
				what = "you're fighting " + combatWho(p.Tgt) + " now"
			}
		}
		if !st.Hurt && st.HP0 > 0 && p.HP > 0 && p.HP*100 < st.HP0*40 {
			st.Hurt = true
			what = "you're badly hurt now"
		}
		if !st.Gun && (p.Shoot || p.Aimg) {
			st.Gun = true
			if what == "" {
				what = "you've got a gun out now"
			}
		}
		// (2.1.31) the one they fought is knocked out, dead or gone: the game's fighting flag alone no longer keeps
		// it going, and 4 s without a hit or a shot ends it (Dex stood "in a fight" over Todd lying out cold)
		quiet := combatQuiet
		if opponentOut(cur, st.Target) && !hit && !p.Shoot {
			quiet = 4 * time.Second
		} else if hit || attack || fighting {
			st.Last = now
		}
		if what != "" {
			docWrite("combat", npcName(p.ID)+": "+what)
			if now.Sub(st.reactAt) >= combatReactGap && st.reacts < combatMaxMore {
				st.reactAt = now
				st.reacts++
				reacts = append(reacts, react{p, "The fight goes on (" + st.Started + "): " + what + ".", false})
			}
		}
		if now.Sub(st.Last) > quiet {
			st.Active, st.Ended = false, now
			docWrite("combat", fmt.Sprintf("%s: fight over (%s; hit %d time%s, %.0f s)", npcName(p.ID), st.Started, st.Hits, plural(st.Hits), st.Ended.Sub(st.Since).Seconds()))
		}
	}
	for id, t := range staleLast { // (2.2.6)
		if now.Sub(t) > 5*time.Minute {
			delete(staleLast, id)
			delete(staleSince, id)
			delete(staleSent, id)
		}
	}
	for id, st := range combats {
		if !seen[id] && (st.Active && now.Sub(st.Last) > time.Minute || !st.Active && now.Sub(st.Ended) > combatMemory) {
			delete(combats, id)
		}
	}
	combatMu.Unlock()
	for _, r := range reacts {
		combatReactAs(cur, r.p, r.text, "", r.first)
	}
}

// combatActive: they're fighting right now (by the state, not a single frame of the game's flag).
func combatActive(id string) bool {
	combatMu.Lock()
	defer combatMu.Unlock()
	st := combats[id]
	return st != nil && st.Active
}

// combatNote: for their prompt (selfNow): the fight they're in, or the one that just ended.
func combatNote(id string) string {
	combatMu.Lock()
	defer combatMu.Unlock()
	st := combats[id]
	if st == nil {
		return ""
	}
	hits := ""
	if st.Hits > 0 {
		hits = fmt.Sprintf(", hit %d time%s", st.Hits, plural(st.Hits))
	}
	if st.Active {
		against := ""
		if st.Target != "" {
			against = " with " + combatWho(st.Target)
		}
		side := ""
		if n := npcSnapshot(id); (n.Following || n.Guard) && C().CompanionsFight {
			// (2.0.74) a companion who got scared mid-fight cowered and quit following; "Companions join your fights"
			side = ". You're with " + playerName() + ": you fight on their side and stick with them; you don't cower, run off or walk out on them in the middle of it"
		}
		return fmt.Sprintf("IN A FIGHT%s right now (%s%s): not a chat, you react to what's happening to you%s", against, st.Started, hits, side)
	}
	if ago := time.Since(st.Ended); ago < combatMemory {
		return fmt.Sprintf("just out of a fight (%s%s, over %s): still shaken or fired up", st.Started, hits, agoText(ago))
	}
	return ""
}

// combatSkipsDialogue: no dialogue line for them now: a fighter, or (2.1.5) a companion while they or the
// player are fighting (what the player says to them gets a quick fight line instead).
func combatSkipsDialogue(id string) bool {
	if !C().CombatState || hurtLineAllowed(id) { // (2.1.40) hit by a car: their pain line always comes
		return false
	}
	if companionInFight(id) {
		return true
	}
	return combatActive(id) && !isCompanionID(id)
}

func isCompanionID(id string) bool {
	n := npcSnapshot(id)
	if n.Following || n.Guard {
		return true
	}
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(id); ok && (p.Follower || p.Guard) {
			return true
		}
	}
	return false
}

// companionInFight (2.1.5): a companion of the player's, and they or the player are fighting right now.
func companionInFight(id string) bool {
	if !isCompanionID(id) {
		return false
	}
	// (2.1.74) only while there's a real fight: someone after you or your people, or shots, within the last 12 s.
	// The game's combat flags linger long after (sitting in your car with nobody around, your companions were
	// still "in a fight": no dialogue, and callouts about enemies who'd gone)
	if !realFightRecent() {
		return false
	}
	if combatActive(id) || combatActive("player") {
		return true
	}
	s := currentWorld()
	return s != nil && (s.Player.Combat || s.Player.Shooting)
}

var (
	realFightMu   sync.Mutex
	lastRealFight time.Time
)

// scanRealFight (2.1.74): a fight is really on around the player: they're shooting, someone within 70 m is
// shooting, or someone conscious within 70 m is fighting the player or one of their companions.
func scanRealFight(s *Snapshot) bool {
	if s == nil {
		return false
	}
	if s.Player.Shooting {
		return true
	}
	for _, p := range s.Peds {
		if p.Dead || !p.Human || unconscious(p) || s.distToPlayer(p) > 70 {
			continue
		}
		if p.Shoot {
			return true
		}
		if p.Follower || p.Guard {
			continue
		}
		if (p.Combat || p.Mel) && (p.Tgt == "player" || (p.Tgt != "" && isCompanionID(p.Tgt))) {
			return true
		}
	}
	return false
}

// threatPerceived (2.2.6): someone p can see or hear is fighting: shooting (heard up to 80 m, a silenced gun
// 15 m), in a fist fight right by them (15 m), or fighting p or the one p is fighting (30 m). Nobody behind
// walls, in another building or shut in a car counts. The player too.
func threatPerceived(s *Snapshot, p Ped) bool {
	if s == nil {
		return false
	}
	pl := s.Player
	if !isolated(p, pl.X, pl.Y, pl.Z, pl.Interior) {
		d := s.distToPlayer(p)
		if pl.Shooting && (d <= 80 && !pl.Sil || d <= 15) {
			return true
		}
		if pl.Combat && (p.Tgt == "player" || d <= 10) && d <= 30 {
			return true
		}
	}
	for _, q := range s.Peds {
		if q.ID == p.ID || q.Dead || !q.Human || unconscious(q) {
			continue
		}
		d := pedDist(p, q)
		if d > 80 || isolatedFromPed(p, q) {
			continue
		}
		switch {
		case q.Shoot && (!q.Sil && d <= 80 || d <= 15):
			return true
		case q.Mel && d <= 15:
			return true
		case q.Aimg && d <= 30 && q.Tgt == p.ID:
			return true // a gun on them
		case q.Combat && d <= 30 && (q.Tgt == p.ID || (p.Tgt != "" && q.ID == p.Tgt)) && q.Mv != "" && q.Mv != "still":
			// someone after them (or the one they fight) who's actually on the move: two people the game left
			// "fighting" each other, both standing still, aren't a threat to each other
			return true
		}
	}
	return false
}

// inRealFight (2.2.6): p is in a fight right now: shooting, swinging, or in the game's combat (or fleeing) with
// a threat they can see or hear. The game's flags alone aren't enough: they stay on long after a fight.
func inRealFight(s *Snapshot, p Ped) bool {
	if p.Shoot || p.Mel {
		return true
	}
	return (p.Combat || p.Flee) && threatPerceived(s, p)
}

// staleCombat (2.2.6): the game keeps one of yours (a companion or an employee) in its combat task with nothing
// to fight: after 10 s of that they're taken out of it (once every 30 s at most), so they don't stand frozen.
var (
	staleSince = map[string]time.Time{} // (combatMu held) when the stale flag was first seen, this stretch
	staleLast  = map[string]time.Time{} // the last update it was seen
	staleSent  = map[string]time.Time{}
)

func staleCombat(p Ped) {
	now := time.Now()
	if now.Sub(staleLast[p.ID]) > 3*time.Second {
		staleSince[p.ID] = now // a new stretch
	}
	staleLast[p.ID] = now
	if now.Sub(staleSince[p.ID]) < 10*time.Second || now.Sub(staleSent[p.ID]) < 30*time.Second {
		return
	}
	staleSent[p.ID] = now
	follower := p.Follower || p.Guard
	go func(id string) {
		n := npcSnapshot(id)
		if _, isStaff := employeeByKey(n.Key); !isStaff && !follower && !n.Following && !n.Guard {
			return
		}
		sendCmd("ACT", "end_combat", id, noID, "")
		docWrite("combat", n.Name+": the game had them in a fight with nobody they could see or hear; taken out of it")
	}(p.ID)
}

func realFightRecent() bool {
	realFightMu.Lock()
	defer realFightMu.Unlock()
	return time.Since(lastRealFight) < 12*time.Second
}

// combatReact: a fighter's own reaction (the combat model, short), queued ahead of chatter. said: what the player
// just said to them, if that's what it answers.
func combatReact(s *Snapshot, p Ped, text, said string) { combatReactAs(s, p, text, said, false) }

// combatReactAs: first = the reaction to their fight starting (a follow-up needs a 4 s gap after anyone's
// reaction, a start 1.5 s; the player's words always get one).
func combatReactAs(s *Snapshot, p Ped, text, said string, first bool) {
	if s == nil || !C().CombatState || unconscious(p) || p.Prot || p.Conv || s.distToPlayer(p) > nearbyR() {
		return
	}
	comp := isCompanionID(p.ID)
	combatMu.Lock()
	if said == "" {
		gap := 4 * time.Second
		if first {
			gap = 1500 * time.Millisecond
		}
		if time.Since(combatReactT) < gap || (comp && (!first || time.Since(compReactT) < 30*time.Second)) {
			combatMu.Unlock()
			return // a big fight: not everyone at once; a companion shouts once when it starts, not on every change
		}
		if comp {
			compReactT = time.Now()
		}
	}
	combatReactT = time.Now()
	combatMu.Unlock()
	text = npcNameMasker(s, p.ID)(text) // (2.1.29) a stranger they're fighting has no name to them
	if f := combatFacts(s, p.ID); f != "" {
		text += " Facts of this fight: " + f // (2.1.31)
	}
	text += " " + pronounNote(s, p.ID, nil, npcNameMasker(s, p.ID)) // (2.1.32)
	ev := "YOU are in a fight right now. " + text + " React to what's happening to YOU, in the moment (pain, rage, fear, a threat, a plea, whatever fits you): this is not a conversation. One short line, a few words."
	if comp {
		ev = "YOU are in a fight right now, at " + playerName() + "'s side. " + text + " One quick line in the moment (a warning, a shout, a curse), a few words: this is not a conversation."
	}
	if said != "" {
		ev = "YOU are in a fight right now (" + text + "). In the middle of it " + playerName() + " says to you: \"" + strings.TrimSpace(said) + "\". Answer at once, still in the fight: one short line, a few words, not a conversation."
	}
	id := p.ID
	go requestSpeak(P2Urgent, "combat-"+id, ev, 0, func(t *SpeechTurn) {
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

// combatStateText: what set their fight off (for a reaction to the player's words mid-fight).
func combatStateText(id string) string {
	combatMu.Lock()
	defer combatMu.Unlock()
	if st := combats[id]; st != nil {
		return st.Started
	}
	return "a fight"
}

// stripTriggerQuote: the player's words out of a trigger (`X says to you: "..."`), else the trigger as it is.
func stripTriggerQuote(trigger string) string {
	if i := strings.Index(trigger, "\""); i >= 0 {
		if j := strings.LastIndex(trigger, "\""); j > i {
			return trigger[i+1 : j]
		}
	}
	return trigger
}

// injuredNow (2.0.81): too hurt to be on their phone: downed or dying, more than half their health gone (the
// game's peds die at 100 of 200), or badly hurt in a fight that ended less than the combat memory ago. Someone
// not in the world right now (out of range) isn't judged hurt.
func injuredNow(n NPC) bool {
	if n.Deceased {
		return true
	}
	s := currentWorld()
	if s == nil || n.ID == "" {
		return false
	}
	p, ok := s.ped(n.ID)
	if !ok {
		return false
	}
	if p.Dead || p.Down || p.DS >= 4 || (p.HP > 0 && p.HP < 150) {
		return true
	}
	combatMu.Lock()
	defer combatMu.Unlock()
	if st := combats[n.ID]; st != nil && st.Hurt && (st.Active || time.Since(st.Ended) < combatMemory) {
		return true
	}
	return false
}

// shotAt (2.1.32): someone is shooting at id right now (the player shooting counts, they could be the target).
func shotAt(s *Snapshot, id string) bool {
	if s == nil {
		return false
	}
	if s.Player.Shooting {
		return true
	}
	for _, q := range s.Peds {
		if q.Shoot && (q.Tgt == id || q.Tgt == "") && q.ID != id {
			return true
		}
	}
	return false
}

// (2.1.50) Aggressors: people ViceNet sends after someone (a hostile visitor, ambushers, off-duty cops, a hitman).
// Their side of the fight always says THEY came after that person and why, so the first thing they say isn't as
// if they'd been attacked (Dwayne Rivera, on a payback visit: "You think you're somethin'?" after the player hit
// back).
type aggressor struct {
	target, why string
	at          time.Time
}

var (
	aggMu sync.Mutex
	aggs  = map[string]aggressor{}
)

func markAggressor(id, target, why string) {
	if id == "" {
		return
	}
	if target == "" || target == noID {
		target = "player"
	}
	why = strings.TrimSpace(why)
	if i := strings.Index(why, " What it's about (the player's brief"); i >= 0 {
		why = strings.TrimSpace(why[:i])
	}
	why = strings.TrimSuffix(firstNonEmpty(why, "you had a score to settle"), ".")
	aggMu.Lock()
	aggs[id] = aggressor{target, why, time.Now()}
	aggMu.Unlock()
}

func aggressorOf(id string) (aggressor, bool) {
	aggMu.Lock()
	defer aggMu.Unlock()
	a, ok := aggs[id]
	if ok && time.Since(a.at) > 30*time.Minute {
		delete(aggs, id)
		return aggressor{}, false
	}
	return a, ok
}

// aggressorNote: in every line of theirs while it lasts.
func aggressorNote(id string) []string {
	a, ok := aggressorOf(id)
	if !ok {
		return nil
	}
	return []string{"YOU came after " + combatWho(a.target) + " to hurt them, because " + a.why + ". You started this: they didn't attack you first, they're defending themselves. Talk like the one who came for them (say why), never like the one who was jumped."}
}
