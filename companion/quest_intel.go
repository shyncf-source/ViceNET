package main

// (2.2.7) Quests, phase 3: IntelEngine writes the jobs. Now and then (Quests > Settings: at most one every
// quest_intel_minutes of real time) one of your contacts texts you a job of their own: written from who they are,
// how they stand with you, the people they know (persistent people ViceNet keeps, by their real IDs) and real
// places (theirs, yours, and named places near you). It may only use steps the game can check (phases 1 to 3),
// and it goes through the same validation as any quest: a job naming a place ViceNet can't find, a person it
// doesn't keep, or a step it can't check is sent back once with the reason, then dropped. Nothing is made up
// that the game can't do: no knocking, searching, carrying, items, phone calls.

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

var questIntelLast time.Time

var questIntelWhyAt time.Time

func runQuestIntel() {
	time.Sleep(90 * time.Second) // the world first
	for {
		time.Sleep(time.Minute)
		c := C()
		if !c.QuestsEnabled || !c.QuestIntel || !isConnected() {
			continue
		}
		ip := pluginByID("intel")
		if ip == nil || !pluginEnabled("intel") {
			if time.Since(questIntelWhyAt) > 10*time.Minute {
				questIntelWhyAt = time.Now()
				docWrite("quests", "IntelEngine job held back: the IntelEngine plugin is off (Plugins page)")
			}
			continue
		}
		gap := time.Duration(c.QuestIntelMinutes) * time.Minute
		if gap < 5*time.Minute {
			gap = 5 * time.Minute
		}
		if time.Since(questIntelLast) < gap {
			continue
		}
		s := currentWorld()
		// (2.2.31) why no job came, written down (once every 10 minutes): four hours went by with none and nothing
		// in the log said why
		why := ""
		switch {
		case s == nil:
			why = "the game isn't running"
		case s.Player.Wanted > 0:
			why = "you're wanted"
		case s.Player.Combat || realFightRecent():
			why = "a fight is going on"
		case questCount(QPending) >= c.QuestMaxPending:
			why = fmt.Sprintf("%d offers are already waiting for an answer (the most: %d)", questCount(QPending), c.QuestMaxPending)
		case questCount(QInProgress, QAccepted) >= c.QuestMaxActive:
			why = fmt.Sprintf("%d jobs are already running (the most: %d)", questCount(QInProgress, QAccepted), c.QuestMaxActive)
		}
		if why != "" {
			if time.Since(questIntelWhyAt) > 10*time.Minute {
				questIntelWhyAt = time.Now()
				docWrite("quests", "IntelEngine job held back: "+why)
			}
			continue
		}
		// (2.2.31) no more dice on top of the gap (a 1 in 3 roll every try stretched 40 minutes into hours): once
		// the gap has passed and nothing stands in the way, a job is drafted, at a random minute up to 10 past it
		if time.Since(questIntelLast) < gap+time.Duration(rand.Intn(10))*time.Minute && !questIntelLast.IsZero() {
			continue
		}
		questIntelLast = time.Now()
		if id, err := intelQuest(""); err != nil {
			docWrite("quests", "IntelEngine job: none this time ("+err.Error()+")")
		} else {
			docWrite("quests", "IntelEngine job offered: "+id)
		}
	}
}

