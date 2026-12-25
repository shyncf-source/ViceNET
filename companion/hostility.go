package main

// (2.2.39) Combat permission and friendly contact protection.
//
// One shared check, canActorAttackTarget, decides whether someone may attack someone. For attacks on the player:
// a person who is BOTH in the player's contacts AND at least a friend (the relationship progression's levels:
// Friend, Good Friend, Close Friend, Trusted Companion; or friend and above in the older levels) is protected: no
// attack is ever given to them against the player. That's enforced:
//   - in what the AI is offered (AttackPlayer and the other hostile actions aren't eligible for them),
//   - when any of ViceNet's code sends a hostile order (sendCmd refuses attack / brawl / driveby / aim_at at the
//     player for a protected person, whoever asked: an action, a visit, a quest, a business visit, an API mod),
//   - in the game (ViceNet.asi): the protected people around are told to it; one found in the game's own combat
//     with the player (a bump, gunfire, a group fight) has that fight taken off them and backs away or cowers
//     instead, and the asi refuses an attack order on the player for them.
// Damage protection (for companions) stays only as a failsafe. Protected people still fight real enemies, flee,
// cower and react: nothing else about them is changed. The relationship decides: falling below friend through
// what the player really did (the relationship ledger) ends the protection; a mood or an AI's wish never does.
// No AI call is ever made for any of this.

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// friendlyLevel: the relationship counts as Friendly or higher.
func friendlyLevel(key string) (bool, string) {
	if key == "" {
		return false, ""
	}
	lv := ""
	if C().RelProgression {
		lv = relView(key).Level
		switch lv {
		case "Friend", "Good Friend", "Close Friend", "Trusted Companion":
			return true, lv
		}
	}
	old := relationLevel(getRelation(key, "player"))
	switch old {
	case "friend", "close friend", "confidant", "partner", "lover", "family":
		return true, firstNonEmpty(lv, old)
	}
	return false, firstNonEmpty(lv, old)
}

// friendlyProtected: in the contacts AND friendly or higher (both).
func friendlyProtected(id string) (bool, string) {
	n := npcSnapshot(id)
	key := firstNonEmpty(n.Key, id)
	contact := hasContact(id) || (n.Key != "" && hasContact(n.Key))
	friendly, lv := friendlyLevel(key)
	switch {
	case contact && friendly:
		return true, fmt.Sprintf("in your contacts and %s", lv)
	case !contact && friendly:
		return false, fmt.Sprintf("%s but not in your contacts", lv)
	case contact:
		return false, fmt.Sprintf("in your contacts but only %s", firstNonEmpty(lv, "not a friend"))
	}
	return false, "not a contact"
}

// canActorAttackTarget: the one hostility check. target "player" (or "", the game's "no id") = the player.
func canActorAttackTarget(actor, target, reason string) (bool, string) {
	if actor == "" || actor == "player" {
		return true, ""
	}
	if target == "" || target == noID {
		target = "player"
	}
	if target != "player" {
		return true, ""
	}
	n := npcSnapshot(actor)
	if isCompanionNPC(n) || n.Following || n.Guard {
		return false, "a companion never turns on you"
	}
	if prot, why := friendlyProtected(actor); prot {
		return false, "friendly contact protection: " + why
	}
	return true, ""
}

// hostileVerbs: orders to ViceNet.asi that attack their target.
var hostileVerbs = map[string]bool{"attack": true, "brawl": true, "driveby": true, "aim_at": true}

// hostileGate: sendCmd's check of an ACT order; false = refused (and recorded).
func hostileGate(verb, actor, target string) bool {
	if !hostileVerbs[verb] {
		return true
	}
	toPlayer := target == "" || target == noID || target == "player"
	if toPlayer {
		if ok, why := canActorAttackTarget(actor, "player", verb); !ok {
			noteCombat(actor, "refused", verb+" on you refused: "+why)
			return false
		}
	}
	// someone set on a fight by ViceNet: recorded as the one who started it, so nothing ordinary (a talk package,
	// a turn to face someone) replaces their fight before the game's combat has hold of them
	if verb != "aim_at" && !isCompanionID(actor) {
		vnAttackAt.Store(actor, time.Now())
		noteCombat(actor, "started", verb+" on "+map[bool]string{true: "you", false: npcName(target)}[toPlayer]+" (ViceNet)")
	}
	return true
}

