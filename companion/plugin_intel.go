package main

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// Intel (after IntelEngine): NPCs carry out errands in the world instead of only talking about them.
//   FetchPerson     walk to someone who's loaded nearby and bring them back to the player
//   DeliverMessage  walk to someone and tell them something (it lands in their memory)
//   (meeting somewhere is a core action since 1.14: ArrangeMeeting, meetings.go)
//   CancelErrand    drop whatever errand they're on
// A Director (optional) starts small stories now and then: a friend who isn't around comes looking for you,
// people pass on gossip about what they saw, a nearby exchange between NPCs, and an ambush (on by default since 2.1.92).
// GTA VI limits: an errand target has to be a person loaded in the world (the game streams peds within a few
// hundred metres); people far away can't be walked to. Nothing teleports.

type intelTask struct {
	ID       int       `json:"id"`
	NPC      string    `json:"npc"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"` // fetch | deliver | meet
	Target   string    `json:"target,omitempty"`
	TName    string    `json:"target_name,omitempty"`
	Message  string    `json:"message,omitempty"`
	Place    string    `json:"place,omitempty"`
	PX, PY   float64   `json:"-"`
	PZ       float64   `json:"-"`
	Stage    string    `json:"stage"` // going | returning | waiting | done | failed
	Started  time.Time `json:"started"`
	Deadline time.Time `json:"deadline"`
	LastCmd  time.Time `json:"-"`
	Note     string    `json:"note,omitempty"`
}

var (
	inMu      sync.Mutex
	inTasks   []*intelTask
	inSeq     int
	inNextDir time.Time
	inLog     []string
)

func inNote(s string) {
	inLog = append(inLog, time.Now().Format("15:04:05")+"  "+s)
	if len(inLog) > 30 {
		inLog = inLog[len(inLog)-30:]
	}
}

