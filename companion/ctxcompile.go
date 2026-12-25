package main

// (2.2.37) The dialogue context compiler.
//
// The same dialogue pipeline (npcRespondT → dialogueMessages → chat), with one step added between building the
// prompt data and rendering it: compileDialogueContext. It decides how much this line needs and builds the
// dynamic part from that, instead of sending everything the data has. A session log of 46 dialogue calls had a
// median of 13,000 input tokens; the actions list alone was 18,600 characters (every eligible action, with its full
// description, then all their names again).
//
// Profiles (deterministic, no extra AI call): simple (greetings, short replies, farewells), ambient (NPC to NPC,
// muttering, casual remarks), standard (talking with the player), task (a quest, business, staff, clothes,
// buying, money, a visit's reason), complex (a group, history, a hard decision). Each has a token budget
// (Settings → Framework); a budget evicts low-value sections first and never cuts the critical ones:
//
//	evicted first → knowledge, environment (things, local spots, place mood, scene), vehicles, other people's
//	details, low-ranked actions, duplicate / old events, low-ranked memories, older history
//	never evicted → who's talking to whom, the line itself, what they came to say (intents), the quest step,
//	money direction and agreements, their posture and activity, the fight, who they know by name, the
//	actions the situation needs
//
// Actions: eligibility (the existing rules) first, then ranked by relevance to the line, what's going on and what
// they're doing; 3-8 for a normal line, up to 12 for a task, none forced. Each is a compact one-liner
// (Name(params): what it does), and the "use ACTION only when..." instruction is said once. An action the NPC
// clearly committed to that wasn't on the shortlist is found among the remaining eligible ones after the line
// (actionFallback): its name in the reply, or one small selection call over the few closest candidates.
//
// The system part (rules, who they are) is the compact one in this mode (dialogue_system_compact): the same rules,
// said once, cached per character. Compatibility mode (Settings: Dialogue context optimization off) sends the
// old prompts unchanged.

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type ctxProfile string

const (
	profSimple   ctxProfile = "simple"
	profAmbient  ctxProfile = "ambient"
	profStandard ctxProfile = "standard"
	profTask     ctxProfile = "task"
	profComplex  ctxProfile = "complex"
)

// ctxReport: what the compiler did for one call (the AI call log and Debug → Context show it).
type ctxReport struct {
	At           time.Time        `json:"at"`
	Speaker      string           `json:"speaker"`
	Target       string           `json:"target"`
	Profile      ctxProfile       `json:"profile"`
	Budget       int              `json:"budget_tokens"`
	Sections     map[string]int   `json:"section_tokens"`
	Estimated    int              `json:"estimated_tokens"`
	Eligible     int              `json:"eligible_actions"`
	Selected     []string         `json:"selected_actions"`
	Excluded     int              `json:"excluded_actions"`
	Memories     int              `json:"memories"`
	Events       int              `json:"events"`
	Evicted      []string         `json:"evicted,omitempty"`
	Retrieval    *retrievalReport `json:"action_retrieval,omitempty"` // (2.2.38) why these actions
	CompileMS    float64          `json:"compile_ms"`
	ActualTokens int              `json:"actual_input_tokens,omitempty"`
	CachedTokens int              `json:"cached_input_tokens,omitempty"`
	FirstTokenMS int64            `json:"first_token_ms,omitempty"`
	FirstAudioMS int64            `json:"first_audio_ms,omitempty"`
	TotalMS      int64            `json:"total_ms,omitempty"`
	Prompt       string           `json:"prompt,omitempty"`        // with Context debug logging on
	LegacyPrompt string           `json:"legacy_prompt,omitempty"` // the old layout, for comparison
	LegacyTokens int              `json:"legacy_tokens,omitempty"`
	excludedActs []*ActionDef
	selectedActs []*ActionDef
}

var (
	ctxMu      sync.Mutex
	ctxReports []*ctxReport
)

func keepCtxReport(r *ctxReport) {
	ctxMu.Lock()
	ctxReports = append(ctxReports, r)
	if len(ctxReports) > 60 {
		ctxReports = ctxReports[len(ctxReports)-60:]
	}
	ctxMu.Unlock()
}

func ctxReportsCopy() []ctxReport {
	ctxMu.Lock()
	defer ctxMu.Unlock()
	out := make([]ctxReport, 0, len(ctxReports))
	for i := len(ctxReports) - 1; i >= 0; i-- {
		out = append(out, *ctxReports[i])
	}
	return out
}

// estTokens: a conservative token estimate (no tokenizer for every provider): ~3.6 characters per token for
// English prose with punctuation and names; rounded up.
func estTokens(s string) int {
	if s == "" {
		return 0
	}
	return int(math.Ceil(float64(len(s)) / 3.6))
}

// ---------------------------------------------------------------- profile

var (
	greetRe    = regexp.MustCompile(`(?i)^\W*(hey|hi|hello|yo|sup|what'?s up|wassup|morning|evening|howdy|hola|ayy?e?|good (morning|evening|afternoon|night)|bye|later|see (you|ya)|peace|take care|thanks|thank you|ok(ay)?|cool|alright|yeah|yes|no|nah|sure|fine|nice|word|bet|lol|haha)\b[\w\s,'!?.]{0,24}$`)
	historyRe  = regexp.MustCompile(`(?i)\b(remember|last time|before|back then|used to|what happened|when did|did you ever|how long|history|the other day|yesterday|last week|we met)\b`)
	taskRe     = regexp.MustCompile(`(?i)\b(hire|fire|job|work for|wage|salary|pay(ment)?|owe|debt|money|cash|bucks|buy|sell|price|cost|deal|business|shop|store|order|wear|put on|take off|outfit|clothes|dress|skirt|shirt|shoes|change into|quest|mission|favor|favour|deliver|pick up|drop off|ride|drive me|take me|number|contact|meet|protection|rent|loan)\b`)
	groupWords = regexp.MustCompile(`(?i)\b(everyone|everybody|you guys|y'?all|all of you|both of you|you two)\b`)
)

// classifyDialogue: the profile for this line, from what's already known (no AI call).
func classifyDialogue(speaker, target, trigger string, combat, selfTalk bool, pc []string) ctxProfile {
	said := quotedPart(trigger)
	if combat {
		return profSimple // one shout: the fight facts are critical and kept
	}
	if selfTalk || (target != "player" && target != "" && target != "phone") {
		if taskRe.MatchString(said) || intentPendingFor(speaker, target) {
			return profStandard
		}
		return profAmbient
	}
	task := intentPendingFor(speaker, "player") || taskRe.MatchString(said) || bizVisitorOf(speaker) != nil || inQuestStepPed(speaker)
	for _, l := range pc {
		if strings.HasPrefix(l, "[FIRST LINE]") || strings.HasPrefix(l, "[WHY YOU CAME]") {
			task = true
		}
	}
	switch {
	case groupWords.MatchString(said) && task:
		return profComplex
	case historyRe.MatchString(said) && len(strings.Fields(said)) > 3:
		return profComplex
	case task:
		return profTask
	case said != "" && greetRe.MatchString(strings.TrimSpace(said)) && len(strings.Fields(said)) <= 6:
		return profSimple
	}
	return profStandard
}

