package main

import (
	"regexp"
	"strings"
	"time"
)

// Diaries (1.23, like SkyrimNet): people who've lived through something since their last entry write about it
// in their own diary, in their own words, with the Diary Generation role. Entries are kept on their record
// (the NPC page shows them), stored as memories (so what they wrote colours what they say), and announced as
// a diary_entry_created event for triggers.

type DiaryEntry struct {
	Time     time.Time `json:"time"`
	GameTime string    `json:"game_time,omitempty"`
	Text     string    `json:"text"`
}

func diaryRole() string {
	if roleUsable("DiaryGeneration") {
		return "DiaryGeneration"
	}
	return "memory"
}

// intelRole (2.2.38): the IntelEngine role when it can be used (a key for its provider), else the dialogue model
// (as before 2.2.38).
func intelRole() string {
	if roleUsable("IntelEngine") {
		return "IntelEngine"
	}
	return "default"
}

func translatorRole() string {
	switch {
	case roleUsable("UniversalTranslator"):
		return "UniversalTranslator"
	case roleUsable("meta"):
		return "meta"
	}
	return "default"
}

func addDiary(id, text string) {
	gt := ""
	if t, ok := gameNowT(); ok {
		gt = t.Format("Mon Jan 2, 3:04 PM")
	}
	withNPC(id, func(n *NPC) {
		n.Diary = append(n.Diary, DiaryEntry{Time: time.Now(), GameTime: gt, Text: text})
		if len(n.Diary) > 60 {
			n.Diary = n.Diary[len(n.Diary)-60:]
		}
	})
}

// runDiaries (2.2.38): someone writes an entry only when something meaningful happened to them since their last
// one (deterministic: no AI call to decide), at most once per diary interval; a significant event (a death, a
// fight, a quest, a gift, a job, being hurt) makes them eligible sooner (after a third of the interval, at
// least 10 minutes). Several new things go into one entry. Nothing new: no entry, no call.
func runDiaries() {
	for {
		time.Sleep(90 * time.Second)
		c := C()
		if !c.Diaries || !gameActive() {
			continue
		}
		every := time.Duration(c.DiaryMinutes) * time.Minute
		if every < 5*time.Minute {
			every = 5 * time.Minute
		}
		type cand struct {
			n      NPC
			weight float64
		}
		var best *cand
		for _, n := range allNPCs() {
			if n.Police || isAnimalModel(n.ModelName) || n.Deceased || n.Key == "" {
				continue
			}
			last := time.Time{}
			if len(n.Diary) > 0 {
				last = n.Diary[len(n.Diary)-1].Time
			}
			sig, w, urgent := diaryNews(n)
			if len(sig) == 0 {
				continue
			}
			wait := every
			if urgent {
				wait = max(every/3, 10*time.Minute)
			}
			if time.Since(last) < wait || w < 1.2 {
				continue
			}
			if n.Persistent || n.Following || n.Guard {
				w += 0.5
			}
			if best == nil || w > best.weight {
				best = &cand{n, w}
			}
		}
		if best == nil {
			continue
		}
		go diaryFor(best.n)
	}
}

// diaryMeaningful: memory tags / sources / words that make a day worth writing about.
var diaryTagRe = regexp.MustCompile(`(?i)\b(died|dead|killed|shot|fight|fought|attack|hurt|bleed|hospital|arrest|cops|quest|job|hired|fired|paid|money|gift|gave me|bought me|kissed|date|love|broke up|argued|betray|trust|promise|scared|afraid|threat|robbed|stole|wedding|funeral|birthday|moved|new home|business|deal|first time|never forget)\b`)

// diaryNews: the significant memories since their last processed one (never re-sent), how much they weigh, and
// whether one of them is the kind that can't wait (a death, a fight, being hurt).
func diaryNews(n NPC) (sig []Memory, weight float64, urgent bool) {
	for _, m := range memoriesOf(n.Key) {
		if m.ID <= n.DiaryUpTo || m.Source == "diary" || m.Source == "thought" {
			continue
		}
		tag := strings.Join(m.Tags, " ")
		strong := diaryTagRe.MatchString(m.Content + " " + tag)
		if m.Importance < 0.6 && !strong {
			continue // routine: walking around, greetings, the weather
		}
		w := m.Importance
		if strong {
			w += 0.4
		}
		if regexp.MustCompile(`(?i)\b(died|dead|killed|shot|hurt|hospital|attack|fight)\b`).MatchString(m.Content) {
			urgent = true
		}
		sig = append(sig, m)
		weight += w
	}
	return sig, weight, urgent
}