func init() {
	registerPlugin(&Plugin{
		ID: "intel", Name: "Intel Engine", Inspired: "IntelEngine",
		Description: "What makes the people around you act on their own. Its Director starts stories from what's on record: friends who come to see you with a reason, texts and group chats, people you've met turning up in their part of town, gossip, arguments and phone calls, visitors at your businesses (partners, inspectors, protection rackets, rival crews), and people who come after you: nemeses with a crew, grudges, off-duty cops, hits on your companions, drive-bys, carjackings. Here you choose which stories happen, who gets picked and where, how often, and you see the log and your nemeses. NPCs also run errands for you: fetch someone, deliver a message.",
		Settings: []PluginSetting{
			{Key: "errand_range", Label: "Errand range (m)", Help: "How far a target may be. The game only keeps people loaded a few hundred metres around you.", Type: "number", Default: 150.0, Min: 30, Max: 400, Step: 10},
			{Key: "errand_timeout_min", Label: "Give up an errand after (real minutes)", Type: "number", Default: 5.0, Min: 1, Max: 30, Step: 1},
			{Key: "meet_wait_min", Label: "Wait at a meeting place for (real minutes)", Type: "number", Default: 10.0, Min: 2, Max: 60, Step: 1},
			{Key: "director", Label: "Director", Help: "Starts small stories around you now and then.", Type: "bool", Default: true},
			{Key: "director_min", Label: "Director looks for a story every (real minutes)", Type: "number", Default: 4.0, Min: 1, Max: 60, Step: 1},
			{Key: "director_chance", Label: "Chance it starts one (0-1)", Type: "number", Default: 0.65, Min: 0, Max: 1, Step: 0.05},
			{Key: "story_seek", Label: "Story: a friend comes looking for you", Help: "A persistent NPC you're on good terms with who isn't around walks up (respawned nearby, out of sight).", Type: "bool", Default: true},
			{Key: "story_gossip", Label: "Story: gossip", Help: "Two people near each other trade what they saw; it goes into both their memories and one brings it up.", Type: "bool", Default: true},
			{Key: "story_npc", Label: "Story: people around you interact", Help: "Hands a beat to the Game Master.", Type: "bool", Default: true},
			{Key: "story_ambush", Label: "Story: ambush", Help: "Armed gang members nearby turn on you.", Type: "bool", Default: true},
			{Key: "story_argument", Label: "Story: an argument nearby", Help: "Two people near you get into it about something (money, a car, an ex, a parking spot). Not about you.", Type: "bool", Default: true},
			{Key: "story_phone", Label: "Story: someone takes a phone call", Help: "Someone near you answers their phone; you hear their side of it.", Type: "bool", Default: true},
			{Key: "story_visit", Label: "Story: someone comes to see someone", Help: "A persistent NPC walks or drives up to meet a person they know who's near you.", Type: "bool", Default: true},
			{Key: "story_cameo", Label: "Story: people you've met turn up around their part of town", Help: "A persistent NPC whose home, work or usual spots are near you shows up (out of sight) and has a scene with someone around: the same name, face, voice and memories.", Type: "bool", Default: true},
			{Key: "story_errand", Label: "Story: someone runs an errand", Help: "Someone near you walks into a shop or up to a stand and buys something, muttering about it.", Type: "bool", Default: true},
			{Key: "story_scuffle", Label: "Story: a fight breaks out", Help: "An argument between two strangers near you turns into a fist fight. Off by default.", Type: "bool", Default: false},
			{Key: "story_routine", Label: "Story: people go about their day", Help: "Someone whose usual day (their schedule) says they should be at work, home, the store or a bar right now heads there, saying so.", Type: "bool", Default: true},
			{Key: "story_carjack", Label: "Story: a carjacking", Help: "A gang member near you pulls a driver out of their car and takes it. Off by default.", Type: "bool", Default: false},
			{Key: "story_grudge", Label: "Story: someone with a grudge comes after you", Help: "A persistent NPC who's your enemy (or really dislikes you) comes looking for you to hurt you: spawned further off, in their car or on foot, and attacks when they reach you.", Type: "bool", Default: true},
			{Key: "ambush_max", Label: "Ambush: at most this many attackers", Type: "number", Default: 10.0, Min: 1, Max: 20, Step: 1},
			{Key: "story_hijack", Label: "Story: someone jacks your car", Help: "You're stopped in your car (a light, traffic): a gang member, dealer or tweaker nearby pulls you out and takes it.", Type: "bool", Default: true},
			{Key: "story_driveby", Label: "Story: drive-bys and shootings", Help: "A gang member shoots out of a car or opens fire on foot: at a rival gang's member nearby, or at you only for something you did to their people (on record).", Type: "bool", Default: true},
			{Key: "story_fistfight", Label: "Story: a fist fight", Help: "Two strangers near you (unarmed) get into it and it comes to blows.", Type: "bool", Default: true},
			{Key: "story_police_hit", Label: "Story: cops come after you for killing one of theirs", Help: "You killed a police officer: some time later, off-duty cops come for you, saying why.", Type: "bool", Default: true},
			{Key: "story_companion_hit", Label: "Story: a hit on one of your companions", Help: "Someone who's an enemy of a companion of yours sends a hitman after them, for a reason in their own memories (no reason on record: no hit).", Type: "bool", Default: true},
			{Key: "story_business", Label: "Story: someone turns up at your business (your employees' workplace)", Help: "Once a game day at most (the chance below), at one of your places, wherever you are: businessmen, the police, a gang after protection money, a rival crew, insurance, a delivery... picked to fit what goes on there. You get a notice and a pin; get within 200 m in the next 8 to 11 minutes and they're there at whatever stage it's reached (just pulled up, waiting, arguing with your people, a fist fight, or a shootout for a racket or rival crew); it plays out and they leave or they're down. Miss it: a notice says how it ended and what it cost, if anything. Your people there know as it happens. (2.1.64)", Type: "bool", Default: true},
			{Key: "prepare_followups", Label: "Business: get what comes next ready before you decide", Help: "Each ending of a visit that leads to a mission has it written and checked while they walk up (one AI call per ending), so it starts the moment it's decided. Off: only the ending you choose is written, after you've decided (it takes a few seconds).", Type: "bool", Default: true},
			{Key: "story_business_max", Label: "Business: at most this many in a gang or rival crew that turns up", Help: "Protection rackets and rival crews: between 3 and this many. Everyone else (business people, the police, deliveries, inspectors) comes in 2s to 4s. (2.1.92)", Type: "number", Default: 10.0, Min: 2, Max: 20, Step: 1},
			{Key: "story_business_daily_pct", Label: "Chance per game day that someone turns up at one of your places (%)", Help: "Rolled once a game day for ALL your places together: at most one visit a day, at one place, and never a second while one is going on. (2.1.64)", Type: "number", Default: 40.0, Min: 0, Max: 100, Step: 5},
			{Key: "story_friend_visit", Label: "Story: a friend comes to see you, or one of your companions", Help: "A persistent friend of yours walks or drives over to you; or a friend of one of your companions comes to see them.", Type: "bool", Default: true},
			{Key: "visit_ask_first", Label: "Friends ask before they come over", Help: "On: the person texts you first and only comes if you say yes; a no or no answer means nobody comes. Only people who have your number can ask, so the others don't come by on their own. Off: they turn up unannounced. People coming after you, missions and plans you made aren't affected.", Type: "bool", Default: true},
			{Key: "hostile_line_m", Label: "Someone coming after you (or a companion) speaks once within (m)", Help: "Their opening line (why they're here) waits until they're this close, so it's never dropped for being too far.", Type: "number", Default: 10.0, Min: 3, Max: 30, Step: 1},
			{Key: "pick_close", Label: "Close friends picked for stories", Help: "Anywhere: wherever you are. Prefer near home/work: four times likelier when you're within 300 m of their home or work, still anywhere otherwise (no fewer stories). Only near home/work: never elsewhere.", Type: "select", Default: "Prefer near home/work", Options: []string{"Anywhere", "Prefer near home/work", "Only near home/work"}},
			{Key: "pick_friends", Label: "Friends picked for stories", Type: "select", Default: "Prefer near home/work", Options: []string{"Anywhere", "Prefer near home/work", "Only near home/work"}},
			{Key: "pick_acq", Label: "Acquaintances picked for stories", Help: "Acquaintances can drop by too (less often than friends).", Type: "select", Default: "Prefer near home/work", Options: []string{"Anywhere", "Prefer near home/work", "Only near home/work"}},
			{Key: "pick_enemies", Label: "Enemies and nemeses picked for stories", Type: "select", Default: "Only near home/work", Options: []string{"Anywhere", "Prefer near home/work", "Only near home/work"}},
			{Key: "pick_gang", Label: "Gang members picked for stories", Help: "Persistent people in a gang (their relationship group or model).", Type: "select", Default: "Only near home/work", Options: []string{"Anywhere", "Prefer near home/work", "Only near home/work"}},
			{Key: "story_texts", Label: "Story: texts and group chats", Help: "Someone texts you, or one of your group chats comes alive among its members.", Type: "bool", Default: true},
			{Key: "hostile_car_pct", Label: "People coming after you arrive by car (%)", Help: "Nemeses, grudges, off-duty cops and hitmen: this share drive up (out of sight, then pull up and get out); the rest come on foot.", Type: "number", Default: 80.0, Min: 0, Max: 100, Step: 5},
			{Key: "visit_reason_ai", Label: "Give each friendly visit a concrete reason (AI)", Help: "Before a friend sets off, the AI picks one ordinary reason from what's on record for them (returning something, a drink after their shift, a favor, news...) and what you can expect. They say it when they walk up. Off: a plain reason from your relationship.", Type: "bool", Default: true},
			{Key: "no_story_wanted", Label: "No stories while you're wanted or fighting", Type: "bool", Default: true},
		},
		Actions: intelActions, Tick: inTick, Context: inContext, Status: inStatus,
		Command: func(p *Plugin, cmd string, args map[string]string) (any, error) {
			switch cmd {
			case "director_now":
				inMu.Lock()
				inNextDir = time.Time{}
				inMu.Unlock()
				kind := strings.TrimSpace(args["story"])
				setStoryAbout(args["about"]) // (2.1.28) background for this one story
				if kind != "" && kind != "any" {
					s := currentWorld()
					if s == nil {
						return nil, fmt.Errorf("the game isn't running")
					}
					f := inStoryByKind(p, s, kind)
					if f == nil {
						return nil, fmt.Errorf("unknown story %q", kind)
					}
					ok := f()
					setStoryAbout("")
					if !ok {
						return nil, fmt.Errorf("no %s story fits right now (nobody suitable around, or nothing on record for it)", strings.ReplaceAll(kind, "_", " "))
					}
					return "started: " + strings.ReplaceAll(kind, "_", " "), nil
				}
				go func() { inDirector(p, true); setStoryAbout("") }()
				return "the Director is looking for a story", nil
			case "cancel_all":
				inMu.Lock()
				for _, t := range inTasks {
					if t.Stage != "done" && t.Stage != "failed" {
						t.Stage, t.Note = "failed", "cancelled from the dashboard"
					}
				}
				inMu.Unlock()
				return "all errands cancelled", nil
			}
			return nil, fmt.Errorf("unknown command %q", cmd)
		},
	})
}