// intelGivers: contacts who'd text you a job (not enemies, alive, not with you right now), friends first.
func intelGivers() []NPC {
	var out []NPC
	busy := giversWithOpenJob() // (2.2.40) read once, not once per contact
	for _, n := range personas() {
		if n.Following || n.Guard || busy[n.Key] {
			continue // one job at a time from the same person
		}
		if r := getRelation(n.Key, "player"); !r.Contact || !giverLevelOK(relationLevel(r)) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// giversWithOpenJob (2.2.40): the people with a job of theirs pending, accepted or under way.
func giversWithOpenJob() map[string]bool {
	questMu.Lock()
	defer questMu.Unlock()
	out := map[string]bool{}
	for _, q := range questByID {
		if q.Status == QPending || q.Status == QInProgress || q.Status == QAccepted {
			out[q.GiverKey] = true
		}
	}
	return out
}

func giverLevelOK(level string) bool { return level != "enemy" && level != "stranger" }

// isIntelGiver (2.2.40): the same test as intelGivers for one person (a contact who's no enemy, persistent, not
// with you, no job of theirs out with you), without building the whole list.
func isIntelGiver(n NPC) bool {
	if n.Key == "" || n.VNID == "" || n.Deceased || n.Following || n.Guard {
		return false
	}
	if r := getRelation(n.Key, "player"); !r.Contact || !giverLevelOK(relationLevel(r)) {
		return false
	}
	return !giversWithOpenJob()[n.Key]
}

// intelQuest: IntelEngine writes one job from giverKey ("" = it picks a contact) and offers it. The quest id.
func intelQuest(giverKey string) (string, error) { return intelQuestShaped(giverKey, nil) }

// intelQuestShaped (2.2.23): the same, with the steps fixed (the mission maker or a template).
func intelQuestShaped(giverKey string, sh *intelShape) (string, error) {
	givers := intelGivers()
	casual := sh != nil && sh.Casual
	if casual { // (2.2.39) the companion asking: with you, so not in the contacts' list
		if n, ok := personaByKey(giverKey); ok && companionCasualOK(n) {
			givers = append(givers, n)
		}
	}
	if len(givers) == 0 {
		return "", fmt.Errorf("no contact to give a job")
	}
	var g NPC
	if giverKey != "" {
		found := false
		for _, x := range givers {
			if x.Key == giverKey || x.VNID == giverKey {
				g, found = x, true
			}
		}
		if !found {
			return "", fmt.Errorf("%s can't give a job now (not a contact, with you, already has one out, or an enemy)", giverKey)
		}
	} else {
		g = givers[rand.Intn(len(givers))]
	}
	prompt := intelQuestPrompt(g) + sh.promptText()
	msgs := []Msg{{Role: "user", Content: prompt}}
	var lastErr error
	for try := 0; try < 3; try++ {
		out, err := chat(intelRole(), withLang(msgs), "IntelEngine")
		if err != nil {
			return "", err
		}
		err = sh.check(out)
		var q *Quest
		var offer string
		if err == nil {
			q, offer, err = parseIntelQuestX(out, g, casual)
		}
		if err == nil {
			var c Quest
			if sh != nil && sh.Encounter { // (2.2.36) the giver comes to you: started at once, no text
				q.Source = encounterSource + ":personal"
				encounterBranches(q)
				c, err = createQuest(q, q.Source)
				if err == nil {
					startEncounterQuest(c.ID)
					return c.ID, nil
				}
				dropMissionPeople(q.NewPeople)
				lastErr = err
				msgs = append(msgs, Msg{Role: "assistant", Content: out}, Msg{Role: "user", Content: "That job can't be used: " + err.Error() + ". Fix exactly that and answer the whole JSON again (same format), using only the people, places and steps listed."})
				continue
			}
			c, err = createQuest(q, "intelengine")
			if err == nil {
				if sh != nil && sh.InPerson { // (2.2.38) said face to face, answered in conversation
					c, err = offerQuestInPerson(c.ID, offer)
				} else {
					c, err = offerQuest(c.ID, offer)
				}
				if err != nil {
					_, _ = cancelQuest(c.ID, "couldn't be offered")
					dropMissionPeople(q.NewPeople)
					return "", err
				}
				return c.ID, nil
			}
			dropMissionPeople(q.NewPeople)
		}
		lastErr = err
		msgs = append(msgs, Msg{Role: "assistant", Content: out}, Msg{Role: "user", Content: "That job can't be used: " + err.Error() + ". Fix exactly that and answer the whole JSON again (same format), using only the people, places and steps listed."})
	}
	return "", lastErr
}

type intelQuestJSON struct {
	Title       string                    `json:"title"`
	Why         string                    `json:"why"`
	Offer       string                    `json:"offer_text"`
	Category    string                    `json:"category"`
	Reward      int                       `json:"reward"`
	Hours       float64                   `json:"hours_to_finish"`
	Locations   map[string]*QuestLocation `json:"locations"`
	Objectives  []*QuestObjective         `json:"objectives"`
	Participant []string                  `json:"people"`
	NewPeople   []intelNewPerson          `json:"new_people"` // (2.2.11)
}

func parseIntelQuest(out string, g NPC) (*Quest, string, error) {
	return parseIntelQuestX(out, g, false)
}

// parseIntelQuestX: casual (2.2.39): a companion's small thing: short (no two-day minimum), no travel minimum,
// and companions may be in it, never on the receiving end.
func parseIntelQuestX(out string, g NPC, casual bool) (*Quest, string, error) {
	var j intelQuestJSON
	// (2.2.13) the answer wrapped in a ```json block (or with words around it): just the object
	if a, b := strings.Index(out, "{"), strings.LastIndex(out, "}"); a >= 0 && b > a {
		out = out[a : b+1]
	}
	if err := json.Unmarshal([]byte(looseJSON(out)), &j); err != nil {
		return nil, "", fmt.Errorf("not valid JSON (%v)", err)
	}
	if strings.TrimSpace(j.Why) == "" {
		return nil, "", fmt.Errorf("\"why\" is empty: say why they need it done")
	}
	if strings.TrimSpace(j.Offer) == "" {
		return nil, "", fmt.Errorf("\"offer_text\" is empty")
	}
	if len(j.Objectives) == 0 || len(j.Objectives) > 6 {
		return nil, "", fmt.Errorf("1 to 6 objectives")
	}
	cash := pocketCash(g.Key)
	if j.Reward < 0 {
		j.Reward = 0
	}
	if int64(j.Reward) > cash {
		j.Reward = int(cash)
	}
	// (2.2.7) IDs never show: "Vanessa (vn-0625) hasn't shown her face" was in an offer
	j.Why, j.Offer, j.Title = stripVNIDs(j.Why), stripVNIDs(j.Offer), stripVNIDs(j.Title)
	for _, o := range j.Objectives {
		if o != nil {
			o.Description = stripVNIDs(o.Description)
		}
	}
	q := &Quest{Title: j.Title, Summary: strings.TrimSpace(j.Why), GiverID: g.VNID, Category: firstNonEmpty(j.Category, "favor"),
		Locations: j.Locations, Objectives: j.Objectives, Rewards: QuestReward{Money: j.Reward}}
	// (2.2.10) game time runs about 30 times faster than real time: "2 hours" was 4 real minutes, and jobs failed
	// with "time ran out" while you were still driving there. At least two game days (about 1.5 real hours).
	q.CompletionDurationGameMinutes = int(j.Hours * 60)
	if casual {
		q.Casual = true
		if q.CompletionDurationGameMinutes < 12*60 { // half a game day (about 25 real minutes): a small thing, today
			q.CompletionDurationGameMinutes = 12 * 60
		}
	} else if q.CompletionDurationGameMinutes < 2*24*60 {
		q.CompletionDurationGameMinutes = 2 * 24 * 60
	}
	// (2.2.11) only places that exist in the game: an exact name from the game's own places, or someone's home or
	// work; never coordinates or a made-up name ("Redwood Suites")
	if err := intelPlacesReal(q); err != nil {
		return nil, "", err
	}
	if err := intelCompanionRoles(q, casual || C().CompanionCasualQuests); err != nil {
		return nil, "", err
	}
	// (2.2.11) a job the giver could walk to themselves, and money or things "handed over" in a chat;
	// (2.2.39) a casual one has no travel minimum
	if !casual {
		if err := intelGeography(q, g); err != nil {
			return nil, "", err
		}
	}
	if err := intelTripLength(q); err != nil {
		return nil, "", err
	}
	if err := intelThingsInPerson(q); err != nil {
		return nil, "", err
	}
	// (2.2.13) things in the car come with the car: one step, not "get in, get out, grab the bag, get back in"
	foldCarItems(q)
	// (2.2.10) a car in the story needs the step that gives it ("Drive the Sugoi to the lounge": no car came)
	if err := intelCarSteps(q); err != nil {
		return nil, "", err
	}
	// (2.2.11) the words match the places, start to finish
	if err := intelTextMatches(q, j.Offer); err != nil {
		dropMissionPeople(q.NewPeople)
		return nil, "", err
	}
	// (2.2.11) new people for the job's parts ("new:<key>" in the steps)
	if err := intelMakePeople(q, j.NewPeople); err != nil {
		return nil, "", err
	}
	// (2.2.10) a step's words and its person must match ("Meet Kavya at Rico's" had Vanessa's ID)
	if err := intelNamesMatch(q, g); err != nil {
		dropMissionPeople(q.NewPeople)
		return nil, "", err
	}
	for _, p := range j.Participant {
		if p != "" && p != g.VNID {
			q.Participants = append(q.Participants, QuestParticipant{ActorID: p})
		}
	}
	return q, strings.TrimSpace(j.Offer), nil
}

// intelQuestPrompt: who the giver is, the people and places that exist, and the steps the game can check.
func intelQuestPrompt(g NPC) string {
	r := getRelation(g.Key, "player")
	var b strings.Builder
	fmt.Fprintf(&b, "You write ONE job (a favour or paid work) that %s (ViceNet ID %s) texts %s, in Vice City (GTA VI). It has to be something that person would really need, and something %s can actually do with the steps below, nothing else.\n\n", g.Name, g.VNID, playerName(), playerName())
	fmt.Fprintf(&b, "WHO %s IS:\n%s\nHow they stand with %s: %s.\nCash they have for a reward: $%d.\n", strings.ToUpper(g.Name), truncate(bioText(g), 1400), playerName(), relationLevel(r), pocketCash(g.Key))
	if a := homeOf(g); a != nil && !a.Homeless && (a.X != 0 || a.Y != 0) {
		fmt.Fprintf(&b, "Their home is known (locationType \"home\", actorId %s).\n", g.VNID)
	}
	if e, ok := employeeByKey(g.Key); ok && e.Status == "active" {
		// (2.2.10) they work for the player now: any other job in their bio is an old one
		fmt.Fprintf(&b, "THEIR JOB NOW: they work for %s, as %s at %s. Any other job in their bio is in the past: never write the job around it.\n", playerName(), firstNonEmpty(e.Role, "staff"), e.WorkName)
		if e.Desc != "" {
			fmt.Fprintf(&b, "The job, as %s described it: %s.\n", playerName(), e.Desc)
		}
		if pi := placeInfo(e.WorkName); pi != "" { // (2.2.20)
			fmt.Fprintf(&b, "What %s REALLY is (from %s; it overrides what its name suggests, and the job comes from this): %s\n", e.WorkName, playerName(), pi)
		}
		mgr := ""
		if e.Manager {
			mgr = " As the manager, it's about running the place (staff, customers, takings, trouble at the door)."
			if e.ManagerNotes != "" {
				mgr += " " + playerName() + "'s notes for them as manager: " + e.ManagerNotes + "."
			}
		}
		fmt.Fprintf(&b, "So the job they ask %s for comes from that work: something the place, the role or the people there need, said the way someone in that job talks to their boss.%s\n", playerName(), mgr)
	} else if wp, ok := workplaceOf(g); ok && (wp.LocationCoords[0] != 0 || wp.LocationCoords[1] != 0) {
		fmt.Fprintf(&b, "Their work: %s (locationType \"work\", actorId %s).\n", wp.LocationName, g.VNID)
	}
	// people: the giver's own circle first (they know them), then other people ViceNet keeps
	type who struct {
		n     NPC
		known float64
	}
	var people []who
	ws := currentWorld()
	for _, n := range personas() {
		comp := n.Following || n.Guard || isCompanionNPC(n)
		if n.VNID == "" || n.Deceased || n.Key == g.Key || (comp && !C().CompanionCasualQuests) { // (2.2.15) never your companions; (2.2.39) unless the setting allows it
			continue
		}
		if questPersonOK(n, ws) != "" { // (2.2.26) not down or dead, not a gang member, not someone with a grudge
			continue
		}
		people = append(people, who{n, math.Max(familiarity(g.ID, n.ID), familiarityKeys(g.Key, n.Key))})
	}
	sort.SliceStable(people, func(i, j int) bool { return people[i].known > people[j].known })
	if len(people) > 14 {
		people = people[:14]
	}
	b.WriteString("\nPEOPLE WHO EXIST (use only these, by their exact ID; anyone else doesn't exist):\n")
	for _, p := range people {
		extra := ""
		if a := homeOf(p.n); a != nil && !a.Homeless && (a.X != 0 || a.Y != 0) {
			extra += ", home known"
		}
		if e, ok := employeeByKey(p.n.Key); ok && e.Status == "active" {
			extra += ", works for " + playerName() + " at " + e.WorkName + " (" + firstNonEmpty(e.Role, "staff") + ")"
		} else if wp, ok := workplaceOf(p.n); ok && (wp.LocationCoords[0] != 0 || wp.LocationCoords[1] != 0) {
			extra += ", works at " + wp.LocationName
		}
		if p.n.Following || p.n.Guard || isCompanionNPC(p.n) { // (2.2.39)
			extra += ", " + playerName() + "'s companion, with him now: can be part of it, never on the receiving end (no DeliverItem, TransferMoney, EscortNPC, TransportNPC or RecruitNPC with them)"
		}
		rel := "a stranger to " + strings.Fields(g.Name + " x")[0]
		if p.known >= 0.5 {
			rel = "someone " + strings.Fields(g.Name + " x")[0] + " knows well"
		} else if p.known > 0.05 {
			rel = "someone " + strings.Fields(g.Name + " x")[0] + " knows"
		}
		fmt.Fprintf(&b, "- %s: %s (%s%s)\n", p.n.VNID, p.n.Name, rel, extra)
	}
	if spots := intelPlacesText(g); spots != "" {
		b.WriteString("\nPLACES: " + spots + "\n")
	} else if spots := meetSpotsText(); spots != "" {
		b.WriteString("\nPLACES: " + spots + "\n")
	}
	var places []string
	for _, wp := range workplaceBlipSpots() {
		places = append(places, wp)
	}
	if len(places) > 0 {
		b.WriteString(playerName() + "'s own places: " + strings.Join(places, "; ") + ".\n")
	}
	b.WriteString("\nSTEPS THE GAME CAN CHECK (the only things a job can ask for):\n")
	for _, name := range sortedKeys(objHandlers) {
		h := objHandlers[name]
		if !h.supported() {
			continue
		}
		var ps []string
		for _, p := range h.Params {
			req := ""
			if p.Required {
				req = ", required"
			}
			ps = append(ps, fmt.Sprintf("%s (%s%s): %s", p.Name, p.Type, req, p.Desc))
		}
		fmt.Fprintf(&b, "- %s: %s Params: %s\n", name, h.Desc, strings.Join(ps, "; "))
	}
	fmt.Fprintf(&b, `
RULES:
- Grounded in who %s is and what's going on in their life (their bio, their work, the people they know). Ordinary, believable Vice City: a ride, a word with someone, getting someone to agree to something, finding something out, bringing two people together, showing up somewhere, checking on someone. Gritty is fine.
- Every step must be doable with the steps above, in order. Nothing outside them: no knocking on doors, searching, picking locks, phone calls, photos, cars to steal. If the job's story needs one of those, pick a different job.
- Money or a thing changing hands (paying, collecting, an envelope, a package, tuition, rent) is ALWAYS its own step: TransferMoney / CollectMoney / AcquireItem / DeliverItem, if listed above. Never a talk, a visit, a report or a text that "pays" or "hands over": those steps refuse money and item words.
- The job has to need the player: its places can be near the giver's home OR near their work, never near both (they pass both every day and would just do it themselves).
- Where the job starts and where it ends are a real trip apart: at least %.0f m (pick places across town from each other, not neighbours).
- Something kept in a car (a wallet in the trunk, a bag on the back seat): an AcquireVehicle step for that car, then an AcquireItem whose item says where it is ("Joel's wallet from the trunk"). Getting in the car gets it; nobody hands it over, and the car doesn't need driving anywhere unless the story needs the car itself moved.
- Every step's description names its real place exactly as in "locations" (or for someone's home or work, calls it their place / their work), and offer_text and why only name those places: no other business, street or landmark, real or made up.
- New people: when a part needs someone who isn't in the list (a bursar, a landlord, a buyer, a clerk), make them in "new_people": [{"key":"bursar","name":"First Last","gender":"man|woman","role":"the bursar at the college","about":"one line"}] and use "new:bursar" as their actorId. They have no home or work: their step needs a "locationKey" to a place from PLACES. Prefer a new person over reusing someone from the list who'd have no reason to be there. At most 3.
- Someone's car in the story (taking it, moving it, bringing it back): an AcquireVehicle step (ownerId: whose car; the game parks it at the place) and then DeliverVehicle / ProtectVehicle. Never a GoToLocation that just says "drive the car": nothing would give you the car.
- A step about a person (meet, talk, convince, find out, introduce, report in person) gets a "locationKey": where that person is for it (their home, their work, or the place of the step before). The game brings them there.
- Only public places a person can walk into or stand outside without trespassing. Never a police station, prison, military or radar base, airport airside (runway, hangar, tower), power plant, substation, industrial yard, gated or secured site, or gang ground: ViceNet refuses those.
- %s
- IDs (vn-...) go ONLY in params and "people": never in "why", "offer_text" or a step's "description" (people don't talk in IDs).
- People by their exact ID from the list (actorId / otherId). Places in "locations": {"key": {"place": "exact name from PLACES"}} or {"key": {"locationType": "home" or "work", "actorId": "vn-..."}}. Steps use those keys.
- "why" says why %s needs this, plainly (it's shown to %s before they accept). "offer_text" is the text %s sends, in their own voice, saying what and why.
- Reward: $0 for a favour between friends, otherwise fair for the work and within their cash. 2 to 4 steps is usual.

Answer only JSON:
{"title":"short","why":"why they need it, one or two sentences","offer_text":"their text to %s","category":"favor | work | personal | business","reward":0,"hours_to_finish":0,"people":["vn-..."],"new_people":[],"locations":{"key":{"place":"..."}},"objectives":[{"type":"...","params":{...},"description":"the step in a few words"}]}`,
		g.Name, C().QuestMinTripM, mealRule, g.Name, playerName(), g.Name, playerName())
	return b.String()
}

// familiarityKeys: how well two persistent people know each other by their keys (0 when unknown).
func familiarityKeys(a, b string) float64 {
	r := getRelation(a, b)
	switch relationLevel(r) {
	case "confidant", "close friend":
		return 1
	case "friend":
		return 0.7
	case "acquaintance":
		return 0.4
	case "met once":
		return 0.15
	}
	return 0
}

// workplaceBlipSpots: the player's places, by name (for the job writer).
func workplaceBlipSpots() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range activeEmployees() {
		k := strings.ToLower(e.WorkName)
		if e.WorkName == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e.WorkName)
	}
	return out
}

