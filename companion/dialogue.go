package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	busyMu  sync.Mutex
	busy    = map[string]bool{}
	lastNPC string // the last NPC the player talked to
)

func claim(id string) bool {
	busyMu.Lock()
	defer busyMu.Unlock()
	if busy[id] {
		return false
	}
	busy[id] = true
	return true
}

func release(id string) {
	busyMu.Lock()
	delete(busy, id)
	busyMu.Unlock()
}

func actionNames(list []*ActionDef) string {
	var n []string
	for _, a := range list {
		n = append(n, "`"+a.Name+"`")
	}
	return strings.Join(n, ", ")
}

// ---------------------------------------------------------------- who is the player talking to

// lookingAt: the person the camera points at (within 12 m, within ~25°), or "".
func lookingAt(s *Snapshot) string {
	if s == nil {
		return ""
	}
	if s.Player.Aim != "" && s.Player.Aim != noID {
		return s.Player.Aim
	}
	// (1.16.2) Who's in the middle of the screen, by the camera, not by where the character faces:
	// 1) the camera's line of sight hits a person;
	if l := s.Player.Look; l != nil && l.T == 1 && l.D < 20 {
		if p, ok := s.ped(l.ID); ok && p.Human && !p.Dead {
			return p.ID
		}
	}
	// 2) the person whose head is closest to the screen's centre (nearer people win a tie);
	best, bestScore := "", 0.2
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.SX == nil || p.SY == nil || s.distToPlayer(p) > 20 {
			continue
		}
		dx, dy := (*p.SX-0.5)*16/9, *p.SY-0.5
		if sc := math.Hypot(dx, dy) + s.distToPlayer(p)/80; sc < bestScore {
			best, bestScore = p.ID, sc
		}
	}
	if best != "" {
		return best
	}
	// 3) older ViceNet.asi without screen positions: a narrow cone around the camera's direction.
	h := s.Cam.RZ * math.Pi / 180
	fx, fy := -math.Sin(h), math.Cos(h)
	best, bestCos := "", math.Cos(12*math.Pi/180)
	for _, p := range s.Peds {
		if p.Dead || !p.Human || s.distToPlayer(p) > 12 {
			continue
		}
		dx, dy := p.X-s.Cam.X, p.Y-s.Cam.Y
		l := math.Hypot(dx, dy)
		if l < 0.01 {
			continue
		}
		if c := (dx*fx + dy*fy) / l; c > bestCos {
			best, bestCos = p.ID, c
		}
	}
	return best
}

func earshot(s *Snapshot, max int, except string) []Ped {
	if s == nil {
		return nil
	}
	r := speechRadius() // (2.1.90) crouched: fewer people hear you
	var out []Ped
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.ID == except || s.distToPlayer(p) > r || !sameSpace(s, p) || (p.Conv && p.PC != 0) {
			continue
		}
		out = append(out, p)
	}
	// People in a car with the windows up go last (unless the player is looking right at them).
	look := lookingAt(s)
	rank := func(p Ped) float64 {
		d := s.distToPlayer(p)
		if sealedIn(p) && p.ID != look {
			d += 1000
		}
		if otherFloorPlayer(s, p) && p.ID != look {
			d += 500 // (2.0.13) upstairs / downstairs: last
		}
		return d
	}
	sort.Slice(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	if len(out) > max {
		out = out[:max]
	}
	return out
}

func shortProfile(p Ped, s *Snapshot) map[string]any {
	n := npcSnapshot(p.ID)
	g := "man"
	if !p.Male {
		g = "woman"
	}
	tags := []string{}
	if n.Guard {
		tags = append(tags, "HANGING OUT WITH "+strings.ToUpper(playerName())) // (2.1.44) not "bodyguard"
	} else if n.Following {
		tags = append(tags, "COMPANION")
	}
	if n.Police {
		tags = append(tags, "POLICE")
	}
	if inTalk(p.ID) || time.Since(n.LastTalk) < 2*time.Minute {
		tags = append(tags, "ENGAGED")
	}
	if sealedIn(p) {
		tags = append(tags, "IN A CAR, WINDOWS UP")
	} else if p.Veh {
		tags = append(tags, "IN A VEHICLE, WINDOW DOWN")
	}
	return map[string]any{"name": n.Name, "gender": g, "distance_m": math.Round(s.distToPlayer(p)), "doing": pedState(p), "tags": tags,
		"profile": describePersona(n), "interjection": interjectText(n)}
}

func recentDialogueState(max int) []string {
	var out []string
	for _, d := range lastDLines(max) {
		to := ""
		if d.Target != "" {
			to = " (to " + d.Target + ")"
		}
		out = append(out, d.Speaker+to+": "+d.Text)
	}
	return out
}

func lastDLines(max int) []DLine {
	l := dialogueLog()
	if len(l) > max {
		l = l[len(l)-max:]
	}
	return l
}

func lastExchangeText() string {
	dlgMu.Lock()
	sp, tg, at := lastEx.speaker, lastEx.target, lastEx.at
	dlgMu.Unlock()
	if sp == "" || time.Since(at) > 3*time.Minute {
		return "No one has spoken yet."
	}
	if tg == "" {
		return npcName(sp) + " made a general comment."
	}
	return npcName(sp) + " was speaking to " + npcName(tg) + "."
}

var groupLineRe = regexp.MustCompile(`(?i)\b(girls|ladies|guys|fellas|boys|y'?all|you all|you two|you both|both of you|you guys|you girls|everyone|everybody|team|squad)\b`)

// selectTarget: who answers the player's line. The Decisions LLM decides from the line, who the player
// faces, the conversation so far and who is around (SkyrimNet's player_dialogue_target_selector); the
// fallback is a name in the line, then who the player faces, then the ongoing exchange, then the nearest.
func selectTarget(text string) (string, string) {
	s := currentWorld()
	cands := earshot(s, 8, "")
	if len(cands) == 0 {
		return "", "nobody in earshot"
	}
	look := lookingAt(s)
	// Windows up and not looked at: they don't count unless the line names them.
	var open []Ped
	low0 := strings.ToLower(text)
	for _, p := range cands {
		first := strings.ToLower(strings.Fields(npcName(p.ID) + " x")[0])
		if !sealedIn(p) || p.ID == look || (len(first) > 2 && strings.Contains(low0, first)) {
			open = append(open, p)
		}
	}
	if len(open) == 0 {
		return "", "only people in closed cars nearby"
	}
	if len(open) == 1 {
		return open[0].ID, "only one person who can hear"
	}
	// (1.27) the person the player is riding with (or just got out of the car with) is who they talk to, unless the
	// line names somebody else: "Alright, get out, let's go" isn't for a stranger on the sidewalk.
	// (2.1.28) only when it's clearly them: one person in the car with you, the line isn't to a group ("girls",
	// "y'all"), and nobody else is in the conversation or being looked at (the log had every line go to the first
	// passenger: lines for the whole car, a reply to someone else's question, a line to a man outside).
	riders := 0
	for _, p := range open {
		if p.Inpv {
			riders++
		}
	}
	dlgMu.Lock()
	lastSp0, lastAt0 := lastEx.speaker, lastEx.at
	dlgMu.Unlock()
	mateOK := func(mate string) bool {
		if riders > 1 || groupLineRe.MatchString(low0) {
			return false
		}
		if look != "" && look != mate {
			return false
		}
		if lastSp0 != "" && lastSp0 != "player" && lastSp0 != mate && time.Since(lastAt0) < 2*time.Minute {
			for _, p := range open {
				if p.ID == lastSp0 {
					return false // someone else was just talking with the player
				}
			}
		}
		return true
	}
	if mate := rideMate(s, open); mate != "" && !namesSomeoneElse(open, mate, low0) && mateOK(mate) {
		docWrite("decision", fmt.Sprintf("player line %q -> %s answers (riding with them)", text, npcName(mate)))
		return mate, "riding with them"
	}
	// (2.2.21) the last 3 people the player talked with, still in hearing range, come first unless the line names
	// someone else: "so you both want to hang with me?" went to Precious, a stranger he happened to face, not to
	// Amanda and Julie standing right there in the conversation.
	partners, pwhy, pid := partnerTarget(s, open, look, low0)
	if pid != "" {
		docWrite("decision", fmt.Sprintf("player line %q -> %s answers (%s)", text, npcName(pid), pwhy))
		return pid, pwhy
	}
	if len(partners) > 0 {
		open, look = partners, "" // the choice below is between them only
	}
	// Facing someone new decides it: the player turned from whoever they were talking to (the attendant) to
	// the person right next to them and spoke ("Hi, what's your name?"). Unless the line names somebody else,
	// the one they face now is the one they talk to, no matter who the last exchange was with.
	dlgMu.Lock()
	lastSp, lastAt := lastEx.speaker, lastEx.at
	dlgMu.Unlock()
	if look != "" {
		if lp, ok := s.ped(look); ok && s.distToPlayer(lp) <= 12 {
			namesOther := false
			for _, p := range open {
				if p.ID == look {
					continue
				}
				first := strings.ToLower(strings.Fields(npcName(p.ID) + " x")[0])
				if len(first) > 2 && first != "someone" && first != "stranger" && strings.Contains(low0, first) {
					namesOther = true
				}
				// or addresses someone else by their role ("officer", "bartender")
				on := npcSnapshot(p.ID)
				if on.Police && (strings.Contains(low0, "officer") || strings.Contains(low0, "cop") || strings.Contains(low0, "police")) {
					namesOther = true
				}
				if w := strings.ToLower(strings.Fields(on.Occupation + " x")[0]); len(w) > 4 && strings.Contains(low0, w) {
					namesOther = true
				}
			}
			if !namesOther {
				why := "facing them (close)"
				if lastSp != "" && lastSp != "player" && lastSp != look && time.Since(lastAt) < 3*time.Minute {
					why = "turned to face someone new"
				}
				docWrite("decision", fmt.Sprintf("player line %q -> %s answers (%s)", text, npcName(look), why))
				return look, why
			}
		}
	}
	if decisionsUsable() || roleUsable("meta") {
		state := map[string]any{"player_line": playerName() + ": " + text, "location": describeLocation(s.Player.X, s.Player.Y, s.Player.Interior),
			"recent_dialogue": recentDialogueState(10), "last_exchange": lastExchangeText()}
		if look != "" {
			if p, ok := s.ped(look); ok {
				state["looking_at"] = fmt.Sprintf("%s is facing %s (%.0f m away), marked [LOOKED AT] in nearby.", playerName(), npcName(look), s.distToPlayer(p))
			}
		} else {
			state["looking_at"] = playerName() + " is not facing anyone in particular."
		}
		nearby := map[string]any{}
		crit := map[string]string{}
		keys := map[string]string{}
		for i, p := range open {
			k := fmt.Sprintf("s%d", i+1)
			prof := shortProfile(p, s)
			if p.ID == look {
				prof["tags"] = append(prof["tags"].([]string), "LOOKED AT")
			}
			if (p.ID == lastSp && time.Since(lastAt) < 2*time.Minute) || len(partners) > 0 {
				prof["tags"] = append(prof["tags"].([]string), "TALKING WITH THE PLAYER")
			}
			nearby[k] = prof
			crit[k] = fmt.Sprintf("%s is speaking to %s, who answers %s", playerName(), prof["name"], playerName())
			keys[k] = p.ID
		}
		state["nearby"] = nearby
		choice, err := decideOrMeta("target", state, DecisionQuestion{Type: "choice", Criteria: crit,
			Instructions: renderPrompt("decision_player_target.tmpl", map[string]any{"Player": playerName()})}, "player target")
		if err == nil {
			if id, ok := keys[choice]; ok {
				docWrite("decision", fmt.Sprintf("player line %q -> %s answers (decisions LLM)", text, npcName(id)))
				return id, "decisions LLM"
			}
		}
	}
	// Fallback heuristics.
	low := strings.ToLower(text)
	for _, p := range open {
		n := npcSnapshot(p.ID)
		first := strings.ToLower(strings.Fields(n.Name + " x")[0])
		if len(first) > 2 && strings.Contains(low, first) {
			return p.ID, "name in the line"
		}
		if n.Police && (strings.Contains(low, "officer") || strings.Contains(low, "cop")) {
			return p.ID, "role in the line"
		}
	}
	if look != "" {
		return look, "facing them"
	}
	// unclear: the one you look at (above), else the nearest
	return open[0].ID, "nearest"
}

// ---------------------------------------------------------------- the player says something