// quotedPart: the words someone said in a trigger ('Jason says to you: "..."'), or the whole trigger.
func quotedPart(t string) string {
	if i := strings.Index(t, "\""); i >= 0 {
		if j := strings.LastIndex(t, "\""); j > i {
			return t[i+1 : j]
		}
	}
	return t
}

func inQuestStepPed(id string) bool {
	n := npcSnapshot(id)
	return n.VNID != "" && inQuestStep(n.VNID)
}

func profileBudget(p ctxProfile) int {
	c := C()
	switch p {
	case profSimple:
		return clampInt(c.CtxBudgetSimple, 300, 20000, 800)
	case profAmbient:
		return clampInt(c.CtxBudgetAmbient, 300, 20000, 1200)
	case profTask:
		return clampInt(c.CtxBudgetTask, 300, 20000, 3000)
	case profComplex:
		return clampInt(c.CtxBudgetComplex, 300, 30000, 4500)
	}
	return clampInt(c.CtxBudgetDefault, 300, 20000, 2000)
}

func clampInt(v, lo, hi, def int) int {
	if v <= 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ---------------------------------------------------------------- relevance

var ctxStop = map[string]bool{"the": true, "and": true, "you": true, "your": true, "they": true, "them": true, "that": true, "this": true,
	"with": true, "for": true, "are": true, "was": true, "were": true, "have": true, "has": true, "had": true, "just": true, "what": true,
	"when": true, "who": true, "how": true, "not": true, "but": true, "all": true, "can": true, "get": true, "got": true, "out": true,
	"say": true, "says": true, "said": true, "know": true, "like": true, "here": true, "there": true, "now": true, "one": true, "she": true,
	"him": true, "her": true, "his": true, "its": true, "our": true, "about": true, "into": true, "from": true, "then": true, "than": true,
	"will": true, "would": true, "could": true, "should": true, "their": true, "it's": true, "i'm": true, "don't": true, "yeah": true}

func ctxWords(s string) map[string]bool {
	out := map[string]bool{}
	var w strings.Builder
	flush := func() {
		x := w.String()
		w.Reset()
		if len(x) < 3 || ctxStop[x] {
			return
		}
		if len(x) > 6 {
			x = x[:6] // a crude stem: "driving"/"drive" ~ "drivin"/"drive"; good enough for overlap
		}
		out[x] = true
	}
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' {
			w.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func overlap(a, b map[string]bool) int {
	n := 0
	for k := range a {
		if b[k] {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------- actions

// actionMeta: retrieval metadata, derived once per action (and cached): its words, intents and priority. Mods
// can give it themselves through the API (compact, intents, categories); legacy ones get it derived.
type actionMeta struct {
	required  *regexp.Regexp // a mod's requiredContext: not offered unless the moment matches it
	words     map[string]bool
	intents   []*regexp.Regexp
	compact   string
	always    bool // situational: when it's eligible at all, the situation is about it (a business visit's endings...)
	priority  int
	updatedOf string
}

var (
	actMetaMu sync.Mutex
	actMeta   = map[string]*actionMeta{}
	// what people say when an action's category is in play
	catIntents = map[string]string{
		"Movement":       `follow|come (with|along|here|on)|let'?s go|walk|go (over|to|home|away)|wait|stay|leave|move|run|get (over|out|away)|sit|stand|lead|hurry|take a seat`,
		"Rides":          `ride|drive|car|lift|pick (me|you) up|drop (me|you)|get in|passenger|seat|taxi|uber`,
		"Companion":      `follow|come with|stick with|cover me|watch my back|guard|go home|dismiss|wait|help me|with me|join`,
		"Fear & fight":   `fight|kill|shoot|gun|hit|punch|attack|run|flee|scared|cops|police|help|threat|calm|surrender|hands up|back off`,
		"Combat":         `fight|shoot|kill|gun|attack`,
		"Crime":          `steal|rob|jack|carjack|hold ?up|break in|stick ?up|hijack`,
		"Police":         `arrest|ticket|wanted|let (me|you) go|bribe|cop|officer|license`,
		"Items & money":  `give|take|hand|money|cash|pay|buck|send|owe|gun|item|keys|phone|wallet|bag|drink|buy`,
		"Business":       `deal|agree|refuse|no deal|pay|protection|business|offer|terms`,
		"Work":           `hire|job|work|employ|fire|quit|shift|wage|salary|boss|staff|schedule|manager|promote`,
		"Social":         `number|contact|call|text|date|kiss|hug|dance|wear|outfit|clothes|put on|take off|dress|introduce|meet|hang out|party|drink|smoke`,
		"Gestures":       `wave|point|nod|shrug|middle finger|flip|cheer|clap`,
		"Emotes":         `dance|smoke|drink|lean|cheer|cry|flex`,
		"Phone":          `number|call|text|phone|contact`,
		"Third-party":    ``,
		"Quest decision": `accept|decline|yes|no|deal|choose`,
	}
	// (2.2.38) only truly situational ones (eligible = the situation is about them); ComeAlong / CalmDown /
	// Surrender were on this list and so were offered on every line they were eligible for
	alwaysWhenEligible = map[string]bool{"BizAgreed": true, "BizRefused": true}
)

var actCamelRe = regexp.MustCompile(`([a-z])([A-Z])`)

func actMetaOf(a *ActionDef) *actionMeta {
	actMetaMu.Lock()
	defer actMetaMu.Unlock()
	sig := a.Name + "\x00" + a.Description + "\x00" + a.Params
	if m := actMeta[a.Name]; m != nil && m.updatedOf == sig {
		return m
	}
	m := &actionMeta{updatedOf: sig, priority: 1}
	name := actCamelRe.ReplaceAllString(a.Name, "$1 $2")
	// derived from everything it was registered with: name, category, description, when, its parameters'
	// descriptions, tags and the decorators its eligibility rules use
	var rules []string
	for _, r := range a.File.EligibilityRules {
		for _, c := range r.Conditions {
			rules = append(rules, fmt.Sprint(c))
		}
	}
	md := actionMetaFromMod(a.Name)
	m.words = ctxWords(name + " " + a.Category + " " + firstSentence(a.Description) + " " + a.When + " " + strings.Join(a.File.Tags, " ") + " " + md.examples)
	for k := range ctxWords(a.Params) { // parameter words count for less: only names and short words
		if len(k) >= 4 {
			m.words[k] = true
		}
	}
	for k := range ctxWords(strings.Join(rules, " ")) { // the decorators / states its eligibility looks at
		if len(k) >= 5 {
			m.words[k] = true
		}
	}
	if md.priority != 0 {
		m.priority = md.priority
	} else if a.File.DefaultPriority > 0 {
		m.priority = a.File.DefaultPriority
	}
	if md.required != "" {
		m.required = regexp.MustCompile(`(?i)\b(` + md.required + `)\b`)
	}
	if pat := catIntents[a.Category]; pat != "" {
		m.intents = append(m.intents, regexp.MustCompile(`(?i)\b(`+pat+`)\b`))
	}
	if md.intents != "" {
		if re, err := regexp.Compile(`(?i)\b(` + md.intents + `)\b`); err == nil {
			m.intents = append(m.intents, re)
		}
	}
	m.always = alwaysWhenEligible[a.Name] || md.always
	m.compact = compactAction(a)
	actMeta[a.Name] = m
	return m
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, ".!?"); i > 0 && i < 200 {
		return s[:i+1]
	}
	if len(s) > 160 {
		return s[:160]
	}
	return s
}

var paramKeyRe = regexp.MustCompile(`"([A-Za-z_][A-Za-z0-9_]*)"\s*:\s*"([^"]*)"`)

// compactAction: Name(param?,param): what it does. Optional params get a "?" (their description says optional,
// default or "(empty"); the runtime still validates every parameter.
func compactAction(a *ActionDef) string {
	if md := actionMetaFromMod(a.Name); md.compact != "" {
		return md.compact
	}
	var ps []string
	for _, m := range paramKeyRe.FindAllStringSubmatch(a.Params, -1) {
		k, d := m[1], strings.ToLower(m[2])
		if strings.Contains(d, "optional") || strings.Contains(d, "default") || strings.HasPrefix(d, "empty") || strings.Contains(d, "(empty") {
			k += "?"
		}
		// a short hint for what goes in it: the first few words of its description
		if h := shortHint(m[2]); h != "" {
			k += "=" + h
		}
		ps = append(ps, k)
	}
	desc := conciseDesc(firstSentence(renderDescription(a, "")))
	return fmt.Sprintf("%s(%s): %s", a.Name, strings.Join(ps, ","), desc)
}

// shortHint (2.2.38): a parameter's meaning in a few words, only when it's complete in a few words (a clause cut
// in the middle, like "name or description of who you", is worse than none: the name alone is then shown).
func shortHint(d string) string {
	d = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(d), "optional:"), "optional"))
	d = strings.TrimSpace(strings.TrimPrefix(d, ","))
	if i := strings.IndexAny(d, ".;(:"); i > 0 {
		d = d[:i]
	}
	if i := strings.Index(d, ", "); i > 0 && len(strings.Fields(d[:i])) <= 7 {
		d = d[:i]
	}
	f := strings.Fields(d)
	if len(f) > 7 || len(f) == 0 {
		return ""
	}
	h := strings.Join(f, " ")
	if strings.ContainsAny(h, ",)=") {
		h = strings.NewReplacer(",", "/", ")", "", "=", "").Replace(h)
	}
	return strings.TrimSpace(h)
}

// rankActions: the eligible actions ordered by relevance to the moment; the shortlist and the rest.
func rankActions(acts []*ActionDef, ctx string, pc []string, prof ctxProfile) (sel, rest []*ActionDef) {
	if len(acts) == 0 {
		return nil, nil
	}
	maxN := clampInt(C().CtxMaxActions, 1, 40, 8)
	switch prof {
	case profSimple, profAmbient:
		maxN = min(maxN, 5)
	case profTask, profComplex:
		maxN = max(maxN, 12)
	}
	words := ctxWords(ctx)
	low := strings.ToLower(ctx)
	pcText := strings.Join(pc, " ")
	type sc struct {
		a *ActionDef
		s float64
	}
	var l []sc
	for _, a := range acts {
		m := actMetaOf(a)
		if m.required != nil && !m.required.MatchString(low+" "+strings.ToLower(pcText)) {
			rest = append(rest, a) // its required context isn't here: never offered (still discoverable after)
			continue
		}
		s := float64(overlap(words, m.words)) * 1.5
		for _, re := range m.intents {
			if re.MatchString(low) {
				s += 4
				break
			}
		}
		if m.always { // still within the cap and the budget, and only when eligible (these are the eligible ones)
			s += 10
		}
		if strings.Contains(pcText, a.Name) || strings.Contains(ctx, a.Name) { // named by the situation itself
			s += 8
		}
		s += float64(m.priority) * 0.1
		l = append(l, sc{a, s})
	}
	sort.SliceStable(l, func(i, j int) bool { return l[i].s > l[j].s })
	for _, x := range l {
		if len(sel) < maxN && x.s >= 1.6 { // relevant at all: nothing forced in
			sel = append(sel, x.a)
		} else {
			rest = append(rest, x.a)
		}
	}
	return sel, rest
}

// actionFallback: the NPC clearly committed to doing something and no ACTION line came, and the action they meant
// wasn't on the shortlist: its name in the reply, else the closest few eligible ones go to the existing action
// selection (one small call, only in this case). Never the whole registry.
var commitRe = regexp.MustCompile(`(?i)\b(i'?ll|i will|i'?m gonna|let'?s|let me|okay,? (i'?ll|let'?s)|sure,? (i'?ll|let'?s)|on my way|right behind you|lead the way|i'?m coming|get in|hop in|here,? take|deal\b)`)

func actionFallback(n NPC, trigger, reply string, rest []*ActionDef) (string, map[string]string) {
	if len(rest) == 0 || !commitRe.MatchString(reply) {
		return "", nil
	}
	for _, a := range rest {
		if strings.Contains(reply, a.Name) {
			return a.Name, nil
		}
	}
	sel, _ := rankActions(rest, quotedPart(trigger)+" "+reply, nil, profStandard)
	if len(sel) == 0 {
		return "", nil
	}
	if len(sel) > 4 {
		sel = sel[:4]
	}
	if !roleUsable("action_evaluation") {
		return "", nil
	}
	a, p := selectAction(n, trigger, reply, sel)
	for _, x := range sel {
		if strings.EqualFold(x.Name, a) {
			docWrite("action", fmt.Sprintf("%s committed to something off the shortlist: %s (found among %d close ones)", n.Name, x.Name, len(sel)))
			return x.Name, p
		}
	}
	return "", nil
}

// ---------------------------------------------------------------- the dynamic part

type ctxSection struct {
	key      string
	title    string
	items    []string
	text     string
	evict    int // eviction order: 1 goes first; 0 = critical, never evicted
	minItems int // items kept when trimming (the most relevant first)
}

func (s *ctxSection) render() string {
	if s.text == "" && len(s.items) == 0 {
		return ""
	}
	var b strings.Builder
	if s.title != "" {
		b.WriteString(s.title)
		b.WriteString(":\n")
	}
	if s.text != "" {
		b.WriteString(strings.TrimSpace(s.text))
		b.WriteString("\n")
	}
	for _, it := range s.items {
		b.WriteString("- ")
		b.WriteString(strings.TrimSpace(it))
		b.WriteString("\n")
	}
	return b.String()
}

// critical notes: kept whatever the budget (what they came to say, a quest, money, a fight, naming, posture...)
var criticalNoteRe = regexp.MustCompile(`(?i)^\[(FIRST LINE|WHY YOU CAME|PEOPLE HERE)\]|quest|mission|job you|the job|owe|debt|paid|payment|agreed|deal|business|visit|came (here|over|to)|captive|hostage|gun|fight|danger|scared|police|wanted|whisper|sneak|quiet|hand in hand|holding (hands|hand)|don'?t know (their|his|her) name|you know (him|her|them) as|he/him|she/her|pronoun|dead|died|hurt|bleeding|wearing|outfit|tried to put on|on duty|your boss|customer|driving|you'?re in (the|a|his|her) car|introduce`)

func noteRank(note string, words map[string]bool) (critical bool, score int) {
	if criticalNoteRe.MatchString(note) {
		return true, 100
	}
	return false, overlap(words, ctxWords(note))
}

// compactWorld: one line of world state (where, when, weather), the player and this person; more only when it
// matters (weather that's bad or the topic, vehicles when driving or the topic).
func compactWorld(s *Snapshot, speaker, said string) string {
	if s == nil {
		return ""
	}
	w, raining := weatherNow(s)
	loc := describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
	if l := locationOf(speaker).Text(); l != "" {
		loc = l
	}
	io := "outdoors"
	if s.Player.Interior > 0 {
		io = "indoors"
	}
	wx := shortWeather(w, raining)
	if regexp.MustCompile(`(?i)\b(weather|rain|storm|hot|cold|sun|wind|hurricane|wet)\b`).MatchString(said) || raining {
		wx = w + weatherNextText(s)
		if s.Weather.Rain != nil && !raining {
			wx += "; NOT raining"
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "WORLD: %s | %s | %s | %s, %s\n", clockText(s), loc, io, wx, temperatureText(s, w))
	fmt.Fprintf(&b, "PLAYER: %s\n", truncate(playerText(s), 220))
	return b.String()
}

func shortWeather(w string, raining bool) string {
	w = strings.TrimSpace(w)
	if i := strings.IndexAny(w, ";("); i > 0 {
		w = strings.TrimSpace(w[:i])
	}
	if raining && !strings.Contains(strings.ToLower(w), "rain") {
		w += ", raining"
	}
	return w
}

var vehicleTopicRe = regexp.MustCompile(`(?i)\b(car|cars|drive|driving|ride|vehicle|truck|bike|motorcycle|get in|keys|park|parked|wheels|steal|jack|lift)\b`)
var envTopicRe = regexp.MustCompile(`(?i)\b(sit|seat|chair|lean|drink|bar|counter|table|look at|see that|this place|in here|around here|buy|grab|smoke|use|over there|that thing|menu|machine|bench)\b`)
var numberTopicRe = regexp.MustCompile(`(?i)\b(number|digits|call|text|phone|contact|reach you|hit me up)\b`)

// compileDialogueContext: the compact dynamic part (data["Compiled"]) and the action shortlist, within the
// profile's budget. data is the same map the old prompt used; nothing in it is lost (the old layout can be
// rendered from it for comparison).
func compileDialogueContext(n NPC, s *Snapshot, speaker, target, trigger string, combat, selfTalk bool, data map[string]any, acts []*ActionDef) *ctxReport {
	t0 := time.Now()
	c := C()
	pc, _ := data["PluginContext"].([]string)
	prof := classifyDialogue(speaker, target, trigger, combat, selfTalk, pc)
	rep := &ctxReport{At: t0, Speaker: npcName(speaker), Target: npcNameOrPlayer(target), Profile: prof, Budget: profileBudget(prof), Sections: map[string]int{}, Eligible: len(acts)}
	said := quotedPart(trigger)
	recentLine := said + " " + firstNonEmptyStr(data["Since"])
	words := ctxWords(recentLine)
	var secs []*ctxSection

	// critical: where and who (compact), them right now, what's on their mind that matters
	secs = append(secs, &ctxSection{key: "world", text: compactWorld(s, speaker, said)})
	you := firstNonEmptyStr(data["SelfNow"])
	if p, _ := data["Packages"].(string); p != "" {
		you += "; doing: " + p
	}
	if items, _ := data["Items"].(string); items != "" && (prof == profTask || prof == profComplex || regexp.MustCompile(`(?i)\b(gun|give|have|got|carry|cash|money|item|pocket)\b`).MatchString(said)) {
		you += "; carrying: " + items
	}
	secs = append(secs, &ctxSection{key: "self", title: "YOU NOW", text: you + "\nOnly say you're sitting, lying or doing something if it says so here."})
	if f, _ := data["FightSides"].(string); f != "" {
		secs = append(secs, &ctxSection{key: "fight", text: "FIGHT: " + f})
	}
	// notes: critical ones always; the rest by relevance
	var crit, rest, justNow []string
	type rn struct {
		t string
		s int
	}
	var ranked []rn
	seen := map[string]bool{}
	for _, l := range pc {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		if strings.HasPrefix(l, "just now:") { // a moment-by-moment event: it belongs with the events (de-duplicated there)
			justNow = append(justNow, strings.TrimSpace(strings.TrimPrefix(l, "just now:")))
			continue
		}
		if cr, sc := noteRank(l, words); cr {
			// critical notes stay, but a long one is kept to its first sentences unless the line is a task
			if prof != profTask && prof != profComplex && estTokens(l) > 110 && !strings.HasPrefix(l, "[PEOPLE HERE]") {
				l = trimSentences(l, 110)
			}
			crit = append(crit, l)
		} else {
			ranked = append(ranked, rn{l, sc})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].s > ranked[j].s })
	for _, r := range ranked {
		rest = append(rest, r.t)
	}
	// (2.2.38) the conversation's open request (asked, not yet done) and what "it" / "there" refers to
	if rn := requestNote(speaker); rn != "" {
		crit = append([]string{rn}, crit...)
	}
	if refs := referencedEntities(n, speaker); len(refs) > 0 && followUpRe.MatchString(said) {
		crit = append(crit, "Named just before in this conversation (what \"it\", \"there\", \"him\", \"her\" most likely mean): "+strings.Join(refs, ", "))
	}
	secs = append(secs, &ctxSection{key: "mind_critical", title: "ON YOUR MIND", items: crit})
	secs = append(secs, &ctxSection{key: "mind", title: "ALSO ON YOUR MIND", items: rest, evict: 4, minItems: 0})

	// the person they're talking to
	if !selfTalk {
		var tb strings.Builder
		if f, _ := data["Familiarity"].(string); f != "" {
			tb.WriteString(f + "\n")
		}
		if t, _ := data["TargetPublic"].(string); t != "" {
			tb.WriteString(t + "\n")
		}
		if target == "player" {
			if pb, _ := data["PlayerBio"].(string); pb != "" && prof != profSimple {
				tb.WriteString(truncate(pb, 400) + "\n")
			}
		}
		if tb.Len() > 0 {
			secs = append(secs, &ctxSection{key: "target", title: "ABOUT " + strings.ToUpper(firstNonEmptyStr(data["TargetName"])), text: tb.String()})
		}
	}
	// people around: compact, closest first; the recipient line is always there
	if nb, _ := data["Nearby"].(string); nb != "" {
		lines := strings.Split(strings.TrimSpace(nb), "\n")
		keepN := map[ctxProfile]int{profSimple: 3, profAmbient: 4, profStandard: 5, profTask: 5, profComplex: 7}[prof]
		var out []string
		for i, l := range lines {
			if i >= keepN && !strings.Contains(l, firstNonEmptyStr(data["TargetName"])) {
				continue
			}
			out = append(out, truncate(strings.TrimLeft(l, "- "), 150))
		}
		secs = append(secs, &ctxSection{key: "people", title: "PEOPLE AROUND ([P1].. are IDs for GoOver)", items: out, evict: 4, minItems: 2})
	}
	if r, _ := data["Relations"].(string); r != "" && prof != profSimple {
		secs = append(secs, &ctxSection{key: "relations", title: "PEOPLE YOU KNOW", text: r, evict: 6})
	}
	// events: one list (recent events + what just happened + said since), duplicates out
	var evs []string
	evSeen := map[string]bool{}
	addEv := func(l string) {
		l = strings.TrimSpace(strings.TrimLeft(l, "- "))
		if l == "" || strings.Contains(l, "ViceNet_") || strings.Contains(strings.ToLower(l), "got package") {
			return // technical events: their meaning is in "you now"
		}
		k := strings.ToLower(l)
		if len(k) > 60 {
			k = k[:60]
		}
		if evSeen[k] {
			return
		}
		evSeen[k] = true
		evs = append(evs, l)
	}
	for _, j := range justNow {
		addEv(j)
	}
	if hs, ok := data["Happenings"].([]string); ok {
		for _, h := range hs {
			addEv(h)
		}
	}
	if e, _ := data["Events"].(string); e != "" {
		for _, l := range strings.Split(e, "\n") {
			addEv(l)
		}
	}
	rep.Events = len(evs)
	secs = append(secs, &ctxSection{key: "events", title: "RECENTLY (you saw or heard it)", items: evs, evict: 6, minItems: 2})
	if sn, _ := data["Since"].(string); sn != "" {
		lines := strings.Split(strings.TrimSpace(sn), "\n")
		maxEx := clampInt(c.CtxMaxExchanges, 2, 30, 8)
		if len(lines) > maxEx {
			lines = lines[len(lines)-maxEx:]
		}
		secs = append(secs, &ctxSection{key: "since", title: "SAID AND DONE SINCE YOU LAST SPOKE", text: strings.Join(lines, "\n")})
	}
	// memories: ranked already by recall; capped by profile; history questions get more
	maxMem := clampInt(c.CtxMaxMemories, 0, 20, 4)
	switch prof {
	case profSimple:
		maxMem = min(maxMem, 1)
	case profAmbient:
		maxMem = min(maxMem, 2)
	case profComplex:
		maxMem = max(maxMem, 6)
	}
	var mems []string
	if rc, ok := data["Recalled"].([]Recalled); ok {
		for _, m := range rc {
			if len(mems) >= maxMem {
				break
			}
			mems = append(mems, m.Content+" ("+m.Ago+")")
		}
	}
	rep.Memories = len(mems)
	if d := diaryForLine(n, said, mems); d != "" && prof != profSimple && prof != profAmbient { // (2.2.38)
		secs = append(secs, &ctxSection{key: "diary", title: "WHAT YOU WROTE IN YOUR DIARY LATELY (how you feel about it; private)", text: d, evict: 6})
	}
	secs = append(secs, &ctxSection{key: "memories", title: "MEMORIES THAT COME TO MIND (only if they fit what's said now; who said or did what stays as remembered; a look or reaction they don't mention, you didn't see: how it struck you is your impression)", items: mems, evict: 7, minItems: 1})
	if lt, ok := data["Lately"].([]Recalled); ok && len(lt) > 0 && prof != profSimple && prof != profAmbient {
		var l []string
		for _, m := range lt {
			l = append(l, m.Content+" ("+m.Ago+")")
		}
		secs = append(secs, &ctxSection{key: "lately", title: "TODAY SO FAR (background, not a topic)", items: l, evict: 5})
	}
	// knowledge: only what the line is about (the database stays whole)
	if c.CtxKnowledge || !c.CtxOptimize {
		if kn, ok := data["Knowledge"].([]string); ok && len(kn) > 0 && prof != profSimple {
			var keep []string
			for _, k := range kn {
				if overlap(words, ctxWords(k)) >= 1 || prof == profComplex {
					keep = append(keep, k)
				}
			}
			secs = append(secs, &ctxSection{key: "knowledge", title: "THINGS YOU KNOW", items: keep, evict: 1})
		}
	}
	// environment and vehicles: only when the moment is about them
	envOn := !c.CtxConditionalEnv || envTopicRe.MatchString(said) || prof == profTask
	if sc, _ := data["Scene"].(string); sc != "" && prof != profSimple {
		secs = append(secs, &ctxSection{key: "scene", title: "THIS SPOT", text: truncate(sc, 240), evict: 2})
	}
	if envOn {
		if si, _ := data["SceneItems"].(string); si != "" {
			secs = append(secs, &ctxSection{key: "scene_items", title: "THINGS AROUND HERE", text: si, evict: 2})
		}
		if lt, _ := data["LocalThings"].(string); lt != "" {
			secs = append(secs, &ctxSection{key: "local", title: "THINGS YOU CAN DO HERE (LocalInteraction with the ID makes you really do it)", text: lt, evict: 2})
		}
		if pm, _ := data["PlaceMood"].(string); pm != "" {
			secs = append(secs, &ctxSection{key: "place", title: "THIS PLACE", text: pm, evict: 2})
		}
	}
	inVeh := false
	if s != nil {
		if p, ok := s.ped(speaker); ok {
			inVeh = p.Veh
		}
	}
	if !c.CtxConditionalVehicles || vehicleTopicRe.MatchString(said) || inVeh {
		if ca, _ := data["CarsAround"].(string); ca != "" {
			secs = append(secs, &ctxSection{key: "vehicles", title: "CARS AROUND (IDs for GetInCar and HijackCarForPlayer)", text: ca, evict: 3})
		}
	}
	if pn, _ := data["PhoneNumbers"].(string); pn != "" && numberTopicRe.MatchString(said) {
		secs = append(secs, &ctxSection{key: "numbers", title: "PHONE NUMBERS YOU KNOW (say it and use GiveContactToPlayer / ShareNumber; never make one up)", text: pn})
	}
	if prof == profTask || prof == profComplex {
		if u, _ := data["Usual"].(string); u != "" {
			secs = append(secs, &ctxSection{key: "usual", title: "YOUR USUAL DAY", text: u, evict: 3})
		}
	}
	if un, _ := data["Unfamiliar"].(string); un != "" {
		secs = append(secs, &ctxSection{key: "unfamiliar", title: "OUT OF YOUR AREA", text: un, evict: 3})
	}
	if sh, _ := data["Shelter"].(string); sh != "" {
		secs = append(secs, &ctxSection{key: "shelter", text: sh, evict: 3})
	}

	// things they'll never forget (in the cached part): the ones about who they're talking to and what's said
	// first, capped by profile
	if pm, ok := data["PersistentMemories"].([]string); ok && len(pm) > 0 {
		capN := map[ctxProfile]int{profSimple: 3, profAmbient: 4, profStandard: 6, profTask: 6, profComplex: 10}[prof]
		tn := strings.ToLower(firstNonEmptyStr(data["TargetName"]))
		type pr struct {
			m string
			s int
		}
		var l []pr
		for i, m := range pm {
			sc := overlap(words, ctxWords(m))*2 - i/4
			if tn != "" && strings.Contains(strings.ToLower(m), strings.Fields(tn + " x")[0]) {
				sc += 5
			}
			l = append(l, pr{m, sc})
		}
		sort.SliceStable(l, func(i, j int) bool { return l[i].s > l[j].s })
		var keep []string
		for i := 0; i < len(l) && i < capN; i++ {
			keep = append(keep, l[i].m)
		}
		data["PersistentMemories"] = keep
	}

	// actions: ranked, compact
	needCars, needLocal, needNumbers := false, false, false
	if len(acts) > 0 {
		var sel, rst []*ActionDef
		mand := map[string]bool{}
		if c.CtxDynamicActions {
			sel, rst, mand, rep.Retrieval = retrieveActions(n, speaker, target, said, acts, you, pc, prof)
		} else {
			sel = acts
		}
		rep.selectedActs, rep.excludedActs = sel, rst
		var lines, mlines []string
		for _, a := range sel {
			line := actMetaOf(a).compact
			// a mod's action, shortlisted: its full parameter definitions now (enumerations are never sent for
			// actions that aren't on the shortlist); the original schema still validates at run time
			if strings.HasPrefix(a.Source, "api:") && a.Params != "" && actionMetaFromMod(a.Name).compact == "" {
				line += " PARAMS: " + truncate(a.Params, 700)
			}
			if mand[a.Name] {
				mlines = append(mlines, line)
			} else {
				lines = append(lines, line)
			}
			rep.Selected = append(rep.Selected, a.Name)
			// what an action needs to be used right goes in with it (its IDs come from these lists)
			if strings.Contains(a.Params, "Cars around") {
				needCars = true
			}
			if strings.Contains(a.Params, "Things you can do here") {
				needLocal = true
			}
			if a.Name == "GiveContactToPlayer" || a.Name == "ShareNumber" {
				needNumbers = true
			}
		}
		rep.Excluded = len(rst)
		// mandatory ones (what the player asked for) are never cut; the rest are, lowest-ranked first
		if len(mlines) > 0 {
			secs = append(secs, &ctxSection{key: "actions_required", title: "ACTIONS AVAILABLE (for what was just asked)", items: mlines})
		}
		if len(lines) > 0 {
			t := "ACTIONS AVAILABLE"
			if len(mlines) > 0 {
				t = "OTHER ACTIONS AVAILABLE"
			}
			secs = append(secs, &ctxSection{key: "actions", title: t, items: lines, evict: 5})
		}
		addDeps(&secs, data, needCars, needLocal, needNumbers)
	}

	// mods' decorators that ask to be in dialogue (or belong to a shortlisted action, or match the topic):
	// evaluated for this speaker; an essential one is never cut, the rest are budgeted like the other parts,
	// trimmed at a sentence boundary (never cut mid-way)
	if dl := dialogueDecorators(speaker, said, rep.Selected); len(dl) > 0 {
		var ess, opt []string
		for _, d := range dl {
			if d.essential {
				ess = append(ess, d.text)
			} else {
				opt = append(opt, d.text)
			}
		}
		secs = append(secs, &ctxSection{key: "mods_essential", title: "FROM MODS", items: ess})
		secs = append(secs, &ctxSection{key: "mods", title: "ALSO FROM MODS", items: opt, evict: 4})
	}

	// the budget: the static part (system + history) counts too
	fixed := estTokens(renderPrompt("dialogue_system_compact", data)) + estTokens(compactHistoryText(n))
	task := 260 // the "your turn" part: the line, the format reminder
	total := func() int {
		t := fixed + task + estTokens(said)
		for _, s := range secs {
			t += estTokens(s.render())
		}
		return t
	}
	for evict := 1; evict <= 8 && total() > rep.Budget; evict++ {
		for _, s := range secs {
			if s.evict != evict {
				continue
			}
			for len(s.items) > s.minItems && total() > rep.Budget {
				s.items = s.items[:len(s.items)-1]
			}
			if total() > rep.Budget && s.minItems == 0 && (s.text != "" || len(s.items) > 0) {
				s.text, s.items = "", nil
				rep.Evicted = append(rep.Evicted, s.key)
			} else if len(s.items) == s.minItems && s.minItems > 0 && total() > rep.Budget {
				rep.Evicted = append(rep.Evicted, s.key+" (trimmed)")
			}
		}
	}
	var b strings.Builder
	for _, s := range secs {
		if r := s.render(); r != "" {
			b.WriteString(r)
			b.WriteString("\n")
			rep.Sections[s.key] = estTokens(r)
		}
	}
	data["Compiled"] = strings.TrimSpace(b.String())
	data["CtxProfile"] = string(prof)
	if len(rep.Selected) > 0 {
		names := strings.Join(rep.Selected, ", ")
		data["ActionNames"] = names
	} else {
		data["ActionNames"] = ""
		data["EmbeddedActions"] = false
	}
	rep.Sections["system+history"] = fixed
	rep.Estimated = total()
	rep.CompileMS = float64(time.Since(t0).Microseconds()) / 1000
	return rep
}

func firstNonEmptyStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// compactHistoryBlock: the history as an append-only block (it only grows from an anchor, so the provider's
// prefix cache keeps hitting), restarted once it's twice the recent-exchange limit.
func compactHistoryBlock(n NPC) string {
	h := n.History
	maxL := clampInt(C().CtxMaxExchanges, 2, 30, 8) * 2
	anchorMu.Lock()
	a, ok := anchors["c:"+n.Key]
	if !ok || a > len(h) || len(h)-a > maxL*2 {
		a = max(0, len(h)-maxL)
		anchors["c:"+n.Key] = a
	}
	anchorMu.Unlock()
	var b strings.Builder
	for _, l := range h[a:] {
		b.WriteString(l.Speaker + ": " + l.Text + "\n")
	}
	return b.String()
}

// compactHistoryText: the history block as the compact mode sends it (for the estimate).
func compactHistoryText(n NPC) string {
	h := n.History
	maxL := clampInt(C().CtxMaxExchanges, 2, 30, 8) * 2
	if len(h) > maxL {
		h = h[len(h)-maxL:]
	}
	var b strings.Builder
	for _, l := range h {
		b.WriteString(l.Speaker + ": " + l.Text + "\n")
	}
	return b.String()
}

// ---- mods' own metadata (POST /api/v1/actions: compactDescription, intentTags, categoryTags, contextRequirements)

type modActMeta struct {
	compact, intents, required string
	priority                   int
	examples                   string
	always                     bool
}

var (
	modMetaMu sync.Mutex
	modMeta   = map[string]modActMeta{}
)

func setActionMetaFromMod(name, compact string, intents, tags []string) {
	setActionMetaFull(name, apiActionMeta{Compact: compact, IntentTags: intents, ContextTags: tags})
}

// apiActionMeta: what a mod may send with POST /api/v1/actions (all optional).
type apiActionMeta struct {
	Compact         string   `json:"compactDescription"`
	IntentTags      []string `json:"intentTags"`
	ContextTags     []string `json:"contextTags"`
	CategoryTags    []string `json:"categoryTags"`
	Priority        int      `json:"priority"`
	Examples        []string `json:"examples"`
	RequiredContext []string `json:"requiredContext"`
	AlwaysInclude   bool     `json:"alwaysInclude"`
}

func setActionMetaFull(name string, m apiActionMeta) {
	quote := func(l []string) string {
		var pats []string
		for _, t := range l {
			if t = strings.TrimSpace(t); t != "" {
				pats = append(pats, regexp.QuoteMeta(strings.ToLower(t)))
			}
		}
		return strings.Join(pats, "|")
	}
	modMetaMu.Lock()
	modMeta[name] = modActMeta{compact: strings.TrimSpace(m.Compact), intents: quote(append(append(m.IntentTags, m.ContextTags...), m.CategoryTags...)),
		required: quote(m.RequiredContext), priority: m.Priority, examples: strings.Join(m.Examples, " "), always: m.AlwaysInclude}
	modMetaMu.Unlock()
	invalidateActionIndex(name)
}

// invalidateActionIndex: an action was registered, changed or removed: its retrieval metadata is derived again
// on next use (a removed one is never eligible, so it never reaches a line).
func invalidateActionIndex(name string) {
	actMetaMu.Lock()
	delete(actMeta, name)
	actMetaMu.Unlock()
}

func dropActionMetaFromMod(name string) {
	modMetaMu.Lock()
	delete(modMeta, name)
	modMetaMu.Unlock()
	invalidateActionIndex(name)
}

func actionMetaFromMod(name string) modActMeta {
	modMetaMu.Lock()
	defer modMetaMu.Unlock()
	return modMeta[name]
}

// pendingCtx: speaker name -> the report of the dialogue call about to be made (recordCall attaches it).
var pendingCtx sync.Map

// ctxCallInfo: the breakdown kept with the AI call.
type ctxCallInfo struct {
	Profile   string           `json:"profile"`
	Budget    int              `json:"budget_tokens"`
	Estimated int              `json:"estimated_tokens"`
	Sections  map[string]int   `json:"section_tokens"`
	Eligible  int              `json:"eligible_actions"`
	Selected  int              `json:"selected_actions"`
	Excluded  int              `json:"excluded_actions"`
	Memories  int              `json:"memories"`
	Events    int              `json:"events"`
	CompileMS float64          `json:"compile_ms"`
	Evicted   []string         `json:"evicted,omitempty"`
	Retrieval *retrievalReport `json:"action_retrieval,omitempty"`
}

// compactDialogueMessages: the compact layout in the same cache order: the stable system part (rules, then who
// they are) [cache], the recent history [cache], then the compiled dynamic part.
func compactDialogueMessages(n NPC, data map[string]any) []Msg {
	if _, ok := data["voice_lines"]; !ok {
		data["voice_lines"] = voiceLines(n, 3)
	}
	msgs := []Msg{{Role: "system", Content: renderPrompt("dialogue_system_compact", data), Cache: true}}
	if h := compactHistoryBlock(n); h != "" {
		msgs = append(msgs, Msg{Role: "user", Content: "## Your recent conversation (oldest first)\n" + h, Cache: true})
		msgs = append(msgs, Msg{Role: "assistant", Content: "(I remember.)"})
	}
	msgs = append(msgs, Msg{Role: "user", Content: renderPrompt("dialogue_user_compact", data)})
	if !C().PromptCaching {
		for i := range msgs {
			msgs[i].Cache = false
		}
	}
	return msgs
}

func msgsText(m []Msg) string {
	var b strings.Builder
	for _, x := range m {
		b.WriteString("[" + x.Role + "]\n" + fmt.Sprint(x.Content) + "\n\n")
	}
	return b.String()
}

func medianInt(l []int) int {
	if len(l) == 0 {
		return 0
	}
	c := append([]int(nil), l...)
	sort.Ints(c)
	return c[len(c)/2]
}

type decoOut struct {
	text      string
	essential bool
	priority  int
}

// dialogueDecorators: the mods' decorators that belong in this line.
func dialogueDecorators(speaker, said string, selected []string) []decoOut {
	decoMu.RLock()
	var ds []*Decorator
	for _, d := range decorators {
		if d.Source != "builtin" && d.fn != nil && (d.IncludeInDialogue || d.Essential || len(d.Actions) > 0 || len(d.Topics) > 0) {
			ds = append(ds, d)
		}
	}
	decoMu.RUnlock()
	if len(ds) == 0 {
		return nil
	}
	low := strings.ToLower(said)
	sel := map[string]bool{}
	for _, a := range selected {
		sel[strings.ToLower(a)] = true
	}
	st := npcStates(speaker)
	var out []decoOut
	for _, d := range ds {
		want := d.IncludeInDialogue || d.Essential
		for _, a := range d.Actions {
			if sel[strings.ToLower(a)] {
				want = true
			}
		}
		if len(d.Topics) > 0 {
			hit := false
			for _, t := range d.Topics {
				if t != "" && strings.Contains(low, strings.ToLower(t)) {
					hit = true
				}
			}
			if !hit && len(d.Actions) == 0 {
				want = false
			} else if hit {
				want = true
			}
		}
		if len(d.NPCStates) > 0 {
			ok := false
			for _, x := range d.NPCStates {
				if st[strings.ToLower(x)] {
					ok = true
				}
			}
			want = want && ok
		}
		if !want {
			continue
		}
		v, err := d.fn([]any{speaker})
		if err != nil || v == nil {
			continue
		}
		txt := strings.TrimSpace(fmt.Sprint(v))
		if txt == "" || txt == "<nil>" {
			continue
		}
		if d.TokenBudget > 0 && estTokens(txt) > d.TokenBudget {
			txt = trimSentences(txt, d.TokenBudget)
		}
		out = append(out, decoOut{text: d.Name + ": " + txt, essential: d.Essential, priority: d.Priority})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].priority > out[j].priority })
	return out
}

