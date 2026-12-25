package main

// (2.2.38) Conversation-aware action retrieval.
//
// 2.2.37 ranked the eligible actions against a blob of "the line + everything said since + what they're doing"
// and then the token budget cut the list to 3. The log of the last session shows what that did: 173 dialogue
// lines, BringFriend offered on 83 of them, and Wanda got BringFriend / StopFollowing / GiveRideToPerson for
// "give me directions to a restaurant", "just put it in the GPS" and "where are the directions on GPS?" while
// ChangeDestination (the GPS action) was never offered. What she was doing (riding with you as a companion)
// outweighed what you asked for, and the cut to 3 was a fixed floor, not relevance.
//
// Now each action is scored from separate signals with separate weights (configurable; they're starting points):
//
//	explicit   what the player just said to them (words, and concepts: "GPS" also means waypoint, directions,
//	           map, route, "take me there"...)                                                     ×3.5
//	request    an unresolved request of this conversation ("put it in the GPS" → "did you set it?" → "do it
//	           now": the follow-ups still mean the GPS)                                              ×2.5
//	convo      the last 4-8 exchanges between them (decaying with age)                              ×2.0
//	entity     a place / person / thing named in the conversation that fits the action's parameters  ×1.0
//	commitment something they said they'd do and haven't                                           ×0.7
//	state      what they're doing right now (in a car, following you): a tie-breaker only            ×0.3
//
// The action index uses everything an action was registered with (name, the full description, parameters and
// their descriptions, effect, when, aliases, a mod's examples / intent tags, the words of its eligibility rules),
// built once per action and updated when it changes; only the ranking runs per line. Built-in, file, API and
// plugin actions are indexed and ranked the same way.
//
// An eligible action that clearly fulfils what the player just asked (or an open request they're following up on)
// is MANDATORY: it's offered whatever the cap and is never cut by the budget. Otherwise the list is adaptive (a
// greeting 0-3, chat 2-6, a task 4-10, complex up to 12) and nothing gets a slot just because there's room.
//
// Saying it isn't doing it: a reply that claims it's done ("there, done", "it's in your GPS") with no action run
// while a request is open makes ViceNet look for the action among the request's candidates; if none runs, their
// next line is told plainly that it wasn't done. Requests are tracked requested → agreed → attempted → executed
// (or failed) from what really ran (runAction's result).

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// retrieval weights (Settings could expose them; these are the calibrated starting points)
// retrW: the weights of the signals (2.2.39: from Settings → Framework → Action retrieval; these are the defaults).
var retrW = struct{ explicit, request, convo, entity, commit, state float64 }{3.5, 2.5, 2.0, 1.0, 0.7, 0.3}

// retrSettings (2.2.39): the user's retrieval settings, any out-of-range value back to its default.
type retrSet struct {
	explicit, request, convo, entity, commit, state float64
	lines                                           int
	requiredAt, minScore, relCut                    float64
	caps                                            map[ctxProfile]int
	bias                                            map[string]float64
}

func retrSettings() retrSet {
	c := C()
	w := func(v, def float64) float64 {
		if v < 0 || v > 20 {
			return def
		}
		return v
	}
	cp := func(v, def int) int {
		if v < 1 || v > 40 {
			return def
		}
		return v
	}
	r := retrSet{
		explicit: w(c.RetrWExplicit, retrW.explicit), request: w(c.RetrWRequest, retrW.request), convo: w(c.RetrWConversation, retrW.convo),
		entity: w(c.RetrWEntity, retrW.entity), commit: w(c.RetrWCommitment, retrW.commit), state: w(c.RetrWState, retrW.state),
		lines: cp(c.RetrConvoLines, 8), requiredAt: w(c.RetrRequiredAt, 2.5), minScore: w(c.RetrMinScore, 2.5), relCut: c.RetrRelativeCut,
		caps: map[ctxProfile]int{profSimple: cp(c.RetrCapSimple, 3), profAmbient: cp(c.RetrCapAmbient, 4), profStandard: cp(c.RetrCapStandard, 6), profTask: cp(c.RetrCapTask, 10), profComplex: cp(c.RetrCapComplex, 12)},
		bias: c.RetrBias,
	}
	if r.relCut < 0 || r.relCut > 1 {
		r.relCut = 0.4
	}
	return r
}

