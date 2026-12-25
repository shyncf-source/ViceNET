package main

// (2.2.7) Quests, phases 2 and 3: the steps that need people, not only places.
//
// Phase 2: SpeakToNPC, TransportNPC, EscortNPC, ReportBack, RecruitNPC, ReturnToNPC.
// Phase 3: PersuadeNPC, IntroduceNPCs, ObtainInformation, MakeDecision, AttendEvent, EndVisit.
//
// What's checked against the game (positions, who rides in your car, who follows you, who's alive, the game
// clock) is never decided by the AI. What's said is taken from the real conversation: the lines you and they say
// in person (addDialogue) and the texts. Three steps need to know what a line MEANT (did they agree, did they
// tell you, which option did you pick): one short yes/no question to the model about the actual line, never a
// guess about lines nobody said.
//
// A step's handler never blocks (it runs under the quest lock): the conversation hooks below record what
// happened in qSigs, off the lock, and the handlers read it.

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// qSig: what's happened for one step (quest id + "/" + objective id).
type qSig struct {
	PlayerLines int  // lines you said to them, in person, since the step started
	Replies     int  // their answers to you, in person
	Texted      bool // you texted them since the step started
	Agreed      bool // PersuadeNPC: they said yes
	Told        bool // ObtainInformation: they told you
	Chosen      int  // MakeDecision: the option you picked (1-based, 0 = none yet)
	Rode        bool // TransportNPC: they've been in your car
	Together    bool // IntroduceNPCs: the two talked with you there
	Following   bool // EscortNPC: they were asked to come along (by this step)
	HadVisit    bool // EndVisit: a visit of theirs was on when the step started
	judging     bool
	lastJudge   time.Time
	// (2.2.36) topic-aware conversation steps (SpeakToNPC with a topic, CollectMoney's agreement): the semantic
	// outcomes seen in real, delivered lines between you and them since the step started, and the evidence
	Epoch        int             // bumped by sigReset: a judgement that finishes after the step moved on is dropped
	Outcomes     map[string]bool // TopicIntroduced, TopicAcknowledged, QuestionAsked, InformationProvided, OfferMade, AgreementReached, OfferRejected, PaymentRequested, PaymentAgreed, PaymentRefused, MessageDelivered
	RaisedBy     string          // who brought the topic up first: "player" or "npc"
	Evidence     []string        // the lines that counted, with who said them
	topicJudging bool
}

var (
	qSigMu sync.Mutex
	qSigs  = map[string]*qSig{}
)

func sigKey(q *Quest, o *QuestObjective) string { return q.ID + "/" + o.ID }

// sigOf: the step's record (made when missing). Caller holds qSigMu.
func sigOfLocked(k string) *qSig {
	s := qSigs[k]
	if s == nil {
		s = &qSig{}
		qSigs[k] = s
	}
	return s
}

func sigRead(q *Quest, o *QuestObjective) qSig {
	qSigMu.Lock()
	defer qSigMu.Unlock()
	return *sigOfLocked(sigKey(q, o))
}

var sigEpoch int

func sigReset(q *Quest, o *QuestObjective) {
	qSigMu.Lock()
	sigEpoch++
	qSigs[sigKey(q, o)] = &qSig{Epoch: sigEpoch}
	qSigMu.Unlock()
}

// liveStep: a running quest's current step, copied out of the lock.
type liveStep struct {
	q Quest
	o QuestObjective
}

func liveSteps() []liveStep {
	questMu.Lock()
	defer questMu.Unlock()
	var out []liveStep
	for _, q := range questsSortedLocked() {
		if q.Status != QInProgress {
			continue
		}
		if o := q.cur(); o != nil && o.Status == ObjActive {
			out = append(out, liveStep{copyQuest(q), *o})
		}
	}
	return out
}

// stepActor: the step's person (actorId, or the giver when it's left out).
func stepActor(q *Quest, o *QuestObjective) string {
	if a := pStr(o, "actorId"); a != "" {
		return a
	}
	return q.GiverID
}

func defaultGiver(q *Quest, o *QuestObjective) error {
	if pStr(o, "actorId") == "" {
		if o.Params == nil {
			o.Params = map[string]any{}
		}
		o.Params["actorId"] = q.GiverID
	}
	_, err := questActor(pStr(o, "actorId"))
	return err
}

