package main

// Friends ask before they come over. The Director's friendly visits (a friend who comes to see the player, or one of
// their companions) start with nobody asked: someone simply turns up. With this on, the person texts first, with
// their reason, and sets off only once the player has said yes. A no, an unclear answer or no answer at all: nobody
// comes. Setting: IntelEngine, "visit_ask_first" (off = they turn up unannounced).
//
// Only those visits are touched. Someone coming after the player, a mission, a business visit, a plan made by text and
// a visit started on the dashboard go on as they did.
//
// What is asked lives in memory only. After a restart nobody is waiting on a yes, so nobody comes by themselves; the
// text is still in the thread, and a late "come over" is an ordinary text, answered the ordinary way.

import (
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"time"
)

// visitAskLife: how long a request waits for an answer, and how long a no keeps them from coming.
const visitAskLife = 30 * time.Minute

// visitAskLeaving: a request that says they've left already isn't a request.
var visitAskLeaving = regexp.MustCompile(`(?i)\b(on my way|omw|on the way|be (right )?there|comin'?g?|head(ed|ing) (over|your way|there)|pull(in'?|ing)? up|leavin'?g? now|en route)\b`)

type visitAsk struct {
	Reason, Expect string
	Target, TName  string // "player", or the companion they'd come to see (entity ID and name)
	Story          string // friend_visit, companion_visit
	At             time.Time
	Refused        bool
	RefusedAt      time.Time
}

var (
	visitAskMu sync.Mutex
	visitAsks  = map[string]visitAsk{} // NPC key -> what they asked
)

func visitAskOn() bool {
	p := intelPlugin()
	return p != nil && p.on("visit_ask_first")
}

// visitAskOf: the request still standing (or refused a short while ago).
func visitAskOf(key string) (visitAsk, bool) {
	visitAskMu.Lock()
	defer visitAskMu.Unlock()
	a, ok := visitAsks[key]
	if !ok {
		return visitAsk{}, false
	}
	at := a.At
	if a.Refused {
		at = a.RefusedAt
	}
	if time.Since(at) > visitAskLife {
		delete(visitAsks, key)
		return visitAsk{}, false
	}
	return a, true
}

// takeVisitAsk: ends the request; true for only one caller (two quick texts can't send them twice).
func takeVisitAsk(key string, at time.Time) bool {
	visitAskMu.Lock()
	defer visitAskMu.Unlock()
	a, ok := visitAsks[key]
	if !ok || !a.At.Equal(at) {
		return false
	}
	delete(visitAsks, key)
	return true
}

func visitAskPending() bool {
	visitAskMu.Lock()
	defer visitAskMu.Unlock()
	for _, a := range visitAsks {
		if !a.Refused && time.Since(a.At) < visitAskLife {
			return true
		}
	}
	return false
}

// canAskToVisit: they have the player's number, nothing is set up between them already, and the last thing they
// wrote unprompted got an answer (someone the player is leaving unanswered doesn't ask again).
func canAskToVisit(n NPC) bool {
	if !getRelation(n.Key, "player").Contact || hostileToPlayer(n) || pendingMeeting(n.Key) != nil || activeRide(n.Key) != nil {
		return false
	}
	if v := visitOf(n.Key); v != nil && v.State != "arrived" && v.State != "failed" {
		return false
	}
	if _, busy := activeHangoutOf(n.Key); busy {
		return false
	}
	if _, asked := visitAskOf(n.Key); asked {
		return false
	}
	th := thread(n.Key)
	return len(th) == 0 || th[len(th)-1].From != "npc" || th[len(th)-1].Source == "reply"
}

// visitAskBusy: not now: a request is already out, or a text to the player waits for its answer.
func visitAskBusy() bool { return visitAskPending() || waitingOnPlayer(3*time.Hour) }

// askToVisit: the text, then the wait for an answer.
func askToVisit(n NPC, a visitAsk) {
	text := visitAskText(n, a)
	if !canAskToVisit(n) || visitAskBusy() { // things moved on while it was written
		return
	}
	a.At = time.Now()
	visitAskMu.Lock()
	visitAsks[n.Key] = a
	visitAskMu.Unlock()
	sent := func() bool {
		for _, m := range thread(n.Key) {
			if m.From == "npc" && m.Source == "visit_ask" && !m.Time.Before(a.At) {
				return true
			}
		}
		return false
	}
	npcTexts(n.Key, text, "", "visit_ask")
	if !sent() { // held back (banned words, a repeat): the plain one
		npcTexts(n.Key, cannedVisitAsk(a), "", "visit_ask")
	}
	if !sent() {
		takeVisitAsk(n.Key, a.At)
		return
	}
	docWrite("visit", n.Name+" asked by text to come and see "+a.TName+": waiting for a yes")
	inDirNote(n.Name + " asked by text whether they can come and see " + a.TName)
}