// conceptGroups: words that mean the same thing for finding an action. A line and an action that share a concept
// match even with no word in common.
var conceptGroups = map[string][]string{
	"nav":       {"gps", "waypoint", "directions", "direction", "navigation", "navigate", "map", "marker", "mark", "destination", "route", "address", "location", "get there", "take me there", "show me where", "where is", "where's", "how to get"},
	"clothes":   {"wear", "clothes", "clothing", "outfit", "dress", "skirt", "shirt", "pants", "jeans", "shoes", "hat", "jacket", "put on", "take off", "change into", "naked", "top", "bikini", "uniform", "strip"},
	"give":      {"give", "hand", "pass", "item", "borrow", "lend", "can i have", "let me have", "toss me", "take this", "here take"},
	"weapon":    {"gun", "weapon", "pistol", "rifle", "knife", "piece", "strap", "armed"},
	"money":     {"pay", "money", "cash", "owe", "bucks", "send", "debt", "price", "cost", "buy", "dollars", "grand", "loan", "buckme"},
	"job":       {"hire", "job", "work for", "employ", "employee", "staff", "wage", "salary", "position", "role", "boss", "recruit", "work with me", "come work"},
	"fire":      {"fire you", "you're fired", "quit", "let you go", "lay off"},
	"sit":       {"sit", "seat", "chair", "bench", "couch", "stool", "sit down", "take a seat", "lean", "lie down"},
	"follow":    {"follow", "come with", "with me", "join me", "come along", "tag along", "let's go", "stick with", "walk with", "come on", "roll with", "keep up"},
	"leave":     {"stop following", "leave", "go home", "dismiss", "get lost", "beat it", "you can go", "head home", "bye for now"},
	"wait":      {"wait", "stay here", "wait here", "hold on", "stay put", "don't move"},
	"drive":     {"drive", "car", "ride", "lift", "passenger", "driver", "wheel", "pick up", "drop off", "take the wheel", "get in", "hop in"},
	"fight":     {"fight", "attack", "hit", "punch", "kill", "shoot", "brawl", "beat", "jump him", "take him out", "cover me", "help me fight"},
	"calm":      {"calm", "relax", "chill", "easy", "settle down", "breathe", "cool it"},
	"contact":   {"number", "contact", "call me", "text me", "phone", "digits", "reach you", "hit me up"},
	"friend":    {"friend", "bring", "introduce", "invite", "call over", "bring someone", "your homie", "your girl"},
	"fun":       {"dance", "smoke", "party", "club", "drink", "shots", "beer", "hang out"},
	"animate":   {"hug", "kiss", "high five", "handshake", "shake hands", "dap"},
	"go":        {"go over", "go see", "go talk", "go to", "head to", "walk over"},
	"standup":   {"stand up", "get up", "on your feet"},
	"surrender": {"hands up", "surrender", "don't shoot", "freeze", "get down"},
	"police":    {"cop", "police", "officer", "arrest", "ticket", "bribe", "let me go", "wanted"},
}

var conceptRes = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for k, l := range conceptGroups {
		var q []string
		for _, w := range l {
			q = append(q, regexp.QuoteMeta(w))
		}
		out[k] = regexp.MustCompile(`(?i)\b(` + strings.Join(q, "|") + `)`)
	}
	return out
}()

func conceptsIn(s string) map[string]bool {
	out := map[string]bool{}
	for k, re := range conceptRes {
		if re.MatchString(s) {
			out[k] = true
		}
	}
	return out
}

// actIndex: an action's retrieval index (full metadata; the compact form is only for the prompt).
type actIndex struct {
	words    map[string]bool
	concepts map[string]bool
	sig      string
}

var (
	actIdxMu sync.Mutex
	actIdx   = map[string]*actIndex{}
)

