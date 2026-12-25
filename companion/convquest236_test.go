package main

import (
	"strings"
	"testing"
	"time"
)

// ---- conversation intents

func TestTopicCarried(t *testing.T) {
	cases := []struct {
		topic, line string
		want        bool
	}{
		{"a business proposal: running your car wash together", "Hey, how are you?", false},
		{"a business proposal: running your car wash together", "Hey. I actually wanted to talk business: your car wash, you and me running it together.", true},
		{"this week's wages", "What's up, boss?", false},
		{"this week's wages", "Hey boss, I wanted to ask about my wages for this week.", true},
		{"Ray's $500 debt", "Hi Ray.", false},
		{"Ray's $500 debt", "You still owe me five hundred, Ray. Where's the money?", true},
		{"", "anything", true},
	}
	for _, c := range cases {
		if got := topicCarried(c.topic, c.line); got != c.want {
			t.Errorf("topic %q, line %q: got %v want %v", c.topic, c.line, got, c.want)
		}
	}
}

func resetIntents() {
	intentMu.Lock()
	intents = map[string]*convIntent{}
	intentMu.Unlock()
}

func deliveredUtterance() *utterance {
	u := &utterance{started: make(chan struct{}), done: make(chan struct{})}
	close(u.started)
	return u
}

func droppedUtt() *utterance {
	u := &utterance{}
	return droppedUtterance(u)
}

func TestGreetingDoesNotClearIntent(t *testing.T) {
	resetIntents()
	registerIntent(convIntent{Live: "ped-greet", Target: "player", Reason: "a business opportunity at the car wash", Required: true, Source: "visit"})
	intentWatch("ped-greet", "player", "Hey, how are you doing?", deliveredUtterance())
	if !introOwed("ped-greet") {
		t.Fatal("a greeting must not count as saying why they came")
	}
	intentWatch("ped-greet", "player", "I wanted to talk about a business opportunity at your car wash.", deliveredUtterance())
	if introOwed("ped-greet") {
		t.Fatal("the line that carries the reason delivers it")
	}
}

func TestDroppedOpeningStaysOwed(t *testing.T) {
	resetIntents()
	registerIntent(convIntent{Live: "ped-drop", Target: "player", Reason: "unpaid wages", Required: true, Source: "approach"})
	intentWatch("ped-drop", "player", "Boss, about my unpaid wages.", droppedUtt())
	if !introOwed("ped-drop") {
		t.Fatal("an opening dropped before it played (cut off, expired) stays owed")
	}
}

func TestPlayerSpeaksFirstGetsPurposeNote(t *testing.T) {
	resetIntents()
	registerIntent(convIntent{Live: "ped-first", Target: "player", Reason: "grab something to eat", Required: true, Source: "approach"})
	note := strings.Join(introNote("ped-first"), " ")
	if !strings.Contains(note, "grab something to eat") || !strings.Contains(note, "Not just a greeting") {
		t.Fatalf("their answer is told to carry why they came: %q", note)
	}
}

func TestSeparateIntentsPerVisitor(t *testing.T) {
	resetIntents()
	registerIntent(convIntent{Live: "ped-a", Target: "player", Reason: "the money you owe", Source: "business"})
	registerIntent(convIntent{Live: "ped-b", Target: "player", Reason: "a ride to the airport", Source: "visit"})
	intentWatch("ped-a", "player", "About the money you owe us.", deliveredUtterance())
	if introOwed("ped-a") || !introOwed("ped-b") {
		t.Fatal("each visitor keeps their own intent")
	}
}

func TestPreparedLineNotForAnotherEncounter(t *testing.T) {
	resetIntents()
	id := "ped-prep"
	registerIntent(convIntent{Live: id, Target: "player", Reason: "old business", Source: "visit"})
	old, _ := openIntent(id)
	prepMu.Lock()
	prepLines[id] = preppedLine{line: "About the old business...", at: time.Now(), intent: old.ID, target: "player"}
	prepMu.Unlock()
	registerIntent(convIntent{Live: id, Target: "player", Reason: "something new", Source: "visit"}) // a new encounter
	if speakPrepped(id, "player") {
		t.Fatal("a line made for an earlier encounter is never said in a new one")
	}
}