var vnIDText = regexp.MustCompile(`\s*[\(\[]?\b[vV][nN]-\d+\b[\)\]]?`)

// stripVNIDs (2.2.7): ViceNet IDs out of words people read ("Vanessa (vn-0625)" -> "Vanessa").
func stripVNIDs(t string) string {
	t = vnIDText.ReplaceAllString(t, "")
	return strings.TrimSpace(strings.ReplaceAll(t, "  ", " "))
}

// intelNamesMatch (2.2.10): a person step whose words name someone else than its actorId/otherId is refused.
func intelNamesMatch(q *Quest, g NPC) error {
	type nm struct{ first, id, name string }
	var known []nm
	add := func(n NPC) {
		if f := strings.Fields(n.Name); len(f) > 0 && len(f[0]) > 2 && n.VNID != "" {
			known = append(known, nm{strings.ToLower(f[0]), n.VNID, n.Name})
		}
	}
	add(g)
	for _, n := range personas() {
		if n.VNID != "" && !n.Deceased {
			add(n)
		}
	}
	for i, o := range q.Objectives {
		if o == nil || personSteps[o.Type] == nil || o.Description == "" {
			continue
		}
		ids := map[string]bool{}
		for _, k := range personSteps[o.Type] {
			if v := pStr(o, k); v != "" {
				ids[v] = true
			}
		}
		if len(ids) == 0 {
			ids[g.VNID] = true
		}
		words := strings.Fields((strings.Map(func(r rune) rune {
			if r == '\'' || r == '.' || r == ',' || r == '!' || r == '?' {
				return ' '
			}
			return r
		}, o.Description)))
		// the first person the words name has to be one of the step's people ("Text Vy that Flor agreed": Vy)
	scan:
		for _, w0 := range words {
			if w0 == "" || !unicode.IsUpper([]rune(w0)[0]) {
				continue // a name is capitalised ("will" isn't Will)
			}
			w := strings.ToLower(w0)
			for _, k := range known {
				if w != k.first && strings.TrimSuffix(w, "s") != k.first {
					continue
				}
				if ids[k.id] {
					break scan
				}
				for id := range ids {
					if n, ok := apiPerson(id); ok && strings.EqualFold(strings.Fields(n.Name + " x")[0], k.first) {
						break scan // someone else with the same first name: fine
					}
				}
				return fmt.Errorf("objective %d (%s) says %q but its person (actorId) is someone else: give it %s's ID (%s), or change the words", i+1, o.Type, k.name, k.name, k.id)
			}
		}
	}
	return nil
}