// combatEvent: one meaningful change in someone's fight state (Debug → Combat & protection).
type combatEvent struct {
	Time  time.Time `json:"time"`
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Kind  string    `json:"kind"` // refused, interrupted, started, failed, fear, recovered
	Text  string    `json:"text"`
	Owner string    `json:"owner,omitempty"`
}

var (
	cbMu     sync.Mutex
	cbEvents []combatEvent
	cbLast   = map[string]string{} // id -> last kind|text (only changes are recorded)
)

func noteCombat(id, kind, text string) {
	cbMu.Lock()
	k := kind + "|" + text
	if cbLast[id] == k {
		cbMu.Unlock()
		return
	}
	cbLast[id] = k
	cbEvents = append(cbEvents, combatEvent{Time: time.Now(), ID: id, Name: npcName(id), Kind: kind, Text: text})
	if len(cbEvents) > 120 {
		cbEvents = cbEvents[len(cbEvents)-120:]
	}
	cbMu.Unlock()
	docWrite("combat", npcName(id)+": "+text)
}

func combatEvents() []combatEvent {
	cbMu.Lock()
	defer cbMu.Unlock()
	out := append([]combatEvent(nil), cbEvents...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// protTick: the protected people around are told to ViceNet.asi (only when the set changes).
var (
	protMu   sync.Mutex
	protSent = map[string]bool{}
)

func protTick(s *Snapshot) {
	if s == nil {
		return
	}
	now := map[string]bool{}
	for _, p := range s.Peds {
		if p.Dead || !p.Human || s.distToPlayer(p) > 120 {
			continue
		}
		if ok, _ := canActorAttackTarget(p.ID, "player", "native"); !ok {
			now[p.ID] = true
		}
	}
	protMu.Lock()
	defer protMu.Unlock()
	for id := range now {
		if !protSent[id] {
			sendCmd("PROTECT", id, "1")
		}
	}
	for id := range protSent {
		if !now[id] {
			if _, live := s.ped(id); live {
				sendCmd("PROTECT", id, "0")
			}
		}
	}
	protSent = now
}

// onProtEvent: ViceNet.asi took a fight with the player off a protected person.
var protMemAt = map[string]time.Time{}

func onProtEvent(id, what string) {
	protMu.Lock()
	remember := time.Since(protMemAt[id]) > 2*time.Minute
	if remember {
		protMemAt[id] = time.Now()
	}
	protMu.Unlock()
	why := "found fighting you"
	if what != "" {
		why = what
	}
	noteCombat(id, "interrupted", "attack on you stopped ("+why+"): backed away instead")
	if !remember {
		return
	}
	addMemory(id, "Things got heated with "+playerName()+" and you nearly went for them, but you didn't: they're your friend. You backed off.")
}

// vnFighting: someone ViceNet set on someone (an aggressor) in the last 5 minutes, not talked down: their fight
// must not be replaced by a conversation package or a turn to face someone.
var vnAttackAt sync.Map // ped id -> when ViceNet last set them on someone (attack / brawl / driveby)

func vnFighting(id string) bool {
	if v, ok := vnAttackAt.Load(id); ok && time.Since(v.(time.Time)) < 3*time.Minute {
		if td, ok := talkedDown.Load(id); !ok || td.(time.Time).Before(v.(time.Time)) {
			// the first 20 s (before the game's combat has hold of them), then while they're really fighting
			if time.Since(v.(time.Time)) < 20*time.Second {
				return true
			}
			if s := currentWorld(); s != nil {
				if p, ok := s.ped(id); ok && (p.Combat || p.Shoot || p.Mel) {
					return true
				}
			}
		}
	}
	if a, ok := aggressorOf(id); ok && time.Since(a.at) < 5*time.Minute {
		if v, td := talkedDown.Load(id); td && time.Since(v.(time.Time)) < 5*time.Minute {
			return false
		}
		return true
	}
	return false
}

// combatDiag: one person's fight and fear state for the dashboard.
func combatDiag(s *Snapshot, p Ped) map[string]any {
	prot, why := friendlyProtected(p.ID)
	okAtk, rej := canActorAttackTarget(p.ID, "player", "diag")
	_, lv := friendlyLevel(firstNonEmpty(npcSnapshot(p.ID).Key, p.ID))
	owner := "game"
	switch {
	case vnFighting(p.ID):
		owner = "ViceNet combat"
	case p.Follower || p.Guard:
		owner = "companion"
	}
	tgt := p.Tgt
	if tgt != "" && tgt != "player" {
		tgt = npcName(tgt)
	}
	w := ""
	if p.Wpn != 0 {
		w = firstNonEmpty(weaponName(uint32(p.Wpn)), fmt.Sprintf("%08X", uint32(p.Wpn)))
	}
	a, _ := aggressorOf(p.ID)
	src := ""
	if a.why != "" || a.target != "" {
		src = strings.TrimSpace(a.why)
	}
	return map[string]any{"id": p.ID, "name": npcName(p.ID), "combat": p.Combat, "target": tgt, "flee": p.Flee, "cower": p.Cow,
		"weapon": w, "armed": p.Armed, "protected": prot, "protection": why, "can_attack_you": okAtk, "rejected": rej,
		"level": lv, "contact": hasContact(p.ID), "owner": owner, "aggressor": src}
}

// ordinaryVerbs: orders that belong to ordinary activity (talk, a turn, walking somewhere, a spot or seat).
var ordinaryVerbs = map[string]bool{"face": true, "stand_face": true, "talk_hold": true, "approach": true, "scenario": true,
	"use_near": true, "sit": true, "seat_near": true, "wander": true, "goto": true, "busy": true, "stand": true, "tail": true,
	"pkg:talk": true, "pkg:hold": true}

// emergencyBlocks (2.2.39): the reason an ordinary order must not replace what someone is doing in an emergency
// ("" = it may). Priority: death, danger and fear, combat, then quests, companions and staff, talk, sandbox, idle.
func emergencyBlocks(id, verb string) string {
	if !ordinaryVerbs[verb] || id == "" || id == noID || id == "player" {
		return ""
	}
	s := currentWorld()
	if s == nil {
		return ""
	}
	p, ok := s.ped(id)
	if !ok || p.Follower || p.Guard {
		return "" // companions: their own script decides (unchanged)
	}
	if p.Dead || unconscious(p) {
		return "dead or down"
	}
	if vnFighting(id) && verb != "goto" {
		return "in the fight ViceNet gave them"
	}
	if (p.Flee || p.Cow) && threatPerceived(s, p) {
		return map[bool]string{true: "cowering", false: "running from danger"}[p.Cow]
	}
	return ""
}

// runProtection (2.2.39): every 3 s: the protected people told to the game, and changes in fear and fight state
// noted (only changes: no AI call, no per-tick memories).
var fearSeen = map[string]string{}

func runProtection() {
	t := time.NewTicker(3 * time.Second)
	for range t.C {
		if !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		protTick(s)
		fearTick(s)
	}
}

func fearTick(s *Snapshot) {
	seen := map[string]bool{}
	for _, p := range s.Peds {
		if !p.Human || p.Dead || s.distToPlayer(p) > 60 {
			continue
		}
		st := ""
		switch {
		case p.Cow:
			st = "cowering"
		case p.Flee:
			st = "fleeing"
		case p.Combat:
			st = "fighting"
		}
		seen[p.ID] = true
		prev := fearSeen[p.ID]
		if st == prev {
			continue
		}
		fearSeen[p.ID] = st
		n := npcSnapshot(p.ID)
		switch {
		case (st == "cowering" || st == "fleeing") && threatPerceived(s, p):
			noteCombat(p.ID, "fear", "the game's own fear reaction: "+st)
			if n.Key != "" && n.VNID != "" { // someone ViceNet keeps: they remember being scared (once per scare)
				addMemory(p.ID, "Something dangerous happened near you and you got scared ("+map[string]string{"cowering": "you cowered", "fleeing": "you ran"}[st]+").")
			}
		case st == "" && (prev == "cowering" || prev == "fleeing"):
			noteCombat(p.ID, "recovered", "calmed down after "+prev)
		case st == "fighting" && p.Tgt == "player":
			src := "the game's own reaction"
			if vnFighting(p.ID) {
				src = "ViceNet (they came after you)"
			}
			noteCombat(p.ID, "started", "fighting you ("+src+")")
		}
	}
	for id := range fearSeen {
		if !seen[id] {
			delete(fearSeen, id)
		}
	}
}
