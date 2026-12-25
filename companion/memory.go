package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Memory, following SkyrimNet's memory walkthrough:
//   1. Every event an NPC takes part in or perceives (lines said and heard, actions, events around them)
//      goes into that NPC's observation log.
//   2. The log is cut into segments: a segment closes after a time gap, when it gets too long, or when it
//      has too many events. Too-small segments are dropped.
//   3. The Memory LLM turns each segment into one narrative memory with importance, emotion and tags
//      (several segments are generated at once, up to MemoryConcurrency).
//   4. Each memory gets an embedding (an OpenAI-compatible /embeddings provider, or ViceNet's offline
//      hashing embedder) and goes into the NPC's index.
//   5. When the NPC speaks, memories are recalled by a weighted score: semantic + temporal + actor +
//      emotional + location + keyword, with importance and decay; the best few (default 5) go in the prompt.
// Diaries, thoughts and trigger events become memories too. World Knowledge entries with conditions add
// facts certain NPCs know (cops know VCPD procedure...).

type Memory struct {
	ID          int64     `json:"id"`
	Actor       string    `json:"actor"` // NPC key
	ActorName   string    `json:"actor_name"`
	Content     string    `json:"content"`
	Importance  float64   `json:"importance"` // 0..1
	Emotion     string    `json:"emotion"`
	Tags        []string  `json:"tags"`
	Location    string    `json:"location"`
	Actors      []string  `json:"actors"` // names of who was involved
	Time        time.Time `json:"time"`
	GameTime    string    `json:"game_time"`
	Source      string    `json:"source"` // segment, diary, thought, event, api, manual
	Embedding   []float32 `json:"embedding,omitempty"`
	EmbedModel  string    `json:"embed_model,omitempty"`
	Recalled    int       `json:"recalled"`
	LastRecall  time.Time `json:"last_recall,omitempty"`
	SegmentSize int       `json:"segment_size,omitempty"`
	// (2.2.39) the events it was written from (their IDs), with who did what in each: the facts it must keep
	Events  []int64     `json:"events,omitempty"`
	Facts   []EventFact `json:"facts,omitempty"`
	Invalid string      `json:"invalid,omitempty"` // a summary that contradicted its events: why it's no longer used
}

type Observation struct {
	Time   time.Time `json:"time"`
	Text   string    `json:"text"`
	Type   string    `json:"type"`
	Actors []string  `json:"actors"`
	Where  string    `json:"where"`
	// (2.2.39) the event it came from and who's who in it
	EventID int64      `json:"event_id,omitempty"`
	Fact    *EventFact `json:"fact,omitempty"`
	// (2.2.40) how much it mattered to this person (0-10) and how they were there (participant, witness, overheard)
	Importance int    `json:"importance,omitempty"`
	Role       string `json:"role,omitempty"`
}

type Segment struct {
	Actor string        `json:"actor"`
	Name  string        `json:"name"`
	Obs   []Observation `json:"observations"`
}

type MemoryOpts struct {
	Importance float64
	Emotion    string
	Tags       []string
	Source     string
	Actors     []string
}

var (
	memMu     sync.Mutex
	memories  = map[string][]*Memory{} // NPC key -> memories
	memID     int64
	pending   = map[string][]Observation{} // NPC key -> open segment
	segQueue  = make(chan Segment, 500)
	segStats  struct{ Generated, Skipped, Dropped, Failed, Queued int }
	memDirty  bool
	knowledge []*Knowledge
	knowMu    sync.Mutex
	tokenRe   = regexp.MustCompile(`[a-z0-9']+`)
	stopWords = map[string]bool{"the": true, "a": true, "an": true, "and": true, "or": true, "to": true, "of": true, "in": true, "on": true, "at": true, "is": true, "was": true, "it": true, "i": true, "you": true, "me": true, "my": true, "that": true, "this": true, "for": true, "with": true, "be": true, "are": true, "he": true, "she": true, "they": true, "we": true, "his": true, "her": true, "said": true, "says": true}
)

func memKey(id string) string {
	if id == "" || id == "player" {
		return ""
	}
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := lookup(id); n != nil {
		return n.Key
	}
	return ""
}

func memFile() string { return filepath.Join(chainDir(), "memories.json") }

