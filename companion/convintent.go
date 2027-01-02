package main

// (2.2.36) Pending conversation intents: why someone came over to talk, kept until it's actually been said.
//
// This extends the introduction mechanism of 2.2.15 (setIntroOwed / introOwed / introNote / clearIntroOwed): it
// used to be one trigger string per ped handle, cleared the moment that person said anything at all to the
// player. "Hey, how are you?" counted as the business proposal being made, and a visitor whose opening was cut
// off, expired in the queue or was dropped by a guardrail had their reason forgotten.
//
// Now each one is an intent: who (the person's record, so a respawn or relink keeps it), to whom, why (the reason
// and the topic that must come across), where it came from (visit, business visit, quest step, approach), and a
// state:
//
//	pending     registered; they're on their way or about to speak
//	queued      an opening line was asked for (prepared or made now)
//	delivered   a line that carries the topic was actually played (or shown with the voice off) to the target
//	awaiting    delivered, and a reply from the target is wanted
//	completed   the target answered (when wanted) / delivered (when not)
//	deferred    the target isn't around; tried again when they are
//	failed      three tries went by without it coming across, or the person is gone
//	cancelled   the encounter itself ended (visit called off, person released, step done)
//
// A speech request can be cut, expire or be dropped: that only ends the request. The intent stays and the
// opening is tried again (at most 3 times, never over you or over a conversation you're in). If you speak first,
// their answer is told to carry the reason (introNote). A line counts as delivered only when the utterance really
// started playing (not dropped) and its words carry the topic (content words of the topic, or of the reason,
// appear in it; money topics accept the amount). An intent with no topic is satisfied by any line to the target.
//
// An approach with no conversation purpose (walking over to look at something) registers nothing and can stay
// silent: only callers that want something said register an intent.

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
)

type convIntent struct {
	ID          string    `json:"intent_id"`
	Speaker     string    `json:"speaker"` // the person's record key (survives respawns and relinks)
	Live        string    `json:"live_entity"`
	Name        string    `json:"name"`
	Target      string    `json:"target"`
	Reason      string    `json:"reason,omitempty"`
	Source      string    `json:"source"` // visit, business, quest, approach, goover, intro
	Topic       string    `json:"topic,omitempty"`
	Opening     string    `json:"-"` // the trigger the opening line is made from
	Fallback    string    `json:"fallback,omitempty"`
	Intro       bool      `json:"needs_intro"` // they've never met the target: they say who they are too
	Required    bool      `json:"required"`
	WantReply   bool      `json:"want_reply"`
	State       string    `json:"state"`
	Attempts    int       `json:"attempts"`
	Created     time.Time `json:"created"`
	LastTry     time.Time `json:"last_try"`
	QuestID     string    `json:"quest_id,omitempty"`
	ObjectiveID string    `json:"objective_id,omitempty"`
	VisitID     string    `json:"visit_id,omitempty"`
	Delivered   string    `json:"delivered_line,omitempty"`
	DeliveredAt time.Time `json:"delivered_at,omitempty"`
	Why         string    `json:"why,omitempty"`      // the last thing that happened to it (debug)
	AnyLine     bool      `json:"any_line,omitempty"` // no stated reason (the texts, an invite): while Topic is empty, any line to them delivers it

	onDelivered func(ci convIntent)
	onEnd       func(ci convIntent)
}

var (
	intentMu  sync.Mutex
	intents   = map[string]*convIntent{} // record key -> their open intent (one at a time per person)
	intentSeq int
	intentLog []string
)

func intentNote(ci *convIntent, why string) {
	ci.Why = why
	intentLog = append(intentLog, time.Now().Format("15:04:05")+" "+ci.Name+": "+why)
	if len(intentLog) > 120 {
		intentLog = intentLog[len(intentLog)-120:]
	}
}

func intentKeyOf(id string) string {
	if id == "" {
		return ""
	}
	if k := relKey(id); k != "" {
		return k
	}
	return id
}

