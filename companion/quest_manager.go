package main

// (2.2.5) The quest manager: the one place a quest's state changes. Every change is made under questMu, checked
// against the status it's allowed from, saved, and then announced (event, notification, phone). A finished,
// declined, expired or cancelled quest never moves again.

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"
)

// gameMinuteNow: the game's clock as a running minute count (false before the game is connected).
func gameMinuteNow() (int64, bool) {
	t, ok := gameNowT()
	if !ok {
		return 0, false
	}
	return t.Unix() / 60, true
}

func gameMinuteClock(m int64) string {
	if m <= 0 {
		return ""
	}
	t := time.Unix(m*60, 0).UTC()
	return t.Format("Mon 3:04 PM")
}

func (q *Quest) hist(event, from, to, obj, reason string) {
	gm, _ := gameMinuteNow()
	q.History = append(q.History, QuestHistoryEntry{At: time.Now(), GameMin: gm, Event: event, From: from, To: to, Objective: obj, Reason: reason})
	if len(q.History) > 200 {
		q.History = q.History[len(q.History)-200:]
	}
}

func (q *Quest) setStatus(to QuestStatus, reason string) {
	from := q.Status
	q.Status = to
	q.hist("status", string(from), string(to), "", reason)
}

func (q *Quest) cur() *QuestObjective {
	if q.Current >= 0 && q.Current < len(q.Objectives) {
		return q.Objectives[q.Current]
	}
	return nil
}

// questCopy: a quest as it is now, safe to hand out.
func questCopy(id string) (Quest, bool) {
	questMu.Lock()
	defer questMu.Unlock()
	q, ok := questByID[id]
	if !ok {
		return Quest{}, false
	}
	return copyQuest(q), true
}

func copyQuest(q *Quest) Quest {
	c := *q
	c.Objectives = nil
	for _, o := range q.Objectives {
		oc := *o
		c.Objectives = append(c.Objectives, &oc)
	}
	c.Locations = map[string]*QuestLocation{}
	for k, l := range q.Locations {
		lc := *l
		c.Locations[k] = &lc
	}
	c.History = append([]QuestHistoryEntry(nil), q.History...)
	c.Participants = append([]QuestParticipant(nil), q.Participants...)
	return c
}

func allQuests() []Quest {
	questMu.Lock()
	defer questMu.Unlock()
	var out []Quest
	for _, q := range questsSortedLocked() {
		out = append(out, copyQuest(q))
	}
	return out
}

func questCount(st ...QuestStatus) int {
	questMu.Lock()
	defer questMu.Unlock()
	n := 0
	for _, q := range questByID {
		if encounterQuest(*q) { // (2.2.36) encounters (business visits) aren't jobs: they never hold one back
			continue
		}
		for _, s := range st {
			if q.Status == s {
				n++
			}
		}
	}
	return n
}

// ---------------------------------------------------------------- create and validate

// resolveQuestLocation: a quest location to a real point (a place ViceNet knows, a person's home or work, or
// coordinates that were given).
func resolveQuestLocation(q *Quest, key string, l *QuestLocation) error {
	switch strings.ToLower(l.LocationType) {
	case "home":
		n, err := questActor(firstNonEmpty(l.ActorID, q.GiverID))
		if err != nil {
			return err
		}
		a := homeOf(n)
		if a == nil || a.Homeless || (a.X == 0 && a.Y == 0) {
			return fmt.Errorf("location %q: %s has no home ViceNet knows", key, n.Name)
		}
		l.X, l.Y, l.Z, l.Label = a.X, a.Y, a.Z, firstNonEmpty(l.Label, strings.Split(n.Name, " ")[0]+"'s place")
	case "work":
		n, err := questActor(firstNonEmpty(l.ActorID, q.GiverID))
		if err != nil {
			return err
		}
		// (2.2.13) someone who works for the player works where the player put them (Vy at Gas Station Xero: "she has no
		// workplace" because her daily schedule had none)
		if e, emp := employeeByKey(n.Key); emp && e.Status == "active" && (e.WorkX != 0 || e.WorkY != 0) {
			l.X, l.Y, l.Z, l.Label = e.WorkX, e.WorkY, e.WorkZ, firstNonEmpty(l.Label, e.WorkName)
			break
		}
		wp, ok := workplaceOf(n)
		if !ok || (wp.LocationCoords[0] == 0 && wp.LocationCoords[1] == 0) {
			return fmt.Errorf("location %q: %s has no workplace ViceNet knows", key, n.Name)
		}
		l.X, l.Y, l.Z, l.Label = wp.LocationCoords[0], wp.LocationCoords[1], wp.LocationCoords[2], firstNonEmpty(l.Label, wp.LocationName)
	default:
		if l.Place != "" {
			p, ok := realPlace(l.Place)
			if !ok {
				p, ok = resolvePlace(l.Place, q.GiverKey)
			}
			if !ok || (p.X == 0 && p.Y == 0) {
				return fmt.Errorf("location %q: %q isn't a place ViceNet can find", key, l.Place)
			}
			l.X, l.Y, l.Z, l.Label = p.X, p.Y, p.Z, firstNonEmpty(l.Label, p.Name, l.Place)
		} else if l.X == 0 && l.Y == 0 {
			return fmt.Errorf("location %q: give a place, a person's home or work, or coordinates", key)
		} else if l.X < -6000 || l.X > 6000 || l.Y < -6000 || l.Y > 6000 {
			return fmt.Errorf("location %q: coordinates outside the map", key)
		}
		l.Label = firstNonEmpty(l.Label, l.Place, "the spot")
	}
	l.Resolved = true
	return nil
}