// livePed: the person's ped right now (their ViceNet ID -> the game's ped), if they're in the world.
func livePed(s *Snapshot, vn string) (NPC, Ped, bool) {
	n, ok := apiPerson(vn)
	if !ok || s == nil {
		return n, Ped{}, false
	}
	if n.ID != "" {
		if p, ok := s.ped(n.ID); ok {
			return n, p, true
		}
	}
	if id, ok := inWorld(s, n); ok { // (2.2.9) the same person under another entity
		if p, ok := s.ped(id); ok {
			return n, p, true
		}
	}
	return n, Ped{}, false
}

// ---------------------------------------------------------------- the hooks

// questHeard: a line said in person (from addDialogue). Off the caller's path.
func questHeard(speaker, target, text string) {
	if speaker == "" || target == "" || strings.TrimSpace(text) == "" || target == "phone" || target == "self" {
		return
	}
	steps := liveSteps()
	if len(steps) == 0 {
		return
	}
	s := currentWorld()
	for _, st := range steps {
		q, o := st.q, st.o
		k := q.ID + "/" + o.ID
		switch o.Type {
		case "SpeakToNPC", "ReportBack", "PersuadeNPC", "ObtainInformation", "MakeDecision", "AcquireItem", "DeliverItem", "CollectMoney", "TransferMoney":
			n, ok := apiPerson(stepActor(&q, &o))
			if !ok || n.ID == "" {
				continue
			}
			if o.Type == "ReportBack" && pStr(&o, "how") == "text" {
				continue
			}
			if speaker == "player" && target == n.ID {
				qSigMu.Lock()
				sigOfLocked(k).PlayerLines++
				qSigMu.Unlock()
				noteTxnLine(q, o, "player", text) // (2.2.36)
				if o.Type == "MakeDecision" {
					go judgeStep(q, o, text, "player")
				}
				if stepTopic(&o) != "" { // (2.2.36) a conversation about something: what the line did
					go judgeTopic(q, o, text, "player")
				}
			} else if speaker == n.ID && target == "player" {
				noteTxnLine(q, o, n.ID, text)
				qSigMu.Lock()
				sg := sigOfLocked(k)
				answered := sg.PlayerLines > 0
				if answered {
					sg.Replies++
				}
				qSigMu.Unlock()
				if answered && (o.Type == "PersuadeNPC" || o.Type == "ObtainInformation") {
					go judgeStep(q, o, text, "npc")
				}
				if answered && stepTopic(&o) != "" {
					go judgeTopic(q, o, text, "npc")
				}
			}
		case "IntroduceNPCs":
			a, _, okA := livePed(s, pStr(&o, "actorId"))
			b, _, okB := livePed(s, pStr(&o, "otherId"))
			if !okA || !okB || !introClose(s, a.ID, b.ID) {
				continue
			}
			ids := map[string]bool{a.ID: true, b.ID: true}
			// the two talk to each other, or you talk to one of them, with all three of you together
			if (ids[speaker] && ids[target]) || (speaker == "player" && ids[target]) || (ids[speaker] && target == "player") {
				qSigMu.Lock()
				sigOfLocked(k).Together = true
				qSigMu.Unlock()
			}
		}
	}
}

// introClose: both people within 5 m of each other and you within 8 m of both.
func introClose(s *Snapshot, a, b string) bool {
	if s == nil {
		return false
	}
	pa, okA := s.ped(a)
	pb, okB := s.ped(b)
	if !okA || !okB || pa.Dead || pb.Dead {
		return false
	}
	return pedDist(pa, pb) <= 5 && s.distToPlayer(pa) <= 8 && s.distToPlayer(pb) <= 8
}

// questTexted: a text, either way (from playerTexts and npcTextsN). fromPlayer: you sent it.
func questTexted(key, text string, fromPlayer bool) {
	steps := liveSteps()
	for _, st := range steps {
		q, o := st.q, st.o
		n, ok := apiPerson(stepActor(&q, &o))
		if !ok || n.Key != key {
			continue
		}
		k := q.ID + "/" + o.ID
		switch o.Type {
		case "ReportBack":
			if fromPlayer && pStr(&o, "how") != "person" {
				qSigMu.Lock()
				sigOfLocked(k).Texted = true
				qSigMu.Unlock()
			}
		case "MakeDecision":
			if fromPlayer {
				go judgeStep(q, o, text, "player")
			}
		case "PersuadeNPC", "ObtainInformation":
			if fromPlayer {
				qSigMu.Lock()
				sigOfLocked(k).Texted = true
				qSigMu.Unlock()
			} else if sigRead(&q, &o).Texted {
				go judgeStep(q, o, text, "npc")
			}
		}
	}
}

