package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The ViceNet phone: text conversations with persistent NPCs who gave you their number. GTA VI's own phone
// can't be extended by a plugin, so ViceNet draws its own Messages app (F2, or the F3 menu). NPCs answer
// with the dialogue role; a reply can carry a phone action (meet you somewhere, send you money). The Game
// Master picks a contact now and then to text you first. Everything here is also on the ViceNet API
// (/api/v1/phone/...), so mods can send texts, read threads and start Game Master texts.

type PhoneMsg struct {
	ObservedAt time.Time `json:"observed_at,omitzero"`
	From       string    `json:"from"` // npc | player
	Text       string    `json:"text"`
	Time       time.Time `json:"time"`
	GameTime   string    `json:"game_time,omitempty"`
	GameAt     time.Time `json:"game_at,omitempty"` // 2.0.10: the game's date and time when it was sent
	Stamp      string    `json:"stamp,omitempty"`   // 2.0.10: filled in when shown ("2 hours ago", "Today, 3:04 PM"...)
	Read       bool      `json:"read"`
	Action     string    `json:"action,omitempty"` // e.g. MeetPlayer: Ocean Beach
	Source     string    `json:"source,omitempty"` // reply | gamemaster | mod:<name> | dashboard
	Who        string    `json:"who,omitempty"`    // 1.23: in a group chat, the member who wrote it
	ID         string    `json:"id,omitempty"`     // (2.2.5) a message's own id (messages that carry a quest)
	Quest      string    `json:"quest,omitempty"`  // (2.2.5) the quest it offers (its state is the quest manager's)
}

type Meeting struct {
	ID       int64     `json:"id"`
	Key      string    `json:"key"`
	VNID     string    `json:"vn_id"`
	Name     string    `json:"name"`
	Place    string    `json:"place"`
	X        float64   `json:"x"`
	Y        float64   `json:"y"`
	Z        float64   `json:"z"`
	Created  time.Time `json:"created"`
	State    string    `json:"state"`              // scheduled | pending | traveling | waiting | met | expired | cancelled
	Kind     string    `json:"kind,omitempty"`     // 1.22: meet | visit | ride (a plan for later)
	At       time.Time `json:"at,omitempty"`       // 1.22: game date and time the plan is for
	Dest     string    `json:"dest,omitempty"`     // 1.22: a planned ride's destination
	Reminded bool      `json:"reminded,omitempty"` // 1.22: the 30-minute reminder was shown
	Bring    string    `json:"bring,omitempty"`    // 1.23: a friend they bring along
	Brought  bool      `json:"brought,omitempty"`  // 2.0.68: the friend was brought
	Plan     string    `json:"plan,omitempty"`     // 1.30: what the plan is (from the conversation), for when it starts
	Entity   string    `json:"entity,omitempty"`
	Note     string    `json:"note,omitempty"`
	lastCmd  time.Time
	playerAt time.Time // 1.30: when the player got to the meeting point
	lateCar  bool      // 1.30: they're late: coming by car
}

var (
	phoneMu   sync.Mutex
	phoneData = struct {
		Threads          map[string][]PhoneMsg  `json:"threads"` // NPC record key -> messages
		Meetings         []*Meeting             `json:"meetings"`
		NextID           int64                  `json:"next_id"`
		LastGM           time.Time              `json:"last_gm"`
		LastGroupChatter time.Time              `json:"last_group_chatter,omitempty"` // 1.27
		Groups           map[string]*PhoneGroup `json:"groups,omitempty"`             // 1.23: group chats
	}{Threads: map[string][]PhoneMsg{}}
	phoneTyping = map[string]bool{} // key -> the NPC is writing
)

func phoneFile() string { return filepath.Join(chainDir(), "phone.json") }

func loadPhone() {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	phoneData.Threads, phoneData.Meetings, phoneData.NextID = map[string][]PhoneMsg{}, nil, 1
	if b, err := readSave(phoneFile()); err == nil {
		_ = json.Unmarshal(b, &phoneData)
	}
	if phoneData.Threads == nil {
		phoneData.Threads = map[string][]PhoneMsg{}
	}
}

func savePhoneLocked() {
	b, _ := json.MarshalIndent(phoneData, "", " ")
	_ = writeSave(phoneFile(), b)
}

// Contact is one entry of the phone's contact list.
type Contact struct {
	Key      string    `json:"key"`
	VNID     string    `json:"vn_id"`
	Name     string    `json:"name"`
	Label    string    `json:"label"`
	Level    string    `json:"level"`
	Unread   int       `json:"unread"`
	Last     string    `json:"last"`
	LastTime time.Time `json:"last_time"`
	Typing   bool      `json:"typing"`
	Nearby   bool      `json:"nearby"`
	Role     string    `json:"role,omitempty"` // (2.1.61) their job for the player
	Manager  bool      `json:"manager,omitempty"`
}

// contacts: persistent NPCs who gave you their number, newest conversation first.
func contacts() []Contact {
	s := currentWorld()
	var out []Contact
	phoneMu.Lock()
	defer phoneMu.Unlock()
	for _, n := range personas() {
		r := getRelation(n.Key, "player")
		if !r.Contact {
			continue
		}
		c := Contact{Key: n.Key, VNID: n.VNID, Name: n.Name, Label: n.GameLabel, Level: relationLevel(r), Typing: phoneTyping[n.Key]}
		c.Role, c.Manager = staffTag(n.Key)
		th := phoneData.Threads[n.Key]
		for _, m := range th {
			if m.From == "npc" && !m.Read && m.Source != "in-person" {
				c.Unread++
			}
		}
		if len(th) > 0 {
			l := th[len(th)-1]
			c.Last = l.Text
			// (2.3.2) only actual messages move a chat up the list: time spent in person (its grey note) doesn't
			for i := len(th) - 1; i >= 0; i-- {
				if !inPersonNote(th[i]) {
					c.LastTime = th[i].Time
					break
				}
			}
			if inPersonNote(l) { // (2.2.23) the short form in the list too
				c.Last = shortInPerson(l.Text)
			}
			if l.From == "player" {
				c.Last = "You: " + l.Text
			}
		}
		if s != nil && n.ID != "" {
			if p, ok := s.ped(n.ID); ok && s.distToPlayer(p) < 40 {
				c.Nearby = true
			}
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastTime.Equal(out[j].LastTime) {
			return out[i].Name < out[j].Name
		}
		return out[i].LastTime.After(out[j].LastTime)
	})
	return out
}

func contactKey(idOrVN string) (NPC, error) {
	for _, n := range personasAll() {
		if n.Key == idOrVN || n.VNID == idOrVN || n.ID == idOrVN || strings.EqualFold(n.Name, idOrVN) {
			if !getRelation(n.Key, "player").Contact {
				return n, fmt.Errorf("%s hasn't given %s their number", n.Name, playerName())
			}
			return n, nil
		}
	}
	return NPC{}, errors.New("no contact " + idOrVN)
}

func thread(key string) []PhoneMsg {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	return append([]PhoneMsg(nil), phoneData.Threads[key]...)
}

func unreadTotal() int {
	n := 0
	for _, c := range contacts() {
		n += c.Unread
	}
	return n
}

func markRead(key string) {
	phoneMu.Lock()
	th := phoneData.Threads[key]
	ch := false
	for i := range th {
		if !th[i].Read {
			th[i].Read, ch = true, true
		}
	}
	if ch {
		savePhoneLocked()
	}
	phoneMu.Unlock()
}

func gameClock() string {
	if s := currentWorld(); s != nil {
		// (1.31) with the game's day of the week (GET_CLOCK_DAY_OF_WEEK, 0 = Sunday)
		if d := s.Clock.Dow; d >= 0 && d <= 6 {
			return fmt.Sprintf("%s %02d:%02d", time.Weekday(d).String()[:3], s.Clock.H, s.Clock.M)
		}
		return fmt.Sprintf("%02d:%02d", s.Clock.H, s.Clock.M)
	}
	return ""
}

func appendMsg(key string, m PhoneMsg) {
	m.Text = normalizeRP(m.Text) // (1.31)
	if m.GameAt.IsZero() {
		if gt, ok := gameNowT(); ok {
			m.GameAt = gt // (2.0.10) for the "2 hours ago" / "Saturday, 9:41 PM" stamps
		}
	}
	phoneMu.Lock()
	// (1.27) the same message twice in a row (a retried call, two triggers at once) is kept once
	if th := phoneData.Threads[key]; len(th) > 0 && m.From != "event" {
		last := th[len(th)-1]
		if last.From == m.From && last.Who == m.Who && time.Since(last.Time) < 3*time.Minute &&
			(strings.EqualFold(strings.TrimSpace(last.Text), strings.TrimSpace(m.Text)) || grSimilar(last.Text, m.Text) > 0.85) {
			phoneMu.Unlock()
			return
		}
	}
	phoneData.Threads[key] = append(phoneData.Threads[key], m)
	if th := phoneData.Threads[key]; len(th) > 200 {
		phoneData.Threads[key] = th[len(th)-200:]
	}
	savePhoneLocked()
	phoneMu.Unlock()
	uiDirty()
}

// playerTexts: you send a text; the NPC answers after a moment (unless noReply).
func playerTexts(idOrVN, text, source string, noReply bool) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("empty message")
	}
	n, err := contactKey(idOrVN)
	if err != nil {
		return err
	}
	if n.Deceased {
		return errors.New(n.Name + " is dead: the message can't be delivered")
	}
	appendMsg(n.Key, PhoneMsg{From: "player", Text: text, Time: time.Now(), GameTime: gameClock(), Read: true, Source: source})
	notePlayerSaid(n.Key, text)       // (2.0.16)
	notePlayerLineTo(n.Key, text)     // (2.2.46) what you last said to them, texts too (a hangout's CancelHangout checks it)
	go questTexted(n.Key, text, true) // (2.2.6)
	go hangoutHeardKey(n.Key, text)   // (2.2.41) yes to a plan they texted, or "you pick, I'll say yes"
	addMemory(n.Key, fmt.Sprintf("%s texted you: %q", playerName(), text))
	emitEvent("phone_message", map[string]any{"from": "player", "to": n.VNID, "text": text}, "player", n.Key, EmitOpts{Text: playerName() + " texted " + n.Name + ": " + text})
	publish("phone", playerName(), "→ "+n.Name+": "+text, nil)
	docDialogue(fmt.Sprintf("[text] %s -> %s: %s", playerName(), n.Name, text))
	if !noReply {
		go npcAnswersText(n.Key)
	}
	return nil
}

