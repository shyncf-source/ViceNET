package main

// (2.2.38) Asked for help in person.
//
// Someone the player knows (a contact: not a stranger, an enemy or a companion), talking with them, can ask for
// help with something of theirs (RequestAssistance). IntelEngine writes the job from who they are, the same way
// as a texted one, using only steps the game can check; they then say it to the player's face, and the offer waits
// on the player's answer in conversation: AcceptAssistanceQuest / DeclineAssistanceQuest, which only stand when
// the player really said yes or no (their last line to that person). No text, one notice. Finishing it moves how
// the person sees the player once per job (the relationship ledger: less each time for the same kind of thing).

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	ipMu     sync.Mutex
	ipOffers = map[string]string{}    // giver key -> quest id offered in person, waiting on the answer
	ipLast   = map[string]time.Time{} // giver key -> when they last asked
	ipBusy   = map[string]bool{}      // giver key -> a job is being written for them
)

// inPersonOffer: the quest the speaker asked the player about in person and that still waits on an answer.
func inPersonOffer(key string) (Quest, bool) {
	ipMu.Lock()
	id := ipOffers[key]
	ipMu.Unlock()
	if id == "" {
		return Quest{}, false
	}
	for _, q := range allQuests() {
		if q.ID == id {
			if q.Status == QPending {
				return q, true
			}
			break
		}
	}
	ipMu.Lock()
	delete(ipOffers, key)
	ipMu.Unlock()
	return Quest{}, false
}

// canAskInPerson: the speaker may ask the player for help now.
func canAskInPerson(p Ped, n NPC, s *Snapshot) bool {
	c := C()
	comp := n.Following || n.Guard || p.Follower || p.Guard
	if !c.QuestsEnabled || !c.QuestIntel || !c.QuestInPerson || n.Key == "" || (comp && !companionCasualOK(n)) {
		return false
	}
	if p.Dead || p.Combat || s == nil || s.Player.Combat || s.Player.Wanted > 0 || s.distToPlayer(p) > 8 {
		return false
	}
	if bizVisitorOf(p.ID) != nil {
		return false
	}
	ipMu.Lock()
	cd := time.Duration(max(c.QuestInPersonCooldownMin, 5)) * time.Minute
	recent := time.Since(ipLast[n.Key]) < cd || ipBusy[n.Key] || ipOffers[n.Key] != ""
	waiting := 0
	for _, id := range ipOffers {
		if id != "" {
			waiting++
		}
	}
	ipMu.Unlock()
	if recent || waiting > 0 {
		return false
	}
	if comp {
		return true // (2.2.39) a companion's small thing (companionCasualOK checked it)
	}
	// a contact who's no enemy and has no job of theirs out with the player; (2.2.40) checked for this one person
	// (the whole list was built for every rule of every action, for everyone you spoke to)
	if x, ok := personaByKey(n.Key); ok {
		return isIntelGiver(x)
	}
	return false
}

// companionCasualOK (2.2.39): a companion may ask for a small thing: the setting is on and they have no job of
// theirs out with the player.
func companionCasualOK(n NPC) bool {
	if !C().CompanionCasualQuests || n.Key == "" || n.Deceased || n.VNID == "" {
		return false
	}
	for _, q := range allQuests() {
		if q.GiverKey == n.Key && (q.Status == QPending || q.Status == QInProgress || q.Status == QAccepted) {
			return false
		}
	}
	return true
}

func questIsCasual(id string) bool {
	questMu.Lock()
	defer questMu.Unlock()
	q, ok := questByID[id]
	return ok && q.Casual
}

// askInPerson: IntelEngine writes their job; they say it to the player; it waits on the answer.
func askInPerson(n NPC) {
	ipMu.Lock()
	if ipBusy[n.Key] {
		ipMu.Unlock()
		return
	}
	ipBusy[n.Key], ipLast[n.Key] = true, time.Now()
	ipMu.Unlock()
	defer func() {
		ipMu.Lock()
		delete(ipBusy, n.Key)
		ipMu.Unlock()
	}()
	comp := n.Following || n.Guard || isCompanionNPC(n)
	id, err := intelQuestShaped(n.Key, &intelShape{InPerson: true, Casual: comp})
	if err != nil {
		docWrite("quests", n.Name+": asked for help in person, but no job could be written ("+err.Error()+")")
		return
	}
	var q Quest
	for _, x := range allQuests() {
		if x.ID == id {
			q = x
		}
	}
	trig := fmt.Sprintf("[ASKING FOR HELP] You're asking %s, face to face, to help you with something of yours: %s (%s). Tell him now, in your own words: what it is, why it matters to you%s. Then wait for his answer; don't assume it.",
		playerName(), q.Title, firstNonEmpty(q.OfferText, q.Summary), map[bool]string{true: fmt.Sprintf(", and that you'd pay $%s", commas(q.Rewards.Money)), false: ""}[q.Rewards.Money > 0])
	live := firstNonEmpty(npcSnapshot(n.Key).ID, n.ID)
	requestSpeak(P1Directed, "quest-ask", trig, 0, func(t *SpeechTurn) { npcRespondT(live, "player", trig, 0, t) })
}

