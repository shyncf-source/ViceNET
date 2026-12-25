package main

import (
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	baseDir, _ = os.MkdirTemp("", "vicenet")
	os.Setenv("VICENET_DOCS", baseDir)
	loadConfig(baseDir)
	loadChain()
	loadRelations()
	loadPrompts()
	loadGameData()
	loadMemories()
	loadActions()
	loadTriggers()
	loadVoiceClones()
	manualAI.Add(1) // unit tests run without a game
	os.Exit(m.Run())
}

func TestJoaat(t *testing.T) {
	if joaat("adder") != 0xB779A091 {
		t.Fatalf("joaat(adder) = %08X", joaat("adder"))
	}
	if weatherName(int64(joaat("am_clear"))) != "Clear" {
		t.Fatal("weather lookup")
	}
}

func TestSplitAction(t *testing.T) {
	cases := []struct{ in, speech, action, target string }{
		{"Sure, lead the way.\nACTION: FollowPlayer", "Sure, lead the way.", "FollowPlayer", ""},
		{"Get lost!\n**ACTION:** `WalkAway`", "Get lost!", "WalkAway", ""}, // models add markdown
		{"Whoa whoa, easy!\nACTION: HandsUp PARAMS: {}", "Whoa whoa, easy!", "HandsUp", ""},
		{"That guy? Gladly.\nACTION: AttackPerson PARAMS: {\"target\": \"Marcus\"}", "That guy? Gladly.", "AttackPerson", "Marcus"},
		{"\"Marcus: Nah man, not today.\"", "Nah man, not today.", "", ""},
		{"*shrugs* I dunno. (looks away) Maybe.", "*shrugs* I dunno. Maybe.", "", ""}, // 1.30: *roleplay* stays
	}
	for _, c := range cases {
		s, a, p := splitAction(c.in)
		if s != c.speech || a != c.action || (c.target != "" && p["target"] != c.target) {
			t.Errorf("splitAction(%q) = %q, %q, %v", c.in, s, a, p)
		}
	}
}

func TestGMLines(t *testing.T) {
	out := "A: You see that storm coming?\nB: Yeah, my roof's gonna leak again.\n\n**A:** Landlord still ain't fixed it?\nB - Nope.\nNarration: they laugh"
	l := parseGMLines(out, 6)
	if len(l) != 4 || l[0].b || !l[1].b || l[2].text != "Landlord still ain't fixed it?" || l[3].text != "Nope." {
		t.Fatalf("%+v", l)
	}
}

func TestWAVRoundTrip(t *testing.T) {
	p := &PCM{Rate: 22050, Data: []int16{0, 1000, -1000, 32767, -32768}}
	q, err := parseWAV(makeWAV(p))
	if err != nil || q.Rate != 22050 || len(q.Data) != 5 || q.Data[3] != 32767 {
		t.Fatalf("%v %+v", err, q)
	}
}

func TestTemperature(t *testing.T) {
	hot := estimateTempF(6, 15, "Sunny")
	night := estimateTempF(0, 5, "Clear")
	rain := estimateTempF(6, 15, "Heavy Rain")
	if !(hot > 85 && night < 65 && rain < hot) {
		t.Fatalf("hot %v night %v rain %v", hot, night, rain)
	}
}

func snap(peds ...Ped) *Snapshot {
	s := &Snapshot{Peds: peds}
	s.Player = Player{ID: strings.Repeat("a", 32), HP: 200, MaxHP: 200}
	s.Clock.H, s.Clock.Mon, s.Clock.Dow, s.Clock.Day, s.Clock.Yr = 14, 6, 5, 12, 2026
	s.Weather.Prev = int64(joaat("am_sunny"))
	return s
}

func setWorld(s *Snapshot) {
	worldMu.Lock()
	world = s
	worldMu.Unlock()
}