// trimSentences: whole sentences up to about budget tokens (never a sentence cut in half).
func trimSentences(s string, budget int) string {
	var b strings.Builder
	start := 0
	for i, r := range s {
		if r == '.' || r == '!' || r == '?' || r == '\n' {
			sent := s[start : i+1]
			if estTokens(b.String()+sent) > budget && b.Len() > 0 {
				break
			}
			b.WriteString(sent)
			start = i + 1
		}
	}
	if b.Len() == 0 {
		return s // one long sentence: kept whole rather than cut
	}
	return strings.TrimSpace(b.String())
}

// npcStates: simple state words a decorator can ask for.
func npcStates(id string) map[string]bool {
	out := map[string]bool{}
	n := npcSnapshot(id)
	if isCompanionNPC(n) {
		out["companion"] = true
	}
	if w := currentWorld(); w != nil {
		if p, ok := w.ped(id); ok {
			out["in_vehicle"] = p.Veh
			out["on_foot"] = !p.Veh
			out["combat"] = p.Combat
		}
	}
	if n.Police {
		out["police"] = true
	}
	if isEmployee(id) {
		out["at_work"] = true
		out["employee"] = true
	}
	return out
}

var customWarned sync.Once

// legacyDialogueCustomized: the old dialogue prompts were edited (by you or a mod): the compact layout would
// ignore those edits (decorators called in them, rules added), so the old layout is used as edited.
func legacyDialogueCustomized() bool {
	for _, nm := range []string{"dialogue_system", "dialogue_user", "submodules/character", "submodules/voice", "submodules/rules"} {
		if t := promptText(nm); t != "" && strings.TrimSpace(t) != strings.TrimSpace(defaultPrompts[nm]) {
			customWarned.Do(func() {
				docWrite("prompt", "the dialogue prompt "+nm+" was edited: dialogue lines use the old layout (with your edits) instead of the compact one; edit dialogue_system_compact / dialogue_user_compact to customise the compact layout")
			})
			return true
		}
	}
	return false
}