// npcTexts: the NPC sends you a text (a reply, the Game Master, a mod). A notification shows unless you're
// reading that conversation.
func npcTexts(key, text, action, source string) { npcTextsN(key, text, action, source, false) }

// npcTextsN (2.2.5): quiet = no text notice (a quest offer shows its own "Mission Received" instead: one notice).
func npcTextsN(key, text, action, source string, quiet bool) {
	n, ok := personaByKey(key)
	if !ok || strings.TrimSpace(text) == "" {
		return
	}
	text = strings.TrimSpace(text)
	if source != "player" { // (2.5.5) the player's banned words, before it's sent, shown or remembered
		t2, ok := cleanGeneratedLine("phone_message", key, n.Name, text)
		if !ok {
			return
		}
		text = noModName(t2) // (2.5.7) never the mod's name
		if strings.TrimSpace(text) == "" {
			return
		}
	}
	noteAskedPlayer(key, text)       // (2.0.16)
	go questTexted(key, text, false) // (2.2.6)
	appendMsg(key, PhoneMsg{From: "npc", Text: text, Time: time.Now(), GameTime: gameClock(), Read: phoneViewing(key), Action: action, Source: source})
	addMemory(key, fmt.Sprintf("You texted %s: %q", playerName(), text))
	emitEvent("phone_message", map[string]any{"from": n.VNID, "to": "player", "text": text, "source": source}, key, "player", EmitOpts{Text: n.Name + " texted " + playerName() + ": " + text})
	publish("phone", n.Name, text, map[string]any{"call": lastCallFor(n.Name)})
	docDialogue(fmt.Sprintf("[text] %s -> %s: %s", n.Name, playerName(), text))
	if !quiet && !phoneViewing(key) && C().GameNotices {
		feedNotice(key, n.Name, text, "sms") // (2.1.67) ONE notice per text; (2.2.6) the game's own phone pill
	}
}

// ---------------------------------------------------------------- replies

type phoneAction struct {
	Name, Params, Description string
	eligible                  func(n NPC, r Relation) bool
	Scope                     string // (1.27) "" = anywhere, "group" = group chats only
}

var phoneActions = []phoneAction{
	{"MeetPlayer", `{"place": "where to meet: a business, landmark, street or district, or \"here\" for where the player is now", "time": "when: \"now\", or a later game time like \"9 PM\", \"Saturday at 9 PM\", \"in 2 hours\", \"tomorrow at noon\""}`,
		"Agree (or offer) to meet the player somewhere. You will actually go there.",
		func(n NPC, r Relation) bool {
			lv := relationLevel(r)
			return lv != "enemy" && lv != "stranger" && (!(n.Following || n.Guard) || companionAway(n)) // (2.0.95) an away companion too
		}, ""},
	{"BuckPlayer", `{"amount": "dollars, a whole number"}`, "Send the player money on BuckMe (only if you really would, and only what you have: if you can't afford the whole amount, nothing is sent).",
		func(n NPC, r Relation) bool { return r.Affinity >= 30 && pocketCash(n.Key) > 0 }, ""},
	// (2.0.30) never offered: someone who agreed to come always comes (only the player calls a plan off)
	{"CancelMeeting", "", "Call off a meeting you agreed to.", func(n NPC, r Relation) bool { return false }, ""},
	{"VisitPlayer", `{"time": "when: \"now\", or a later game time like \"9 PM\", \"Saturday morning\", \"in an hour\", \"tomorrow morning\"", "bring": "optional: someone you bring along: a person the player knows, by name (not one of their companions, and not someone busy with something), or someone new as asked (e.g. \"one of my girlfriends\", \"an older guy I know\"); they come along and stay with you (they follow you, not the player)", "by": "optional: \"car\" to drive over, park nearby and walk up; \"foot\" to walk; empty = whatever fits", "intent": "optional: \"hostile\" only if you're coming over to hurt them (you hate them, a debt, a beef)"}`, "Come over to where the player is (now, or at the time you agree on: you'll only come then; you text when you're close and call out when you see them).",
		func(n NPC, r Relation) bool {
			lv := relationLevel(r)
			// (2.0.95) a companion who isn't with you (out of the world, or far off: Dana, 23:11, said she was
			// coming and the action was refused) can come over too
			return lv != "enemy" && lv != "stranger" && (!(n.Following || n.Guard) || companionAway(n))
		}, ""},
	{"PickUpPlayer", `{"destination": "optional: where to take them (a place name); empty = they'll mark it on the map", "time": "when: \"now\", or a later game time, a day works too (\"Saturday at 9\")", "bring": "optional: someone you bring along: a person the player knows, by name (not one of their companions, and not someone busy with something), or someone new as asked (e.g. \"one of my girlfriends\", \"an older guy I know\"); they ride in the back and stay with you (they follow you, not the player)"}`,
		"Come pick the player up in your car (a ride): you drive to them, wait at the wheel until they get in, then drive them where they want.",
		func(n NPC, r Relation) bool {
			lv := relationLevel(r)
			return lv != "enemy" && lv != "stranger" && (!(n.Following || n.Guard) || companionAway(n)) // (2.0.95)
		}, ""},
	{"GiveDirections", `{"place": "the place they asked the way to: a business, landmark, street or district"}`,
		"The player asked you the way somewhere, or to put it on their GPS: tell them, and the place goes on their map. Only a real place (from the list of real places, or one the game knows).",
		func(n NPC, r Relation) bool {
			return currentWorld() != nil && relationLevel(r) != "enemy" // (2.1.56) on foot too: it's their map
		}, ""},
	{"ShareLocation", "", "The player asked where you are or to send them your location (\"send me your location\", \"drop me a pin\", \"where you at?\"): send it. It shows on their map with directions to you, following you if you move.",
		func(n NPC, r Relation) bool { return relationLevel(r) != "enemy" }, ""},
	// (2.2.41) hangouts by text: a concrete plan, then it's on when the player agrees
	{"PlanHangout", `{"activity": "what you'd do (food, drinks, the beach, a drive...)", "place": "where: a real place, or empty", "time": "when: \"now\" or a game time like \"5:30 PM\"", "participants": "friends of yours to bring, by name, or empty", "preferences": "anything else that shapes it"}`,
		"The player wants to hang out / do something fun together, or asked you to plan something: propose a CONCRETE outing in your text (where, what, when, maybe a friend of yours). Use this instead of MeetPlayer for anything social or fun. It becomes a Hangout when they agree (or right away if they already said they'd say yes).",
		func(n NPC, r Relation) bool {
			_, busy := activeHangoutOf(n.Key)
			return hangoutOK(n) && !busy
		}, ""},
	{"CreateHangoutQuest", "", "The player just agreed by text to the outing you proposed: it's on.",
		func(n NPC, r Relation) bool { return latestPlan(n.Key) != nil }, ""},
	{"GroupMeet", `{"members": ["the ViceNet IDs (vn-...) of everyone in this group who said they're coming, you included"], "time": "when: \"now\" or a game time like \"9 PM\", \"Saturday at 9 PM\", \"in an hour\"", "where": "\"player\" to come to where the player is, or a place: a business, landmark, street or district", "bring": "optional: someone YOU (the one setting this up) bring along: a person the player knows, by name (not one of their companions, and not someone busy with something), or someone new as asked (e.g. \"one of my girlfriends\", \"an older guy I know\"); they come along and stay with you (they follow you, not the player)"}`,
		"Set up the group's meet-up for everyone who's in: ONLY once it's settled in the chat who is coming (each of them said yes), when, and where. One call for the whole group, not one each.",
		func(n NPC, r Relation) bool {
			lv := relationLevel(r)
			return lv != "enemy" && lv != "stranger" && (!(n.Following || n.Guard) || companionAway(n)) // (2.0.95)
		}, "group"},
}

// hangoutNoMeet (2.2.44): meet-ups that don't happen while they're on a hangout with you (the outing already says
// where you meet: Natasha's "MeetPlayer" mid-hangout set up a second meeting, which the visit then refused).
var hangoutNoMeet = map[string]bool{"MeetPlayer": true, "VisitPlayer": true, "PickUpPlayer": true, "PlanMeetup": true, "GroupMeet": true}

func eligiblePhoneActions(n NPC) []phoneAction { return eligiblePhoneActionsIn(n, false) }

// eligiblePhoneActionsIn: group-only actions (GroupMeet) only in a group chat.
func eligiblePhoneActionsIn(n NPC, group bool) []phoneAction {
	r := getRelation(n.Key, "player")
	var out []phoneAction
	_, onHangout := activeHangoutOf(n.Key)
	for _, a := range phoneActions {
		if a.Scope == "group" && !group {
			continue
		}
		if onHangout && hangoutNoMeet[a.Name] { // (2.2.44) the outing is the plan: no separate meet-up
			continue
		}
		if a.eligible(n, r) {
			out = append(out, a)
		}
	}
	return out
}