// registerIntent: a new intent for ci.Live (replaces an open one of theirs). Returns its id.
func registerIntent(ci convIntent) string {
	if ci.Live == "" {
		return ""
	}
	if ci.Target == "" || ci.Target == noID {
		ci.Target = "player"
	}
	ci.Speaker = intentKeyOf(ci.Live)
	ci.Name = npcName(ci.Live)
	if ci.Topic == "" && !ci.AnyLine { // a "texted" visit's topic became the word "texted", which no spoken line carries
		ci.Topic = topicFromTrigger(firstNonEmpty(ci.Reason, ci.Opening))
	}
	if ci.Target == "player" {
		ci.Intro = !knowsPlayerName(ci.Live)
	}
	ci.State, ci.Created = "pending", time.Now()
	intentMu.Lock()
	intentSeq++
	ci.ID = fmt.Sprintf("ci%d-%d", time.Now().Unix()%100000, intentSeq)
	if old := intents[ci.Speaker]; old != nil && !intentClosed(old.State) && old.onEnd != nil {
		o := *old
		go o.onEnd(o)
	}
	c := ci
	intents[ci.Speaker] = &c
	intentNote(&c, fmt.Sprintf("intent %s registered (%s): %s", c.ID, c.Source, truncate(firstNonEmpty(c.Topic, c.Reason, "no set topic"), 80)))
	intentMu.Unlock()
	return ci.ID
}

// anyLine: an intent with no stated reason and no topic set since: any line to them delivers it.
func (ci convIntent) anyLine() bool { return ci.AnyLine && ci.Topic == "" }

func intentClosed(state string) bool {
	return state == "completed" || state == "failed" || state == "cancelled"
}

// openIntent: id's open intent (a copy), if any.
func openIntent(id string) (convIntent, bool) {
	intentMu.Lock()
	defer intentMu.Unlock()
	ci := intents[intentKeyOf(id)]
	if ci == nil || intentClosed(ci.State) {
		return convIntent{}, false
	}
	return *ci, true
}

// intentPendingFor: id still owes target the thing they came to say (not yet delivered).
func intentPendingFor(id, target string) bool {
	ci, ok := openIntent(id)
	return ok && (target == "" || ci.Target == target) && ci.DeliveredAt.IsZero()
}

// endIntent: the encounter itself ended (cancelled) or the intent was completed by its owner.
func endIntent(id, state, why string) {
	intentMu.Lock()
	ci := intents[intentKeyOf(id)]
	if ci == nil || intentClosed(ci.State) {
		intentMu.Unlock()
		return
	}
	ci.State = state
	intentNote(ci, state+": "+why)
	c := *ci
	intentMu.Unlock()
	if c.onEnd != nil {
		go c.onEnd(c)
	}
}

// ----------------------------------------------------------------- compatibility with the 2.2.15 names

// setIntroOwed: an intro / opening owed to the player, from a trigger (callers that don't know more).
func setIntroOwed(id, trig string) {
	registerIntent(convIntent{Live: id, Target: "player", Opening: trig, Source: "intro", Required: true})
}

// clearIntroOwed: the encounter is over: the intent is cancelled (no longer used for "they spoke").
func clearIntroOwed(id string) { endIntent(id, "cancelled", "cleared by its encounter") }

// introOwed: they still owe the player their opening.
func introOwed(id string) bool { return intentPendingFor(id, "player") }

// introNote: someone who still owes you why they're here, and you spoke first: their answer acknowledges what you
// said and carries it. An intro (name, who they're with) only when they've never met you.
func introNote(id string) []string {
	ci, ok := openIntent(id)
	if !ok || ci.Target != "player" || !ci.DeliveredAt.IsZero() {
		return nil
	}
	if ci.anyLine() && !ci.Intro { // nothing to bring up: their answer to you is their first line
		return nil
	}
	what := firstNonEmpty(ci.Reason, strings.Trim(ci.Opening, "()"))
	topic := ""
	if ci.Topic != "" {
		topic = " The thing that has to come across: " + ci.Topic + "."
	}
	if ci.Intro {
		return []string{"[FIRST LINE] " + playerName() + " spoke to you first, before you said why you're here. You've never met: answer what they said in a few words, say who you are, and then say why you came, in the same line. Why you came: " + what + "." + topic + " Not just a greeting: the reason has to be in this line."}
	}
	return []string{"[WHY YOU CAME] " + playerName() + " spoke to you first, but you came over for a reason you haven't said yet: " + what + "." + topic + " Answer what they said in a few words, then bring it up in the same line, in your own words (\"I actually wanted to talk to you about…\"). Not just a greeting, and don't introduce yourself (you know each other)."}
}

// ----------------------------------------------------------------- delivery