func loadMemories() {
	b, err := os.ReadFile(memFile())
	if err == nil {
		var m map[string][]*Memory
		if json.Unmarshal(b, &m) == nil {
			memMu.Lock()
			memories = m
			for _, l := range m {
				for _, x := range l {
					if x.ID > memID {
						memID = x.ID
					}
				}
			}
			memMu.Unlock()
		}
	}
	loadKnowledge()
	loadEmoteFixes()
}

func saveMemories() {
	memMu.Lock()
	if !memDirty {
		memMu.Unlock()
		return
	}
	// ambient NPCs' memories only matter while they exist; persistent characters keep theirs
	b, err := json.Marshal(memories)
	memDirty = false
	memMu.Unlock()
	if err == nil {
		_ = os.WriteFile(memFile()+".tmp", b, 0o644)
		_ = os.Rename(memFile()+".tmp", memFile())
	}
}

// memoryObserve: step 1, every event goes into the logs of the NPCs who perceive it.
func memoryObserve(e Event) {
	if !C().MemorySummaries {
		return
	}
	switch e.Type {
	case "memory_created", "package_apply", "package_remove", "hotkey", "omnisight", "npc_thoughts", "player_thoughts", "diary_entry_created":
		return
	}
	text := e.Text
	if text == "" {
		return
	}
	// (2.2.40) the eligibility filter first (memfilter.go): an event nobody there could remember (a greeting, a
	// schedule, an arrival, standing near someone) goes no further: no rendering, no name checks, nothing queued
	base, why := eventImportance(e)
	dec := memDecision{Time: time.Now(), EventID: e.ID, Type: e.Type, Text: truncate(text, 140), Importance: base, Reason: why}
	if base < memDiaryMin() {
		dec.Decision = "rejected"
		if base > 0 || memDialogueTypes[e.Type] { // routine kinds (schedules, arrivals) are only counted
			mfRecord(dec)
		}
		mfCount(func(st *memFilterStats) { st.Rejected++; st.CallsAvoided++; st.byType(e.Type) })
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	where := describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
	r := C().HearingRadius
	seen := map[string]bool{}
	var who []string
	for _, a := range []string{e.Originator, e.Target} {
		if a != "" && a != "player" && a != noID {
			who = append(who, a)
		}
	}
	for _, p := range s.Peds {
		if p.Human && !p.Dead && dist(p.X, p.Y, p.Z, e.X, e.Y, e.Z) <= r {
			who = append(who, p.ID)
		}
	}
	actors := []string{}
	for _, a := range []string{e.Originator, e.Target} {
		if a != "" {
			actors = append(actors, npcName(a))
		}
	}
	f := eventFact(e) // (2.2.40) once per event, not once per person
	top, cut := 0, 0
	for _, id := range who {
		key := memKey(id)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		n := npcSnapshot(id)
		// SkyrimNet makes memories for everyone present; ViceNet only for people you've dealt with
		// (talked to, followers, named characters), so a crowd doesn't cost a fortune.
		if len(n.History) == 0 && !n.Following && !n.Persistent {
			continue
		}
		if fsCovers(e, id) { // (2.1.35) Fight Summaries: the fight is one entry for them, written when it's over
			continue
		}
		imp, role := observerImportance(e, id, base)
		if role != "participant" {
			dec.Witnesses++
		}
		if imp < memDiaryMin() {
			cut++ // (2.2.40) overheard small talk, a routine thing seen: nothing for them
			continue
		}
		// (2.2.39) the line written for this person: who did what to whom stays as it happened, from where they
		// stood (did it, had it done to them, or saw / overheard it), with only the names they know
		obsText := text
		if f != nil {
			obsText = renderFact(*f, id)
		}
		memMu.Lock()
		pending[key] = append(pending[key], Observation{Time: e.Time, Text: obsText, Type: e.Type, Actors: actors, Where: where, EventID: e.ID, Fact: f, Importance: imp, Role: role})
		memMu.Unlock()
		dec.Accepted++
		top = max(top, imp)
	}
	dec.Importance = max(top, base)
	switch {
	case dec.Accepted == 0:
		dec.Decision = "rejected"
		dec.Reason += ": nobody there for whom it matters"
		mfCount(func(st *memFilterStats) { st.Rejected++; st.CallsAvoided++; st.ObserversCut += cut })
	case top >= memPersistMin():
		dec.Decision = "queued"
		mfCount(func(st *memFilterStats) { st.ObserversCut += cut })
	default:
		dec.Decision = "diary"
		mfCount(func(st *memFilterStats) { st.ObserversCut += cut })
	}
	mfRecord(dec)
}

// addThoughtObservation (2.1.28): a private thought joins the person's open stretch of observations, so the memory
// written from it includes what they thought.
func addThoughtObservation(id, thought string) {
	key := memKey(id)
	if key == "" || strings.TrimSpace(thought) == "" {
		return
	}
	if !C().MemorySummaries || !roleUsable("memory") {
		storeMemory(id, "I thought: "+thought, MemoryOpts{Importance: 0.35, Tags: []string{"thought"}}) // no memory writer: as before
		return
	}
	where := ""
	if s := currentWorld(); s != nil {
		where = describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
	}
	memMu.Lock()
	pending[key] = append(pending[key], Observation{Time: time.Now(), Text: "(what I was privately thinking: " + thought + ")", Type: "thought", Where: where})
	memMu.Unlock()
}

// step 2: close segments
func closeSegments(force bool) {
	c := C()
	gap := time.Duration(c.MemMaxGapS) * time.Second
	maxDur := time.Duration(c.MemMaxSegmentS) * time.Second
	minDur := time.Duration(c.MemMinSegmentS) * time.Second
	memMu.Lock()
	var out, diaryOut, plainOut []Segment
	for key, obs := range pending {
		if len(obs) == 0 {
			continue
		}
		first, last := obs[0].Time, obs[len(obs)-1].Time
		closed := force || time.Since(last) > gap || last.Sub(first) > maxDur || len(obs) >= c.MemMaxEvents
		if !closed {
			continue
		}
		delete(pending, key)
		// (2.2.40) what it becomes is decided by what mattered in it (memfilter.go); a stretch with something
		// significant isn't dropped for being short (one gift is enough)
		verdict, top := segmentVerdict(obs)
		if verdict != "memory" && verdict != "plain" {
			if verdict == "diary" {
				diaryOut = append(diaryOut, Segment{Actor: key, Obs: obs})
			} else {
				segStats.Dropped++
			}
			continue
		}
		if top < memPersistMin() && (len(obs) < c.MemMinEvents || last.Sub(first) < minDur) {
			segStats.Dropped++
			continue
		}
		if verdict == "plain" {
			plainOut = append(plainOut, Segment{Actor: key, Obs: obs})
			continue
		}
		out = append(out, Segment{Actor: key, Obs: obs})
	}
	memMu.Unlock()
	for _, sg := range diaryOut {
		keepAsDiaryNotes(sg)
	}
	for _, sg := range plainOut {
		keepPlainRecord(sg)
	}
	for _, sg := range out {
		select {
		case segQueue <- sg:
			memMu.Lock()
			segStats.Queued++
			memMu.Unlock()
		default:
			memMu.Lock()
			segStats.Dropped++
			memMu.Unlock()
		}
	}
}

func runMemory() {
	conc := C().MemoryConcurrency
	if conc <= 0 {
		conc = 3
	}
	for i := 0; i < conc; i++ {
		go func() {
			for sg := range segQueue {
				generateMemory(sg)
				memMu.Lock()
				segStats.Queued--
				memMu.Unlock()
			}
		}()
	}
	t := time.NewTicker(10 * time.Second)
	n := 0
	for range t.C {
		if C().MemorySummaries && roleUsable("memory") {
			closeSegments(false)
		}
		n++
		if n%30 == 0 {
			saveMemories()
		}
	}
}

// step 3: one segment -> one narrative memory
func generateMemory(sg Segment) {
	// (2.2.40) checked again when its turn comes (a stretch queued before this build, or an event already
	// remembered meanwhile), and never alongside a reply to the player
	sg.Obs = worthKeeping(sg.Actor, sg.Obs)
	switch v, _ := segmentVerdict(sg.Obs); v {
	case "plain":
		keepPlainRecord(sg)
		return
	case "diary":
		keepAsDiaryNotes(sg)
		return
	case "drop":
		mfCount(func(s *memFilterStats) { s.Purged++; s.CallsAvoided++ })
		memMu.Lock()
		segStats.Skipped++
		memMu.Unlock()
		return
	}
	waitPlayerFirst(30 * time.Second)
	mfUpdate(segmentEvents(sg.Obs), func(d *memDecision) { d.Decision, d.LLMCall = "memory", true })
	n := npcSnapshot(sg.Actor)
	var b strings.Builder
	where := ""
	actorSet := map[string]bool{}
	for _, o := range sg.Obs {
		fmt.Fprintf(&b, "[%s] %s\n", o.Time.Format("15:04:05"), o.Text)
		where = o.Where
		for _, a := range o.Actors {
			if a != n.Name {
				actorSet[a] = true
			}
		}
	}
	var actors []string
	for a := range actorSet {
		actors = append(actors, a)
	}
	sort.Strings(actors)
	s := currentWorld()
	gt := ""
	if s != nil {
		gt = clockText(s)
	}
	related := recallMemories(sg.Actor, b.String(), 3)
	out, err := chat("memory", []Msg{{Role: "user", Content: renderPrompt("memory_segment", map[string]any{
		"name": n.Name, "persona": describePersona(n), "location": where, "game_time": gt, "events": strings.TrimSpace(b.String()), "related": related,
	})}}, n.Name)
	if err != nil {
		memMu.Lock()
		segStats.Failed++
		memMu.Unlock()
		return
	}
	var r struct {
		Content    string   `json:"content"`
		Importance float64  `json:"importance"`
		Emotion    string   `json:"emotion"`
		Tags       []string `json:"tags"`
		Skip       bool     `json:"skip"`
	}
	if m := jsonObjRe.FindString(out); m != "" {
		_ = json.Unmarshal([]byte(m), &r)
	}
	if r.Content == "" && !r.Skip {
		// a model that ignored the JSON format: keep its text
		r.Content = strings.TrimSpace(stripThinking(out))
		r.Importance = 0.5
	}
	if r.Skip || len(r.Content) < 8 || strings.EqualFold(r.Content, "none") {
		memMu.Lock()
		segStats.Skipped++
		memMu.Unlock()
		return
	}
	// (2.2.39) the events are the facts: a summary that swapped who did what to whom (or claimed something they
	// were told to do as done) isn't kept; the plain record of what happened is kept instead (no second AI call)
	var facts []EventFact
	var evIDs []int64
	for _, o := range sg.Obs {
		if o.Fact != nil {
			facts = append(facts, *o.Fact)
		}
		if o.EventID != 0 {
			evIDs = append(evIDs, o.EventID)
		}
	}
	if bad := factConflict(r.Content, facts, sg.Actor); bad != "" {
		docWrite("memory", n.Name+": the written memory contradicted what happened ("+bad+"): kept the plain record instead: "+truncate(r.Content, 160))
		noteAttrFix(n.Name, r.Content, bad)
		r.Content = plainRecord(sg.Obs)
		r.Emotion = ""
	}
	m := storeMemory(sg.Actor, r.Content, MemoryOpts{Importance: r.Importance, Emotion: r.Emotion, Tags: r.Tags, Source: "segment", Actors: actors})
	if m != nil {
		m.SegmentSize = len(sg.Obs)
		memMu.Lock()
		m.Events, m.Facts = evIDs, facts
		memMu.Unlock()
	}
	memMu.Lock()
	segStats.Generated++
	memMu.Unlock()
	mfCount(func(s *memFilterStats) { s.Generated++ })
	if m != nil {
		mfUpdate(evIDs, func(d *memDecision) { d.Memories++ })
	}
}

// keepPlainRecord (2.2.40): someone who only saw or overheard something significant: the plain record of it, as
// the attribution system rendered it for them, is their memory (no memory call).
func keepPlainRecord(sg Segment) {
	obs := worthKeeping(sg.Actor, sg.Obs)
	var keep []Observation
	top := 0
	for _, o := range obs {
		if o.Importance >= memDiaryMin() && o.Type != "thought" {
			keep = append(keep, o)
			top = max(top, o.Importance)
		}
	}
	if len(keep) == 0 || top < memPersistMin() {
		return
	}
	var facts []EventFact
	actorSet := map[string]bool{}
	for _, o := range keep {
		if o.Fact != nil {
			facts = append(facts, *o.Fact)
		}
		for _, a := range o.Actors {
			actorSet[a] = true
		}
	}
	var actors []string
	for a := range actorSet {
		actors = append(actors, a)
	}
	sort.Strings(actors)
	ids := segmentEvents(keep)
	m := storeMemory(sg.Actor, plainRecord(keep), MemoryOpts{Importance: float64(top) / 10, Source: "witnessed", Tags: []string{"witnessed"}, Actors: actors})
	if m != nil {
		m.SegmentSize = len(keep)
		memMu.Lock()
		m.Events, m.Facts = ids, facts
		memMu.Unlock()
	}
	mfCount(func(s *memFilterStats) { s.PlainRecords++; s.CallsAvoided++ })
	mfUpdate(ids, func(d *memDecision) {
		if d.Decision != "memory" {
			d.Decision = "plain_record"
		}
		if m != nil {
			d.Memories++
		}
	})
}

// keepAsDiaryNotes (2.2.40): a stretch with nothing memory-worthy: its 3-4 things wait for the next diary entry.
func keepAsDiaryNotes(sg Segment) {
	ids := segmentEvents(sg.Obs)
	for _, o := range sg.Obs {
		if o.Importance >= memDiaryMin() && o.Type != "thought" {
			addDiaryNote(sg.Actor, strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(o.Text, "[you overheard] "), "[you saw] ")), o.Importance)
		}
	}
	mfCount(func(s *memFilterStats) { s.Deferred++; s.CallsAvoided++ })
	mfUpdate(ids, func(d *memDecision) {
		if d.Decision == "diary" || d.Decision == "queued" {
			d.Decision, d.Diary = "diary", true
		}
	})
}

