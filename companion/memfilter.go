package main

// (2.2.40) Memory eligibility: what may become a long-term memory is decided here, deterministically, before
// anything goes to the memory writer (no AI call to decide). Every event gets an importance from 0 to 10 for each
// person who was there (who did or said it, who it was done or said to, who saw or overheard it):
//
//	0     ignored for memory (greetings, thanks, standing near someone, schedules, arrivals, weather, traffic)
//	1-2   short-term only (ordinary talk, minor requests): it stays in their conversation history, nothing more
//	3-4   kept as a diary note: used when they next write a diary entry, no memory call of its own
//	5-7   a memory (an important conversation, a gift, a job, a fight)
//	8-10  a memory first (a death, a quest's outcome, an explicit "remember this")
//
// The lowest tier that fits is used, and being the player doesn't raise it. Overheard talk counts three tiers
// lower than for the people in it; witnessed violence and danger count in full. Someone who only saw or heard
// something gets the plain record of it (the attribution system's rendering) as their memory, without a memory
// call; only the people it happened to get a written memory. Thresholds: Settings → Memory.

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// memTypeImportance: an event type's importance for the people in it ("" types not listed: 1).
var memTypeImportance = map[string]int{
	// ignored: routine
	"npc_schedule_changed": 0, "mood_change": 0, "npc_arrived": 0, "standing_close": 0, "npc_left_for_work": 0,
	"npc_arrived_at_work": 0, "npc_left_home": 0, "npc_arrived_home": 0, "package_apply": 0, "package_remove": 0,
	"locomotion_started": 0, "locomotion_completed": 0, "locomotion_failed": 0, "locomotion_suspended": 0,
	"locomotion_recovery_started": 0, "locomotion_cancelled": 0, "activity_participant_added": 0,
	"activity_interrupted": 0, "activity_resumed": 0, "activity_updated": 0, "activity_recognized": 0,
	"weapon_holstered": 0, "weapon_away": 0, "left_vehicle": 0, "entered_vehicle": 0, "player_movement": 0,
	"started_running": 0, "player_entered_vehicle": 0, "player_left_vehicle": 0, "player_destination": 0,
	"location_change": 0, "district_change": 0, "area_change": 0, "county_change": 0, "walked_outside": 0,
	"walked_inside": 0, "weather_change": 0, "world_horn": 0, "siren_passing": 0, "ran_red_light": 0,
	"world_speeding": 0, "world_burnout": 0, "world_player_burnout": 0, "npc_persisted": 0, "npc_respawned": 0,
	"npc_keeps_crashing": 0, "player_building": 0, "arrived_at": 0, "npc_intent_delivered": 0,
	"hotcofvie_actor_selected": 0, "quest_generated": 0, "player_looked_at": 0, "looked_at": 0, "idle": 0,
	"traffic": 0, "player_switched": 0, "game_script_started": 0, "vanilla_line": 0,
	// short-term only
	"activity_completed": 1, "player_activity": 1, "laying_low": 1, "npc_visit_arrived": 1, "follower_changed": 1,
	"npc_flee_changed": 1, "npc_drunkness": 1, "outfit_changed": 1, "hotcofvie_outfit_changed": 1,
	"car_refueled": 1, "player_put_down": 1, "player_picked_up": 1, "player_trunk": 1, "paired_anim": 1,
	"ride_arrived": 2, "car_repaired": 2, "car_resprayed": 2, "went_swimming": 2, "fell": 2, "revealing_outfit": 2,
	"player_threw": 2, "player_bought": 2, "hand_hold_end": 2, "hotcofvie_scene_started": 2,
	// diary notes
	"panic": 3, "threat_response": 3, "weapon_drawn": 3, "weapon_out": 3, "player_weapon": 3, "wanted_lost": 3,
	"quest_objective_started": 3, "director_story": 3, "direct_narration": 3, "npc_shout": 3, "action": 3,
	"world_car_crash": 4, "world_player_crash": 4, "wanted_level_changed": 4, "player_hurt": 4, "quest_expired": 4,
	"business_event_called": 4, "friend_arrived": 4, "phone_message": 4, "mod_event": 4, "persistent_generic": 4,
	// memories
	"fight": 6, "assault": 6, "knockdown": 5, "downed": 6, "gunfire": 6, "gunfire_silenced": 6, "explosion": 7,
	"robbery": 7, "car_hit": 5, "world_ped_hit_by_car": 6, "world_player_big_crash": 5, "world_player_hit_ped": 6,
	"world_rollover": 5, "world_vehicle_fire": 5, "world_player_vehicle_fire": 5, "world_player_in_their_car": 6,
	"aim_at": 6, "weapon_threat": 6, "police_called": 5, "player_wasted": 6, "player_pulled_out": 6,
	"player_antagonized": 5, "npc_name_learned": 6, "shared_experience_created": 5, "relationship_changed": 5,
	"item_given": 6, "item_handed": 6, "gun_given": 6, "gun_received": 6, "money_sent": 6, "quest_offered": 5,
	"quest_accepted": 6, "quest_started": 5, "quest_objective_completed": 5, "quest_abandoned": 6,
	"quest_transaction": 6, "employee_hired": 7, "employee_fired": 7, "business_event": 5, "meeting_planned": 6,
	"meeting_started": 5, "hand_hold": 6, "robbed": 7,
	// first
	"death": 8, "npc_death": 8, "quest_completed": 8, "quest_failed": 7, "quest_reward_paid": 7, "betrayal": 9,
}

