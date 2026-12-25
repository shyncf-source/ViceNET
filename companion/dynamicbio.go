package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Dynamic bios (2.0.53, off by default: NPCs page / Settings). Off: a bio or quick bio, once written, is never
// rewritten. On: each companion's bio is rewritten once per in-game day from their previous bio, their memories
// and their thoughts. Who they are on paper stays: full name, date of birth, home, looks, schedule.

const bioDayField = "vicenet.bio_day"

func runDynamicBios() {
	for {
		time.Sleep(time.Minute)
		if !gameActive() || !roleUsable("CharacterProfileGeneration") {
			continue
		}
		now, ok := gameNowT()
		if !ok {
			continue
		}
		day := now.Format("2006-01-02")
		for _, n := range allNPCs() {
			if !dynamicBioOn(n) || n.Deceased || n.Key == "" || n.Bio == nil {
				continue
			}
			if d, _ := n.Meta[bioDayField].(string); d == day {
				continue
			}
			if d, _ := n.Meta[bioDayField].(string); d == "" {
				// first time: today counts as written (the bio they have is today's); the rewrite comes tomorrow
				setBioDay(n.Key, day)
				continue
			}
			if err := rewriteBioDynamic(n); err != nil {
				logf("dynamic bio for %s: %v", n.Name, err)
			}
			setBioDay(n.Key, day) // also on failure: tried today
			break                 // one per minute
		}
	}
}

func setBioDay(key, day string) {
	withNPC(key, func(x *NPC) {
		if x.Meta == nil {
			x.Meta = map[string]any{}
		}
		x.Meta[bioDayField] = day
	})
}

func rewriteBioDynamic(n NPC) error {
	old := n.Bio
	prev, _ := json.Marshal(map[string]string{"summary": old.Summary, "personality": old.Personality, "background": old.Background,
		"relationships": old.Relationships, "aspirations": old.Aspirations, "occupation": old.Occupation, "speech_style": old.SpeechStyle})
	var mem []string
	for i := len(n.Memories) - 1; i >= 0 && len(mem) < 15; i-- {
		mem = append(mem, "- "+n.Memories[i])
	}
	var th []string
	for i := len(n.Thoughts) - 1; i >= 0 && len(th) < 10; i-- {
		th = append(th, "- "+n.Thoughts[i].Text)
	}
	extra := fmt.Sprintf("This is a DAILY UPDATE of an existing person, not a new one. Their profile so far: %s\n\nWhat they remember lately (newest first):\n%s\n\nWhat they've been thinking (newest first):\n%s\n\nRewrite the profile for who they are today: the same person, changed only as far as what they lived through and thought really changes them (moods, relationships, plans, how they see %s). Keep their name, age, date of birth, home and appearance. Keep their job unless their memories say it changed. Keep how they talk unless something really changed it.",
		string(prev), strings.Join(mem, "\n"), strings.Join(th, "\n"), playerName())
	b, err := generateBio(firstNonEmpty(n.ID, n.Key), extra)
	if err != nil {
		return err
	}
	// who they are on paper stays
	b.FullName, b.DateOfBirth, b.Address, b.Looks, b.Tattoos = old.FullName, old.DateOfBirth, old.Address, old.Looks, old.Tattoos
	b.Appearance, b.PedType, b.Schedule, b.Public = old.Appearance, old.PedType, old.Schedule, old.Public
	if b.Clothing == "" {
		b.Clothing = old.Clothing
	}
	b.Source = "dynamic"
	withNPC(n.Key, func(x *NPC) { x.Bio = b })
	publish("bio", n.Name, n.Name+"'s bio was updated for today (dynamic bios)", nil)
	return nil
}

// dynamicBioOn (2.1.74): per person, set on their page (Character Bios). Someone never set follows the old
// all-companions switch (Settings' dynamic_bios, no longer on the dashboard), so nothing changes by itself.
// dynamicBioOn (2.2.38): always off. Automatic bio rewrites are retired: the foundational bio is written once and
// only rewritten when you ask (NPC page → regenerate, or the API's UpdateActorDynamicBio); how a person changes over
// time lives in their diary. The old setting and per-NPC switch are kept in saves and ignored.
func dynamicBioOn(n NPC) bool {
	return false
}

func dynamicBioOnLegacy(n NPC) bool {
	if n.DynamicBio != nil {
		return *n.DynamicBio
	}
	return C().DynamicBios && (n.Following || n.Guard)
}