var intentStop = map[string]bool{"about": true, "their": true, "there": true, "which": true, "would": true, "could": true, "should": true,
	"with": true, "from": true, "your": true, "that": true, "this": true, "they": true, "them": true, "what": true, "when": true,
	"have": true, "here": true, "just": true, "came": true, "come": true, "want": true, "wants": true, "talk": true, "player": true,
	"some": true, "something": true, "someone": true, "thing": true, "things": true, "been": true, "into": true, "over": true,
	"tell": true, "said": true, "says": true, "like": true, "were": true, "will": true, "more": true, "very": true, "really": true,
	"because": true, "after": true, "before": true, "maybe": true, "need": true, "needs": true, "ask": true, "asks": true}

var intentWordRe = regexp.MustCompile(`[a-z0-9$']+`)

func intentWords(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range intentWordRe.FindAllString(strings.ToLower(s), -1) {
		w = strings.Trim(w, "'")
		if len(w) < 4 && !strings.HasPrefix(w, "$") || intentStop[w] {
			continue
		}
		if pn := strings.ToLower(playerName()); pn != "" && strings.Contains(pn, w) {
			continue
		}
		st := w
		if len(st) > 5 {
			st = st[:5]
		}
		if !seen[st] {
			seen[st] = true
			out = append(out, st)
		}
	}
	return out
}

// topicFromTrigger: the reason part of a trigger ("Why you came: …", "what it's about: …"), short.
func topicFromTrigger(t string) string {
	t = strings.Trim(t, "() ")
	low := strings.ToLower(t)
	for _, k := range []string{"why you came: ", "then why you came: ", "what this is about: ", "what it's about: ", "for this: "} {
		if i := strings.Index(low, k); i >= 0 {
			r := t[i+len(k):]
			if j := strings.IndexAny(r, ".("); j > 0 {
				r = r[:j]
			}
			return strings.TrimSpace(r)
		}
	}
	if len(t) < 120 && !strings.HasPrefix(low, "you ") {
		return t
	}
	return ""
}

var intentMoneyRe = regexp.MustCompile(`\$?\d[\d,]*`)

// topicCarried: a line that gets the topic across (deterministic; no AI call). A topic of 1-2 content words needs
// one of them; longer ones need two (or 40%). A money topic also counts when the amount or "money"/"pay" is said.
func topicCarried(topic, line string) bool {
	tw := intentWords(topic)
	if len(tw) == 0 {
		return true
	}
	lw := map[string]bool{}
	for _, w := range intentWords(line) {
		lw[w] = true
	}
	hit := 0
	for _, w := range tw {
		if lw[w] {
			hit++
		}
	}
	if amt := intentMoneyRe.FindString(topic); amt != "" {
		a := strings.Trim(strings.ReplaceAll(amt, ",", ""), "$")
		if strings.Contains(strings.ReplaceAll(line, ",", ""), a) {
			hit += 2
		}
		for _, m := range []string{"money", "owe", "debt", "pay", "cash", "bucks", "grand", "hundred", "thousand"} {
			if strings.Contains(strings.ToLower(line), m) {
				hit += 2 // a money topic is carried by talking about the money
				break
			}
		}
	}
	need := 1
	if len(tw) > 2 {
		need = int(math.Max(2, math.Ceil(float64(len(tw))*0.4)))
		if need > 3 {
			need = 3
		}
	}
	return hit >= need
}