func inActive(npc string) *intelTask {
	for _, t := range inTasks {
		if t.NPC == npc && (t.Stage == "going" || t.Stage == "returning" || t.Stage == "waiting") {
			return t
		}
	}
	return nil
}

func inStart(t *intelTask, p *Plugin) string {
	inMu.Lock()
	defer inMu.Unlock()
	if old := inActive(t.NPC); old != nil {
		old.Stage, old.Note = "failed", "dropped for a new errand"
	}
	inSeq++
	t.ID, t.Started, t.Stage = inSeq, time.Now(), "going"
	if t.Deadline.IsZero() {
		t.Deadline = time.Now().Add(time.Duration(p.num("errand_timeout_min") * float64(time.Minute)))
	}
	inTasks = append(inTasks, t)
	if len(inTasks) > 40 {
		inTasks = inTasks[len(inTasks)-40:]
	}
	inNote(fmt.Sprintf("%s: %s %s%s", t.Name, t.Kind, t.TName, t.Place))
	return ""
}

func intelActions() []*ActionDef {
	p := pluginByID("intel")
	inRange := func(s *Snapshot, self string, want string) (Ped, bool) {
		t, ok := findPedByDescription(s, self, strings.ToLower(want))
		if !ok || s.distToPlayer(t) > p.num("errand_range") {
			return Ped{}, false
		}
		return t, true
	}
	return []*ActionDef{
		{Name: "FetchPerson", Params: `{"target": "name or description of who to bring"}`,
			Description: "Go and get someone who is around and bring them back to the player (when asked to fetch someone).",
			Effect:      "walks to them, then both walk back to the player", When: "on foot, someone else is around",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return !pd.Veh && !pd.Combat && otherPeople(s, n.ID) > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				t, ok := inRange(s, n.ID, prm["target"])
				if !ok {
					publish("action", n.Name, "FetchPerson: nobody like "+prm["target"]+" is around", nil)
					return ""
				}
				inStart(&intelTask{NPC: n.ID, Name: n.Name, Kind: "fetch", Target: t.ID, TName: npcName(t.ID)}, p)
				return n.Name + " goes to get " + npcName(t.ID)
			}},
		{Name: "DeliverMessage", Params: `{"target": "who", "message": "what to tell them"}`,
			Description: "Walk over to someone who is around and pass on a message (from the player or your own).",
			Effect:      "walks to them and says it; it goes into their memory", When: "on foot, someone else is around",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return !pd.Veh && !pd.Combat && otherPeople(s, n.ID) > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				t, ok := inRange(s, n.ID, prm["target"])
				if !ok || strings.TrimSpace(prm["message"]) == "" {
					publish("action", n.Name, "DeliverMessage: nobody like "+prm["target"]+" is around", nil)
					return ""
				}
				inStart(&intelTask{NPC: n.ID, Name: n.Name, Kind: "deliver", Target: t.ID, TName: npcName(t.ID), Message: strings.TrimSpace(prm["message"])}, p)
				return n.Name + " goes to talk to " + npcName(t.ID)
			}},
		// (2.1.32) for IntelEngine's short visits: the visitor leaves when they're done or told to go
		{Name: "EndVisit", Description: "You came to see them on your own for a short visit and you're here now: use it when you're heading off (what you came for is said, or they tell you to go, or you've had enough). Say a quick goodbye with it.",
			Effect: "they leave: back to their car and off (or walk away)", When: "here on a short visit you made on your own",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				return onBriefVisit(n.Key) && !pd.Combat && talkedSinceArrival(n.Key)
			}, // (2.1.64) not before you've spoken to them
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				briefMu.Lock()
				briefLeave[n.Key] = true
				briefMu.Unlock()
				return n.Name + " is heading off"
			}},
		{Name: "CancelErrand", Description: "Drop the errand you're on (fetching, delivering, going to meet).",
			Effect: "stops and comes back to normal", When: "on an errand",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { inMu.Lock(); defer inMu.Unlock(); return inActive(n.ID) != nil },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				inMu.Lock()
				if t := inActive(n.ID); t != nil {
					t.Stage, t.Note = "failed", "called off"
				}
				inMu.Unlock()
				act("wait", n, "", "")
				return ""
			}},
	}
}