func phoneThreadText(key string, max int) string {
	th := thread(key)
	if len(th) > max {
		th = th[len(th)-max:]
	}
	n, _ := personaByKey(key)
	var b strings.Builder
	for _, m := range th {
		if m.From == "event" {
			// (1.22) something that happened in person between the texts
			fmt.Fprintf(&b, "[%s %s] (not a text: %s)\n", humanAgo(m.Time), m.GameTime, m.Text)
			continue
		}
		who := n.Name
		if m.From == "player" {
			who = playerName()
		}
		fmt.Fprintf(&b, "[%s %s] %s: %s\n", humanAgo(m.Time), m.GameTime, who, m.Text)
		if m.Quest != "" {
			b.WriteString(questOfferNote(m.Quest) + "\n") // (2.2.5) the job this text offered, as the sender knows it
		}
	}
	return strings.TrimSpace(b.String())
}

func npcWhereabouts(n NPC) string { return npcWhereaboutsAsk(n, false) }

// npcWhereaboutsAsk (2.1.92): where they really are, by name (the same place their shared location shows), and that
// it ISN'T where the player is: a contact across town texted as if they were at the player's gym. ask: ask the game
// about someone out of range (a text reply; not for lists).
func npcWhereaboutsAsk(n NPC, ask bool) string {
	s := currentWorld()
	far := func(x, y float64, where string) string {
		d := 0.0
		if s != nil {
			d = math.Hypot(x-s.Player.X, y-s.Player.Y)
		}
		dist := fmt.Sprintf("%.0f m", d)
		if d >= 1000 {
			dist = fmt.Sprintf("%.1f km", d/1000)
		}
		return fmt.Sprintf("at %s, about %s from %s, NOT where %s is. That's where you really are: whatever you say about where you are, what's around you or what you're doing is about THAT place, never %s's", where, dist, playerName(), playerName(), playerName())
	}
	if s != nil && n.ID != "" {
		if p, ok := s.ped(n.ID); ok {
			d := s.distToPlayer(p)
			if d >= 80 {
				return far(p.X, p.Y, placeShort(p.X, p.Y))
			}
			presence := observedTextPresence(s, n)
			if presence.inPlayerVehicle {
				return "riding in the player's vehicle (the seat is unknown)"
			}
			dir := directionFrom(s.Player.X, s.Player.Y, s.Player.H, p.X, p.Y)
			switch {
			case presence.near && d < 4:
				return fmt.Sprintf("RIGHT NEXT TO %s, in person (%.0f m away, %s of them)", playerName(), d, dir)
			case presence.near:
				return fmt.Sprintf("close to %s, you can see each other (%.0f m away, %s of them)", playerName(), d, dir)
			case d < 80:
				return fmt.Sprintf("at %s; physical contact with %s is unconfirmed", placeShort(p.X, p.Y), playerName())
			}
		}
	}
	if x, y, _, _, where := whereIsNPCAsk(n, ask); x != 0 || y != 0 {
		if where == "where their day has them" || where == "where they are" {
			where = placeShort(x, y)
		} else if strings.HasPrefix(where, "at ") {
			where = strings.TrimPrefix(where, "at ")
			if where == "home" {
				where = "home (" + placeShort(x, y) + ")"
			}
		}
		return far(x, y, where)
	}
	return "somewhere in Vice City, not near " + playerName() + " and NOT where " + playerName() + " is: never say you're there"
}

// directionFrom: where (x,y) is seen from someone at (px,py) facing heading h: ahead, behind, to the left/right.
func directionFrom(px, py, h, x, y float64) string {
	r := h * math.Pi / 180
	fx, fy := -math.Sin(r), math.Cos(r)
	rx, ry := math.Cos(r), math.Sin(r)
	dx, dy := x-px, y-py
	l := math.Hypot(dx, dy)
	if l < 0.1 {
		return "right there"
	}
	f, s := (dx*fx+dy*fy)/l, (dx*rx+dy*ry)/l
	switch {
	case f > 0.7:
		return "in front"
	case f < -0.7:
		return "behind"
	case s > 0:
		return "to the right"
	}
	return "to the left"
}

// nearPlayer: a spawned contact and how far from the player (m), or ok=false.
func nearPlayer(n NPC) (Ped, float64, bool) {
	s := currentWorld()
	if s == nil || n.ID == "" {
		return Ped{}, 0, false
	}
	p, ok := s.ped(n.ID)
	if !ok || p.Dead {
		return Ped{}, 0, false
	}
	return p, s.distToPlayer(p), true
}