func TestEventsAndContext(t *testing.T) {
	a := Ped{ID: strings.Repeat("1", 32), X: 3, Male: true, Human: true, HP: 200, Voice: 0x1234}
	b := Ped{ID: strings.Repeat("2", 32), X: 5, Male: false, Human: true, HP: 200}
	ctx0 := 0
	prev := snap(a, b)
	a2, b2 := a, b
	a2.Shoot, a2.Armed = true, true
	b2.Flee = true
	cur := snap(a2, b2)
	observeNPCs(prev)
	detectEvents(prev, cur)
	evs := recentEvents(b.ID, 10)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind)
	}
	k := strings.Join(kinds, ",")
	if !strings.Contains(k, "gunfire") || !strings.Contains(k, "robbery") || !strings.Contains(k, "panic") {
		t.Fatalf("events: %s", k)
	}
	_ = ctx0
	ctx := worldContext(cur)
	for _, want := range []string{"Sunny", "2:00 PM", "Friday", "July", "°F"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("context lacks %q:\n%s", want, ctx)
		}
	}
	n := npcSnapshot(a.ID)
	if n.Name == "" || n.Name == "someone" || voiceFor(n) == "" {
		t.Fatalf("npc %+v voice %q", n, voiceFor(n))
	}
	// 1.14: a person's voice id is ViceNet's own and stable, whatever the game's voice value does.
	c := Ped{ID: strings.Repeat("3", 32), Male: true, Human: true, Voice: 0x1234}
	observeNPCs(snap(c))
	v1, g1 := voiceFor(npcSnapshot(c.ID)), npcSnapshot(c.ID).GameVoice
	c.Voice = 0x5678
	observeNPCs(snap(c))
	if voiceFor(npcSnapshot(c.ID)) != v1 || npcSnapshot(c.ID).GameVoice != g1 || g1 == 0 || npcSnapshot(c.ID).UUID == "" {
		t.Fatal("a person's voice must not change with the game's voice value")
	}
	// Eligible actions: not in a vehicle -> no LeaveVehicle; not following -> no StopFollowing.
	setWorld(cur)
	acts := eligibleActions(cur, n)
	names := actionNames(acts)
	// (2.2.34) nobody joins unasked: FollowPlayer only once the player asked them to come along
	if strings.Contains(names, "LeaveVehicle") || strings.Contains(names, "StopFollowing") || strings.Contains(names, "FollowPlayer") || strings.Contains(names, "ClearWantedLevel") {
		t.Fatalf("actions: %s", names)
	}
	addDialogue("player", n.ID, "come with me", "typed", false, "")
	if names = actionNames(eligibleActions(cur, n)); !strings.Contains(names, "FollowPlayer") {
		t.Fatalf("asked along, still no FollowPlayer: %s", names)
	}
}