// offerQuestInPerson: offerQuest, said face to face: no text, the offer waits on the answer in conversation.
func offerQuestInPerson(id, text string) (Quest, error) {
	questMu.Lock()
	q, ok := questByID[id]
	if !ok {
		questMu.Unlock()
		return Quest{}, fmt.Errorf("no such quest")
	}
	if q.Status != QDraft {
		questMu.Unlock()
		return Quest{}, fmt.Errorf("it's %s: only a draft can be offered", q.Status)
	}
	gm, okT := gameMinuteNow()
	if !okT {
		questMu.Unlock()
		return Quest{}, fmt.Errorf("the game isn't connected")
	}
	q.OfferText = strings.TrimSpace(firstNonEmpty(text, q.OfferText, q.Summary))
	q.OfferedAt = time.Now()
	q.OfferExpiresGame = gm + 120 // two game hours to answer, then it lapses
	q.Source = firstNonEmpty(q.Source, "intelengine") + ":inperson"
	q.setStatus(QPending, "asked in person")
	saveQuestsLocked()
	c := copyQuest(q)
	questMu.Unlock()
	ipMu.Lock()
	ipOffers[c.GiverKey] = c.ID
	ipMu.Unlock()
	questNotice(c, "Asked for help", c.Title) // the one notice
	questEvent("quest_offered", c, string(QDraft), "in person")
	return c, nil
}

var (
	ipYesRe = regexp.MustCompile(`(?i)\b(yes|yeah|yep|yup|sure|ok(ay)?|alright|all right|deal|i'?m in|count me in|i got you|i'?ll do it|i can do that|let'?s do it|no problem|bet|say less|on it|of course|absolutely)\b`)
	ipNoRe  = regexp.MustCompile(`(?i)\b(no|nah|nope|can'?t|cannot|won'?t|not interested|not now|no way|pass|forget it|find someone else|busy|not doing|i'?m good)\b`)
)

// ipAnswerOK: the player's last line to them really says yes (or no), within 2 minutes.
func ipAnswerOK(n NPC, yes bool, forced bool) (bool, string) {
	if forced {
		return true, ""
	}
	said, at := lastPlayerLineTo(n.ID)
	if said == "" || time.Since(at) > 2*time.Minute {
		return false, "the player hasn't answered yet"
	}
	y, no := ipYesRe.MatchString(said), ipNoRe.MatchString(said)
	if yes && y && !strings.Contains(strings.ToLower(said), "no way") {
		return true, ""
	}
	if !yes && no && !y {
		return true, ""
	}
	return false, fmt.Sprintf("the player's answer (%q) isn't a clear %s", truncate(said, 80), map[bool]string{true: "yes", false: "no"}[yes])
}

// assistAskNote: for the giver's prompt while their ask waits on the answer.
func assistAskNote(n NPC) []string {
	q, ok := inPersonOffer(n.Key)
	if !ok {
		return nil
	}
	return []string{fmt.Sprintf("[YOUR ASK] You've asked %s in person to help you with: %s (%s). If he says yes, use AcceptAssistanceQuest; if he says no, use DeclineAssistanceQuest. Until he answers, it's open: you don't act like he agreed.", playerName(), q.Title, firstNonEmpty(q.OfferText, q.Summary))}
}

// inPersonReward: a finished job someone gave the player moves how they see him (once per job; the ledger makes
// the same kind of thing with the same person count for less inside a day).
func inPersonReward(q Quest) {
	if q.GiverKey == "" || !C().RelProgression {
		return
	}
	kind := "errand_done"
	if strings.Contains(strings.ToLower(q.Category), "personal") || strings.Contains(q.Source, "inperson") {
		kind = "personal_problem"
	}
	applyRel(q.GiverKey, "quest:"+q.ID+":"+q.GiverKey, kind, "quest", "did the job they asked for: "+q.Title, nil, RewardCtx{Requested: true})
}

func init() {
	actionDefs = append(actionDefs,
		&ActionDef{Name: "RequestAssistance", Category: "Quests", DefaultOn: true,
			Description: "You ask {{ player.name }} for help with something of yours, face to face (a problem, a favor, a job you can't do alone). Only when it fits what you're talking about and who you are to him; the details of what you need follow in your next line.",
			Effect:      "a job of yours is written up and you ask him for it; it waits on his answer", When: "you know him (not a stranger or an enemy) and you haven't asked lately; with him as his companion, only something small you'd do together today",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return canAskInPerson(p, n, s) },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				go askInPerson(n)
				return n.Name + " is asking for help"
			}},
		&ActionDef{Name: "AcceptAssistanceQuest", Category: "Quests", DefaultOn: true,
			Description: "{{ player.name }} just said YES to the help you asked him for in person: it's on.",
			Effect:      "the job you asked for starts", When: "you asked him for help in person and he agreed",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { _, ok := inPersonOffer(n.Key); return ok },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				q, ok := inPersonOffer(n.Key)
				if !ok {
					prm["_failed"] = "no ask of theirs is waiting"
					return ""
				}
				if good, why := ipAnswerOK(n, true, prm["_forced"] == "1"); !good {
					prm["_failed"] = why
					return ""
				}
				if _, err := decideQuest(q.ID, "accept", q.MessageID); err != nil {
					prm["_failed"] = err.Error()
					return ""
				}
				ipMu.Lock()
				delete(ipOffers, n.Key)
				ipMu.Unlock()
				return playerName() + " agreed to help: " + q.Title
			}},
		&ActionDef{Name: "DeclineAssistanceQuest", Category: "Quests", DefaultOn: true,
			Description: "{{ player.name }} just said NO to the help you asked him for in person.",
			Effect:      "your ask is dropped", When: "you asked him for help in person and he turned you down",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { _, ok := inPersonOffer(n.Key); return ok },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				q, ok := inPersonOffer(n.Key)
				if !ok {
					prm["_failed"] = "no ask of theirs is waiting"
					return ""
				}
				if good, why := ipAnswerOK(n, false, prm["_forced"] == "1"); !good {
					prm["_failed"] = why
					return ""
				}
				if _, err := decideQuest(q.ID, "deny", q.MessageID); err != nil { // told to their face: remembered, no text
					prm["_failed"] = err.Error()
					return ""
				}
				ipMu.Lock()
				delete(ipOffers, n.Key)
				ipMu.Unlock()
				return playerName() + " said no"
			}},
	)
}
