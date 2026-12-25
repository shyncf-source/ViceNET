package main

// (2.2.36) VisitPlayer: a quest step that sends someone to you (or to a place of yours), through the existing visit
// system (visit.go: spawning, driving over, getting out, walking up, the arrival line), with the reason for the
// visit as a conversation intent (convintent.go).
//
// MeetNPC puts someone somewhere for you to find; VisitPlayer brings them to you. It isn't in personSteps, so the
// quest presence controller never places them at a fixed spot while they're on their way.
//
// Done:
//   - requireConversation false: once they've arrived (the visit says "arrived");
//   - requireConversation true (default): arrived, and a line that carries the requiredTopic / purpose was actually
//     said to you (a greeting isn't it); with requirePlayerResponse, also once you've answered them.
//
// The visitor never becomes your companion from it (Visit.QuestID). What's been delivered is kept on the step
// (params introDelivered / playerAnswered), so after a reload the visit is brought back without repeating an
// opening that was already said, and an opening that was cut off is said again. A visit that doesn't happen is
// brought back (allowReschedule, default true) up to 3 times.

import (
	"errors"
	"fmt"
	"time"
)

func init() {
	regObj(&objHandler{Name: "VisitPlayer", Phase: 3, Desc: "Someone comes to you (or to a place of yours) for a reason, and tells you why (they speak first).",
		Params: []objParam{{"actorId", "string", "the visitor's ViceNet ID (default: the giver)", false},
			{"destinationMode", "string", "player (default: wherever you are) or location", false},
			{"locationKey", "string", "with destinationMode location: one of the quest's locations (a place of yours)", false},
			{"purpose", "string", "why they come, in words (said by them on arrival)", true},
			{"requiredTopic", "string", "what has to come across (default: the purpose)", false},
			{"requireConversation", "bool", "they have to tell you why they came (default true)", false},
			{"requirePlayerResponse", "bool", "and you have to answer them (default false)", false},
			{"allowReschedule", "bool", "a visit that falls through is set up again, up to 3 times (default true)", false}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if pStr(o, "purpose") == "" {
				return errors.New("purpose is needed (why they come)")
			}
			if pStr(o, "destinationMode") == "location" {
				if _, err := questLoc(q, o); err != nil {
					return err
				}
			}
			return defaultGiver(q, o)
		},
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
			sigReset(q, o)
			cq, co := copyQuest(q), *o
			go visitPlayerStart(cq, co)
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, ok := apiPerson(stepActor(q, o))
			if !ok {
				return objResult{Failed: true, Reason: "the visitor isn't known any more"}
			}
			if n.Deceased {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			v := visitOf(n.Key)
			needTalk := pBoolDef(o, "requireConversation", true)
			needReply := pBoolDef(o, "requirePlayerResponse", false)
			delivered := pBoolDef(o, "introDelivered", false)
			answered := pBoolDef(o, "playerAnswered", false)
			if ci, ok := openIntentByKey(n.Key); ok && ci.QuestID == q.ID && ci.ObjectiveID == o.ID {
				if !ci.DeliveredAt.IsZero() && !delivered {
					o.Params["introDelivered"], delivered = true, true
				}
				if ci.State == "completed" && needReply && delivered {
					o.Params["playerAnswered"], answered = true, true
				}
			} else if ci, ok := lastIntentByKey(n.Key); ok && ci.QuestID == q.ID && ci.ObjectiveID == o.ID {
				if !ci.DeliveredAt.IsZero() {
					o.Params["introDelivered"], delivered = true, true
				}
				if ci.State == "completed" && needReply && delivered {
					o.Params["playerAnswered"], answered = true, true
				}
			}
			arrived := v != nil && v.QuestID == q.ID && v.State == "arrived"
			if pBoolDef(o, "arrived", false) {
				arrived = true
			} else if arrived {
				o.Params["arrived"] = true
			}
			switch {
			case !needTalk && arrived:
				return objResult{Done: true}
			case needTalk && delivered && (!needReply || answered):
				return objResult{Done: true}
			}
			// no visit running for this step (a reload, or it fell through): set up again
			if v == nil || v.QuestID != q.ID || v.State == "failed" {
				tries := int(pNum(o, "visitTries", 0))
				if !pBoolDef(o, "allowReschedule", true) && tries >= 1 {
					return objResult{Failed: true, Reason: n.Name + "'s visit didn't happen"}
				}
				if tries >= 4 {
					return objResult{Failed: true, Reason: n.Name + "'s visit fell through three times"}
				}
				if t, _ := o.Params["visitAt"].(string); t != "" {
					if at, err := time.Parse(time.RFC3339, t); err == nil && time.Since(at) < 45*time.Second {
						return objResult{Progress: n.Name + " is on the way"}
					}
				}
				cq, co := copyQuest(q), *o
				go visitPlayerStart(cq, co)
				return objResult{Progress: n.Name + " is on the way"}
			}
			switch {
			case !arrived:
				return objResult{Progress: n.Name + " is on the way to you"}
			case !delivered:
				return objResult{Progress: n.Name + " is here to tell you why they came"}
			default:
				return objResult{Progress: "answer " + n.Name}
			}
		}})
}

