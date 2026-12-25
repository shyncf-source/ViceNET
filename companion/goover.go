package main

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
)

// GoOver (2.0.50): walk or run to someone or something near you (within GoOverRangeM, 200 m by default): a
// person from "People around" (P1, P2... or by name / description: "the hurt girl"), a thing from "Things you
// can do here" (L1...), or a car from "Cars around" (C1...). When they get there it's an event for them: a
// memory, and the chance to say something (only if they would - no line is forced).
//
// A companion can use it too: they leave the follow loop (a detour) and stay there until you're GoOverReturnM
// (200 m) from them, then follow you again. That's not the wait package: nobody tells them to wait.

var (
	carWordRe    = regexp.MustCompile(`(?i)\b(car|vehicle|truck|van|suv|bike|motorcycle|wreck|ride)\b`)
	personWordRe = regexp.MustCompile(`(?i)\b(driver|man|woman|guy|girl|lady|dude|person|people|kid|him|her|them|cop|officer)\b`)
	peopleRefMu  sync.Mutex
	peopleRefs   = map[string]map[string]string{} // viewer entity -> P1.. -> ped entity
)

// goTalkWhyRe (2.2.36): a GoOver "why" that means going over to say something (not just to look).
var goTalkWhyRe = regexp.MustCompile(`(?i)\b(ask|tell|talk|say|speak|warn|offer|apolog|thank|confront|invite|flirt|chat|greet|introduce|propose|explain|let (him|her|them) know|complain|threaten|beg|request|remind)`)

type goTarget struct {
	ped     string // a person (followed as they move)
	label   string
	x, y, z float64
}

func goOverAction() *ActionDef {
	return &ActionDef{Name: "GoOver", Category: "Movement", DefaultOn: true,
		Params:      `{"target": "who or what: an ID from 'People around' (P1, P2...), 'Things you can do here' (L1...) or 'Cars around' (C1...), or a name / short description (\"the hurt girl\", \"the cop\")", "pace": "walk, or run when it's urgent (someone hurt, danger, excitement)", "why": "a few words: what you're going over for (check on her, help, take a look)"}`,
		Description: "Walk or run over to someone or something around you (up to 200 m away): someone hurt or lying on the ground, someone you want a closer look at, a car, a thing. Use it whenever you say you're going over to someone or something (\"that girl is hurt, I'm going to check on her\"). When you get there you'll know it, and you can say something if you want.",
		Effect:      "walks or runs to the person (following them if they move) or the spot; there, it's a memory and a chance to speak. A companion stays there until the player gets into a car or is 200 m away, then follows again",
		When:        "on foot (not in any vehicle, not following in a car, not on a ride), not fighting",
		eligible:    func(p Ped, n NPC, s *Snapshot) bool { return goOverAllowed(p, n) },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			p, ok := s.ped(n.ID)
			if !ok {
				return ""
			}
			// (2.0.52) checked again here: the AI can name an action that wasn't on its list
			if !goOverAllowed(p, n) {
				publish("action", n.Name, "GoOver: not while they're in a car, following you in one, on a ride or fighting (skipped)", nil)
				return ""
			}
			rng := float64(C().GoOverRangeM)
			if rng <= 0 {
				rng = 200
			}
			t, ok := resolveGoTarget(s, n, p, prm["target"])
			if !ok {
				publish("action", n.Name, "GoOver: nobody / nothing like \""+prm["target"]+"\" around", nil)
				return ""
			}
			d := math.Hypot(t.x-p.X, t.y-p.Y)
			if d > rng {
				publish("action", n.Name, fmt.Sprintf("GoOver: %s is %.0f m away (more than %.0f m)", t.label, d, rng), nil)
				return ""
			}
			run := strings.EqualFold(strings.TrimSpace(prm["pace"]), "run") || talkUrgent(n.ID)
			why := strings.TrimSpace(prm["why"])
			releaseForAction(n.ID, 10*time.Minute)
			if n.Following || n.Guard {
				goOverDetour(n)
			}
			pace := map[bool]string{true: "run", false: "walk"}[run]
			if t.ped == "player" {
				sendCmd("ACT", "approach", n.ID, noID, pace) // (2.2.36) the locomotion controller follows you
			} else if t.ped != "" {
				sendCmd("ACT", "approach", n.ID, t.ped, pace)
			} else {
				arg := fmt.Sprintf("%.1f,%.1f,%.1f", t.x, t.y, t.z)
				if run {
					arg += ",run"
				}
				sendCmd("ACT", "goto", n.ID, noID, arg)
			}
			docWrite("action", fmt.Sprintf("%s goes over to %s (%.0f m, %s)", n.Name, t.label, d, pace))
			// (2.2.36) going over to SAY something to a person (ask, tell, warn, offer...): a conversation intent,
			// kept until it's said; going over to look at something can stay silent
			if t.ped != "" && why != "" && goTalkWhyRe.MatchString(why) {
				registerIntent(convIntent{Live: n.ID, Target: t.ped, Source: "goover", Reason: why, Topic: why, Required: true,
					Opening: "(You went over to " + t.label + " to " + why + ". Say it to them now, in your own words.)"})
			}
			go goOverArrive(n.Key, n.ID, t, why)
			return fmt.Sprintf("%s %ss over to %s", n.Name, pace, t.label)
		}}
}

