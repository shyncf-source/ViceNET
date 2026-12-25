package main

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The Game Master picks two people standing near each other and has them talk.

var (
	gmPairHistory = map[string][]string{} // pair key -> earlier lines
	gmNext        time.Time
	gmForce       = make(chan struct{}, 1)
)

// gmTopicNext (1.17): the topic the next forced scene is about (the Intel Director's stories); "" = the Game
// Master decides.
var (
	gmTopicMu   sync.Mutex
	gmTopicNext string
	gmPairNext  [2]string
)

func triggerGameMasterTopic(topic, a, b string) {
	gmTopicMu.Lock()
	gmTopicNext, gmPairNext = topic, [2]string{a, b}
	gmTopicMu.Unlock()
	triggerGameMaster()
}

func triggerGameMaster() {
	select {
	case gmForce <- struct{}{}:
	default:
	}
}

func runGameMaster() {
	gmNext = time.Now().Add(45 * time.Second)
	t := time.NewTicker(2 * time.Second)
	for {
		forced := false
		select {
		case <-t.C:
		case <-gmForce:
			forced = true
		}
		c := C()
		if !forced && (!c.GameMaster || time.Now().Before(gmNext) || !isConnected()) {
			continue
		}
		interval := float64(c.GMInterval)
		if interval < 10 {
			interval = 10
		}
		// (1.17) chatty places (bars, restaurants, beaches, shops with staff) get scenes far more often; banks,
		// offices and government buildings less
		if s := currentWorld(); s != nil {
			interval /= placeChatterAround(s)
			if interval < 8 {
				interval = 8
			}
		}
		// ±30% so it doesn't feel clockwork.
		gmNext = time.Now().Add(time.Duration(interval*(0.7+0.6*rand.Float64())) * time.Second)
		if speechBusy() && !forced {
			continue
		}
		if fightAround(currentWorld()) && !forced { // (2.1.40) no scenes or check-ins in a fight
			continue
		}
		f := forced
		requestSpeak(P1Directed, "gm", "Game Master scene", 0, func(t *SpeechTurn) {
			if ok := gmConversation(); !ok && f {
				logf("Game Master: nobody nearby to start a conversation") // (1.26) the log only, no notice
			}
		})
	}
}

func eligibleForGM(p Ped, s *Snapshot) bool {
	if _, af := afraidState(p.ID); af { // (2.2.11) scared people don't start a chat about something else
		return false
	}
	if (p.Follower || p.Guard) && C().CrouchSilence && s.Player.Stealth {
		return false // (2.1.90) you're crouched: your companions keep quiet
	}
	if _, agg := aggressorOf(p.ID); agg {
		return false // (2.1.96) people who came to hurt someone don't stop for a chat about the weather
	}
	if _, vis := bizLive.Load(p.ID); vis {
		return false // (2.1.96) nor business visitors, who are here for something
	}
	return p.Human && !p.Dead && !p.Combat && !p.Flee && !p.Ragdoll && !unconscious(p) && !p.Shoot && !p.Prot && s.distToPlayer(p) <= nearbyR() &&
		!(justPlacedNear(p.ID) && s.distToPlayer(p) > 6) // (2.0.38) someone just put near you: you go to them
}