func dist3(ax, ay, az, bx, by, bz float64) float64 {
	return math.Sqrt((ax-bx)*(ax-bx) + (ay-by)*(ay-by) + (az-bz)*(az-bz))
}
func pedDist(a, b Ped) float64 { return dist3(a.X, a.Y, a.Z, b.X, b.Y, b.Z) }

// inTick moves every errand along: re-issues the walk as targets move, notices arrivals and timeouts.
func inTick(p *Plugin) {
	s := currentWorld()
	if s == nil {
		return
	}
	now := time.Now()
	inMu.Lock()
	var todo []func()
	for _, t := range inTasks {
		if t.Stage == "done" || t.Stage == "failed" {
			continue
		}
		me, ok := s.ped(t.NPC)
		if !ok || me.Dead {
			t.Stage, t.Note = "failed", "they're gone (despawned or dead)"
			continue
		}
		if now.After(t.Deadline) {
			t.Stage, t.Note = "failed", "took too long"
			n := npcSnapshot(t.NPC)
			todo = append(todo, func() { act("wait", n, "", "") })
			continue
		}
		if me.Combat {
			continue // a fight takes over; resume after
		}
		n := npcSnapshot(t.NPC)
		reissue := now.Sub(t.LastCmd) > 5*time.Second
		player := Ped{X: s.Player.X, Y: s.Player.Y, Z: s.Player.Z}
		switch t.Kind {
		case "fetch", "deliver":
			tg, ok := s.ped(t.Target)
			if !ok || tg.Dead {
				t.Stage, t.Note = "failed", t.TName+" is gone"
				continue
			}
			if t.Stage == "going" {
				if pedDist(me, tg) < 2.8 {
					tt := *t
					if t.Kind == "deliver" {
						t.Stage = "done"
						todo = append(todo, func() { inDeliver(tt) })
					} else {
						t.Stage, t.LastCmd = "returning", time.Time{}
						todo = append(todo, func() { inFetchArrive(tt) })
					}
					continue
				}
				if reissue {
					t.LastCmd = now
					arg := fmt.Sprintf("%.1f,%.1f,%.1f", tg.X, tg.Y, tg.Z)
					todo = append(todo, func() { act("goto", n, "", arg) })
				}
			} else if t.Stage == "returning" {
				if s.distToPlayer(me) < 4 && s.distToPlayer(tg) < 6 {
					t.Stage = "done"
					tt := *t
					todo = append(todo, func() { inFetchDone(tt) })
					continue
				}
				if reissue {
					t.LastCmd = now
					arg := fmt.Sprintf("%.1f,%.1f,%.1f", player.X, player.Y, player.Z)
					tn := npcSnapshot(t.Target)
					todo = append(todo, func() { act("goto", n, "", arg); act("goto", tn, "", arg) })
				}
			}
		case "meet":
			if t.Stage == "going" {
				if dist3(me.X, me.Y, 0, t.PX, t.PY, 0) < 8 {
					t.Stage = "waiting"
					t.Deadline = now.Add(time.Duration(p.num("meet_wait_min") * float64(time.Minute)))
					todo = append(todo, func() { act("wait", n, "", "") })
					inNote(t.Name + " is waiting at " + t.Place)
					continue
				}
				if reissue && t.LastCmd.IsZero() {
					t.LastCmd = now
					arg := fmt.Sprintf("%.1f,%.1f,%.1f", t.PX, t.PY, t.PZ)
					px, py, pz := t.PX, t.PY, t.PZ
					_ = arg
					todo = append(todo, func() { travel(n, px, py, pz, false) }) // (1.20) their own car when it's far
				}
			} else if t.Stage == "waiting" && s.distToPlayer(me) < 6 {
				t.Stage = "done"
				tt := *t
				todo = append(todo, func() {
					trig := fmt.Sprintf("(%s just showed up at %s where you agreed to meet. Greet them.)", playerName(), tt.Place)
					requestSpeak(P1Directed, "intel-meet", trig, 0, func(ts *SpeechTurn) { npcRespondT(tt.NPC, "player", trig, 1, ts) })
				})
			}
		}
	}
	inMu.Unlock()
	for _, f := range todo {
		f()
	}
	if p.on("director") {
		inMu.Lock()
		due := inNextDir.IsZero() || now.After(inNextDir)
		if due {
			inNextDir = now.Add(time.Duration(p.num("director_min") * float64(time.Minute)))
		}
		inMu.Unlock()
		if due && !inNextDir.IsZero() {
			go inDirector(p, false)
		}
	}
}