var carWordsRe = regexp.MustCompile(`(?i)\b(the|her|his|their) (car|ride|truck|van|suv|sedan|coupe|bike|motorcycle|wheels)\b|\bpark (it|the car)\b|\bthe (sugoi|stanier|granger|tailgater|landstalker|[a-z]+ (car|truck|suv))\b`)

// intelCarSteps (2.2.10): a step whose words drive or move someone's car needs an AcquireVehicle step at or
// before it.
func intelCarSteps(q *Quest) error {
	have := false
	for i, o := range q.Objectives {
		if o == nil {
			continue
		}
		switch o.Type {
		case "AcquireVehicle":
			have = true
			continue
		case "DeliverVehicle", "ProtectVehicle", "KeepVehicleIntact":
			continue
		}
		if !have && carWordsRe.MatchString(o.Description) {
			return fmt.Errorf("objective %d (%q) is about a car, but nothing gives you that car: add an AcquireVehicle step before it (ownerId: whose car, locationKey: where it's parked) and use DeliverVehicle to take it somewhere", i+1, o.Description)
		}
	}
	return nil
}

// intelPlacesReal (2.2.11): every location is a real place of the game's (exact name), or a person's home/work.
func intelPlacesReal(q *Quest) error {
	for k, l := range q.Locations {
		if l == nil {
			return fmt.Errorf("location %q is empty", k)
		}
		switch strings.ToLower(l.LocationType) {
		case "home", "work":
			if l.ActorID == "" {
				l.ActorID = q.GiverID
			}
			continue
		}
		if strings.TrimSpace(l.Place) == "" {
			return fmt.Errorf("location %q: give a place's exact name from PLACES, or locationType home/work with an actorId (no coordinates)", k)
		}
		found := false
		for _, p := range places {
			if strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(l.Place)) && (p.X != 0 || p.Y != 0) {
				l.Place, l.Label, l.X, l.Y, l.Z = p.Name, p.Name, 0, 0, 0 // the game's own name, resolved later
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("location %q: %q isn't a place in the game; use one from PLACES, exactly as written there", k, l.Place)
		}
	}
	return nil
}

