package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// (2.1.29) Who knows whose name, between NPCs. Event lines, triggers and overheard dialogue carry full names
// ("Jen Vargas started a fight"), so a stranger who saw it would say "Jen" as if they knew her. Now the text a
// person's line is written from names only the people they know; everyone else is their look ("a young woman").
// They know someone when they're together, both your companions, acquainted (or more, enemies too), or heard the
// name said near them this session.

var (
	heardNameMu sync.Mutex
	heardName   = map[string]map[string]time.Time{} // listener key -> person key -> when they heard it
)

// knowsNameOf: speaker a knows person b's name.
func knowsNameOf(a, b string) bool {
	if a == "" || b == "" || a == b || a == "player" || b == "player" {
		return true
	}
	// (2.2.11) a name is learned, not picked up by standing near someone or by a few lines: everyone knew
	// everyone's name, because being near or exchanging a line raised familiarity to the point it counted.
	// Now: family, partners and roommates; your companions with each other; real friends (the friend level:
	// time and liking together); and anyone who has heard the name said, or been told it (kept across sessions).
	if bondBetween(a, b) != "" { // (2.2.2) family, partners, roommates
		return true
	}
	if isCompanionID(a) && isCompanionID(b) {
		return true
	}
	if coworkers(a, b) { // people who work together at the same place know each other
		return true
	}
	if questLinked(a, b) { // (2.2.14) the giver and the people their job sends you to know each other
		return true
	}
	if visitCrewmates(a, b) { // (2.2.28) a visitor and the crew they came with
		return true
	}
	switch relationLevel(getRelation(a, b)) {
	case "friend", "close friend", "confidant", "partner":
		return true
	}
	ka, kb := relKey(a), relKey(b)
	heardNameMu.Lock()
	_, ok := heardName[ka][kb]
	heardNameMu.Unlock()
	return ok || nameKnownStored(ka, kb)
}

// noteNPCNamesHeard: someone said a line; the people in earshot learn the names (full or first) said in it of
// the people around. Whoever said the name knew it already.
func noteNPCNamesHeard(speaker, text string) {
	s := currentWorld()
	if s == nil || strings.TrimSpace(text) == "" {
		return
	}
	var said []string // relation keys of the people named
	// (2.2.11) the speaker saying their own name ("I'm Jalen") introduces them to everyone in earshot
	if full, first := nameParts(speaker); full != "" && (nameIn(text, full) || (first != "" && nameIn(text, first))) && selfIntro(text) {
		said = append(said, relKey(speaker))
	}
	// (2.2.35) a first name two people around share says nobody's name: then only the full name counts
	firstN := map[string]int{}
	for _, p := range s.Peds {
		if p.Human && p.ID != speaker {
			if _, first := nameParts(p.ID); first != "" {
				firstN[strings.ToLower(first)]++
			}
		}
	}
	for _, p := range s.Peds {
		if !p.Human || p.ID == speaker {
			continue
		}
		full, first := nameParts(p.ID)
		if full == "" {
			continue
		}
		if nameIn(text, full) || (first != "" && firstN[strings.ToLower(first)] == 1 && nameIn(text, first)) {
			said = append(said, relKey(p.ID))
		}
	}
	if len(said) == 0 {
		return
	}
	heardNameMu.Lock()
	defer heardNameMu.Unlock()
	for _, l := range earshot(s, 8, speaker) {
		lk := relKey(l.ID)
		if heardName[lk] == nil {
			heardName[lk] = map[string]time.Time{}
		}
		for _, k := range said {
			if k != lk {
				heardName[lk][k] = time.Now()
				go setNameKnown(lk, k)                     // (2.2.11) kept
				go noteNameLearned(lk, k, "heard it said") // (2.2.28) with where it came from
			}
		}
	}
}

// nameParts: a person's name and first name from their record ("" when they have none, or a placeholder one).
// Doesn't create a record.
func nameParts(id string) (string, string) {
	npcMu.Lock()
	n := lookup(id)
	name := ""
	if n != nil {
		name = strings.TrimSpace(n.Name)
	}
	npcMu.Unlock()
	if name == "" || name == "someone" || !strings.Contains(name, " ") {
		return name, ""
	}
	first := strings.Fields(name)[0]
	if len(first) < 3 {
		first = ""
	}
	return name, first
}