// memViolence: witnessing these counts in full (seeing a shooting is significant whoever it happened to).
var memViolence = map[string]bool{"fight": true, "assault": true, "knockdown": true, "downed": true, "gunfire": true,
	"gunfire_silenced": true, "explosion": true, "robbery": true, "world_ped_hit_by_car": true,
	"world_player_hit_ped": true, "aim_at": true, "weapon_threat": true, "death": true, "npc_death": true,
	"police_called": true, "player_wasted": true, "car_hit": true}

var memDialogueTypes = map[string]bool{"dialogue": true, "dialogue_player": true, "dialogue_npc": true,
	"dialogue_background": true, "player_said": true}

var (
	// a line that is only a greeting, a goodbye, thanks or an acknowledgement (a few of them in a row too)
	memTrivialWord    = `(hey+|hi+|hello+|yo+|sup|wh?at'?s up|wassup|howdy|hiya|good (morning|afternoon|evening|night|day)|morning|evening|night|bye|goodbye|good ?bye|see (ya|you)( later| around)?|later|take care|peace|thanks( a lot| so much)?|thank you( so much| very much)?|thank u|thx|ty|cheers|appreciate (it|you)|ok|okay|k|sure|yeah|yea|yep|yup|yes|nah|nope|no|cool|alright|all right|right|got it|uh ?huh|mhm|hmm+|oh|ah|aight|bet|word|fine|great|nice|sounds good|no problem|np|you'?re welcome|how are (you|ya)|how'?s it going|how you doing|you good|what'?s good|nothing much|not much)`
	memTrivialAddress = `(man|bro|dude|buddy|there|pal|friend|homie|sir|ma'?am|guys|girl|boss|chief|mate|fam|everyone|y'?all)`
	memTrivialRe      = regexp.MustCompile(`(?i)^\W*(` + memTrivialWord + `(,?\s+` + memTrivialAddress + `)?[\s,.!?…~-]*){1,4}$`)
	memRememberRe     = regexp.MustCompile(`(?i)\b(remember (this|that|me|it)|don'?t (you )?forget|never forget|keep (this|that) in mind|make a note)\b`)
	memNameRe         = regexp.MustCompile(`(?i)\b(my name('?s| is)|i'?m called|call me|they call me|the name'?s|name'?s)\b`)
	memThreatRe       = regexp.MustCompile(`(?i)\b((kill|shoot|hurt|murder|stab|beat|end|find|bury|cut) (you|ya|u|him|her|them)|fuck (you|off)|or else|i swear to god|you'?re dead|snitch|rat(ted)? (me|you) out|betray(ed)?|set (me|you) up|double.?cross)\b`)
	memRomanceRe      = regexp.MustCompile(`(?i)\b(i love you|love you|i like you|(go|going) out with|on a date|a date|kiss(ed)?|marry|girlfriend|boyfriend|my girl|my man)\b`)
	memPromiseRe      = regexp.MustCompile(`(?i)\b(i promise|promise me|i swear|you have my word|it'?s a deal|we have a deal|deal\b|i owe you|you owe me|i'?ll (pay|help|be there|meet|call|get|bring|find|take care)|meet (me|you|up) (at|tomorrow|tonight|later))`)
	memMoneyRe        = regexp.MustCompile(`(?i)(\$\s?\d|\b\d+\s?(bucks|dollars|grand|k)\b|\bmoney\b|\bcash\b|\bpaid\b|\bpay (you|me|him|her|them|back)\b|\bloan\b|\bdebt\b|\bgift\b|\bthis is for you\b|\bgot you something\b)`)
	memPersonalRe     = regexp.MustCompile(`(?i)\b(my (wife|husband|kid|kids|son|daughter|mom|mother|dad|father|brother|sister|family|cousin|uncle|aunt|grandma|grandmother|grandpa|ex|job|boss|home|house|apartment|birthday)|i work (at|for|as|in)|i live (in|at|on|near)|i grew up|i'?m from|i used to|i was born|i got (fired|hired|married|divorced|arrested|shot)|i'?m (pregnant|sick|dying|married|divorced))\b`)
	memJobRe          = regexp.MustCompile(`(?i)\b(hire|hired|you'?re fired|fire you|work for me|job offer|want a job|give you a job|employ)\b`)
	memFavourRe       = regexp.MustCompile(`(?i)\b(favou?r|help me (with|out)|need your help|can you help|do me a)\b`)
)