// validateQuest: everything a quest names has to exist and every step has to be one ViceNet can check now.
func validateQuest(q *Quest) error {
	q.Title = strings.TrimSpace(q.Title)
	if q.Title == "" {
		return errors.New("a title is needed")
	}
	g, err := questActor(q.GiverID)
	if err != nil {
		return fmt.Errorf("giver: %v", err)
	}
	q.GiverID, q.GiverKey, q.GiverName = g.VNID, g.Key, g.Name
	if _, err := contactKey(g.Key); err != nil {
		return fmt.Errorf("giver: %s can't text you (you don't have their number)", g.Name)
	}
	if len(q.Objectives) == 0 {
		return errors.New("at least one objective is needed")
	}
	if len(q.Objectives) > 12 {
		return errors.New("at most 12 objectives")
	}
	for i, p := range q.Participants {
		n, err := questActor(p.ActorID)
		if err != nil {
			return fmt.Errorf("participant %d: %v", i+1, err)
		}
		q.Participants[i].ActorID = n.VNID
	}
	for k, l := range q.Locations {
		if l == nil {
			return fmt.Errorf("location %q is empty", k)
		}
		if err := resolveQuestLocation(q, k, l); err != nil {
			return err
		} // (2.2.9) no job sends you somewhere you'd be trespassing or in hostile ground (all steps so far are
		// non-violent): police stations, prisons, bases, airside, plants and yards, or where someone warned you off
		if why := offLimitsAt(l.X, l.Y, l.Place); why != "" {
			return fmt.Errorf("location %q (%s) is off limits for this kind of job: %s; pick a public place", k, firstNonEmpty(l.Label, l.Place), why)
		}

	}
	seen := map[string]bool{}
	for i, o := range q.Objectives {
		if o == nil {
			return fmt.Errorf("objective %d is empty", i+1)
		}
		if o.ID == "" {
			o.ID = fmt.Sprintf("objective_%d", i+1)
		}
		if seen[o.ID] {
			return fmt.Errorf("objective id %q twice", o.ID)
		}
		seen[o.ID] = true
		h := objHandlers[o.Type]
		if h == nil {
			return fmt.Errorf("objective %s: no objective type %q", o.ID, o.Type)
		}
		if !h.supported() {
			return fmt.Errorf("objective %s: %s comes in phase %d of quests and can't be used yet", o.ID, o.Type, h.Phase)
		}
		if h.Validate != nil {
			if err := h.Validate(q, o); err != nil {
				return fmt.Errorf("objective %s (%s): %v", o.ID, o.Type, err)
			}
		}
		// (2.2.36) branches go to objectives that exist (checked once all ids are known, below)
		// (2.2.36) a talk step whose words name a subject ("Confront Ray about the money he owes") gets it as its
		// topic: a greeting never finishes it
		if t := topicFromObjective(o); t != "" {
			if o.Params == nil {
				o.Params = map[string]any{}
			}
			o.Params["topic"] = t
		}
		// (2.2.26) nobody down or dead, no gang member and nobody with a grudge as the person a step sends you to
		// (fighting someone is the exception: DefeatNPC, CompleteBrawl)
		// (2.2.36) an encounter (a business visit) brings whoever came: a gang member doing the talking included
		if o.Type != "DefeatNPC" && o.Type != "CompleteBrawl" && !encounterQuest(*q) {
			for _, k := range []string{"actorId", "otherId"} {
				if vn := pStr(o, k); vn != "" {
					if n, ok := personaByID(vn); ok {
						if why := questPersonOK(n, currentWorld()); why != "" {
							return fmt.Errorf("objective %s: %s can't be in this step: %s; pick someone else", o.ID, n.Name, why)
						}
					}
				}
			}
		}
		o.Status = ObjInactive
	}
	// (2.2.7) a step about a person gets the place it means ("Meet Brandi at The Vault"); a place named has to exist
	for i, o := range q.Objectives {
		inferStepLocation(q, i)
		if k := pStr(o, "locationKey"); k != "" && q.Locations[k] == nil {
			return fmt.Errorf("objective %s: no location %q in the quest", o.ID, k)
		}
	}
	c := C()
	if q.Rewards.Money < 0 || q.Rewards.Money > c.QuestMaxReward {
		return fmt.Errorf("reward: between $0 and $%d", c.QuestMaxReward)
	}
	if q.Rewards.Money > 0 && int64(q.Rewards.Money) > pocketCash(g.Key) {
		return fmt.Errorf("reward: %s doesn't have $%d", g.Name, q.Rewards.Money)
	}
	if q.Rewards.Affinity < -20 || q.Rewards.Affinity > 20 {
		return errors.New("affinity: between -20 and 20")
	}
	if q.OfferDurationGameMinutes <= 0 {
		q.OfferDurationGameMinutes = c.QuestOfferExpiration
	}
	if q.OfferDurationGameMinutes < 10 || q.OfferDurationGameMinutes > 7*24*60 {
		return errors.New("offerDurationGameMinutes: between 10 and a week")
	}
	if q.CompletionDurationGameMinutes < 0 || q.CompletionDurationGameMinutes > 14*24*60 {
		return errors.New("completionDurationGameMinutes: up to two weeks (0 = no deadline)")
	}
	if q.CompletionDurationGameMinutes > 0 && q.CompletionDurationGameMinutes < 10 {
		return errors.New("completionDurationGameMinutes: at least 10 game minutes")
	}
	// (2.2.36) branches go to objectives that exist; a decision's branches name its options
	for _, o := range q.Objectives {
		for _, id := range append([]string{o.OnSuccess, o.OnFailure}, mapVals(o.OnDecision)...) {
			if id != "" && !seen[id] {
				return fmt.Errorf("objective %s: branch to %q, which isn't an objective of this quest", o.ID, id)
			}
		}
		if len(o.OnDecision) > 0 {
			opts := map[string]bool{}
			for _, op := range decisionOptions(o) {
				opts[strings.ToLower(strings.TrimSpace(op))] = true
			}
			for op := range o.OnDecision {
				if !opts[strings.ToLower(strings.TrimSpace(op))] {
					return fmt.Errorf("objective %s: onDecision names %q, which isn't one of its options", o.ID, op)
				}
			}
		}
	}
	return nil
}

