package main

// (2.2.36) Business visits as quests.
//
// IntelEngine still decides when a visit happens, which place, who comes, why, what they want, their mood, the
// terms and the two endings (bizPick: Purpose, Deal, IfYes, IfNo, IfNoDo, Amount, Payer). The world side of it
// stays in bizevents.go: spawning them, the drive, walking up, a fight with your staff, the fight if they turn on
// you, leaving in their car.
//
// The stages and the decision are now a quest (template business_protection_visit), started at once (no phone
// offer: it's an encounter, not a job), quiet (the visit's own notice is the one notice), and saved like any
// quest:
//
//	1 BusinessVisitStage arrive   they're here and their opening (with the actual demand) was really said to you
//	2 SpeakToNPC                  the demand talked over (topic: the purpose)
//	3 MakeDecision                accept / refuse, judged from YOUR words (or BizAgreed / BizRefused, checked
//	                              against what you said: an NPC can't decide for you)
//	4a BusinessVisitStage yes     the yes ending: the money moves as agreed (recorded once, with names)
//	4b BusinessVisitStage no      the no ending: they leave angry, or turn on you (a planned outcome until then)
//	5 EndVisit-like stage depart  they've gone
//
// bizResolve (once per visit: its CompareAndSwap) is the only place an ending happens, whoever reaches it first:
// the quest's decision, or the visitor's action once it's been checked. A visit whose quest couldn't be made (quests
// turned off) runs as before.

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

var (
	bizQuestMu sync.Mutex
	bizByQuest = map[string]*bizEvent{} // quest id -> its live visit
)

const encounterSource = "intelengine:visit"

func encounterQuest(q Quest) bool { return strings.HasPrefix(q.Source, encounterSource) }

// bizQuestOf: the visit's quest, if it has one.
func bizQuestOf(ev *bizEvent) (Quest, bool) {
	if ev == nil || ev.QuestID == "" {
		return Quest{}, false
	}
	return questCopy(ev.QuestID)
}

// createBizQuest: the quest for a business visit at your place (called as the visit is set up).
func createBizQuest(ev *bizEvent, pick bizPick) {
	if ev == nil || ev.Target != "player" || !C().QuestsEnabled {
		return
	}
	leader := npcSnapshot(ev.Leader)
	if leader.VNID == "" {
		return
	}
	group := firstNonEmpty(pick.Group, "visitors")
	q := &Quest{TemplateID: "business_protection_visit", Title: capFirst(group) + " at " + ev.Place, Category: "business",
		Summary: pick.Purpose, GiverID: leader.VNID, GiverKey: leader.Key, GiverName: leader.Name, Source: encounterSource + ":business",
		OfferDurationGameMinutes: 60}
	yesWords, noWords := firstNonEmpty(pick.IfYes, "they get what they came for and go"), firstNonEmpty(pick.IfNo, "they leave")
	q.Objectives = []*QuestObjective{
		{ID: "arrive", Type: "BusinessVisitStage", Description: "They come to you and say what they want", Params: map[string]any{"stage": "arrive"}},
		{ID: "talk", Type: "SpeakToNPC", Description: "Hear them out: " + pick.Purpose, Params: map[string]any{"actorId": leader.VNID, "topic": pick.Purpose, "requireAcknowledgement": false, "exchanges": 1}},
		{ID: "decide", Type: "MakeDecision", Description: "Accept or refuse", Params: map[string]any{"actorId": leader.VNID, "options": []any{"accept", "refuse"}},
			OnDecision: map[string]string{"accept": "outcome_yes", "refuse": "outcome_no"}},
		{ID: "outcome_yes", Type: "BusinessVisitStage", Description: "You agreed: " + yesWords, Params: map[string]any{"stage": "yes"}, OnSuccess: "depart", OutcomeID: "accepted"},
		{ID: "outcome_no", Type: "BusinessVisitStage", Description: "You refused: " + noWords, Params: map[string]any{"stage": "no"}, OnSuccess: "depart", OutcomeID: "refused"},
		{ID: "depart", Type: "BusinessVisitStage", Description: "They leave", Params: map[string]any{"stage": "depart"}, EndsQuest: true},
	}
	c, err := createQuest(q, encounterSource+":business")
	if err != nil {
		docWrite("quests", "business visit at "+ev.Place+": no quest for it ("+err.Error()+"); it runs as before")
		return
	}
	bizQuestMu.Lock()
	bizByQuest[c.ID] = ev
	bizQuestMu.Unlock()
	ev.QuestID = c.ID
	retagIntent(ev.Leader, func(ci *convIntent) { ci.QuestID, ci.ObjectiveID = c.ID, "arrive" })
	startEncounterQuest(c.ID)
}