// lineImportance: how much one spoken line matters on its own (0 greeting .. 9 "remember this").
func lineImportance(line string) (int, string) {
	l := strings.TrimSpace(line)
	switch {
	case l == "":
		return 0, "nothing said"
	case memRememberRe.MatchString(l):
		return 9, "asked to remember something"
	case memThreatRe.MatchString(l):
		return 6, "a threat or betrayal"
	case memRomanceRe.MatchString(l):
		return 6, "romance"
	case memNameRe.MatchString(l):
		return 6, "a name given"
	case memJobRe.MatchString(l):
		return 5, "a job"
	case memPromiseRe.MatchString(l):
		return 5, "a promise or commitment"
	case memMoneyRe.MatchString(l):
		return 5, "money or a gift"
	case memPersonalRe.MatchString(l):
		return 5, "personal information"
	case memFavourRe.MatchString(l):
		return 5, "a favour asked"
	case memTrivialRe.MatchString(l):
		return 0, "a greeting, thanks or acknowledgement"
	}
	return 2, "ordinary talk"
}

// eventLine: the words of a dialogue event.
func eventLine(e Event) string {
	if v, ok := e.Data["dialogue"].(string); ok && v != "" {
		return v
	}
	t := e.Text
	if i := strings.Index(t, ": "); i >= 0 {
		t = t[i+2:]
	}
	return strings.Trim(strings.TrimSpace(t), `"`)
}

// eventImportance: the importance for the people in it (who did it, who it was done to).
func eventImportance(e Event) (int, string) {
	if memDialogueTypes[e.Type] {
		if e.Type == "player_said" { // "Jason says something (to Rafael)": the line itself is its own event
			return 0, "the line itself is recorded as dialogue"
		}
		return lineImportance(eventLine(e))
	}
	imp, ok := memTypeImportance[e.Type]
	why := "routine " + e.Type
	if !ok {
		imp, why = 1, "not a kind that matters on its own ("+e.Type+")"
		if e.Importance >= 4 { // an emitter (a mod) that says it's big
			imp, why = 5, "marked important by "+firstNonEmpty(e.Source, "its sender")
		}
	} else if imp >= 5 {
		why = e.Type
	} else if imp >= 3 {
		why = e.Type + " (a diary note)"
	}
	switch e.Type {
	case "npc_shout", "phone_message": // the words count too
		if li, lw := lineImportance(eventLine(e)); li > imp {
			imp, why = li, lw
		}
	case "action":
		if regexp.MustCompile(`(?i)\b(attack|shot|shoot|kill|stab|punch|rob|gave|give|paid|pay|hire|fire[sd]? (him|her|them)|kiss|hug)`).MatchString(e.Text) {
			imp, why = 5, "a meaningful action"
		}
	}
	return imp, why
}