// judgeStep: what a real line meant, for the three steps that depend on it. One question at a time per step.
func judgeStep(q Quest, o QuestObjective, line, who string) {
	k := q.ID + "/" + o.ID
	qSigMu.Lock()
	sg := sigOfLocked(k)
	if sg.judging || sg.Agreed || sg.Told || sg.Chosen > 0 {
		qSigMu.Unlock()
		return
	}
	sg.judging = true
	qSigMu.Unlock()
	defer func() {
		qSigMu.Lock()
		sigOfLocked(k).judging = false
		qSigMu.Unlock()
	}()
	n, _ := apiPerson(stepActor(&q, &o))
	var question string
	switch o.Type {
	case "PersuadeNPC":
		question = fmt.Sprintf("%s was trying to talk %s into this: %s.\n%s just said: %q\nDid %s clearly AGREE to it in that line (not maybe, not later, not sarcasm)? Answer only YES or NO.", playerName(), n.Name, pStr(&o, "goal"), n.Name, line, n.Name)
	case "ObtainInformation":
		question = fmt.Sprintf("%s needed to find out this from %s: %s.\n%s just said: %q\nDoes that line actually GIVE that information (the real answer, not a refusal, a dodge or a promise to tell later)? Answer only YES or NO.", playerName(), n.Name, pStr(&o, "info"), n.Name, line)
	case "MakeDecision":
		opts := decisionOptions(&o)
		var b strings.Builder
		for i, op := range opts {
			fmt.Fprintf(&b, "%d. %s\n", i+1, op)
		}
		question = fmt.Sprintf("%s had to choose, and tell %s, one of these:\n%s%s just said to %s: %q\nWhich option did %s clearly choose in that line? Answer only the number, or 0 if none was clearly chosen.", playerName(), n.Name, b.String(), playerName(), n.Name, line, playerName())
	default:
		return
	}
	out, err := chat("default", []Msg{{Role: "user", Content: question}}, "Quests")
	if err != nil {
		return
	}
	ans := strings.ToUpper(strings.TrimSpace(out))
	qSigMu.Lock()
	sg = sigOfLocked(k)
	sg.lastJudge = time.Now()
	switch o.Type {
	case "PersuadeNPC":
		sg.Agreed = strings.HasPrefix(ans, "YES")
	case "ObtainInformation":
		sg.Told = strings.HasPrefix(ans, "YES")
	case "MakeDecision":
		var c int
		fmt.Sscanf(strings.Trim(ans, " .*"), "%d", &c)
		if c >= 1 && c <= len(decisionOptions(&o)) {
			sg.Chosen = c
		}
	}
	qSigMu.Unlock()
	docWrite("quests", fmt.Sprintf("%s (%s): %q -> %s", q.Title, o.Type, truncate(line, 80), truncate(ans, 20)))
}