func actionIndexOf(a *ActionDef) *actIndex {
	md := actionMetaFromMod(a.Name)
	sig := a.Name + "\x00" + a.Description + "\x00" + a.Params + "\x00" + a.Effect + "\x00" + a.When + "\x00" + a.Aliases + "\x00" + md.examples + "\x00" + md.intents
	actIdxMu.Lock()
	defer actIdxMu.Unlock()
	if x := actIdx[a.Name]; x != nil && x.sig == sig {
		return x
	}
	var rules []string
	for _, r := range a.File.EligibilityRules {
		for _, c := range r.Conditions {
			rules = append(rules, fmt.Sprint(c))
		}
	}
	name := actCamelRe.ReplaceAllString(a.Name, "$1 $2")
	full := strings.Join([]string{name, a.Category, a.Description, a.Params, a.Effect, a.When, a.Aliases, md.examples,
		strings.ReplaceAll(md.intents, "|", " "), strings.Join(a.File.Tags, " ")}, " ")
	x := &actIndex{words: ctxWords(full), concepts: conceptsIn(full), sig: sig}
	for k := range ctxWords(strings.Join(rules, " ")) {
		if len(k) >= 5 {
			x.words[k] = true
		}
	}
	// generic words that are in half the registry say nothing about relevance
	for _, w := range []string{"player", "someone", "person", "player's", "around", "nearby", "people", "thing", "things", "action", "they're", "their"} {
		delete(x.words, w)
	}
	actIdx[a.Name] = x
	return x
}

// genericWord: words too common in requests and descriptions to say which action is meant.
var genericWord = map[string]bool{"just": true, "some": true, "somet": true, "anyth": true, "bette": true, "reall": true, "right": true, "good": true,
	"want": true, "need": true, "make": true, "please": true, "pleas": true, "could": true, "would": true, "maybe": true, "thing": true, "thing'": true,
	"gonna": true, "wanna": true, "gotta": true, "kinda": true, "think": true, "look": true, "come": true, "going": true, "around": true, "here": true,
	"there": true, "where": true, "with": true, "your": true, "them": true, "they": true, "this": true, "that": true, "what": true, "when": true,
	"from": true, "into": true, "over": true, "about": true, "like": true, "okay": true, "yeah": true, "shit": true, "fuck": true, "damn": true}

// ---------------------------------------------------------------- the conversation's open request

type convRequest struct {
	Text      string    `json:"text"`
	Actions   []string  `json:"actions"` // the actions that would fulfil it
	Entity    string    `json:"entity"`  // what "it" / "there" refers to
	Status    string    `json:"status"`  // requested, agreed, attempted, executed, failed
	Claimed   bool      `json:"claimed"` // they said it was done before anything ran
	FailWhy   string    `json:"fail_why,omitempty"`
	At        time.Time `json:"at"`
	UpdatedAt time.Time `json:"updated_at"`
}

var (
	convReqMu sync.Mutex
	convReqs  = map[string]*convRequest{} // speaker record key -> the open request in their conversation with the player
)

var followUpRe = regexp.MustCompile(`(?i)\b(it|that|there|again|did you|do it|now|yet|already|hello|hear me|still|where('s| is| are)|what about|well\??|come on|so\??|done\??)\b`)
var claimDoneRe = regexp.MustCompile(`(?i)\b(done|there you go|there ya go|it'?s (in|set|on|marked)|i (put|set|marked|sent|added|did) it|all set|got it set|set it|marked it|sent (it|you)|it'?s on your (map|gps|phone)|check your (map|gps|phone))\b`)

var agreeReplyRe = regexp.MustCompile(`(?i)\b(sure|okay|ok|alright|yeah|yep|got you|gotcha|on it|i'?ll|let me|no problem|bet)\b`)

func openRequest(speaker string) *convRequest {
	convReqMu.Lock()
	defer convReqMu.Unlock()
	r := convReqs[intentKeyOf(speaker)]
	if r == nil || time.Since(r.At) > 10*time.Minute || r.Status == "executed" {
		return nil
	}
	c := *r
	return &c
}

func setRequest(speaker string, r *convRequest) {
	convReqMu.Lock()
	r.UpdatedAt = time.Now()
	convReqs[intentKeyOf(speaker)] = r
	convReqMu.Unlock()
}

// noteActionOutcome: an action really ran (or didn't): the request it answered is executed or failed.
func noteActionOutcome(id, action, failed string) {
	convReqMu.Lock()
	defer convReqMu.Unlock()
	r := convReqs[intentKeyOf(id)]
	if r == nil {
		return
	}
	for _, a := range r.Actions {
		if strings.EqualFold(a, action) {
			if failed != "" {
				r.Status, r.FailWhy = "failed", failed
			} else {
				r.Status, r.Claimed = "executed", false
			}
			r.UpdatedAt = time.Now()
			return
		}
	}
}

