package main

// (2.2.61) Why someone came to see the player, kept after they've said it. Mai Nguyen came along with Flor, and
// half an hour later told the player "You texted me": the reason lived only until her first line. Now everyone
// who comes over (a visit, a friend brought along) keeps why for six hours, in their prompt and their memory.

import (
	"strings"
	"sync"
	"time"
)

type cameWhyRec struct {
	Why string
	At  time.Time
}

var (
	cameWhyMu sync.Mutex
	cameWhyOf = map[string]cameWhyRec{}
)

// setCameWhy: who came (their key), and why, in words they'd use about themselves ("Flor asked you to come along").
func setCameWhy(key, why string) {
	why = strings.TrimSpace(why)
	if key == "" || why == "" {
		return
	}
	cameWhyMu.Lock()
	cameWhyOf[key] = cameWhyRec{Why: why, At: time.Now()}
	cameWhyMu.Unlock()
	addMemory(key, "Why you went to see "+playerName()+": "+why+".")
}

// visitWhyWords: a visit's reason as the visitor would put it.
func visitWhyWords(v *Visit) string {
	if v.Asked {
		return "you texted to ask if you could come and " + playerName() + " said yes; it was your own idea (" + v.Reason + "), they didn't text you first"
	}
	switch v.Why {
	case "texted":
		return playerName() + " texted you and you agreed to come"
	case "invited":
		return playerName() + " invited you"
	case "coming after them":
		return "you came after " + v.TargetName + " to settle something"
	case "":
		return firstNonEmpty(v.Reason, "")
	}
	return firstNonEmpty(v.Reason, v.Why)
}

// cameWhyNote: the prompt line, for six hours after they came.
func cameWhyNote(n NPC) []string {
	cameWhyMu.Lock()
	r, ok := cameWhyOf[n.Key]
	cameWhyMu.Unlock()
	if !ok || time.Since(r.At) > 6*time.Hour {
		return nil
	}
	line := "[WHY YOU WENT TO SEE THEM] You came to see " + playerName() + " " + wmAgo(r.At) + " because " + r.Why + "."
	if !strings.Contains(strings.ToLower(r.Why), "texted") {
		line += " " + playerName() + " didn't text or call you to come: never say they did."
	}
	return []string{line}
}