func mapVals(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// createQuest: a validated quest, kept as a draft until it's offered.
func createQuest(q *Quest, source string) (Quest, error) {
	if !C().QuestsEnabled {
		return Quest{}, errors.New("quests are turned off (Quests > Settings)")
	}
	if err := validateQuest(q); err != nil {
		return Quest{}, err
	}
	questMu.Lock()
	defer questMu.Unlock()
	q.ID = fmt.Sprintf("quest_%06d", questNext)
	questNext++
	q.Status, q.Source, q.CreatedAt, q.Current = QDraft, firstNonEmpty(q.Source, source), time.Now(), 0
	q.MessageID, q.DecisionMode, q.Tracked = "", "", false
	q.Rewards.Paid, q.Rewards.Owed, q.Rewards.TxID = false, false, ""
	q.History = nil
	q.hist("created", "", string(QDraft), "", q.Source)
	questByID[q.ID] = q
	saveQuestsLocked()
	c := copyQuest(q)
	go questEvent("quest_generated", c, "", "")
	return c, nil
}

// ---------------------------------------------------------------- offer

// offerQuest: the giver texts you the offer; it waits for your answer (Pending). Nothing is spawned or set up.
func offerQuest(id, text string) (Quest, error) {
	// (2.2.10) a companion (with you right now) never gives you a job
	questMu.Lock()
	gk := ""
	if x, ok := questByID[id]; ok {
		gk = x.GiverKey
	}
	questMu.Unlock()
	if gk != "" {
		if g := npcSnapshot(gk); (g.Following || g.Guard) && !(C().CompanionCasualQuests && questIsCasual(id)) {
			return Quest{}, errors.New(g.Name + " is your companion right now: companions don't give you jobs (only small things asked in person, with \"Companion casual quests\" on)")
		}
	}
	questMu.Lock()
	q, ok := questByID[id]
	if !ok {
		questMu.Unlock()
		return Quest{}, errors.New("no such quest")
	}
	if q.Status != QDraft {
		questMu.Unlock()
		return Quest{}, fmt.Errorf("it's %s: only a draft can be offered", q.Status)
	}
	pending := 0
	for _, x := range questByID {
		if x.Status == QPending {
			pending++
		}
	}
	if pending >= C().QuestMaxPending {
		questMu.Unlock()
		return Quest{}, fmt.Errorf("%d offers are already waiting on you (Quests > Settings)", pending)
	}
	if _, err := questActor(q.GiverID); err != nil {
		questMu.Unlock()
		return Quest{}, err
	}
	gm, okT := gameMinuteNow()
	if !okT {
		questMu.Unlock()
		return Quest{}, errors.New("the game isn't connected: an offer's time to answer runs on the game clock")
	}
	text = strings.TrimSpace(firstNonEmpty(text, q.OfferText, q.Summary))
	if text == "" {
		text = "Got a job for you if you want it."
	}
	q.OfferText = text
	q.MessageID = fmt.Sprintf("msg_%06d", msgNext)
	msgNext++
	q.OfferedAt = time.Now()
	q.OfferExpiresGame = gm + int64(q.OfferDurationGameMinutes)
	q.setStatus(QPending, "offered by text")
	saveQuestsLocked()
	c := copyQuest(q)
	questMu.Unlock()

	notes := C().QuestNotifications
	npcTextsN(c.GiverKey, text, "", "quest", notes) // one notice: "Mission Received" (or the text's own, with quest notices off)
	attachQuestToLastText(c.GiverKey, c.ID, c.MessageID)
	if notes { // (2.2.6) one notice: the text itself, in the game's phone pill, marked as a mission
		feedNotice(c.GiverKey, c.GiverName, "Mission: "+c.Title, "sms") // (2.2.7) short: the job and its buttons are on the phone
	}
	questEvent("quest_offered", c, "", "")
	return c, nil
}

func questRewardWords(q Quest) string {
	if q.Rewards.Money > 0 {
		return fmt.Sprintf(" - $%s", commas(q.Rewards.Money))
	}
	return ""
}

// ---------------------------------------------------------------- your answer

var playerNoLines = []string{"Sorry, I can't right now.", "I'm not interested.", "You're going to have to find someone else."}
var playerYesLines = []string{"I'm in.", "Yeah, I got you. On it.", "Count me in."}

// decideQuest: Accept, Deny or Deny (Silent), from the phone, the dashboard or the API. Only a pending, unexpired
// offer can be answered, once.
func decideQuest(id, decision, messageID string) (Quest, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != "accept" && decision != "deny" && decision != "deny_silent" {
		return Quest{}, errors.New("decision is accept, deny or deny_silent")
	}
	questMu.Lock()
	q, ok := questByID[id]
	if !ok {
		questMu.Unlock()
		return Quest{}, errors.New("no such quest")
	}
	if messageID != "" && q.MessageID != "" && messageID != q.MessageID {
		questMu.Unlock()
		return Quest{}, errors.New("that message doesn't carry this quest")
	}
	if q.Status != QPending {
		st := q.Status
		questMu.Unlock()
		return Quest{}, fmt.Errorf("already %s", strings.ReplaceAll(string(st), "_", " "))
	}
	gm, okT := gameMinuteNow()
	if okT && q.OfferExpiresGame > 0 && gm >= q.OfferExpiresGame {
		q.setStatus(QExpired, "the offer ran out before you answered")
		q.EndedAt = time.Now()
		saveQuestsLocked()
		c := copyQuest(q)
		questMu.Unlock()
		questEvent("quest_expired", c, string(QPending), "offer ran out")
		return c, errors.New("the offer has expired")
	}
	q.DecidedAt = time.Now()
	switch decision {
	case "accept":
		active := 0
		for _, x := range questByID {
			if (x.Status == QInProgress || x.Status == QAccepted) && !encounterQuest(*x) { // (2.2.36) an encounter isn't a job
				active++
			}
		}
		c := C()
		if active >= c.QuestMaxActive || (!c.QuestAllowMultipleActive && active > 0) {
			questMu.Unlock()
			return Quest{}, fmt.Errorf("you have %d mission(s) going already (Quests > Settings)", active)
		}
		g, err := questActor(q.GiverID)
		if err != nil {
			questMu.Unlock()
			return Quest{}, err
		}
		if q.Rewards.Money > 0 && int64(q.Rewards.Money) > pocketCash(g.Key) {
			questMu.Unlock()
			return Quest{}, fmt.Errorf("%s can't pay the $%d any more", g.Name, q.Rewards.Money)
		}
		q.setStatus(QAccepted, "you accepted")
		q.StartedAt = time.Now()
		if q.CompletionDurationGameMinutes > 0 && okT {
			q.DeadlineGame = gm + int64(q.CompletionDurationGameMinutes)
		}
		q.Rewards.TxID = "qtx_" + q.ID // one payment per quest, ever
		q.setStatus(QInProgress, "started")
		// (2.2.6) the one you just took is the one tracked (your waypoint goes to it); every mission in progress
		// has its own icon on the map either way
		q.Tracked = C().QuestAutoTrack
		if q.Tracked {
			for _, x := range questByID {
				if x.ID != q.ID {
					x.Tracked = false
				}
			}
		}
		startObjectiveLocked(q, 0)
		saveQuestsLocked()
		cq := copyQuest(q)
		questMu.Unlock()
		replyToOffer(cq, playerYesLines[rand.Intn(len(playerYesLines))])
		questNotice(cq, "Mission Accepted", cq.Title)
		questEvent("quest_accepted", cq, string(QPending), "")
		questEvent("quest_started", cq, string(QAccepted), "")
		if o := cq.cur(); o != nil {
			questObjEvent("quest_objective_started", cq, o, "")
		}
		if cq.Tracked {
			questWaypoint(cq)
		}
		return cq, nil
	case "deny":
		q.DecisionMode = "explicit"
		q.setStatus(QDeclined, "you said no")
		q.EndedAt = time.Now()
		saveQuestsLocked()
		c := copyQuest(q)
		questMu.Unlock()
		replyToOffer(c, playerNoLines[rand.Intn(len(playerNoLines))])
		if C().QuestRelationshipConsequences {
			bumpRelation(c.GiverKey, "player", 0, -2, "turned down a job they offered")
		}
		addMemory(c.GiverKey, fmt.Sprintf("You asked %s for help (%s) and they said no.", playerName(), c.Title))
		questEvent("quest_declined", c, string(QPending), "explicit")
		return c, nil
	default: // deny_silent: nothing is sent, nothing is told; they only see you haven't answered
		q.DecisionMode = "silent"
		q.setStatus(QDeclined, "declined without answering")
		q.EndedAt = time.Now()
		if okT {
			q.QuietCheckGame = gm + 60 + int64(rand.Intn(120))
		}
		saveQuestsLocked()
		c := copyQuest(q)
		questMu.Unlock()
		uiDirty()
		questEventPrivate("quest_silently_declined", c)
		return c, nil
	}
}

// replyToOffer: your answer goes in the thread as a normal text, and they answer it the normal way.
func replyToOffer(q Quest, text string) {
	if strings.Contains(q.Source, ":inperson") { // (2.2.38) answered face to face: nothing goes in the phone
		return
	}
	if err := playerTexts(q.GiverKey, text, "quest", false); err != nil {
		logf("quests: your answer to %s couldn't be sent: %v", q.GiverName, err)
	}
}

// ---------------------------------------------------------------- the running quest

func startObjectiveLocked(q *Quest, i int) {
	q.Current = i
	o := q.cur()
	if o == nil {
		return
	}
	gm, _ := gameMinuteNow()
	inferStepLocation(q, i) // (2.2.7) also for quests made before 2.2.7
	o.Status, o.StartedAt, o.StartedGame, o.InSince, o.Progress = ObjActive, time.Now(), gm, 0, ""
	q.hist("objective_started", "", string(ObjActive), o.ID, "")
	if h := objHandlers[o.Type]; h != nil && h.Start != nil {
		if s := currentWorld(); s != nil {
			h.Start(q, o, s)
		}
	}
}

// questLoop: offers running out, silent declines noticed later, and the running quests' steps checked against the
// game (every second, only while the game is connected).
func questLoop() {
	for {
		time.Sleep(time.Second)
		if !isConnected() {
			continue
		}
		questTick()
	}
}

type stepDone struct {
	q        Quest
	o        QuestObjective
	escorted bool
}

type questAnnounce struct {
	kind  string
	q     Quest
	obj   *QuestObjective
	prev  string
	extra string
	quiet bool // no notice (the one before it already said it)
}

func questTick() {
	s := currentWorld()
	gm, okT := gameMinuteNow()
	if s == nil || !okT {
		return
	}
	var out []questAnnounce
	var quiet []Quest
	var pay []string
	var dones []stepDone
	questMu.Lock()
	dirty := false
	for _, q := range questsSortedLocked() {
		switch q.Status {
		case QPending:
			if q.OfferExpiresGame > 0 && gm >= q.OfferExpiresGame {
				q.setStatus(QExpired, "you didn't answer in time")
				q.EndedAt = time.Now()
				dirty = true
				out = append(out, questAnnounce{kind: "quest_expired", q: copyQuest(q), prev: string(QPending), extra: "offer ran out"})
			}
		case QDeclined:
			if q.DecisionMode == "silent" && !q.QuietDone && q.QuietCheckGame > 0 && gm >= q.QuietCheckGame {
				q.QuietDone = true
				dirty = true
				quiet = append(quiet, copyQuest(q))
			}
		case QCompleted:
			if q.Rewards.Owed && !q.Rewards.Paid && time.Now().After(q.Rewards.NextTry) {
				pay = append(pay, q.ID)
			}
		case QInProgress:
			if _, err := questActor(q.GiverID); err != nil && strings.Contains(err.Error(), "dead") {
				failQuestLocked(q, q.GiverName+" died")
				dirty = true
				out = append(out, questAnnounce{kind: "quest_failed", q: copyQuest(q), prev: string(QInProgress), extra: q.GiverName + " died"})
				continue
			}
			if q.DeadlineGame > 0 && gm >= q.DeadlineGame {
				failQuestLocked(q, "time ran out")
				dirty = true
				out = append(out, questAnnounce{kind: "quest_failed", q: copyQuest(q), prev: string(QInProgress), extra: "time ran out"})
				continue
			}
			o := q.cur()
			if o == nil {
				continue
			}
			h := objHandlers[o.Type]
			if h == nil || h.Tick == nil {
				continue
			}
			inferStepLocation(q, q.Current) // (2.2.7) a step started before 2.2.7 gets its place too (no-op once set)
			r := h.Tick(q, o, s, gm)
			if r.Progress != o.Progress && !r.Done && !r.Failed {
				o.Progress = r.Progress
			}
			switch {
			case r.Done:
				dones = append(dones, stepDone{copyQuest(q), *o, sigRead(q, o).Following}) // (2.2.7) what follows in the world
				o.Status, o.DoneAt, o.Progress = ObjCompleted, time.Now(), ""
				q.hist("objective_completed", string(ObjActive), string(ObjCompleted), o.ID, "")
				dirty = true
				oc := *o
				out = append(out, questAnnounce{kind: "quest_objective_completed", q: copyQuest(q), obj: &oc})
				if next := nextObjectiveIndex(q, o, true); next >= 0 {
					skipBetweenLocked(q, next)
					startObjectiveLocked(q, next)
					n := *q.cur()
					out[len(out)-1].extra = objWords(copyQuest(q), &n) // one notice: "done - next: ..."
					out = append(out, questAnnounce{kind: "quest_objective_started", q: copyQuest(q), obj: &n, quiet: true})
				} else {
					out[len(out)-1].quiet = true // "Mission Completed" is the one notice
					q.setStatus(QCompleted, "every objective done")
					q.EndedAt = time.Now()
					if q.Rewards.Money > 0 && C().QuestLedgerRewards {
						q.Rewards.Owed = true
						pay = append(pay, q.ID)
					}
					out = append(out, questAnnounce{kind: "quest_completed", q: copyQuest(q), prev: string(QInProgress)})
				}
			case r.Failed:
				if o.Optional {
					o.Status, o.Reason = ObjSkipped, r.Reason
					q.hist("objective_skipped", string(ObjActive), string(ObjSkipped), o.ID, r.Reason)
					dirty = true
					if q.Current+1 < len(q.Objectives) {
						startObjectiveLocked(q, q.Current+1)
					}
					continue
				}
				if next := nextObjectiveIndex(q, o, false); next >= 0 { // (2.2.36) a failure branch, not the end
					o.Status, o.Reason = ObjFailed, r.Reason
					q.hist("objective_failed", string(ObjActive), string(ObjFailed), o.ID, r.Reason+" (branch: "+o.OnFailure+")")
					skipBetweenLocked(q, next)
					startObjectiveLocked(q, next)
					dirty = true
					continue
				}
				o.Status, o.Reason = ObjFailed, r.Reason
				q.hist("objective_failed", string(ObjActive), string(ObjFailed), o.ID, r.Reason)
				oc := *o
				out = append(out, questAnnounce{kind: "quest_objective_failed", q: copyQuest(q), obj: &oc, extra: r.Reason})
				failQuestLocked(q, r.Reason)
				dirty = true
				out = append(out, questAnnounce{kind: "quest_failed", q: copyQuest(q), prev: string(QInProgress), extra: r.Reason})
			}
		}
	}
	if dirty {
		saveQuestsLocked()
	}
	questMu.Unlock()
	for _, d := range dones {
		go questStepDone(d.q, d.o, d.escorted)
	}
	for _, a := range out {
		announceQuest(a)
	}
	for _, id := range pay {
		payQuest(id)
	}
	for _, q := range quiet {
		go quietFollowUp(q)
	}
	if dirty {
		uiDirty()
	}
}

func failQuestLocked(q *Quest, reason string) {
	if o := q.cur(); o != nil && o.Status == ObjActive {
		o.Status, o.Reason = ObjFailed, reason
	}
	q.setStatus(QFailed, reason)
	q.EndedAt, q.EndReason, q.Tracked = time.Now(), reason, false
}

func announceQuest(a questAnnounce) {
	q := a.q
	go questReaction(a) // (2.2.10) the giver (if they're with you) or your companions react to it
	switch a.kind {
	case "quest_expired":
		questNotice(q, "Mission Expired", q.Title)
		questEvent("quest_expired", q, a.prev, a.extra)
	case "quest_failed":
		questNotice(q, "Mission Failed", q.Title+": "+a.extra)
		addMemory(q.GiverKey, fmt.Sprintf("The job you gave %s (%s) fell through: %s.", playerName(), q.Title, a.extra))
		questEvent("quest_failed", q, a.prev, a.extra)
	case "quest_completed":
		questNotice(q, "Mission Completed", q.Title)
		addMemory(q.GiverKey, fmt.Sprintf("%s did the job you asked for: %s.", playerName(), q.Title))
		if !encounterQuest(q) {
			inPersonReward(q) // (2.2.38) once per job, in the relationship ledger
		}
		if q.Rewards.Affinity != 0 && C().QuestRelationshipConsequences {
			bumpRelation(q.GiverKey, "player", 1, float64(q.Rewards.Affinity), "did the job they asked: "+q.Title)
		}
		questEvent("quest_completed", q, a.prev, "")
	case "quest_objective_completed":
		if !a.quiet { // the last one: the "Mission Completed" notice is the only one
			// (2.2.11) one card on the left: what to do next, briefly (the "Objective Updated" card that followed is gone)
			t := "Next: " + firstNonEmpty(a.extra, "see the phone")
			questNotice(q, q.Title, t)
		}
		questObjEvent("quest_objective_completed", q, a.obj, "")
	case "quest_objective_started":
		if !a.quiet && q.Current == 0 { // (2.2.11) later steps were already said with the step before's "Next:"
			questNotice(q, q.Title, "Next: "+objWords(q, a.obj))
		}
		questObjEvent("quest_objective_started", q, a.obj, "")
		questWaypoint(q) // (2.2.10) the new step's place (or person) goes on the GPS, every time
	case "quest_objective_failed":
		questObjEvent("quest_objective_failed", q, a.obj, a.extra)
	}
}

// objWords: a step in words for notices and the phone.
func objWords(q Quest, o *QuestObjective) string {
	if o == nil {
		return ""
	}
	if o.Description != "" {
		return o.Description
	}
	if w := objWords23(q, o); w != "" { // (2.2.6) phases 2 and 3
		return w
	}
	if w := objWords45(q, o); w != "" { // (2.2.10) phases 4 and 5
		return w
	}
	loc := func() string {
		if l := q.Locations[pStr(o, "locationKey")]; l != nil {
			return l.Label
		}
		return "the spot"
	}
	who := func() string {
		if n, ok := apiPerson(pStr(o, "actorId")); ok {
			return n.Name
		}
		return "them"
	}
	switch o.Type {
	case "GoToLocation":
		return "Go to " + loc()
	case "VisitLocation":
		return "Visit " + loc()
	case "MeetNPC":
		return "Meet " + who()
	case "WaitForDuration":
		return fmt.Sprintf("Wait %d minutes", int(pNum(o, "minutes", 0)))
	case "RemainInArea":
		return fmt.Sprintf("Stay at %s for %d minutes", loc(), int(pNum(o, "minutes", 0)))
	}
	return o.Type
}

// payQuest: the reward, once. A payment the giver can't make stays owed and is tried again (every 10 minutes,
// up to 12 times); it's never shown as paid when it wasn't.
func payQuest(id string) {
	questMu.Lock()
	q, ok := questByID[id]
	if !ok || q.Rewards.Paid || !q.Rewards.Owed || q.Rewards.Money <= 0 {
		questMu.Unlock()
		return
	}
	q.Rewards.Tries++
	q.Rewards.NextTry = time.Now().Add(10 * time.Minute)
	key, amt, tx := q.GiverKey, q.Rewards.Money, q.Rewards.TxID
	saveQuestsLocked() // the try is written down before the money moves
	questMu.Unlock()
	_, why := npcBucksPlayer(key, amt)
	questMu.Lock()
	if why == "" {
		q.Rewards.Paid, q.Rewards.Owed, q.Rewards.PaidAt, q.Rewards.Failed = true, false, time.Now(), ""
		q.hist("reward_paid", "", "", "", fmt.Sprintf("$%d, %s", amt, tx))
	} else {
		q.Rewards.Failed = why
		if q.Rewards.Tries >= 12 {
			q.Rewards.NextTry = time.Now().Add(1000 * time.Hour) // still owed; shown as owed, never tried by itself again
		}
		q.hist("reward_failed", "", "", "", why)
	}
	saveQuestsLocked()
	c := copyQuest(q)
	questMu.Unlock()
	if why == "" {
		questEvent("quest_reward_paid", c, "", tx)
	} else {
		questEvent("quest_reward_failed", c, "", why)
		addMemory(c.GiverKey, fmt.Sprintf("You still owe %s $%d for %s: the payment didn't go through (%s).", playerName(), amt, c.Title, why))
	}
}

// ---------------------------------------------------------------- the player's controls

func abandonQuest(id string) (Quest, error) {
	return endQuest(id, QAbandoned, "you abandoned it", []QuestStatus{QInProgress, QAccepted, QSuspended})
}

func cancelQuest(id, reason string) (Quest, error) {
	return endQuest(id, QCancelled, firstNonEmpty(reason, "cancelled"), []QuestStatus{QDraft, QPending, QAccepted, QInProgress, QSuspended})
}

func endQuest(id string, to QuestStatus, reason string, from []QuestStatus) (Quest, error) {
	questMu.Lock()
	q, ok := questByID[id]
	if !ok {
		questMu.Unlock()
		return Quest{}, errors.New("no such quest")
	}
	allowed := false
	for _, f := range from {
		if q.Status == f {
			allowed = true
		}
	}
	if !allowed {
		st := q.Status
		questMu.Unlock()
		return Quest{}, fmt.Errorf("it's %s", strings.ReplaceAll(string(st), "_", " "))
	}
	prev := q.Status
	if o := q.cur(); o != nil && o.Status == ObjActive {
		o.Status = ObjSkipped
	}
	q.setStatus(to, reason)
	q.EndedAt, q.EndReason, q.Tracked = time.Now(), reason, false
	saveQuestsLocked()
	c := copyQuest(q)
	questMu.Unlock()
	uiDirty()
	if to == QAbandoned {
		questNotice(c, "Mission Failed", c.Title+": abandoned")
		addMemory(c.GiverKey, fmt.Sprintf("%s dropped the job you gave them (%s).", playerName(), c.Title))
		if C().QuestRelationshipConsequences {
			bumpRelation(c.GiverKey, "player", 0, -3, "dropped a job they took on")
		}
		questEvent("quest_abandoned", c, string(prev), reason)
	} else {
		questEvent("quest_cancelled", c, string(prev), reason)
	}
	return c, nil
}

func trackQuest(id string, on bool) (Quest, error) {
	questMu.Lock()
	q, ok := questByID[id]
	if !ok {
		questMu.Unlock()
		return Quest{}, errors.New("no such quest")
	}
	if on && q.Status != QInProgress {
		questMu.Unlock()
		return Quest{}, errors.New("only a mission in progress can be tracked")
	}
	for _, x := range questByID {
		if on && x.ID != id {
			x.Tracked = false
		}
	}
	q.Tracked = on
	saveQuestsLocked()
	c := copyQuest(q)
	questMu.Unlock()
	if on {
		questWaypoint(c)
	}
	uiDirty()
	return c, nil
}

// questWaypoint: your map's waypoint to the current step's place or person.
func questWaypoint(q Quest) {
	o := q.cur()
	if o == nil {
		return
	}
	if x, y, z, ok := stepSpot(q, o, currentWorld()); ok { // (2.2.6) the person first where the step is about one
		_ = setWaypoint(x, y, z)
	}
}

// ---------------------------------------------------------------- a silent no, noticed later

// quietFollowUp: some game time after Deny (Silent), the giver may text again, as someone who just never got an
// answer. Nothing they're given says you pressed anything.
func quietFollowUp(q Quest) {
	if rand.Float64() > 0.6 {
		return // they let it go
	}
	n, ok := personaByKey(q.GiverKey)
	if !ok || n.Deceased {
		return
	}
	prompt := fmt.Sprintf(`You are %s. A while ago you texted %s asking for help with something (%q: %s). They never answered: no reply at all. Write ONE short text you'd send now, in your own voice, the way you'd react to being left on read (e.g. you found someone else, they must be busy, did they get your message). Only the text itself, no quotes.`,
		n.Name, playerName(), q.Title, firstNonEmpty(q.Summary, q.OfferText))
	out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), n.Name)
	if err != nil {
		return
	}
	out = strings.Trim(strings.TrimSpace(out), "\"")
	if out == "" || len(out) > 300 {
		return
	}
	npcTexts(q.GiverKey, out, "", "quest")
}

