package main

import (
	"testing"
	"time"
)

// (2.2.39) friendly contact protection: both conditions, decided before anything is sent.
func TestFriendlyContactProtection(t *testing.T) {
	friend, stranger, contactOnly := pid('F'), pid('S'), pid('C')
	rcptWorld(t, Ped{ID: friend, Human: true, HP: 200, X: 2}, Ped{ID: stranger, Human: true, HP: 200, X: 3}, Ped{ID: contactOnly, Human: true, HP: 200, X: 4})
	old := C()
	defer updateConfig(func(c *Config) { *c = old })
	updateConfig(func(c *Config) { c.PersistFriends, c.PersistFriendsOfContacts = false, false }) // nobody persisted in the background
	defer func() {                                                                                // leave no persisted people behind for the tests after this one
		time.Sleep(400 * time.Millisecond) // relationship changes are looked at in the background: let them finish
		for _, id := range []string{friend, contactOnly} {
			withNPC(id, func(n *NPC) { n.VNID = "" })
		}
	}()
	setContact(friend)
	bumpRelation(friend, "player", 40, 60, "test: real friends")
	setContact(contactOnly)
	if ok, why := canActorAttackTarget(friend, "player", "test"); ok {
		t.Fatal("a friend in the contacts must never be allowed to attack the player")
	} else if why == "" {
		t.Fatal("the refusal says why")
	}
	if ok, _ := canActorAttackTarget(stranger, "player", "test"); !ok {
		t.Fatal("a stranger can attack")
	}
	if ok, _ := canActorAttackTarget(contactOnly, "player", "test"); !ok {
		t.Fatal("a contact who isn't a friend: both conditions are needed")
	}
	if ok, _ := canActorAttackTarget(friend, stranger, "test"); !ok {
		t.Fatal("protected people still fight others")
	}
	// the gate every hostile order goes through (actions, visits, quests, business visits, API mods)
	if hostileGate("attack", friend, noID) || hostileGate("brawl", friend, "player") || hostileGate("aim_at", friend, "") {
		t.Fatal("a hostile order on the player for a protected person got through")
	}
	if !hostileGate("attack", friend, stranger) || !hostileGate("attack", stranger, noID) || !hostileGate("goto", friend, noID) {
		t.Fatal("legitimate orders must pass")
	}
	// a hostile visit is never started for them
	if _, err := startVisitFull(npcSnapshot(friend), "player", true, "payback", "", "", true); err == nil {
		t.Fatal("a protected friend was sent after the player")
	}
}

// a companion never turns on the player; their own script is otherwise untouched
func TestCompanionNeverHostile(t *testing.T) {
	c := pid('K')
	rcptWorld(t, Ped{ID: c, Human: true, HP: 200, X: 2, Follower: true})
	withNPC(c, func(n *NPC) { n.Following = true })
	if ok, _ := canActorAttackTarget(c, "player", "test"); ok {
		t.Fatal("companion allowed to attack the player")
	}
	if emergencyBlocks(c, "face") != "" {
		t.Fatal("companions are left to their own script")
	}
}