func init() { actionDefs = append(actionDefs, goOverAction()) }

// goOverAllowed (2.0.52): on foot only - never someone in a vehicle (theirs or anyone's), following you in their
// car, on a ride, waiting, or fighting.
func goOverAllowed(p Ped, n NPC) bool {
	return !p.Veh && !p.Inpv && !p.Combat && !carFollowing(n.Key) && !inRide(n.ID) && !n.Waiting
}

// resolveGoTarget: P/L/C IDs first, then a person by name, then by description.
func resolveGoTarget(s *Snapshot, n NPC, me Ped, want string) (goTarget, bool) {
	w := strings.TrimSpace(want)
	lw := strings.ToLower(w)
	up := strings.ToUpper(w)
	// (2.1.32) the player by name ("Jason", "the player"): Fabienne's GoOver to Jason found "nobody like Jason around"
	if lw == "player" || lw == "the player" || (playerFirstName() != "" && (strings.EqualFold(w, playerFirstName()) || strings.EqualFold(w, playerName()))) {
		// (2.2.36) the player as a moving target (followed as you move), not the spot you stood on
		return goTarget{ped: "player", label: playerName(), x: s.Player.X, y: s.Player.Y, z: s.Player.Z}, true
	}
	if len(up) >= 2 && up[0] == 'P' && up[1] >= '0' && up[1] <= '9' {
		peopleRefMu.Lock()
		id := peopleRefs[n.ID][up]
		peopleRefMu.Unlock()
		if q, ok := s.ped(id); ok && id != "" {
			return goTarget{ped: id, label: npcName(id), x: q.X, y: q.Y, z: q.Z}, true
		}
	}
	if len(up) >= 2 && up[0] == 'L' && up[1] >= '0' && up[1] <= '9' {
		localMu.Lock()
		l := localThings[n.Key]
		localMu.Unlock()
		if len(l) == 0 {
			l = localThingsFor(s, me)
		}
		for _, t := range l {
			if strings.EqualFold(t.ID, w) {
				return goTarget{label: t.Label, x: t.X, y: t.Y, z: t.Z}, true
			}
		}
	}
	if len(up) >= 2 && up[0] == 'C' && up[1] >= '0' && up[1] <= '9' {
		if v, ok := carByRef(n.Key, w); ok && v.ID != "" {
			return goTarget{label: vehicleName(v.MK), x: v.X, y: v.Y, z: v.Z}, true
		}
	}
	if lw == "" {
		return goTarget{}, false
	}
	if lw == "player" || lw == "you" || strings.EqualFold(lw, playerName()) {
		return goTarget{}, false // ApproachPlayer is for that
	}
	// by name
	for _, q := range s.Peds {
		if q.ID == n.ID || !q.Human {
			continue
		}
		if nm := strings.ToLower(npcName(q.ID)); nm != "" && nm != "someone" && (nm == lw || strings.Contains(lw, nm) || strings.Contains(nm, lw)) {
			return goTarget{ped: q.ID, label: npcName(q.ID), x: q.X, y: q.Y, z: q.Z}, true
		}
	}
	// (2.0.52) a car ("the crashed car", "that truck"): a wrecked / burning / rolled one first when the words say
	// so (where its driver is), else the nearest car
	if carWordRe.MatchString(lw) && !personWordRe.MatchString(lw) {
		wreck := strings.Contains(lw, "crash") || strings.Contains(lw, "wreck") || strings.Contains(lw, "fire") || strings.Contains(lw, "burn") || strings.Contains(lw, "flip") || strings.Contains(lw, "roll")
		if wreck {
			best, bd := Ped{}, math.MaxFloat64
			for _, q := range s.Peds {
				if q.ID != n.ID && q.Veh && (q.Vc || q.Vf || q.Vr || q.Hitv) {
					if d := math.Hypot(q.X-me.X, q.Y-me.Y); d < bd {
						best, bd = q, d
					}
				}
			}
			if best.ID != "" {
				return goTarget{label: "the crashed car", x: best.X, y: best.Y, z: best.Z}, true
			}
		}
		best, bd := VehInfo{}, math.MaxFloat64
		for _, v := range s.Vehs {
			if v.Mine && !strings.Contains(lw, "your") && !strings.Contains(lw, playerName()) {
				continue
			}
			if d := math.Hypot(v.X-me.X, v.Y-me.Y); d < bd {
				best, bd = v, d
			}
		}
		if best.ID != "" {
			return goTarget{label: vehicleName(best.MK), x: best.X, y: best.Y, z: best.Z}, true
		}
	}
	// by description: hurt / down / dead first when the words say so, then man / woman / cop, nearest to them
	hurt := strings.Contains(lw, "hurt") || strings.Contains(lw, "injur") || strings.Contains(lw, "down") || strings.Contains(lw, "ground") ||
		strings.Contains(lw, "bleed") || strings.Contains(lw, "shot") || strings.Contains(lw, "dead") || strings.Contains(lw, "body") || strings.Contains(lw, "lying")
	female := strings.Contains(lw, "woman") || strings.Contains(lw, "girl") || strings.Contains(lw, "lady") || strings.Contains(lw, "her")
	male := !female && (strings.Contains(lw, "man") || strings.Contains(lw, "guy") || strings.Contains(lw, "dude") || strings.Contains(lw, "him"))
	cop := strings.Contains(lw, "cop") || strings.Contains(lw, "police") || strings.Contains(lw, "officer")
	best, bd := Ped{}, math.MaxFloat64
	for _, q := range s.Peds {
		if q.ID == n.ID || !q.Human {
			continue
		}
		if hurt && !(q.Dead || q.Down || q.Ragdoll || q.DS >= 4 || (q.HP > 0 && q.HP < 150)) {
			continue
		}
		if !hurt && q.Dead {
			continue
		}
		if (female && q.Male) || (male && !q.Male) || (cop && !isCopGroup(q.Grp)) {
			continue
		}
		if d := math.Hypot(q.X-me.X, q.Y-me.Y); d < bd {
			best, bd = q, d
		}
	}
	if best.ID != "" {
		return goTarget{ped: best.ID, label: npcName(best.ID), x: best.X, y: best.Y, z: best.Z}, true
	}
	return goTarget{}, false
}