// storeMemory adds a memory (with its embedding) to an NPC's index.
func storeMemory(id, content string, o MemoryOpts) *Memory {
	key := memKey(id)
	if key == "" {
		key = id
	}
	if key == "" || strings.TrimSpace(content) == "" {
		return nil
	}
	if o.Source != "manual" && o.Source != "api" && memoryJunk(content) { // (2.1.12) a reply that echoed its prompt
		return nil
	}
	if o.Importance <= 0 {
		o.Importance = 0.5
	}
	if o.Importance > 1 {
		o.Importance = math.Min(1, o.Importance/10) // a model that answered 1-10
	}
	if o.Source == "" {
		o.Source = "event"
	}
	n := npcSnapshot(key)
	s := currentWorld()
	m := &Memory{Actor: key, ActorName: n.Name, Content: strings.TrimSpace(content), Importance: o.Importance, Emotion: strings.ToLower(o.Emotion),
		Tags: o.Tags, Actors: o.Actors, Time: time.Now(), Source: o.Source}
	if s != nil {
		m.Location = describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
		m.GameTime = clockText(s)
	}
	m.Embedding, m.EmbedModel = embedText(m.Content)
	memMu.Lock()
	memID++
	m.ID = memID
	memories[key] = append(memories[key], m)
	if l := memories[key]; len(l) > 400 {
		// keep the most important when an NPC has too many
		sort.SliceStable(l, func(i, j int) bool { return effectiveImportance(l[i]) > effectiveImportance(l[j]) })
		memories[key] = l[:300]
	}
	memDirty = true
	memMu.Unlock()
	publish("memory", n.Name, "New memory: "+m.Content, nil)
	docWrite("memory", fmt.Sprintf("%s [%s %.2f %s] %s", n.Name, m.Source, m.Importance, m.Emotion, m.Content))
	emitEvent("memory_created", map[string]any{"content": m.Content, "importance": m.Importance}, n.ID, "", EmitOpts{Text: n.Name + " remembers: " + m.Content})
	return m
}