func TestPromptsRender(t *testing.T) {
	s := snap(Ped{ID: strings.Repeat("1", 32), Male: true, Human: true, HP: 200})
	observeNPCs(s)
	n := npcSnapshot(strings.Repeat("1", 32))
	data := map[string]any{"NpcID": n.ID, "Name": n.Name, "TargetName": "Jason", "Bio": bioText(n),
		"World": worldContext(s), "Nearby": nearbyText(s, n.ID, 4), "Events": "nothing", "Items": "phone", "Emotes": true, "EmbeddedActions": true,
		"Trigger": "Jason says to you: \"hey\"", "Actions": actionListText(eligibleActions(s, n), n.ID), "ActionNames": "`FollowPlayer`"}
	msgs := dialogueMessages(n, data)
	sys, usr := msgs[0].Content.(string), msgs[len(msgs)-1].Content.(string)
	if !msgs[0].Cache || !strings.Contains(sys, "ACTION: ActionName") || !strings.Contains(usr, "FollowPlayer") || !strings.Contains(sys, "EMOTE: oneword") ||
		!strings.Contains(sys, "# Setting") || !strings.Contains(usr, "\"hey\"") || !strings.Contains(sys, "# Who you are\nYou are "+n.Name) ||
		!strings.Contains(sys, "## Length") || strings.Index(sys, "## Tone (required)") > strings.Index(sys, "# Who you are") {
		t.Fatalf("system:\n%s\nuser:\n%s", sys, usr)
	}
	// (2.0.71) the shared part (everything before "# Who you are") is the same for everyone: no name in it
	if shared := sys[:strings.Index(sys, "# Who you are")]; strings.Contains(shared, n.Name) {
		t.Fatalf("the shared part of the system prompt names the character:\n%s", shared)
	}
	if strings.Contains(sys, "{{") || strings.Contains(sys, "{%") || strings.Contains(usr, "\n\n\n") {
		t.Fatalf("template syntax left in the prompt:\n%s", sys)
	}
	data["EmbeddedActions"], data["Actions"], data["ActionNames"] = false, "", ""
	if strings.Contains(renderPrompt("dialogue_system", data), "ACTION:") || strings.Contains(renderPrompt("dialogue_user", data), "ACTION:") {
		t.Fatal("no actions -> no ACTION instructions")
	}
	// every default prompt parses and renders
	for name := range defaultPrompts {
		if _, err := renderPromptErr(name, data); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRenderMenu(t *testing.T) {
	openMenu(pgMain)
	fr := render()
	if !strings.Contains(fr, "Say: ") || strings.Contains(fr, "INSTRUCTIONS") {
		t.Fatal("the text box comes first: " + fr)
	}
	uiKey(vkDown, true, 0) // (2.0.0) Down: the people strip under the text box
	if !pickOn || !strings.Contains(render(), "Auto") {
		t.Fatal("down arrow selects the people strip")
	}
	uiKey(vkUp, true, 0) // back to typing
	uiKey(vkUp, true, 0) // (2.0.32) Up: no overlay menu any more (the game's settings page replaces it)
	fr = render()
	if strings.Contains(fr, "INSTRUCTIONS") || cur() != pgType {
		t.Fatal(fr)
	}
	uiKey(int('H'), true, 'h')
	if string(typed) != "h" {
		t.Fatalf("typed %q", string(typed))
	}
	for _, l := range strings.Split(strings.TrimSpace(fr), "\n") {
		f := strings.Split(l, "\t")
		if (f[0] == "R" && len(f) != 6) || (f[0] == "T" && len(f) != 7) {
			t.Fatalf("bad draw line %q", l)
		}
	}
	closeMenu()
}

func TestRolesAndMigration(t *testing.T) {
	c := defaultConfig()
	if len(c.Roles["default"].Models) != 2 || c.Roles["decisions"].Models[0].Name != "typesafe/jev-1.13" || c.Roles["decisions"].Provider != "openrouter_decisions" {
		t.Fatalf("defaults: %+v", c.Roles)
	}
	c.Roles = map[string]Role{"dialogue": {Provider: "custom", Model: "my-model", Temperature: 0.5}, "narration": {Provider: "x", Model: "y"}}
	migrateRoles(c)
	if c.Roles["default"].Provider != "custom" || c.Roles["default"].Models[0].Name != "my-model" || len(c.Roles) != len(roleDefs) {
		t.Fatalf("migrated: %+v", c.Roles)
	}
	r := Role{Models: []ModelParam{{"a", 1}, {"b", 1}}}
	if nextModel("x", r).Name != "a" || nextModel("x", r).Name != "b" || nextModel("x", r).Name != "a" {
		t.Fatal("rotation")
	}
}

func TestEmotes(t *testing.T) {
	if len(emoteRows) != 1424 {
		t.Fatalf("emotes: %d", len(emoteRows))
	}
	h := searchEmotes("dance", true, 8)
	if len(h) == 0 || !strings.Contains(strings.ToLower(h[0].Name), "dance") {
		t.Fatalf("dance: %+v", h)
	}
	for _, x := range h {
		if strings.Contains(x.Name, "(Female)") {
			t.Fatalf("female-only emote for a man: %s", x.Name)
		}
	}
	if h := searchEmotes("smoking", false, 3); len(h) == 0 || !strings.Contains(strings.ToLower(h[0].Name+h[0].Group), "smok") {
		t.Fatalf("smoking: %+v", h)
	}
	r, q := splitEmote("Let's party!\nEMOTE: Dance\nACTION: FollowPlayer")
	if q != "dance" || strings.Contains(r, "EMOTE") || !strings.Contains(r, "ACTION") {
		t.Fatalf("%q %q", r, q)
	}
	if _, q := splitEmote("Nope."); q != "" {
		t.Fatal("no emote")
	}
}

func TestGroupsAndCommands(t *testing.T) {
	if groupName(0xA49E591C) != "COP" || groupName(0x6F0783F5) != "PLAYER" {
		t.Fatal("groups")
	}
	if _, ok := parseCommand("x", "hello"); ok {
		t.Fatal("not a command")
	}
}