// diaryFor: one entry from what's new (incremental: only memories after the last one covered), their previous
// entry, and the relevant part of who they are; in the same call, any lasting change it showed (mood, opinion,
// goal). Nothing new: skipped.
func diaryFor(n NPC) {
	sig, _, _ := diaryNews(n)
	if len(sig) == 0 {
		return
	}
	if len(sig) > 8 {
		sig = sig[len(sig)-8:]
	}
	var lines []string
	upto := n.DiaryUpTo
	for _, m := range sig {
		lines = append(lines, "- "+m.Content+" ("+firstNonEmpty(m.GameTime, m.Time.Format("Jan 2 3:04 PM"))+")")
		if m.ID > upto {
			upto = m.ID
		}
	}
	prev := ""
	if len(n.Diary) > 0 {
		prev = truncate(n.Diary[len(n.Diary)-1].Text, 500)
	}
	situation := "What happened since their last entry (their own memories):\n" + strings.Join(lines, "\n")
	// (2.2.40) the smaller things kept since (diary notes, no memory of their own): background for the entry
	notes := diaryNotesOf(n.Key)
	if len(notes) > 0 {
		var nl []string
		for _, x := range notes {
			nl = append(nl, "- "+truncate(x.Text, 200))
		}
		situation += "\n\nSmaller things since then (only if they fit; don't make more of them than they were):\n" + strings.Join(nl, "\n")
	}
	notesUpTo := time.Now()
	waitPlayerFirst(30 * time.Second) // (2.2.40) never alongside a reply to the player
	if prev != "" {
		situation += "\n\nTheir last entry (don't repeat it; carry on from it):\n" + prev
	}
	id := n.ID
	if id == "" {
		id = n.Key
	}
	if _, err := writeDiary(id, situation); err != nil {
		logf("diary for %s: %v", n.Name, err)
		return
	}
	withNPC(n.Key, func(x *NPC) {
		if upto > x.DiaryUpTo {
			x.DiaryUpTo = upto
		}
	})
	clearDiaryNotes(n.Key, notesUpTo)
}

// (2.2.38) refreshPublic is retired: it was a second AI call after every diary entry to rewrite the public profile.
// A diary entry now returns, in the same reply, a short MOOD line when their mood really changed (applied to what
// people can see on their face), and OPINION / GOAL lines when those changed (kept as memories); factual things
// (age, job, looks, clothes) come from their records and the game, never from the model.

var diaryFieldRe = regexp.MustCompile(`(?im)^\s*(MOOD|OPINION|GOAL)\s*:\s*(.+)$`)

// splitDiaryReply: the entry, and the optional MOOD / OPINION / GOAL lines after it.
func splitDiaryReply(out string) (entry, mood, opinion, goal string) {
	for _, m := range diaryFieldRe.FindAllStringSubmatch(out, -1) {
		v := strings.TrimSpace(m[2])
		if strings.EqualFold(v, "none") || strings.EqualFold(v, "unchanged") || v == "-" {
			v = ""
		}
		switch strings.ToUpper(m[1]) {
		case "MOOD":
			mood = v
		case "OPINION":
			opinion = v
		case "GOAL":
			goal = v
		}
	}
	entry = strings.TrimSpace(diaryFieldRe.ReplaceAllString(out, ""))
	return
}

// applyDiaryChanges: the validated changes go to the systems that own them (no extra call).
func applyDiaryChanges(id, mood, opinion, goal string) {
	n := npcSnapshot(id)
	if n.Key == "" {
		return
	}
	if mood != "" && len(mood) <= 60 {
		withNPC(n.Key, func(x *NPC) {
			if x.Bio != nil && x.Bio.Public != nil {
				x.Bio.Public.FaceMood = mood
			} else if x.Quick != nil && x.Quick.Public != nil {
				x.Quick.Public.FaceMood = mood
			}
		})
	}
	if opinion != "" && len(opinion) <= 200 {
		storeMemory(id, opinion, MemoryOpts{Importance: 0.65, Emotion: "reflective", Tags: []string{"diary", "opinion"}, Source: "diary"})
	}
	if goal != "" && len(goal) <= 200 {
		storeMemory(id, "What I want now: "+goal, MemoryOpts{Importance: 0.65, Emotion: "determined", Tags: []string{"diary", "goal"}, Source: "diary"})
	}
}

// compactWhere: one line of when and where (for background prompts that don't need the world report).
func compactWhere() string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	return clockText(s) + ", " + describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
}