// gmConversation picks a pair and plays their exchange. Returns false if no pair was found.
func gmConversation() bool {
	s := currentWorld()
	if s == nil {
		return false
	}
	if st := partyStealthState(); st == "Stealth" || st == "Cautious" || st == "Recovering" { // (2.2.31) sneaking: no scenes
		return false
	}
	var cands []Ped
	for _, p := range s.Peds {
		if p.PC != 0 && !p.Follower && !p.Guard && s.distToPlayer(p) < 20 {
			return false // a story character right here (not just tagging along): stay out of the scene
		}
	}
	for _, p := range s.Peds {
		if eligibleForGM(p, s) {
			cands = append(cands, p)
		}
	}
	type pair struct {
		a, b Ped
		d    float64
	}
	var pairs []pair
	for i := range cands {
		for j := i + 1; j < len(cands); j++ {
			a, b := cands[i], cands[j]
			d := dist(a.X, a.Y, a.Z, b.X, b.Y, b.Z)
			if d > 9 || a.Veh != b.Veh || isolatedFromPed(a, b) {
				continue
			}
			// (2.2.21) someone still in a conversation with the player (one of the last 3 they talked with, still
			// in earshot) waits for the player: no side scene with another stranger (Amanda and Julie were pulled
			// into one about the job he was pitching them, right in front of him). One of the player's companions
			// may still talk with them (joining in), and companions still chat with each other.
			comp := func(p Ped) bool { return p.Follower || p.Guard }
			if (!comp(a) && !comp(b)) && (inPlayerConvo(s, a.ID) || inPlayerConvo(s, b.ID)) {
				continue
			}
			// (1.17) chatty people (staff at work, people in social places) first; guards last
			ch := (chattiness(a) + chattiness(b)) / 2
			pairs = append(pairs, pair{a, b, (d + 0.3*(s.distToPlayer(a)+s.distToPlayer(b))) / math.Max(0.2, ch)})
		}
	}
	if len(pairs) == 0 {
		return false
	}
	// Random among the best few, so it isn't always the same two.
	for i := 1; i < len(pairs); i++ {
		for j := i; j > 0 && pairs[j].d < pairs[j-1].d; j-- {
			pairs[j], pairs[j-1] = pairs[j-1], pairs[j]
		}
	}
	k := len(pairs)
	if k > 3 {
		k = 3
	}
	pr := pairs[rand.Intn(k)]
	gmTopicMu.Lock()
	forcedTopic, want := gmTopicNext, gmPairNext
	gmTopicNext, gmPairNext = "", [2]string{}
	gmTopicMu.Unlock()
	fromAgency := false
	// (2.1.35) an Agency conversation lined up for two people who are a pair here: this scene is theirs
	if want[0] == "" {
		pairOf := func(a, b string) (int, bool) {
			for i, x := range pairs {
				if (x.a.ID == a && x.b.ID == b) || (x.a.ID == b && x.b.ID == a) {
					return i, true
				}
			}
			return 0, false
		}
		if q := agTakePair(func(a, b string) bool { _, ok := pairOf(a, b); return ok }); q != nil {
			i, _ := pairOf(q.Speaker, q.With)
			pr, forcedTopic, fromAgency = pairs[i], q.Direction, true
			publish("gm", "Game Master", "Scene from Agency ("+q.Lens+"): "+npcName(q.Speaker)+" and "+npcName(q.With), nil)
		}
	}
	if want[0] != "" {
		for _, x := range pairs {
			if (x.a.ID == want[0] && x.b.ID == want[1]) || (x.a.ID == want[1] && x.b.ID == want[0]) {
				pr = x
			}
		}
	}
	// (2.2.11) a scared person isn't in the mood for a chat (unless it's about what scared them, which the
	// reactions cover)
	if _, af := afraidState(pr.a.ID); af {
		return false
	}
	if _, af := afraidState(pr.b.ID); af {
		return false
	}
	if !claim(pr.a.ID) {
		return true
	}
	defer release(pr.a.ID)
	if !claim(pr.b.ID) {
		return true
	}
	defer release(pr.b.ID)

	ensureQuickBio(pr.a.ID, 3*time.Second)
	ensureQuickBio(pr.b.ID, 3*time.Second)
	na, nb := npcSnapshot(pr.a.ID), npcSnapshot(pr.b.ID)
	if na.Name == "someone" {
		getNPC(pr.a.ID)
		na = npcSnapshot(pr.a.ID)
	}
	if nb.Name == "someone" {
		getNPC(pr.b.ID)
		nb = npcSnapshot(pr.b.ID)
	}
	key := pr.a.ID + pr.b.ID
	c := C()
	maxLines := c.GMMaxLines
	if maxLines < 2 {
		maxLines = 2
	}
	if ap := pluginByID("agency"); fromAgency && ap != nil { // (2.1.40) Agency's talks are kept short
		if m := int(ap.num("conversation_lines")); m >= 2 && m < maxLines {
			maxLines = m
		}
	}
	// (2.2.11) two of your people on shift at the same place mostly talk shop; the manager runs the crew
	workTopic := false
	if forcedTopic == "" {
		if t := workTalkTopic(na, nb, s); t != "" {
			forcedTopic, workTopic = t, true
		}
	}
	scene, _ := sceneDescription()
	bioA := bioText(na) + "\nRight now: " + pedState(pr.a)
	bioB := bioText(nb) + "\nRight now: " + pedState(pr.b)
	// (1.18) what each can tell about the other, their usual day, and whether they're out of their area
	extraFor := func(n NPC, me, other Ped) string {
		var x []string
		if t := targetPublicText(me.ID, other.ID); t != "" {
			x = append(x, "What they can tell about the other one: "+t)
		}
		if u := scheduleText(n, s); u != "" {
			x = append(x, "Their usual day:\n"+u)
		}
		if u := unfamiliarText(n, me); u != "" {
			x = append(x, strings.Replace(u, "You're", "They're", 1))
		}
		if len(x) == 0 {
			return ""
		}
		return "\n" + strings.Join(x, "\n")
	}
	bioA += extraFor(na, pr.a, pr.b)
	bioB += extraFor(nb, pr.b, pr.a)
	heardLines := heardAround(pr.a.X, pr.a.Y, pr.a.Z, 8, 10*time.Minute)
	heard := dialogueText(heardLines)
	// (2.1.74) the player within earshot: the scene isn't about them (the plan gets it too, so no topic like "the
	// stranger's spending habits" is picked while you stand there)
	hereNote := playerRightHereNote(s, []string{pr.a.ID, pr.b.ID})
	if hereNote != "" {
		scene += "\n(" + hereNote + " Pick a topic that isn't " + playerName() + " or anything " + playerName() + " just said.)"
		// (2.2.21) and what the player just said isn't in what the scene is made from at all: nobody gossips about a
		// conversation while the one who had it stands there
		heard = dialogueText(withoutPlayerTalk(heardLines))
	} else if len(heardLines) > 0 {
		// the player has walked off: if they bring it up, who said what stays straight
		heard = labelledPlayerTalk(heardLines) + "\n(Lines marked [THE PLAYER] were said by " + playerName() + ", not by the person they were said to. Only someone who was there tells it as their own; get who said what right.)"
	}
	// SkyrimNet's gamemaster_evaluation role decides whether a scene fits and what it's about.
	topic := forcedTopic
	planEvents := heardEvents(recentEvents("", 6), pr.a, pr.b)
	if hereNote != "" {
		planEvents = eventsWithoutPlayerTalk(planEvents)
	}
	// (2.2.28) what both of them saw in the last 15 minutes and haven't talked about yet, best first; and what only
	// one of them saw (they can tell the other, the other doesn't know it)
	devText := ""
	var devBoth []wmEntry
	if C().GMDevelopments {
		var onlyA, onlyB []wmEntry
		devBoth, onlyA, onlyB = gmSharedDevelopments(pr.a.ID, pr.b.ID, 4)
		var dl []string
		for _, x := range devBoth {
			dl = append(dl, "- (both saw it, "+wmAgo(x.At)+") "+x.Text)
		}
		for _, x := range onlyA {
			dl = append(dl, "- (only "+na.Name+" saw it, "+wmAgo(x.At)+"; "+nb.Name+" doesn't know unless told) "+x.Text)
		}
		for _, x := range onlyB {
			dl = append(dl, "- (only "+nb.Name+" saw it, "+wmAgo(x.At)+"; "+na.Name+" doesn't know unless told) "+x.Text)
		}
		if len(dl) > 0 {
			devText = "Recent developments, most worth talking about first (not talked about yet):\n" + strings.Join(dl, "\n") + "\n"
		}
	}
	if topic == "" && roleUsable("gamemaster_evaluation") {
		plan, err := chat("gamemaster_evaluation", []Msg{{Role: "user", Content: renderPrompt("gm_plan.tmpl", map[string]any{
			"World": worldContext(s), "Scene": scene, "Events": devText + eventLines(planEvents), "Heard": heard,
			"A": describePersona(na) + "; " + pedState(pr.a), "B": describePersona(nb) + "; " + pedState(pr.b),
		})}}, na.Name+" & "+nb.Name)
		if err == nil {
			up := strings.ToUpper(strings.TrimSpace(plan))
			if strings.HasPrefix(up, "NONE") {
				publish("gm", "Game Master", "No scene between "+na.Name+" and "+nb.Name, nil)
				return true
			}
			if i := strings.Index(up, "TOPIC:"); i >= 0 {
				topic = strings.TrimSpace(plan[i+6:])
			}
		}
	}
	// (2.2.21) a topic built on what the player just said, while the player is right here ("Julie's robbery
	// proposal" picked by two strangers standing next to him): not played
	if hereNote != "" && !workTopic && topicFromPlayerTalk(topic) {
		publish("gm", "Game Master", "No scene between "+na.Name+" and "+nb.Name+": \""+topic+"\" is about what "+playerName()+" just said, and "+playerName()+" is right here", nil)
		return true
	}
	publish("gm", "Game Master", "Scene: "+na.Name+" and "+nb.Name+map[bool]string{true: " — " + topic, false: ""}[topic != ""], nil)
	maskID := pr.a.ID // neither of them knows the player's name: the scene doesn't either
	if knowsPlayerName(pr.a.ID) || knowsPlayerName(pr.b.ID) {
		maskID = "player"
	}
	// (2.1.29) only one of them knows it: the other must not say it
	if ka, kb := knowsPlayerName(pr.a.ID), knowsPlayerName(pr.b.ID); ka != kb && playerFirstName() != "" {
		knower, other := na.Name, nb.Name
		if kb {
			knower, other = nb.Name, na.Name
		}
		scene += "\n(Only " + knower + " knows " + playerName() + "'s name; " + other + " doesn't, so " + other + " never says it.)"
	}
	// people neither of them knows: by their look, not their name
	gmEvents := devText + eventLines(planEvents)
	if sit := gmSituationText(pr.a.ID, pr.b.ID); sit != "" { // (2.2.29) the situation as each of them knows it
		scene += "\n(What's going on, as each of them knows it:\n" + sit + ")"
	}
	gmMarkDiscussed(pr.a.ID, pr.b.ID, devBoth) // (2.2.28) not offered to these two again for an hour
	if s != nil {                              // (2.1.32) he or she for both of them, you, and the people around
		pa := map[bool]string{true: "he/him", false: "she/her"}
		scene += "\n(" + na.Name + ": " + pa[pr.a.Male] + "; " + nb.Name + ": " + pa[pr.b.Male] + ". " + pronounNote(s, pr.a.ID, []string{pr.b.ID}, nil) + ")"
	}
	if note := earshotNote(s, []string{pr.a.ID, pr.b.ID}, ""); note != "" { // (2.1.45)
		scene += "\n(" + note + ")"
	}
	if s != nil {
		both := map[string]bool{pr.a.ID: true, pr.b.ID: true}
		ma, mb := npcNameMaskerX(s, pr.a.ID, both), npcNameMaskerX(s, pr.b.ID, both)
		gmEvents = mb(ma(gmEvents))
		heard = mb(ma(heard))
		topic = mb(ma(topic)) // (2.1.94) the topic named people too ("Renee Pierce's horn honking")
	}
	out, err := chatL("default", maskPlayerName(maskID, []Msg{{Role: "user", Content: renderPrompt("gm_conversation.tmpl", map[string]any{
		"Setting": renderPrompt("setting.tmpl", nil), "Player": playerName(), "World": worldContext(s), "Scene": scene,
		"Events": gmEvents, "Heard": heard, "A": bioA, "B": bioB, "Topic": topic,
		"MannerA": mannerFor(na, pr.a.ID), "MannerB": mannerFor(nb, pr.b.ID),
		"History": strings.Join(gmPairHistory[key], "\n"), "MinLines": 2, "MaxLines": maxLines,
		"ThoughtsOn": thoughtRoll(), "Familiarity": familiarityText(pr.a.ID, pr.b.ID), "Place": placeMood(pr.a),
	})}}), na.Name+" & "+nb.Name)
	if err != nil {
		publish("system", "", "Game Master AI error: "+err.Error(), nil)
		return true
	}
	gmCall := lastCallFor(na.Name + " & " + nb.Name)
	lines := parseGMLines(out, maxLines)
	if hereNote != "" { // (2.1.74) lines about the player as if they weren't there aren't said
		kept := lines[:0]
		for _, l := range lines {
			if aboutPlayerThird(l.text) || retellsPlayerTalk(l.text) {
				docWrite("guardrail", fmt.Sprintf("scene line about %s in the third person while they're right there, dropped: %s", playerName(), l.text))
				continue
			}
			kept = append(kept, l)
		}
		if len(kept) < 2 && len(lines) >= 2 {
			docWrite("guardrail", "the scene was about "+playerName()+" while they stood right there: not played")
			return true
		}
		lines = kept
	}
	// (2.1.85) and about anyone else standing right there (companions gossiping about each other in front of each
	// other): those lines aren't said either
	if present := presentNames(s, []string{pr.a.ID, pr.b.ID}); len(present) > 0 && len(lines) > 0 {
		kept := lines[:0]
		n0 := len(lines)
		for _, l := range lines {
			if who := aboutPresentThird(l.text, present); who != "" {
				docWrite("guardrail", fmt.Sprintf("scene line about %s in the third person while they're right there, dropped: %s", who, l.text))
				continue
			}
			kept = append(kept, l)
		}
		if len(kept) < 2 && n0 >= 2 {
			docWrite("guardrail", "the scene was about someone standing right there: not played")
			return true
		}
		lines = kept
	}
	// (2.1.91) lines already said lately (by anyone) aren't said again
	if len(lines) > 0 {
		kept := lines[:0]
		n0 := len(lines)
		for _, l := range lines {
			if repeatsRecent(l.text) {
				docWrite("guardrail", "scene line said before lately, dropped: "+l.text)
				continue
			}
			kept = append(kept, l)
		}
		if len(kept) < 2 && n0 >= 2 {
			docWrite("guardrail", "the scene was mostly lines said before: not played")
			return true
		}
		lines = kept
	}
	if len(lines) == 0 {
		return true
	}
	if c.DialectPass && c.TranslatorScenes {
		lines = dialectGM(na, nb, pr.a.ID, pr.b.ID, lines)
	}
	// Both stop, face each other and keep together while they talk (the conversation package).
	applyTalkPackage(pr.b.ID, pr.a.ID)
	walkOverToTalk(pr.a.ID, pr.b.ID) // (2.1.78) the one starting it goes over to the other first
	applyTalkPackage(pr.a.ID, pr.b.ID)
	applyTalkPackage(pr.b.ID, pr.a.ID)
	startHP, sceneAt := map[string]int{}, time.Now()
	if s0 := currentWorld(); s0 != nil {
		for _, id := range []string{pr.a.ID, pr.b.ID} {
			if p, ok := s0.ped(id); ok {
				startHP[id] = p.HP
			}
		}
	}
	for _, l := range lines {
		if p0Active.Load() > 0 {
			break // the player started talking: the overheard scene stops
		}
		if stop, why := sceneInterrupted(pr.a.ID, pr.b.ID, startHP, sceneAt); stop { // (2.1.40) not carrying on through it
			publish("gm", "Game Master", "Scene between "+na.Name+" and "+nb.Name+" stopped: "+why, nil)
			break
		}
		if l.b {
			applyTalkPackage(pr.b.ID, pr.a.ID)
		} else {
			applyTalkPackage(pr.a.ID, pr.b.ID)
		}
		id, n := pr.a.ID, na
		if l.b {
			id, n = pr.b.ID, nb
		}
		to := pr.b.ID // (2.2.35) said to the other one of the pair
		if l.b {
			to = pr.a.ID
		}
		l.text = naturalizeUnknownReferences(id, to, l.text)                                                                                              // (2.1.94) no names of people they don't know
		l.text = capRoleplay(npcSnapshot(id), stripSpokenNumber(npcSnapshot(id), tameSpanish(npcSnapshot(id), tameFillers(npcSnapshot(id), l.text)), "")) // (1.25) the same filler limits as one-on-one talk; (2.0.61) no phone numbers
		if l.text == "" {
			continue
		}
		if volumeOf(l.tone, false) == "shout" && !strings.HasSuffix(l.text, "!") {
			l.text = strings.TrimRight(l.text, ".?, ") + "!"
		}
		addHistory(id, n.Name, l.text)
		other := pr.b.ID
		if l.b {
			other = pr.a.ID
		}
		addHistory(other, n.Name, l.text)
		addDialogue(id, other, l.text, "gm", false, "")
		keepThought(id, l.thought, l.text, other)
		gmPairHistory[key] = append(gmPairHistory[key], map[bool]string{false: "A", true: "B"}[l.b]+": "+l.text)
		publish("speech", n.Name, l.text, map[string]any{"gm": true, "call": gmCall})
		if volumeOf(l.tone, false) == "shout" {
			go shoutHeard(id, other, l.text)
		}
		sayToneAndWait(id, n.Name, l.text, l.tone, n)
	}
	if len(gmPairHistory[key]) > 16 {
		gmPairHistory[key] = gmPairHistory[key][len(gmPairHistory[key])-16:]
	}
	addMemory(pr.a.ID, "chatted with "+nb.Name)
	addMemory(pr.b.ID, "chatted with "+na.Name)
	return true
}

