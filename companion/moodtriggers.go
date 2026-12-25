package main

import "strings"

// (2.2.1) One trigger per in-game mood (gamemood.go): each mood change fires "mood_change", and the trigger for
// that mood makes them say something. Sudden things (a gun on them, pain, shock, fear) always get a line; lasting
// states (on the phone, drinking, how they feel about you) only now and then. Each one can be changed or switched
// off on the Triggers page.

func init() {
	for _, m := range []struct {
		mood, say string
		prob      float64
		cd        int
	}{
		{"threatened", "Someone's pointing a gun at you. React the way a real person would right now: hands up, beg, bargain, or freeze and stammer.", 1, 3},
		{"terrified", "You're terrified. Scream, plead or panic out loud: short, raw.", 1, 3},
		{"in pain", "You're hurt and in pain. Cry out: where it hurts, ask for help.", 1, 3},
		{"hurt", "You just got hurt. React out loud: the pain, the shock, who did it.", 1, 3},
		{"shocked", "Something just knocked the wind out of you. React out loud, stunned.", 1, 3},
		{"panicked", "You're panicking. Shout what's happening, what you need to do.", 1, 3},
		{"angry", "You're angry and in a fight. Shout at who you're fighting.", 0.8, 5},
		{"scared", "You're scared. Say it out loud: what's scaring you, what to do.", 1, 4},
		{"worried", "You're worried about someone. Say it out loud, to them or about them.", 1, 6},
		{"shaken", "You're shaken up. React out loud to what just happened.", 1, 6},
		{"jolted", "It was only a small bump: no fear, no gasping, nobody hurt. One quick remark in the mood you were already in: a laugh, a tease, a grumble about the driving or about what got hit.", 0.7, 15},
		{"alarmed", "Something's off and you're on edge. Say what you notice.", 0.8, 8},
		{"startled", "That startled you. React out loud, right now.", 1, 4},
		{"suspicious", "You've spotted the player sneaking around. Call them out on it: who are you, what are you doing?", 1, 10},
		{"nervous", "You're nervous about the heat. Say it to the player: the cops, what to do.", 0.8, 30},
		{"impatient", "You're impatient behind the wheel. Mutter or yell at the traffic.", 0.4, 20},
		{"excited", "You're pumped. Say something that shows it.", 0.3, 30},
		{"reckless", "You're driving like a maniac. Say something about it.", 0.4, 30},
		{"hurried", "You're in a hurry. Say why, under your breath or out loud.", 0.3, 30},
		{"distracted", "You're busy on your phone. A short line to whoever's on it, or about what you're looking at.", 0.2, 60},
		{"tipsy", "You're drinking. A loose, tipsy line.", 0.3, 45},
		{"relaxed", "You're kicking back with a smoke. A relaxed line.", 0.2, 60},
		{"busy", "You're working out. A line between reps.", 0.2, 60},
		{"desperate", "You're begging for change. Ask whoever's near.", 0.3, 60},
		{"tense", "You've got a weapon in your hand and you're on edge. A short, tense line.", 0.5, 20},
		{"hostile", "You hate the player and they just came near. Let them know.", 0.3, 60},
		{"wary", "You don't like the player and they're near. A wary line.", 0.2, 60},
		{"friendly", "You like the player and they're near. A friendly line.", 0.15, 60},
	} {
		name := "vicenet_mood_" + strings.ReplaceAll(m.mood, " ", "_")
		exampleTriggers = append(exampleTriggers, Trigger{Name: name,
			Description: "(2.2.1) Someone who just became " + m.mood + " (from what the game shows is happening to them) reacts out loud.",
			RawCriteria: map[string]any{"eventType": "mood_change", "schemaConditions": []any{map[string]any{"fieldPath": "mood", "operator": "equals", "value": m.mood}}},
			Response:    TriggerResponse{Type: "npc_dialogue", Content: "*You're " + m.mood + ": {{ event.data.why }}.* " + m.say + " Short, in your own voice.", TargetScope: "target"},
			Audience:    "target", Enabled: true, Probability: pf(m.prob), CooldownSeconds: float64(m.cd), Priority: 3})
	}
	// (2.2.4) the game's flee flag: when someone stops running, they say something (catching their breath, looking
	// back, what just happened). Starting to flee is the "terrified" mood above (one line, not two).
	exampleTriggers = append(exampleTriggers, Trigger{Name: "vicenet_flee_stopped",
		Description: "(2.2.4) Someone who was running away in fear stopped (the game's flee flag): they react out loud.",
		RawCriteria: map[string]any{"eventType": "npc_flee_changed", "schemaConditions": []any{map[string]any{"fieldPath": "fleeing", "operator": "equals", "value": false}}},
		Response:    TriggerResponse{Type: "npc_dialogue", Content: "*You were running for your life and you've just stopped.* Catch your breath, look back, say what just happened or what you'll do now. Short, in your own voice.", TargetScope: "target"},
		Audience:    "target", Enabled: true, Probability: pf(0.8), CooldownSeconds: 20, Priority: 3})
}