func inDeliver(t intelTask) {
	inMu.Lock()
	inNote(t.Name + " told " + t.TName + ": " + t.Message)
	inMu.Unlock()
	addMemory(t.Target, fmt.Sprintf("%s came up to you with a message: \"%s\"", t.Name, t.Message))
	addMemory(t.NPC, fmt.Sprintf("You passed a message to %s: \"%s\"", t.TName, t.Message))
	trig := fmt.Sprintf("(You walked up to %s to pass on a message. Tell them, in your own words: %s)", t.TName, t.Message)
	requestSpeak(P1Directed, "intel-deliver", trig, 0, func(ts *SpeechTurn) { npcRespondT(t.NPC, t.Target, trig, 2, ts) })
	n := npcSnapshot(t.NPC)
	if n.Following {
		go func() { time.Sleep(12 * time.Second); act("follow", n, "", "") }()
	}
}

func inFetchArrive(t intelTask) {
	trig := fmt.Sprintf("(You found %s. %s wants to see them; tell them to come with you, short.)", t.TName, playerName())
	requestSpeak(P1Directed, "intel-fetch", trig, 0, func(ts *SpeechTurn) { npcRespondT(t.NPC, t.Target, trig, 2, ts) })
}

func inFetchDone(t intelTask) {
	inMu.Lock()
	inNote(t.Name + " brought " + t.TName)
	inMu.Unlock()
	addMemory(t.Target, t.Name+" brought you over to meet "+playerName())
	applyTalkPackage(t.Target, "player") // (1.28) the one brought over is now in the conversation with the player
	n := npcSnapshot(t.NPC)
	if n.Following {
		act("follow", n, "", "")
	}
	trig := fmt.Sprintf("(You brought %s to %s. Say so, short.)", t.TName, playerName())
	requestSpeak(P1Directed, "intel-fetch", trig, 0, func(ts *SpeechTurn) { npcRespondT(t.NPC, "player", trig, 1, ts) })
}

// ---------------------------------------------------------------- Director

