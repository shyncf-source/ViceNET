package main

// (2.2.36) Topic-aware conversation steps.
//
// SpeakToNPC used to be done after N replies: "hey" → "hey, how are you" finished "Confront Ray about his debt".
// A step with a topic (params.topic, or one the generator fills in from the step's own words) is done only when
// the real conversation between you and that person (lines actually said in person: questHeard) did the thing:
// the topic was brought up (by you, when requirePlayerInitiation) and they acknowledged it (requireAcknowledgement,
// default on).
//
// This extends judgeStep's approach (one short question to the model about the actual line), and only asks when
// the line could matter: a line with none of the topic's words, said before anyone brought the topic up, is
// NoRelevantProgress without a call. The answer is one of the semantic outcomes below. A judgement that comes
// back after the step changed (another step, the step restarted: Epoch) is thrown away.

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

var topicOutcomes = []string{"TopicIntroduced", "TopicAcknowledged", "QuestionAsked", "InformationProvided", "OfferMade",
	"AgreementReached", "OfferRejected", "PaymentRequested", "PaymentAgreed", "PaymentRefused", "MessageDelivered", "NoRelevantProgress"}

// stepTopic: what a conversation step has to be about ("" = any real conversation).
func stepTopic(o *QuestObjective) string {
	switch o.Type {
	case "SpeakToNPC":
		return strings.TrimSpace(pStr(o, "topic"))
	case "CollectMoney":
		if pStr(o, "agreement") == "none" {
			return ""
		}
		amt := pNum(o, "amount", 0)
		return firstNonEmpty(strings.TrimSpace(pStr(o, "topic")), fmt.Sprintf("the $%.0f owed", amt))
	}
	return ""
}

func pBoolDef(o *QuestObjective, k string, def bool) bool {
	if o.Params == nil {
		return def
	}
	switch v := o.Params[k].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true") || v == "1" || strings.EqualFold(v, "yes")
	}
	return def
}

// topicStepDone: a topic step's conditions, and what's still missing (for the progress line).
func topicStepDone(o *QuestObjective, sg qSig) (bool, string) {
	raised := sg.Outcomes["TopicIntroduced"] || sg.Outcomes["PaymentRequested"] || sg.Outcomes["QuestionAsked"] || sg.Outcomes["MessageDelivered"] || sg.Outcomes["OfferMade"]
	if !raised {
		return false, "not brought up yet"
	}
	if pBoolDef(o, "requirePlayerInitiation", false) && sg.RaisedBy != "player" {
		return false, "you have to bring it up"
	}
	if pBoolDef(o, "requireAcknowledgement", true) {
		ack := sg.Outcomes["TopicAcknowledged"] || sg.Outcomes["AgreementReached"] || sg.Outcomes["PaymentAgreed"] ||
			sg.Outcomes["PaymentRefused"] || sg.Outcomes["OfferRejected"] || sg.Outcomes["InformationProvided"]
		if !ack {
			return false, "they haven't answered to it yet"
		}
	}
	switch pStr(o, "requiredIntent") {
	case "request_payment", "confront_about_debt":
		if !sg.Outcomes["PaymentRequested"] && !sg.Outcomes["TopicIntroduced"] {
			return false, "the money hasn't been brought up"
		}
	}
	return true, ""
}

var topicWordAny = regexp.MustCompile(`(?i)\b(money|owe|owed|debt|pay|paid|cash|bucks|grand|dollars?)\b|\$\d`)

// stepStillLive: that step is still the running one of its quest, with the same epoch.
func stepStillLive(qid, oid string, epoch int) bool {
	for _, st := range liveSteps() {
		if st.q.ID == qid && st.o.ID == oid {
			qSigMu.Lock()
			e := sigOfLocked(qid + "/" + oid).Epoch
			qSigMu.Unlock()
			return e == epoch
		}
	}
	return false
}