// startEncounterQuest: straight to in progress (an encounter isn't offered or accepted), quietly.
func startEncounterQuest(id string) {
	questMu.Lock()
	q := questByID[id]
	if q == nil || q.Status != QDraft {
		questMu.Unlock()
		return
	}
	q.setStatus(QInProgress, "an encounter: it's happening")
	q.StartedAt, q.DecidedAt = time.Now(), time.Now()
	startObjectiveLocked(q, 0)
	saveQuestsLocked()
	cq := copyQuest(q)
	questMu.Unlock()
	questEvent("quest_started", cq, string(QDraft), "encounter")
	uiDirty()
}

func bizOfQuest(qid string) *bizEvent {
	bizQuestMu.Lock()
	defer bizQuestMu.Unlock()
	return bizByQuest[qid]
}

// bizDecisionOK (2.2.36): BizAgreed / BizRefused only stand when the player really said so (their last line to the
// visitor, within 2 minutes, or the visit's quest decision). A no also stands when they've stalled for 3 minutes
// after hearing the demand. The NPC can't declare that the player accepted.
func bizDecisionOK(ev *bizEvent, yes bool, forced bool) (bool, string) {
	if forced {
		return true, ""
	}
	if q, ok := bizQuestOf(ev); ok {
		for _, o := range q.Objectives {
			if o.ID == "decide" {
				if c := pStr(o, "chosen"); c != "" {
					return (c == "accept") == yes, ""
				}
			}
		}
	}
	said, at := lastPlayerLineTo(ev.Leader)
	if time.Since(at) < 2*time.Minute && said != "" {
		if yes && bizAgreeRe.MatchString(said) && !gunNegRe.MatchString(said) {
			return true, ""
		}
		if !yes && bizRefusalRe.MatchString(said) {
			return true, ""
		}
	}
	if !yes {
		if ci, ok := lastIntentByKey(intentKeyOf(ev.Leader)); ok && !ci.DeliveredAt.IsZero() && time.Since(ci.DeliveredAt) > 3*time.Minute {
			return true, "" // heard it 3 minutes ago and never agreed: stalling counts as no
		}
	}
	if yes {
		return false, playerName() + " hasn't agreed (nothing they said was a yes)"
	}
	return false, playerName() + " hasn't refused (nothing they said was a no)"
}

// bizDecided: an ending happened (bizResolve): the quest's decision follows it, so the quest takes that branch.
func bizDecided(ev *bizEvent, yes bool) {
	if ev == nil || ev.QuestID == "" {
		return
	}
	questMu.Lock()
	defer questMu.Unlock()
	q := questByID[ev.QuestID]
	if q == nil {
		return
	}
	for _, o := range q.Objectives {
		if o.ID == "decide" && pStr(o, "chosen") == "" {
			if o.Params == nil {
				o.Params = map[string]any{}
			}
			k := q.ID + "/" + o.ID
			qSigMu.Lock()
			if yes {
				sigOfLocked(k).Chosen = 1
			} else {
				sigOfLocked(k).Chosen = 2
			}
			qSigMu.Unlock()
		}
	}
}

// recordBizPayment: a business visit's money, as a quest transaction (names, once).
func recordBizPayment(ev *bizEvent, toPlayer bool, status string) {
	if ev == nil || ev.QuestID == "" || ev.Amount <= 0 {
		return
	}
	leader := npcSnapshot(ev.Leader)
	t := QuestTransaction{ID: "tx-" + ev.QuestID + "-outcome", QuestID: ev.QuestID, ObjectiveID: "outcome_yes", Kind: "money", Amount: ev.Amount, Currency: "USD",
		Reason: ev.Purpose, Status: status, At: time.Now()}
	if toPlayer {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = leader.VNID, firstNonEmpty(leader.Name, ev.Group), "player", playerName()
	} else {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = "player", playerName(), leader.VNID, firstNonEmpty(leader.Name, ev.Group)
	}
	putTxn(t)
	if q, ok := questCopy(ev.QuestID); ok && txnDone(status) {
		txnMemories(q, t)
	}
}

