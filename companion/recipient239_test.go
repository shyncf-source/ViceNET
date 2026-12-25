package main

import (
	"strings"
	"testing"
)

// The dialogue recipient regression scenarios (2.2.39). The model's part (what it says) can't run here: these
// check the routing ViceNet decides, which is what sent lines to the player before.

func rcptWorld(t *testing.T, peds ...Ped) *Snapshot {
	t.Helper()
	s := snap(peds...)
	setWorld(s)
	observeNPCs(s)
	return s
}

func pid(c byte) string { return strings.Repeat(string(c), 32) }

// 1, 3, 11: a stranger addresses an unnamed companion about the rifle on her back; her name isn't known and that
// changes nothing about who it's said to; the rifle is hers in what the model is told.
func TestStrangerAddressesUnnamedCompanionAboutWeapon(t *testing.T) {
	dana, comp := pid('d'), pid('c')
	s := rcptWorld(t, Ped{ID: dana, Human: true, HP: 200, X: 2}, Ped{ID: comp, Human: true, HP: 200, X: 3, Follower: true, Bwpn: 0x12345678})
	withNPC(dana, func(n *NPC) { n.Name = "Dana Wells" })
	withNPC(comp, func(n *NPC) { n.Name, n.Following, n.Male = "Rosa", true, false })
	if knowsNameOf(dana, comp) {
		t.Skip("Dana already knows her name in this state")
	}
	to, rec := chooseRecipient(s, dana, "", comp, "Rosa has a rifle on her back")
	if to != comp || rec.Fallback || rec.NameKnown {
		t.Fatalf("went to %q (%+v): must be the companion, name unknown, no fallback", to, rec)
	}
	refs := buildActorRefs(s, dana, to, comp)
	note := actorRefsNote(refs, to, true)
	if strings.Contains(note, "Rosa") {
		t.Fatalf("an unknown name reached the prompt: %s", note)
	}
	var owner, player actorRef
	for _, r := range refs {
		if r.ID == comp {
			owner = r
		}
		if r.ID == "player" {
			player = r
		}
	}
	if !strings.Contains(strings.Join(owner.Obs, ";"), "back") {
		t.Fatalf("the rifle must be listed as hers: %+v", owner)
	}
	if strings.Contains(strings.Join(player.Obs, ";"), "back") {
		t.Fatalf("the rifle must not be the player's: %+v", player)
	}
}

// 2, 4: a stranger compliments another stranger's outfit; two unknown NPCs start talking.
func TestStrangersTalkToEachOther(t *testing.T) {
	a, b := pid('1'), pid('2')
	s := rcptWorld(t, Ped{ID: a, Human: true, HP: 200, X: 30}, Ped{ID: b, Human: true, HP: 200, X: 31})
	if to, _ := chooseRecipient(s, a, "", b, "she changed into a red dress"); to != b {
		t.Fatalf("outfit compliment went to %q", to)
	}
	if to, _ := chooseRecipient(s, a, b, "", "small talk"); to != b {
		t.Fatalf("stranger to stranger went to %q", to)
	}
}

// 5: several women with the player, only one carries the gun: the line is for her.
func TestOnlyTheOwnerOfTheItem(t *testing.T) {
	sp, c1, c2, c3 := pid('s'), pid('x'), pid('y'), pid('z')
	s := rcptWorld(t, Ped{ID: sp, Human: true, HP: 200, X: 2},
		Ped{ID: c1, Human: true, HP: 200, X: 2.5, Follower: true},
		Ped{ID: c2, Human: true, HP: 200, X: 3, Follower: true, Wpn: 0x1B06D571},
		Ped{ID: c3, Human: true, HP: 200, X: 3.5, Follower: true})
	to, _ := chooseRecipient(s, sp, "", c2, "a woman with the player has a gun in hand")
	if to != c2 {
		t.Fatalf("went to %q, not the one holding the gun", to)
	}
	for _, r := range buildActorRefs(s, sp, to, c2) {
		has := strings.Contains(strings.Join(r.Obs, ";"), "in hand")
		if has != (r.ID == c2) {
			t.Fatalf("the gun is listed on the wrong person: %+v", r)
		}
	}
}

// 6: asking the player about a companion: the model names the player (TO: A#) and it resolves to the player.
func TestAskPlayerAboutCompanion(t *testing.T) {
	sp, comp := pid('q'), pid('w')
	s := rcptWorld(t, Ped{ID: sp, Human: true, HP: 200, X: 2}, Ped{ID: comp, Human: true, HP: 200, X: 3, Follower: true})
	refs := buildActorRefs(s, sp, comp, comp)
	ref := ""
	for _, r := range refs {
		if r.ID == "player" {
			ref = r.Ref
		}
	}
	rest, got := splitTo("TO: " + ref + "\nIs she always this quiet?\nTONE: curious")
	if got != ref || strings.Contains(rest, "TO:") {
		t.Fatalf("TO line not read: %q / %q", got, rest)
	}
	if id, ok := resolveRef(refs, got, s, sp); !ok || id != "player" {
		t.Fatalf("resolved to %q", id)
	}
	if early, ok := lineReady("TO: " + ref + "\nIs she always this quiet?\nTONE: curious\n"); !ok || !strings.Contains(early, "quiet") {
		t.Fatalf("streaming with a TO line: %q %v", early, ok)
	}
}

// 7, 12, 13: directed lines keep their recipient (a companion to another companion, a quest NPC to the
// participant, a line to the player): only an autoRecipient target is ever chosen.
func TestDirectedRecipientsKept(t *testing.T) {
	for _, tg := range []string{pid('e'), "player"} {
		if _, _, auto := parseAutoRecipient(tg); auto {
			t.Fatalf("%s treated as auto", tg)
		}
	}
	p, s2, auto := parseAutoRecipient(autoRecipient(pid('e'), pid('f')))
	if !auto || p != pid('e') || s2 != pid('f') {
		t.Fatal("autoRecipient round trip")
	}
}

// 9: the one it was for left before the line: not said, and never to the player instead.
func TestRecipientGoneNeverPlayer(t *testing.T) {
	sp := pid('g')
	s := rcptWorld(t, Ped{ID: sp, Human: true, HP: 200, X: 2})
	to, rec := chooseRecipient(s, sp, pid('h'), "", "they were talking")
	if to != "" || !rec.Dropped || !rec.Fallback {
		t.Fatalf("went to %q (%+v): must be dropped", to, rec)
	}
	// nobody in particular: the nearest person who isn't the player, not the player by default
	other := pid('i')
	s = rcptWorld(t, Ped{ID: sp, Human: true, HP: 200, X: 2}, Ped{ID: other, Human: true, HP: 200, X: 4})
	if to, _ := chooseRecipient(s, sp, "", "", "a remark"); to != other {
		t.Fatalf("no preference went to %q", to)
	}
}

// 10: an external mod directs a line to an unnamed NPC by its ID; an ID that isn't around is an error.
func TestAPIRecipientByID(t *testing.T) {
	x := pid('j')
	rcptWorld(t, Ped{ID: x, Human: true, HP: 200, X: 2})
	if id, ok := resolveActorID(x); !ok || id != x {
		t.Fatalf("live ped id: %q %v", id, ok)
	}
	if id, ok := resolveActorID(pid('k')); ok || id == "player" {
		t.Fatalf("unknown id resolved to %q", id)
	}
}