func inDirector(p *Plugin, forced bool) {
	s := currentWorld()
	if s == nil || !gameActive() || storyTalking() || p0Active.Load() > 0 {
		return
	}
	if p.on("no_story_wanted") && (s.Player.Wanted > 0 || s.Player.Combat) {
		return
	}
	if !forced && rand.Float64() >= p.num("director_chance") {
		return
	}
	var stories []func() bool
	if p.on("story_seek") {
		stories = append(stories, func() bool { return inSeek(s) })
	}
	if p.on("story_gossip") {
		stories = append(stories, func() bool { return inGossip(s) })
	}
	if p.on("story_npc") {
		stories = append(stories, func() bool {
			triggerGameMaster()
			inMu.Lock()
			inNote("Director: handed a beat to the Game Master")
			inMu.Unlock()
			return true
		})
	}
	if p.on("story_ambush") {
		stories = append(stories, func() bool { return inAmbush(s, int(p.num("ambush_max"))) })
	}
	// (1.17) stories around the player that aren't about them
	if p.on("story_argument") {
		stories = append(stories, func() bool { return inArgument(s, p.on("story_scuffle")) })
	}
	if p.on("story_phone") {
		stories = append(stories, func() bool { return inPhoneCall(s) })
	}
	if p.on("story_visit") {
		stories = append(stories, func() bool { return inNPCVisit(s) })
	}
	if p.on("story_cameo") {
		stories = append(stories, func() bool { return inPersistentCameo(s) })
	}
	if p.on("story_errand") {
		stories = append(stories, func() bool { return inErrand(s) }, func() bool { return inJoinIn(s) }, func() bool { return inJoinIn(s) })
	}
	if p.on("story_routine") {
		stories = append(stories, func() bool { return inRoutine(s) }, func() bool { return inRoutine(s) }) // twice as likely
	}
	if p.on("story_carjack") {
		stories = append(stories, func() bool { return inCarjack(s) })
	}
	if p.on("story_grudge") {
		stories = append(stories, func() bool { return inGrudge(s) })
	}
	// (2.1.28)
	for _, k := range []string{"story_hijack", "story_driveby", "story_fistfight", "story_police_hit", "story_companion_hit", "story_friend_visit", "story_texts"} {
		if p.on(k) {
			for _, kind := range storyKindsFor[k] {
				kind := kind
				stories = append(stories, func() bool {
					if f := inStoryByKind(p, s, kind); f != nil {
						return f()
					}
					return false
				})
			}
		}
	}
	rand.Shuffle(len(stories), func(i, j int) { stories[i], stories[j] = stories[j], stories[i] })
	for _, f := range stories {
		if f() {
			return
		}
	}
}

// inSeek: a persistent friend who isn't around runs into the player (recalled out of sight, walks up).
// (1.28) It's a chance encounter, not a planned visit: they know they just happened to run into the player,
// when they last saw them and what happened then. Who: people not seen for a while (not someone from 15
// minutes ago), the longer the more likely, and not the same person twice in a row.
func inSeek(s *Snapshot) bool {
	type cand struct {
		n NPC
		w float64
	}
	var cands []cand
	total := 0.0
	for _, n := range personas() {
		if !n.Despawned && n.ID != "" {
			if _, here := s.ped(n.ID); here {
				continue
			}
		}
		lv := relationLevel(getRelation(n.Key, "player"))
		if lv != "friend" && lv != "close friend" && lv != "confidant" && lv != "partner" {
			continue
		}
		// (2.0.38) only where they'd plausibly be: you're within 300 m of their home or their work
		// (2.1.28) unless the Intel settings say this kind of person can turn up anywhere
		pw := pickWeight(n, s)
		if p := intelPlugin(); p != nil && strings.HasPrefix(strings.ToLower(p.str(pickCat(n))), "anywhere") {
			pw = 1
		} else if !nearHomeOrWork(n, s.Player.X, s.Player.Y, 300) {
			continue
		}
		if pw == 0 {
			continue
		}
		since := time.Since(lastWithPlayer(n))
		if since < 15*time.Minute || n.Key == inLastSeek {
			continue
		}
		w := (math.Min(since.Hours(), 48) + 0.5) * pw
		cands = append(cands, cand{n, w})
		total += w
	}
	if len(cands) == 0 || s.Player.Veh || s.Player.Interior != 0 {
		return false
	}
	r := rand.Float64() * total
	n := cands[len(cands)-1].n
	for _, c := range cands {
		if r < c.w {
			n = c.n
			break
		}
		r -= c.w
	}
	inLastSeek = n.Key
	go func() {
		// (2.0.38) near you, going about their day - NOT walking up to you. You can go over and talk to them if
		// you want (then it's a chance run-in). (2.0.49) Never put closer than 100 m, and in their own car
		// unless you're inside: they drive up, park and get out (knownArrives).
		s := currentWorld()
		if s == nil {
			return
		}
		if f := npcSnapshot(n.Key); f.Key != "" {
			n = f
		}
		_, how, err := knownArrives(n, s)
		inMu.Lock()
		if err != nil {
			inNote("Director: " + n.Name + " couldn't come (" + err.Error() + ")")
		} else {
			inNote("Director: " + n.Name + " is around near their home/work (" + how + ")")
		}
		inMu.Unlock()
	}()
	return true
}

var inLastSeek string

// lastWithPlayer: when they last talked with or texted the player (or were last seen).
func lastWithPlayer(n NPC) time.Time {
	t := n.LastTalk
	if th := thread(n.Key); len(th) > 0 && th[len(th)-1].Time.After(t) {
		t = th[len(th)-1].Time
	}
	if t.IsZero() {
		t = n.LastSeen
	}
	return t
}

// lastTimeNote: "You last saw them 2 days ago: <what you remember of it>."
func lastTimeNote(n NPC) string {
	t := lastWithPlayer(n)
	b := ""
	if !t.IsZero() {
		b = "You last saw " + playerName() + " " + humanAgo(t) + "."
	}
	if ms := recallMemories(n.Key, playerName(), 2); len(ms) > 0 {
		var l []string
		for _, m := range ms {
			l = append(l, m.Content)
		}
		b += " Background only (already talked through, don't rehash): " + truncate(strings.Join(l, " / "), 220) + "."
	}
	return strings.TrimSpace(b)
}