func cannedVisitAsk(a visitAsk) string {
	if a.Target != "player" {
		return "hey, can I come by and see " + a.TName + " for a bit?"
	}
	return []string{"hey, mind if I come by for a bit?", "hey, can I come over for a minute?", "hey, ok if I stop by and see you?"}[rand.Intn(3)]
}

func visitAskText(n NPC, a visitAsk) string {
	who := "them"
	if a.Target != "player" {
		who = a.TName + ", who is with them"
	}
	prompt := renderPrompt("setting", nil) + "\n\n" + fmt.Sprintf(`You are %s.
%s
How you stand with %s: %s.
%s
You'd like to go over and see %s. You haven't left: you only go if %s says yes. Text %s to ask whether you can come.
Why you want to come: %s
Ask one question, whether you can come, that a plain yes or no answers (no "you busy?" or "you around?"), with your reason in your own words (or a hint of it, if it's private). Don't say you're on your way, close or outside, and don't say they texted or invited you. 1-2 short sentences, how you really text. Only the text, nothing else.`,
		n.Name, truncate(bioText(n), 700), playerName(), playerRelationWords(n.Key), visitAskThread(n.Key), who, playerName(), playerName(), a.Reason)
	out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), n.Name+" (asks to visit)")
	text := strings.Trim(strings.TrimSpace(stripThinking(out)), `"`)
	if err != nil || text == "" || len(text) > 400 || strings.Count(text, "?") != 1 || visitAskLeaving.MatchString(text) {
		return cannedVisitAsk(a)
	}
	return text
}

func visitAskThread(key string) string {
	if th := strings.TrimSpace(phoneThreadText(key, 6)); th != "" {
		return "Your texts so far (newest last):\n" + th
	}
	return "You two haven't texted before."
}

// ---- the answer

const (
	askYes     = "YES"     // come now
	askLater   = "LATER"   // yes, but at another time or place
	askNo      = "NO"      //
	askUnclear = "UNCLEAR" // not an answer: nobody comes on it
)

// The whole text is a yes or a no. Anything longer or mixed ("no problem, come", "yeah but not today") goes to the AI.
var (
	askYesRe = regexp.MustCompile(`(?i)^\W*((yes|yeah|yea|yep|yup|ye|sure|ok|okay|bet|aight|alright|of course|for sure|absolutely|come (on )?(over|by|thr(ough|u))|pull up|slide( through)?|please|man|bro|babe|girl|then|sim|claro|pode vir|dale|s[ií])\W*)+$`)
	askNoRe  = regexp.MustCompile(`(?i)^\W*((no|nope|nah+|no way|not (now|today|tonight|right now)|(i'?m )?busy|don'?t( come)?|do not come|leave me alone|stay away|sorry|man|bro|babe|girl|thanks|n[aã]o|hoje n[aã]o|agora n[aã]o)\W*)+$`)
)

func plainVisitAnswer(said string) string {
	switch yes, no := askYesRe.MatchString(said), askNoRe.MatchString(said); {
	case yes && !no:
		return askYes
	case no && !yes:
		return askNo
	}
	return ""
}

// judgeVisitAnswer: what the player's texts since the request say to it. A plain yes or no straight to the question is
// taken as it is; anything else the AI reads, with the conversation. Without the AI it stays unclear.
func judgeVisitAnswer(n NPC, a visitAsk, since time.Time) string {
	said, others := 0, 0
	last := ""
	for _, m := range thread(n.Key) {
		switch {
		case m.From == "player" && m.Time.After(since) && strings.TrimSpace(m.Text) != "":
			said++
			last = m.Text
		case m.From == "npc" && m.Time.After(a.At) && m.Source != "visit_ask":
			others++ // they've texted more since: a "yeah" may be to that
		}
	}
	if said == 0 {
		return askUnclear
	}
	if v := plainVisitAnswer(last); v != "" && others == 0 {
		return v
	}
	prompt := fmt.Sprintf(`%s texted %s asking to come over and see %s. Their texts (newest last):
%s

Did %s agree to the visit? %s's newest text counts most; mind which question it answers. Answer with ONE word:
YES - they agree, for now (telling them where they are, or to come, counts)
LATER - they agree, but at another time or at another place to meet
NO - they say no, put it off without a time, or don't want it
UNCLEAR - they only asked something, talked about something else, or it can't be told`,
		n.Name, playerName(), a.TName, phoneThreadText(n.Key, 10), playerName(), playerName())
	out, err := chat("action_evaluation", []Msg{{Role: "user", Content: prompt}}, n.Name+" (visit answer)")
	if err != nil {
		return askUnclear
	}
	w := strings.Trim(strings.ToUpper(strings.TrimSpace(stripThinking(out))), " .*\"'`")
	for _, v := range []string{askYes, askLater, askNo, askUnclear} {
		if w == v || strings.HasPrefix(w, v+" ") || strings.HasPrefix(w, v+"\n") {
			return v
		}
	}
	return askUnclear
}