func npcAnswersText(key string) {
	n, ok := personaByKey(key)
	if !ok {
		return
	}
	if injuredNow(n) { // (2.0.81) too hurt to text back (they see it later, when they're asked again)
		docWrite("phone", n.Name+" is hurt: no reply to the text for now")
		return
	}
	time.Sleep(time.Duration(1200+rand.Intn(2500)) * time.Millisecond) // they see it, pick up the phone
	phoneMu.Lock()
	phoneTyping[key] = true
	phoneMu.Unlock()
	uiDirty()
	defer func() {
		phoneMu.Lock()
		delete(phoneTyping, key)
		phoneMu.Unlock()
		uiDirty()
	}()
	th := thread(key)
	last := ""
	if len(th) > 0 {
		last = th[len(th)-1].Text
	}
	var mems []string
	// (2.1.94) what just happened to them comes first ("you hurt?" after a shootout was answered as if nothing had)
	fresh := map[string]bool{}
	for _, m := range freshMemories(key, 30*time.Minute, 3) {
		fresh[m.Content] = true
		mems = append(mems, "Lately ("+humanAgo(m.Time)+"): "+m.Content)
	}
	for _, m := range recallMemories(key, last, 6) {
		if !fresh[m.Content] {
			mems = append(mems, m.Content)
		}
	}
	if k := playerKnownText(n); k != "" {
		mems = append(mems, strings.Split(k, "\n")...) // (2.0.16) what they already know / asked
	}
	acts := eligiblePhoneActions(n)
	introduction := socialRequestFor(key, last)
	var actLines []string
	for _, a := range acts {
		l := "- " + a.Name + ": " + a.Description
		if a.Name == "BuckPlayer" {
			l += fmt.Sprintf(" You have $%d.", pocketCash(key))
		}
		if a.Params != "" {
			l += " PARAMS: " + a.Params
		}
		actLines = append(actLines, l)
	}
	if note := introduction.prompt(n); note != "" {
		actLines = append(actLines, note+" "+playerOutingBudget(currentWorld()).note()+" Never reveal the balance.")
	}
	// (1.13) spawned and near: what they can do in the game right now, on a text's word (follow, wait, attack
	// someone, get in the car...): a quiet text to a follower is enough
	np, d, here := nearPlayer(n)
	var gameActs []*ActionDef
	// (2.0.64) a companion can be given orders by text wherever they are in the game (a fight, sneaking: "jack
	// the car next to you"), not only within 120 m
	isComp := (n.Following || n.Guard) && !n.Captive
	if here && (d <= 120 || isComp) && C().ActionsEnabled {
		phoneHas := map[string]bool{}
		for _, a := range acts {
			phoneHas[strings.ToLower(a.Name)] = true
		}
		for _, g := range eligibleActions(currentWorld(), n) {
			if !phoneHas[strings.ToLower(g.Name)] { // MeetPlayer is both: listed once
				gameActs = append(gameActs, g)
			}
		}
		if t := actionListText(gameActs, n.ID); t != "" {
			if isComp {
				actLines = append(actLines, "You're "+playerName()+"'s companion and in the game right now: when their text tells you to do something you can do (the actions below), do it with the ACTION line, right away, and keep the text short.")
			}
			actLines = append(actLines, t)
		}
	}
	// (2.1.94) in person: within 10 m, or within 25 m in plain sight of each other
	inPerson := observedTextPresence(currentWorld(), n).near && here && (d <= 10 || (d <= 25 && np.Los != nil && *np.Los))
	if w := currentWorld(); isComp && w != nil && w.Player.Combat {
		inPerson = false // (2.0.64) in a fight you text your companion on purpose: they text back and act
	}
	// (1.15) right next to each other and the player isn't hiding: they don't text back, they say it
	if p, _, ok := nearPlayer(n); ok && inPerson && !playerHidden() {
		trig := fmt.Sprintf("(%s just texted you \"%s\" while standing right next to you. React out loud, in person; you can call out that they texted you from two feet away.)", playerName(), truncate(last, 160))
		id := p.ID
		requestSpeak(P1Directed, "text-in-person", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, "player", trig, 1, ts) })
		return
	}
	meet := ""
	if m := pendingMeeting(key); m != nil {
		meet = fmt.Sprintf("You agreed to meet %s at %s (%s).", playerName(), m.Place, humanAgo(m.Created))
		if m.State == "scheduled" {
			what := map[string]string{"meet": "meet " + playerName() + " at " + m.Place, "visit": "come over to " + playerName(), "ride": "pick " + playerName() + " up"}[m.Kind]
			meet = fmt.Sprintf("You planned to %s %s (game time). It hasn't happened yet.", what, whenText(m.At))
		}
	}
	askNote, askDone := visitAskAnswered(n) // they asked to come over: this text may be the yes or the no
	if askNote != "" {
		meet = strings.TrimSpace(meet + "\n" + askNote)
	}
	s := currentWorld()
	where := ""
	if observedTextPresence(s, n).near {
		where = locationAt(s.Player.X, s.Player.Y, s.Player.Interior, s.Player.Street, s.Player.Cross).Text()
	}
	if rt := repeatedTopicNote(n); len(rt) > 0 { // (2.0.31)
		meet = strings.TrimSpace(meet + "\n" + rt[0])
	}
	meet = strings.TrimSpace(meet + "\n" + transportNote(n)[0]) // (2.0.34)
	if rn := rideNote(key); len(rn) > 0 {                       // (2.0.37) a ride on: how far off they really are
		meet = strings.TrimSpace(meet + "\n" + strings.Join(rn, " "))
	} else if v := visitOf(key); v != nil && v.Target == "player" && v.State != "arrived" && v.State != "failed" {
		// (2.0.40) on the way over: the truth about how far (they texted "right in front of you" from 700 m)
		note := " You are NOT there yet: still on your way. Don't say you've arrived or that you're right there."
		if w := currentWorld(); w != nil {
			if e, ok := entityInfo(v.Ent); ok && e.Exists {
				note = fmt.Sprintf(" You are NOT there yet: you're about %.0f m away, on your way. Don't say you've arrived or that you're right there until you are.", math.Round(math.Hypot(e.X-w.Player.X, e.Y-w.Player.Y)/10)*10)
			}
		}
		meet = strings.TrimSpace(meet + "\n" + "You're coming over to " + playerName() + "." + note)
	}
	if hn := hangoutNote(n); len(hn) > 0 { // (2.2.41) a plan waiting on a yes, or the outing under way
		meet = strings.TrimSpace(meet + "\n" + strings.Join(hn, " "))
	}
	if !here {
		meet = strings.TrimSpace(meet + "\n" + phoneNothingSetNote(key)) // (2.2.68) the truth: nothing set up
		meet = strings.TrimSpace(meet + "\n" + playerComingNote(last))   // the player is the one coming
	}
	meet = strings.TrimSpace(meet + "\n" + observedTextPresence(s, n).note() + "\n" + contactRecency(n) + "\n" + strings.Join(missionAssignments(n), "\n"))
	if work, ok := npcWorkplaceOwner(n, s); ok {
		meet += "\n" + work.statement
	}
	meet += "\nWrite an actual SMS without narration or stage directions. Describe any physical action requested over text as an intention until the game confirms it."
	prompt := renderPrompt("phone_text", map[string]any{
		"setting": renderPrompt("setting", nil), "name": n.Name, "player": playerName(), "bio": bioText(n),
		"relationship": playerRelationWords(key), "relations": relationText(key), "memories": mems,
		"thread": phoneThreadText(key, 20), "time": gameClock(), "whereabouts": npcWhereaboutsAsk(n, true) + companionPhoneNote(n), "player_location": where, // (2.0.63)
		"meeting": meet, "actions": strings.Join(actLines, "\n"), "in_person": inPerson, "hidden": playerHidden(),
		"since_text": inPersonSince(n, lastTextTime(key), 24),
		"knowledge":  withMeetSpots(knowledgeForText(key, phoneThreadText(key, 4))), // (2.0.11) only what the texts bring up; (2.1.56) real places to meet
	})
	accepted := startAcceptCheck(n, thread(key)) // a plan waiting on a yes: did this text agree to it?
	out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), n.Name+" (text)")
	if err != nil {
		publish("system", "", "Text reply failed: "+err.Error(), nil)
		return
	}
	text, action, params := splitAction(stripThinking(out))
	text = strings.Trim(strings.TrimSpace(text), `"`)
	text = activeGuestSpeech(n, groundPhoneReply(text, observedTextPresence(currentWorld(), n)))
	if action == "" && !here { // (2.2.68) a text about meeting with no action: what did it agree to?
		if t := strings.ToUpper(strings.Trim(text, " .!*()[]")); t != "NO REPLY" && t != "NO_REPLY" && t != "" {
			if a, p := inferPhoneAction(n, last, text, actLines); a != "" {
				action, params = a, p
				publish("action", n.Name, "the text agreed to "+a+" without saying so: set up", nil)
			}
		}
	}
	action, params = phoneAcceptedPlan(n, action, params, accepted) // a yes in the player's own words starts the outing they proposed
	// (2.2.41) asked to hang out / plan something, and they answered with a meet-up: it's a hangout plan
	if a := strings.ToLower(action); (a == "meetplayer" || a == "visitplayer" || a == "pickupplayer") && hangoutAskedByText(key) {
		if _, busy := activeHangoutOf(key); !busy && hangoutOK(n) {
			publish("action", n.Name, action+" -> PlanHangout (you asked to hang out)", nil)
			action = "PlanHangout"
		}
	}
	action, params = phoneOwnTripDropped(n, last, action, params) // the player said THEY are coming: no trip of theirs to the player
	if askDone && bringsThemOver(action) { // the yes to their request was dealt with already: not a second trip
		action = ""
	}
	if introduction.guests > 0 && text != "" && !strings.EqualFold(text, "NO REPLY") && !strings.EqualFold(text, "NO_REPLY") {
		text, action, params = routeSocialReply(currentWorld(), n, introduction, text, action, params)
		if action == "PlanHangout" && introduction.guests > 1 {
			params["_guest_count"] = fmt.Sprint(introduction.guests)
			params["_guest_request"] = introduction.detail
		}
	}
	// (2.0.16) sometimes a text gets no answer
	if t := strings.ToUpper(strings.Trim(text, " .!*()[]")); t == "NO REPLY" || t == "NO_REPLY" || t == "" {
		publish("phone", n.Name, n.Name+" left it there (no reply)", nil)
		return
	}
	// answering out loud instead of texting back (they're right there)
	if inPerson && regexp.MustCompile(`(?i)^\s*IN PERSON:`).MatchString(text) {
		say := strings.TrimSpace(regexp.MustCompile(`(?i)^\s*IN PERSON:\s*`).ReplaceAllString(text, ""))
		if say != "" {
			addHistory(n.ID, n.Name, say)
			addDialogue(n.ID, "player", say, "ai", false, "answered a text in person")
			publish("speech", n.Name+" → "+playerName(), say+" (answering your text out loud)", nil)
			sayTone(n.ID, n.Name, say, "", n)
		}
		if action != "" {
			if a := actionByName(action); a != nil {
				if params == nil {
					params = map[string]string{}
				}
				params["_said"], params["_told"] = say, last // (2.2.28) what quitting is checked against
				runAction(currentWorld(), n, action, params)
			}
		}
		return
	}
	time.Sleep(time.Duration(min(6000, 40*len(text))) * time.Millisecond) // typing
	actText := ""
	if action != "" {
		isPhone := false
		for _, a := range acts {
			isPhone = isPhone || strings.EqualFold(a.Name, action)
		}
		if a := actionByName(action); a != nil && here && !isPhone {
			ok := false
			for _, g := range gameActs {
				if g.Name == a.Name {
					ok = true
				}
			}
			if ok {
				if params == nil {
					params = map[string]string{}
				}
				params["_said"], params["_told"] = text, last // (2.2.28) what quitting is checked against
				runAction(currentWorld(), n, a.Name, params)  // a game action, done on the text's word
				actText = withActionDetails(a.Name, params)   // (2.0.64) with its details, in green under the text
			} else { // (2.1.56) not one they can do in person right now: as a phone action (it was dropped without a word)
				if params == nil {
					params = map[string]string{}
				}
				params["_reply"], params["_player"] = text, last
				actText = withActionDetails(runPhoneAction(n, action, params), params)
			}
		} else {
			if params == nil {
				params = map[string]string{}
			}
			params["_reply"], params["_player"] = text, last
			actText = withActionDetails(runPhoneAction(n, action, params), params)
		}
	}
	if actText == "" && (action == "" || strings.EqualFold(action, "MeetPlayer") || strings.EqualFold(action, "VisitPlayer")) {
		actText = retryHeldPlan(n, text, last) // (2.1.56) "k see you in 20": the held meet-up goes ahead
	}
	if text != "" {
		npcTexts(key, groundPhoneReply(text, observedTextPresence(currentWorld(), n)), actText, "reply")
	}
}