// playerSays: the player said something (typed or spoken). target "" = ViceNet decides who answers.
func playerSays(target, text, source string) {
	setPlayerLineAt()
	if !noteCalmOrder(text) { // (2.1.32) "relax, we're good now": companions stop fighting at once
		notePlayerOrder(text) // (2.1.28) an explicit "attack him" for AttackTarget
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	stealthOrder(text)               // (2.2.31) "keep quiet" / "talk normally"
	offersOnPlayerLine(target, text) // (2.2.29) an answer to something asked, or a question that may lead to one
	if formationCommand(text) {      // (2.0.19) /formation wedge, /pace walk
		return
	}
	if carCommand(text) { // (2.0.6) /windows down, /lights on... (any seat)
		return
	}
	// (2.1.35) the player finished a line: the voice line playing stops now, everything waiting is dropped, and
	// nothing else is made or said until the one they spoke to has answered (who that is is worked out below)
	cutForPlayer("", true)
	go func() {
		held := true
		defer func() {
			if held {
				replyDone()
			}
		}()
		getOutCommand(target, text) // (2.0.49) "get out, we're here": out of the car and on foot, for sure
		how := "chosen in the menu"
		if target == groupTarget {
			groupLineAt.Store(time.Now().UnixMilli()) // (2.1.90) for the crouched-quiet check
			replyDone()                               // to the group: whoever of them answers
			held = false
			if sayToGroup(text, source) {
				return
			}
			target = "" // nobody of the group is here any more: whoever fits
		}
		if target == "" || target == noID {
			target, how = selectTarget(text)
		}
		replyToID.Store(target) // (2.1.35) only they may speak until they've answered
		if target == "" {
			showSubtitle(playerName(), text, 0)
			addDialogue("player", "", text, source, false, "")
			notify("Nobody close enough heard you. Walk up to someone.")
			return
		}
		markPlayerTalk(target) // (2.0.31) their bio is never held back by the bio budget
		heard := text
		if cmd, ok := parseCommand(target, text); ok {
			if cmd == "" {
				return
			}
			heard = cmd
		} else {
			showSubtitle(playerName(), text, 0)
		}
		heard, whisper := splitWhisper(heard)
		trigger := fmt.Sprintf("%s says to you: \"%s\"", playerName(), heard)
		if whisper {
			trigger = fmt.Sprintf("%s whispers to you: \"%s\". Answer quietly.", playerName(), heard)
		}
		trigger += provokeNote(target, heard) // (2.1.51) threatened or insulted: they don't let it slide
		speakerLabel := playerName()
		if playerHidden() {
			// hidden: the unaware hear a voice from nowhere; someone who can see the player answers first
			ans, trig := hiddenSpeech(currentWorld(), target, heard, whisper)
			if ans == "" {
				addDialogue("player", "", heard, source, false, "hidden")
				return
			}
			target, trigger, how = ans, trig, how+", hidden"
			if !awareOfPlayer(target) {
				speakerLabel = unseenPlayerLabel(target)
			}
		} else {
			noteVoiceHeard([]string{target})
		}
		busyMu.Lock()
		lastNPC = target
		busyMu.Unlock()
		if how == "chosen in the menu" {
			pickedTalk.Store(target, time.Now()) // (2.0.0) picked by hand: they answer even from further off
			if w := currentWorld(); w != nil {
				if p, ok := w.ped(target); !ok {
					notify(npcName(target) + " is too far away to hear you")
					return
				} else if d := w.distToPlayer(p); d > nearbyR()+3 {
					trigger += fmt.Sprintf(" (%s called this after you from about %.0f m away.)", playerName(), d)
				}
			}
		}
		addDialogue("player", target, heard, source, false, map[bool]string{true: "whisper", false: ""}[whisper])
		notePlayerSpokeTo(target) // (2.1.64)
		publish("player", playerName()+" → "+npcName(target), heard, map[string]string{"why": how})
		docWrite("target", fmt.Sprintf("%q is for %s (%s)", text, npcName(target), how))
		histLine := heard
		if whisper && !awareOfPlayer(target) {
			histLine = "(whispering, too quiet to make out)"
		}
		addHistory(target, speakerLabel, histLine)
		if histLine == heard {
			notePlayerSaid(target, heard) // (2.0.16) what the player tells them about themselves
		}
		sendCmd("ACT", "keep", target, noID, "") // don't despawn while we talk
		// The reply first: the character profile (a big, slow AI call) is written after it, in the background.
		tg := target
		replyToID.Store(tg)
		held = false // released once their reply is out (below), not when this goroutine ends
		// (2.1.50) said to more than one person ("Hi Johnathan and Frederick", "you two"): each of them answers,
		// in turn, after the first
		others := extraAddressees(text, tg)
		if len(others) > 0 {
			var names []string
			for _, o := range others {
				names = append(names, npcName(o))
			}
			docWrite("target", fmt.Sprintf("%q is also for %s", text, strings.Join(names, ", ")))
		}
		since := time.Now()
		requestSpeak(P0Player, "", heard, 0, func(t *SpeechTurn) {
			runPlayerReply(tg, trigger, heard, t) // (2.2.40) tracked until answered; once more if it failed for a passing reason
			replyDone()                           // (2.1.35) their answer is queued first: the others may talk again
			ensureBio(tg)
		})
		for _, o := range others {
			addHistory(o, speakerLabel, histLine)
			sendCmd("ACT", "keep", o, noID, "")
		}
		if len(others) > 0 { // (2.1.53) one after another, each hearing the answers before theirs
			var all []string
			for _, o := range append([]string{tg}, others...) {
				all = append(all, npcName(o))
			}
			answerInTurn(tg, others, playerName()+" says to "+strings.Join(all, ", ")+" (you among them)", heard, since)
		}
	}()
}

// extraAddressees (2.1.50): the other people a line is said to, besides first: everyone it names ("Hi
// Johnathan and Frederick"), and when it speaks to several at once ("you two", "guys", "everyone"), the decisions
// model picks who, among the people who can hear it. At most 4 more.
func extraAddressees(text, first string) []string {
	s := currentWorld()
	if s == nil || first == "" {
		return nil
	}
	low := strings.ToLower(text)
	var open []Ped
	for _, p := range s.Peds {
		if p.ID == first || p.Dead || !p.Human || unconscious(p) || s.distToPlayer(p) > nearbyR() || sealedIn(p) {
			continue
		}
		open = append(open, p)
	}
	if len(open) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if !seen[id] && len(out) < 4 {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, p := range open {
		name := npcName(p.ID)
		first := strings.ToLower(strings.Fields(name + " x")[0])
		if len(first) > 2 && first != "someone" && first != "stranger" && regexp.MustCompile(`\b`+regexp.QuoteMeta(first)+`\b`).MatchString(low) {
			add(p.ID)
		}
	}
	if len(out) > 0 || !groupLineRe.MatchString(low) || !(decisionsUsable() || roleUsable("meta")) {
		return out
	}
	// to several at once without names: who, besides the first? (2.1.53) Not just anyone near you: only people
	// already in it with you (your companions, the first one's company, anyone who's talked with you in the last
	// 3 minutes). Names come first, always (above).
	inIt := map[string]bool{}
	for _, d := range lastDLines(40) {
		if time.Since(d.Time) > 3*time.Minute {
			continue
		}
		if d.TargetID == "player" {
			inIt[d.SpeakerID] = true
		}
		if d.SpeakerID == "player" && d.TargetID != "" {
			inIt[d.TargetID] = true
		}
	}
	var close2 []Ped
	for _, p := range open {
		if p.Follower || p.Guard || inIt[p.ID] || isTogether(p.ID, first) {
			close2 = append(close2, p)
		}
	}
	open = close2
	if len(open) == 0 {
		return out
	}
	state := map[string]any{"player_line": playerName() + ": " + text, "answering_first": npcName(first), "recent_dialogue": recentDialogueState(6)}
	nearby := map[string]any{}
	crit := map[string]string{"none": "the line is only for " + npcName(first)}
	keys := map[string][]string{}
	var all []string
	for i, p := range open {
		if i >= 6 {
			break
		}
		k := fmt.Sprintf("s%d", i+1)
		nearby[k] = shortProfile(p, s)
		crit[k] = "the line is for " + npcName(first) + " and " + npcName(p.ID)
		keys[k] = []string{p.ID}
		all = append(all, p.ID)
	}
	if len(all) > 1 {
		crit["all"] = "the line is for everyone listed in nearby (they're all part of it)"
		keys["all"] = all
	}
	state["nearby"] = nearby
	choice, err := decideOrMeta("target_more", state, DecisionQuestion{Type: "choice", Criteria: crit,
		Instructions: "Who else is " + playerName() + " speaking to with this line, besides " + npcName(first) + "? Pick the option that fits: words like \"you two\", \"guys\", \"everyone\" mean several people."}, "player line, more listeners")
	if err == nil {
		for _, id := range keys[choice] {
			add(id)
		}
	}
	return out
}

// npcRespond: speaker answers target ("player" or an NPC id) after trigger. chain counts follow-ups.
func npcRespond(speaker, target, trigger string, chain int) {
	npcRespondT(speaker, target, trigger, chain, nil)
}

// npcRespondT: the same within a speech turn (turns.go): the line is dropped if a higher priority replaced it.
func npcRespondT(speaker, target, trigger string, chain int, turn *SpeechTurn) {
	// (2.2.39) an unsolicited line: who it's said to is chosen (recipient.go), never the player by default
	autoPref, autoSubj, auto := parseAutoRecipient(target)
	var route *routeRec
	if auto {
		t, rec := chooseRecipient(currentWorld(), speaker, autoPref, autoSubj, trigger)
		if t == "" {
			keepRoute(rec)
			talkRouteNote(fmt.Sprintf("%s's line wasn't said: %s", npcName(speaker), firstNonEmpty(rec.FallbackWhy, rec.Reason)))
			return
		}
		target, route = t, &rec
	} else if target != "" && target != "player" && target != "self" && target != "phone" && target != noID {
		route = &routeRec{Time: time.Now(), Speaker: speaker, SpeakerName: npcName(speaker), Requested: target, Final: target, Reason: "directed", Responder: target, Line: truncate(trigger, 100)}
	}
	tr := beginTrace(speaker, target, trigger) // (2.2.28) timed stage by stage
	defer tr.finish()
	noteTalkRequest(speaker)              // (2.1.95) one line per thing that happens: the mood reaction waits for this
	if visitorHolding(speaker, trigger) { // (2.1.50) their first words to you are why they came
		docWrite("visit", npcName(speaker)+": held back a line before their arrival line")
		return
	}
	// (1.23) guardrail: animals never talk
	if w := currentWorld(); w != nil {
		if p, ok := w.ped(speaker); ok && !p.Human {
			return
		}
	}
	if isAnimalModel(npcSnapshot(speaker).ModelName) {
		return
	}
	// (2.1.90) you're crouched: your companions keep quiet unless they're answering you
	if crouchSilenced(speaker, target, chain) {
		docWrite("stealth", npcName(speaker)+" kept quiet (you're crouched): "+truncate(trigger, 60))
		return
	}
	// (1.27) guardrail: nobody answers themselves (a reaction to their own line or shout, a trigger built from it)
	if speaker == target || answersOwnLine(speaker, trigger) {
		docWrite("decision", npcName(speaker)+" would have answered their own line: skipped")
		return
	}
	// (2.0.66) in a fight, no dialogue model: the player's words get a fight reaction (combat model), everything
	// else (NPC-to-NPC replies, scenes, chatter) is dropped until the fight is over for them
	if combatSkipsDialogue(speaker) {
		whyNoLine(speaker, target, chain, "in a fight")
		if chain == 0 && target == "player" {
			if w := currentWorld(); w != nil {
				if p, ok := w.ped(speaker); ok {
					combatReact(w, p, combatStateText(speaker), stripTriggerQuote(trigger))
				}
			}
		} else {
			docWrite("combat", npcName(speaker)+" is in a fight: no dialogue line ("+truncate(trigger, 60)+")")
		}
		return
	}
	if talkUrgent(speaker) {
		ensureQuickBio(speaker, 0) // (1.16.2) in a fight nobody waits: quick lines first
	} else if chain == 0 && target == "player" {
		ensureQuickBio(speaker, 900*time.Millisecond) // (2.2.17) your reply doesn't wait 2.5 s for a bio
	} else {
		ensureQuickBio(speaker, 2500*time.Millisecond) // (1.15) who they are, before they open their mouth
	}
	// Someone talking to the player gets to answer once they're free (e.g. after a Game Master line),
	// instead of the player's line being lost.
	asked := strings.HasSuffix(trigger, questionMark) // (2.2.6) someone asked them something: they answer
	got := claim(speaker)
	for i := 0; !got && asked && !(chain == 0 && target == "player") && i < 16; i++ { // (2.2.17) your reply goes ahead at once
		time.Sleep(250 * time.Millisecond)
		got = claim(speaker)
	}
	if got {
		defer release(speaker)
	} else if !(chain == 0 && target == "player") {
		if asked {
			docWrite("decision", npcName(speaker)+" was asked something but stayed busy (4 s): no answer")
		}
		return
	}
	// (1.8) the player is never ignored: if the NPC is still busy (a Game Master scene, a reaction) after
	// 1.5 s, the answer to the player goes ahead anyway; the scene stops at its next line
	s := currentWorld()
	if s == nil {
		whyNoLine(speaker, target, chain, "no game snapshot")
		return
	}
	p, ok := s.ped(speaker)
	if !ok || p.Dead {
		whyNoLine(speaker, target, chain, "not there")
		return
	}
	// only NPCs near the player make AI lines (no API calls, no voices from down the block)
	if s.distToPlayer(p) > nearbyR()+3 && !(chain == 0 && target == "player" && pickedRecently(speaker)) {
		docWrite("turn", fmt.Sprintf("%s is %.0f m away (nearby is %.0f m): no line", npcName(speaker), s.distToPlayer(p), nearbyR()))
		whyNoLine(speaker, target, chain, "too far away")
		return
	}
	n := npcSnapshot(speaker)
	c := C()
	// (2.0.6) down and barely conscious: no words, only a groan (no AI call)
	if unconscious(p) {
		g := groanLine()
		addHistory(speaker, n.Name, g)
		publish("speech", n.Name, g, map[string]any{"unconscious": true})
		// (2.1.31) not voiced any more (a text-to-speech call for a groan was expensive): the feed shows it, that's all
		return
	}
	if chain == 0 && target == "player" {
		bridgeLine(n, p, s) // (1.16) a real game line while the AI reply is made
	}
	var acts []*ActionDef
	if c.ActionsEnabled {
		acts = actionsForTarget(eligibleActions(s, n), speaker, target)
	}
	embedded := c.EmbeddedActions && len(acts) > 0
	// (2.2.6) the game's combat or flee flag counts only with a threat they can see or hear: Brooks Beck, still
	// flagged after running from a fight, answered Valerie without turning to her (no facing in a "fight")
	threat := threatPerceived(s, p)
	combat := (p.Combat && threat) || p.Shoot || (p.Flee && threat) || s.Player.Shooting || (n.Police && s.Player.Wanted > 0)
	if downedAwake(p) {
		combat = true // (2.2.11) down and in agony: the combat model's short, raw lines (cut off if they die)
	}
	onPhone := target == "phone"
	selfTalk := target == "self" || onPhone
	targetName := npcName(target)
	if onPhone {
		targetName = "the person on the other end of your phone call"
	} else if selfTalk {
		targetName = "yourself"
	} else if target == "player" && !awareOfPlayer(speaker) {
		targetName = unseenPlayerLabel(speaker)
	}
	// (2.2.35) someone they don't know by name: the prompt doesn't hand them the name (it came out of their mouth,
	// then the guardrail turned it into "that woman"); they talk to them as "you"
	targetNameKnown := true
	if target != "player" && target != "" && !selfTalk && !knowsNameOf(speaker, target) {
		if tn := npcSnapshot(target); tn.Key != "" {
			targetNameKnown = false
			targetName = map[bool]string{true: "a man", false: "a woman"}[tn.Male] + " whose name you don't know (talk to them as \"you\": never by a name, a label like \"that woman\", or their job)"
		}
	}
	// SkyrimNet's conversation package: out of combat, the speaker stops, faces and briefly follows who
	// they talk to (and an NPC listener does the same); removed after enough idle time.
	if selfTalk || inRide(speaker) || inRide(target) || (target == "player" && visitorWalking(speaker)) {
		// (2.2.21) a visitor still walking over calls out on the way: no stop, no turn (Vanessa went back and
		// forth between facing you and walking on)
		// muttering to themselves, or a ride going on (the driver at the wheel, a passenger on the way to the car):
		// they keep doing what they do
	} else if !combat {
		if target != "player" {
			applyTalkPackage(target, speaker) // the listener stops for them
		}
		if !p.Veh && !(walksWith(speaker, target) && p.Mv != "" && p.Mv != "still") { // (2.1.78) always turned to who they talk to (also when they're together and nobody walks); (2.2.4) not when they're walking on together
			ft := target
			if ft == "player" {
				ft = noID
			}
			sendCmd("ACT", "face", speaker, ft, "")
		}
		// (2.1.78) over to them first, then the line; (2.2.36) a walk that failed isn't being there: a line meant face
		// to face isn't said from across the street (one they came to say stays owed and is tried again)
		if r := walkOverToTalk(speaker, target); r != apInRange && r != apArrived && r != apNA {
			if w := currentWorld(); w != nil {
				if q, ok := w.ped(speaker); ok {
					far := 0.0
					if target == "player" {
						far = w.distToPlayer(q)
					} else if t, ok := w.ped(target); ok {
						far = math.Hypot(q.X-t.X, q.Y-t.Y)
					}
					if far > 12 {
						docWrite("turn", fmt.Sprintf("%s couldn't get over to %s (%s, %.0f m off): the line isn't said from there", n.Name, npcName(target), r, far))
						whyNoLine(speaker, target, chain, "couldn't get over to you")
						return
					}
				}
			}
		}
		applyTalkPackage(speaker, target)
		go keepFacing(speaker, target) // (2.2.4) they look at each other for the whole line
		// (2.2.26) a companion talking with someone else keeps their talk hold for 45 s from every line (the follow
		// waits); someone talking to a companion holds them too (they turn to them, and stay); a companion talking
		// to you again ends it
		if target != "player" && isCompanionID(speaker) {
			sendCmd("ACT", "talk_hold", speaker, target, "45")
		}
		if target != "player" && isCompanionID(target) && !isCompanionID(speaker) {
			sendCmd("ACT", "talk_hold", target, speaker, "45")
		}
		if target == "player" && isCompanionID(speaker) {
			sendCmd("ACT", "talk_hold", speaker, noID, "0")
		}
	} else if target == "player" {
		sendCmd("ACT", "face", speaker, noID, "")
	}
	scene, at := sceneDescription()
	if scene != "" && time.Since(at) > 3*time.Minute {
		scene = ""
	}
	items := itemsWithParts(n) // a gun with what is on it
	if items == "" {
		items = "nothing much"
	}
	var recalled []Recalled
	if !combat {
		recalled = recallMemories(speaker, trigger, c.MemoryMaxRecall) // (1.16.2) skipped in a fight: quick lines
	}
	lately := latelyFor(speaker, recalled, 2) // (2.1.12) also in a fight; (2.1.24) 2, as background
	data := map[string]any{
		"NpcID": speaker, "Name": n.Name, "TargetName": targetName, "TargetNameKnown": targetNameKnown, "TargetID": target, "IsMan": n.Male, "IsWoman": !n.Male,
		"Job": jobForPrompt(n),                                                                                                 // (2.2.28) their role now before the bio's occupation
		"Bio": bioTextFor(n, trigger), "Police": n.Police, "Combat": combat, "PersistentMemories": persistentMemories(speaker), // (2.1.58) rotated
		"Items": items, "Cash": p.Cash, "Bucked": n.Bucked, "PlayerItems": strings.Join(c.PlayerItems, ", "),
		"World": worldContext(s), "Scene": scene, "Nearby": nearbyText(s, speaker, 6),
		"Events": eventLines(fsFoldEvents(speaker, recentEvents(speaker, 6))), "Since": sinceLastSpoke(speaker, 5), "Recalled": recalled, "Lately": lately,
		"Location": locationOf(speaker).Text(), "Group": n.Group, "GroupMeaning": groupText(n.Group), "Relations": relationText(speaker),
		"Identity": strings.TrimSpace(identityText(n) + "\n" + workplaceNote(n)), "SpeechStyle": speechStyleFor(n, speaker), "Manner": mannerFor(n, speaker), "PlayerBio": playerBioFor(speaker), "PhoneNumbers": numbersText(n), "FriendOfFriend": friendOfFriendNote(n), "TalkStyle": talkStyle(n), "TraitsLens": traitsLens(n, 12), "Happenings": happeningsFor(speaker, 2*time.Minute), "Shelter": weatherShelter(p), "SceneItems": sceneItemsFor(speaker), "LocalThings": localThingsText(speaker), "PluginContext": promptExtras(n, speaker, target),
		"Packages": packageText(speaker), "Trigger": trigger, "Knowledge": knowledgeFor(speaker, trigger+" "+scene), "Emotes": c.Emotes, "EmbeddedActions": embedded,
		"Actions": "", "ActionNames": "", "SpeechTurn": turn.vars(), "FightSides": fightSides(s, speaker),
		"ThoughtsOn": thoughtRoll(), "RecentThoughts": thoughtsText(speaker, thoughtsKept()), "SelfNow": selfNow(p) + map[bool]string{true: "; waiting here for " + playerName() + " (they told you to wait; ComeAlong when they call you or come back)", false: ""}[n.Waiting] + detourNote(n) + companionNote(n),
		"Familiarity": familiarityText(speaker, target), "PlaceMood": placeMood(p), "TalkingToSelf": selfTalk && !onPhone, "OnPhone": onPhone,
		"Today": todayText(s), "Usual": scheduleText(n, s), "Unfamiliar": unfamiliarText(n, p), "TargetPublic": targetPublicText(speaker, target), "CarsAround": carsAroundText(speaker),
	}
	if !c.Thoughts {
		data["RecentThoughts"] = []string{}
	}
	{ // (2.1.29) names of people they don't know become their look; where the people in what just happened are now
		evs := recentEvents(speaker, 6)
		var actors []string
		for _, e := range evs {
			actors = append(actors, e.Actors...)
		}
		mask := npcNameMasker(s, speaker, actors...)
		maskNPCNamesIn(data, mask, "Events", "Happenings")
		if v, ok := data["Since"].(string); ok {
			data["Since"] = maskSpeakerLabels(v, mask)
		}
		if v, ok := data["Trigger"].(string); ok {
			data["Trigger"] = maskOutsideQuotes(v, mask)
		}
		if combat { // (2.1.31) the facts of the fight, so the line doesn't invent who started it
			if f := combatFacts(s, speaker); f != "" {
				if pc, ok := data["PluginContext"].([]string); ok {
					data["PluginContext"] = append(pc, "Facts of your fight: "+f)
				}
			}
		}
		if note := eventPresenceNote(s, speaker, evs, mask); note != "" {
			if pc, ok := data["PluginContext"].([]string); ok {
				data["PluginContext"] = append(pc, note)
			}
		}
		if pc, ok := data["PluginContext"].([]string); ok { // (2.1.32) he or she, for everyone in the prompt
			data["PluginContext"] = append(pc, pronounNote(s, speaker, append(actors, target), mask))
		}
		if pc, ok := data["PluginContext"].([]string); ok && speaker != "player" { // (2.1.45) nobody talked about behind their back in front of them
			if note := earshotNote(s, []string{speaker}, target); note != "" {
				data["PluginContext"] = append(pc, note)
			}
		}
	}
	if pc, ok := data["PluginContext"].([]string); ok { // (2.0.10) how they like to be talked to, rapport, contact
		data["PluginContext"] = append(pc, rapportNote(n, speaker, target, trigger)...)
		if in := npcIntroNote(speaker, target); in != "" { // (2.2.35)
			data["PluginContext"] = append(data["PluginContext"].([]string), in)
		}
	}
	// (2.2.39) who's here, with what's theirs (A1, A2...): a rifle on a companion's back is hers; an unsolicited
	// line may say who it's for ("TO: A2")
	var refs []actorRef
	if !selfTalk && speaker != "player" {
		refs = buildActorRefs(s, speaker, target, autoSubj)
		if note := actorRefsNote(refs, target, auto); note != "" {
			if pc, ok := data["PluginContext"].([]string); ok {
				data["PluginContext"] = append(pc, note)
			}
		}
	}
	if speaker != "" && speaker != "player" { // (2.1.41) the rest of the prompt too: fight facts, notes, who's
		// around and who they're talking to. A stranger's name (an enemy, a cop, someone across the street)
		// becomes their look everywhere, not only in the events (2.1.29); words someone said stay as heard.
		m2 := npcNameMasker(s, speaker, target)
		if pc, ok := data["PluginContext"].([]string); ok {
			cp := make([]string, len(pc))
			for i, t := range pc {
				cp[i] = maskOutsideQuotes(t, m2)
			}
			data["PluginContext"] = cp
		}
		for _, k := range []string{"FightSides", "Nearby", "TargetName", "Lately", "Relations"} {
			if v, ok := data[k].(string); ok {
				data[k] = maskOutsideQuotes(v, m2)
			}
		}
	}
	// (2.2.37) the context compiler: the compact, budgeted dynamic part and the relevant actions only
	var ctxRep *ctxReport
	if c.CtxOptimize && !legacyDialogueCustomized() {
		ctxRep = compileDialogueContext(n, s, speaker, target, trigger, combat, selfTalk, data, acts)
		data["Compact"] = true
		if c.CtxDebug {
			ctxRep.Prompt = msgsText(dialogueMessages(n, data))
			legacy := map[string]any{}
			for k, v := range data {
				legacy[k] = v
			}
			legacy["Compact"] = false
			if embedded {
				legacy["Actions"], legacy["ActionNames"], legacy["EmbeddedActions"] = actionListText(acts, speaker), actionNames(acts), true
			}
			ctxRep.LegacyPrompt = msgsText(dialogueMessages(n, legacy))
			ctxRep.LegacyTokens = estTokens(ctxRep.LegacyPrompt)
		}
		keepCtxReport(ctxRep)
		pendingCtx.Store(n.Name, ctxRep)
	} else if embedded {
		data["Actions"] = actionListText(acts, speaker)
		data["ActionNames"] = actionNames(acts)
	}
	role := "default"
	if combat && !(n.Following || n.Guard || p.Follower || p.Guard) {
		role = "combat" // (2.0.34) companions keep their usual model in a fight: they know you, and say new things
	}
	// (2.2.17) streamed: the line is spoken the moment it's written (the reply puts TONE and the line first);
	// the thought, emote, action and vibe after it are read once the rest has arrived
	tr.mark("prompt_built")
	thinking(speaker, true)
	type streamRes struct {
		text string
		err  error
	}
	earlyCh, fullCh := make(chan string, 1), make(chan streamRes, 1)
	go func() {
		sent := false
		t, e := chatStream(role, withLang(maskPlayerName(speaker, dialogueMessages(n, data))), n.Name, func(sofar string) {
			if !sent {
				if early, ok := lineReady(sofar); ok {
					sent = true
					earlyCh <- early
				}
			}
		})
		fullCh <- streamRes{t, e}
	}()
	var reply string
	var fullRes *streamRes
	select {
	case reply = <-earlyCh:
	case r := <-fullCh:
		fullRes = &r
	}
	thinking(speaker, false)
	tr.mark("first_words")
	waitFull := func() streamRes {
		if fullRes == nil {
			r := <-fullCh
			fullRes = &r
		}
		return *fullRes
	}
	if fullRes != nil {
		if fullRes.err != nil {
			if !errors.Is(fullRes.err, errAIOff) && !errors.Is(fullRes.err, errGameIdle) {
				notify("ViceNet AI error: " + truncate(fullRes.err.Error(), 160))
			}
			publish("system", "", "AI error: "+fullRes.err.Error(), nil)
			whyNoLine(speaker, target, chain, "an AI error")
			return
		}
		reply = fullRes.text
	}
	streamedEarly := fullRes == nil
	reasked := false
	if turn.Cancelled() {
		docWrite("turn", n.Name+"'s line was replaced by a more urgent one before it was spoken")
		whyNoLine(speaker, target, chain, "replaced by a more urgent line")
		return
	}
	reply, toRef := splitTo(reply) // (2.2.39) who an unsolicited line is for, when the model chose
	if auto && toRef != "" {
		if id, ok := resolveRef(refs, toRef, s, speaker); ok && id != target {
			prevT := target
			target = id
			targetName, targetNameKnown = actorName(speaker, id, s)
			if !targetNameKnown {
				targetName = map[bool]string{true: "a man", false: "a woman"}[npcSnapshot(id).Male] + " whose name you don't know"
			}
			if route != nil {
				route.AIPicked = toRef
				route.Final, route.FinalName, route.NameKnown = id, targetName, targetNameKnown
				route.Reason = "the speaker chose them (" + toRef + ")"
				route.Responder = map[bool]string{true: "", false: id}[id == "player"]
			}
			// turned to the new one (never out of a seat, a lean or furniture; not in a fight or a car)
			if !combat && !p.Veh && !seatedOrBusy(p) {
				ft := id
				if ft == "player" {
					ft = noID
				}
				sendCmd("ACT", "face", speaker, ft, "")
				go keepFacing(speaker, id)
			}
			if prevT != "player" && isCompanionID(prevT) && !isCompanionID(speaker) {
				sendCmd("ACT", "talk_hold", prevT, noID, "0")
			}
			if id != "player" && isCompanionID(id) && !isCompanionID(speaker) {
				sendCmd("ACT", "talk_hold", id, speaker, "45")
			}
		} else if !ok {
			docWrite("decision", fmt.Sprintf("%s's line named %s, who isn't there: kept for %s", n.Name, toRef, npcNameOrPlayer(target)))
		}
	}
	if route != nil {
		route.Line = truncate(trigger, 100)
		if route.FinalName == "" {
			route.FinalName, route.NameKnown = actorName(speaker, route.Final, s)
		}
		keepRoute(*route)
	}
	reply, thought := splitThought(reply)
	thought = maskUnknownNames(speaker, thought) // (2.2.13) their thoughts can't use a name they don't know either
	reply, vibe, hasVibe := splitVibe(reply)     // (2.0.10) how the player's line landed (never spoken)
	reply, tone := splitTone(reply)
	reply, emote := splitEmote(reply)
	speech, action, params := splitAction(reply)
	if !embedded {
		action, params = "", nil
	}
	// finishRest (2.2.17): the parts after the line, from the whole reply (once it's in), unless the line was
	// asked for again (then they belong to a line that isn't said)
	finishRest := func() {
		if !streamedEarly || reasked {
			return
		}
		streamedEarly = false
		r := waitFull()
		if r.err != nil || r.text == "" {
			return
		}
		rest, _ := splitTo(r.text)
		rest, th := splitThought(rest)
		if thought == "" {
			thought = maskUnknownNames(speaker, th)
		}
		rest, v, hv := splitVibe(rest)
		if !hasVibe {
			vibe, hasVibe = v, hv
		}
		rest, _ = splitTone(rest)
		rest, em := splitEmote(rest)
		if emote == "" {
			emote = em
		}
		_, a, pa := splitAction(rest)
		if embedded && action == "" {
			action, params = a, pa
		}
	}
	if strings.Contains(strings.ToUpper(speech), "[QUIET]") { // (2.0.50) chose to say nothing (GoOver's arrival)
		speech = ""
	}
	if (speech == "" || strings.EqualFold(strings.Trim(speech, " .!*"), "nothing")) && asked && !turn.Cancelled() {
		// (2.2.6) asked a question: silence isn't an answer. Once more, told so.
		msgs := dialogueMessages(n, data)
		msgs = append(msgs, Msg{Role: "assistant", Content: firstNonEmpty(reply, "NOTHING")}, Msg{Role: "user", Content: "They asked you a question. Answer it, in character and in a few words (same format). \"I don't know\", a dodge or a refusal is an answer too; saying nothing is not."})
		if again, err := chat(role, withLang(maskPlayerName(speaker, msgs)), n.Name); err == nil {
			again, _ = splitThought(again)
			again, _, _ = splitVibe(again)
			again, t2 := splitTone(again)
			again, _ = splitEmote(again)
			s2, _, _ := splitAction(again)
			s2 = strings.TrimSpace(s2)
			if s2 != "" && !strings.EqualFold(strings.Trim(s2, " .!*"), "nothing") && !strings.Contains(strings.ToUpper(s2), "[QUIET]") {
				speech, tone, reasked = s2, firstNonEmpty(t2, tone), true
				docWrite("decision", n.Name+" was asked a question and said nothing: asked again, answered")
			}
		}
	}
	if speech == "" {
		finishRest()
		keepThought(speaker, thought, "", target) // thought it, said nothing
		whyNoLine(speaker, target, chain, "chose to say nothing")
		return
	}
	// (1.23) guardrail: no repeating themselves or what was just said around them
	if prev := repeatOf(n, speaker, speech); prev != "" && combat {
		// (2.0.34) mid-fight there's no time to ask again: a repeated line just isn't said
		docWrite("guardrail", n.Name+" would have repeated (in a fight): "+speech)
		whyNoLine(speaker, target, chain, "a guardrail dropped it")
		finishRest()
		keepThought(speaker, thought, "", target)
		if embedded && action != "" {
			runActionLLM(s, n, action, params)
		}
		return
	} else if prev != "" {
		msgs := dialogueMessages(n, data)
		msgs = append(msgs, Msg{Role: "assistant", Content: speech}, Msg{Role: "user", Content: "That repeats \"" + truncate(prev, 120) + "\", which was already said. Say something new instead (same format), or answer NOTHING if there's nothing new to say."})
		if again, err := chat(role, withLang(maskPlayerName(speaker, msgs)), n.Name); err == nil {
			again, _ = splitThought(again)
			again, _, _ = splitVibe(again)
			again, t2 := splitTone(again)
			again, _ = splitEmote(again)
			s2, a2, p2 := splitAction(again)
			if strings.EqualFold(strings.TrimSpace(s2), "nothing") || s2 == "" || repeatOf(n, speaker, s2) != "" {
				docWrite("guardrail", n.Name+" would have repeated: "+speech)
				whyNoLine(speaker, target, chain, "a guardrail dropped it")
				finishRest()
				keepThought(speaker, thought, "", target)
				return
			}
			speech, tone, reasked = s2, firstNonEmpty(t2, tone), true
			if embedded && a2 != "" {
				action, params = a2, p2
			}
		} else {
			return
		}
	}
	// (2.1.74) guardrail: a line to someone else that talks about the player as if they weren't there, while
	// they stand right there. Asked once more (say it to them, or something else); still the same: not said.
	if target != "player" && target != "" && !combat && aboutPlayerThird(speech) && playerRightHereNote(s, []string{speaker}) != "" {
		msgs := dialogueMessages(n, data)
		msgs = append(msgs, Msg{Role: "assistant", Content: speech}, Msg{Role: "user", Content: playerRightHereNote(s, []string{speaker}) + " That line talks about " + playerName() + " as if they weren't there. Say something else to " + npcName(target) + " (same format), or say it to " + playerName() + " directly, or answer NOTHING."})
		if again, err := chat(role, withLang(maskPlayerName(speaker, msgs)), n.Name); err == nil {
			again, _ = splitThought(again)
			again, _, _ = splitVibe(again)
			again, t2 := splitTone(again)
			again, _ = splitEmote(again)
			s2, a2, p2 := splitAction(again)
			if strings.EqualFold(strings.TrimSpace(s2), "nothing") || s2 == "" || aboutPlayerThird(s2) {
				docWrite("guardrail", n.Name+" would have talked about "+playerName()+" in the third person right in front of them: "+speech)
				whyNoLine(speaker, target, chain, "a guardrail dropped it")
				finishRest()
				keepThought(speaker, thought, "", target)
				return
			}
			speech, tone, reasked = s2, firstNonEmpty(t2, tone), true
			if embedded && a2 != "" {
				action, params = a2, p2
			}
		} else {
			return
		}
	}
	// (2.1.85) the same for anyone else standing right there (one companion to another about a third who's right
	// beside them): asked once more, then not said
	if !combat && s != nil {
		present := presentNames(s, []string{speaker, target})
		if who := aboutPresentThird(speech, present); who != "" {
			msgs := dialogueMessages(n, data)
			msgs = append(msgs, Msg{Role: "assistant", Content: speech}, Msg{Role: "user", Content: who + " is RIGHT HERE and hears every word. That line talks about " + who + " as if they weren't there. Say it TO " + who + " (\"you\"), or say something else (same format), or answer NOTHING."})
			if again, err := chat(role, withLang(maskPlayerName(speaker, msgs)), n.Name); err == nil {
				again, _ = splitThought(again)
				again, _, _ = splitVibe(again)
				again, t2 := splitTone(again)
				again, _ = splitEmote(again)
				s2, a2, p2 := splitAction(again)
				if strings.EqualFold(strings.TrimSpace(s2), "nothing") || s2 == "" || aboutPresentThird(s2, present) != "" {
					docWrite("guardrail", n.Name+" would have talked about "+who+" in the third person right in front of them: "+speech)
					whyNoLine(speaker, target, chain, "a guardrail dropped it")
					finishRest()
					keepThought(speaker, thought, "", target)
					return
				}
				speech, tone, reasked = s2, firstNonEmpty(t2, tone), true
				if embedded && a2 != "" {
					action, params = a2, p2
				}
			} else {
				return
			}
		}
	}
	// (2.1.75) guardrail: a made-up shared past ("you remember that clown from the Robinson file?") with someone
	// who never heard of it. Asked once more; still made up: those sentences aren't said.
	if bad := inventedSharedPast(speaker, target, speech); len(bad) > 0 && !combat {
		listener := playerName()
		if target != "player" && target != "" {
			listener = npcName(target)
		}
		msgs := dialogueMessages(n, data)
		msgs = append(msgs, Msg{Role: "assistant", Content: speech}, Msg{Role: "user", Content: "\"" + truncate(bad[0], 140) + "\" talks about something as if you and " + listener + " shared it or talked about it before, but that never happened: it's not in your memories or your conversations. Say it again (same format) without pretending they know it: tell a story from your own life as new (\"I had this client once…\"), or say something else, or answer NOTHING."})
		if again, err := chat(role, withLang(maskPlayerName(speaker, msgs)), n.Name); err == nil {
			again, _ = splitThought(again)
			again, _, _ = splitVibe(again)
			again, t2 := splitTone(again)
			again, _ = splitEmote(again)
			s2, a2, p2 := splitAction(again)
			if strings.EqualFold(strings.TrimSpace(s2), "nothing") || strings.TrimSpace(s2) == "" {
				docWrite("guardrail", n.Name+" would have made up a shared past: "+speech)
				whyNoLine(speaker, target, chain, "a guardrail dropped it")
				finishRest()
				keepThought(speaker, thought, "", target)
				return
			}
			if b2 := inventedSharedPast(speaker, target, s2); len(b2) > 0 {
				s2 = dropSentences(s2, b2)
				docWrite("guardrail", n.Name+" made up a shared past twice; left out: "+strings.Join(b2, " "))
				whyNoLine(speaker, target, chain, "a guardrail dropped it")
				if strings.TrimSpace(s2) == "" {
					finishRest()
					keepThought(speaker, thought, "", target)
					return
				}
			}
			speech, tone, reasked = s2, firstNonEmpty(t2, tone), true
			if embedded && a2 != "" {
				action, params = a2, p2
			}
		} else {
			speech = dropSentences(speech, bad)
			if speech == "" {
				return
			}
		}
	}
	if !combat && c.DialectPass {
		speech = dialectPass(n, speaker, speech, tone)
	}
	speech = varyOpener(n, tameSpanish(n, tameFillers(n, speech)))
	speech = stripSpokenNumber(n, speech, action)                 // (2.0.61) numbers only through the contact actions
	speech = naturalizeUnknownReferences(speaker, target, speech) // (2.1.94) no names of people they don't know; (2.2.35) aware of who it's said to
	custNoteLine(speaker)                                         // (2.2.14) a walk-in customer's talk is still going
	noteIntroExchange(speaker, target, speech)                    // (2.2.35) introductions between people who do not know each other
	written := speech                                             // with every beat still in it
	speech = capRoleplay(n, speech)                               // (1.31) balanced asterisks; a beat only now and then
	if strings.TrimSpace(speech) == "" {
		return
	}
	tone = gameMoodTone(speaker, tone) // (2.1.95) the voice of the mood they're in right now
	vol := volumeOf(tone, selfTalk)
	if onPhone && vol != "shout" {
		vol = "phone"
	}
	if !onPhone && stealthWhisper(speaker) && !(combat || turn.overriding()) { // (2.2.31) sneaking: a whisper, their mood kept
		vol, tone = "whisper", stealthTone(tone)
	}
	if vol == "shout" && !strings.HasSuffix(speech, "!") {
		speech = strings.TrimRight(speech, ".?, ") + "!"
	}
	if prev := tooLikeOthers(speaker, speech); prev != "" { // (2.1.53) the same answer someone just gave; (2.2.40) checked before it's recorded: a line not said isn't kept as said
		docWrite("guardrail", n.Name+" would have said much the same as was just said ("+truncate(prev, 60)+"): stayed quiet")
		whyNoLine(speaker, target, chain, "a guardrail dropped it")
		finishRest()
		keepThought(speaker, thought, "", target)
		return
	}
	addHistory(speaker, n.Name, speech)
	noteWordsUsed(speaker, speech) // (2.0.6) words everyone's using
	go seedHotWordMemories()
	tgtID := target
	if target == "player" {
		tgtID = "player"
		noteAskedPlayer(speaker, speech) // (2.0.16)
	} else if !selfTalk {
		addHistory(target, n.Name, speech)
	}
	addDialogue(speaker, tgtID, speech, "ai", false, map[bool]string{true: "whisper", false: ""}[vol == "whisper"])
	if tgtID == "player" {
		offerVoiced(speaker, speech) // (2.2.29) what they were to ask is said now
	}
	tr.mark("spoken")
	publish("speech", n.Name+" → "+targetName, speech, map[string]any{"tone": toneOf(tone).Name, "volume": vol, "call": lastCallFor(n.Name)})
	if prev := echoesOther(speaker, speech); prev != "" { // (2.1.53) only backing up what someone else said
		docWrite("guardrail", n.Name+" would only have agreed with \""+truncate(prev, 60)+"\" ("+truncate(speech, 60)+"): not said")
		whyNoLine(speaker, target, chain, "a guardrail dropped it")
		finishRest()
		keepThought(speaker, thought, "", target)
		return
	}
	tr.mark("voice_requested")
	u := sayToneVU(speaker, n.Name, speech, tone, n, vol, combat || turn.overriding()) // (2.2.6) a combat / fear line cuts a normal one off
	go intentWatch(speaker, target, speech, u)                                         // (2.2.36) what they came to say counts as said only once it's played and carries the reason
	finishRest()                                                                       // (2.2.17) the rest of the reply, now the line is under way
	keepThought(speaker, thought, speech, target)
	if hasVibe && target == "player" && !combat {
		go applyVibe(speaker, n, vibeCounts(speaker, trigger, vibe)) // (2.0.10) rapport moves for real
	}
	if vol == "shout" {
		go shoutHeard(speaker, target, speech)
	} else if selfTalk && !onPhone {
		go selfTalkHeard(speaker, speech)
	}
	if onPhone && c.Emotes && !p.Veh {
		go playEmote(speaker, n.Name, speech, "phone", n.Male, time.Duration(2500+70*len(speech))*time.Millisecond)
	}
	go updateMood(speaker, n.Name, speech, tone)
	if emote != "" && c.Emotes {
		go playEmote(speaker, n.Name, speech, emote, n.Male, time.Duration(2500+70*len(speech))*time.Millisecond)
	}
	if !embedded && c.ActionsEnabled && len(acts) > 0 {
		action, params = selectAction(n, trigger, speech, acts)
	}
	// (2.2.37) committed to an action that wasn't on the shortlist: found among the rest of the eligible ones
	if embedded && ctxRep != nil && (action == "" || strings.EqualFold(action, "NONE")) && len(ctxRep.excludedActs) > 0 && !combat {
		action, params = actionFallback(n, trigger, speech, ctxRep.excludedActs)
	}
	// (2.2.38) "there, done" with nothing done while the player's request is open: the request's own action is
	// looked for (if they'd agreed, it runs); if nothing runs, their next line is told it wasn't done
	if ctxRep != nil && target == "player" && !combat {
		ran := action != "" && !strings.EqualFold(action, "NONE")
		if !ran && claimDoneRe.MatchString(speech) {
			if r := openRequest(speaker); r != nil {
				var cands []*ActionDef
				for _, a := range acts {
					for _, ra := range r.Actions {
						if a.Name == ra {
							cands = append(cands, a)
						}
					}
				}
				if len(cands) > 0 && roleUsable("action_evaluation") {
					if a, p := selectAction(n, trigger, speech, cands); a != "" && !strings.EqualFold(a, "NONE") {
						action, params, ran = a, p, true
						docWrite("action", fmt.Sprintf("%s said it was done without doing it: %s found for the open request", n.Name, a))
					}
				}
			}
		}
		noteReplyClaim(speaker, speech, ran)
	}
	// (2.1.28) you asked for their number and they said it out loud: that IS giving it (the AI often skipped the
	// action and only spoke the digits). The number they said becomes theirs.
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && playerAskedNumber() && !hasContact(speaker) && spokenNumberRe.MatchString(speech) && !soundsLikeDecline(speech) {
		if d := phoneDigits(speech); len(d) == 7 || len(d) == 10 {
			if len(d) == 7 {
				d = areaCodeFor(n) + d
			}
			num := formatPhone(d)
			if _, taken := npcByPhone(num); !taken {
				withNPC(n.Key, func(x *NPC) { x.Phone = num })
			}
		}
		action, params = "GiveContactToPlayer", map[string]string{"_forced": "1"}
		docWrite("action", n.Name+" said their number out loud, so GiveContactToPlayer runs")
	}
	// (2.1.45) you held your gun out ("take this gun", "here, this is yours") and they took it in words: that IS
	// AcceptItemFromPlayer (the AI often only narrated "*takes it*" and skipped the action, so nothing moved)
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && actionEnabled("AcceptItemFromPlayer") && !gunNotOffered(speaker, trigger) {
		if item, ok := takesPlayersGun(trigger, speech); ok {
			action, params = "AcceptItemFromPlayer", map[string]string{"item": item}
			docWrite("action", n.Name+" took the gun you held out (\""+truncate(speech, 60)+"\"), so AcceptItemFromPlayer runs")
		}
	}
	// (2.2.10) a business visit decided in plain words: "fuck off, I'm not paying" is the no ending (they used to
	// shrug and walk away), "deal, I'll pay" the yes
	if target == "player" && !onPhone && (action == "" || strings.EqualFold(action, "NONE")) {
		if ev := bizVisitorOf(speaker); ev != nil && ev.Result != nil && ev.Result.Load() == 0 {
			said := trigger
			if i := strings.Index(said, "\""); i >= 0 {
				said = said[i+1:]
			}
			switch {
			case bizRefusalRe.MatchString(said):
				action, params = "BizRefused", map[string]string{"_forced": "1"}
				docWrite("action", n.Name+": you turned them down (\""+truncate(said, 60)+"\"), so BizRefused runs")
			case bizAgreeRe.MatchString(said) && !gunNegRe.MatchString(said):
				action, params = "BizAgreed", map[string]string{"_forced": "1"}
				docWrite("action", n.Name+": you agreed (\""+truncate(said, 60)+"\"), so BizAgreed runs")
			}
		}
	}
	// (2.1.61) you offered them a job: the hiring form opens, whatever they said back (questions about the pay, the
	// hours, what the work is: those get answered while you fill it in, and Deny is always there). The AI kept
	// asking question after question instead of choosing HireNPC. Once per person every 3 minutes.
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && !combat && isJobOffer(trigger) && hireOfferNew(n.Key) {
		for _, x := range acts {
			if x.Name == "HireNPC" {
				action, params = "HireNPC", map[string]string{}
				docWrite("action", n.Name+": you offered them a job (\""+truncate(trigger, 60)+"\"), so the hiring form opens")
			}
		}
	}
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && agreesToComeAlong(n, p, trigger, speech) {
		action, params = "FollowPlayer", map[string]string{} // (1.27) "okay, lead the way" is a yes to following
	}
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && !selfTalk && !combat {
		if an := pairedFromLine(trigger, written); an != "" { // you kissed them and they kissed back, in words only
			for _, x := range acts {
				if x.Name == "PairedAnimWithPlayer" {
					docWrite("paired", n.Name+" does it in their line without an ACTION: "+an)
					action, params = x.Name, map[string]string{"anim": an}
				}
			}
		}
	}
	// (2.0.6) a meet/visit/ride/plan action shouldn't fire on a line that's actually turning it down
	meetActs := map[string]bool{"meetplayer": true, "visitplayer": true, "pickupplayer": true, "planmeetup": true}
	if action != "" && meetActs[strings.ToLower(action)] && soundsLikeDecline(speech) {
		docWrite("action", n.Name+" declined (\""+truncate(speech, 80)+"\"), so "+action+" was skipped")
		action, params = "", nil
	}
	if action != "" && !strings.EqualFold(action, "NONE") {
		go func() {
			// Act as the line starts, not before the NPC has spoken.
			select {
			case <-u.started:
			case <-time.After(20 * time.Second):
			}
			runActionLLM(currentWorld(), npcSnapshot(speaker), action, params)
			// (2.1.37) Action scaffolding (off by default): one line can run more than one action. The extra
			// ones come from a second action_evaluation call after the line, never embedded in the reply.
			if cc := C(); cc.ActionScaffold && cc.ActionsEnabled && cc.ActionScaffoldMax > 1 && len(acts) > 1 {
				more := scaffoldActions(npcSnapshot(speaker), trigger, speech, action, acts, cc.ActionScaffoldMax-1)
				for _, m := range more {
					time.Sleep(1200 * time.Millisecond) // one after the other, in the order they happen
					runActionLLM(currentWorld(), npcSnapshot(speaker), m.name, m.params)
				}
			}
		}()
	}
	// Someone else may chime in (SkyrimNet's dialogue_speaker_selector). A whisper is only for who it was said
	// to; muttering to yourself gets no answer (selfTalkHeard may have someone remark on it).
	if vol == "whisper" || selfTalk {
		if vol == "whisper" && target != "player" && !selfTalk && chain < c.SpeakerFollowUps {
			go requestSpeak(P4Continuation, "", speech, chain+1, func(t *SpeechTurn) {
				npcRespondT(target, speaker, fmt.Sprintf("%s just whispered to you: \"%s\"", n.Name, speech), chain+1, t)
			})
		}
		return
	}
	// (2.2.6) a question put to someone else always gets an answer from them: past the follow-up and chain limits
	// and the speaker-choice model (they used to just not answer). A hard stop at maxQuestionChain keeps two people
	// from asking each other questions forever.
	if tgtID != "" && tgtID != "player" && isQuestionLine(speech) && chain < maxQuestionChain && !questionAlreadyPut(speaker, tgtID, speech) {
		talkRouteNote(fmt.Sprintf("%s asked %s %q: %s answers", n.Name, npcName(tgtID), truncate(speech, 60), npcName(tgtID)))
		go requestSpeak(P3Reaction, "npc-question", speech, chain+1, func(t *SpeechTurn) { answerQuestion(tgtID, speaker, speech, chain+1, t) })
		return
	}
	if chain < c.SpeakerFollowUps {
		saidAt := time.Now()
		go func() {
			requestSpeak(P4Continuation, "", speech, chain+1, func(t *SpeechTurn) {
				// (2.2.35) revalidated when its turn comes: you spoke since (the conversation is yours now), or the
				// speaker is gone or dead: the queued continuation is dropped, not said to a moment that's past
				if lastPlayerLineAt().After(saidAt) {
					talkRouteNote(fmt.Sprintf("a continuation of %s's %q was dropped: you spoke since", n.Name, truncate(speech, 50)))
					return
				}
				if w := currentWorld(); w != nil {
					if p, ok := w.ped(speaker); !ok || p.Dead {
						return
					}
				}
				nextSpeakerT(speaker, tgtID, speech, chain+1, t)
			})
		}()
	}
}

// (2.2.6) NPC-to-NPC questions
const (
	questionMark     = " (That's a question to you: answer it.)"
	maxQuestionChain = 12
)

var answeredQ sync.Map // who + "\x00" + asker -> when who was set to answer asker's question

// answeredRecently: who has just answered (or is answering) a question from asker; a scripted reply then isn't
// said on top of it.
func answeredRecently(who, asker string, within time.Duration) bool {
	if v, ok := answeredQ.Load(who + "\x00" + asker); ok {
		return time.Since(v.(time.Time)) < within
	}
	return false
}

// isQuestionLine: the spoken part of a line asks something.
//
// (2.2.35) a direct question only: a "?" in a sentence that really asks (not a tag like "right?", "you know?",
// "huh?", or a rhetorical "who knows?" / "why not?"). The last line asked of a person is answered once: the same
// question (same asker, same words) within 90 s isn't put to them again.
var rhetoricalQ = regexp.MustCompile(`(?i)^\W*(right|you know|ya know|huh|eh|yeah|no|okay|ok|innit|ain'?t (it|that|he|she)|isn'?t (it|that)|don'?t (you|they) think|who knows|who cares|why not|what else is new|can you believe (it|that)|know what i mean|get it|see|feel me|am i right|y'?know)\W*\?\W*$`)

func isQuestionLine(line string) bool {
	sp := spokenPart(line)
	if !strings.Contains(sp, "?") {
		return false
	}
	// each sentence that ends with "?"; one real question is enough
	start := 0
	for i, r := range sp {
		if r == '?' {
			sent := strings.TrimSpace(sp[start : i+1])
			// the last clause of the sentence (after a comma or dash): "it's hot, right?" → "right?"
			tail := sent
			if j := strings.LastIndexAny(sent, ",—–-"); j >= 0 {
				tail = sent[j+1:]
			}
			if !rhetoricalQ.MatchString(tail) && !rhetoricalQ.MatchString(sent) {
				return true
			}
			start = i + 1
		} else if r == '.' || r == '!' {
			start = i + 1
		}
	}
	return false
}

var askedOnce sync.Map // asker + "\x00" + who + "\x00" + words -> when

// questionAlreadyPut: the same question from asker to who in the last 90 s (it's answered once).
func questionAlreadyPut(asker, who, line string) bool {
	k := asker + "\x00" + who + "\x00" + strings.ToLower(strings.TrimSpace(spokenPart(line)))
	if v, ok := askedOnce.Load(k); ok && time.Since(v.(time.Time)) < 90*time.Second {
		return true
	}
	askedOnce.Store(k, time.Now())
	return false
}

// answerQuestion: who was asked answers, if they're still there and could hear it.
func answerQuestion(who, asker, line string, chain int, turn *SpeechTurn) {
	s := currentWorld()
	if s == nil {
		return
	}
	p, ok := s.ped(who)
	if !ok || p.Dead || !p.Human {
		return
	}
	if sp, ok := s.ped(asker); ok {
		if pedDist(p, sp) > 25 {
			docWrite("decision", fmt.Sprintf("%s asked %s something, but they're %.0f m apart: no answer", npcName(asker), npcName(who), pedDist(p, sp)))
			return
		}
		if isolatedFromPed(p, sp) {
			docWrite("decision", fmt.Sprintf("%s asked %s something they couldn't hear: no answer", npcName(asker), npcName(who)))
			return
		}
	}
	docWrite("decision", fmt.Sprintf("after %q: %s answers (a question put to them)", truncate(line, 60), npcName(who)))
	answeredQ.Store(who+"\x00"+asker, time.Now())
	npcRespondT(who, asker, fmt.Sprintf("%s just said to you: \"%s\"", npcName(asker), line)+questionMark, chain, turn)
}

func selectAction(n NPC, trigger, reply string, acts []*ActionDef) (string, map[string]string) {
	out, err := chat("action_evaluation", []Msg{{Role: "user", Content: renderPrompt("action_select.tmpl", map[string]any{
		"NpcID": n.ID, "Persona": describePersona(n), "Name": n.Name, "Trigger": trigger, "Reply": reply, "Actions": actionListText(acts, n.ID),
	})}}, n.Name)
	if err != nil {
		return "", nil
	}
	out = strings.Trim(strings.TrimSpace(out), "`*. ")
	_, a, p := splitAction("ACTION: " + out)
	if a == "" {
		f := strings.Fields(out)
		if len(f) > 0 {
			a = strings.Trim(f[0], "`*.")
		}
	}
	return a, p
}

type scaffAct struct {
	name   string
	params map[string]string
}

// scaffoldActions (2.1.37): the other actions (at most max) the same line also carries out, besides first.
func scaffoldActions(n NPC, trigger, reply, first string, acts []*ActionDef, max int) []scaffAct {
	if max <= 0 || !roleUsable("action_evaluation") {
		return nil
	}
	out, err := chat("action_evaluation", []Msg{{Role: "user", Content: renderPrompt("action_scaffold.tmpl", map[string]any{
		"NpcID": n.ID, "Persona": describePersona(n), "Name": n.Name, "Trigger": trigger, "Reply": reply,
		"FirstAction": first, "More": max, "Actions": actionListText(acts, n.ID),
	})}}, n.Name)
	if err != nil {
		return nil
	}
	known := map[string]string{}
	for _, a := range acts {
		known[strings.ToLower(a.Name)] = a.Name
	}
	seen := map[string]bool{strings.ToLower(first): true}
	var res []scaffAct
	for _, line := range strings.Split(out, "\n") {
		line = strings.Trim(strings.TrimSpace(line), "`*.-•0123456789) ")
		if line == "" {
			continue
		}
		_, a, p := splitAction("ACTION: " + line)
		if a == "" {
			if f := strings.Fields(line); len(f) > 0 {
				a = strings.Trim(f[0], "`*.:")
			}
		}
		name, ok := known[strings.ToLower(a)]
		if !ok || seen[strings.ToLower(name)] {
			continue // NONE, an unknown name, or a repeat
		}
		if strings.EqualFold(name, "PerformActivity") {
			continue // (2.1.42) a gesture: the line's *roleplay* shows it already; 6 of your 8 extras were these
		}
		if clothesAction[strings.ToLower(first)] && (clothesAction[strings.ToLower(name)] || strings.EqualFold(name, "TakeOffAccessory")) {
			continue // (2.1.76) one clothes change per line: Shelby's bandana was followed by "knock off the hat"
		}
		seen[strings.ToLower(name)] = true
		if p == nil {
			p = map[string]string{}
		}
		res = append(res, scaffAct{name, p})
		if len(res) >= max {
			break
		}
	}
	if len(res) > 0 {
		var names []string
		for _, r := range res {
			names = append(names, r.name)
		}
		docWrite("action", n.Name+": the same line also does "+strings.Join(names, ", ")+" (action scaffolding)")
	}
	return res
}

var clothesAction = map[string]bool{"wearclothes": true, "takeoffclothes": true, "changeoutfititem": true, "dressinstyle": true, "changeoutfit": true,
	"removeoutfit": true, "copyoutfit": true, "putownclothesback": true}

// nextSpeaker: after a line, the Decisions LLM picks whether someone else speaks, and to whom.
func nextSpeaker(lastSpeaker, lastTarget, line string, chain int) {
	nextSpeakerT(lastSpeaker, lastTarget, line, chain, nil)
}

func nextSpeakerT(lastSpeaker, lastTarget, line string, chain int, turn *SpeechTurn) {
	if !decisionsUsable() && !roleUsable("meta") {
		return
	}
	s := currentWorld()
	cands := earshot(s, 8, lastSpeaker)
	if len(cands) == 0 {
		return
	}
	// (1.17) only people who could hear it (not shut in a car or in another building), closest to the speaker first
	if sp, ok := s.ped(lastSpeaker); ok {
		var heard []Ped
		for _, p := range cands {
			if p.ID == lastTarget || !isolatedFromPed(p, sp) {
				heard = append(heard, p)
			}
		}
		cands = heard
		// (2.0.13) the speaker's company first, people on another floor last, then closest
		rank := func(p Ped) float64 {
			d := pedDist(p, sp)
			if isTogether(p.ID, lastSpeaker) {
				d -= 100
			}
			if otherFloorPed(p, sp) {
				d += 500
			}
			return d
		}
		sort.SliceStable(cands, func(i, j int) bool { return rank(cands[i]) < rank(cands[j]) })
		if len(cands) == 0 {
			return
		}
	}
	// (1.13) Who answers an NPC's line is decided like who answers the player's: the one it was said to (or the
	// one the speaker faces, or names) answers; others don't jump in unless named or they're the player's
	// companions with a reason (the decision model, below, with only those candidates).
	low := strings.ToLower(line)
	named := func(p Ped) bool {
		first := strings.ToLower(strings.Fields(npcName(p.ID) + " x")[0])
		return len(first) > 2 && first != "someone" && strings.Contains(low, first)
	}
	addressed := ""
	if lastTarget != "" && lastTarget != "player" {
		addressed = lastTarget
	} else if lastTarget == "" {
		addressed = npcFacing(s, lastSpeaker, 4.5)
	}
	if addressed != "" {
		for _, p := range cands {
			if p.ID == addressed {
				trig := fmt.Sprintf("%s just said to you: \"%s\"", npcName(lastSpeaker), line)
				if isQuestionLine(line) {
					trig += questionMark
				}
				docWrite("decision", fmt.Sprintf("after %q: %s answers (it was said to them)", truncate(line, 60), npcName(p.ID)))
				npcRespondT(p.ID, lastSpeaker, trig, chain, turn)
				return
			}
		}
	}
	// (1.17) who might chime in: named, the player's companions, and people who know the speaker (the better they
	// know them, the likelier); a stranger only now and then, more in chatty places, and only right next to them.
	var keep []Ped
	sp, _ := s.ped(lastSpeaker)
	for _, p := range cands {
		f := familiarity(p.ID, lastSpeaker)
		far := sp.ID != "" && otherFloorPed(p, sp) // (2.0.13) another floor: rarely joins in
		with := sp.ID != "" && isTogether(p.ID, lastSpeaker)
		switch {
		case named(p):
			keep = append(keep, p)
		case lastTarget == "player":
			// (2.2.35) a line said to the player is the player's to answer: nobody else continues it (companions
			// and the speaker's company used to chime in at random); only someone the line names may react
		case p.Follower || p.Guard:
			// (2.1.41) companions chimed in on almost every line ("Oh, you're carrying a gun" → "Yeah, he's
			// carrying a gun"): now only sometimes, and never twice in a chain
			if chain == 0 && rand.Float64() < 0.5 {
				keep = append(keep, p)
			}
		case with && rand.Float64() < 0.8:
			keep = append(keep, p) // (2.0.13) the people they're with come first and usually react
		case far && rand.Float64() > 0.15:
			// on another floor: usually they don't
		case f >= 0.5 && rand.Float64() < 0.35+0.6*f:
			keep = append(keep, p)
		case sp.ID != "" && pedDist(p, sp) < 4 && rand.Float64() < 0.08*chattiness(p):
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		if lastTarget == "player" {
			talkRouteNote(fmt.Sprintf("%s said to you %q: yours to answer, nobody else continues it", npcName(lastSpeaker), truncate(line, 60)))
		}
		return // said to the player (or nobody in particular): bystanders stay out of it
	}
	if lastTarget == "player" {
		talkRouteNote(fmt.Sprintf("%s said to you %q: %d named in it may react (an interjection, not an answer for you)", npcName(lastSpeaker), truncate(line, 60), len(keep)))
	}
	cands = keep
	state := map[string]any{"location": describeLocation(s.Player.X, s.Player.Y, s.Player.Interior), "player": playerName() + ": " + playerText(s),
		"recent_dialogue": recentDialogueState(10), "last_exchange": lastExchangeText()}
	cs := map[string]any{}
	crit := map[string]string{}
	type pair struct{ speaker, target string }
	keys := map[string]pair{}
	for i, p := range cands {
		prof := shortProfile(p, s)
		cs[fmt.Sprintf("c%d", i+1)] = prof
		k := fmt.Sprintf("s%d_tplayer", i+1)
		crit[k] = fmt.Sprintf("%s speaks to the player, %s", prof["name"], playerName())
		keys[k] = pair{p.ID, "player"}
		if lastSpeaker != "player" {
			k2 := fmt.Sprintf("s%d_tlast", i+1)
			crit[k2] = fmt.Sprintf("%s speaks to %s", prof["name"], npcName(lastSpeaker))
			keys[k2] = pair{p.ID, lastSpeaker}
		}
	}
	state["candidates"] = cs
	crit["none"] = "No one speaks: nobody has a concrete reason to, or the exchange has run its course."
	choice, err := decideOrMeta("speaker", state, DecisionQuestion{Type: "choice", Criteria: crit,
		Instructions: renderPrompt("decision_speaker.tmpl", map[string]any{"Player": playerName(), "Strictness": C().SpeakerStrictness, "Depth": chain}) +
			" Candidates are listed closest to the speaker first (c1 is closest): with equal reasons, the closer one speaks." +
			" Someone only speaks if they ADD something: an answer to a question put to them, a different opinion, a fact only they know, a real reaction of their own." +
			" Agreeing, echoing or repeating what was just said (\"yeah, he's carrying a gun\" after \"you're carrying a gun\") is never a reason: then the answer is none. When in doubt, none."}, "next speaker")
	if err != nil {
		choice = "none" // (2.1.41) no decision: nobody chimes in (was: the closest one did)
	}
	if choice == "none" {
		return
	}
	pr, ok := keys[choice]
	if !ok {
		return
	}
	docWrite("decision", fmt.Sprintf("after %q: %s speaks to %s", truncate(line, 60), npcName(pr.speaker), npcName(pr.target)))
	trigger := fmt.Sprintf("%s just said: \"%s\"", npcName(lastSpeaker), line)
	if pr.target != "player" {
		trigger = fmt.Sprintf("%s just said to %s: \"%s\". You answer %s.", npcName(lastSpeaker), npcName(lastTarget), line, npcName(pr.target))
	}
	if lastTarget == "player" { // (2.2.35) an interjection, never the answer the player owes
		trigger = fmt.Sprintf("%s just said to %s (not to you): \"%s\". It's for %s to answer, not you: don't answer it for them. You only add a short remark of your own because your name came up.", npcName(lastSpeaker), playerName(), line, playerName())
	}
	npcRespondT(pr.speaker, pr.target, trigger, chain, turn)
}

// ---------------------------------------------------------------- narration and reactions

// narrate: one line about e. facts: what is known of it besides its text (narratorfacts.go).
func narrate(e Event, facts string) {
	s := currentWorld()
	scene, _ := sceneDescription()
	line, err := chatL("default", []Msg{{Role: "user", Content: renderPrompt("narration.tmpl", map[string]any{
		"Setting": renderPrompt("setting.tmpl", nil), "World": worldContext(s), "Scene": scene, "Event": e.Text + facts, "Events": eventLines(recentEvents("", 5)),
	})}}, "Narrator")
	if err != nil || strings.TrimSpace(line) == "" {
		return
	}
	line = cleanSpeech(line)
	publish("narration", "Narrator", line, map[string]any{"event": e.Text})
	docDialogue("[narration] " + line)
	if C().NarrationSpoken {
		sayNarrator(line)
	} else {
		showSubtitle("", line, 0x9FD8FFFF)
	}
}

func witnessReact(e Event) {
	s := currentWorld()
	if s == nil {
		return
	}
	fightOn := s.Player.Combat || combatActive("player")
	var best Ped
	bd := 1e9
	for _, id := range e.Witnesses {
		p, ok := s.ped(id)
		if !ok || p.Dead || (p.Veh && e.Importance < 3) {
			continue
		}
		skip := false
		for _, a := range e.Actors {
			if a == id {
				skip = true
			}
		}
		if skip {
			continue
		}
		// (2.1.5) fighters and (in a fight) companions don't comment on what they see: the fight reactions do that
		if combatActive(id) || (fightOn && isCompanionID(id)) {
			continue
		}
		// (2.2.11) someone scared doesn't remark on anything but the danger
		if afraidSkip(id, e.Text) {
			continue
		}
		// (1.17) the one closest to where it happened reacts (and who the player can hear)
		if s.distToPlayer(p) >= nearbyR() {
			continue
		}
		d := s.distToPlayer(p)
		if e.X != 0 || e.Y != 0 {
			d = dist(p.X, p.Y, p.Z, e.X, e.Y, e.Z)
		}
		if d < bd {
			best, bd = p, d
		}
	}
	if bd >= 1e9 || !claim(best.ID) {
		return
	}
	defer release(best.ID)
	reactAs(s, best, e.Text, false)
}

// reactAs (2.0.66): best says one short line reacting to what happened (the witness reaction; a fighter's own
// reaction to their fight with fight = true: the combat model, never the dialogue one). The caller holds claim.
func reactAs(s *Snapshot, best Ped, eventText string, fight bool) {
	if visitorHolding(best.ID, "") {
		return
	}
	if !fight && (best.Follower || best.Guard) && unpromptedHeld(best.ID, "reaction") { // (2.1.55)
		return
	}
	getNPC(best.ID)
	n := npcSnapshot(best.ID)
	scene, _ := sceneDescription()
	role := "default"
	if (fight || inRealFight(s, best) || s.Player.Shooting) && !(n.Following || n.Guard || best.Follower || best.Guard) {
		role = "combat" // (2.0.34) not for companions
	} else if fight && companionInFight(best.ID) {
		role = "combat" // (2.1.5) a companion in a fight: the quick combat model, one short line
	}
	c := C()
	var acts []*ActionDef
	if c.ActionsEnabled && c.EmbeddedActions {
		acts = eligibleActions(s, n)
	}
	rd := map[string]any{
		"NpcID": best.ID, "Setting": renderPrompt("setting.tmpl", nil), "Name": n.Name, "Bio": bioText(n), "World": worldContext(s), "Scene": scene, "Event": reactEventText(s, best.ID, eventText),
		"ThoughtsOn": thoughtRoll(), "SelfNow": selfNow(best), "TraitsLens": traitsLens(n, 12), "TalkStyle": talkStyle(n), "SpeechStyle": speechStyleFor(n, best.ID), "Manner": mannerFor(n, best.ID), "Actions": "", "ActionNames": "",
	}
	if len(acts) > 0 {
		rd["Actions"], rd["ActionNames"] = actionListText(acts, best.ID), actionNames(acts)
	}
	line, err := chat(role, withLang(maskPlayerName(best.ID, []Msg{{Role: "user", Content: renderPrompt("reaction.tmpl", rd)}})), n.Name)
	if err != nil {
		return
	}
	line, thought := splitThought(line)
	thought = maskUnknownNames(best.ID, thought) // (2.2.13)
	line = maskUnknownNames(best.ID, line)
	line, tone := splitTone(line)
	line, action, params := splitAction(line)
	line = addMissingRP(line) // (2.2.1) a direction written as plain words gets its asterisks
	if len(acts) == 0 {
		action = ""
	}
	if line == "" {
		keepThought(best.ID, thought, "", "")
		if action != "" {
			runActionLLM(s, n, action, params)
		}
		return
	}
	if prev := echoesOther(best.ID, line); prev != "" { // (2.1.53) only backing up what someone else said
		docWrite("guardrail", n.Name+" would only have agreed with \""+truncate(prev, 60)+"\" (reaction): not said")
		keepThought(best.ID, thought, "", "")
		return
	}
	if prev := repeatOf(n, best.ID, line); prev != "" { // (2.0.34) no saying the same thing again
		docWrite("guardrail", n.Name+" would have repeated (reaction): "+line)
		keepThought(best.ID, thought, "", "")
		return
	}
	if role != "combat" && c.DialectPass {
		line = dialectPass(n, best.ID, line, tone)
	}
	keepThought(best.ID, thought, line, "")
	addHistory(best.ID, n.Name, line)
	addDialogue(best.ID, "", line, "reaction", false, "")
	publish("speech", n.Name, line, map[string]any{"reaction_to": eventText, "call": lastCallFor(n.Name)})
	u := sayToneVU(best.ID, n.Name, line, tone, n, "", true) // (2.2.6) the combat model's line: it cuts a normal one off
	if volumeOf(tone, false) == "shout" {
		go shoutHeard(best.ID, "", line)
	}
	if action != "" && !strings.EqualFold(action, "NONE") {
		go func() {
			select {
			case <-u.started:
			case <-time.After(20 * time.Second):
			}
			runActionLLM(currentWorld(), npcSnapshot(best.ID), action, params)
		}()
	}
}

// thinking: nothing on screen any more (1.5): the reply just comes. Kept for the Live Feed.
func thinking(id string, on bool) {}

// ---------------------------------------------------------------- SkyrimNet cache layout

var (
	anchorMu sync.Mutex
	anchors  = map[string]int{} // NPC key -> first history line in the cached block
)

// dialogueMessages builds the prompt in SkyrimNet's cache-friendly order: the stable system message
// (identity, profile, guidelines) [cache], the append-only conversation history [cache], then the dynamic
// user message (scene, events, memories recalled, said since you last spoke, task).
func dialogueMessages(n NPC, data map[string]any) []Msg {
	if cp, _ := data["Compact"].(bool); cp { // (2.2.37) the compact layout: same cache order, budgeted content
		return compactDialogueMessages(n, data)
	}
	if _, ok := data["voice_lines"]; !ok {
		data["voice_lines"] = voiceLines(n, 6)
	}
	msgs := []Msg{{Role: "system", Content: renderPrompt("dialogue_system", data), Cache: true}}
	hist := n.History
	anchorMu.Lock()
	a := anchors[n.Key]
	if a > len(hist) || len(hist)-a > 40 {
		// the block only ever grows; when it gets long, start a new one (one cache miss)
		a = max(0, len(hist)-16)
		anchors[n.Key] = a
	}
	anchorMu.Unlock()
	if block := hist[a:]; len(block) > 0 {
		var lines []any
		for _, l := range block {
			lines = append(lines, map[string]any{"time": l.Time.Format("Jan 2 15:04"), "speaker": l.Speaker, "text": l.Text})
		}
		d2 := map[string]any{}
		for k, v := range data {
			d2[k] = v
		}
		d2["Lines"] = lines
		msgs = append(msgs, Msg{Role: "user", Content: renderPrompt("dialogue_history", d2), Cache: true})
		msgs = append(msgs, Msg{Role: "assistant", Content: "(I remember all of that.)"})
	}
	msgs = append(msgs, Msg{Role: "user", Content: renderPrompt("dialogue_user", data)})
	if !C().PromptCaching {
		for i := range msgs {
			msgs[i].Cache = false
		}
	}
	return msgs
}

// sinceLastSpoke: SkyrimNet's "Said and done since you last spoke" (newest max lines heard since the
// NPC's own last line).
func sinceLastSpoke(id string, max int) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	x, y, z := s.Player.X, s.Player.Y, s.Player.Z
	if p, ok := s.ped(id); ok {
		x, y, z = p.X, p.Y, p.Z
	}
	lines := heardAround(x, y, z, 40, 10*time.Minute)
	var since []DLine
	for _, d := range lines {
		if d.SpeakerID == id {
			since = since[:0]
			continue
		}
		since = append(since, d)
	}
	if len(since) > max {
		since = since[len(since)-max:]
	}
	// (2.2.21) the conversation with the player they were standing in, from before their own last line: Amanda,
	// next to Julie the whole time, said "You ain't told me what the job is yet" after the player had told Julie
	// ("robbery in capri", "even splits"); a line of her own in a side scene had cut it from what she knew. Their
	// own exchanges with the player are in their history already; this is what was said to and by the others.
	inSince := map[int64]bool{}
	for _, d := range since {
		inSince[d.ID] = true
	}
	var convo []DLine
	for _, d := range lines {
		if inSince[d.ID] || time.Since(d.Time) > 5*time.Minute || !playerConvoLine(d) || d.SpeakerID == id || d.TargetID == id {
			continue
		}
		convo = append(convo, d)
	}
	if len(convo) > 8 {
		convo = convo[len(convo)-8:]
	}
	if len(since) == 0 && len(convo) == 0 {
		return ""
	}
	out := ""
	if len(convo) > 0 {
		out = "(Earlier, in the conversation with " + playerName() + " you're standing in; you heard all of it:)\n" + dialogueText(convo)
		if len(since) > 0 {
			out += "\n(Since your last line:)\n"
		}
	}
	if len(since) > 0 {
		out += dialogueText(since)
	}
	return out
}

// identityText: the structured part of a persistent NPC's bio (name, date of birth, look).
func identityText(n NPC) string {
	if n.VNID == "" && n.DOB == "" {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s", n.Name)
	if n.Nickname != "" {
		fmt.Fprintf(&b, " (people call you %s)", n.Nickname)
	}
	if t, err := time.Parse("2006-01-02", n.DOB); err == nil {
		fmt.Fprintf(&b, ", born %s (%d years old)", t.Format("January 2, 2006"), n.Age)
	}
	b.WriteString(".")
	ap := n.Appearance
	if n.OutfitDesc != "" {
		ap.Clothing = "" // (2.0.86) said below from the outfit they actually have on
	}
	if a := appearanceText(ap); a != "not seen up close yet" {
		b.WriteString(" You look like this: " + a + ".")
	}
	if w := wearingText(n); w != "" {
		b.WriteString(" " + w)
	}
	return b.String()
}

// wearingText (2.0.86): what they have on right now, so they know it (and can talk about it, or about yours):
// the outfit kept with them (described from the game by the Vision model), else what Omnisight saw them in.
func wearingText(n NPC) string {
	st := ""
	if t := statusTagOf(n.ID); t != "" {
		st = " Right now: " + t + "." // (statustags.go) a mod's status on them: they know it too
	}
	return strings.TrimSpace(wearingText0(n) + st)
}

func wearingText0(n NPC) string {
	w := wornNames(n.Key) // (2.1.28) the game's own pieces first
	if w == "" {
		w = strings.TrimSpace(n.OutfitDesc)
	}
	if w == "" {
		w = strings.TrimSpace(n.Appearance.Clothing)
	}
	if w == "" || strings.EqualFold(w, "none") {
		return ""
	}
	return "Right now you're wearing: " + strings.TrimSuffix(w, ".") + ". You know what you have on (and why you picked it)."
}

// npcFacing: the person an NPC is facing (within maxD m, within ~35 degrees), "" if nobody.
func npcFacing(s *Snapshot, id string, maxD float64) string {
	if s == nil {
		return ""
	}
	me, ok := s.ped(id)
	if !ok {
		return ""
	}
	h := me.H * math.Pi / 180
	fx, fy := -math.Sin(h), math.Cos(h)
	best, bd := "", maxD
	for _, p := range s.Peds {
		if p.ID == id || p.Dead || !p.Human {
			continue
		}
		dx, dy := p.X-me.X, p.Y-me.Y
		d := math.Hypot(dx, dy)
		if d < 0.3 || d > bd {
			continue
		}
		if (dx*fx+dy*fy)/d > math.Cos(35*math.Pi/180) {
			best, bd = p.ID, d
		}
	}
	return best
}

// detourNote (1.22): a follower off on their own for a bit.
func detourNote(n NPC) string {
	if n.DetourUntil.IsZero() || time.Now().After(n.DetourUntil) {
		return ""
	}
	return fmt.Sprintf("; you stepped away from %s for a minute to do something nearby, you'll be back with them in about %d s. They wait for you: that's normal, no tension or guilt about it, and once it's done it's done (don't do it again)", playerName(), int(time.Until(n.DetourUntil).Seconds())+1)
}

// companionNote (1.23): what being someone's companion means.
func companionNote(n NPC) string {
	if !n.Following && !n.Guard {
		return ""
	}
	// (2.0.68) spending time together is the point: no pushing food, errands or the next place on them
	return "; you're " + playerName() + "'s companion right now: you're in the same boat, you go where they go, fight side by side, until they dismiss you. Being together IS the point: hang out, talk about what's around you (the place, the people, what you notice), ask them things, tell stories (funny ones too) from your own life. " +
		playerName() + " leads: when they mention a plan, you go with it and add to it (an idea for it, something you know about the place). Don't push your own errands, food or drinks, or going somewhere else, least of all right after you got somewhere: only if they bring it up, or you truly can't put it off. If you've truly had enough you can quit (StopFollowing). Something you want that can't happen here and now (there's no action for it: taking someone hurt to a clinic or a hospital, a stop somewhere, an errand): you don't say you're doing it now, and you don't walk off to do it. You put it straight after what's happening (\"Fine, we hit the lab. Then she's going to a clinic, straight after, no arguing.\"), and you stick to it: if it matters to you, you keep your position, bring it back up once the job's done, and don't drop it just because " + playerName() + " brushed it off. You can disagree and still go along. Asked to get a friend over (or you want one there), you can really call one with BringFriend - also a friend of yours " + playerName() + " has never met, whom you name and describe. When " + playerName() + " lets you go, that ends it and you use StopFollowing: \"you can go home\", \"go home\", \"you can head out / take off / go\", \"you're free to go\", \"I don't need you anymore\", \"that's all for today\", \"we're done for today\", \"I'll catch you later\", \"go do your thing\", \"you're dismissed\" and anything like it. (\"Let's go home\" or \"go home with me\" is NOT that: that's going somewhere together.)"
}

// agreesToComeAlong (1.27): the player asked them to come along (follow me, let's go inside, come with me, get out
// and let's go...) and they said yes (sure, okay, lead the way, let's go...): they follow, even when the action
// model missed it.
var (
	comeAlongAsk = regexp.MustCompile(`(?i)\b(follow me|come (on|with me|along)|let'?s go( in(side)?)?|go in(side)? together|with me|lead the way|stick with me|walk with me|tag along|get out,? (and )?let'?s go|let'?s head|we'?ll go in)\b`)
	comeAlongYes = regexp.MustCompile(`(?i)\b(sure|okay|ok|alright|all right|yeah|yes|yep|lead the way|let'?s go|after you|right behind you|i'?m (coming|with you)|you got it|bet|let'?s do (it|this))\b`)
	comeAlongNo  = regexp.MustCompile(`(?i)\b(no|nah|not (now|today)|can'?t|won'?t|i'?ll pass|later|maybe another)\b`)
)

func agreesToComeAlong(n NPC, p Ped, trigger, reply string) bool {
	if n.Following || n.Guard || p.Follower || n.Police || p.Combat {
		return false
	}
	return comeAlongAsk.MatchString(trigger) && comeAlongYes.MatchString(reply) && !comeAlongNo.MatchString(reply)
}

var (
	carMateMu sync.Mutex
	carMates  = map[string]time.Time{} // ped -> last seen riding in the player's car
)

// noteCarMates (1.27, every second): who rides in the player's car.
func noteCarMates(s *Snapshot) {
	if s == nil || !s.Player.Veh {
		return
	}
	carMateMu.Lock()
	for _, p := range s.Peds {
		if p.Inpv && !p.Dead {
			carMates[p.ID] = time.Now()
		}
	}
	carMateMu.Unlock()
}

// rideMate: someone in the player's car now, or who was in it in the last two minutes and is within 15 m.
func rideMate(s *Snapshot, open []Ped) string {
	best, bt := "", time.Time{}
	carMateMu.Lock()
	defer carMateMu.Unlock()
	for _, p := range open {
		t, ok := carMates[p.ID]
		if (p.Inpv && s.Player.Veh) || (ok && time.Since(t) < 2*time.Minute && s.distToPlayer(p) <= 15) {
			if p.Inpv && s.Player.Veh {
				t = time.Now()
			}
			if t.After(bt) {
				best, bt = p.ID, t
			}
		}
	}
	return best
}

// namesSomeoneElse: the line names (or addresses by role) someone other than id.
func namesSomeoneElse(open []Ped, id, low string) bool {
	for _, p := range open {
		if p.ID == id {
			continue
		}
		on := npcSnapshot(p.ID)
		first := strings.ToLower(strings.Fields(on.Name + " x")[0])
		if len(first) > 2 && first != "someone" && first != "stranger" && strings.Contains(low, first) {
			return true
		}
		if on.Police && (strings.Contains(low, "officer") || strings.Contains(low, "cop")) {
			return true
		}
	}
	return false
}

// answersOwnLine: the trigger quotes something this speaker said themselves a moment ago.
func answersOwnLine(speaker, trigger string) bool {
	n := npcSnapshot(speaker)
	tl := strings.ToLower(trigger)
	for i, k := len(n.History)-1, 0; i >= 0 && k < 2; i-- {
		h := n.History[i]
		if h.Speaker != n.Name {
			continue
		}
		k++
		l := strings.ToLower(strings.TrimSpace(h.Text))
		if len(l) >= 12 && strings.Contains(tl, l) && !strings.Contains(tl, strings.ToLower(playerName())+":") {
			return true
		}
	}
	return false
}

// promptExtras (1.31): the plugin context lines plus ViceNet's own notes for this line: a chance run-in, what
// they said lately (variety), and what was just said in their group chats.
func promptExtras(n NPC, speaker, target string) []string {
	out := append(holdNote(speaker), pluginContextFor(speaker)...) // hand in hand with the player right now
	out = append(out, runInFor(speaker, target)...)
	out = append(out, varietyNote(n)...)
	out = append(out, repeatedTopicNote(n)...) // (2.0.31)
	out = append(out, fearNote(speaker)...)    // (2.2.11) scared: the danger comes first
	if target == "player" {
		out = append(out, introNote(speaker)...) // (2.2.15) an intro still owed: their answer starts with it
	}
	out = append(out, gameMoodNote(speaker)...) // (2.1.95)
	out = append(out, aftershockNote(speaker)...)
	out = append(out, bizVisitorNote(speaker)...) // (2.1.95) a business visitor knows why they're here
	out = append(out, questPersonNote(n)...)      // (2.2.6) a quest they're part of (giver, someone to convince...)
	out = append(out, assistAskNote(n)...)        // (2.2.38) their ask for help, waiting on the answer
	out = append(out, onDutyNote(n)...)           // (2.2.10) on duty: the job shapes everything; their work outfit
	out = append(out, placeInfoNote(n)...)        // (2.2.11) what the player wrote about the place they're at
	out = append(out, customerNote(speaker)...)   // (2.2.11) a walk-in customer and the staff serving them
	out = append(out, aggressorNote(speaker)...)  // (2.1.96) every one of a crew knows what they came for
	out = append(out, bondNote(speaker)...)       // (2.2.2) their family, partner, roommates, who they live with
	out = append(out, companionCalmNote(n)...)
	out = append(out, captiveNote(n)...)
	out = append(out, transportNote(n)...) // (2.0.34)
	out = append(out, recentActsNote(n.Key)...)
	out = append(out, rideNote(n.Key)...)
	out = append(out, travelNote(speaker)...)
	out = append(out, destNote(speaker)...)         // (2.0.12) where the player is driving them
	out = append(out, driveNote(n.Key, speaker)...) // (2.0.9) where they're driving and how close it is
	out = append(out, crashNote(speaker)...)        // (2.0.9) they keep hitting things
	out = append(out, ordealNote(speaker)...)       // (2.1.91) what just happened to them
	out = append(out, healthNote(speaker)...)
	out = append(out, wantedNote(speaker)...)
	// (2.1.64) their job for you is in the bio itself now (jobSection), in every prompt
	out = append(out, staffNote(n)...)        // (2.1.60) your companions know your staff
	out = append(out, bizNote(n)...)          // (2.1.60) and what's going on at your place
	out = append(out, defeatNote(speaker)...) // (2.1.47)
	out = append(out, trunkNote()...)         // (2.1.50)
	out = append(out, backNote(n)...)
	out = append(out, fixationNote(n)...)
	out = append(out, playerKnownNote(n, target)...) // (2.0.16)
	out = append(out, carOwnNote(speaker)...)        // (2.0.16) their own car or not
	out = append(out, playerCarNote(n)...)           // (2.0.56) the player's car stolen or not
	out = append(out, textsNote(n)...)               // (2.0.78) what you just texted about (a meeting's reason)
	out = append(out, carAreaNote(n)...)             // (2.0.83) your car against the neighbourhood
	out = append(out, driveNagNote(n)...)            // (2.0.83) the driving's been commented on enough
	out = append(out, playerMoneyNote(n)...)         // (2.0.56) the player's money
	out = append(out, moneyNote(n)...)               // (2.1.28) their own money, disposition and self-preservation
	out = append(out, visitIntentNote(n)...)         // (2.1.31) they came on their own, and why
	out = append(out, modMetaNotes(n)...)            // (2.1.28) mods' fields marked for the prompt
	out = append(out, areaNote(n)...)                // (2.1.2) the county / town / district you are in
	out = append(out, layingLowNote(n)...)           // (2.1) hiding from a police search together
	out = append(out, fightFocusNote(n)...)          // (2.1.40) in a fight, talk is about the fight
	out = append(out, recentActionNote(speaker)...)  // (2.1.40) what they just did comes first
	if kd := knownDeathsNote(n); kd != "" {          // (2.1.40) who they know is dead
		out = append(out, kd)
	}
	out = append(out, carConditionNote(speaker)...) // (2.0.18) flat tyre, a door open
	out = append(out, formationNote(n)...)          // (2.0.19) how they're walking with the player
	out = append(out, storyNote(n)...)              // (2.0.19) the player's criminal profile, their partner
	out = append(out, backGunNotes(n)...)           // long guns in plain view, theirs and other people's
	out = append(out, hotWordsNote()...)
	out = append(out, trespassNote(n)...) // (2.1.90) where the player has been warned off
	out = append(out, togetherNote(n)...) // (2.1.90) how long with the player, what happened together
	if C().CausalContext {
		out = append(out, causalContext(speaker)...) // (2.2.28) what they saw happen, where their things came from
	}
	out = append(out, situationNote(speaker)...) // (2.2.29) the situation as they know it
	out = append(out, relAttrNote(n)...)         // (2.2.29) how they see the player, in numbers, and what it means
	out = append(out, offerNote(speaker)...)     // (2.2.29) something to ask, or that they need nothing
	out = append(out, stealthNote(n)...)         // (2.2.31) sneaking: short, whispered
	return append(out, groupChatNote(n.Key, target)...)
}

// pickedTalk (2.0.0): NPCs the player picked by hand under the text box, and when.
var pickedTalk sync.Map

func pickedRecently(id string) bool {
	v, ok := pickedTalk.Load(id)
	return ok && time.Since(v.(time.Time)) < 20*time.Second
}

// carCommand (2.0.6, radio removed in 2.0.7): text box commands for the car the player sits in, also as a
// passenger: /windows down|up, /lights on|off. Radio is no longer a typed command: the plugin now reads the
// game's own radio hotkey/button directly (passengerRadioTick in vicenet.cpp), so it works as a passenger
// the same way it already works for the driver, whatever it's bound to.
func carCommand(text string) bool {
	f := strings.Fields(strings.ToLower(text))
	if len(f) < 1 || !strings.HasPrefix(f[0], "/") {
		return false
	}
	f1 := ""
	if len(f) > 1 {
		f1 = f[1]
	}
	var what string
	switch strings.TrimPrefix(f[0], "/") {
	case "window", "windows":
		what = "windows_" + map[bool]string{true: "down", false: "up"}[f1 == "down" || f1 == "open"]
	case "light", "lights", "headlights":
		what = "lights_" + map[bool]string{true: "on", false: "off"}[f1 == "on"]
	default:
		return false
	}
	if s := currentWorld(); s == nil || !s.Player.Veh {
		notify("You're not in a car")
		return true
	}
	sendCmd("VEHCTL", what)
	addEvent(currentWorld(), "player_car_control", "vehctl", 5*time.Second, 1, playerName()+" "+strings.ReplaceAll(strings.ReplaceAll(what, "_", " "), "windows", "put the windows"), 0, 0, 0, []string{"player"}, false)
	return true
}

// keepFacing (2.2.4): two people talking look at each other the whole time the line lasts (the speaker at who they
// talk to, and an NPC listener back at the speaker), companions included: the face/look-at the game gives lasts
// 3.5 s, so it's given again every 3 s while the line is heard. Not someone who's walking, in a car, fighting,
// fleeing or cowering (they're busy, or too scared to stand and look).
func keepFacing(speaker, target string) {
	if speaker == "" || target == "" || speaker == target || target == "self" || target == "phone" {
		return
	}
	can := func(s *Snapshot, id string) bool {
		p, ok := s.ped(id)
		if !ok || p.Dead || p.Veh || p.Ragdoll || unconscious(p) || p.Shoot {
			return false
		}
		// (2.2.6) combat, flee or cower flags with nothing around they could see or hear don't stop the look
		if (p.Combat || p.Flee || p.Cow) && threatPerceived(s, p) {
			return false
		}
		return p.Mv == "" || p.Mv == "still" || ((p.Flee || p.Cow) && !threatPerceived(s, p))
	}
	// the line is written and voiced first (the first look is the one dialogue sends): wait for it to be heard
	for t0 := time.Now(); !pedSpeakingNow(speaker); time.Sleep(250 * time.Millisecond) {
		if time.Since(t0) > 15*time.Second {
			return
		}
	}
	start := time.Now()
	for time.Since(start) < 25*time.Second && pedSpeakingNow(speaker) {
		s := currentWorld()
		if s != nil {
			ft := target
			if ft == "player" {
				ft = noID
			}
			if can(s, speaker) && (target == "player" || !walksWith(speaker, target) || !moving(s, speaker)) {
				sendCmd("ACT", "face", speaker, ft, "")
			}
			if target != "player" && can(s, target) {
				sendCmd("ACT", "face", target, speaker, "")
			}
		}
		time.Sleep(3 * time.Second)
	}
}

func moving(s *Snapshot, id string) bool {
	p, ok := s.ped(id)
	return ok && p.Mv != "" && p.Mv != "still"
}

var replyLabelRe = regexp.MustCompile(`(?i)^\s*\**\s*(THOUGHT|TONE|EMOTE|ACTION|VIBE)\s*\**\s*:`)

// lineReady (2.2.17): while a reply streams in, the part that can be spoken now: the line itself is written and
// the next labelled line (THOUGHT, EMOTE, ACTION, VIBE, or TONE after it) has begun. A TONE line has to be
// complete (the voice needs it). With the reply ordered TONE, line, THOUGHT..., this is about a third of the way in.
func lineReady(sofar string) (string, bool) {
	lines := strings.Split(sofar, "\n")
	complete := len(lines) - 1 // the last one may still be arriving
	speechSeen, toneDone := false, false
	var keep []string
	for i, l := range lines {
		if !speechSeen && toRefLineRe.MatchString(l) { // (2.2.39) "TO: A2" before the line: whole, then kept for splitTo
			if i >= complete {
				return "", false
			}
			keep = append(keep, l)
			continue
		}
		if !speechSeen && i >= complete && strings.HasPrefix(strings.ToUpper(strings.TrimLeft(l, " *")), "TO") && len(strings.TrimSpace(l)) < 9 {
			return "", false // "TO: A" still arriving
		}
		lab := replyLabelRe.FindStringSubmatch(l)
		if lab == nil {
			if i >= complete { // a line still being written: wait for it
				return "", false
			}
			if strings.TrimSpace(l) != "" {
				speechSeen = true
			}
			keep = append(keep, l)
			continue
		}
		name := strings.ToUpper(lab[1])
		if speechSeen {
			if name == "TONE" && i >= complete {
				return "", false // the tone after the line: wait until it's whole
			}
			if name == "TONE" {
				keep = append(keep, l)
				toneDone = true
			}
			if !toneDone {
				return "", false // no tone yet (an older reply order): the whole reply is used
			}
			return strings.Join(keep, "\n"), true
		}
		if name == "TONE" {
			if i >= complete {
				return "", false
			}
			toneDone = true
		}
		if name == "THOUGHT" && i >= complete {
			return "", false
		}
		keep = append(keep, l)
	}
	return "", false
}