// visitAskAnswered: the player texted someone who asked to come: settles the request, and says what their reply has
// to know ("" = no request). done: a yes was dealt with here, so an ACTION line for a meet-up in that same reply is
// dropped (it would be a second trip).
func visitAskAnswered(n NPC) (note string, done bool) {
	a, ok := visitAskOf(n.Key)
	if !ok {
		return "", false
	}
	if a.Refused {
		return "[VISIT REQUEST] You asked to come over and " + playerName() + " said no: you stayed where you are. Don't ask again, and don't say you're coming unless they now ask you to.", false
	}
	asked := "[VISIT REQUEST] You texted " + playerName() + " asking whether you can come and see " + map[bool]string{true: "them", false: a.TName}[a.Target == "player"] + " (why: " + a.Reason + "). "
	switch judgeVisitAnswer(n, a, a.At) {
	case askYes:
		if !takeVisitAsk(n.Key, a.At) {
			return "", false
		}
		if err := startAskedVisit(n, a); err != nil {
			docWrite("visit", n.Name+": got a yes but can't come: "+err.Error())
			inDirNote(n.Name + " couldn't come to see " + a.TName + " (" + err.Error() + ")")
			return asked + "They said yes, but something came up and you can't come after all: tell them so. You are NOT on your way.", true
		}
		return asked + "They said yes, and you're setting off now: it's done, no ACTION line is needed for it.", true
	case askLater:
		if !takeVisitAsk(n.Key, a.At) {
			return "", false
		}
		return asked + "They agreed, but for another time or place. You haven't left. Settle it in your text, with its ACTION line (VisitPlayer with the time, or MeetPlayer with the place and time).", false
	case askNo:
		visitAskMu.Lock()
		if cur, ok := visitAsks[n.Key]; ok && cur.At.Equal(a.At) {
			cur.Refused, cur.RefusedAt = true, time.Now()
			visitAsks[n.Key] = cur
		}
		visitAskMu.Unlock()
		docWrite("visit", n.Name+" asked to come over and was told no: stays away")
		return asked + "They said no. You're not going: take it the way you would, don't push, and don't say you're coming.", false
	}
	return asked + "They haven't said yes or no yet. You're still where you were: answer what they wrote, and don't say you're coming, on your way or close. No VisitPlayer, MeetPlayer or PickUpPlayer in this text.", false
}

// bringsThemOver: the phone actions that end with them and the player in one place.
func bringsThemOver(action string) bool {
	switch strings.ToLower(action) {
	case "visitplayer", "meetplayer", "pickupplayer":
		return true
	}
	return false
}

// visitAskHolds: an action that would bring them over in answer to a text, while the player hasn't agreed (or said no).
// A plan set up earlier, a group's, or one the Game Master sends has no answered text with it and isn't held.
func visitAskHolds(n NPC, action string, params map[string]string) bool {
	if !bringsThemOver(action) {
		return false
	}
	said := strings.TrimSpace(params["_player"])
	if said == "" || params["_group"] != "" {
		return false
	}
	a, ok := visitAskOf(n.Key)
	if !ok {
		return false
	}
	if a.Refused { // said no, and now asks them over after all?
		if v := judgeVisitAnswer(n, a, a.RefusedAt); v == askYes || v == askLater {
			takeVisitAsk(n.Key, a.At)
			return false
		}
	}
	return true
}

// startAskedVisit: they set off on the player's yes.
func startAskedVisit(n NPC, a visitAsk) error {
	if npcSnapshot(firstNonEmpty(n.ID, n.Key)).Captive { // taken at gunpoint since they asked
		return errors.New(n.Name + " is being held")
	}
	markBriefVisit(n.Key)
	brief := visitBrief(n.Key, a.Reason, a.Expect)
	if _, err := startVisitPrep(n, a.Target, false, a.Reason, "", "", false, func(v *Visit) { brief(v); v.Asked = a.Target == "player" }); err != nil {
		return err
	}
	who := playerName()
	if a.Target != "player" {
		who = a.TName
	}
	storyStart(a.Story, n.Name, n.Key, who, a.Reason, a.Expect, false)
	return nil
}