func memoryCount(id string) int {
	key := memKey(id)
	memMu.Lock()
	defer memMu.Unlock()
	return len(memories[key])
}

func memoriesOf(id string) []Memory {
	key := memKey(id)
	if key == "" {
		key = id
	}
	memMu.Lock()
	defer memMu.Unlock()
	var out []Memory
	for _, m := range memories[key] {
		if m.Invalid != "" {
			continue // (2.2.39) never copied into a diary or a prompt
		}
		c := *m
		c.Embedding = nil
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

func allMemoryCounts() map[string]int {
	memMu.Lock()
	defer memMu.Unlock()
	out := map[string]int{}
	for k, l := range memories {
		out[k] = len(l)
	}
	return out
}

func deleteMemory(id int64) bool {
	memMu.Lock()
	defer memMu.Unlock()
	for k, l := range memories {
		for i, m := range l {
			if m.ID == id {
				memories[k] = append(l[:i], l[i+1:]...)
				memDirty = true
				return true
			}
		}
	}
	return false
}

// persistentMemories: the few memories an NPC never forgets (importance >= 0.85), for the stable prompt.
func persistentMemories(id string) []string {
	var out []string
	for _, m := range memoriesOf(id) {
		if m.Importance >= 0.85 {
			out = append(out, m.Content)
		}
		if len(out) >= 5 {
			break
		}
	}
	return out
}

// ---------------------------------------------------------------- step 4: embeddings

const localEmbedDim = 384

func tokens(s string) []string {
	var out []string
	for _, t := range tokenRe.FindAllString(strings.ToLower(s), -1) {
		if !stopWords[t] && len(t) > 1 {
			out = append(out, strings.TrimSuffix(strings.TrimSuffix(t, "'s"), "s"))
		}
	}
	return out
}

// localEmbed: an offline embedding (hashed unigrams + bigrams + character trigrams, L2-normalised).
// Good at shared words and names; a real embedding model (Settings > Memory) understands meaning.
func localEmbed(s string) []float32 {
	v := make([]float32, localEmbedDim)
	add := func(f string, w float32) {
		h := fnv.New32a()
		h.Write([]byte(f))
		x := h.Sum32()
		sign := float32(1)
		if x&1 == 1 {
			sign = -1
		}
		v[(x>>1)%localEmbedDim] += sign * w
	}
	tk := tokens(s)
	for i, t := range tk {
		add("w:"+t, 1)
		if i > 0 {
			add("b:"+tk[i-1]+" "+t, 0.5)
		}
		r := []rune(" " + t + " ")
		for j := 0; j+3 <= len(r); j++ {
			add("c:"+string(r[j:j+3]), 0.25)
		}
	}
	normalize(v)
	return v
}

func normalize(v []float32) {
	var s float64
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	if s == 0 {
		return
	}
	n := float32(1 / math.Sqrt(s))
	for i := range v {
		v[i] *= n
	}
}

func cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

var embedCache sync.Map

// embed: the configured embedding provider, or the offline embedder.
func embedText(text string) ([]float32, string) {
	c := C()
	if c.EmbeddingProvider == "" || c.EmbeddingProvider == "local" {
		return localEmbed(text), "local-hash-384"
	}
	key := c.EmbeddingProvider + "|" + c.EmbeddingModel + "|" + text
	if v, ok := embedCache.Load(key); ok {
		return v.([]float32), c.EmbeddingModel
	}
	v, err := remoteEmbed(c.EmbeddingProvider, c.EmbeddingModel, text)
	if err != nil {
		logf("embedding failed (%v): using the offline embedder", err)
		return localEmbed(text), "local-hash-384"
	}
	embedCache.Store(key, v)
	return v, c.EmbeddingModel
}

func remoteEmbed(provider, model, text string) ([]float32, error) {
	if err := aiGate(""); err != nil {
		return nil, err
	}
	p, ok := providerByID(provider)
	if !ok {
		return nil, fmt.Errorf("unknown provider %s", provider)
	}
	rec := &AICall{Time: time.Now(), Kind: "embedding", Role: "embedding", Provider: provider, Model: model, Input: truncate(text, 200)}
	body, _ := json.Marshal(map[string]any{"model": model, "input": text})
	url := strings.TrimRight(p.BaseURL, "/") + "/embeddings"
	rec.URL = url
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if k := providerKey(p); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	t0 := time.Now()
	resp, err := httpClient.Do(req)
	rec.LatencyMS = time.Since(t0).Milliseconds()
	if err != nil {
		rec.Error = err.Error()
		recordCall(rec)
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	rec.Status = resp.StatusCode
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || resp.StatusCode/100 != 2 || len(out.Data) == 0 {
		rec.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
		recordCall(rec)
		return nil, fmt.Errorf("%s", rec.Error)
	}
	rec.Response = fmt.Sprintf("[%d dims]", len(out.Data[0].Embedding))
	recordCall(rec)
	v := out.Data[0].Embedding
	normalize(v)
	return v, nil
}

// ---------------------------------------------------------------- step 5: retrieval

type Recalled struct {
	ID         int64              `json:"id"`
	Content    string             `json:"content"`
	Emotion    string             `json:"emotion"`
	Importance float64            `json:"importance"`
	Ago        string             `json:"ago"`
	Time       time.Time          `json:"time"`
	Score      float64            `json:"score"`
	Parts      map[string]float64 `json:"parts"`
	Source     string             `json:"source"`
}

func effectiveImportance(m *Memory) float64 {
	days := time.Since(m.Time).Hours() / 24
	decay := C().MemDecayDays
	if decay <= 0 {
		decay = 14
	}
	// importance fades with age; important memories fade slower; recalling one refreshes it
	f := math.Exp(-days / (decay * (0.5 + m.Importance)))
	if !m.LastRecall.IsZero() {
		f = math.Max(f, math.Exp(-time.Since(m.LastRecall).Hours()/24/decay))
	}
	return m.Importance * (0.4 + 0.6*f)
}

func humanAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < 2*time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// recallMemories: the best memories for an NPC right now (SkyrimNet weighted retrieval).
func recallMemories(id, query string, max int) []Recalled {
	return recallExplain(id, query, max, false)
}

func recallExplain(id, query string, max int, all bool) []Recalled {
	key := memKey(id)
	if key == "" {
		key = id
	}
	c := C()
	if max <= 0 {
		max = 5
	}
	memMu.Lock()
	list := make([]*Memory, 0, len(memories[key]))
	for _, m := range memories[key] {
		if m.Invalid == "" { // (2.2.39) a summary that contradicted its events is never recalled (nor reinforced)
			list = append(list, m)
		}
	}
	memMu.Unlock()
	if len(list) == 0 {
		return nil
	}
	if c.MemorySearchQuery && roleUsable("meta") && query != "" && !all {
		if q, err := chat("meta", []Msg{{Role: "user", Content: renderPrompt("memory_query", map[string]any{"name": npcName(id), "trigger": query, "recent": heardBy(id, 4)})}}, npcName(id)); err == nil && strings.TrimSpace(q) != "" {
			query = strings.TrimSpace(q) + " " + query
		}
	}
	s := currentWorld()
	place := ""
	present := map[string]bool{}
	if s != nil {
		place = describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
		present[strings.ToLower(playerName())] = true
		for _, x := range nearbyList(id, c.HearingRadius) {
			present[strings.ToLower(jString(jGet(x, "name")))] = true
		}
	}
	mood := strings.ToLower(npcSnapshot(id).Mood)
	qv, _ := embedText(query)
	qTok := map[string]bool{}
	for _, t := range tokens(query) {
		qTok[t] = true
	}
	w := c.MemWeights
	var out []Recalled
	for _, m := range list {
		sem := 0.0
		if query != "" && len(m.Embedding) == len(qv) {
			sem = math.Max(0, cosine(m.Embedding, qv))
		} else if query != "" {
			sem = math.Max(0, cosine(localEmbed(m.Content), localEmbed(query)))
		}
		tmp := math.Exp(-time.Since(m.Time).Hours() / 72)
		act := 0.0
		for _, a := range m.Actors {
			if present[strings.ToLower(a)] {
				act = 1
			}
		}
		if act == 0 && len(present) > 0 {
			lc := strings.ToLower(m.Content)
			for p := range present {
				if p != "" && strings.Contains(lc, p) {
					act = 0.7
				}
			}
		}
		emo := 0.0
		if mood != "" && m.Emotion != "" && mood == m.Emotion {
			emo = 1
		}
		loc := 0.0
		if place != "" && m.Location == place {
			loc = 1
		}
		kw := 0.0
		if len(qTok) > 0 {
			hit := 0
			mt := tokens(m.Content + " " + strings.Join(m.Tags, " "))
			for _, t := range mt {
				if qTok[t] {
					hit++
				}
			}
			kw = math.Min(1, float64(hit)/math.Max(3, float64(len(qTok))/2))
		}
		score := w.Semantic*sem + w.Temporal*tmp + w.Actor*act + w.Emotional*emo + w.Location*loc + w.Keyword*kw
		score *= 0.6 + 0.4*effectiveImportance(m)
		if !all {
			// (2.1.24) retrieval that moves on. A memory already brought up in the last 20 minutes only comes up again
			// when what's being said now is really about it; otherwise it's pushed far down, so the next lines get
			// other memories (they kept circling the same old scene line after line). A passing thought from the last
			// 15 minutes isn't recalled at all: it's this same conversation, already in what was just said.
			if !m.LastRecall.IsZero() && time.Since(m.LastRecall) < 20*time.Minute && sem < 0.55 {
				score *= 0.3
			}
			if strings.HasPrefix(m.Content, "I thought:") && time.Since(m.Time) < 15*time.Minute {
				continue
			}
		}
		r := Recalled{ID: m.ID, Content: m.Content, Emotion: m.Emotion, Importance: m.Importance, Ago: humanAgo(m.Time), Time: m.Time, Score: math.Round(score*1000) / 1000, Source: m.Source,
			Parts: map[string]float64{"semantic": round3(sem), "temporal": round3(tmp), "actor": act, "emotional": emo, "location": loc, "keyword": round3(kw), "importance": round3(effectiveImportance(m))}}
		if !all && (query != "" && sem < c.MemSimilarityThreshold || score < c.MemMinRelevance) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > max {
		out = out[:max]
	}
	if !all {
		memMu.Lock()
		for _, r := range out {
			for _, m := range memories[key] {
				if m.ID == r.ID {
					m.Recalled++
					m.LastRecall = time.Now()
				}
			}
		}
		memMu.Unlock()
	}
	return out
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

func memoryStatus() map[string]any {
	memMu.Lock()
	defer memMu.Unlock()
	open := 0
	var segs []map[string]any
	for k, obs := range pending {
		open += len(obs)
		if len(obs) > 0 {
			segs = append(segs, map[string]any{"actor": k, "events": len(obs), "since": humanAgo(obs[0].Time), "last": obs[len(obs)-1].Text})
		}
	}
	total := 0
	for _, l := range memories {
		total += len(l)
	}
	c := C()
	emb := "ViceNet offline (hashing, 384 dims)"
	if c.EmbeddingProvider != "" && c.EmbeddingProvider != "local" {
		emb = c.EmbeddingProvider + " / " + c.EmbeddingModel
	}
	return map[string]any{"total": total, "npcs": len(memories), "open_segments": segs, "open_events": open,
		"generated": segStats.Generated, "skipped": segStats.Skipped, "dropped": segStats.Dropped, "failed": segStats.Failed, "queued": segStats.Queued,
		"embedding": emb, "enabled": c.MemorySummaries}
}

func lastN(l []string, n int) []string {
	if len(l) <= n {
		return l
	}
	return l[len(l)-n:]
}

// dropHotWordMemories (2.0.95): with "Overused words go into everyone's memory" off, the ones already stored go.
func dropHotWordMemories() int {
	memMu.Lock()
	defer memMu.Unlock()
	n := 0
	for k, l := range memories {
		kept := l[:0]
		for _, m := range l {
			if m.Source == "hot_word" {
				n++
				continue
			}
			kept = append(kept, m)
		}
		memories[k] = kept
	}
	if n > 0 {
		memDirty = true
	}
	return n
}

// freshMemories (2.1.94): what happened to them lately (memories from the last `within`), newest first, at most
// max: a text right after a shootout gets answered by someone who knows they were just in one.
func freshMemories(id string, within time.Duration, max int) []*Memory {
	key := memKey(id)
	if key == "" {
		key = id
	}
	memMu.Lock()
	list := append([]*Memory(nil), memories[key]...)
	memMu.Unlock()
	var out []*Memory
	for i := len(list) - 1; i >= 0 && len(out) < max; i-- {
		if m := list[i]; m != nil && time.Since(m.Time) <= within && strings.TrimSpace(m.Content) != "" {
			out = append(out, m)
		}
	}
	return out
}