// noteReplyClaim: their reply said it's done; if nothing ran for the open request, that's remembered (their next
// line is told it wasn't done).
func noteReplyClaim(id, reply string, actionRan bool) {
	if actionRan {
		convReqMu.Lock()
		if r := convReqs[intentKeyOf(id)]; r != nil && r.Status == "requested" || r != nil && r.Status == "agreed" {
			r.Status, r.UpdatedAt = "attempted", time.Now()
		}
		convReqMu.Unlock()
		return
	}
	if !claimDoneRe.MatchString(reply) {
		if agreeReplyRe.MatchString(reply) {
			convReqMu.Lock()
			if r := convReqs[intentKeyOf(id)]; r != nil && r.Status == "requested" {
				r.Status, r.UpdatedAt = "agreed", time.Now()
			}
			convReqMu.Unlock()
		}
		return
	}
	convReqMu.Lock()
	if r := convReqs[intentKeyOf(id)]; r != nil && r.Status != "executed" && time.Since(r.At) < 10*time.Minute {
		r.Claimed, r.UpdatedAt = true, time.Now()
	}
	convReqMu.Unlock()
}

// requestNote: what their prompt has to know about the open request (critical: never cut).
func requestNote(speaker string) string {
	r := openRequest(speaker)
	if r == nil {
		return ""
	}
	what := fmt.Sprintf("%q", truncate(r.Text, 80))
	if r.Entity != "" {
		what += " (about " + r.Entity + ")"
	}
	switch {
	case r.Status == "failed":
		return fmt.Sprintf("[OPEN REQUEST] %s asked you %s. You tried and it didn't work (%s). Say so honestly, or try again with the ACTION (%s).", playerName(), what, r.FailWhy, strings.Join(r.Actions, " / "))
	case r.Claimed:
		return fmt.Sprintf("[OPEN REQUEST] %s asked you %s. You said it was done, but it ISN'T: nothing was done. Do it now with the ACTION (%s), or admit you haven't. Never claim it's done again until it is.", playerName(), what, strings.Join(r.Actions, " / "))
	}
	return fmt.Sprintf("[OPEN REQUEST] %s asked you %s, and it hasn't been done yet. If you agree, do it with the ACTION (%s); saying it doesn't do it.", playerName(), what, strings.Join(r.Actions, " / "))
}

// ---------------------------------------------------------------- references

var properRe = regexp.MustCompile(`\b([A-Z][a-zA-Z'’&.-]+(?:\s+(?:de|del|la|of|the|on|y|&)?\s*[A-Z][a-zA-Z'’&.-]+){0,3})\b`)