func init() {
	regObj(&objHandler{Name: "BusinessVisitStage", Phase: 5, Desc: "A stage of a business visit at your place (made by IntelEngine; the visit itself runs in the world).",
		Params: []objParam{{"stage", "string", "arrive, yes, no or depart", true}},
		Validate: func(q *Quest, o *QuestObjective) error {
			switch pStr(o, "stage") {
			case "arrive", "yes", "no", "depart":
				return nil
			}
			return errors.New("stage: arrive, yes, no or depart")
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			ev := bizOfQuest(q.ID)
			if ev == nil {
				// after a restart the visit isn't in the world any more: it ended there
				if time.Since(q.StartedAt) > 2*time.Minute {
					return objResult{Failed: true, Reason: "the visit ended while ViceNet was closed"}
				}
				return objResult{Progress: "on their way"}
			}
			res := int32(0)
			if ev.Result != nil {
				res = ev.Result.Load()
			}
			switch pStr(o, "stage") {
			case "arrive":
				if ci, ok := lastIntentByKey(intentKeyOf(ev.Leader)); ok && !ci.DeliveredAt.IsZero() {
					return objResult{Done: true}
				}
				if res != 0 || ev.Hostile {
					return objResult{Done: true} // it went straight to an ending (a fight first)
				}
				if ev.bizNear() {
					return objResult{Progress: "they're telling you why they came"}
				}
				return objResult{Progress: "they're at " + ev.Place}
			case "yes":
				switch res {
				case 0:
					go bizResolve(ev, true, "you accepted")
					return objResult{Progress: "settling it"}
				case 1:
					return objResult{Done: true}
				default:
					return objResult{Failed: true, Reason: "it didn't go through (you didn't have the money)"}
				}
			case "no":
				if res == 0 {
					go bizResolve(ev, false, "you refused")
					return objResult{Progress: "they take it badly"}
				}
				return objResult{Done: true}
			case "depart":
				gone := true
				if s != nil {
					for _, id := range ev.IDs {
						if p, ok := s.ped(id); ok && !p.Dead && pedDistXY(p, ev.X, ev.Y) < 40 {
							gone = false
						}
					}
				}
				if gone || time.Since(q.StartedAt) > 30*time.Minute {
					return objResult{Done: true}
				}
				if ev.Hostile {
					return objResult{Progress: "they turned on you"}
				}
				return objResult{Progress: "they're leaving"}
			}
			return objResult{}
		}})
}

func pedDistXY(p Ped, x, y float64) float64 {
	dx, dy := p.X-x, p.Y-y
	return math.Sqrt(dx*dx + dy*dy)
}

// ---- the player's last line to someone (for checking a decision an NPC reports)

var (
	lastToMu sync.Mutex
	lastTo   = map[string]struct {
		text string
		at   time.Time
	}{}
)

func notePlayerLineTo(target, text string) {
	if target == "" {
		return
	}
	lastToMu.Lock()
	lastTo[intentKeyOf(target)] = struct {
		text string
		at   time.Time
	}{text, time.Now()}
	lastToMu.Unlock()
}

func lastPlayerLineTo(id string) (string, time.Time) {
	lastToMu.Lock()
	defer lastToMu.Unlock()
	v := lastTo[intentKeyOf(id)]
	return v.text, v.at
}

func bizQuestNote(ev *bizEvent) string {
	if ev == nil || ev.QuestID == "" {
		return ""
	}
	return fmt.Sprintf(" (quest %s)", ev.QuestID)
}

// encounterBranches (2.2.36): a visit template's decision branches: the first option goes on to the next step (the
// help, the deal), any other ends the visit (its EndVisit step), which ends the quest.
func encounterBranches(q *Quest) {
	endID := ""
	for _, o := range q.Objectives {
		if o.Type == "EndVisit" {
			endID = o.ID
			o.EndsQuest = true
		}
	}
	for i, o := range q.Objectives {
		if o.ID == "" {
			o.ID = fmt.Sprintf("objective_%d", i+1)
		}
	}
	for i, o := range q.Objectives {
		if o.Type != "MakeDecision" || i+1 >= len(q.Objectives) || endID == "" {
			continue
		}
		opts := decisionOptions(o)
		if len(opts) < 2 {
			continue
		}
		o.OnDecision = map[string]string{opts[0]: q.Objectives[i+1].ID}
		for _, op := range opts[1:] {
			o.OnDecision[op] = endID
		}
	}
}