// intentWatch: a line from speaker to target was handed to the speech queue as u. When it starts playing (not
// dropped) and carries the topic, the intent is delivered. Called from npcRespondT and speakPrepped.
func intentWatch(speaker, target, line string, u *utterance) {
	ci, ok := openIntent(speaker)
	if !ok || ci.Target != target || !ci.DeliveredAt.IsZero() {
		if ok && !ci.DeliveredAt.IsZero() && ci.WantReply && target == ci.Target {
			return
		}
		return
	}
	carried := ci.anyLine() || topicCarried(firstNonEmpty(ci.Topic, ci.Reason), line)
	// (2.2.45) a business visitor's real first line to you is their opening, whatever their words: a paraphrase
	// ("a celebrity car show that needs a home") didn't match the plan's wording, so the opening stayed owed and
	// they introduced themselves over and over
	if !carried && ci.Source == "business" && len(strings.Fields(spokenPart(line))) >= 5 {
		carried = true
	}
	if !carried {
		intentMu.Lock()
		if c := intents[ci.Speaker]; c != nil && c.ID == ci.ID {
			intentNote(c, fmt.Sprintf("said %q to %s, but not why they came: still owed", truncate(spokenPart(line), 60), npcName(target)))
		}
		intentMu.Unlock()
		return
	}
	if u != nil {
		select {
		case <-u.started:
		case <-time.After(90 * time.Second):
		}
		if u.dropped.Load() {
			intentMu.Lock()
			if c := intents[ci.Speaker]; c != nil && c.ID == ci.ID {
				intentNote(c, "the opening was dropped before it was said (cut off, expired or out of range): still owed")
			}
			intentMu.Unlock()
			return
		}
	}
	intentMu.Lock()
	c := intents[ci.Speaker]
	if c == nil || c.ID != ci.ID || intentClosed(c.State) {
		intentMu.Unlock()
		return
	}
	c.Delivered, c.DeliveredAt = spokenPart(line), time.Now()
	c.State = "delivered"
	if c.WantReply {
		c.State = "awaiting"
	} else {
		c.State = "completed"
	}
	intentNote(c, fmt.Sprintf("delivered to %s: %q", npcName(target), truncate(spokenPart(line), 80)))
	cc := *c
	intentMu.Unlock()
	emitEvent("npc_intent_delivered", map[string]any{"intent_id": cc.ID, "source": cc.Source, "topic": cc.Topic, "quest_id": cc.QuestID, "objective_id": cc.ObjectiveID, "visit_id": cc.VisitID},
		speaker, target, EmitOpts{Text: cc.Name + " told " + npcName(target) + " why they came", Importance: 1})
	if cc.onDelivered != nil {
		go cc.onDelivered(cc)
	}
	if cc.State == "completed" && cc.onEnd != nil {
		go cc.onEnd(cc)
	}
}

// intentHeardReply: target said something to speaker: an awaited reply completes the intent.
func intentHeardReply(from, to string) {
	intentMu.Lock()
	ci := intents[intentKeyOf(to)]
	if ci == nil || ci.State != "awaiting" || ci.Target != from {
		intentMu.Unlock()
		return
	}
	ci.State = "completed"
	intentNote(ci, "got their answer: done")
	c := *ci
	intentMu.Unlock()
	if c.onEnd != nil {
		go c.onEnd(c)
	}
}

// ----------------------------------------------------------------- recovery