// goOverDetour: a companion is let go of until you get into a car (2.0.53) or are GoOverReturnM from them (or 30 minutes), then follows.
func goOverDetour(n NPC) {
	back := float64(C().GoOverReturnM)
	if back <= 0 {
		back = 200
	}
	stay := 30 * time.Minute
	act("detour", n, "", fmt.Sprintf("%d,%.0f,stay", stay.Milliseconds(), back))
	registerPackage(n.ID, DetourPackage, 40, 0, false, "none", "", "GoOver")
	scheduleRemoval(n.ID, DetourPackage, stay)
	withNPC(n.Key, func(x *NPC) { x.DetourUntil = time.Now().Add(stay) })
	go func(key, id string) {
		for t0 := time.Now(); time.Since(t0) < stay; time.Sleep(2 * time.Second) {
			f := npcSnapshot(key)
			if f.DetourUntil.IsZero() || !(f.Following || f.Guard) {
				return // over (the plugin ended it, or they stopped following)
			}
			s := currentWorld()
			if s == nil {
				continue
			}
			p, ok := s.ped(id)
			if !ok || s.distToPlayer(p) > back {
				endDetour(key, id, fmt.Sprintf("you're more than %.0f m away: following you again", back))
				return
			}
		}
	}(n.Key, n.ID)
}

// goOverArrive: once they're there (2.5 m from a person, 3.5 m from a spot; up to 3 minutes), it's an event
// for them: a memory, and a line only if they'd say one.
func goOverArrive(key, id string, t goTarget, why string) {
	for t0 := time.Now(); time.Since(t0) < 3*time.Minute; time.Sleep(time.Second) {
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(id)
		if !ok || p.Dead || p.Combat || p.Veh {
			return
		}
		tx, ty, reach := t.x, t.y, 3.5
		if t.ped == "player" {
			tx, ty = s.Player.X, s.Player.Y
		} else if t.ped != "" {
			q, ok := s.ped(t.ped)
			if !ok {
				return
			}
			tx, ty, reach = q.X, q.Y, 2.5
		}
		if math.Hypot(p.X-tx, p.Y-ty) > reach {
			continue
		}
		n := npcSnapshot(key)
		state := ""
		if t.ped != "" && t.ped != "player" {
			if q, ok := s.ped(t.ped); ok {
				state = " (" + pedState(q) + ")"
			}
		}
		what := "You went over to " + t.label + state
		if why != "" {
			what += " to " + why
		}
		addMemory(key, what+". You're there now.")
		emitEvent("arrived_at", map[string]any{"target": t.label, "why": why}, id, t.ped, EmitOpts{Text: n.Name + " got to " + t.label, ShortLived: true, Importance: 1})
		docWrite("action", n.Name+" got to "+t.label)
		other := "self"
		if t.ped != "" {
			other = t.ped
		}
		trig := fmt.Sprintf("(You've reached %s%s%s. Now you can see them up close. Say something only if you would right now - to them, or out loud - otherwise answer exactly [QUIET].)", t.label, state, map[bool]string{true: ", where you went to " + why, false: ""}[why != ""])
		if t.ped == "" {
			trig = fmt.Sprintf("(You've reached %s%s. Say something only if you would right now, otherwise answer exactly [QUIET].)", t.label, map[bool]string{true: ", where you went to " + why, false: ""}[why != ""])
		}
		if ci, ok := openIntent(id); ok && ci.Source == "goover" && ci.Target == other && ci.DeliveredAt.IsZero() {
			// (2.2.36) they came to say something: no [QUIET], and it stays owed until it's said
			trig = fmt.Sprintf("(You've reached %s%s. You came over to %s: say it to them now, in your own words.)", t.label, state, why)
			noteIntentTry(id)
		}
		requestSpeak(P2Urgent, "go-over", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, other, trig, 1, ts) })
		return
	}
}