func TestRetryTriggerNotAGreeting(t *testing.T) {
	tr := intentRetryTrig(convIntent{Reason: "the shipment", Intro: true})
	if !strings.Contains(tr, "the shipment") || !strings.Contains(tr, "first name") {
		t.Fatalf("retry trigger: %q", tr)
	}
}

// ---- quests

func TestTopicStepGreetingDoesNotComplete(t *testing.T) {
	o := &QuestObjective{Type: "SpeakToNPC", Params: map[string]any{"topic": "Ray's $500 debt"}}
	if ok, _ := topicStepDone(o, qSig{Replies: 3}); ok {
		t.Fatal("replies alone never finish a topic step (greeting Ray)")
	}
	sg := qSig{Replies: 1, Outcomes: map[string]bool{"TopicIntroduced": true}, RaisedBy: "player"}
	if ok, _ := topicStepDone(o, sg); ok {
		t.Fatal("brought up but not acknowledged: not yet")
	}
	sg.Outcomes["TopicAcknowledged"] = true
	if ok, why := topicStepDone(o, sg); !ok {
		t.Fatalf("debt acknowledged: done (%s)", why)
	}
}

func TestTopicFromObjectiveWords(t *testing.T) {
	o := &QuestObjective{Type: "SpeakToNPC", Description: "Confront Ray about the money he owes"}
	if got := topicFromObjective(o); got != "the money he owes" {
		t.Fatalf("topic: %q", got)
	}
	plain := &QuestObjective{Type: "SpeakToNPC", Description: "Talk to Dana"}
	if topicFromObjective(plain) != "" {
		t.Fatal("a plain talk step keeps the generic behaviour")
	}
}

func TestCollectMoneyNeedsAgreement(t *testing.T) {
	o := &QuestObjective{Type: "CollectMoney", Params: map[string]any{"amount": 500.0}}
	if ok, _ := transactionReady(&Quest{}, o, qSig{Replies: 2}); ok {
		t.Fatal("a greeting never pays out")
	}
	if ok, _ := transactionReady(&Quest{}, o, qSig{Replies: 2, Outcomes: map[string]bool{"PaymentRequested": true, "PaymentRefused": true}}); ok {
		t.Fatal("a refusal never pays out")
	}
	if ok, _ := transactionReady(&Quest{}, o, qSig{Replies: 2, Outcomes: map[string]bool{"PaymentRequested": true, "PaymentAgreed": true}}); !ok {
		t.Fatal("agreed: paid")
	}
}

func TestQuestTransactionOnceAndNamed(t *testing.T) {
	oldGive := giveToPlayer
	defer func() { giveToPlayer = oldGive }()
	paid := 0
	giveToPlayer = func(a int) int { paid += a; return payDone }
	questMu.Lock()
	questByID["qtx_test"] = &Quest{ID: "qtx_test", Title: "Ray's debt"}
	questMu.Unlock()
	defer func() { questMu.Lock(); delete(questByID, "qtx_test"); questMu.Unlock() }()
	q, _ := questCopy("qtx_test")
	o := QuestObjective{ID: "collect", Type: "CollectMoney", Params: map[string]any{"amount": 500.0}}
	n := NPC{Name: "Ray", VNID: "vn_ray"}
	if ok, msg := moneyTxn(q, o, n, true, "debt_repayment"); !ok || !strings.Contains(msg, "Ray paid you $500") {
		t.Fatalf("first payment: %v %q", ok, msg)
	}
	if ok, _ := moneyTxn(q, o, n, true, "debt_repayment"); !ok || paid != 500 {
		t.Fatalf("a second run never pays again (paid $%d)", paid)
	}
	tx, ok := questTxn("qtx_test", "collect")
	if !ok || tx.SenderName != "Ray" || tx.RecipientID != "player" || tx.Amount != 500 {
		t.Fatalf("the record names the payer and the payee: %+v", tx)
	}
	// a reload leaves a half-done one uncertain, not paid again
	tx.Status = "pending"
	putTxn(tx)
	questMu.Lock()
	reconcileTxnsLocked()
	questMu.Unlock()
	if ok, _ := moneyTxn(q, o, n, true, "debt_repayment"); ok || paid != 500 {
		t.Fatal("an uncertain payment is never made again on its own")
	}
}