// intelGeography (2.2.11): a job the giver could do on their own way between home and work isn't a job. A job's
// places may be near the giver's home OR near their work, but not both: "Pay the tuition" went from right by
// Vanessa's place to right by her work. (Home and work within 150 m of each other: nothing may be near them.)
func intelGeography(q *Quest, g NPC) error {
	var home, work *[2]float64
	if a := homeOf(g); a != nil && !a.Homeless && (a.X != 0 || a.Y != 0) {
		home = &[2]float64{a.X, a.Y}
	}
	if e, emp := employeeByKey(g.Key); emp && e.Status == "active" && (e.WorkX != 0 || e.WorkY != 0) {
		work = &[2]float64{e.WorkX, e.WorkY}
	} else if wp, ok := workplaceOf(g); ok && (wp.LocationCoords[0] != 0 || wp.LocationCoords[1] != 0) {
		work = &[2]float64{wp.LocationCoords[0], wp.LocationCoords[1]}
	}
	if home == nil || work == nil || len(q.Locations) == 0 {
		return nil
	}
	if math.Hypot(home[0]-work[0], home[1]-work[1]) < 300 {
		return nil // (2.2.15) they live where they work (Brandi): "near home and near work" is one place; near it is fine
	}
	nearHome, nearWork := "", ""
	for k, l := range q.Locations {
		if l == nil {
			continue
		}
		c := *l
		if resolveQuestLocation(q, k, &c) != nil {
			continue // resolve errors are reported later by validateQuest
		}
		if math.Hypot(c.X-home[0], c.Y-home[1]) < 150 {
			nearHome = c.Label
		}
		if math.Hypot(c.X-work[0], c.Y-work[1]) < 150 {
			nearWork = c.Label
		}
	}
	if nearHome != "" && nearWork != "" {
		first := strings.Split(g.Name, " ")[0]
		return fmt.Errorf("this job has a place within 150 m of %s's home (%s) and one within 150 m of their work (%s): they pass both every day and would just do it themselves. Near one of them is fine, not both", first, nearHome, nearWork)
	}
	return nil
}