func decisionOptions(o *QuestObjective) []string {
	var out []string
	if o.Params == nil {
		return nil
	}
	switch v := o.Params["options"].(type) {
	case []any:
		for _, x := range v {
			if s := strings.TrimSpace(fmt.Sprint(x)); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, v...)
	case string:
		for _, x := range strings.Split(v, "|") {
			if s := strings.TrimSpace(x); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// questPersonNote: for a person's own prompts while a quest involves them (not the giver: questOfferNote is
// theirs): what you may come to them about. They decide for themselves.
func questPersonNote(n NPC) []string {
	if n.VNID == "" {
		return nil
	}
	var out []string
	out = append(out, questGiverNotes(n)...) // (2.2.10) the jobs they gave, in full
	for _, st := range liveSteps() {
		q, o := st.q, st.o
		if q.GiverID == n.VNID {
			continue // in questGiverNotes
		}
		if stepActor(&q, &o) != n.VNID && pStr(&o, "otherId") != n.VNID {
			continue
		}
		switch o.Type {
		case "MeetNPC", "SpeakToNPC", "ReturnToNPC", "ReportBack", "MakeDecision", "RecruitNPC":
			// (2.2.10) someone the job sends the player to knows they're coming, and why
			where := ""
			if l := q.Locations[pStr(&o, "locationKey")]; l != nil {
				where = " here at " + l.Label
			}
			out = append(out, fmt.Sprintf("%s asked %s to come see you%s: %s (%s). You're expecting them: when they show up you know what it's about and play your part in it, as yourself.", q.GiverName, playerName(), where, objWords(q, &o), stripVNIDs(q.Summary)))
		case "DeliverItem", "AcquireItem", "CollectMoney", "TransferMoney":
			// (2.2.14) the man the envelope was for didn't know what he was there for ("the guy for what?")
			where := ""
			if l := q.Locations[pStr(&o, "locationKey")]; l != nil {
				where = " at " + l.Label
			}
			var what string
			switch o.Type {
			case "DeliverItem":
				what = fmt.Sprintf("%s is bringing you %s from %s. You're waiting%s for exactly that: when a man or woman walks up to you, you check if they're from %s (\"%s sent you?\") and take it.", playerName(), firstNonEmpty(pStr(&o, "item"), "something"), q.GiverName, where, firstWord(q.GiverName), firstWord(q.GiverName))
			case "AcquireItem":
				what = fmt.Sprintf("You're holding %s for %s, and %s is coming%s to collect it for them. When they walk up and say %s sent them, you hand it over (GiveItemToPlayer).", firstNonEmpty(pStr(&o, "item"), "something"), q.GiverName, playerName(), where, firstWord(q.GiverName))
			case "CollectMoney":
				what = fmt.Sprintf("You owe %s money (%s), and %s is coming%s to collect it for them. You know what it's about the moment they say %s's name; whether you pay up easily is up to you.", q.GiverName, moneyWords(pNum(&o, "amount", 0)), playerName(), where, firstWord(q.GiverName))
			case "TransferMoney":
				what = fmt.Sprintf("%s is bringing you money (%s) from %s%s. You're expecting it.", playerName(), moneyWords(pNum(&o, "amount", 0)), q.GiverName, where)
			}
			out = append(out, what+" What it's about: "+stripVNIDs(q.Summary))
		case "PersuadeNPC":
			out = append(out, fmt.Sprintf("%s may try to talk you into this: %s. It's your call: agree only if they convince you, as yourself.", playerName(), pStr(&o, "goal")))
		case "ObtainInformation":
			out = append(out, fmt.Sprintf("%s may ask you about this: %s. You know it. Whether you tell them is up to you, as yourself.", playerName(), pStr(&o, "info")))
		case "EscortNPC", "TransportNPC":
			if l := q.Locations[pStr(&o, "locationKey")]; l != nil {
				out = append(out, fmt.Sprintf("%s is taking you to %s (%s asked them to). You go along with it.", playerName(), l.Label, q.GiverName))
			}
		case "IntroduceNPCs":
			other := pStr(&o, "otherId")
			if other == n.VNID {
				other = pStr(&o, "actorId")
			}
			if m, ok := apiPerson(other); ok {
				out = append(out, fmt.Sprintf("%s wants to introduce you to %s.", playerName(), m.Name))
			}
		}
	}
	return out
}

// ---------------------------------------------------------------- the steps

func init() {
	speakParams := []objParam{{"actorId", "string", "their ViceNet ID (default: the giver)", false}, {"exchanges", "number", "your lines they answer (default 2)", false},
		{"topic", "string", "(2.2.36) what the talk has to be about (\"Ray's $500 debt\"): a greeting or small talk doesn't count", false},
		{"requiredIntent", "string", "(2.2.36) optional: confront_about_debt, ask_question, deliver_message, make_offer, request_payment", false},
		{"requirePlayerInitiation", "bool", "(2.2.36) you must be the one who brings the topic up (default false)", false},
		{"requireAcknowledgement", "bool", "(2.2.36) they must acknowledge the topic (default true when there's a topic)", false}}
	regObj(&objHandler{Name: "SpeakToNPC", Phase: 2, Desc: "Talk with someone in person: they answer you (a real conversation, not ambient lines). With a topic, the talk has to really be about it.", Params: speakParams,
		Validate: defaultGiver,
		Start:    func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, ok := apiPerson(stepActor(q, o))
			if ok && n.Deceased {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			sg := sigRead(q, o)
			need := int(pNum(o, "exchanges", 2))
			if need < 1 {
				need = 1
			}
			if topic := stepTopic(o); topic != "" { // (2.2.36) the talk has to be about the thing
				if ok, why := topicStepDone(o, sg); ok && sg.Replies >= 1 {
					return objResult{Done: true}
				} else {
					return objResult{Progress: fmt.Sprintf("talk to %s about %s (%s)", n.Name, topic, why)}
				}
			}
			if sg.Replies >= need {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("talk to %s (%d of %d)", n.Name, sg.Replies, need)}
		}})
	regObj(&objHandler{Name: "ReturnToNPC", Phase: 2, Desc: "Go back to someone (default: the giver) in person.",
		Params:   []objParam{{"actorId", "string", "their ViceNet ID (default: the giver)", false}, {"radius", "number", "metres (default 6)", false}},
		Validate: defaultGiver,
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, p, ok := livePed(s, stepActor(q, o))
			if n.Deceased || (ok && p.Dead) {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			if !ok {
				return objResult{Progress: "go back to " + n.Name}
			}
			d := s.distToPlayer(p)
			if d <= pNum(o, "radius", 6) {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("%s: %s away", n.Name, distWords(d))}
		}})
	regObj(&objHandler{Name: "ReportBack", Phase: 2, Desc: "Tell someone (default: the giver) how it went: a text, or in person (they answer you).",
		Params:   []objParam{{"actorId", "string", "their ViceNet ID (default: the giver)", false}, {"how", "string", "text | person | either (default either)", false}},
		Validate: defaultGiver,
		Start:    func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, _ := apiPerson(stepActor(q, o))
			if n.Deceased {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			sg := sigRead(q, o)
			if sg.Texted || sg.Replies >= 1 {
				return objResult{Done: true}
			}
			switch pStr(o, "how") {
			case "text":
				return objResult{Progress: "text " + n.Name + " how it went"}
			case "person":
				return objResult{Progress: "tell " + n.Name + " in person"}
			}
			return objResult{Progress: "tell " + n.Name + " how it went (text or in person)"}
		}})
	regObj(&objHandler{Name: "RecruitNPC", Phase: 2, Desc: "Get someone to come with you as a companion (they decide when you ask).",
		Params:   []objParam{{"actorId", "string", "their ViceNet ID", true}},
		Validate: func(q *Quest, o *QuestObjective) error { _, err := questActor(pStr(o, "actorId")); return err },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, ok := apiPerson(pStr(o, "actorId"))
			if !ok {
				return objResult{Progress: "find them"}
			}
			if n.Deceased {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			if n.Following || n.Guard {
				return objResult{Done: true}
			}
			return objResult{Progress: "get " + n.Name + " to come with you"}
		}})
	placeWho := []objParam{{"actorId", "string", "their ViceNet ID", true}, {"locationKey", "string", "a key of the quest's locations", true}, {"radius", "number", "metres (default 30)", false}}
	validPlaceWho := func(q *Quest, o *QuestObjective) error {
		if _, err := questActor(pStr(o, "actorId")); err != nil {
			return err
		}
		_, err := questLoc(q, o)
		return err
	}
	regObj(&objHandler{Name: "TransportNPC", Phase: 2, Desc: "Drive someone to a place: they ride in your car and get there with you.", Params: placeWho,
		Validate: validPlaceWho,
		Start:    func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			n, p, ok := livePed(s, pStr(o, "actorId"))
			if n.Deceased || (ok && p.Dead) {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			if !ok {
				return objResult{Progress: "pick up " + n.Name}
			}
			k := sigKey(q, o)
			if p.Inpv {
				qSigMu.Lock()
				sigOfLocked(k).Rode = true
				qSigMu.Unlock()
			}
			sg := sigRead(q, o)
			r := placeR(o, 30)
			dp := math.Hypot(p.X-l.X, p.Y-l.Y)
			if sg.Rode && dp <= r && math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y) <= r+10 {
				return objResult{Done: true}
			}
			if !sg.Rode {
				return objResult{Progress: fmt.Sprintf("pick up %s (%s away)", n.Name, distWords(s.distToPlayer(p)))}
			}
			return objResult{Progress: fmt.Sprintf("drive %s to %s (%s away)", n.Name, l.Label, distWords(dp))}
		}})
	regObj(&objHandler{Name: "EscortNPC", Phase: 2, Desc: "Get someone safely to a place: they come with you (as a companion while it lasts) and get there alive.", Params: placeWho,
		Validate: validPlaceWho,
		Start:    func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			n, p, ok := livePed(s, pStr(o, "actorId"))
			if n.Deceased || (ok && p.Dead) {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			if !ok {
				return objResult{Progress: "meet " + n.Name}
			}
			k := sigKey(q, o)
			sg := sigRead(q, o)
			// within talking range: asked to come along (once, by this step); they follow you as a companion
			if !sg.Following && s.distToPlayer(p) <= 8 && !n.Following && !n.Guard {
				qSigMu.Lock()
				sigOfLocked(k).Following = true
				qSigMu.Unlock()
				id := n.ID
				go func() {
					if makeCompanion(id, "quest escort") {
						docWrite("quests", npcName(id)+" comes with you (escort)")
					}
				}()
			}
			r := placeR(o, 30)
			dp := math.Hypot(p.X-l.X, p.Y-l.Y)
			if dp <= r && s.distToPlayer(p) <= r+15 {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("get %s to %s (%s away)", n.Name, l.Label, distWords(dp))}
		}})

	// ---- phase 3
	regObj(&objHandler{Name: "PersuadeNPC", Phase: 3, Desc: "Talk someone into something (in person or by text): done when they actually agree in what they say.",
		Params: []objParam{{"actorId", "string", "their ViceNet ID", true}, {"goal", "string", "what they have to agree to, in words", true}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if pStr(o, "goal") == "" {
				return errors.New("goal is needed")
			}
			_, err := questActor(pStr(o, "actorId"))
			return err
		},
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, _ := apiPerson(pStr(o, "actorId"))
			if n.Deceased {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			if sigRead(q, o).Agreed {
				return objResult{Done: true}
			}
			return objResult{Progress: "convince " + n.Name + ": " + pStr(o, "goal")}
		}})
	regObj(&objHandler{Name: "ObtainInformation", Phase: 3, Desc: "Find something out from the right person (in person or by text): done when they actually tell you.",
		Params: []objParam{{"actorId", "string", "their ViceNet ID", true}, {"info", "string", "what you need to learn, in words", true}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if pStr(o, "info") == "" {
				return errors.New("info is needed")
			}
			_, err := questActor(pStr(o, "actorId"))
			return err
		},
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, _ := apiPerson(pStr(o, "actorId"))
			if n.Deceased {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			if sigRead(q, o).Told {
				return objResult{Done: true}
			}
			return objResult{Progress: "find out from " + n.Name + ": " + pStr(o, "info")}
		}})
	regObj(&objHandler{Name: "IntroduceNPCs", Phase: 3, Desc: "Bring two people together: both with you (within 5 m of each other) and talking.",
		Params: []objParam{{"actorId", "string", "the first person's ViceNet ID", true}, {"otherId", "string", "the second person's ViceNet ID", true}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if _, err := questActor(pStr(o, "actorId")); err != nil {
				return err
			}
			if pStr(o, "otherId") == pStr(o, "actorId") {
				return errors.New("two different people are needed")
			}
			_, err := questActor(pStr(o, "otherId"))
			return err
		},
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			a, _ := apiPerson(pStr(o, "actorId"))
			b, _ := apiPerson(pStr(o, "otherId"))
			if a.Deceased || b.Deceased {
				return objResult{Failed: true, Reason: "one of them died"}
			}
			if sigRead(q, o).Together {
				return objResult{Done: true}
			}
			return objResult{Progress: "bring " + a.Name + " and " + b.Name + " together"}
		}})
	regObj(&objHandler{Name: "MakeDecision", Phase: 3, Desc: "Choose one of the options and tell someone (default: the giver), by text or in person.",
		Params: []objParam{{"options", "list", "2 to 4 choices, in words", true}, {"actorId", "string", "who you tell (default: the giver)", false}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if n := len(decisionOptions(o)); n < 2 || n > 4 {
				return errors.New("options: 2 to 4 choices")
			}
			return defaultGiver(q, o)
		},
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) { sigReset(q, o) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			sg := sigRead(q, o)
			if opts := decisionOptions(o); sg.Chosen > 0 && sg.Chosen <= len(opts) {
				o.Params["chosen"] = opts[sg.Chosen-1]
				return objResult{Done: true}
			}
			n, _ := apiPerson(stepActor(q, o))
			return objResult{Progress: "decide and tell " + n.Name + ": " + strings.Join(decisionOptions(o), " or ")}
		}})
	regObj(&objHandler{Name: "AttendEvent", Phase: 3, Desc: "Be at a place at a set game time, and stay for a while.",
		Params: []objParam{{"locationKey", "string", "a key of the quest's locations", true}, {"hour", "number", "game hour it starts (0-23)", true}, {"minute", "number", "game minute (default 0)", false}, {"minutes", "number", "how long to stay (default 20)", false}, {"radius", "number", "metres (default 40)", false}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if _, err := questLoc(q, o); err != nil {
				return err
			}
			if h := pNum(o, "hour", -1); h < 0 || h > 23 {
				return errors.New("hour: 0 to 23")
			}
			return nil
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			start := attendStart(o)
			stay := int64(pNum(o, "minutes", 20))
			if stay < 1 {
				stay = 1
			}
			d := math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y)
			in := d <= placeR(o, 40)
			switch {
			case gm < start:
				o.InSince = 0
				return objResult{Progress: fmt.Sprintf("be at %s by %s", l.Label, gameMinuteClock(start))}
			case gm > start+stay+60 && o.InSince == 0:
				return objResult{Failed: true, Reason: "you missed it"}
			}
			if !in {
				o.InSince = 0
				return objResult{Progress: fmt.Sprintf("get to %s (%s away): it's started", l.Label, distWords(d))}
			}
			if o.InSince == 0 {
				o.InSince = gm
			}
			if left := stay - (gm - o.InSince); left > 0 {
				return objResult{Progress: fmt.Sprintf("at %s: %d game minutes to go", l.Label, left)}
			}
			return objResult{Done: true}
		}})
	regObj(&objHandler{Name: "EndVisit", Phase: 3, Desc: "Someone's visit (they came to you) comes to an end: they've left.",
		Params:   []objParam{{"actorId", "string", "their ViceNet ID", true}},
		Validate: func(q *Quest, o *QuestObjective) error { _, err := questActor(pStr(o, "actorId")); return err },
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
			sigReset(q, o)
			if n, ok := apiPerson(pStr(o, "actorId")); ok {
				if v := visitOf(n.Key); v != nil && v.State != "failed" {
					qSigMu.Lock()
					sigOfLocked(sigKey(q, o)).HadVisit = true
					qSigMu.Unlock()
					// (2.2.36) a quest's visit ends with this step: they finish talking and head off (the short
					// visit's goodbye), instead of standing there for good
					if v.QuestID == q.ID && !v.Left {
						briefMu.Lock()
						already := false
						if t, ok := briefVisits[n.Key]; ok && time.Since(t) < 90*time.Minute {
							already = true
						}
						briefVisits[n.Key] = time.Now()
						briefMu.Unlock()
						if !already {
							go briefStay(v)
						}
					}
				}
			}
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, ok := apiPerson(pStr(o, "actorId"))
			if !ok {
				return objResult{Progress: "they aren't around"}
			}
			v := visitOf(n.Key)
			on := v != nil && v.State != "failed" && !v.Left // (2.2.36) headed off = over
			k := sigKey(q, o)
			if on {
				qSigMu.Lock()
				sigOfLocked(k).HadVisit = true
				qSigMu.Unlock()
				return objResult{Progress: n.Name + " is still here"}
			}
			if sigRead(q, o).HadVisit {
				return objResult{Done: true}
			}
			return objResult{Progress: "wait for " + n.Name + "'s visit"}
		}})
}