func TestStaleJudgementDropped(t *testing.T) {
	if stepStillLive("no_such_quest", "objective_1", 1) {
		t.Fatal("a judgement for a step that isn't running is dropped")
	}
}

func TestDecisionBranches(t *testing.T) {
	q := &Quest{Objectives: []*QuestObjective{
		{ID: "decide", Type: "MakeDecision", Params: map[string]any{"options": []any{"accept", "refuse"}, "chosen": "refuse"},
			OnDecision: map[string]string{"accept": "yes", "refuse": "no"}},
		{ID: "yes", OnSuccess: "bye"}, {ID: "no", OnSuccess: "bye"}, {ID: "bye", EndsQuest: true}}}
	if i := nextObjectiveIndex(q, q.Objectives[0], true); i != 2 {
		t.Fatalf("refuse goes to its branch: %d", i)
	}
	q.Current = 2
	if i := nextObjectiveIndex(q, q.Objectives[2], true); i != 3 {
		t.Fatalf("a branch's onSuccess: %d", i)
	}
	q.Current = 3
	if i := nextObjectiveIndex(q, q.Objectives[3], true); i != -1 {
		t.Fatalf("endsQuest ends it: %d", i)
	}
	seq := &Quest{Objectives: []*QuestObjective{{ID: "a"}, {ID: "b"}}}
	if nextObjectiveIndex(seq, seq.Objectives[0], true) != 1 {
		t.Fatal("no branches: in order, as before")
	}
}

func TestEncounterBranches(t *testing.T) {
	q := &Quest{Objectives: []*QuestObjective{{ID: "v", Type: "VisitPlayer"}, {ID: "d", Type: "MakeDecision", Params: map[string]any{"options": []any{"help", "can't now"}}},
		{ID: "ride", Type: "TransportNPC"}, {ID: "end", Type: "EndVisit"}}}
	encounterBranches(q)
	if q.Objectives[1].OnDecision["help"] != "ride" || q.Objectives[1].OnDecision["can't now"] != "end" || !q.Objectives[3].EndsQuest {
		t.Fatalf("branches: %+v", q.Objectives[1].OnDecision)
	}
}

func TestBizDecisionNeedsPlayersWords(t *testing.T) {
	ev := &bizEvent{Leader: "ped-biz"}
	if ok, _ := bizDecisionOK(ev, true, false); ok {
		t.Fatal("an NPC can't declare that the player agreed")
	}
	notePlayerLineTo("ped-biz", "Fine, deal. I'll pay.")
	if ok, _ := bizDecisionOK(ev, true, false); !ok {
		t.Fatal("the player's own yes counts")
	}
	if ok, _ := bizDecisionOK(ev, false, false); ok {
		t.Fatal("a yes isn't a refusal")
	}
}

func TestVisitPlayerRegistered(t *testing.T) {
	h := objHandlers["VisitPlayer"]
	if h == nil || h.Validate == nil || h.Start == nil || h.Tick == nil {
		t.Fatal("VisitPlayer has Validate, Start and Tick")
	}
	if _, ok := personSteps["VisitPlayer"]; ok {
		t.Fatal("the presence controller must not place a visitor who's on the way")
	}
	o := &QuestObjective{Type: "VisitPlayer", Params: map[string]any{}}
	if h.Validate(&Quest{}, o) == nil {
		t.Fatal("a visit with no purpose is refused")
	}
}

func TestDebtTemplateDiscussesFirst(t *testing.T) {
	tpl, ok := templateByID("debt_collector")
	if !ok || strings.Join(tpl.Blocks, ",") != "MeetNPC,SpeakToNPC,CollectMoney,ReportBack" {
		t.Fatalf("debt_collector: %+v", tpl.Blocks)
	}
	for _, id := range []string{"business_protection_visit", "personal_assistance_visit"} {
		tp, ok := templateByID(id)
		if !ok || !tp.Encounter || tp.Blocks[0] != "VisitPlayer" {
			t.Fatalf("%s: %+v", id, tp)
		}
	}
}

func TestQuestVisitorNeverCompanion(t *testing.T) {
	// the arrival branches that make a visitor your companion require QuestID == ""
	src := srcOf(t, "visit.go")
	if strings.Count(src, `v.QuestID == "" && visitInvited(v)`) < 2 {
		t.Fatal("a quest visitor must not turn into a companion on arrival")
	}
}