// judgeTopic: what a real line between you and the step's person did for its topic.
func judgeTopic(q Quest, o QuestObjective, line, who string) {
	topic := stepTopic(&o)
	if topic == "" {
		return
	}
	k := q.ID + "/" + o.ID
	qSigMu.Lock()
	sg := sigOfLocked(k)
	epoch := sg.Epoch
	raised := sg.RaisedBy != ""
	if sg.topicJudging {
		qSigMu.Unlock()
		time.Sleep(2500 * time.Millisecond) // one at a time: this line is looked at after the one being judged
		qSigMu.Lock()
		sg = sigOfLocked(k)
		if sg.topicJudging || sg.Epoch != epoch {
			qSigMu.Unlock()
			return
		}
		raised = sg.RaisedBy != ""
	}
	// no topic words, and nobody has brought it up: nothing to ask about (a greeting)
	moneyTopic := topicWordAny.MatchString(topic)
	relevant := topicCarried(topic, line) || (moneyTopic && topicWordAny.MatchString(line))
	if !relevant && !raised {
		qSigMu.Unlock()
		return
	}
	sg.topicJudging = true
	qSigMu.Unlock()
	defer func() {
		qSigMu.Lock()
		sigOfLocked(k).topicJudging = false
		qSigMu.Unlock()
	}()
	n, _ := apiPerson(stepActor(&q, &o))
	speaker, listener := playerName(), n.Name
	if who == "npc" {
		speaker, listener = n.Name, playerName()
	}
	question := fmt.Sprintf("A conversation in person between %s and %s. It's supposed to be about: %s.\n%s just said to %s: %q\n"+
		"What did THAT line do about that subject? Answer with every label that clearly applies, comma-separated, from: %s.\n"+
		"TopicIntroduced = it brings the subject up plainly. TopicAcknowledged = it answers to the subject (admits, denies, argues, promises, refuses: anything but ignoring it). "+
		"PaymentRequested = it asks for the money. PaymentAgreed = the one who owes agrees to pay now. PaymentRefused = they refuse or ask for more time. "+
		"A greeting or small talk is NoRelevantProgress.", playerName(), n.Name, topic, speaker, listener, line, strings.Join(topicOutcomes, ", "))
	out, err := chat("default", []Msg{{Role: "user", Content: question}}, "Quests")
	if err != nil {
		return
	}
	if !stepStillLive(q.ID, o.ID, epoch) {
		docWrite("quests", fmt.Sprintf("%s: a judgement of %q came back after the step moved on: dropped", q.Title, truncate(line, 60)))
		return
	}
	got := parseOutcomes(out)
	qSigMu.Lock()
	sg = sigOfLocked(k)
	if sg.Epoch != epoch {
		qSigMu.Unlock()
		return
	}
	if sg.Outcomes == nil {
		sg.Outcomes = map[string]bool{}
	}
	any := false
	for _, g := range got {
		if g == "NoRelevantProgress" {
			continue
		}
		// a line can only acknowledge what it answers: the person's line; bringing it up: either side
		if (g == "TopicAcknowledged" || g == "PaymentAgreed" || g == "PaymentRefused" || g == "InformationProvided" || g == "AgreementReached" || g == "OfferRejected") && who != "npc" {
			continue
		}
		sg.Outcomes[g] = true
		any = true
		if (g == "TopicIntroduced" || g == "PaymentRequested" || g == "QuestionAsked") && sg.RaisedBy == "" {
			sg.RaisedBy = who
		}
	}
	if any {
		sg.Evidence = append(sg.Evidence, fmt.Sprintf("%s: %q → %s", speaker, truncate(line, 80), strings.Join(got, ", ")))
	}
	qSigMu.Unlock()
	docWrite("quests", fmt.Sprintf("%s (%s, about %s): %s said %q -> %s", q.Title, o.Type, topic, speaker, truncate(line, 80), strings.Join(got, ", ")))
}

func parseOutcomes(out string) []string {
	var got []string
	low := strings.ToLower(out)
	for _, t := range topicOutcomes {
		if strings.Contains(low, strings.ToLower(t)) {
			got = append(got, t)
		}
	}
	if len(got) == 0 {
		got = []string{"NoRelevantProgress"}
	}
	return got
}

// topicFromObjective (2.2.36): a generated SpeakToNPC whose own words name a subject ("Confront Ray about the money
// he owes", "Ask Dana about the shipment") gets that as its topic, so it can't be finished by a greeting.
var topicAboutRe = regexp.MustCompile(`(?i)\b(?:about|regarding|over|concerning)\s+(.{3,80})$`)
var topicVerbRe = regexp.MustCompile(`(?i)\b(confront|ask|tell|warn|persuade|convince|pressure|demand|collect|negotiate|offer|deliver|apologi[sz]e|threaten|question|interrogate)\b`)

func topicFromObjective(o *QuestObjective) string {
	if o.Type != "SpeakToNPC" || pStr(o, "topic") != "" {
		return ""
	}
	d := strings.TrimSpace(strings.TrimRight(o.Description, ". "))
	if m := topicAboutRe.FindStringSubmatch(d); m != nil {
		return strings.TrimSpace(m[1])
	}
	if topicVerbRe.MatchString(d) {
		return d
	}
	return ""
}