func runPhoneAction(n NPC, action string, params map[string]string) string {
	if visitAskHolds(n, action, params) { // they asked to come over, and the player hasn't said yes
		publish("action", n.Name, action+" held: they asked to come over and "+playerName()+" hasn't agreed", nil)
		return ""
	}
	// (2.1.56) already on their way to you: a meet-up "where you are" is the same trip
	if strings.EqualFold(action, "MeetPlayer") {
		if v := visitOf(n.Key); v != nil && v.Target == "player" && v.State != "arrived" && v.State != "failed" {
			publish("action", n.Name, "MeetPlayer: already on the way to "+playerName()+" (the visit carries on)", nil)
			return ""
		}
	}
	ok := false
	for _, a := range eligiblePhoneActionsIn(n, params["_group"] != "") {
		if strings.EqualFold(a.Name, action) {
			ok = true
		}
	}
	if !ok {
		publish("action", n.Name, "phone action "+action+" not allowed now", nil)
		return ""
	}
	// (1.27) the same action with the same details, right after the last one: once is enough
	if phoneActionDup(n.Key, action, params) {
		publish("action", n.Name, action+": already done a moment ago (duplicate skipped)", nil)
		return ""
	}
	// (1.27) coming over / meeting up waits until the when (and, for a meet, the where) is settled
	if why := missingPlanInfo(action, params); why != "" {
		publish("action", n.Name, action+" held: "+why, nil)
		if why == "no time agreed yet" { // (2.1.56) goes through when a later text settles the time
			holdPlan(n.Key, action, params)
		}
		return ""
	}
	// (2.1.56) a meet-up somewhere that doesn't exist: nobody could go there
	if strings.EqualFold(action, "MeetPlayer") {
		if pl, ok := realPlace(params["place"]); ok {
			params["place"] = pl.Name
		} else if _, ok := resolvePlace(params["place"], ""); !ok {
			publish("action", n.Name, "MeetPlayer held: \""+params["place"]+"\" isn't a place the game knows", nil)
			return ""
		}
	}
	// (2.0.6) the text/line itself was a "no" — don't let the plan go through anyway
	meetKinds := map[string]bool{"meetplayer": true, "visitplayer": true, "pickupplayer": true, "groupmeet": true}
	if meetKinds[strings.ToLower(action)] && soundsLikeDecline(params["_reply"]) {
		publish("action", n.Name, action+" skipped: "+n.Name+" turned it down (\""+truncate(params["_reply"], 80)+"\")", nil)
		return ""
	}
	// (2.0.44) "where should I meet you?" - "I'm at Joe's": that's a meet-up THERE, not them coming to where you
	// are. A VisitPlayer whose text names a place (after you asked where, or "I'm at / meet me at ...") becomes a
	// MeetPlayer at that place.
	if strings.EqualFold(action, "VisitPlayer") {
		if pl, ok := meetPlaceFromTexts(params["_player"], params["_reply"]); ok {
			publish("action", n.Name, "VisitPlayer -> MeetPlayer at "+pl+" (they named where to meet)", nil)
			docWrite("phone", n.Name+": named a place to meet ("+pl+"): MeetPlayer there instead of coming to you")
			action = "MeetPlayer"
			params["place"] = pl
		}
	}
	switch strings.ToLower(action) {
	case "groupmeet":
		return groupMeet(n, params)
	case "givedirections":
		return giveDirections(n, params)
	case "sharelocation": // (2.1.61)
		msg, err := startLivePin(n.Key)
		if err != nil {
			publish("action", n.Name, "ShareLocation: "+err.Error(), nil)
			return ""
		}
		noticeInfo("", n.Name, msg+".")
		// (2.1.92) the place under the text is where the pin is (it showed a place the AI made up)
		for k := range params {
			if !strings.HasPrefix(k, "_") {
				delete(params, k)
			}
		}
		pinMu.Lock()
		px, py := 0.0, 0.0
		if pinCur != nil && pinCur.Key == n.Key {
			px, py = pinCur.X, pinCur.Y
		}
		pinMu.Unlock()
		if w := placeShort(px, py); (px != 0 || py != 0) && w != "where they are" {
			return "Sent their location (" + w + ")"
		}
		return "Sent their location"
	}
	// (1.22) a later time (in the action, else in what was texted): it's planned for then, not done now
	if k := map[string]string{"meetplayer": "meet", "visitplayer": "visit", "pickupplayer": "ride"}[strings.ToLower(action)]; k != "" {
		if now, ok := gameNowT(); ok {
			when, later := parseWhen(params["time"], now)
			if !later && strings.TrimSpace(params["time"]) == "" {
				if when, later = parseWhen(params["_reply"], now); !later {
					when, later = parseWhen(params["_player"], now)
				}
			}
			if later {
				place := strings.TrimSpace(params["place"])
				if k == "meet" {
					if place == "" {
						place = "here"
					}
					if pl, ok := resolvePlace(place, ""); ok {
						place = pl.Name
					}
				}
				if m, err := planLater(n, k, place, strings.TrimSpace(params["destination"]), when); err == nil {
					phoneMu.Lock()
					m.Bring = strings.TrimSpace(params["bring"])
					savePhoneLocked()
					phoneMu.Unlock()
					return fmt.Sprintf("%s: %s", action, whenText(when))
				}
			}
		}
	}
	if _, on := activeHangoutOf(n.Key); on && hangoutNoMeet[action] {
		docWrite("action", n.Name+": "+action+" skipped: you're on a hangout with them (it already says where you meet)")
		return ""
	}
	switch strings.ToLower(action) {
	case "planhangout": // (2.2.41)
		return phonePlanHangout(n, params)
	case "createhangoutquest":
		p := latestPlan(n.Key)
		if p == nil {
			return ""
		}
		if hangoutSaysNo(params["_player"]) && !hangoutPreAgreed(n.Key) { // (2.2.42) they judged it a yes; only a no stops it
			params["_failed"] = playerName() + " hasn't agreed to it yet"
			return ""
		}
		go buildHangoutQuest(p.ID, true)
		return "Hangout: planning " + firstNonEmpty(p.Activity, "the outing")
	case "meetplayer":
		m, err := scheduleMeeting(n, params["place"])
		if err != nil {
			publish("action", n.Name, "MeetPlayer: "+err.Error(), nil)
			return ""
		}
		if b := strings.TrimSpace(params["bring"]); b != "" { // (2.0.68) a GroupMeet at a place: who they bring
			phoneMu.Lock()
			m.Bring = b
			savePhoneLocked()
			phoneMu.Unlock()
		}
		return "MeetPlayer: " + m.Place
	case "buckplayer":
		amt, _ := strconv.Atoi(strings.Trim(params["amount"], "$ "))
		if amt <= 0 || amt > 5000 {
			return ""
		}
		if _, why := npcBucksPlayer(n.Key, amt); why != "" {
			phoneActMu.Lock()
			delete(phoneActLast, actionSig(n.Key, action, params)) // it didn't happen: it may be tried again
			phoneActMu.Unlock()
			params["_failed"] = why
			return "BuckPlayer failed: " + why
		}
		return fmt.Sprintf("BuckPlayer: $%d", amt)
	case "pickupplayer":
		var dest *Place
		if d := strings.TrimSpace(params["destination"]); d != "" {
			if pl, ok := resolvePlace(d, n.ID); ok {
				dest = &pl
			}
		}
		msg, err := startRide(n, "player", dest, "texted: "+truncate(lastPlayerText(n.Key), 80), strings.TrimSpace(params["bring"]))
		if err != nil {
			publish("action", n.Name, "PickUpPlayer: "+err.Error(), nil)
			return ""
		}
		return "PickUpPlayer: " + msg
	case "visitplayer":
		by := strings.ToLower(strings.TrimSpace(params["by"]))
		var msg string
		var err error
		// (2.0.2) "intent": "hostile": coming over to hurt the player (only someone who really has it in for them)
		if strings.EqualFold(strings.TrimSpace(params["intent"]), "hostile") && hostileToPlayer(n) {
			msg, err = startHostileVisit(n, by, "texted")
		} else {
			msg, err = startVisitHow(n, "player", false, "texted", strings.TrimSpace(params["bring"]), by)
		}
		if err != nil {
			publish("action", n.Name, "VisitPlayer: "+err.Error(), nil)
			return ""
		}
		return "VisitPlayer: " + msg
	case "cancelmeeting":
		// (2.0.30) NPCs don't call plans off any more: they always show up
		if m := pendingMeeting(n.Key); m != nil && false {
			phoneMu.Lock()
			m.State = "cancelled"
			savePhoneLocked()
			phoneMu.Unlock()
			uiToast(n.Name + " called off your meeting.")
			phoneNote(n.Key, n.Name+" called off the plan.")
			return "CancelMeeting"
		}
	}
	return ""
}

// ---------------------------------------------------------------- meetings

func pendingMeeting(key string) *Meeting {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	for _, m := range phoneData.Meetings {
		if m.Key == key && (m.State == "pending" || m.State == "traveling" || m.State == "waiting" || m.State == "scheduled") {
			return m
		}
	}
	return nil
}

// nextMeeting: the soonest meeting still to happen (nil = none).
func nextMeeting() *Meeting {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	for _, m := range phoneData.Meetings {
		if m.State == "pending" || m.State == "traveling" || m.State == "waiting" {
			c := *m
			return &c
		}
	}
	return nil
}

func scheduleMeeting(n NPC, place string) (*Meeting, error) {
	if strings.TrimSpace(place) == "" {
		place = "here"
	}
	pl, ok := resolvePlace(place, "")
	if !ok {
		pl, ok = resolvePlace("here", "")
		if !ok {
			return nil, errors.New("no place called " + place)
		}
	}
	// (1.15) meeting where the player is: no waypoint (they're there); already together: no meeting at all
	atPlayer := false
	if s := currentWorld(); s != nil && math.Hypot(pl.X-s.Player.X, pl.Y-s.Player.Y) < 60 {
		atPlayer = true
		if p, d, ok := nearPlayer(n); ok && (d < 30 || p.Inpv || p.Follower) {
			return nil, errors.New(n.Name + " is already with " + playerName())
		}
	}
	if old := pendingMeeting(n.Key); old != nil {
		phoneMu.Lock()
		old.State = "cancelled"
		phoneMu.Unlock()
	}
	phoneMu.Lock()
	m := &Meeting{ID: phoneData.NextID, Key: n.Key, VNID: n.VNID, Name: n.Name, Place: pl.Name, X: pl.X, Y: pl.Y, Z: pl.Z, Created: time.Now(), State: "pending"}
	phoneData.NextID++
	go expectationFromCommitment(m.Key, "player", fmt.Sprintf("meeting:%d", m.ID), "meeting up at "+m.Place, true) // (2.5.5)
	phoneData.Meetings = append(phoneData.Meetings, m)
	if len(phoneData.Meetings) > 50 {
		phoneData.Meetings = phoneData.Meetings[len(phoneData.Meetings)-50:]
	}
	savePhoneLocked()
	phoneMu.Unlock()
	encounterHow(n.Key, "meeting")
	if atPlayer {
		uiCard(n.Key, n.Name, "On the way to meet you here.")
		// (1.16.2) the visit sequence: who plays them, a text, drive or walk up, call out
		go func() {
			if _, err := startVisit(n, "player", false, "meeting here"); err != nil {
				phoneMu.Lock()
				m.Note = err.Error()
				phoneMu.Unlock()
				publish("system", n.Name, "Visit: "+err.Error(), nil)
			}
		}()
	} else {
		if meetBlipsOn() {
			uiCard(n.Key, n.Name, "Meeting you at "+pl.Name+". It's on your map.") // (2.0.86) a blip, not your waypoint
		} else {
			uiCard(n.Key, n.Name, "Meeting you at "+pl.Name+". Waypoint set.")
		}
	}
	// 1.14: a map waypoint straight there
	go func(x, y, z float64) {
		if C().MeetingWaypoint && !atPlayer && !meetBlipsOn() { // (2.0.86) with blips: the blip, not the waypoint
			if err := autoWaypoint(x, y, z); err != nil {
				logf("meeting waypoint: %v", err)
			}
		}
	}(pl.X, pl.Y, pl.Z)
	emitEvent("meeting_planned", map[string]any{"vn_id": n.VNID, "place": pl.Name}, n.Key, "player", EmitOpts{Text: n.Name + " agreed to meet " + playerName() + " at " + pl.Name, Importance: 3})
	addMemory(n.Key, fmt.Sprintf("You agreed to meet %s at %s", playerName(), pl.Name))
	return m, nil
}

