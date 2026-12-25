package main

// (2.2.39) Who a line is said to: dialogue recipient resolution.
//
// Routing is by actor (a ped ID, or "player"), never by name: knowing someone's name, being introduced, being a
// persistent character or having talked before has nothing to do with whether someone can be spoken to. Names
// stay masked in what the dialogue model sees (knowsNameOf / naturalizeUnknownReferences): masking never decides
// routing.
//
// An unsolicited line (a reaction, a remark, an ambient comment) is passed as autoRecipient(preferred, subject):
//   - deterministic first (no AI call): who owns what the line is about (the subject), who was asked for, who the
//     speaker is in a conversation with, who's close and can hear; the player gets no automatic priority;
//   - the dialogue model may correct it in the same reply, with a first line "TO: A2" naming one of the compact
//     actor references it was given ([A1] ..., [A2] ...); it's resolved to that actor before the line is played;
//   - someone asked for who isn't there any more: another candidate only when one fits (the subject, the
//     conversation partner); otherwise the line is dropped. It never silently goes to the player.
// Directed lines (the player's conversation, quests, the API, conversation intents) keep their recipient.
//
// Every line, directed or not, also gets the actor references with what belongs to whom ("[A2] unknown woman with
// Jason: rifle on her back"), so a rifle on a companion's back is hers, not the player's.