// observerImportance: the importance for one person who was there, and how they were there.
func observerImportance(e Event, observer string, base int) (int, string) {
	k := memKey(observer)
	part := func(id string) bool {
		return id != "" && (id == observer || (k != "" && memKey(id) == k))
	}
	if part(e.Originator) || part(e.Target) {
		return base, "participant"
	}
	if memViolence[e.Type] {
		return base, "witness"
	}
	if memDialogueTypes[e.Type] {
		return max(0, base-3), "overheard"
	}
	return max(0, base-2), "witness"
}

// ---------------------------------------------------------------- thresholds, diary notes, diagnostics

func memPersistMin() int {
	if v := C().MemPersistImportance; v >= 1 && v <= 10 {
		return v
	}
	return 5
}

func memDiaryMin() int {
	if v := C().MemDiaryImportance; v >= 1 && v <= 10 {
		return min(v, memPersistMin())
	}
	return 3
}

type diaryNote struct {
	Time       time.Time `json:"time"`
	Text       string    `json:"text"`
	Importance int       `json:"importance"`
}

type memDecision struct {
	Time       time.Time `json:"time"`
	EventID    int64     `json:"event_id"`
	Type       string    `json:"type"`
	Text       string    `json:"text"`
	Importance int       `json:"importance"` // the most anyone there got
	Decision   string    `json:"decision"`   // rejected | diary | memory | plain_record | queued
	Reason     string    `json:"reason"`
	Witnesses  int       `json:"witnesses"`
	Accepted   int       `json:"accepted"` // people it was kept for
	Diary      bool      `json:"consolidated_into_diary"`
	LLMCall    bool      `json:"memory_call"`
	Memories   int       `json:"memories"`
}

type memFilterStats struct {
	Generated       int            `json:"memories_generated"`
	PlainRecords    int            `json:"plain_records"`
	Rejected        int            `json:"insignificant_rejected"`
	ObserversCut    int            `json:"observer_entries_rejected"`
	Duplicates      int            `json:"duplicates_prevented"`
	Deferred        int            `json:"deferred_to_diary"`
	CallsAvoided    int            `json:"memory_calls_avoided"`
	Purged          int            `json:"queued_jobs_purged"`
	DiaryNotes      int            `json:"diary_notes"`
	BackgroundWaits int            `json:"background_waits_for_player"`
	RejectedByType  map[string]int `json:"rejected_by_type"`
}

func (s *memFilterStats) byType(t string) {
	if s.RejectedByType == nil {
		s.RejectedByType = map[string]int{}
	}
	if _, ok := s.RejectedByType[t]; ok || len(s.RejectedByType) < 80 {
		s.RejectedByType[t]++
	}
}

var (
	mfMu         sync.Mutex
	mfStats      memFilterStats
	mfLog        []memDecision
	mfIndex      = map[int64]int{} // event id -> position in mfLog
	diaryNoteMap = map[string][]diaryNote{}
)

func mfRecord(d memDecision) {
	mfMu.Lock()
	defer mfMu.Unlock()
	if d.EventID != 0 {
		if i, ok := mfIndex[d.EventID]; ok && i < len(mfLog) && mfLog[i].EventID == d.EventID {
			mfLog[i] = d
			return
		}
	}
	mfLog = append(mfLog, d)
	if len(mfLog) > 300 {
		mfLog = mfLog[len(mfLog)-200:]
		mfIndex = map[int64]int{}
		for i, x := range mfLog {
			if x.EventID != 0 {
				mfIndex[x.EventID] = i
			}
		}
		return
	}
	if d.EventID != 0 {
		mfIndex[d.EventID] = len(mfLog) - 1
	}
}

// mfUpdate: what finally became of an event's entries (a memory call, a plain record, a diary note).
func mfUpdate(ids []int64, f func(d *memDecision)) {
	mfMu.Lock()
	defer mfMu.Unlock()
	for _, id := range ids {
		if i, ok := mfIndex[id]; ok && i < len(mfLog) && mfLog[i].EventID == id {
			f(&mfLog[i])
		}
	}
}