// (2.2.13) handing over, not talking about money: "convince him to drop the $2k" is a talk about money and fine
var moneyItemRe = regexp.MustCompile(`(?i)\b(pay (him|her|them|it|the|off|for)|paid (him|her|them|it|the)|pays (him|her|them|it|the)|tuition|envelope|package|parcel|hand (it|them|over)|drop (it|them) off|deliver (it|them|the))\b`)

// intelThingsInPerson (2.2.11): money and things change hands with the steps made for it (TransferMoney,
// CollectMoney, AcquireItem, DeliverItem), not with a talk or a text: "pay the tuition" was a ReportBack and was
// done with one message. Esther "gave" an envelope in words, and no hand-over happened.
func intelThingsInPerson(q *Quest) error {
	for i, o := range q.Objectives {
		if o == nil {
			continue
		}
		switch o.Type {
		case "SpeakToNPC", "ReportBack", "MeetNPC", "ReturnToNPC", "GoToLocation", "VisitLocation", "ObtainInformation", "PersuadeNPC":
			if m := moneyItemRe.FindString(o.Description); m != "" {
				return fmt.Errorf("step %d (%s) says %q: money and things are handed over with TransferMoney / CollectMoney / AcquireItem / DeliverItem steps, never a talk, a visit or a text", i+1, o.Type, m)
			}
		}
	}
	return nil
}

var (
	homeWordsRe = regexp.MustCompile(`(?i)\b(home|place|house|apartment|apt|crib|pad|condo|flat)\b`)
	workWordsRe = regexp.MustCompile(`(?i)\b(work|job|shift|post)\b`)
	bizNameRe   = regexp.MustCompile(`\b([A-Z][\w'’]+(?: [A-Z&][\w'’]*){0,3} (?:Autocare|Auto|Autos|Garage|Body Shop|Repair|Bar|Club|Cafe|Café|Diner|Motel|Hotel|Inn|Store|Shop|Market|Lounge|Salon|Station|Restaurant|Grill|Pharmacy|Gym|Motors|Laundromat|Liquor|Pawn|Tattoo))\b`)
)

// intelTextMatches (2.2.11): what a job says matches where it really is, start to finish. "Pick up Esther's
// Intruder from the lot behind the Rico's" had its car at her lab in Ocean Beach, and "Victor's Autocare" (a place
// that doesn't exist) was really Spiral Cafe. Every step with a place has to name that place (or, for someone's
// home or work, call it that); a business named anywhere in the job has to be one of its real places.
func intelTextMatches(q *Quest, offer string) error {
	labels := map[string]string{}
	for k, l := range q.Locations {
		if l == nil {
			continue
		}
		c := *l
		if resolveQuestLocation(q, k, &c) != nil {
			continue
		}
		labels[k] = c.Label
	}
	// (2.2.13) a step may leave its place out (it's shown from the place itself) or call it by a short name
	// ("Rico's" for "Loja of Conveniência Rico's"); what it may not do is name ANOTHER place
	for i, o := range q.Objectives {
		if o == nil {
			continue
		}
		k := pStr(o, "locationKey")
		lab, ok := labels[k]
		if k == "" || !ok || strings.TrimSpace(o.Description) == "" {
			continue
		}
		if other := otherPlaceNamed(o.Description, lab); other != "" {
			return fmt.Errorf("step %d says %q, but its place is %s, not %s: a step only names its own place (%q)", i+1, o.Description, lab, other, lab)
		}
	}
	all := q.Summary + " " + offer + " " + q.Title
	for _, o := range q.Objectives {
		if o != nil {
			all += " " + o.Description
		}
	}
	for _, m := range bizNameRe.FindAllString(all, -1) {
		lm := strings.ToLower(m)
		known := false
		for _, lab := range labels {
			ll := strings.ToLower(lab)
			if strings.Contains(ll, lm) || strings.Contains(lm, ll) {
				known = true
				break
			}
		}
		if !known {
			return fmt.Errorf("the job names %q, which isn't one of its places (%s): only name the places in \"locations\", exactly as written", m, strings.Join(mapValues(labels), ", "))
		}
	}
	return nil
}

