package main

// (2.2.40) Every line the player says to someone is a tracked request: it stays open until they've answered,
// it's legitimately over (they're gone, dead, out of reach), or the player said something newer. A reply that
// didn't come for a reason that can pass (an AI error, the game not answering for a moment, replaced by a more
// urgent line) is tried once more by itself, so you never have to say hello twice; every reply that never came
// is kept with the exact reason (GET /api/v1/dialogue/player_replies, the dashboard's Dialogue routing section).

import (
	"net/http"
	"sync"
	"time"
)

type playerReplyRec struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Target   string    `json:"target"`
	Name     string    `json:"name"`
	Line     string    `json:"line"`
	Status   string    `json:"status"` // pending | delivered | failed | cancelled | superseded
	Reason   string    `json:"reason,omitempty"`
	Attempts int       `json:"attempts"`
	TookMs   int64     `json:"took_ms,omitempty"`
}

var (
	prMu    sync.Mutex
	prID    int64
	prRing  []*playerReplyRec
	prWhy   sync.Map // ped id -> why their last line to the player didn't come (set by npcRespondT)
	prRetry = 1200 * time.Millisecond
)

// whyNoLine: npcRespondT's reason a line to the player wasn't said (read by the tracker).
func whyNoLine(speaker, target string, chain int, why string) {
	if chain == 0 && target == "player" {
		prWhy.Store(speaker, why)
	}
}

// prRetryable: a reason that can pass by itself.
func prRetryable(why string) bool {
	switch why {
	case "an AI error", "no game snapshot", "replaced by a more urgent line", "no reply text":
		return true
	}
	return false
}

// repliedSince: they said something (to the player or out loud) since t.
func repliedSince(id string, t time.Time) bool {
	for _, d := range lastDLines(40) {
		if d.SpeakerID == id && !d.Time.Before(t) && !d.Vanilla {
			return true
		}
	}
	return false
}

// runPlayerReply: their answer to the player's line, tracked (see the top of this file).
func runPlayerReply(target, trigger, heard string, turn *SpeechTurn) {
	prMu.Lock()
	prID++
	rec := &playerReplyRec{ID: prID, Time: time.Now(), Target: target, Name: npcName(target), Line: truncate(heard, 120), Status: "pending"}
	prRing = append(prRing, rec)
	if len(prRing) > 60 {
		prRing = prRing[len(prRing)-60:]
	}
	prMu.Unlock()
	end := func(status, why string) {
		prMu.Lock()
		rec.Status, rec.Reason, rec.TookMs = status, why, time.Since(rec.Time).Milliseconds()
		prMu.Unlock()
		if status != "delivered" && status != "superseded" {
			docWrite("turn", "your line to "+rec.Name+" got no answer ("+status+"): "+why)
		}
	}
	for attempt := 1; attempt <= 2; attempt++ {
		prMu.Lock()
		rec.Attempts = attempt
		prMu.Unlock()
		prWhy.Delete(target)
		start := time.Now()
		npcRespondT(target, "player", trigger, 0, turn)
		if repliedSince(target, start) {
			end("delivered", "")
			return
		}
		why := "no reply text"
		if v, ok := prWhy.Load(target); ok {
			why = v.(string)
		}
		if lastPlayerLineAt().After(rec.Time.Add(50 * time.Millisecond)) {
			end("superseded", "you said something newer")
			return
		}
		if !prRetryable(why) {
			st := "failed"
			if why == "not there" || why == "too far away" || why == "in a fight" {
				st = "cancelled"
			}
			end(st, why)
			return
		}
		if attempt == 1 {
			docWrite("turn", rec.Name+"'s answer to you didn't come ("+why+"): trying once more")
			time.Sleep(prRetry)
			if lastPlayerLineAt().After(rec.Time.Add(50 * time.Millisecond)) {
				end("superseded", "you said something newer")
				return
			}
		} else {
			end("failed", why+" (tried twice)")
		}
	}
}

func webPlayerReplies(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/dialogue/player_replies", func(w http.ResponseWriter, r *http.Request) {
		prMu.Lock()
		out := make([]playerReplyRec, 0, len(prRing))
		for i := len(prRing) - 1; i >= 0; i-- {
			out = append(out, *prRing[i])
		}
		prMu.Unlock()
		counts := map[string]int{}
		for _, x := range out {
			counts[x.Status]++
		}
		writeJSON(w, map[string]any{"recent": out, "counts": counts})
	})
}