// addDeps (2.2.38): the lists a shortlisted action takes its IDs from, if they aren't in already.
func addDeps(secs *[]*ctxSection, data map[string]any, cars, local, numbers bool) {
	has := map[string]bool{}
	for _, s := range *secs {
		has[s.key] = true
		if (s.key == "vehicles" && cars) || (s.key == "local" && local) || (s.key == "numbers" && numbers) {
			s.evict = 0 // a shortlisted action needs it: not cut
		}
	}
	if cars && !has["vehicles"] {
		if ca, _ := data["CarsAround"].(string); ca != "" {
			*secs = append(*secs, &ctxSection{key: "vehicles", title: "CARS AROUND (IDs for GetInCar and HijackCarForPlayer)", text: ca})
		}
	}
	if local && !has["local"] {
		if lt, _ := data["LocalThings"].(string); lt != "" {
			*secs = append(*secs, &ctxSection{key: "local", title: "THINGS YOU CAN DO HERE (LocalInteraction with the ID makes you really do it)", text: lt})
		}
	}
	if numbers && !has["numbers"] {
		if pn, _ := data["PhoneNumbers"].(string); pn != "" {
			*secs = append(*secs, &ctxSection{key: "numbers", title: "PHONE NUMBERS YOU KNOW (never make one up)", text: pn})
		}
	}
}