// runMeetings moves NPCs to their meetings: a ped that's around walks or drives there; one the game has
// despawned is respawned at the meeting point (same model, same ViceNet ID) when you get close to it.
func runMeetings() {
	for {
		time.Sleep(2 * time.Second)
		if !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		phoneMu.Lock()
		var live []*Meeting
		for _, m := range phoneData.Meetings {
			if m.State == "pending" || m.State == "traveling" || m.State == "waiting" || m.State == "scheduled" {
				live = append(live, m)
			}
		}
		phoneMu.Unlock()
		for _, m := range live {
			if m.State == "scheduled" {
				stepPlanned(m) // 1.22: a plan for later
				continue
			}
			stepMeeting(s, m)
		}
	}
}

func setMeeting(m *Meeting, state, note string) {
	phoneMu.Lock()
	prev := m.State
	m.State = state
	// (2.5.5) the meeting is a commitment between them: kept when they met; broken only when it's known who didn't
	// come (they were there waiting); anything else (called off, nobody knows) is no experience either way
	id := fmt.Sprintf("meeting:%d", m.ID)
	switch {
	case state == "met":
		go resolveCommitmentExperience(m.Key, id, "kept")
	case state == "expired" && prev == "waiting":
		go resolveCommitmentExperience(m.Key, id, "broken")
	case state == "expired" || state == "cancelled":
		go resolveCommitmentExperience(m.Key, id, "cancelled")
	case prev == "" || prev == "scheduled" || prev == "pending":
		go expectationFromCommitment(m.Key, "player", id, "meeting up at "+m.Place, true)
	}
	if note != "" {
		m.Note = note
	}
	savePhoneLocked()
	phoneMu.Unlock()
	uiDirty()
}

func stepMeeting(s *Snapshot, m *Meeting) {
	n, ok := personaByKey(m.Key)
	if !ok {
		setMeeting(m, "cancelled", "no such NPC")
		return
	}
	if time.Since(m.Created) > 40*time.Minute {
		setMeeting(m, "expired", "nobody showed up")
		phoneNote(m.Key, "The meeting at "+m.Place+" didn't happen: "+playerName()+" and "+m.Name+" never met up there.")
		return
	}
	z := m.Z
	if z == 0 {
		z = s.Player.Z
	}
	playerToMeet := math.Hypot(s.Player.X-m.X, s.Player.Y-m.Y)
	p, here := s.ped(n.ID)
	// (1.30) late: the player has been at the meeting point for a while and they're not there. They show up by
	// car (out of sight, park, walk up) and stay with the player (following) after that; nobody is placed or
	// spawned at the meeting point in front of the player any more.
	if playerToMeet < 45 {
		if m.playerAt.IsZero() {
			m.playerAt = time.Now()
		}
	} else {
		m.playerAt = time.Time{}
	}
	if !m.playerAt.IsZero() && time.Since(m.playerAt) >= visitArrivalLimit && !observedTextPresence(s, n).near {
		if v := visitOf(n.Key); m.lateCar && v != nil && v.State != "arrived" && v.State != "failed" {
			visitMu.Lock()
			v.cancel = true
			visitMu.Unlock()
		}
		setMeeting(m, "expired", "no arrival confirmed within three minutes")
		phoneNote(m.Key, n.Name+" couldn't reach the meeting at "+m.Place+" in time.")
		return
	}
	if m.lateCar {
		if v := visitOf(n.Key); v == nil || v.State == "arrived" || v.State == "failed" {
			if v != nil && v.State == "arrived" {
				setMeeting(m, "met", "late, came by car")
				addMemory(n.Key, "You were late to meet "+playerName()+" at "+m.Place+" and drove over.")
			} else if v != nil {
				setMeeting(m, "expired", "couldn't make it")
			}
		}
		return
	}
	notThere := !here || math.Hypot(p.X-m.X, p.Y-m.Y) > 40
	if !m.playerAt.IsZero() && time.Since(m.playerAt) > 35*time.Second && (notThere || !observedTextPresence(s, n).near) {
		if _, err := startVisitHow(n, "player", false, "late for the meeting at "+m.Place, m.Bring, "car"); err == nil {
			m.lateCar = true
			setMeeting(m, "traveling", "late: coming by car")
			phoneNote(m.Key, n.Name+" is running late and driving over.")
			return
		}
	}
	// (1.15) already together (with the player, in their car, following them): the meeting is moot
	if observedTextPresence(s, n).near && time.Since(m.Created) > 20*time.Second {
		setMeeting(m, "met", "together already")
		return
	}
	if here && m.Bring != "" && !m.Brought { // (2.0.68) the friend they're bringing comes with them
		phoneMu.Lock()
		m.Brought = true
		savePhoneLocked()
		phoneMu.Unlock()
		go func(n NPC, ent, ask string) {
			if _, err := bringAlong(n, ent, ask, ""); err != nil {
				publish("action", n.Name, "bring a friend: "+err.Error(), nil)
			}
		}(n, p.ID, m.Bring)
	}
	if here {
		d := math.Hypot(p.X-m.X, p.Y-m.Y)
		// (2.0.32) you're within 100 m of them and they're at the meeting place (or waiting there): they, and
		// everyone else of the same meet-up, become your companions and stick with you
		if (m.State == "waiting" || d < 60) && observedTextPresence(s, n).near {
			emitEvent("meeting_started", map[string]any{"vn_id": n.VNID, "place": m.Place}, n.Key, "player", EmitOpts{Text: n.Name + " met " + playerName() + " at " + m.Place, Importance: 3})
			addMemory(n.Key, "You met "+playerName()+" at "+m.Place+" as agreed")
			setMeeting(m, "met", "")
			makeCompanion(n.ID, "met up")
			go companionMeetGroup(n.Key, m.Place)
			return
		}
		if m.State == "waiting" || d < 10 {
			if m.State != "waiting" {
				setMeeting(m, "waiting", "")
				act("stand", n, "", "")
			}
			if observedTextPresence(s, n).near {
				setMeeting(m, "met", "")
				act("approach", n, "", "")
				emitEvent("meeting_started", map[string]any{"vn_id": n.VNID, "place": m.Place}, n.Key, "player", EmitOpts{Text: n.Name + " met " + playerName() + " at " + m.Place, Importance: 3})
				addMemory(n.Key, "You met "+playerName()+" at "+m.Place+" as agreed")
			}
			return
		}
		if time.Since(m.lastCmd) > 30*time.Second {
			m.lastCmd = time.Now()
			travel(n, m.X, m.Y, z, false) // (1.20) walks, or their own car when it's far
			if m.State != "traveling" {
				setMeeting(m, "traveling", "")
			}
		}
		return
	}
	// Not in the snapshot: when you get close to the meeting point, bring them there.
	if playerToMeet > 130 || playerToMeet < 50 || time.Since(m.lastCmd) < 10*time.Second { // (1.30) never in view: late ones come by car
		return
	}
	m.lastCmd = time.Now()
	// Still in the game somewhere (far away)? Then move them there; else respawn them there. (2.3.1) Through their
	// one lifecycle: their own body if the game still has it, a spawn only when it's confirmed gone.
	if n.ModelKey == "" || strings.Trim(n.ModelKey, "0") == "" {
		setMeeting(m, "expired", "can't respawn: model not recorded")
		return
	}
	prevID := n.ID
	id, err := spawnPersonAt(n, m.X, m.Y, z, 0)
	if err != nil {
		phoneMu.Lock()
		m.Note = "spawn failed: " + err.Error()
		phoneMu.Unlock()
		return
	}
	keepAlive(id)
	if id == prevID {
		setMeeting(m, "waiting", "moved to the meeting point")
		return
	}
	var sp struct{ ID string }
	sp.ID = id
	withNPC(n.Key, func(x *NPC) { x.Respawns++; x.Despawned = false })
	phoneMu.Lock()
	m.Entity = sp.ID
	phoneMu.Unlock()
	setMeeting(m, "waiting", "respawned at the meeting point")
	emitEvent("npc_respawned", map[string]any{"vn_id": n.VNID, "at": m.Place}, sp.ID, "player", EmitOpts{Text: n.Name + " is at " + m.Place})
}

func meetings() []Meeting {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	out := make([]Meeting, 0, len(phoneData.Meetings))
	for i := len(phoneData.Meetings) - 1; i >= 0; i-- {
		out = append(out, *phoneData.Meetings[i])
	}
	return out
}

// ---------------------------------------------------------------- the Game Master's texts

