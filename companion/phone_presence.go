package main

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

type textPresence struct {
	near, inPlayerVehicle bool
}

func observedTextPresence(s *Snapshot, n NPC) textPresence {
	if s == nil || n.ID == "" || n.Despawned {
		return textPresence{}
	}
	p, ok := s.ped(n.ID)
	if !ok || p.Dead {
		return textPresence{}
	}
	if p.Inpv && s.Player.Veh {
		return textPresence{near: true, inPlayerVehicle: true}
	}
	if math.Abs(p.Z-s.Player.Z) > 2.5 || (p.Int != nil && *p.Int >= 0 && *p.Int != s.Player.Interior) {
		return textPresence{}
	}
	return textPresence{near: s.distToPlayer(p) <= 15 && p.Los != nil && *p.Los}
}

func (p textPresence) note() string {
	switch {
	case p.inPlayerVehicle:
		return "Live fact: you are in the player's vehicle right now. The snapshot does not tell you which seat."
	case p.near:
		return "Live fact: you are physically nearby, outside the player's vehicle."
	default:
		return "Live fact: you are physically apart from the player. You cannot see or hear them or touch their vehicle. An invitation, a game action in this reply, or old messages describing an encounter do not change that."
	}
}

var (
	textStageDirections = regexp.MustCompile("(?s)\\*{1,2}[^*\\n]+\\*{1,2}|\\[[^\\]\\n]+\\]|\\((?i:gets?|walks?|looks?|sits?|climbs?|knocks?|opens?|hops?|slides?)[^()\\n]*\\)")
	remoteTextStage     = regexp.MustCompile(`(?i)^(?:here(?: now)?|right (?:here|there)|made it|(?:gets?|walks?|sits?|climbs?|hops?|knocks?|opens?|slides?) (?:in|out|round|over|up|on|the)\b.*)$`)
	physicalTextSplit   = regexp.MustCompile("[.!?;\\n]+")
	vehicleTextClaim    = regexp.MustCompile("(?i)\\b(?:(?:i(?:'m| am)|im|i(?:'ve| have) been|sitting|sat|standing|literally|already|still|got|hopped|climbed|slid)\\b[^.!?;]{0,38}\\b(?:passenger seat|(?:in|inside) your (?:car|truck|ride|vehicle)|in the (?:front|back) seat)|(?:knock(?:s|ed|ing)?|tap(?:s|ped|ping)?)\\b[^.!?;]{0,28}\\byour (?:window|door)|(?:roll|open) (?:it|your (?:door|window)) (?:up|down))\\b")
	nearTextClaim       = regexp.MustCompile("(?i)\\b(?:(?:i(?:'m| am)|im|i(?:'ve| have)|we(?:'re| are))\\s+(?:(?:literally|already|still|right|actually|standing|sitting|sat|stood|stuck)\\s+)*(?:here|there|next to you|beside you|behind you|in front of you|with you|outside your (?:door|car|window)|arrived|just (?:arrived|got (?:here|there))|at your (?:door|window))\\b|i (?:can see|can hear|see|hear|just saw) you\\b|(?:look|turn) (?:at me|around|behind you|to (?:your|the) (?:left|right))\\b|i (?:just )?(?:got|pulled|showed) (?:here|there|up)\\b)")
)

// "I'm here till 2", "I'm here at Podium", "standing here with the earrings": "here"/"there" followed
// by a place of their own, a closing time or something they have with them says where THEY are, not that they are
// with the player. Those sentences were cut as presence claims, and a reply made only of one became "I'm not with
// you yet." in the middle of an ordinary chat.
var (
	hereAtPlace  = regexp.MustCompile(`(?i)^\s*,?\s*(?:(?:over|down|up|back|out)\s+)?(?:at|in|on|by|near|inside)\s+(?:(the|my|our|this|that|a|an|your|ur)\s+)?([\w'&-]+)`)
	hereWith     = regexp.MustCompile(`(?i)^\s*with\s+([\w'$-]+)`)
	hereUntil    = regexp.MustCompile(`(?i)^\s*(?:(?:'?til+|until)\b|all\s+(?:day|night|morning|afternoon|evening|week|weekend)\b|for\s+(?:another\b|the\s+(?:night|day|rest)\b|(?:like\s+|about\s+|at\s+least\s+)?(?:\d+|a\s+few|a\s+couple(?:\s+of)?|an?)\s+(?:more\s+)?(?:hours?|hrs?|days?|weeks?)\b))`)
	hereToPlayer = map[string]bool{"you": true, "u": true, "ya": true, "your": true, "ur": true, "yours": true, "yall": true, "y'all": true}
	hereArrival  = map[string]bool{"door": true, "front": true, "gate": true, "lobby": true, "entrance": true, "driveway": true, "curb": true, "window": true,
		"spot": true, "corner": true, "car": true, "ride": true, "truck": true, "porch": true, "stairs": true, "steps": true, "parking": true, "lot": true, "place": true, "building": true}
)

// hereIsElsewhere: what follows a bare "here"/"there" places them somewhere of their own (never the player's door).
func hereIsElsewhere(rest string) bool {
	if m := hereAtPlace.FindStringSubmatch(rest); m != nil {
		det, noun := strings.ToLower(m[1]), strings.ToLower(m[2])
		switch {
		case det == "your" || det == "ur" || hereToPlayer[noun]:
			return false
		case det == "my" || det == "our":
			return true
		}
		return !hereArrival[noun]
	}
	if m := hereWith.FindStringSubmatch(rest); m != nil {
		return !hereToPlayer[strings.ToLower(m[1])]
	}
	return hereUntil.MatchString(rest)
}

