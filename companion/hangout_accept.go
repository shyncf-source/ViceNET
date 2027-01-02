package main

import (
	"fmt"
	"strings"
	"time"
)

// A yes that isn't a stock phrase. They had texted an outing and the player answered "day's wide open, omw":
// hangoutYesRe has none of those words, so the plan stayed "waiting on your yes". A plan waiting on the player's
// answer, when the stock phrases settled nothing, gets one short question to the model (did that text agree to
// it?), asked while the reply is being written. Only a plain YES starts the outing; NO, UNCLEAR, an error or no
// answer in time leave everything as it was.

const (
	acceptUnclear = iota
	acceptYes
	acceptNo
)

// acceptWait: how long the reply waits for the verdict once it is written (the question runs alongside it).
var acceptWait = 8 * time.Second

// hangoutAcceptAsk: the one model call (a var so tests never make it).
var hangoutAcceptAsk = func(n NPC, p hangoutPlan, last string) (string, error) {
	var extra []string
	if p.Activity != "" {
		extra = append(extra, "what: "+truncate(p.Activity, 80))
	}
	if p.When != "" {
		extra = append(extra, "when: "+truncate(p.When, 40))
	}
	if p.MeetingPlace != "" {
		extra = append(extra, "where: "+truncate(p.MeetingPlace, 80))
	}
	details := ""
	if len(extra) > 0 {
		details = " (" + strings.Join(extra, "; ") + ")"
	}
	prompt := fmt.Sprintf(`%[1]s texted %[2]s a plan for an outing together: %[3]q%[4]s
The latest texts between them (oldest first):
%[5]s

%[2]s's latest text: %[6]q

Did %[2]s's latest text agree to that plan? Going along with it in their own words counts (they're in, they're free for it, they're on their way to it, they'll see them there), with or without the word yes. A question about it, a counter-offer, a different plan, a maybe, or a text about something else does not.
Answer with one word: YES, NO or UNCLEAR.`, n.Name, playerName(), truncate(p.Text, 300), details, phoneThreadText(n.Key, 6), truncate(last, 300))
	return chat("action_evaluation", []Msg{{Role: "user", Content: prompt}}, n.Name+" (text plan check)")
}

// hangoutAcceptVerdict: only the first word counts; anything but a plain YES or NO is unclear.
func hangoutAcceptVerdict(out string) int {
	w := strings.ToUpper(strings.Trim(strings.TrimSpace(stripThinking(out)), " .!*\"'`:"))
	if i := strings.IndexAny(w, " \n\t\r.,:;!*"); i > 0 {
		w = w[:i]
	}
	switch w {
	case "YES":
		return acceptYes
	case "NO":
		return acceptNo
	}
	return acceptUnclear
}

// hangoutAwaitsAnswer: the plan this person proposed that the player's latest text may be answering, when the
// words hangoutHeardKey looks for settled nothing. nil: nothing to ask.
func hangoutAwaitsAnswer(key string, th []PhoneMsg) *hangoutPlan {
	if len(th) == 0 {
		return nil
	}
	m := th[len(th)-1]
	if m.From != "player" || strings.TrimSpace(m.Text) == "" {
		return nil
	}
	p := latestPlan(key)
	if p == nil {
		return nil
	}
	hgMu.Lock()
	created, guests := p.Created, p.GuestCount
	hgMu.Unlock()
	if !m.Time.After(created) { // sent before the plan existed
		return nil
	}
	if hangoutSaysNo(m.Text) || hangoutYesRe.MatchString(m.Text) || hangoutPreYesRe.MatchString(m.Text) {
		return nil // hangoutHeardKey's own cases
	}
	if classifySocialRequest(m.Text) > 1 && guests < 2 {
		return nil // as there: a request for introductions cannot accept an unrelated proposal
	}
	return p
}

// startAcceptCheck: asks in the background; the returned func waits (bounded) and gives the plan asked about and
// whether the player's text agreed to it. No plan waiting: no call, (nil, false) at once.
func startAcceptCheck(n NPC, th []PhoneMsg) func() (*hangoutPlan, bool) {
	p := hangoutAwaitsAnswer(n.Key, th)
	if p == nil {
		return func() (*hangoutPlan, bool) { return nil, false }
	}
	hgMu.Lock()
	pc := *p
	hgMu.Unlock()
	last := th[len(th)-1].Text
	ch := make(chan int, 1)
	go func() {
		out, err := hangoutAcceptAsk(n, pc, last)
		if err != nil {
			docWrite("hangout", n.Name+": plan check failed ("+truncate(err.Error(), 80)+"): left as it was")
			ch <- acceptUnclear
			return
		}
		ch <- hangoutAcceptVerdict(out)
	}()
	return func() (*hangoutPlan, bool) {
		select {
		case v := <-ch:
			docWrite("hangout", fmt.Sprintf("%s: plan check on %q: %s", n.Name, truncate(last, 60), [...]string{"unclear", "yes", "no"}[v]))
			return p, v == acceptYes
		case <-time.After(acceptWait):
			docWrite("hangout", n.Name+": plan check gave no answer in time: left as it was")
			return p, false
		}
	}
}

// phoneAcceptedPlan: the reply's action once the plan check is in: a yes read from the player's text starts the outing.
func phoneAcceptedPlan(n NPC, action string, params map[string]string, accepted func() (*hangoutPlan, bool)) (string, map[string]string) {
	a := strings.ToLower(action)
	if p, yes := accepted(); p != nil && yes && a != "createhangoutquest" && a != "planhangout" && a != "cancelhangout" {
		if a == "" || a == "visitplayer" || a == "meetplayer" || a == "pickupplayer" { // the outing says where they meet: the trip of their own goes
			publish("action", n.Name, "your text read as a yes to the outing they proposed", nil)
			return "CreateHangoutQuest", map[string]string{}
		}
		publish("action", n.Name, "your text read as a yes to the outing they proposed; "+action+" stands too", nil)
		hangoutStart(p.ID)
	}
	return action, params
}

// hangoutStart: the agreed plan becomes the outing (a var so tests never write one).
var hangoutStart = func(planID string) { go buildHangoutQuest(planID, true) }