// gmText: the Game Master picks a contact who would plausibly text the player now, and what they say.
// force skips the "is it time" checks (API / dashboard).
func gmText(force bool) (string, error) {
	cs := contacts()
	if len(cs) == 0 {
		return "", errors.New("no contacts yet: ask an NPC for their number")
	}
	var lines []string
	for _, c := range cs {
		n, _ := personaByKey(c.Key)
		if p, d, ok := nearPlayer(n); ok && (d < 30 || p.Inpv || p.Follower) {
			continue // (1.15) with the player right now: nobody texts someone standing next to them
		}
		if injuredNow(n) {
			continue // (2.0.81) hurt: not on their phone
		}
		l := fmt.Sprintf("- %s (%s): %s, %s; %s", c.VNID, c.Name, c.Label, c.Level, describePersona(n))
		if c.Last != "" {
			l += fmt.Sprintf("; last text %s: %q", humanAgo(c.LastTime), truncate(c.Last, 80))
		} else {
			l += "; you have never texted"
		}
		var mems []string
		for _, m := range recallMemories(c.Key, playerName(), 2) {
			mems = append(mems, m.Content)
		}
		if len(mems) > 0 {
			l += "; remembers: " + truncate(strings.Join(mems, " / "), 200)
		}
		// (1.27) what they'd text about: their day, plans, what they know about the player, and a topic picked for
		// variety (it's rarely the news)
		l += "; right now they're " + npcWhereabouts(n)
		if n.Following || n.Guard { // (2.0.63) a companion texts as one
			l += "; they're " + playerName() + "'s companion right now"
			if w := currentWorld(); w != nil {
				if e, ok := entityInfo(n.ID); ok && e.Exists {
					l += fmt.Sprintf(" (%.0f m from them)", math.Hypot(e.X-w.Player.X, e.Y-w.Player.Y))
				}
			}
			l += ": a text from them fits that (what they're doing together, what just happened)"
		}
		if m := pendingMeeting(c.Key); m != nil {
			l += "; plan with " + playerName() + ": " + firstNonEmpty(m.Kind, "meet") + " " + m.Place
			if !m.At.IsZero() {
				l += " " + whenText(m.At)
			}
		}
		if r := getRelation(c.Key, "player"); len(r.Notes) > 0 {
			l += "; knows about " + playerName() + ": " + truncate(strings.Join(r.Notes[max(0, len(r.Notes)-3):], " / "), 160)
		}
		if ops := openersOf(c.Key, 8); len(ops) > 0 {
			// (2.0.14) what they already opened with: never again
			var q []string
			for _, o := range ops {
				q = append(q, fmt.Sprintf("%q", truncate(o, 90)))
			}
			l += "; conversations they ALREADY started before (don't bring any of these subjects up again, don't open the same way): " + strings.Join(q, " / ")
		}
		l += "; if they text, it would be about: " + pickTextTopic(n, "dm")
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return "", errors.New("everyone who could text you is with you right now")
	}
	s := currentWorld()
	world := ""
	if s != nil {
		world = worldContext(s)
	}
	prompt := renderPrompt("gamemaster_text", map[string]any{"setting": renderPrompt("setting", nil), "player": playerName(), "world": world,
		"contacts": strings.Join(lines, "\n"), "events": eventLines(recentEvents("", 6)), "force": force})
	if ms := meetSpotsText(); ms != "" { // (2.1.56) a meet-up only at a real place
		prompt += "\n\n" + ms + " An invite names one of these in the message and in \"meet\"."
	}
	// (2.2.11) no made-up incidents: Brandi texted she'd "just had to bail Kavya out of a crazy situation at Rico's",
	// with Kavya at your side as your companion for days
	var withYou []string
	for _, x := range allNPCs() {
		if (x.Following || x.Guard) && !x.Deceased {
			withYou = append(withYou, x.Name)
		}
	}
	prompt += "\n\nFACTS ONLY: a text about something that happened (to them, to someone else, at a place) must be one of the events or memories listed above. Never invent an incident, a rescue, a fight, a favour or news about another person."
	if len(withYou) > 0 {
		prompt += " " + strings.Join(withYou, ", ") + " " + map[bool]string{true: "is", false: "are"}[len(withYou) == 1] + " with " + playerName() + " right now as his companion(s): nothing happened to them anywhere else, and nobody saw them somewhere without him."
	}
	role := "gamemaster_evaluation"
	if !roleUsable(role) {
		role = "default"
	}
	var pick struct {
		Contact string `json:"contact"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
		Meet    string `json:"meet"`
	}
	// (2.0.14) a text that repeats something they already opened with is thrown out and asked for again (once)
	for try := 0; try < 2; try++ {
		out, err := chat(role, withLang([]Msg{{Role: "user", Content: prompt}}), "Game Master (texts)")
		if err != nil {
			return "", err
		}
		pick.Contact, pick.Message, pick.Reason, pick.Meet = "", "", "", ""
		raw := stripThinking(out)
		if i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}"); i >= 0 && j > i {
			raw = raw[i : j+1]
		}
		if err := json.Unmarshal([]byte(raw), &pick); err != nil {
			return "", fmt.Errorf("Game Master answer wasn't JSON: %s", truncate(out, 120))
		}
		if pick.Contact == "" || strings.EqualFold(pick.Contact, "none") || strings.TrimSpace(pick.Message) == "" {
			break
		}
		nn, err := contactKey(pick.Contact)
		if err != nil {
			break
		}
		// (2.2.11) a text about something that happened to one of your companions elsewhere can't be true
		if cn := companionNamedIn(pick.Message, nn.Key); cn != "" {
			docWrite("phone", fmt.Sprintf("%s's text named %s, who's been with you as a companion: thrown out (%s)", nn.Name, cn, truncate(pick.Message, 80)))
			if try == 1 {
				pick.Contact = ""
				pick.Reason = "only had a story about someone who's with you"
				break
			}
			prompt += "\n\n" + cn + " has been with " + playerName() + " the whole time: don't text about them. Pick something else."
			continue
		}
		if m := strings.TrimSpace(pick.Meet); m != "" {
			if pl, ok := realPlace(m); ok {
				pick.Meet = pl.Name
			} else { // (2.1.56) a made-up place: nobody could go there
				docWrite("phone", fmt.Sprintf("%s's invite to %q: not a real place", nn.Name, m))
				if try == 1 {
					pick.Contact = ""
					pick.Reason = "only had a made-up place to meet"
					break
				}
				prompt += fmt.Sprintf("\n\nNOT this: %q isn't a real place in Vice City. A meet-up is at one of the real places listed, by its exact name, or it's a text without a meet-up.", m)
				continue
			}
		}
		if old := repeatsOpener(nn.Key, pick.Message); old != "" {
			docWrite("phone", fmt.Sprintf("%s's text %q repeats an earlier opener %q: asked again", nn.Name, truncate(pick.Message, 80), truncate(old, 80)))
			if try == 1 {
				pick.Contact = "" // still repeating: no text this time
				pick.Reason = "only had old news"
				break
			}
			prompt += fmt.Sprintf("\n\nNOT this: %s already texted something like %q before. Pick a NEW subject from their life (or another contact, or none).", nn.Name, truncate(old, 120))
			continue
		}
		break
	}
	phoneMu.Lock()
	phoneData.LastGM = time.Now()
	savePhoneLocked()
	phoneMu.Unlock()
	if pick.Contact == "" || strings.EqualFold(pick.Contact, "none") || strings.TrimSpace(pick.Message) == "" {
		publish("gm", "Game Master", "No text right now"+map[bool]string{true: ": " + pick.Reason, false: ""}[pick.Reason != ""], nil)
		return "", nil
	}
	n, err := contactKey(pick.Contact)
	if err != nil {
		return "", err
	}
	publish("gm", "Game Master", fmt.Sprintf("%s texts %s (%s)", n.Name, playerName(), pick.Reason), nil)
	actText := ""
	if strings.TrimSpace(pick.Meet) != "" {
		actText = runPhoneAction(n, "MeetPlayer", map[string]string{"place": pick.Meet, "_reply": pick.Message})
	}
	npcTexts(n.Key, activeGuestSpeech(n, groundPhoneReply(pick.Message, observedTextPresence(currentWorld(), n))), actText, "gamemaster")
	return n.VNID, nil
}

// runGMTexts: now and then (Settings: every N minutes at most), while you're playing and not busy.
func runGMTexts() {
	for {
		time.Sleep(time.Minute)
		c := C()
		if !c.GMTexts || !gameActive() {
			continue
		}
		phoneMu.Lock()
		last := phoneData.LastGM
		phoneMu.Unlock()
		every := time.Duration(max(3, c.GMTextMinutes)) * time.Minute
		if time.Since(last) < every || rand.Intn(3) != 0 {
			continue
		}
		if s := currentWorld(); s == nil || s.Player.Combat || s.Player.Wanted > 0 || len(contacts()) == 0 {
			continue
		}
		if waitingOnPlayer(3 * time.Hour) { // (2.0.62) someone's text is still unanswered: nobody piles on
			continue
		}
		if _, err := gmText(false); err != nil {
			logf("Game Master text: %v", err)
		}
	}
}

// ---------------------------------------------------------------- ViceNet API: /api/v1/phone/...

func phoneAPI(mux *http.ServeMux) {
	h := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if m := r.Header.Get("X-ViceNet-Mod"); m != "" {
				touchMod(m)
			}
			f(w, r)
		})
	}
	// contacts, with unread counts and the last message
	h("GET /api/v1/phone/contacts", func(w http.ResponseWriter, r *http.Request) { ok(w, contacts()) })
	// (1.31) remove a contact; group chats: list and delete
	h("DELETE /api/v1/phone/contacts/{id}", func(w http.ResponseWriter, r *http.Request) {
		n, err := contactKey(r.PathValue("id"))
		if err == nil {
			err = removeContact(n.Key)
		}
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/phone/archived", func(w http.ResponseWriter, r *http.Request) { ok(w, orEmpty(archivedContacts())) })
	h("GET /api/v1/phone/groups", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]any{}
		for _, g := range groupList() {
			out = append(out, map[string]any{"id": g.ID, "name": g.Name, "members": memberNames(g.Members), "messages": len(thread(groupPrefix + g.ID))})
		}
		ok(w, out)
	})
	h("DELETE /api/v1/phone/groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := deleteGroup(r.PathValue("id")); err != nil {
			fail(w, 404, err.Error())
			return
		}
		ok(w, nil)
	})
	// one conversation
	h("GET /api/v1/phone/threads/{id}", func(w http.ResponseWriter, r *http.Request) {
		n, err := contactKey(r.PathValue("id"))
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		msgs := stamped(forPlayer(thread(n.Key))) // (2.2.23) in-person notes: the newest, short
		qs := map[string]any{}                    // (2.2.5) each attached quest as the quest manager has it, with the choices left
		for _, m := range msgs {
			if m.Quest != "" {
				if q, found := questCopy(m.Quest); found {
					qs[m.Quest] = questPublic(q)
				}
			}
		}
		ok(w, map[string]any{"contact": n.VNID, "name": n.Name, "messages": msgs, "quests": qs, "last_in_person": lastSawPlayer(n), "last_text": lastTextTime(n.Key)})
	})
	// a text from the NPC to the player ({"contact": "vn-0001", "text": "...", "meet": "optional place"})
	h("POST /api/v1/phone/npc-text", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Contact, Text, Meet, Mod string
			QuestID                  string `json:"questId"`
		}
		if readJSON(r, &in) != nil || in.Text == "" {
			fail(w, 400, "contact and text are needed")
			return
		}
		n, err := contactKey(in.Contact)
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		if in.QuestID != "" { // (2.2.5) the text offers a quest (a draft of theirs): the same as POST /quests/{id}/offer
			q, found := questCopy(in.QuestID)
			if !found || q.GiverKey != n.Key {
				fail(w, 400, "questId: no draft quest of "+n.Name+"'s with that id")
				return
			}
			c, err := offerQuest(in.QuestID, in.Text)
			if err != nil {
				fail(w, 409, err.Error())
				return
			}
			ok(w, map[string]any{"quest": questPublic(c)})
			return
		}
		act := ""
		if in.Meet != "" {
			act = runPhoneAction(n, "MeetPlayer", map[string]string{"place": in.Meet})
		}
		npcTexts(n.Key, in.Text, act, "mod:"+modName(r, in.Mod))
		ok(w, nil)
	})
	// a text from the player ({"contact", "text", "no_reply": false}): the NPC answers like in game
	h("POST /api/v1/phone/player-text", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Contact, Text string
			NoReply       bool `json:"no_reply"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		if err := playerTexts(in.Contact, in.Text, "api", in.NoReply); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	// the Game Master picks a contact to text the player now (returns who, or "" when nobody would)
	h("POST /api/v1/phone/gamemaster", func(w http.ResponseWriter, r *http.Request) {
		var vn string
		err := manually(func() error { var e error; vn, e = gmText(true); return e })
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"contact": vn})
	})
	// meetings planned over the phone
	h("GET /api/v1/phone/meetings", func(w http.ResponseWriter, r *http.Request) { ok(w, meetings()) })
	h("POST /api/v1/phone/meetings", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Contact, Place string }
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		n, err := contactKey(in.Contact)
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		m, err := scheduleMeeting(n, in.Place)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, m)
	})
	h("POST /api/v1/phone/read/{id}", func(w http.ResponseWriter, r *http.Request) {
		n, err := contactKey(r.PathValue("id"))
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		markRead(n.Key)
		ok(w, nil)
	})
}