func nameIn(text, name string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(text)
}

// npcNameMasker: a function that rewrites text for speaker: the names of the people around (and of the given
// actors) that speaker doesn't know become how they look. Built once per prompt.
func npcNameMasker(s *Snapshot, speaker string, actors ...string) func(string) string {
	return npcNameMaskerX(s, speaker, nil, actors...)
}

// npcNameMaskerX: npcNameMasker, leaving the names in skip as they are.
func npcNameMaskerX(s *Snapshot, speaker string, skip map[string]bool, actors ...string) func(string) string {
	if s == nil || speaker == "" || speaker == "player" {
		return func(t string) string { return t }
	}
	type rep struct {
		re  *regexp.Regexp
		out string
	}
	var reps []rep
	keep := map[string]bool{} // first names someone they know also has: those stay
	_, own := nameParts(speaker)
	keep[own] = true
	ids := map[string]bool{}
	sx, sy := s.Player.X, s.Player.Y
	if p, ok := s.ped(speaker); ok {
		sx, sy = p.X, p.Y
	}
	for _, p := range s.Peds {
		if p.Human && p.ID != speaker && math.Hypot(p.X-sx, p.Y-sy) < 150 {
			ids[p.ID] = true
		}
	}
	for _, a := range actors {
		if a != "" && a != "player" && a != speaker {
			ids[a] = true
		}
	}
	type who struct{ id, full, first string }
	var unknown []who
	for id := range ids {
		if skip[id] {
			continue
		}
		full, first := nameParts(id)
		if full == "" {
			continue
		}
		if knowsNameOf(speaker, id) {
			keep[first] = true
			continue
		}
		unknown = append(unknown, who{id, full, first})
	}
	if len(unknown) == 0 {
		return func(t string) string { return t }
	}
	used := map[string]int{}
	for _, u := range unknown {
		look := "someone"
		if p, ok := s.ped(u.id); ok {
			look = lookOf(p)
		}
		used[look]++
		if used[look] > 1 {
			look += " (another one)"
		}
		pat := `\b` + regexp.QuoteMeta(u.full) + `\b`
		if u.first != "" && !keep[u.first] {
			pat += `|\b` + regexp.QuoteMeta(u.first) + `\b`
		}
		reps = append(reps, rep{regexp.MustCompile(pat), look})
	}
	return func(t string) string {
		for _, r := range reps {
			t = r.re.ReplaceAllString(t, r.out)
		}
		return t
	}
}

// maskOutsideQuotes: mask, leaving what's inside double quotes (words someone said, and so heard) as it is.
func maskOutsideQuotes(t string, mask func(string) string) string {
	parts := strings.Split(t, "\"")
	for i := 0; i < len(parts); i += 2 {
		parts[i] = mask(parts[i])
	}
	return strings.Join(parts, "\"")
}

// maskSpeakerLabels: in "[ago] Name (to Name): words" lines, only the labels: the words were heard.
func maskSpeakerLabels(t string, mask func(string) string) string {
	lines := strings.Split(t, "\n")
	for i, l := range lines {
		if j := strings.Index(l, ": "); j > 0 {
			lines[i] = mask(l[:j]) + l[j:]
		}
	}
	return strings.Join(lines, "\n")
}

// maskNPCNamesIn: the masker applied to the prompt fields that carry what happened and what was said.
func maskNPCNamesIn(data map[string]any, mask func(string) string, keys ...string) {
	for _, k := range keys {
		switch v := data[k].(type) {
		case string:
			data[k] = mask(v)
		case []string:
			cp := make([]string, len(v))
			for i := range v {
				cp[i] = mask(v[i])
			}
			data[k] = cp
		}
	}
}