// (1.31) material the Director already used (gossip events, story beats) is never reused.
var (
	inUsedMu sync.Mutex
	inUsedM  = map[string]time.Time{}
)

func inUsed(k string) bool {
	inUsedMu.Lock()
	defer inUsedMu.Unlock()
	_, ok := inUsedM[strings.ToLower(strings.TrimSpace(k))]
	return ok
}

func inMarkUsed(k string) {
	inUsedMu.Lock()
	defer inUsedMu.Unlock()
	for x, t := range inUsedM {
		if time.Since(t) > 6*time.Hour {
			delete(inUsedM, x)
		}
	}
	inUsedM[strings.ToLower(strings.TrimSpace(k))] = time.Now()
}

// inGossip: two people standing near each other trade something one of them saw.
func inGossip(s *Snapshot) bool {
	if a := storyAbout(); a != "" { // (2.1.28) the dashboard's brief is what gets passed on, by two people near you
		ps := storyPeds(s, nearbyR()*1.5)
		for i := range ps {
			for j := i + 1; j < len(ps); j++ {
				if pedDist(ps[i], ps[j]) > 5 || ps[i].Veh || ps[j].Veh {
					continue
				}
				aid, bid := ps[i].ID, ps[j].ID
				getNPC(aid)
				getNPC(bid)
				addMemory(bid, npcName(aid)+" told you: "+a)
				trig := "(You heard something and you're telling " + npcName(bid) + " about it: " + a + ")"
				inDirNote(npcName(aid) + " gossips to " + npcName(bid))
				requestSpeak(P1Directed, "intel-gossip", trig, 0, func(ts *SpeechTurn) { npcRespondT(aid, bid, trig, 2, ts) })
				return true
			}
		}
		return false
	}
	evs := recentEvents("", 20)
	sort.Slice(evs, func(i, j int) bool { return evs[i].Importance > evs[j].Importance })
	for _, e := range evs {
		if e.Importance < 3 || time.Since(e.Time) > 30*time.Minute || inUsed(e.Text) {
			continue
		}
		for _, w := range e.Witnesses {
			a, ok := s.ped(w)
			if !ok || a.Dead || a.Prot || s.distToPlayer(a) > nearbyR()*1.5 {
				continue
			}
			for _, b := range s.Peds {
				if b.ID == a.ID || b.Dead || !b.Human || b.Prot || pedDist(a, b) > 4 || containsStr(e.Witnesses, b.ID) {
					continue
				}
				inMarkUsed(e.Text)
				addMemory(b.ID, npcName(a.ID)+" told you: "+e.Text)
				trig := "(You saw something earlier and you're telling " + npcName(b.ID) + " about it: " + e.Text + ")"
				inMu.Lock()
				inNote("Director: " + npcName(a.ID) + " gossips to " + npcName(b.ID))
				inMu.Unlock()
				aid, bid := a.ID, b.ID
				requestSpeak(P1Directed, "intel-gossip", trig, 0, func(ts *SpeechTurn) { npcRespondT(aid, bid, trig, 2, ts) })
				return true
			}
		}
	}
	return false
}

// inAmbush (2.1.28): a nemesis (someone the player knocked out or beat up) comes back with a crew; else gang members
// nearby jump the player for something on record. Whoever it is says why. Nothing on record: no ambush.
func inAmbush(s *Snapshot, max int) bool {
	if inNemesisAmbush(s, max-1) {
		return true
	}
	return inGangAmbush(s, max)
}

// inAmbushOld: the pre-2.1.28 ambush (gang members nearby, no reason). Kept for reference; not used.
func inAmbushOld(s *Snapshot, max int) bool {
	var gang []Ped
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || p.Follower || p.Guard || p.PC != 0 || s.distToPlayer(p) > 45 {
			continue
		}
		g := strings.ToUpper(groupName(uint32(p.Grp)))
		if strings.Contains(g, "GANG") || g == "DEALER" {
			gang = append(gang, p)
		}
	}
	if len(gang) == 0 {
		return false
	}
	sort.Slice(gang, func(i, j int) bool { return s.distToPlayer(gang[i]) < s.distToPlayer(gang[j]) })
	if len(gang) > max {
		gang = gang[:max]
	}
	for i, g := range gang {
		n := npcSnapshot(g.ID)
		act("attack", n, "", "")
		if i == 0 {
			trig := "(You and your crew are jumping " + playerName() + " right now. One short line.)"
			id := g.ID
			requestSpeak(P2Urgent, "intel-ambush", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, "player", trig, 1, ts) })
		}
	}
	inMu.Lock()
	inNote(fmt.Sprintf("Director: ambush by %d", len(gang)))
	inMu.Unlock()
	return true
}