import (
	"fmt"

	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const autoPrefix = "?auto:"

// autoRecipient: a target that lets the line's recipient be chosen (preferred: who the caller would pick; subject:
// whose action, look or thing the line reacts to). Either may be "".
func autoRecipient(preferred, subject string) string {
	return autoPrefix + preferred + "|" + subject
}

func parseAutoRecipient(t string) (pref, subject string, auto bool) {
	if !strings.HasPrefix(t, autoPrefix) {
		return "", "", false
	}
	pref, subject, _ = strings.Cut(strings.TrimPrefix(t, autoPrefix), "|")
	return pref, subject, true
}

// actorRef: one person the line could be about or said to, with what belongs to them.
type actorRef struct {
	Ref       string   `json:"ref"` // A1, A2... (internal: never spoken)
	ID        string   `json:"id"`  // ped id or "player"
	Label     string   `json:"label"`
	NameKnown bool     `json:"name_known"`
	Obs       []string `json:"obs,omitempty"`
}

// routeRec: how one line's recipient was decided (Debug → Locomotion & talk → Dialogue routing).
type routeRec struct {
	Time        time.Time `json:"time"`
	Speaker     string    `json:"speaker"`
	SpeakerName string    `json:"speaker_name"`
	Requested   string    `json:"requested"`
	Subject     string    `json:"subject,omitempty"` // whose action / thing the line is about (the observation owner)
	Candidates  []string  `json:"candidates"`
	Final       string    `json:"final"`
	FinalName   string    `json:"final_name"`
	NameKnown   bool      `json:"name_known"`
	Reason      string    `json:"reason"`
	Fallback    bool      `json:"fallback"`
	FallbackWhy string    `json:"fallback_why,omitempty"`
	AIPicked    string    `json:"ai_picked,omitempty"` // the TO: reference the model gave, when it changed it
	Responder   string    `json:"responder,omitempty"` // who's expected to answer (the recipient, unless the player)
	Dropped     bool      `json:"dropped,omitempty"`
	Auto        bool      `json:"auto"`
	Line        string    `json:"line,omitempty"`
}

var (
	rcptMu  sync.Mutex
	rcptLog []routeRec
)

func keepRoute(r routeRec) {
	rcptMu.Lock()
	defer rcptMu.Unlock()
	rcptLog = append(rcptLog, r)
	if len(rcptLog) > 80 {
		rcptLog = rcptLog[len(rcptLog)-80:]
	}
}

func routeRecords() []routeRec {
	rcptMu.Lock()
	defer rcptMu.Unlock()
	out := append([]routeRec(nil), rcptLog...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// actorName: what the speaker calls someone: their name if they know it, else what they look like (metadata, never
// to be said as a name).
func actorName(speaker, id string, s *Snapshot) (string, bool) {
	if id == "player" {
		return playerName(), true
	}
	if knowsNameOf(speaker, id) {
		if n := npcSnapshot(id); n.Name != "" && n.Name != "someone" {
			return n.Name, true
		}
	}
	if s != nil {
		if p, ok := s.ped(id); ok {
			return "unknown " + strings.TrimPrefix(strings.TrimPrefix(lookOf(p), "a "), "an "), false
		}
	}
	n := npcSnapshot(id)
	return "unknown " + map[bool]string{true: "man", false: "woman"}[n.Male], false
}

// actorObs: what can be seen of them, as theirs.
func actorObs(speaker, id string, s *Snapshot) []string {
	var o []string
	if s == nil {
		return nil
	}
	if id == "player" {
		if s.Player.Armed {
			o = append(o, "has a gun in hand")
		}
		if t := strings.TrimSpace(strings.TrimPrefix(playerWearingTag(), ",")); t != "" {
			o = append(o, t)
		}
		if s.Player.Veh {
			o = append(o, "in a vehicle")
		}
		if s.Player.MaxHP > 0 && s.Player.HP*3 < s.Player.MaxHP {
			o = append(o, "badly hurt")
		}
		return o
	}
	p, ok := s.ped(id)
	if !ok {
		return nil
	}
	if p.Wpn != 0 {
		if w := weaponName(uint32(p.Wpn)); w != "" {
			o = append(o, w+" in hand")
		} else {
			o = append(o, "a weapon in hand")
		}
	}
	if p.Bwpn != 0 {
		if w := weaponName(uint32(p.Bwpn)); w != "" {
			o = append(o, w+" on their back")
		} else {
			o = append(o, "a long gun on their back")
		}
	}
	if p.Follower || p.Guard {
		o = append(o, "with "+playerName()+" (his companion)")
	} else if cs := companionsOf(s, id); len(cs) > 0 {
		nm, _ := actorName(speaker, cs[0].ID, s)
		o = append(o, "together with "+nm)
	}
	if p.HP > 0 && p.HP < 120 && !p.Dead {
		o = append(o, "hurt")
	}
	if p.Veh {
		if p.Drv {
			o = append(o, "driving")
		} else {
			o = append(o, "in a vehicle")
		}
	}
	if st := pedState(p); st != "" && st != "standing" {
		o = append(o, st)
	}
	if t := statusTagOf(id); t != "" {
		o = append(o, t)
	}
	if len(o) > 5 {
		o = o[:5]
	}
	return o
}

// recipientCandidates: who the speaker could be talking to: close (12 m), able to hear, alive, human.
func recipientCandidates(s *Snapshot, speaker string) []string {
	if s == nil {
		return nil
	}
	sp, ok := s.ped(speaker)
	if !ok {
		return nil
	}
	var out []string
	if s.distToPlayer(sp) <= 12 && sameSpace(s, sp) {
		out = append(out, "player")
	}
	type c struct {
		id string
		d  float64
	}
	var l []c
	for _, p := range s.Peds {
		if p.ID == speaker || p.Dead || !p.Human || (p.Conv && p.PC != 0) {
			continue
		}
		d := pedDist(p, sp)
		if d > 12 || isolatedFromPed(p, sp) {
			continue
		}
		l = append(l, c{p.ID, d})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].d < l[j].d })
	for _, x := range l {
		if len(out) >= 7 {
			break
		}
		out = append(out, x.id)
	}
	return out
}

// lastPartner: who the speaker last exchanged a line with (either way) in the last 90 s.
func lastPartner(speaker string) string {
	l := dialogueLog()
	for i := len(l) - 1; i >= 0 && i >= len(l)-40; i-- {
		d := l[i]
		if time.Since(d.Time) > 90*time.Second {
			break
		}
		if d.SpeakerID == speaker && d.TargetID != "" && d.TargetID != "self" && d.TargetID != "phone" {
			return d.TargetID
		}
		if d.TargetID == speaker && d.SpeakerID != "" {
			return d.SpeakerID
		}
	}
	return ""
}

// chooseRecipient: the deterministic pick for an unsolicited line. "" = nobody fits: drop the line.
func chooseRecipient(s *Snapshot, speaker, pref, subject, trigger string) (string, routeRec) {
	rec := routeRec{Time: time.Now(), Speaker: speaker, SpeakerName: npcName(speaker), Requested: pref, Subject: subject, Auto: true, Line: truncate(trigger, 100)}
	cands := recipientCandidates(s, speaker)
	rec.Candidates = cands
	if len(cands) == 0 {
		rec.Dropped, rec.Reason = true, "nobody close enough to hear them"
		if pref != "" {
			rec.Fallback, rec.FallbackWhy = true, npcLabelOr(pref)+" isn't there any more"
		}
		return "", rec
	}
	in := func(id string) bool { return indexOf(cands, id) >= 0 }
	partner := lastPartner(speaker)
	low := strings.ToLower(trigger)
	sp, _ := s.ped(speaker)
	best, bs := "", -1e9
	why := map[string]string{}
	for _, id := range cands {
		sc := 0.0
		var w []string
		if id == subject && subject != "" {
			sc += 5
			w = append(w, "the line is about them")
		}
		if id == pref && pref != "" {
			sc += 3
			w = append(w, "asked for")
		}
		if id == partner {
			sc += 2
			w = append(w, "in a conversation with them")
		}
		if id != "player" {
			if n := npcSnapshot(id); n.Name != "" && len(n.Name) > 2 && strings.Contains(low, strings.ToLower(strings.Fields(n.Name)[0])) {
				sc += 2
				w = append(w, "named in what happened")
			}
			if q, ok := s.ped(id); ok && sp.ID != "" {
				sc -= 0.15 * pedDist(q, sp)
			}
		} else if sp.ID != "" {
			sc -= 0.15 * s.distToPlayer(sp)
		}
		why[id] = strings.Join(w, ", ")
		if sc > bs {
			best, bs = id, sc
		}
	}
	switch {
	case pref != "" && !in(pref) && (subject == "" || !in(subject)) && partner == "":
		// the one asked for is gone and nothing else ties the line to anyone here: not said
		rec.Dropped, rec.Fallback, rec.FallbackWhy = true, true, npcLabelOr(pref)+" isn't there any more, and nobody else fits"
		rec.Reason = "dropped"
		return "", rec
	case pref != "" && !in(pref):
		rec.Fallback, rec.FallbackWhy = true, npcLabelOr(pref)+" isn't there any more"
	}
	if pref == "" && subject == "" && why[best] == "" && best == "player" && len(cands) > 1 {
		// nothing ties it to the player more than to the others: the nearest person who isn't the player
		for _, id := range cands {
			if id != "player" {
				best = id
				break
			}
		}
		why[best] = "nearest (nothing points at anyone)"
	}
	rec.Final = best
	rec.Reason = firstNonEmpty(why[best], "nearest who can hear")
	rec.FinalName, rec.NameKnown = actorName(speaker, best, s)
	if best != "player" {
		rec.Responder = best
	}
	return best, rec
}

func npcLabelOr(id string) string {
	if id == "player" {
		return playerName()
	}
	return firstNonEmpty(npcName(id), id)
}

// buildActorRefs: the addressee first (A1), then the subject, then others close who can hear (6 at most).
func buildActorRefs(s *Snapshot, speaker, target, subject string) []actorRef {
	if s == nil || target == "self" || target == "phone" {
		return nil
	}
	ids := []string{}
	add := func(id string) {
		if id != "" && id != speaker && indexOf(ids, id) < 0 && len(ids) < 6 {
			ids = append(ids, id)
		}
	}
	add(target)
	add(subject)
	for _, c := range recipientCandidates(s, speaker) {
		add(c)
	}
	var out []actorRef
	for i, id := range ids {
		nm, known := actorName(speaker, id, s)
		out = append(out, actorRef{Ref: fmt.Sprintf("A%d", i+1), ID: id, Label: nm, NameKnown: known, Obs: actorObs(speaker, id, s)})
	}
	return out
}

// actorRefsNote: the compact block for the prompt. auto: they may choose who they talk to.
func actorRefsNote(refs []actorRef, target string, auto bool) string {
	if len(refs) < 1 || (len(refs) == 1 && !auto && len(refs[0].Obs) == 0) {
		return ""
	}
	var b strings.Builder
	b.WriteString("[PEOPLE HERE] (internal references: never say A1, A2... out loud; a label like \"unknown woman\" is not a name: talk to them as \"you\")\n")
	for _, r := range refs {
		fmt.Fprintf(&b, "[%s] %s", r.Ref, r.Label)
		if r.ID == target {
			b.WriteString(" (you're speaking to them)")
		}
		if len(r.Obs) > 0 {
			b.WriteString(": " + strings.Join(r.Obs, "; "))
		}
		b.WriteString("\n")
	}
	b.WriteString("What's listed after someone is theirs (their weapon, their clothes, their car, what they're doing), nobody else's.")
	if auto {
		b.WriteString(" Nobody asked you to speak: you choose who you say it to. If it isn't the one marked, start your reply with a line \"TO: A#\" (the one you speak to), then your line as usual. Someone you react to (their look, their thing, what they did) is usually who you say it to; you can also ask someone else about them.")
	}
	return b.String()
}

var toRefLineRe = regexp.MustCompile(`(?im)^\s*\**\s*TO\s*\**\s*:\s*\[?\s*(A\d{1,2})\s*\]?\s*\.?\s*$`)

// splitTo: the "TO: A#" line out of a reply.
func splitTo(reply string) (string, string) {
	m := toRefLineRe.FindStringSubmatchIndex(reply)
	if m == nil {
		return reply, ""
	}
	ref := strings.ToUpper(reply[m[2]:m[3]])
	return strings.TrimSpace(reply[:m[0]] + reply[m[1]:]), ref
}

// resolveRef: an actor reference to its actor, still there and able to hear.
func resolveRef(refs []actorRef, ref string, s *Snapshot, speaker string) (string, bool) {
	for _, r := range refs {
		if r.Ref == ref {
			if r.ID == "player" || indexOf(recipientCandidates(s, speaker), r.ID) >= 0 {
				return r.ID, true
			}
			return "", false
		}
	}
	return "", false
}

// seatedOrBusy: sitting, leaning, lying or using furniture: not turned around to face someone.
func seatedOrBusy(p Ped) bool {
	po := postureOf(p)
	return strings.Contains(po, "sitting") || strings.Contains(po, "leaning") || strings.Contains(po, "lying") || strings.Contains(po, "crouching")
}

// resolveActorID (2.2.39): an actor given by the API (a ped id, a ViceNet ID, a key, a UUID or "player") to the
// live ped id. ok=false: nobody by that ID is around (never the player instead).
func resolveActorID(id string) (string, bool) {
	id = strings.TrimSpace(id)
	switch id {
	case "player", "self", "phone":
		return id, true
	case "":
		return "", false
	}
	if s := currentWorld(); s != nil {
		if _, ok := s.ped(id); ok {
			return id, true
		}
	}
	if n, ok := apiPerson(id); ok && n.ID != "" {
		if s := currentWorld(); s != nil {
			if _, live := s.ped(n.ID); live {
				return n.ID, true
			}
		}
	}
	return "", false
}