// nearClaimed: the sentence says they are with the player right now.
func nearClaimed(part string) bool {
	for _, m := range nearTextClaim.FindAllStringIndex(part, -1) {
		hit := strings.ToLower(part[m[0]:m[1]])
		if (strings.HasSuffix(hit, "here") || strings.HasSuffix(hit, "there")) && hereIsElsewhere(part[m[1]:]) {
			continue
		}
		return true
	}
	return false
}

func groundPhoneReply(text string, presence textPresence) string {
	raw := text
	text = strings.TrimSpace(textStageDirections.ReplaceAllString(strings.ReplaceAll(text, "’", "'"), ""))
	if !presence.near && strings.HasPrefix(strings.ToUpper(text), "IN PERSON:") {
		return "I'm not with you yet."
	}
	var out strings.Builder
	start := 0
	blocked := false
	hadStageDirection := strings.TrimSpace(raw) != "" && text == ""
	for _, mark := range append(physicalTextSplit.FindAllStringIndex(text, -1), []int{len(text), len(text)}) {
		part := strings.TrimSpace(text[start:mark[0]])
		start = mark[1]
		if part == "" {
			continue
		}
		if (!presence.inPlayerVehicle && vehicleTextClaim.MatchString(part)) || (!presence.near && (nearClaimed(part) || remoteTextStage.MatchString(part))) {
			blocked = true
			continue
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(part + text[mark[0]:mark[1]])
	}
	if out.Len() == 0 && (blocked || !presence.near && hadStageDirection) {
		return "I'm not with you yet."
	}
	if !blocked {
		return text
	}
	return out.String()
}

func contactRecency(n NPC) string {
	saw, texted := lastSawPlayer(n), lastTextTime(n.Key)
	label := func(t time.Time) string {
		if t.IsZero() {
			return "no recorded time"
		}
		return humanAgo(t)
	}
	return fmt.Sprintf("Last saw %s physically: %s. Last exchanged an SMS: %s. These are separate events.", playerName(), label(saw), label(texted))
}

func lastSawPlayer(n NPC) time.Time {
	encMu.Lock()
	var last time.Time
	if e := encs[n.Key]; e != nil {
		last = e.lastNear
	}
	encMu.Unlock()
	if n.LastSawPlayer.After(last) {
		last = n.LastSawPlayer
	}
	for _, m := range thread(n.Key) {
		if m.From != "event" || m.Source != "in-person" {
			continue
		}
		seen := m.ObservedAt
		if seen.IsZero() && (strings.HasPrefix(m.Text, "Ran into each other in person") || strings.HasPrefix(m.Text, "Met up in person as agreed") || strings.Contains(m.Text, " came over to see "+playerName()+" in person")) {
			seen = m.Time
		}
		if seen.After(last) {
			last = seen
		}
	}
	return last
}

func missionAssignments(n NPC) []string {
	if n.VNID == "" {
		return nil
	}
	questMu.Lock()
	defer questMu.Unlock()
	var notes []string
	quests := questsSortedLocked()
	for i := len(quests) - 1; i >= 0; i-- {
		q := quests[i]
		if q.GiverID == n.VNID || q.Status == QDraft {
			continue
		}
		var steps []string
		involves := func(refs *Quest) bool {
			found := false
			questActorRefs(refs, func(get func() any, _ func(any)) {
				switch ref := get().(type) {
				case string:
					found = found || ref == n.VNID
				case []string:
					for _, id := range ref {
						found = found || id == n.VNID
					}
				case []any:
					for _, val := range ref {
						id, _ := val.(string)
						found = found || id == n.VNID
					}
				}
			})
			return found
		}
		for _, o := range q.Objectives {
			if o != nil && involves(&Quest{Objectives: []*QuestObjective{o}}) {
				steps = append(steps, truncate(firstNonEmpty(o.Description, o.Type), 120))
			}
		}
		if len(steps) == 0 {
			if !involves(q) {
				continue
			}
			steps = []string{"listed participant"}
		}
		status := strings.ReplaceAll(string(q.Status), "_", " ")
		if q.Status == QDeclined && q.DecisionMode == "silent" {
			status = "no reply was received"
		}
		offered := ""
		if !q.OfferedAt.IsZero() {
			offered = " " + humanAgo(q.OfferedAt)
		}
		notes = append(notes, fmt.Sprintf("Mission record: %s proposed the job %q to %s%s, with you involved (%s). Job status: %s. This record does not say the giver texted you or that any pending step happened.", q.GiverName, q.Title, playerName(), offered, strings.Join(steps, ", "), status))
		if len(notes) == 5 {
			break
		}
	}
	return notes
}

func recordPlayerSeen(key string, at time.Time) {
	if key == "" || at.IsZero() {
		return
	}
	changed := false
	withNPC(key, func(n *NPC) {
		if at.After(n.LastSawPlayer) {
			changed = at.Sub(n.LastSawPlayer) >= time.Minute
			n.LastSawPlayer = at
		}
	})
	if changed {
		go saveNPCStore()
	}
}
