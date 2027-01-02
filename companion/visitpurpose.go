package main

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// (2.1.31) Why someone the Director sends is coming. "To see them" wasn't a reason: Madison and Dex walked up
// with nothing to say, joined the conversation going on and thought the player had called them ("you got some
// explainin' to do"). Now each friendly visit gets one concrete, ordinary reason from what's on record for them
// (their life, the texts, the last time together), and what the player can expect. The Director's note shows
// both, the IntelEngine page lists them, the visitor says it when they walk up, and for 20 minutes after they
// arrive their lines know they came on their own, for that.

type visitIntent struct {
	Reason, Expect string
	At             time.Time
}

var (
	visitIntentMu sync.Mutex
	visitIntents  = map[string]visitIntent{} // NPC key -> why they came
)

func setVisitIntent(key, reason, expect string) {
	visitIntentMu.Lock()
	visitIntents[key] = visitIntent{reason, expect, time.Now()}
	visitIntentMu.Unlock()
}

func visitIntentOf(key string) (visitIntent, bool) {
	visitIntentMu.Lock()
	defer visitIntentMu.Unlock()
	v, ok := visitIntents[key]
	return v, ok && time.Since(v.At) < 45*time.Minute
}

// visitPurpose: one concrete reason n would go to see target right now, and what to expect. The AI picks it from
// the facts on record; without an answer, a plain one from the relationship.
func visitPurpose(n NPC, targetName string, s *Snapshot) (string, string) {
	if p := intelPlugin(); p == nil || p.on("visit_reason_ai") {
		// (2.1.32) only from what's on record: their memories, their diary, the texts. The examples in the old
		// prompt ("returning something") made the AI invent errands: Fabienne returning a spare tire she never
		// borrowed, Julio bringing back a laundry bag nobody gave him. Now it has to use one of the listed
		// facts, or say there's none (then the reason is plain: in the area, wanted to see them).
		var f []string
		var mem []string
		for i := len(n.Memories) - 1; i >= 0 && len(mem) < 10; i-- {
			if m := strings.TrimSpace(n.Memories[i]); m != "" && !memoryJunk(m) {
				mem = append(mem, "- "+truncate(m, 260))
			}
		}
		if len(mem) > 0 {
			f = append(f, "Their memories (newest first):\n"+strings.Join(mem, "\n"))
		}
		var dia []string
		for i := len(n.Diary) - 1; i >= 0 && len(dia) < 4; i-- {
			dia = append(dia, "- "+truncate(n.Diary[i].Text, 300))
		}
		if len(dia) > 0 {
			f = append(f, "Their diary (newest first):\n"+strings.Join(dia, "\n"))
		}
		if th := strings.TrimSpace(phoneThreadText(n.Key, 6)); th != "" {
			f = append(f, "Their recent texts with "+playerName()+" (newest last):\n"+th)
		}
		if lt := lastTimeNote(n); lt != "" {
			f = append(f, lt)
		}
		if len(f) == 0 {
			goto plain
		}
		lv := relationLevel(getRelation(n.Key, "player"))
		head := "Who: " + n.Name + ". What " + playerName() + " is to them: " + firstNonEmpty(lv, "someone they know") + "."
		if s != nil {
			head += fmt.Sprintf(" It's %02d:%02d.", s.Clock.H, s.Clock.M)
		}
		prompt := n.Name + " is about to go and see " + targetName + " on their own (nobody called them). Why? " +
			"The reason MUST come from one of the facts listed below (a memory, a diary entry, a text): something that " +
			"happened or was said there that they'd want to follow up on in person. Don't invent any object, favor, debt, " +
			"plan, errand or event that isn't written below. If none of the facts gives a reason to go and see them, answer REASON: NONE.\n\n" +
			head + "\n\n" + strings.Join(f, "\n\n") +
			"\n\nAnswer in exactly three lines:\nREASON: what they want, 6-20 words, starting with a verb, or NONE\n" +
			"FROM: the fact it comes from, copied short\n" +
			"EXPECT: what " + targetName + " should expect when they show up (their mood, what they'll bring up), 5-14 words"
		for _, role := range []string{"meta", "default"} {
			out, err := chat(role, []Msg{{Role: "user", Content: prompt}}, "Director")
			if err != nil || strings.TrimSpace(out) == "" {
				continue
			}
			r, e, from := "", "", ""
			for _, l := range strings.Split(out, "\n") {
				l = strings.TrimSpace(strings.Trim(l, "*-` "))
				u := strings.ToUpper(l)
				switch {
				case strings.HasPrefix(u, "REASON:"):
					r = strings.TrimSpace(l[7:])
				case strings.HasPrefix(u, "FROM:"):
					from = strings.TrimSpace(l[5:])
				case strings.HasPrefix(u, "EXPECT:"):
					e = strings.TrimSpace(l[7:])
				}
			}
			r = strings.Trim(r, "\" .")
			if r == "" || strings.EqualFold(r, "none") || from == "" || strings.EqualFold(strings.Trim(from, ". "), "none") {
				break
			}
			docWrite("intel", n.Name+"'s visit reason: "+r+" (from: "+truncate(from, 160)+")")
			return r, strings.Trim(e, "\" .")
		}
	}
plain:
	switch relationLevel(getRelation(n.Key, "player")) {
	case "partner", "lover":
		return "misses them and wanted to see them for a bit", "affectionate, a short visit"
	case "close friend", "confidant", "family":
		return "was in the area and wanted to catch up for a minute", "relaxed, a quick catch-up"
	}
	return "was in the area and stopped by to say hi", "casual, a quick hello"
}

// visitIntentNote: for their prompt after they arrive: they came on their own, and why.
func visitIntentNote(n NPC) []string {
	v, ok := visitIntentOf(n.Key)
	if !ok {
		return nil
	}
	vis := visitOf(n.Key)
	if vis == nil || vis.State != "arrived" || time.Since(v.At) > 40*time.Minute {
		return nil
	}
	how := " on your own: nobody called or invited you. Why you came: "
	if vis.Asked {
		how = ": you texted to ask if you could come, and " + playerName() + " said yes. It was your idea, they didn't text first. Why you came: "
	}
	return []string{"You came to see " + firstNonEmpty(vis.TargetName, playerName()) + how + v.Reason +
		". Keep that in mind: it's your reason, so you bring it up, you don't ask them why you're here or act like they called you. It's a short visit: you're not tagging along, you'll head off soon."}
}