// attendStart: the game minute the event starts: the next time it's that hour after the step began (or today,
// if it began less than an hour after it started).
func attendStart(o *QuestObjective) int64 {
	h, m := int64(pNum(o, "hour", 0)), int64(pNum(o, "minute", 0))
	base := o.StartedGame
	day := base - base%1440
	st := day + h*60 + m
	if st < base-60 {
		st += 1440
	}
	return st
}

// objWords23: the words for the phase 2/3 steps ("" for others).
func objWords23(q Quest, o *QuestObjective) string {
	who := func(k string) string {
		id := pStr(o, k)
		if id == "" && k == "actorId" {
			id = q.GiverID
		}
		if n, ok := apiPerson(id); ok {
			return n.Name
		}
		return "them"
	}
	loc := func() string {
		if l := q.Locations[pStr(o, "locationKey")]; l != nil {
			return l.Label
		}
		return "the spot"
	}
	switch o.Type {
	case "SpeakToNPC":
		return "Talk to " + who("actorId")
	case "ReturnToNPC":
		return "Go back to " + who("actorId")
	case "ReportBack":
		switch pStr(o, "how") {
		case "text":
			return "Text " + who("actorId") + " how it went"
		case "person":
			return "Tell " + who("actorId") + " in person how it went"
		}
		return "Tell " + who("actorId") + " how it went"
	case "RecruitNPC":
		return "Get " + who("actorId") + " to come with you"
	case "TransportNPC":
		return "Drive " + who("actorId") + " to " + loc()
	case "EscortNPC":
		return "Take " + who("actorId") + " safely to " + loc()
	case "PersuadeNPC":
		return "Convince " + who("actorId") + ": " + pStr(o, "goal")
	case "ObtainInformation":
		return "Find out from " + who("actorId") + ": " + pStr(o, "info")
	case "IntroduceNPCs":
		return "Introduce " + who("actorId") + " to " + who("otherId")
	case "MakeDecision":
		return "Decide (" + strings.Join(decisionOptions(o), " or ") + ") and tell " + who("actorId")
	case "AttendEvent":
		return fmt.Sprintf("Be at %s at %02d:%02d for %d minutes", loc(), int(pNum(o, "hour", 0)), int(pNum(o, "minute", 0)), int(pNum(o, "minutes", 20)))
	case "EndVisit":
		return "See " + who("actorId") + "'s visit through"
	}
	return ""
}