func mfCount(f func(s *memFilterStats)) {
	mfMu.Lock()
	f(&mfStats)
	mfMu.Unlock()
}

// addDiaryNote: a 3-4 thing kept for their next diary entry (at most 12, newest kept; no AI call).
func addDiaryNote(key, text string, imp int) {
	if key == "" || strings.TrimSpace(text) == "" {
		return
	}
	mfMu.Lock()
	l := diaryNoteMap[key]
	for _, x := range l {
		if x.Text == text {
			mfMu.Unlock()
			return
		}
	}
	l = append(l, diaryNote{Time: time.Now(), Text: text, Importance: imp})
	if len(l) > 12 {
		l = l[len(l)-12:]
	}
	diaryNoteMap[key] = l
	mfStats.DiaryNotes++
	mfMu.Unlock()
}

// takeDiaryNotes: the notes for an entry being written (they're used once).
func diaryNotesOf(key string) []diaryNote {
	mfMu.Lock()
	defer mfMu.Unlock()
	return append([]diaryNote(nil), diaryNoteMap[key]...)
}

func clearDiaryNotes(key string, upTo time.Time) {
	mfMu.Lock()
	defer mfMu.Unlock()
	var keep []diaryNote
	for _, x := range diaryNoteMap[key] {
		if x.Time.After(upTo) {
			keep = append(keep, x)
		}
	}
	diaryNoteMap[key] = keep
}

// segmentVerdict: what a closed stretch of observations becomes. "memory" (the memory writer), "plain" (the
// plain record, no call: they only saw or heard it), "diary" (notes only) or "drop".
func segmentVerdict(obs []Observation) (string, int) {
	top, participant := 0, false
	for _, o := range obs {
		if o.Importance > top {
			top = o.Importance
		}
		if o.Importance >= memPersistMin() && o.Role == "participant" {
			participant = true
		}
	}
	switch {
	case top >= memPersistMin() && participant:
		return "memory", top
	case top >= memPersistMin():
		return "plain", top
	case top >= memDiaryMin():
		return "diary", top
	}
	return "drop", top
}

// segmentEvents: the event ids in a stretch.
func segmentEvents(obs []Observation) []int64 {
	var out []int64
	for _, o := range obs {
		if o.EventID != 0 {
			out = append(out, o.EventID)
		}
	}
	return out
}

// alreadyRemembered: the events this person already has a memory of (the same event never makes two).
func alreadyRemembered(key string) map[int64]bool {
	memMu.Lock()
	defer memMu.Unlock()
	out := map[int64]bool{}
	for _, m := range memories[key] {
		for _, id := range m.Events {
			out[id] = true
		}
	}
	return out
}

// worthKeeping: the observations of a stretch that matter (diary-note tier and up), the ones already remembered
// left out.
func worthKeeping(key string, obs []Observation) []Observation {
	had := alreadyRemembered(key)
	var out []Observation
	dup := 0
	for _, o := range obs {
		if o.Type == "thought" {
			out = append(out, o) // a private thought rides along with what's kept (it never makes one alone)
			continue
		}
		if o.Importance < memDiaryMin() {
			continue
		}
		if o.EventID != 0 && had[o.EventID] {
			dup++
			continue
		}
		out = append(out, o)
	}
	if dup > 0 {
		mfCount(func(s *memFilterStats) { s.Duplicates += dup })
	}
	return out
}

// ---------------------------------------------------------------- the player first

// playerReplyPending: someone is answering the player right now (or about to).
func playerReplyPending() bool { return p0Active.Load() > 0 || holdingForReply() }

// waitPlayerFirst: background AI work (memories, diaries, bios of people nobody's talking to) waits while a reply
// to the player is being made, up to max; it never starts a call alongside one.
func waitPlayerFirst(max time.Duration) {
	if !playerReplyPending() {
		return
	}
	mfCount(func(s *memFilterStats) { s.BackgroundWaits++ })
	for t0 := time.Now(); playerReplyPending() && time.Since(t0) < max; {
		time.Sleep(150 * time.Millisecond)
	}
}