// conciseDesc (2.2.38): the first sentence, and if that's long, its first complete clause (at a ":", ";", " - " or
// ", "), never a word cut in half and never "...".
func conciseDesc(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 140 {
		return s
	}
	for _, sep := range []string{": ", "; ", " - ", " (", ", "} {
		if i := strings.Index(s, sep); i >= 30 && i <= 140 {
			return strings.TrimSpace(s[:i]) + "."
		}
	}
	if i := strings.LastIndex(s[:140], " "); i > 40 {
		return strings.TrimSpace(s[:i]) + "."
	}
	return s
}

var diaryAskRe = regexp.MustCompile(`(?i)\b(how (are|have) you (been|doing|feeling)|how do you feel|what do you think (of|about)|you okay|are you ok|been thinking|lately|last night|yesterday|the other day|what happened|still mad|still upset|about us|about me)\b`)

// diaryForLine (2.2.38): their latest diary entry (what things meant to them) when the line is about how they've
// been or feel, or about someone or something the entry is about; not when a recalled memory already carries it.
func diaryForLine(n NPC, said string, mems []string) string {
	if len(n.Diary) == 0 || said == "" {
		return ""
	}
	e := n.Diary[len(n.Diary)-1]
	if time.Since(e.Time) > 72*time.Hour {
		return ""
	}
	for _, m := range mems {
		if strings.Contains(m, truncate(e.Text, 40)) {
			return ""
		}
	}
	rel := diaryAskRe.MatchString(said)
	if !rel {
		ew := ctxWords(e.Text)
		hits := 0
		for w := range ctxWords(said) {
			if len(w) >= 4 && ew[w] {
				hits++
			}
		}
		rel = hits >= 2
	}
	if !rel {
		return ""
	}
	return truncate(e.Text, 360)
}