// stepPerson: the person a step's map icon is on ("" = its place, or nothing in the world: a text).
func stepPerson(q Quest, o *QuestObjective) string {
	switch o.Type {
	case "MeetNPC", "SpeakToNPC", "ReturnToNPC", "RecruitNPC", "PersuadeNPC", "ObtainInformation", "EndVisit":
		return stepActor(&q, o)
	case "ReportBack", "MakeDecision":
		if pStr(o, "how") == "text" {
			return ""
		}
		return stepActor(&q, o)
	case "TransportNPC":
		if !sigRead(&q, o).Rode {
			return pStr(o, "actorId") // pick them up first
		}
	case "DefeatNPC", "CompleteBrawl", "ProtectNPC", "AcquireItem", "DeliverItem", "CollectMoney", "TransferMoney":
		return pStr(o, "actorId")
	case "EscortNPC":
		if !sigRead(&q, o).Following {
			return pStr(o, "actorId")
		}
	case "IntroduceNPCs":
		return pStr(o, "otherId")
	}
	return ""
}

// stepSpot: where a step's map icon and waypoint go. (2.2.9) A step about a person: exactly where that person
// is, whenever they're in the world (wherever they are, not where they're meant to be); only while they aren't
// yet, the place they'll be brought to.
func stepSpot(q Quest, o *QuestObjective, s *Snapshot) (float64, float64, float64, bool) {
	if s != nil {
		if x, y, z, ok := stepSpot45(q, o, s); ok { // (2.2.10) the car, the nearest enemy
			return x, y, z, true
		}
	}
	if who := stepPerson(q, o); who != "" {
		if _, p, ok := livePed(s, who); ok {
			return p.X, p.Y, p.Z, true
		}
		if pStr(o, "locationKey") == "" {
			return 0, 0, 0, false
		}
	}
	if l := q.Locations[pStr(o, "locationKey")]; l != nil && l.Resolved {
		return l.X, l.Y, l.Z, true
	}
	return 0, 0, 0, false
}