func orEmpty(c []Contact) []Contact {
	if c == nil {
		return []Contact{}
	}
	return c
}

// msgStamp (2.0.10): when a text was sent, in game time: "just now", "12 min ago", "3 hours ago" (within 12
// hours), "Today, 9:41 AM", then the weekday and time up to a week back ("Saturday, 9:41 PM"), the full date
// before that ("Dec 2, 2026, 9:41 PM"). Texts from before this version (no game time) use the real clock.
func msgStamp(m PhoneMsg, gameNow time.Time) string {
	at, now := m.GameAt, gameNow
	if at.IsZero() || now.IsZero() {
		at, now = m.Time, time.Now()
	}
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	if d < 0 {
		d = 0
	}
	clock := at.Format("3:04 PM")
	sameDay := at.Year() == now.Year() && at.YearDay() == now.YearDay()
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 12*time.Hour:
		h := int(d.Hours())
		return fmt.Sprintf("%d hour%s ago", h, plural(h))
	case sameDay:
		return "Today, " + clock
	case d < 7*24*time.Hour:
		return at.Weekday().String() + ", " + clock
	}
	return at.Format("Jan 2, 2006") + ", " + clock
}

// stamped: a copy of the messages with their stamps filled in.
func stamped(l []PhoneMsg) []PhoneMsg {
	now, _ := gameNowT()
	out := make([]PhoneMsg, len(l))
	for i, m := range l {
		m.Stamp = msgStamp(m, now)
		out[i] = m
	}
	return out
}

// openersOf (2.0.14): the texts this contact started conversations with (newest first): an NPC text that wasn't a
// reply (the Game Master's, or one after more than 2 hours of quiet).
func openersOf(key string, max int) []string {
	th := thread(key)
	var out []string
	for i := len(th) - 1; i >= 0 && len(out) < max; i-- {
		m := th[i]
		if m.From != "npc" || m.Who != "" {
			continue
		}
		opener := m.Source == "gamemaster" || strings.HasPrefix(m.Source, "mod:")
		if !opener && m.Source != "reply" && m.Source != "visit" && m.Source != "errand" {
			opener = i == 0 || m.Time.Sub(th[i-1].Time) > 2*time.Hour
		}
		if opener {
			out = append(out, m.Text)
		}
	}
	return out
}

// repeatsOpener: the earlier opener this text is too close to ("" = it's new).
func repeatsOpener(key, text string) string {
	a := topicWords(text)
	if len(a) == 0 {
		return ""
	}
	for _, o := range openersOf(key, 12) {
		b := topicWords(o)
		if len(b) == 0 {
			continue
		}
		shared := 0
		for w := range a {
			if b[w] {
				shared++
			}
		}
		small := len(a)
		if len(b) < small {
			small = len(b)
		}
		union := len(a) + len(b) - shared
		if float64(shared)/float64(union) >= 0.4 || (small >= 3 && float64(shared)/float64(small) >= 0.6) {
			return o
		}
	}
	return ""
}

// topicWords: the content words of a text (no filler, no short words).
func topicWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r == '\'') }) {
		w = strings.Trim(w, "'")
		if len(w) < 4 || stopWords[w] || textFiller[w] {
			continue
		}
		out[strings.TrimSuffix(w, "s")] = true
	}
	return out
}

var textFiller = map[string]bool{"just": true, "what": true, "your": true, "you're": true, "yeah": true, "hey": true, "lol": true, "haha": true,
	"really": true, "about": true, "have": true, "been": true, "with": true, "this": true, "that": true, "what's": true, "it's": true, "i'm": true,
	"gonna": true, "wanna": true, "know": true, "like": true, "today": true, "tonight": true, "there": true, "some": true, "when": true,
	"from": true, "them": true, "they": true, "were": true, "would": true, "could": true, "still": true, "doing": true, "up": true}

// withActionDetails (2.0.32): the action line under a text shows what was set (time, place, by car...), not
// just its name: "VisitPlayer: ... (time: 9 PM, by: car)".
func withActionDetails(res string, params map[string]string) string {
	if res == "" {
		return ""
	}
	var keys []string
	for k, v := range params {
		if !strings.HasPrefix(k, "_") && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var d []string
	for _, k := range keys {
		if v := strings.TrimSpace(params[k]); !strings.Contains(strings.ToLower(res), strings.ToLower(v)) {
			d = append(d, k+": "+v)
		}
	}
	if len(d) == 0 {
		return res
	}
	return res + " (" + strings.Join(d, ", ") + ")"
}

var (
	whereAskRe  = regexp.MustCompile(`(?i)\bwhere\b|\bwhat (place|spot|bar|club)\b`)
	atPlaceRe   = regexp.MustCompile(`(?i)\b(i'?m at|im at|i am at|i'?m over at|meet (me|us) at|come (to|by)|swing by|we'?re at|at the)\b`)
	placeWordRe = regexp.MustCompile(`[a-z0-9']+`)
)

// meetPlaceFromTexts (2.0.44): the place named in their reply when it's an answer to "where" (or says "I'm at /
// meet me at ..."): a known place's name (the longest one found), else "".
func meetPlaceFromTexts(player, reply string) (string, bool) {
	if !whereAskRe.MatchString(player) && !atPlaceRe.MatchString(reply) {
		return "", false
	}
	low := " " + strings.Join(placeWordRe.FindAllString(strings.ToLower(reply), -1), " ") + " "
	best := ""
	for _, p := range places {
		nm := strings.Join(placeWordRe.FindAllString(strings.ToLower(p.Name), -1), " ")
		if len(nm) < 5 || len(nm) <= len(best) {
			continue
		}
		if strings.Contains(low, " "+nm+" ") {
			best = p.Name
		}
	}
	if best == "" {
		return "", false
	}
	return best, true
}

// waitingOnPlayer (2.0.62): a one-on-one thread whose last message is an unanswered text to the player from the
// last `within` (an unprompted text then waits until the player has answered or it's old).
func waitingOnPlayer(within time.Duration) bool {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	for k, th := range phoneData.Threads {
		if strings.HasPrefix(k, groupPrefix) || len(th) == 0 {
			continue
		}
		last := th[len(th)-1]
		if last.From == "npc" && time.Since(last.Time) < within && (last.Source == "gamemaster" || !last.Read) {
			return true
		}
	}
	return false
}

// playerQuietInGroup (2.0.62): the player hasn't written in this group for a while (or among the last 6 messages).
func playerQuietInGroup(gk string) bool {
	th := thread(gk)
	for i := len(th) - 1; i >= 0 && i >= len(th)-6; i-- {
		if th[i].From == "player" {
			return time.Since(th[i].Time) > 20*time.Minute
		}
	}
	return true
}

// companionAway (2.0.95): a companion of yours who isn't near you right now (not in the world, or over 150 m off).
func companionAway(n NPC) bool {
	p, d, ok := nearPlayer(n)
	_ = p
	return !ok || d > 150
}

// companionNamedIn (2.2.11): the first name of one of the player's companions (not the sender) in a text.
func companionNamedIn(msg, senderKey string) string {
	for _, x := range allNPCs() {
		if !(x.Following || x.Guard) || x.Deceased || x.Key == senderKey {
			continue
		}
		f := strings.Fields(x.Name)
		if len(f) > 0 && len(f[0]) >= 3 && nameIn(msg, f[0]) {
			return f[0]
		}
	}
	return ""
}