// eventPresenceNote (2.1.29): who the recent events were about, and where they are now from the speaker: next to
// them (they hear every word: talk TO them), in earshot, or far enough to talk about them.
func eventPresenceNote(s *Snapshot, speaker string, evs []Event, mask func(string) string) string {
	if s == nil {
		return ""
	}
	self, ok := s.ped(speaker)
	if !ok {
		return ""
	}
	seen := map[string]bool{}
	var lines []string
	for _, e := range evs {
		if time.Since(e.Time) > 3*time.Minute {
			continue
		}
		for _, a := range append(append([]string{}, e.Actors...), e.Originator, e.Target) {
			if a == "" || a == speaker || seen[a] {
				continue
			}
			seen[a] = true
			var x, y float64
			name := ""
			if a == "player" {
				x, y, name = s.Player.X, s.Player.Y, playerName()
			} else if p, ok := s.ped(a); ok && !p.Dead {
				x, y = p.X, p.Y
				name = npcName(a)
				if !knowsNameOf(speaker, a) {
					name = lookOf(p)
				}
			} else {
				continue
			}
			d := math.Hypot(x-self.X, y-self.Y)
			switch {
			case d <= 8:
				lines = append(lines, name+" is right here, a few steps from you, and hears every word: if you speak about what they did, speak TO them (\"hey, stop that!\", \"what's your problem?\"), never about them as if they weren't there")
			case d <= 20:
				lines = append(lines, name+" is close enough to hear you if you raise your voice: talk to them, or keep it low and careful")
			default:
				lines = append(lines, name+" is far off now and can't hear you: you can talk about them")
			}
			if len(lines) >= 4 {
				break
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	out := "Where the people in what just happened are now: " + strings.Join(lines, "; ") + "."
	if mask != nil {
		out = mask(out)
	}
	return out
}

// reactEventText (2.1.29): the event a witness reacts to, with the names they don't know as looks, and where the
// people in it are now (right here: say it to them).
func reactEventText(s *Snapshot, speaker, text string) string {
	var evs []Event
	var actors []string
	for _, e := range recentEvents(speaker, 6) {
		if e.Text == text {
			evs = append(evs, e)
			actors = append(actors, e.Actors...)
		}
	}
	mask := npcNameMasker(s, speaker, actors...)
	out := mask(text)
	if note := eventPresenceNote(s, speaker, evs, mask); note != "" {
		out += "\n" + note
	}
	return out
}

// pronounNote (2.1.32): he or she for the player and the people in this prompt (around, in recent events, in
// the talk), so nobody gets the other one. Names the speaker doesn't know are given by look instead.
func pronounNote(s *Snapshot, speaker string, actors []string, mask func(string) string) string {
	if s == nil {
		return ""
	}
	pr := func(male bool) string {
		if male {
			return "he/him"
		}
		return "she/her"
	}
	seen := map[string]bool{speaker: true}
	var l []string
	l = append(l, playerName()+" (the player): "+pr(s.Player.Male))
	add := func(id string) {
		if id == "" || id == "player" || seen[id] || len(l) >= 10 {
			return
		}
		seen[id] = true
		name := ""
		male := false
		if p, ok := s.ped(id); ok {
			if !p.Human {
				return
			}
			male = p.Male
			name = npcName(id)
			if !knowsNameOf(speaker, id) || name == "" || name == "someone" {
				name = lookOf(p)
			}
		} else {
			n := npcSnapshot(id)
			if n.Key == "" || n.Name == "" {
				return
			}
			name, male = n.Name, n.Male
		}
		l = append(l, name+": "+pr(male))
	}
	if self, ok := s.ped(speaker); ok {
		for _, p := range s.Peds {
			if p.Human && !p.Dead && math.Hypot(p.X-self.X, p.Y-self.Y) < 25 {
				add(p.ID)
			}
		}
	}
	for _, a := range actors {
		add(a)
	}
	out := "Pronouns (use exactly these, never the other one): " + strings.Join(l, "; ") + "."
	if mask != nil {
		out = mask(out)
	}
	return out
}

// maskUnknownNames (2.1.94): the last check on a line someone is about to say: the full name of anyone they don't
// know (never met, never with them, never heard it said near them) becomes "that woman" / "that guy". Lorenzo,
// 21:14: "Renee Pierce layin' on that horn": a companion you'd dismissed, someone he'd never met. Masking the
// prompts left gaps (the scene's topic, people who'd driven off): the line itself is checked now.
func maskUnknownNames(speaker, text string) string {
	return naturalizeUnknownReferences(speaker, "", text)
}

// naturalizeUnknownReferences (2.2.35): maskUnknownNames, aware of who the line is said to. Someone they don't know
// by name who is the one they're talking TO isn't called "that woman" to their face: a name used to address them
// is dropped ("Hey Tiana, ..." → "Hey, ...", "..., Tiana?" → "...?"), and anywhere else in the line it becomes
// "you". Talking ABOUT someone they don't know: a description ("that guy", "that woman") as before.
func naturalizeUnknownReferences(speaker, recipient, text string) string {
	return naturalizeRefs(speaker, recipient, text, false)
}

// maskUnknownNamesQuiet (2.2.40): the same for a memory's record of an event (nothing written to the log: it ran
// for everyone who saw anything, and filled the log with hundreds of lines a second)
func maskUnknownNamesQuiet(observer, text string) string {
	return naturalizeRefs(observer, "", text, true)
}

// npcsNamedIn (2.2.40): the people whose first name is in the text, newest seen first (read in place: the whole
// store isn't copied for every line any more).
func npcsNamedIn(text string) []NPC {
	npcMu.Lock()
	var out []NPC
	for _, n := range npcs {
		if f := strings.Fields(n.Name); len(f) > 0 && len(f[0]) >= 3 && strings.Contains(text, f[0]) {
			out = append(out, *n)
		}
	}
	npcMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}

func naturalizeRefs(speaker, recipient, text string, quiet bool) string {
	if speaker == "" || speaker == "player" || strings.TrimSpace(text) == "" {
		return text
	}
	sk := relKey(speaker)
	// (2.2.19) names that are never masked: their OWN name (every part of it: "Josette doesn't know Josette" was
	// someone else's record with the same first name), the player's name (other people named Jason), the name of
	// whoever they're talking about by right (anyone with that name they know), and words that are part of a
	// place's name ("Rico" from Rico's).
	keep := map[string]bool{}
	addParts := func(name string) {
		for _, w := range strings.Fields(name) {
			keep[strings.ToLower(strings.Trim(w, ".,'\""))] = true
		}
	}
	self := npcSnapshot(speaker)
	addParts(self.Name)
	addParts(self.First + " " + self.Last + " " + self.Nickname)
	addParts(playerName())
	// only the people whose first name is in the line at all (checking everyone ViceNet knows, every line, was slow)
	cands := npcsNamedIn(text)
	if len(cands) == 0 {
		return text
	}
	for _, n := range cands {
		if n.Key != sk && (knowsNameOf(speaker, firstNonEmpty(n.ID, n.Key)) || knowsNameOf(speaker, n.Key)) {
			addParts(n.Name) // someone they know has this name: it stays (they may mean them)
		}
	}
	w := currentWorld()
	for _, n := range cands {
		name := strings.TrimSpace(n.Name)
		if name == "" || n.Key == sk || (n.ID != "" && n.ID == speaker) {
			continue
		}
		parts := strings.Fields(name)
		if keep[strings.ToLower(parts[0])] && (len(parts) == 1 || !nameIn(text, name)) {
			continue
		}
		if !strings.Contains(name, " ") {
			// a one-word name: only someone actually around now (within 60 m) or seen in the last 10 minutes,
			// said as a name, and not a word of a place's name
			if len(name) < 3 || !regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`).MatchString(text) || placeWord(name) {
				continue
			}
			near := time.Since(n.LastSeen) < 10*time.Minute
			if w != nil && n.ID != "" {
				if p, ok := w.ped(n.ID); ok && w.distToPlayer(p) < 60 {
					near = true
				}
			}
			if !near {
				continue
			}
		} else if !nameIn(text, name) {
			continue
		}
		id := firstNonEmpty(n.ID, n.Key)
		if knowsNameOf(speaker, id) || knowsNameOf(speaker, n.Key) {
			continue
		}
		who := "that guy"
		if !n.Male {
			who = "that woman"
		}
		pat := `\b` + regexp.QuoteMeta(name) + `\b`
		if recipient != "" && (n.ID == recipient || n.Key == relKey(recipient)) {
			text = addressedNameOut(text, name)
			if quiet {
				continue
			}
			docWrite("guardrail", fmt.Sprintf("%s doesn't know the name of %s, who they're talking to: the name was left out", npcName(speaker), name))
			continue
		}
		text = regexp.MustCompile(pat).ReplaceAllString(text, who)
		if !quiet {
			docWrite("guardrail", fmt.Sprintf("%s doesn't know %s: their name in the line became %q", npcName(speaker), name, who))
		}
	}
	return text
}

// addressedNameOut: the name of the person spoken to, out of the line: as a vocative it goes ("Hey Tiana," →
// "Hey,", "Tiana, come on" → "Come on", "you okay, Tiana?" → "you okay?"); anywhere else it's "you".
func addressedNameOut(text, name string) string {
	q := regexp.QuoteMeta(name)
	text = regexp.MustCompile(`(?i)\b(hey|yo|oh|look|listen|okay|ok|well|come on|man|girl)\s+`+q+`\b`).ReplaceAllString(text, "$1")
	text = regexp.MustCompile(`,\s*`+q+`\b`).ReplaceAllString(text, "")
	if m := regexp.MustCompile(`^(\W*)` + q + `\b[,!]?\s*(\S)`).FindStringSubmatchIndex(text); m != nil {
		text = text[m[2]:m[3]] + strings.ToUpper(text[m[4]:m[5]]) + text[m[5]:]
	}
	text = regexp.MustCompile(`\b`+q+`'s\b`).ReplaceAllString(text, "your")
	for v, y := range map[string]string{"is": "are", "was": "were", "has": "have", "does": "do", "doesn't": "don't", "isn't": "aren't", "wasn't": "weren't"} {
		text = regexp.MustCompile(`\b`+q+`\s+`+regexp.QuoteMeta(v)+`\b`).ReplaceAllString(text, "you "+y)
	}
	text = regexp.MustCompile(`\b`+q+`\b`).ReplaceAllString(text, "you")
	return text
}

var (
	placeWordsMu sync.Mutex
	placeWords   map[string]bool
)

// placeWord (2.2.19): the word is part of a place's name (Rico's, Lârss...): not a person's name to hide.
func placeWord(w string) bool {
	placeWordsMu.Lock()
	defer placeWordsMu.Unlock()
	if placeWords == nil {
		placeWords = map[string]bool{}
		for _, p := range places {
			for _, x := range strings.Fields(p.Name) {
				x = strings.ToLower(strings.TrimSuffix(strings.Trim(x, ".,()-"), "'s"))
				if len(x) >= 3 {
					placeWords[x] = true
				}
			}
		}
	}
	return placeWords[strings.ToLower(strings.TrimSuffix(w, "'s"))]
}

var selfIntroRe = regexp.MustCompile(`(?i)\b(i'?m|i am|my name'?s|my name is|call me|name'?s|this is)\b`)

// selfIntro (2.2.11): a line that introduces the speaker ("I'm Jalen", "name's Jalen").
func selfIntro(text string) bool { return selfIntroRe.MatchString(text) }

// coworkers (2.2.11): both work for the player at the same place.
func coworkers(a, b string) bool {
	ea, ok1 := employeeByKey(relKey(a))
	eb, ok2 := employeeByKey(relKey(b))
	return ok1 && ok2 && ea.Status == "active" && eb.Status == "active" && strings.EqualFold(ea.WorkName, eb.WorkName)
}

// questLinked (2.2.14): one gave a running (or offered) job and the other is a person in it.
func questLinked(a, b string) bool {
	va, vb := strings.TrimPrefix(relKey(a), "vn:"), strings.TrimPrefix(relKey(b), "vn:")
	if !strings.HasPrefix(va, "vn-") || !strings.HasPrefix(vb, "vn-") {
		return false
	}
	// never waits on the quest lock (a line can be checked from inside a quest's own step): busy = not linked
	if !questMu.TryLock() {
		return false
	}
	defer questMu.Unlock()
	for _, q := range questsSortedLocked() {
		if q.Status != QInProgress && q.Status != QPending && q.Status != QAccepted {
			continue
		}
		in := func(v string) bool {
			if q.GiverID == v {
				return true
			}
			for _, o := range q.Objectives {
				if o != nil && (pStr(o, "actorId") == v || pStr(o, "otherId") == v) {
					return true
				}
			}
			return false
		}
		if (q.GiverID == va && in(vb)) || (q.GiverID == vb && in(va)) {
			return true
		}
	}
	return false
}