// referencedEntities: places, people and things named in the recent conversation (newest first): what "it",
// "there", "him", "her" point at.
func referencedEntities(n NPC, speaker string) []string {
	h := n.History
	if len(h) > 10 {
		h = h[len(h)-10:]
	}
	skip := map[string]bool{"I": true, "I'm": true, "I'll": true, "Yeah": true, "Okay": true, "OK": true, "Hey": true, "Sure": true, "The": true, "And": true,
		"But": true, "So": true, "You": true, "What": true, "Where": true, "Just": true, "Oh": true, "Well": true, "Nah": true, "No": true, "Yes": true, "Damn": true,
		"Shit": true, "Fuck": true, "Look": true, "Listen": true, "Alright": true, "Man": true, "Let's": true, "It's": true, "That's": true, "GPS": true}
	pn := playerName()
	var out []string
	seen := map[string]bool{}
	for i := len(h) - 1; i >= 0; i-- {
		for _, m := range properRe.FindAllString(h[i].Text, -1) {
			m = strings.TrimSpace(strings.Trim(m, ".,!?"))
			if skip[m] || m == pn || m == n.Name || strings.HasPrefix(n.Name, m) || len(m) < 3 || seen[m] {
				continue
			}
			seen[m] = true
			out = append(out, m)
		}
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

// ---------------------------------------------------------------- ranking

type actScore struct {
	Name      string  `json:"name"`
	Score     float64 `json:"score"`
	Mandatory bool    `json:"mandatory,omitempty"`
	Selected  bool    `json:"selected"`
	Why       string  `json:"why"`
}

type retrievalReport struct {
	Utterance  string     `json:"utterance"`
	Concepts   []string   `json:"concepts"`
	Request    string     `json:"open_request,omitempty"`
	FollowUp   bool       `json:"follow_up"`
	References []string   `json:"references,omitempty"`
	Registered int        `json:"registered"`
	Eligible   int        `json:"eligible"`
	Scores     []actScore `json:"scores"`
	Ineligible []actScore `json:"ineligible_matches,omitempty"` // strongly matching actions that aren't eligible, and why
	CachedList bool       `json:"cached_shortlist"`             // always false: the shortlist is ranked every line
}

// retrieveActions: the shortlist for this line (see the top of the file).
func retrieveActions(n NPC, speaker, target, said string, acts []*ActionDef, youNow string, pc []string, prof ctxProfile) (sel, rest []*ActionDef, mand map[string]bool, rr *retrievalReport) {
	rr = &retrievalReport{Utterance: said, Registered: len(registeredActions()), Eligible: len(acts)}
	mand = map[string]bool{}
	toPlayer := target == "player"
	expl := conceptsIn(said)
	for k := range expl {
		rr.Concepts = append(rr.Concepts, k)
	}
	sort.Strings(rr.Concepts)
	explW := ctxWords(said)
	rs := retrSettings()
	// the conversation (the last lines: 8 by default), newest weighing most
	h := n.History
	if len(h) > rs.lines {
		h = h[len(h)-rs.lines:]
	}
	convC := map[string]float64{}
	convW := map[string]float64{}
	for i, l := range h {
		w := 0.4 + 0.6*float64(i+1)/float64(len(h))
		for k := range conceptsIn(l.Text) {
			convC[k] = math.Max(convC[k], w)
		}
		for k := range ctxWords(l.Text) {
			convW[k] = math.Max(convW[k], w)
		}
	}
	stateC := conceptsIn(youNow)
	refs := referencedEntities(n, speaker)
	rr.References = refs
	// the open request: a new explicit ask replaces it; a follow-up keeps it
	req := openRequest(speaker)
	follow := req != nil && len(strings.Fields(said)) <= 12 && (followUpRe.MatchString(said) || len(expl) == 0)
	rr.FollowUp = follow
	if req != nil {
		rr.Request = req.Text + " [" + req.Status + "]"
	}
	pcText := strings.Join(pc, " ")
	type sc struct {
		a     *ActionDef
		s     float64
		mand  bool
		why   []string
		explS float64
	}
	var l []sc
	for _, a := range acts {
		x := actionIndexOf(a)
		m := actMetaOf(a)
		var e, r, c, en, cm, st float64
		var why []string
		// explicit: what was just said to them
		if toPlayer || target != "" {
			for k := range expl {
				if x.concepts[k] {
					e += 2
					why = append(why, "asked: "+k)
				}
			}
			wo := 0
			for k := range explW {
				if len(k) >= 3 && !genericWord[k] && !ctxStop[k] && x.words[k] {
					wo++
				}
			}
			e += float64(wo) * 1.1
			if wo >= 2 {
				e += 0.4 // two of its own words: a clear match (a mod's action with no concept of ours)
			}
			if strings.Contains(strings.ToLower(said), strings.ToLower(a.Name)) {
				e += 6
			}
			for _, re := range m.intents {
				if re.MatchString(said) {
					e += 1.5
					break
				}
			}
		}
		// the open request
		if req != nil {
			for _, ra := range req.Actions {
				if ra == a.Name {
					r = 3
					if follow {
						r = 4
						why = append(why, "follow-up to the open request")
					} else {
						why = append(why, "open request")
					}
				}
			}
		}
		// the conversation
		for k, w := range convC {
			if x.concepts[k] {
				c += 1.2 * w
			}
		}
		for k, w := range convW {
			if x.words[k] {
				c += 0.15 * w
			}
		}
		c = math.Min(c, 3)
		// referenced entities that fit a place / person parameter
		if len(refs) > 0 && (strings.Contains(a.Params, "place") || strings.Contains(a.Params, "destination") || strings.Contains(a.Params, "name") || strings.Contains(a.Params, "who")) && (follow || e > 0) {
			en = 1
		}
		// a commitment: named in what's on their mind
		if strings.Contains(pcText, a.Name) {
			cm = 2
			why = append(why, "in their situation")
		}
		// state: what they're doing (a tie-breaker)
		for k := range stateC {
			if x.concepts[k] {
				st += 0.5
			}
		}
		if m.always {
			cm += 3 // a situational one (a business visit's yes / no): eligible means the situation is about it
		}
		s := rs.explicit*e + rs.request*r + rs.convo*c + rs.entity*en + rs.commit*cm + rs.state*st + float64(m.priority)*0.01
		if b, ok := rs.bias[a.Name]; ok && b != 0 { // (2.2.39) the user's own lean for this action
			s += b
			why = append(why, fmt.Sprintf("your bias %+.1f", b))
		}
		// mandatory: it clearly fulfils what was just asked, or the request being followed up
		mandatory := (e >= rs.requiredAt && toPlayer) || (r >= 4) || (m.always && cm > 0) || strings.Contains(strings.ToLower(said), strings.ToLower(a.Name))
		l = append(l, sc{a, s, mandatory, why, e})
	}
	sort.SliceStable(l, func(i, j int) bool { return l[i].s > l[j].s })
	capN := rs.caps[prof]
	if mx := C().CtxMaxActions; mx > 0 && mx < capN && prof != profTask && prof != profComplex {
		capN = mx
	}
	// relevant at all, and not far behind the best match: nothing gets a slot just because there's room
	minScore := rs.minScore
	if len(l) > 0 && l[0].s*rs.relCut > minScore {
		minScore = l[0].s * rs.relCut
	}
	n0 := 0
	var newReq []string
	for _, x := range l {
		as := actScore{Name: x.a.Name, Score: math.Round(x.s*100) / 100, Mandatory: x.mand, Why: strings.Join(x.why, "; ")}
		if x.mand {
			mand[x.a.Name] = true
			sel = append(sel, x.a)
			as.Selected = true
			if as.Why == "" {
				as.Why = "explicit request"
			}
			if x.explS >= rs.requiredAt {
				newReq = append(newReq, x.a.Name)
			}
		} else if n0 < capN && x.s >= minScore {
			sel = append(sel, x.a)
			as.Selected = true
			n0++
		} else {
			rest = append(rest, x.a)
			if as.Why == "" {
				as.Why = map[bool]string{true: "below the cap", false: "not relevant enough"}[x.s >= minScore]
			}
		}
		rr.Scores = append(rr.Scores, as)
	}
	if len(rr.Scores) > 25 {
		rr.Scores = rr.Scores[:25]
	}
	// a new explicit request from the player opens (or replaces) the conversation's request
	if toPlayer && len(newReq) > 0 && !follow {
		ent := ""
		if len(refs) > 0 && followUpRe.MatchString(said) {
			ent = refs[0]
		}
		setRequest(speaker, &convRequest{Text: said, Actions: newReq, Entity: ent, Status: "requested", At: time.Now()})
	} else if follow && req != nil && req.Entity == "" && len(refs) > 0 {
		req.Entity = refs[0]
		setRequest(speaker, req)
	}
	// strongly matching actions that aren't eligible, and why (diagnostics only)
	if len(expl) > 0 {
		elig := map[string]bool{}
		for _, a := range acts {
			elig[a.Name] = true
		}
		for _, a := range registeredActions() {
			if elig[a.Name] || !actionEnabled(a.Name) {
				continue
			}
			x := actionIndexOf(a)
			hit := 0
			for k := range expl {
				if x.concepts[k] {
					hit++
				}
			}
			if hit == 0 {
				continue
			}
			why := "not eligible now"
			if r := builtinRules[a.Name]; r != "" {
				why += ": needs " + r
			}
			rr.Ineligible = append(rr.Ineligible, actScore{Name: a.Name, Why: why})
			if len(rr.Ineligible) >= 8 {
				break
			}
		}
	}
	return sel, rest, mand, rr
}