// questNotice: one notice per event (the game UI's card, with the giver's picture).
func questNotice(q Quest, title, text string) {
	if !C().QuestNotifications || encounterQuest(q) { // (2.2.36) an encounter's own notice is the one notice
		return
	}
	if C().GameNotices {
		feedNotice(q.GiverKey, title, text, "quest")
	} else {
		notify(title + ": " + text)
	}
}

// questReaction (2.2.10): when a job moves on, is done, fails or runs out of time, the people with the player
// react: the giver if they're right there (within 20 m), else the companion nearest the player. A trigger like
// any other (urgent turn, keyed per quest), never on the phone.
func questReaction(a questAnnounce) {
	q := a.q
	if encounterQuest(q) { // (2.2.36) the visitors and your people react in the scene itself
		return
	}
	var what string
	switch a.kind {
	case "quest_objective_completed":
		if a.obj == nil {
			return
		}
		what = "that part's done: " + objWords(q, a.obj)
		if q.Current < len(q.Objectives) {
			if nx := q.cur(); nx != nil && nx.Status == ObjActive {
				what += ". Next: " + objWords(q, nx)
			}
		}
	case "quest_completed":
		what = "the whole job is done"
	case "quest_failed":
		what = "it fell through: " + a.extra
	case "quest_expired":
		what = "time ran out on it"
	default:
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	who := ""
	if g := npcSnapshot(q.GiverKey); g.ID != "" {
		if p, ok := s.ped(g.ID); ok && !p.Dead && s.distToPlayer(p) <= 20 {
			who = g.ID
		}
	}
	if who == "" {
		best := 1e9
		for _, p := range s.Peds {
			if (p.Follower || p.Guard) && !p.Dead && !unconscious(p) {
				if d := s.distToPlayer(p); d < best && d <= 25 {
					best, who = d, p.ID
				}
			}
		}
	}
	if who == "" {
		return
	}
	trig := fmt.Sprintf("(%s's job for %s, %q: %s. React to it, to %s, as yourself: a line, not a speech.)", q.GiverName, playerName(), q.Title, what, playerName())
	if npcSnapshot(who).VNID == q.GiverID {
		trig = fmt.Sprintf("(The job you gave %s, %q: %s. React to it, to them, as yourself: a line.)", playerName(), q.Title, what)
	}
	requestSpeak(P3Reaction, "quest:"+q.ID, trig, 0, func(t *SpeechTurn) { npcRespondT(who, "player", trig, 0, t) })
	docWrite("quests", fmt.Sprintf("%s: %s reacts (%s)", q.Title, npcName(who), what))
}

// nextObjectiveIndex (2.2.36): where a quest goes after objective o. Done: its decision branch (the option chosen),
// else onSuccess, else the next one in order; -1 when it ends the quest (endsQuest, or it was the last).
// Failed: onFailure's index, or -1 (the quest fails as before).
func nextObjectiveIndex(q *Quest, o *QuestObjective, done bool) int {
	idx := func(id string) int {
		for i, x := range q.Objectives {
			if x.ID == id {
				return i
			}
		}
		return -1
	}
	if !done {
		if o.OnFailure != "" {
			return idx(o.OnFailure)
		}
		return -1
	}
	if len(o.OnDecision) > 0 {
		chosen := strings.ToLower(strings.TrimSpace(pStr(o, "chosen")))
		for opt, id := range o.OnDecision {
			if strings.ToLower(strings.TrimSpace(opt)) == chosen {
				if i := idx(id); i >= 0 {
					return i
				}
			}
		}
	}
	if o.OnSuccess != "" {
		if i := idx(o.OnSuccess); i >= 0 {
			return i
		}
	}
	if o.EndsQuest {
		return -1
	}
	if q.Current+1 < len(q.Objectives) {
		return q.Current + 1
	}
	return -1
}

// skipBetweenLocked: objectives jumped over by a branch are skipped (shown as not taken).
func skipBetweenLocked(q *Quest, next int) {
	for i := q.Current + 1; i < next && i < len(q.Objectives); i++ {
		if x := q.Objectives[i]; x.Status == "" || x.Status == ObjInactive {
			x.Status, x.Reason = ObjSkipped, "another branch was taken"
		}
	}
}