type gmLine struct {
	b       bool
	text    string
	tone    string
	thought string // 1.17: what they thought right before saying it
}

var gmThoughtRe = regexp.MustCompile(`(?i)^\s*\**\s*([AB])\s*[-–( ]\s*(?:thought|thinks)\s*\)?\s*[:\-–]\s*(.+)$`)

// (2.1.31) only markdown bold ("**A:**") is stripped around the label: a single "*" after the colon opens a
// roleplay beat ("B: *laughs* Mmm"), and eating it made the beat part of the spoken line (read out by the voice)
var gmLineRe = regexp.MustCompile(`^\s*(?:\*\*)?\s*([AB])\s*(?:\*\*)?\s*[:\-–]\s*(?:\*\*(?:\s|$))?\s*(.+)$`)

func parseGMLines(out string, max int) []gmLine {
	var lines []gmLine
	pending := map[string]string{}
	for _, raw := range strings.Split(out, "\n") {
		if t := gmThoughtRe.FindStringSubmatch(raw); t != nil {
			pending[strings.ToUpper(t[1])] = strings.Trim(strings.TrimSpace(t[2]), "\"*")
			continue
		}
		m := gmLineRe.FindStringSubmatch(raw)
		if m == nil {
			continue
		}
		body, tone := splitTone(m[2])
		t := cleanSpeech(body)
		if t == "" {
			continue
		}
		lines = append(lines, gmLine{b: m[1] == "B", text: t, tone: tone, thought: pending[m[1]]})
		delete(pending, m[1])
		if len(lines) >= max {
			break
		}
	}
	return lines
}

