package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Deaths of persistent NPCs (2.0.5). A persistent NPC the game reports DEAD (not despawned) stays dead when
// "Persist after death" is on (the setting, or their own switch on the NPC page):
//   - they're marked deceased (highlighted on the dashboard; their chat moves to the phone's archived chats);
//   - the npc_death event goes out on ViceNet's event bus (triggers and mods can use it);
//   - the narrator says it (direct narration, always), and the people around react;
//   - they and everyone who knew them get a memory of it;
//   - nobody brings them back: no respawns, visits, rides, texts or meetups.
// With it off, a death is handled as before (they can be brought back later).

func persistsAfterDeath(n NPC) bool {
	if n.KeepAfterDeath != nil {
		return *n.KeepAfterDeath
	}
	return C().PersistAfterDeath
}

func onPedDied(id string, byPlayer bool, x, y, z float64) {
	n := npcSnapshot(id)
	if n.VNID == "" || n.Deceased || !persistsAfterDeath(n) {
		return
	}
	how := "died"
	if byPlayer {
		how = "was killed by " + playerName()
	}
	place := describeLocation(x, y, 0)
	if place != "" {
		how += " at " + place
	}
	wasWith := n.Following || n.Guard
	withNPC(n.Key, func(m *NPC) {
		m.Deceased, m.DiedAt, m.DiedHow = true, time.Now(), how
		m.Following, m.Guard, m.Waiting = false, false, false
	})
	if wasWith {
		setFollowing(id, false, false)
	}
	saveNPCStore()
	text := n.Name + " " + how
	// the event, on ViceNet's bus
	emitEvent("npc_death", map[string]any{"vn_id": n.VNID, "name": n.Name, "cause": how, "by_player": byPlayer, "place": place},
		id, map[bool]string{true: "player", false: ""}[byPlayer], EmitOpts{Text: text, Importance: 5})
	// memories: theirs (kept on the record) and everyone who knew them
	addMemory(n.Key, "You "+how+".")
	for _, r := range relationsOf(n.Key, 0.3) {
		other, _ := r["with"].(string)
		if other == "" || other == "player" {
			continue
		}
		addMemory(other, fmt.Sprintf("%s died (%s, %s).", n.Name, strings.TrimPrefix(how, "was "), time.Now().Format("Jan 2")))
		rememberDeath(other, n.Name, strings.TrimPrefix(how, "was ")) // (2.1.40) on their record for good
	}
	// direct narration, always
	go narrate(Event{Text: text, Kind: "npc_death", Time: time.Now(), Importance: 5}, "")
	// the people around react
	go func() {
		time.Sleep(1500 * time.Millisecond)
		witnessesReact(x, y, z, id, text)
	}()
	phoneNote(n.Key, n.Name+" died.")
	uiToast(n.Name + " is dead")
	publish("event", n.Name, text+" (persist after death: they stay dead)", nil)
	docWrite("death", text)
	if wasWith { // (2.2.35) what we know about how a companion died: for the log
		why := "no gunfire or fight noted"
		if w := currentWorld(); w != nil {
			if p, ok := w.ped(id); ok && p.Wrp {
				why = "moved by ViceNet in the last 8 s (a catch-up or lift placement)"
			}
			if realFightRecent() {
				why = "during a fight"
			}
			why += fmt.Sprintf("; they were %.0f m above or below you", math.Abs(z-w.Player.Z))
		}
		docWrite("death", n.Name+" (your companion): "+why)
	}
}

// archivedContacts (2.0.5): contacts who died: their chats, read-only, in the phone's Archived list.
func archivedContacts() []Contact {
	var out []Contact
	for _, n := range personasAll() {
		if !n.Deceased || !getRelation(n.Key, "player").Contact {
			continue
		}
		c := Contact{Key: n.Key, VNID: n.VNID, Name: n.Name, Label: "Archived", Level: "died " + n.DiedAt.Format("Jan 2")}
		if th := thread(n.Key); len(th) > 0 {
			c.Last, c.LastTime = th[len(th)-1].Text, th[len(th)-1].Time
		}
		out = append(out, c)
	}
	return out
}