// otherPlaceIn: the text names one of the game's places that isn't one of these.
func otherPlaceIn(text string, labels map[string]string) bool {
	lt := strings.ToLower(text)
	for _, p := range places {
		n := strings.ToLower(strings.TrimSpace(p.Name))
		if len(n) < 6 || !strings.Contains(lt, n) {
			continue
		}
		mine := false
		for _, lab := range labels {
			if strings.EqualFold(lab, p.Name) {
				mine = true
			}
		}
		if !mine {
			return true
		}
	}
	return false
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// foldCarItems (2.2.13): an AcquireItem for something in the car (a bag in the trunk) right after the AcquireVehicle
// for that car becomes part of that step: getting in the car gets it. The quest's steps read in the order you'd do
// them ("Take Esther's Intruder (her laundry bag and first-aid kit are in the trunk)", then drive it over).
func foldCarItems(q *Quest) {
	var out []*QuestObjective
	var car *QuestObjective
	for _, o := range q.Objectives {
		if o == nil {
			continue
		}
		if o.Type == "AcquireVehicle" {
			car = o
			out = append(out, o)
			continue
		}
		if car != nil && o.Type == "AcquireItem" && inCarRe.MatchString(pStr(o, "item")+" "+o.Description) {
			if car.Params == nil {
				car.Params = map[string]any{}
			}
			items, _ := car.Params["items"].(string)
			if items != "" {
				items += "; "
			}
			car.Params["items"] = items + pStr(o, "item")
			car.Description = strings.TrimSpace(car.Description) + " (" + strings.TrimSpace(pStr(o, "item")) + " is in it)"
			continue
		}
		if o.Type != "AcquireItem" {
			car = nil // a step in between: later items aren't "right after getting the car"
		}
		out = append(out, o)
	}
	q.Objectives = out
}

var placeWordSkip = map[string]bool{"the": true, "and": true, "of": true, "de": true, "do": true, "da": true, "la": true, "el": true, "los": true, "las": true,
	"bar": true, "club": true, "cafe": true, "café": true, "store": true, "shop": true, "loja": true, "gas": true, "station": true, "hotel": true, "motel": true,
	"market": true, "lounge": true, "restaurant": true, "grill": true, "diner": true, "city": true, "vice": true, "beach": true, "ocean": true, "street": true,
	"conveniência": true, "conveniencia": true, "auto": true, "house": true, "place": true, "center": true, "centre": true, "park": true, "north": true, "south": true,
	"east": true, "west": true, "little": true, "new": true, "old": true, "xero": true, "pharmacy": true, "laundromat": true, "liquor": true}

// placeKeyWords: the words that pick a place out ("Rico's", "Cassava"), not the generic ones ("Loja", "Bar").
func placeKeyWords(name string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(name, func(r rune) bool {
		return r == ' ' || r == ',' || r == '-' || r == '(' || r == ')' || r == '&' || r == '/'
	}) {
		lw := strings.ToLower(strings.Trim(w, ".:;\"'"))
		if len([]rune(lw)) >= 4 && !placeWordSkip[lw] {
			out = append(out, lw)
		}
	}
	return out
}

// otherPlaceNamed: a place other than lab that the text names (a game place's full name, a word that picks one
// out like "Rico's", or a made-up business like "Victor's Autocare"); "" when none.
func otherPlaceNamed(text, lab string) string {
	lt := " " + strings.ToLower(text) + " "
	ll := strings.ToLower(lab)
	mine := map[string]bool{}
	for _, w := range placeKeyWords(lab) {
		mine[w] = true
	}
	hasWord := func(w string) bool {
		i := strings.Index(lt, w)
		for i >= 0 {
			before, after := lt[i-1], byte(' ')
			if i+len(w) < len(lt) {
				after = lt[i+len(w)]
			}
			if !isWordByte(before) && !isWordByte(after) {
				return true
			}
			j := strings.Index(lt[i+1:], w)
			if j < 0 {
				break
			}
			i += j + 1
		}
		return false
	}
	for _, p := range places {
		n := strings.ToLower(strings.TrimSpace(p.Name))
		if n == "" || n == ll || strings.Contains(ll, n) {
			continue
		}
		if len(n) >= 6 && hasWord(n) {
			return p.Name
		}
		for _, w := range placeKeyWords(p.Name) {
			if !mine[w] && strings.Contains(w, "'") && hasWord(w) { // a possessive that names a place: "Rico's"
				return p.Name
			}
		}
	}
	for _, m := range bizNameRe.FindAllString(text, -1) {
		lm := strings.ToLower(m)
		if !strings.Contains(ll, lm) && !strings.Contains(lm, ll) {
			ok := false
			for w := range mine {
				if strings.Contains(lm, w) {
					ok = true
				}
			}
			if !ok {
				return m
			}
		}
	}
	return ""
}

func isWordByte(b byte) bool {
	return b == '\'' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b >= 0x80
}

// intelTripLength (2.2.14): where the job starts and where it ends are a real trip apart (500 m by default, the
// setting quest_min_trip_m): Tasha, who the job ended with, was right there by where it started.
func intelTripLength(q *Quest) error {
	min := C().QuestMinTripM
	if min <= 0 {
		return nil
	}
	var first, last *QuestLocation
	var firstK, lastK string
	for _, o := range q.Objectives {
		if o == nil {
			continue
		}
		k := pStr(o, "locationKey")
		l := q.Locations[k]
		if l == nil {
			continue
		}
		c := *l
		if resolveQuestLocation(q, k, &c) != nil {
			continue
		}
		if first == nil {
			first, firstK = &c, k
		}
		last, lastK = &c, k
	}
	if first == nil || last == nil || firstK == lastK {
		return nil
	}
	if d := math.Hypot(first.X-last.X, first.Y-last.Y); d < min {
		return fmt.Errorf("the job starts at %s and ends at %s, only %.0f m apart: where it starts and where it ends must be at least %.0f m apart (pick an end place further away)", first.Label, last.Label, d, min)
	}
	return nil
}

// intelPlacesText (2.2.15): the places a job can use, picked fresh for each job: 30 real places from all kinds,
// 0.3 to 4 km from where the giver is based, in random order, never one used by the last jobs. It was the 16
// places nearest the player, so every job around Rockridge went to Garage Janjak's.
func intelPlacesText(g NPC) string {
	bx, by := 0.0, 0.0
	if e, ok := employeeByKey(g.Key); ok && e.Status == "active" && (e.WorkX != 0 || e.WorkY != 0) {
		bx, by = e.WorkX, e.WorkY
	} else if a := homeOf(g); a != nil && (a.X != 0 || a.Y != 0) {
		bx, by = a.X, a.Y
	} else if s := currentWorld(); s != nil {
		bx, by = s.Player.X, s.Player.Y
	}
	if bx == 0 && by == 0 {
		return ""
	}
	recent := map[string]bool{}
	qs := allQuests()
	sort.Slice(qs, func(i, j int) bool { return qs[i].CreatedAt.After(qs[j].CreatedAt) })
	for i, q := range qs {
		if i >= 8 {
			break
		}
		for _, l := range q.Locations {
			if l != nil && l.Place != "" {
				recent[strings.ToLower(l.Place)] = true
			}
		}
	}
	want := map[string]bool{"Food & Drink": true, "Entertainment & Leisure": true, "Nature & Landmarks": true, "Shops": true, "Hotels & Motels": true, "Services": true, "Automotive": true, "Health & Beauty": true, "Nightlife": true}
	type pd struct {
		p Place
		d float64
	}
	var l []pd
	seen := map[string]bool{}
	for _, p := range places {
		ln := strings.ToLower(p.Name)
		if p.Name == "" || seen[ln] || recent[ln] || offLimitsPlace(p) != "" || storyHomeName(p.Name) || strings.ContainsAny(p.Name, "?\"") {
			continue
		}
		if strings.Contains(p.Flags, "closed") || strings.Contains(p.Flags, "demolished") || strings.Contains(p.Flags, "may-not-exist") || strings.Contains(p.Flags, "under-construction") {
			continue
		}
		if !want[p.Category] && p.Category != "" {
			continue
		}
		d := math.Hypot(p.X-bx, p.Y-by)
		if d < 300 || d > 4000 {
			continue
		}
		seen[ln] = true
		l = append(l, pd{p, d})
	}
	rand.Shuffle(len(l), func(i, j int) { l[i], l[j] = l[j], l[i] })
	if len(l) > 30 {
		l = l[:30]
	}
	var b []string
	for _, x := range l {
		where := firstNonEmpty(x.p.District, x.p.Area)
		b = append(b, fmt.Sprintf("%s (%s, %s, %.1f km from %s)", x.p.Name, strings.ToLower(strings.TrimSuffix(firstNonEmpty(x.p.Category, "place"), " & Other")), where, x.d/1000, firstWord(g.Name)))
	}
	if len(b) == 0 {
		return ""
	}
	avoid := ""
	if len(recent) > 0 {
		var r []string
		for k := range recent {
			r = append(r, k)
		}
		sort.Strings(r)
		avoid = " Don't reuse the places of the last jobs (" + strings.Join(r, ", ") + ")."
	}
	return "Real places for this job (pick from these, by the exact name; the distance helps keep start and end far apart): " + strings.Join(b, "; ") + "." + avoid + " " + mealRule
}

// intelNoCompanions (2.2.15): your companions are with you: they're never a person in a job (Kavya, at your side,
// was "the one with the money bag at the Marbelle").
func intelNoCompanions(q *Quest) error { return intelCompanionRoles(q, false) }

// (2.2.39) Steps in which the person is on the receiving end (given a thing or money), or that move them away
// from the player (escorted somewhere and left, driven somewhere and dropped off, recruited): never a companion.
var companionNeverIn = map[string]string{
	"DeliverItem":   "would be handed something",
	"TransferMoney": "would be paid",
	"EscortNPC":     "would be taken somewhere and left there",
	"TransportNPC":  "would be dropped off somewhere",
	"RecruitNPC":    "is already with you",
}

// intelCompanionRoles: with companions allowed (the "Companion casual quests" setting), a companion may be part of a
// job, never in a step where they receive something; off: never part of one (2.2.15).
func intelCompanionRoles(q *Quest, allow bool) error {
	if !allow {
		return intelNoCompanionsStrict(q)
	}
	for _, o := range q.Objectives {
		if o == nil {
			continue
		}
		why, bad := companionNeverIn[o.Type]
		if !bad {
			continue
		}
		for _, k := range []string{"actorId", "otherId"} {
			v := pStr(o, k)
			if v == "" || strings.HasPrefix(v, "new:") {
				continue
			}
			if n, ok := apiPerson(v); ok && (n.Following || n.Guard || isCompanionNPC(n)) {
				return fmt.Errorf("%s is %s's companion: in a %s step they %s, and a companion is never on the receiving end of a job. Change that step or use someone else", n.Name, playerName(), o.Type, why)
			}
		}
	}
	if g, ok := apiPerson(q.GiverID); ok && (g.Following || g.Guard || isCompanionNPC(g)) {
		for _, o := range q.Objectives {
			if o != nil && (o.Type == "DeliverItem" || o.Type == "TransferMoney" || o.Type == "DeliverVehicle") && firstNonEmpty(pStr(o, "actorId"), q.GiverID) == q.GiverID {
				return fmt.Errorf("the job is from %s, a companion: it can't end with something given to them (a %s step to them)", g.Name, o.Type)
			}
		}
	}
	return nil
}

func intelNoCompanionsStrict(q *Quest) error {
	chk := func(v string) error {
		if v == "" || strings.HasPrefix(v, "new:") {
			return nil
		}
		if n, ok := apiPerson(v); ok && (n.Following || n.Guard || isCompanionNPC(n)) {
			return fmt.Errorf("%s is %s's companion, with him right now: a companion is never part of a job. Use someone else (or a new person)", n.Name, playerName())
		}
		return nil
	}
	for _, o := range q.Objectives {
		if o == nil {
			continue
		}
		for _, k := range []string{"actorId", "otherId", "ownerId"} {
			if err := chk(pStr(o, k)); err != nil {
				return err
			}
		}
	}
	for _, l := range q.Locations {
		if l != nil {
			if err := chk(l.ActorID); err != nil {
				return err
			}
		}
	}
	for _, p := range q.Participants {
		if err := chk(p.ActorID); err != nil {
			return err
		}
	}
	return nil
}
