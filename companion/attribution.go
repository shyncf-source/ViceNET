package main

// (2.2.39) Event attribution and witness memory accuracy.
//
// Every event keeps who's who: the initiator (who did it or said it: the event's originator), the recipient (who it
// was done to or said to: its target), the subject (what it was about, when the event says), the executor (who
// actually carried out a resulting action, when it's known) and the witnesses (who saw or overheard it). Those roles
// come from the event bus as it is (originator, target, data) and are never reversed for someone remembering it.
//
// What each person is given to write a memory from is rendered from those roles, from where they stood ("You said
// to...", "... said to you", "[you overheard] Jason said to an unfamiliar man: ..."), with only the names they know.
// The memory writer may summarise, never change who did what to whom: a summary that swaps the speaker and the one
// spoken to is not kept, and the plain record of the lines is kept instead (no second AI call). A request stays a
// request: being told to do something isn't remembered as having done it unless an event shows it.
// An external mod's event with no originator or target keeps its own text: its uncertainty isn't filled in.

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// EventFact: one event's roles (actor IDs: a ped id or "player").
type EventFact struct {
	EventID   int64    `json:"event_id"`
	Type      string   `json:"type"`
	Initiator string   `json:"initiator,omitempty"`
	Recipient string   `json:"recipient,omitempty"`
	Subject   string   `json:"subject,omitempty"`
	Executor  string   `json:"executor,omitempty"`
	Witnesses []string `json:"witnesses,omitempty"`
	Action    string   `json:"action,omitempty"`
	Utterance string   `json:"utterance,omitempty"`
	Text      string   `json:"text,omitempty"`
	Outcome   string   `json:"outcome,omitempty"` // "requested" for a line that asks or tells someone to do something
}

var requestLineRe = regexp.MustCompile(`(?i)^\s*(please\s+)?(back (up|off)|get (out|away|lost|back|over here|in)|move|leave|go( away)?|stop|come (here|on|with)|give me|hand (me|it)|put (it|that|the)|sit|stand|wait|follow|drop|shut up|calm down|take|bring|call|help)\b|\b(can you|could you|would you|will you|i need you to|you need to|you have to)\b`)

// eventFact: the roles of an event; nil when it names nobody (its text is kept as it is).
func eventFact(e Event) *EventFact {
	if e.Originator == "" && e.Target == "" {
		return nil
	}
	f := &EventFact{EventID: e.ID, Type: e.Type, Initiator: e.Originator, Recipient: e.Target, Text: e.Text, Witnesses: e.Witnesses}
	if f.Recipient == noID {
		f.Recipient = ""
	}
	if v, ok := e.Data["subject"].(string); ok {
		f.Subject = v
	}
	if v, ok := e.Data["executor"].(string); ok {
		f.Executor = v
	}
	switch e.Type {
	case "dialogue", "dialogue_player", "dialogue_background", "dialogue_npc":
		f.Action = "said"
		if v, ok := e.Data["dialogue"].(string); ok {
			f.Utterance = v
		}
		if f.Recipient == "self" || f.Recipient == "phone" {
			f.Recipient = ""
		}
		if f.Utterance != "" && requestLineRe.MatchString(f.Utterance) {
			f.Outcome = "requested"
		}
	default:
		f.Action = e.Type
	}
	return f
}

// factName: what the observer calls someone in a memory.
func factName(id, observer string) string {
	switch {
	case id == "":
		return ""
	case id == observer || (observer != "" && memKey(id) != "" && memKey(id) == memKey(observer)):
		return "you"
	case id == "player":
		return playerName()
	}
	n := npcSnapshot(id)
	if knowsNameOf(observer, id) && n.Name != "" && n.Name != "someone" {
		return n.Name
	}
	if n.Key == "" {
		return "someone"
	}
	return "an unfamiliar " + map[bool]string{true: "man", false: "woman"}[n.Male]
}

// renderFact: the event's line for one person, from where they stood.
func renderFact(f EventFact, observer string) string {
	i, r := factName(f.Initiator, observer), factName(f.Recipient, observer)
	if f.Action == "said" && f.Utterance != "" {
		u := strings.TrimSpace(f.Utterance)
		to := ""
		if r != "" {
			to = " to " + r
		}
		req := ""
		if f.Outcome == "requested" {
			req = " (asked or told; whether it was done isn't known from this)"
		}
		switch {
		case i == "you":
			return fmt.Sprintf("You said%s: \"%s\"%s", to, u, req)
		case r == "you":
			return fmt.Sprintf("%s said to you: \"%s\"%s", capFirst(i), u, req)
		case r == "":
			return fmt.Sprintf("[you overheard] %s said: \"%s\"", capFirst(i), u)
		}
		return fmt.Sprintf("[you overheard] %s said to %s: \"%s\"%s", capFirst(i), r, u, req)
	}
	t := maskUnknownNamesQuiet(observer, f.Text) // (2.2.40) no log line per person
	switch {
	case i == "you":
		return "[you did this] " + t
	case r == "you":
		return "[this was done to you] " + t
	}
	return "[you saw] " + t
}