// runIntentRecovery: an intent whose opening didn't come across is tried again when it fits: they're within
// 8 m of you, on foot, not in a fight, nobody (you included) is talking to or near them right now, and 12 s
// since the last try. At most 3 tries; you away: deferred (tried again once you're back, up to 20 minutes).
func runIntentRecovery() {
	for {
		time.Sleep(2 * time.Second)
		if !isConnected() || !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		var due []convIntent
		intentMu.Lock()
		for k, ci := range intents {
			if intentClosed(ci.State) {
				if time.Since(ci.LastTry) > 30*time.Minute && time.Since(ci.Created) > 30*time.Minute {
					delete(intents, k)
				}
				continue
			}
			if !ci.DeliveredAt.IsZero() {
				if ci.State == "awaiting" && time.Since(ci.DeliveredAt) > 3*time.Minute {
					ci.State = "completed"
					intentNote(ci, "no answer in 3 minutes: the conversation moved on")
				}
				continue
			}
			if ci.Target != "player" && time.Since(ci.Created) > 3*time.Minute {
				ci.State = "failed"
				intentNote(ci, "not said to them in 3 minutes: given up")
				continue
			}
			if ci.Target != "player" {
				continue
			}
			if time.Since(ci.Created) > 20*time.Minute {
				ci.State = "failed"
				intentNote(ci, "never came across in 20 minutes: given up")
				if ci.onEnd != nil {
					c := *ci
					go c.onEnd(c)
				}
				continue
			}
			p, ok := s.ped(ci.Live)
			if !ok {
				if f := npcSnapshot(ci.Speaker); f.ID != "" {
					p, ok = s.ped(f.ID)
					if ok {
						ci.Live = f.ID
					}
				}
			}
			if !ok || p.Dead {
				if ok && p.Dead {
					ci.State = "failed"
					intentNote(ci, "they died before saying it")
				}
				continue
			}
			d := s.distToPlayer(p)
			if d > 25 {
				if ci.State != "deferred" && ci.Attempts > 0 {
					ci.State = "deferred"
					intentNote(ci, "you're not around: deferred")
				}
				continue
			}
			if ci.Attempts == 0 && ci.State == "pending" { // its owner says the first one (at the door, on arrival)
				// (2.2.40) unless they've been standing with you (4 m) for a while and the owner never asked: they
				// came to say something, so they say it (no greeting from you needed). A visit's owner keeps it.
				if !(ci.Source != "visit" && d <= 4 && time.Since(ci.Created) > 20*time.Second && time.Since(standingWithSince(ci, d)) > 6*time.Second) {
					continue
				}
				intentNote(ci, "arrived and the opening was never asked for: said now")
			}
			if d > 8 || p.Veh || p.Combat || ci.Attempts >= 3 || time.Since(ci.LastTry) < 12*time.Second {
				if ci.Attempts >= 3 && time.Since(ci.LastTry) > 30*time.Second {
					ci.State = "failed"
					intentNote(ci, "three tries and it never came across: given up")
					if ci.onEnd != nil {
						c := *ci
						go c.onEnd(c)
					}
				}
				continue
			}
			if pedSpeakingNow(p.ID) || time.Since(lastPlayerLineAt()) < 6*time.Second || holdingForReply() {
				continue
			}
			ci.Attempts++
			ci.LastTry = time.Now()
			ci.State = "queued"
			intentNote(ci, fmt.Sprintf("try %d: the opening again", ci.Attempts))
			due = append(due, *ci)
		}
		intentMu.Unlock()
		for _, ci := range due {
			trig := intentRetryTrig(ci)
			id := ci.Live
			requestSpeak(P1Directed, "intent-retry", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
		}
	}
}

// standingWithSince (2.2.40): since when the intent's speaker has been within 4 m of the player (now when not).
var intentNearSince = map[string]time.Time{}

func standingWithSince(ci *convIntent, d float64) time.Time {
	k := intentKeyOf(ci.Live)
	if d > 4 {
		delete(intentNearSince, k)
		return time.Now()
	}
	t, ok := intentNearSince[k]
	if !ok {
		t = time.Now()
		intentNearSince[k] = t
	}
	return t
}

func intentRetryTrig(ci convIntent) string {
	what := firstNonEmpty(ci.Reason, ci.Topic, strings.Trim(ci.Opening, "()"))
	if ci.anyLine() { // not the bare label ("texted", "invited")
		what = "to see them, and you haven't said a word to them yet"
	}
	intro := ""
	if ci.Intro {
		intro = " You haven't told them who you are yet: your first name first."
	}
	return intentRetryPrefix + playerName() + " for a reason and it hasn't come across yet: " + what + "." + intro + " Say it now, to them, in one or two lines in your own words. Not just a greeting.)"
}

// intentRetryPrefix: how every retry of an opening starts (a visitor's hold lets it through: visitorHolding)
const intentRetryPrefix = "(You came over to "

// noteIntentTry: an owner asked for the opening (the first try).
func noteIntentTry(id string) {
	intentMu.Lock()
	if ci := intents[intentKeyOf(id)]; ci != nil && !intentClosed(ci.State) && ci.DeliveredAt.IsZero() {
		ci.Attempts++
		ci.LastTry = time.Now()
		ci.State = "queued"
		intentNote(ci, fmt.Sprintf("try %d: the opening", ci.Attempts))
	}
	intentMu.Unlock()
}

func intentSnapshot() ([]convIntent, []string) {
	intentMu.Lock()
	defer intentMu.Unlock()
	var out []convIntent
	for _, ci := range intents {
		out = append(out, *ci)
	}
	return out, append([]string(nil), intentLog...)
}

// approachThenSay (2.2.36): ApproachPlayer with a purpose: when they're within 4 m of you (on foot, up to 45 s),
// the opening is asked for. Not there in time: the first try counts as missed and the recovery takes over once
// they're close.
func approachThenSay(id string) {
	for t0 := time.Now(); time.Since(t0) < 45*time.Second; time.Sleep(500 * time.Millisecond) {
		ci, ok := openIntent(id)
		if !ok || !ci.DeliveredAt.IsZero() {
			return
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(id)
		if !ok || p.Dead {
			return
		}
		if s.distToPlayer(p) <= 4 && !p.Veh {
			noteIntentTry(id)
			trig := ci.Opening
			requestSpeak(P1Directed, "approach-say", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
			return
		}
	}
	noteIntentTry(id)
	intentMu.Lock()
	if ci := intents[intentKeyOf(id)]; ci != nil {
		intentNote(ci, "didn't get to you in 45 s: said once they're close")
	}
	intentMu.Unlock()
}

// retagIntent: change an open intent in place (a quest step taking over a visit's intent).
func retagIntent(id string, f func(ci *convIntent)) {
	intentMu.Lock()
	defer intentMu.Unlock()
	if ci := intents[intentKeyOf(id)]; ci != nil && !intentClosed(ci.State) {
		f(ci)
	}
}