// ---------------------------------------------------------------- reacting on their own (1.5)

// runGMReactions: the Game Master doesn't only start NPC-to-NPC chats on a timer: when something is said
// (a vanilla game line, written down from the game's audio) or happens nearby, someone close may answer or
// comment on it by themselves, without the player starting anything.
var gmReactLast time.Time

func runGMReactions() {
	ch := subscribeEvents()
	for e := range ch {
		c := C()
		if !c.GameMaster || !c.GMReactions || !gameActive() {
			continue
		}
		if sil, _ := e.Data["silenced"].(bool); sil { // (2.1.91) nobody around heard a silenced gun
			continue
		}
		vanilla := e.Type == "vanilla_line"
		if !vanilla && !(e.Source == "builtin" && e.ShortLived && !e.Narrate && e.Importance >= 2) {
			continue
		}
		minGap := time.Duration(c.GMReactGapS) * time.Second
		if time.Since(gmReactLast) < minGap || speechBusy() || rand.Float64() > c.GMReactChance {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		x, y, z := e.X, e.Y, e.Z
		// (1.17) Where it happened: the speaker's own spot and building. People shut in a car or in another building
		// don't hear chatter from there; a real game event (a crash, shots, an explosion: importance 3+) gets
		// through to them. Closest first; for a line said by someone, people who know them are likelier to answer
		// and strangers only sometimes (more in chatty places).
		var orig Ped
		origOK := false
		if e.Originator != "" && e.Originator != "player" {
			orig, origOK = s.ped(e.Originator)
		}
		evIn := s.Player.Interior
		if origOK {
			evIn = intOf(orig)
		}
		bigEvent := !vanilla && e.Importance >= 3
		var best Ped
		bd := 1e9
		for _, p := range s.Peds {
			if !eligibleForGM(p, s) || p.ID == e.Originator || p.ID == e.Target {
				continue
			}
			if !bigEvent && (isolated(p, x, y, z, evIn) || (origOK && isolatedFromPed(p, orig))) {
				continue
			}
			d := dist(p.X, p.Y, p.Z, x, y, z)
			if d >= 12 || s.distToPlayer(p) > nearbyR() {
				continue
			}
			if vanilla && origOK {
				f := familiarity(p.ID, e.Originator)
				if f < 0.5 && rand.Float64() > 0.35*chattiness(p) {
					continue
				}
				d -= 6 * f // someone who knows them answers before a closer stranger
			}
			if d < bd {
				best, bd = p, d
			}
		}
		if bd >= 1e9 {
			continue
		}
		gmReactLast = time.Now()
		// (2.2.39) said to whoever it's about (the one who did it), or chosen (recipient.go): never the player just
		// because the one it was about isn't there (an unknown name, no record, gone)
		subj := e.Originator
		if subj != "" && subj != "player" && func() bool { p, ok := s.ped(subj); return !ok || p.Dead }() {
			subj = ""
		}
		to := autoRecipient(subj, firstNonEmpty(subj, e.Originator))
		trigger := e.Text
		if vanilla {
			trigger = e.Text + " (said near you; answer or comment only if you'd naturally do so, briefly)"
		}
		id := best.ID
		requestSpeak(P3Reaction, "", e.Text, 1, func(t *SpeechTurn) {
			getNPC(id)
			npcRespondT(id, to, trigger, 1, t)
		})
	}
}

// ---------------------------------------------------------------- companions (1.13)

// runGMFollowers: every gm_followers_s seconds (10-60, default 30) the Game Master looks at who's with the player
// (followers and bodyguards nearby) and decides whether one of them says something: to the player, to another
// companion, or nothing.
func runGMFollowers() {
	next := time.Now().Add(20 * time.Second)
	for {
		time.Sleep(time.Second)
		c := C()
		if !c.GameMaster || !c.GMFollowers || !gameActive() || time.Now().Before(next) {
			continue
		}
		next = time.Now().Add(time.Duration(c.GMFollowersS) * time.Second)
		if speechBusy() || p0Active.Load() > 0 || storyTalking() {
			continue
		}
		if C().CrouchSilence && crouching() { // (2.1.90) you're crouched: no check-ins
			continue
		}
		// (2.0.16) not while you're talking with them: the conversation runs itself; this fills the quiet
		if time.Since(lastPlayerLineAt()) < 25*time.Second { // (2.0.31) was 45 s: companions talk more
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		// (2.0.53) nothing going on (nothing happened around in the last 90 s, you haven't said anything for a
		// while): one unprompted companion line every follower_idle_s (4 min by default), not every check-in
		happening := somethingHappened(90 * time.Second)
		if !happening && time.Since(gmIdleTalkAt) < time.Duration(max(30, c.FollowerIdleS))*time.Second {
			continue
		}
		var comps []Ped
		for _, p := range s.Peds {
			if (p.Follower || p.Guard) && !p.Dead && !unconscious(p) && !p.Combat && s.distToPlayer(p) <= nearbyR() {
				comps = append(comps, p)
			}
		}
		var freeIDs map[string]bool
		// (2.1.55) a companion who spoke in the last 60 s (90 s when they're your only one) sits this check-in out
		{
			gap := checkInGap(len(comps))
			freeIDs = map[string]bool{}
			for _, p := range comps {
				if !spokeWithin(p.ID, gap) {
					freeIDs[p.ID] = true
				}
			}
			if len(freeIDs) == 0 {
				continue
			}
		}
		// (2.1.35) Agency lined something up in the background: this check-in uses it (a topic one of them
		// raises, or two of them talking), instead of the Game Master's own guess and its decision call
		{
			ids := map[string]bool{}
			for _, p := range comps {
				if freeIDs[p.ID] { // (2.1.55) only someone who hasn't just spoken raises it
					ids[p.ID] = true
				}
			}
			if len(ids) > 0 {
				var q *agLined
				if len(ids) > 1 && rand.Float64() < 0.5 {
					q = agTakeFor(ids, true)
				}
				if q == nil {
					q = agTakeFor(ids, false)
				}
				if q != nil {
					if !happening {
						gmIdleTalkAt = time.Now()
					}
					agSpeakLined(q)
					continue
				}
			}
		}
		// (1.25) each companion has a CHANCE of speaking up at this check-in (gm_followers_chance, scaled by how
		// talkative and extroverted they are); nobody rolls it: nothing is said and no AI call is made.
		var rolled []Ped
		for _, p := range comps {
			if freeIDs[p.ID] && rand.Float64() < talkChance(npcSnapshot(p.ID), c.GMFollowersChance) {
				rolled = append(rolled, p)
			}
		}
		if len(rolled) == 0 {
			continue
		}
		speakers := map[string]bool{}
		for _, p := range rolled {
			speakers[p.ID] = true
		}
		var others []Ped // (2.0.31) up to two people close by who aren't companions
		for _, p := range s.Peds {
			if len(others) >= 2 {
				break
			}
			if p.Human && !p.Dead && !p.Combat && !p.Flee && !p.Follower && !p.Guard && !p.Prot && p.PC == 0 && s.distToPlayer(p) <= 10 {
				others = append(others, p)
			}
		}
		crit := map[string]string{"none": "Nobody says anything right now: nothing worth saying, or they just spoke."}
		type pick struct{ a, b string }
		keys := map[string]pick{}
		cs := map[string]any{}
		for i, a := range comps {
			prof := shortProfile(a, s)
			cs[fmt.Sprintf("c%d", i+1)] = prof
			if !speakers[a.ID] {
				continue // in the scene (others can talk to them), but not the one speaking this time
			}
			k := fmt.Sprintf("c%d_player", i+1)
			crit[k] = fmt.Sprintf("%s says something to %s", prof["name"], playerName())
			keys[k] = pick{a.ID, "player"}
			for j, b := range comps {
				if i != j {
					k2 := fmt.Sprintf("c%d_c%d", i+1, j+1)
					crit[k2] = fmt.Sprintf("%s says something to %s (another companion)", prof["name"], npcName(b.ID))
					keys[k2] = pick{a.ID, b.ID}
				}
			}
			// (2.0.68) on their own: a call on their phone (we hear their side), or muttering to themselves
			k4 := fmt.Sprintf("c%d_phone", i+1)
			if !a.Veh && s.Player.Speed < 0.5 && !s.Player.Veh && time.Since(compPhoneAt) > 6*time.Minute {
				crit[k4] = fmt.Sprintf("%s gets on their phone for a short call with someone from their own life (only now and then, in a lull)", prof["name"])
				keys[k4] = pick{a.ID, "@phone"}
			}
			k5 := fmt.Sprintf("c%d_self", i+1)
			crit[k5] = fmt.Sprintf("%s mutters something to themselves (now and then: a thought out loud)", prof["name"])
			keys[k5] = pick{a.ID, "@self"}
			// (2.0.31) now and then someone else close by (a bartender, a passer-by, someone they know)
			for j, o := range others {
				k3 := fmt.Sprintf("c%d_o%d", i+1, j+1)
				crit[k3] = fmt.Sprintf("%s says something to %s, who's close by (only now and then, when it fits)", prof["name"], npcName(o.ID))
				keys[k3] = pick{a.ID, o.ID}
			}
		}
		scene, _ := sceneDescription()
		state := map[string]any{"companions": cs, "recent_dialogue": recentDialogueState(8), "recent_events": eventLines(recentEvents("", 5)),
			"location": describeLocation(s.Player.X, s.Player.Y, s.Player.Interior), "scene": scene}
		choice, err := decideOrMeta("companion_talk", state, DecisionQuestion{Type: "choice", Criteria: crit,
			Instructions: "You are the Game Master. Decide whether one of the player's companions says something now, and to whom. Companions are people spending time with the player, and being together is the point: they comment on the place and what's around (observations), people passing, what just happened, ask the player questions, share stories from their own life (funny ones too), tease each other. If the player mentioned a plan, they go with it and add to it. They don't push errands, food or drinks, or going somewhere else (least of all right after arriving somewhere) unless the player brought it up. Now and then, in a lull, one of them gets on their phone for a short call or mutters something to themselves, like real people do. The player not talking is normal (they're busy playing): nobody remarks on their silence, calls them quiet, or pushes them to answer a question they let go. Real people out together are quiet a lot of the time: when nothing new has happened, nobody saying anything (none) is usually right. Mostly they talk to the player and to each other (when there are two or more, they often talk to each other); only now and then to someone else close by. Their traits decide how chatty they are. (The Agency lenses may also have given one of them something on their mind: let them raise it.)"}, "Game Master (companions)")
		if err != nil {
			if rand.Float64() < 0.2 {
				continue
			}
			a := rolled[rand.Intn(len(rolled))]
			choice = ""
			for k, v := range keys {
				if v.a == a.ID && v.b == "player" {
					choice = k
				}
			}
		}
		pk, ok := keys[choice]
		if !ok {
			continue
		}
		if !happening {
			gmIdleTalkAt = time.Now()
		}
		if pk.b == "@phone" || pk.b == "@self" {
			companionAside(pk.a, pk.b == "@phone")
			continue
		}
		trig := fmt.Sprintf("(You're spending time with %s. Say something to %s now, naturally: something you notice around you, someone passing, what just happened, a question, a jab or a joke, a story from your own life. Not a new plan, an errand, food, or going somewhere else; not a question you already asked.)", playerName(), npcName(pk.b))
		publish("gm", "Game Master", npcName(pk.a)+" talks to "+npcName(pk.b), nil)
		a, b := pk.a, pk.b
		requestSpeak(P1Directed, "gmf", trig, 0, func(t *SpeechTurn) {
			if unpromptedHeld(a, "check-in") { // (2.1.55)
				return
			}
			npcRespondT(a, b, trig, 1, t)
		})
	}
}

var gmIdleTalkAt time.Time

var compPhoneAt time.Time // (2.0.68) the last companion phone call (one every 6 minutes at most)

// companionAside (2.0.68): a companion on their own for a moment: a short phone call with someone from their life
// (the phone scenario, and only their side heard), or a thought muttered to themselves.
func companionAside(id string, phone bool) {
	if phone && injuredNow(npcSnapshot(id)) {
		phone = false // (2.0.81) hurt: no phone call, they mutter instead
	}
	who := npcName(id)
	if phone {
		compPhoneAt = time.Now()
		h := bestPhoneScenario()
		if h == 0 {
			h = standCellphone // (2.0.86) stand_cellphone; 0x924F0761 is a pull-up bar here
		}
		sendCmd("ACT", "scenario", id, noID, fmt.Sprintf("%d:%d", h, 22000))
		publish("gm", "Game Master", who+" takes a call", nil)
		trig := fmt.Sprintf("(Your phone: you're on a short call with someone from your own life (a friend, family, work: whoever fits you), not %s. Say your side of it, in the moment, a line or two; we only hear you. Then you'll hang up.)", playerName())
		requestSpeak(P1Directed, "gmf", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
		return
	}
	publish("gm", "Game Master", who+" mutters to themselves", nil)
	trig := "(Mutter something to yourself, under your breath: a thought out loud about something around you or on your mind. Not to anyone; a few words.)"
	requestSpeak(P1Directed, "gmf", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
}

// somethingHappened (2.0.53): an event worth talking about (importance 2+, not just someone talking) in the last d.
func somethingHappened(d time.Duration) bool {
	evMu.Lock()
	defer evMu.Unlock()
	cut := time.Now().Add(-d)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Time.Before(cut) {
			break
		}
		if e.Importance >= 2 && !strings.HasPrefix(e.Type, "dialogue") && e.Kind != "speech" && e.Type != "memory_created" && !strings.HasPrefix(e.Type, "package") {
			return true
		}
	}
	return false
}