// visitPlayerStart: the visit for a VisitPlayer step (or again, after a reload / a visit that fell through).
func visitPlayerStart(q Quest, o QuestObjective) {
	n, ok := apiPerson(stepActor(&q, &o))
	if !ok {
		return
	}
	questMu.Lock()
	if lq := questByID[q.ID]; lq != nil {
		if lo := lq.cur(); lo != nil && lo.ID == o.ID {
			if lo.Params == nil {
				lo.Params = map[string]any{}
			}
			lo.Params["visitTries"] = pNum(lo, "visitTries", 0) + 1
			lo.Params["visitAt"] = time.Now().Format(time.RFC3339)
		}
	}
	questMu.Unlock()
	if v := visitOf(n.Key); v != nil && v.QuestID == q.ID && v.State != "failed" && v.State != "arrived" {
		return // already on the way for this step
	}
	purpose := pStr(&o, "purpose")
	msg, err := startVisit(n, "player", false, purpose)
	if err != nil {
		docWrite("quests", fmt.Sprintf("%s: %s's visit couldn't be set up: %v", q.Title, n.Name, err))
		return
	}
	visitMu.Lock()
	if v := visits[n.Key]; v != nil {
		v.QuestID, v.ObjID = q.ID, o.ID
		v.Reason = purpose
		v.WantReply = pBoolDef(&o, "requirePlayerResponse", false)
		if pStr(&o, "destinationMode") == "location" {
			if l, err := questLoc(&q, &o); err == nil {
				v.DestX, v.DestY, v.DestZ, v.destSet = l.X, l.Y, l.Z, true
			}
		}
	}
	delivered := pBoolDef(&o, "introDelivered", false)
	ent := ""
	if v := visits[n.Key]; v != nil {
		ent = v.Ent
	}
	visitMu.Unlock()
	if ent != "" { // the visit's intent (registered as it set off) belongs to this step, with the step's topic
		topic := firstNonEmpty(pStr(&o, "requiredTopic"), purpose)
		retagIntent(ent, func(ci *convIntent) {
			ci.QuestID, ci.ObjectiveID, ci.Reason, ci.Topic = q.ID, o.ID, purpose, topic
			ci.WantReply = pBoolDef(&o, "requirePlayerResponse", false)
		})
	}
	if delivered {
		// said before the reload: not again; they're here to hear your answer
		visitMu.Lock()
		if v := visits[n.Key]; v != nil {
			v.arrivalSaid, v.greeted = true, true
		}
		visitMu.Unlock()
	}
	docWrite("quests", fmt.Sprintf("%s: %s (%s)", q.Title, msg, purpose))
}

// openIntentByKey / lastIntentByKey: a person's intent by their record key (open, or the last one even if closed).
func openIntentByKey(key string) (convIntent, bool) {
	intentMu.Lock()
	defer intentMu.Unlock()
	ci := intents[key]
	if ci == nil || intentClosed(ci.State) {
		return convIntent{}, false
	}
	return *ci, true
}

func lastIntentByKey(key string) (convIntent, bool) {
	intentMu.Lock()
	defer intentMu.Unlock()
	ci := intents[key]
	if ci == nil {
		return convIntent{}, false
	}
	return *ci, true
}