// factConflict: a written memory that reverses a line's speaker and the one spoken to. "" = none found.
func factConflict(content string, facts []EventFact, observer string) string {
	low := " " + strings.ToLower(content) + " "
	labels := func(id string) []string {
		n := factName(id, observer)
		switch n {
		case "", "someone":
			return nil
		case "you":
			return []string{"i", "me"}
		}
		if strings.HasPrefix(n, "an unfamiliar ") { // someone they don't know by name: how they'd say it
			if strings.HasSuffix(n, "man") && !strings.HasSuffix(n, "woman") {
				return []string{"man", "guy", "stranger", "he"}
			}
			return []string{"woman", "lady", "girl", "stranger", "she"}
		}
		f := strings.ToLower(strings.Fields(n)[0])
		return []string{f}
	}
	said := map[string]bool{}
	for _, f := range facts {
		if f.Action == "said" && f.Initiator != "" && f.Recipient != "" {
			said[f.Initiator+">"+f.Recipient] = true
		}
	}
	verbs := `(told|asked|ordered|yelled at|shouted at|warned|said to|begged|threatened|insulted)`
	for _, f := range facts {
		if f.Action != "said" || f.Initiator == "" || f.Recipient == "" || said[f.Recipient+">"+f.Initiator] {
			continue
		}
		for _, rl := range labels(f.Recipient) {
			for _, il := range labels(f.Initiator) {
				if rl == "me" || il == "i" {
					continue // "me told", "told i": not sentences
				}
				re := regexp.MustCompile(`\b` + regexp.QuoteMeta(rl) + `\b[^.!?]{0,30}\b` + verbs + `\b[^.!?]{0,8}\b` + regexp.QuoteMeta(il) + `\b`)
				if re.MatchString(low) {
					return fmt.Sprintf("it says %s %s %s, but it was %s who said it to %s", rl, "spoke to", il, factName(f.Initiator, observer), factName(f.Recipient, observer))
				}
			}
		}
	}
	// a witness who wrote it as said to them
	recipientSomewhere := false
	for _, f := range facts {
		if factName(f.Recipient, observer) == "you" {
			recipientSomewhere = true
		}
	}
	if !recipientSomewhere && len(facts) > 0 {
		dialog := false
		for _, f := range facts {
			if f.Action == "said" && f.Initiator != "" && factName(f.Initiator, observer) != "you" {
				dialog = true
			}
		}
		if dialog && regexp.MustCompile(`\b(told|asked|ordered|yelled at|shouted at|warned) me\b`).MatchString(low) {
			return "it says something was said to them, but they only overheard it"
		}
	}
	return ""
}

// plainRecord: the lines themselves, as the memory, when a summary got them wrong.
func plainRecord(obs []Observation) string {
	var l []string
	for _, o := range obs {
		if strings.HasPrefix(o.Text, "(what I was privately thinking") {
			continue
		}
		l = append(l, strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(o.Text, "[you overheard] "), "[you saw] ")))
		if len(l) >= 5 {
			break
		}
	}
	return "What I remember happening: " + strings.Join(l, " Then: ")
}

type attrFix struct {
	Time    time.Time `json:"time"`
	Who     string    `json:"who"`
	Written string    `json:"written"`
	Why     string    `json:"why"`
}

var (
	attrMu    sync.Mutex
	attrFixes []attrFix
)

func noteAttrFix(who, written, why string) {
	attrMu.Lock()
	defer attrMu.Unlock()
	attrFixes = append(attrFixes, attrFix{time.Now(), who, truncate(written, 300), why})
	if len(attrFixes) > 60 {
		attrFixes = attrFixes[len(attrFixes)-60:]
	}
}

func attributionFixes() []attrFix {
	attrMu.Lock()
	defer attrMu.Unlock()
	return append([]attrFix(nil), attrFixes...)
}

// recheckMemories (2.2.39): memories written with their events (from 2.2.39 on) checked against them again; one
// that contradicts its events is set aside (kept, marked, never recalled). Older memories have no events to check
// against and are left as they are: nothing is corrected without the original.
func recheckMemories() int {
	memMu.Lock()
	type job struct {
		m     *Memory
		facts []EventFact
		actor string
		text  string
	}
	var jobs []job
	for k, l := range memories {
		for _, m := range l {
			if m.Invalid == "" && len(m.Facts) > 0 {
				jobs = append(jobs, job{m, m.Facts, k, m.Content})
			}
		}
	}
	memMu.Unlock()
	n := 0
	for _, j := range jobs {
		if bad := factConflict(j.text, j.facts, entOf(j.actor)); bad != "" {
			memMu.Lock()
			j.m.Invalid = bad
			memDirty = true
			memMu.Unlock()
			n++
		}
	}
	return n
}

func actorLabelOr(id string) string {
	if id == "" {
		return ""
	}
	return npcNameOrPlayer(id)
}