// questGiverNotes (2.2.10): everything a person who gave the player a job knows about it: offered and waiting
// for an answer, accepted, or under way (every step, which one the player is on, where they're to meet). Lily
// gave a job to meet her at the pawn shop and greeted the player there as if she wasn't expecting them.
func questGiverNotes(n NPC) []string {
	var out []string
	for _, q := range allQuests() {
		if q.GiverID != n.VNID {
			continue
		}
		var steps []string
		for i, o := range q.Objectives {
			mark := ""
			if q.Status == QInProgress && i == q.Current {
				mark = " <- they're on this one now"
			} else if o.Status == ObjCompleted {
				mark = " (done)"
			}
			steps = append(steps, fmt.Sprintf("%d. %s%s", i+1, objWords(q, o), mark))
		}
		base := fmt.Sprintf("You asked %s for this: %q. Why: %s. The steps: %s.", playerName(), q.Title, stripVNIDs(q.Summary), strings.Join(steps, "; "))
		switch q.Status {
		case QPending:
			out = append(out, base+" You texted it and are waiting for their answer.")
		case QAccepted, QInProgress:
			out = append(out, base+fmt.Sprintf(" %s said yes. If they're here with you now, you were expecting them: greet them like it (\"there you are\"), and tell them what's next, nothing beyond the steps. %s", playerName(), mealRule)+
				" When they ask where or what's next (in person or by text), you answer straight away and plainly, with the exact place names in the steps above: no stalling, no other talk first, and never a street, landmark, directions or a place that isn't in the steps.") // (2.2.11) Esther sent the player to a made-up "Victor's on 8th, past the laundromat"
		case QCompleted:
			if time.Since(q.EndedAt) < 6*time.Hour {
				out = append(out, base+" "+playerName()+" did it. You're grateful.")
			}
		case QFailed, QAbandoned:
			if time.Since(q.EndedAt) < 3*time.Hour {
				out = append(out, base+" It didn't happen ("+string(q.Status)+"). You're let down.")
			}
		}
	}
	return out
}

func moneyWords(v float64) string {
	if v <= 0 {
		return "the money"
	}
	return fmt.Sprintf("$%.0f", v)
}