// ---------------------------------------------------------------- cleanup of old memories (opt-in, dry run first)

var memCleanupRe = regexp.MustCompile(`(?i)\b(said|says|saying|told me|went) ['"“]?(hey|hi|hello|yo|sup|what'?s up|good (morning|evening|night)|thanks|thank you|bye)\b|\bgreeted me\b|\bsaid hello\b|\bsaid hi\b|\bjust stood there\b|\bnothing came of it\b|\bdidn'?t follow up\b`)

// cleanupCandidates: old segment memories that only record a greeting or nothing happening (low importance, no
// significant word). Never diary entries, manual or API memories.
func cleanupCandidates() []Memory {
	memMu.Lock()
	defer memMu.Unlock()
	var out []Memory
	for _, l := range memories {
		for _, m := range l {
			if m.Source != "segment" || m.Invalid != "" || m.Importance > 0.5 {
				continue
			}
			if diaryTagRe.MatchString(m.Content+" "+strings.Join(m.Tags, " ")) || !memCleanupRe.MatchString(m.Content) {
				continue
			}
			c := *m
			c.Embedding = nil
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

const memCleanupMark = "cleanup: only a greeting or nothing happening"

// applyCleanup: marks them unused (kept on file, restorable), or restores the ones it marked.
func applyCleanup(restore bool) int {
	ids := map[int64]bool{}
	if !restore {
		for _, m := range cleanupCandidates() {
			ids[m.ID] = true
		}
	}
	n := 0
	memMu.Lock()
	for _, l := range memories {
		for _, m := range l {
			if restore && m.Invalid == memCleanupMark {
				m.Invalid = ""
				n++
			} else if !restore && ids[m.ID] {
				m.Invalid = memCleanupMark
				n++
			}
		}
	}
	if n > 0 {
		memDirty = true
	}
	memMu.Unlock()
	return n
}

func webMemFilter(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/memory/eligibility", func(w http.ResponseWriter, r *http.Request) {
		mfMu.Lock()
		st := mfStats
		st.RejectedByType = map[string]int{}
		for k, v := range mfStats.RejectedByType {
			st.RejectedByType[k] = v
		}
		log := append([]memDecision(nil), mfLog...)
		notes := 0
		for _, l := range diaryNoteMap {
			notes += len(l)
		}
		mfMu.Unlock()
		memMu.Lock()
		seg := segStats
		pend := 0
		for _, o := range pending {
			pend += len(o)
		}
		memMu.Unlock()
		lim := 100
		if len(log) > lim {
			log = log[len(log)-lim:]
		}
		for i, j := 0, len(log)-1; i < j; i, j = i+1, j-1 {
			log[i], log[j] = log[j], log[i]
		}
		writeJSON(w, map[string]any{"stats": st, "segments": seg, "pending_observations": pend, "diary_notes_waiting": notes,
			"thresholds": map[string]int{"memory": memPersistMin(), "diary_note": memDiaryMin()}, "recent": log,
			"player_reply_pending": playerReplyPending()})
	})
	// GET: the dry run (what would be set aside); POST {"apply":true} marks them unused, {"restore":true} undoes it
	mux.HandleFunc("/api/v1/memory/cleanup", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var b struct {
				Apply   bool `json:"apply"`
				Restore bool `json:"restore"`
			}
			_ = readJSON(r, &b)
			switch {
			case b.Restore:
				writeJSON(w, map[string]any{"restored": applyCleanup(true)})
			case b.Apply:
				writeJSON(w, map[string]any{"set_aside": applyCleanup(false)})
			default:
				http.Error(w, "apply or restore", 400)
			}
			return
		}
		c := cleanupCandidates()
		type row struct {
			ID      int64     `json:"id"`
			Who     string    `json:"who"`
			Time    time.Time `json:"time"`
			Content string    `json:"content"`
		}
		var rows []row
		for _, m := range c {
			rows = append(rows, row{m.ID, m.ActorName, m.Time, truncate(m.Content, 200)})
		}
		writeJSON(w, map[string]any{"dry_run": true, "count": len(rows), "memories": rows})
	})
}