func inContext(p *Plugin, id string) []string {
	inMu.Lock()
	defer inMu.Unlock()
	t := inActive(id)
	if t == nil {
		return nil
	}
	switch t.Kind {
	case "fetch":
		if t.Stage == "returning" {
			return []string{"You're bringing " + t.TName + " back to " + playerName() + "."}
		}
		return []string{"You're on your way to get " + t.TName + " for " + playerName() + "."}
	case "deliver":
		return []string{"You're on your way to tell " + t.TName + ": \"" + t.Message + "\""}
	case "meet":
		if t.Stage == "waiting" {
			return []string{"You're waiting at " + t.Place + " to meet " + playerName() + "."}
		}
		return []string{"You're heading to " + t.Place + " to meet " + playerName() + "."}
	}
	return nil
}

func inStatus(p *Plugin) map[string]any {
	inMu.Lock()
	defer inMu.Unlock()
	var act, done []map[string]any
	for i := len(inTasks) - 1; i >= 0; i-- {
		t := inTasks[i]
		row := map[string]any{"npc": t.Name, "kind": t.Kind, "target": t.TName + t.Place, "stage": t.Stage, "note": t.Note, "age": ago(t.Started)}
		if t.Stage == "done" || t.Stage == "failed" {
			if len(done) < 10 {
				done = append(done, row)
			}
		} else {
			act = append(act, row)
		}
	}
	next := ""
	if !inNextDir.IsZero() && p.on("director") {
		next = time.Until(inNextDir).Round(time.Second).String()
	}
	return map[string]any{"errands": act, "finished": done, "director_next": next, "nemeses": nemTop(), "log": append([]string{}, inLog...)}
}

// inGrudge (2.0.2): a persistent enemy who isn't around comes after the player (a hostile visit).
func inGrudge(s *Snapshot) bool {
	if s.Player.Interior != 0 {
		return false
	}
	var cands []NPC
	for _, n := range personas() {
		if !hostileToPlayer(n) || n.Following || n.Guard || inUsed("grudge|"+n.Key) {
			continue
		}
		if n.ID != "" {
			if _, here := s.ped(n.ID); here {
				continue
			}
		}
		if time.Since(lastWithPlayer(n)) < 20*time.Minute {
			continue
		}
		if grudgeReason(n) == "" {
			continue // (2.1.28) disliking someone isn't a reason to come and hurt them: something real has to have happened
		}
		w := pickWeight(n, s) // (2.1.28) the Intel settings: where enemies can be picked
		for i := 0; i < int(w); i++ {
			cands = append(cands, n)
		}
	}
	if len(cands) == 0 {
		return false
	}
	n := cands[rand.Intn(len(cands))]
	inMarkUsed("grudge|" + n.Key)
	by := hostileBy() // (2.1.31) mostly by car (IntelEngine setting)
	why := "a grudge against " + playerName() + ", because " + grudgeReason(n)
	if _, err := startHostileVisit(n, by, why+aboutNote()); err != nil {
		return false
	}
	storyStart("grudge", n.Name, n.Key, playerName(), why, "hostile: they attack when they reach you", true)
	return true
}

// (2.1.28) stories by kind, for the Director and for "Start a story now" on the dashboard
var storyKindsFor = map[string][]string{
	"story_hijack":        {"hijack"},
	"story_driveby":       {"driveby", "shooting"},
	"story_fistfight":     {"fistfight"},
	"story_police_hit":    {"police_hit"},
	"story_companion_hit": {"companion_hit"},
	"story_friend_visit":  {"friend_visit", "companion_visit"},
	"story_texts":         {"text", "group_chat"},
}

func inStoryByKind(p *Plugin, s *Snapshot, kind string) func() bool {
	max := int(p.num("ambush_max"))
	if max < 1 {
		max = 10
	}
	switch kind {
	case "business": // (2.1.60) at the nearest workplace of yours
		return func() bool { return inBusinessNow(s) }
	case "ambush":
		return func() bool { return inAmbush(s, max) }
	case "police_hit":
		return func() bool { return inPoliceHit(s, max) }
	case "companion_hit":
		return func() bool { return inCompanionHit(s) }
	case "grudge":
		return func() bool { return inGrudge(s) }
	case "driveby":
		return func() bool { return inDriveBy(s) }
	case "shooting":
		return func() bool { return inShooting(s) }
	case "fistfight":
		return func() bool { return inFistFight(s) }
	case "carjack":
		return func() bool { return inCarjack(s) }
	case "hijack":
		return func() bool { return inHijack(s) }
	case "friend_visit":
		return func() bool { return inFriendVisit(s) }
	case "companion_visit":
		return func() bool { return inCompanionVisit(s) }
	case "visit":
		return func() bool { return inNPCVisit(s) }
	case "seek":
		return func() bool { return inSeek(s) }
	case "gossip":
		return func() bool { return inGossip(s) }
	case "argument":
		return func() bool { return inArgument(s, p.on("story_scuffle")) }
	case "phone":
		return func() bool { return inPhoneCall(s) }
	case "text":
		return func() bool { return inTextPlayer(s) }
	case "group_chat":
		return func() bool { return inGroupStir(s) }
	case "cameo":
		return func() bool { return inPersistentCameo(s) }
	case "errand":
		return func() bool { return inErrand(s) }
	case "routine":
		return func() bool { return inRoutine(s) }
	case "npc":
		return func() bool { triggerGameMaster(); return true }
	}
	return nil
}
