package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// visitModel: a model that answers by what it's asked. "" is the model being away.
func visitModel(t *testing.T, answer func(prompt string) string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var in struct {
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &in)
		p := ""
		for _, m := range in.Messages {
			b, _ := json.Marshal(m.Content)
			var s string
			if json.Unmarshal(b, &s) != nil {
				s = string(b)
			}
			p += s + "\n"
		}
		out := answer(p)
		if out == "" {
			w.WriteHeader(400)
			return
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": out}}}})
		w.Write(b)
	}))
	cfgMu.Lock()
	old := cfg
	c := *cfg
	c.Roles = map[string]Role{}
	for k := range old.Roles {
		c.Roles[k] = Role{Provider: "lmstudio", Models: []ModelParam{{"m", 0}}}
	}
	c.Roles["default"] = Role{Provider: "lmstudio", Models: []ModelParam{{"m", 0}}}
	c.Providers = append(c.Providers[:0:0], c.Providers...)
	for i := range c.Providers {
		if c.Providers[i].ID == "lmstudio" {
			c.Providers[i].BaseURL = srv.URL + "/v1"
		}
	}
	cfg = &c
	cfgMu.Unlock()
	t.Cleanup(func() {
		srv.Close()
		cfgMu.Lock()
		cfg = old
		cfgMu.Unlock()
	})
}

var visitFriends atomic.Int32

// visitFriend: a friend with the player's number, 60 m off in the loaded world (so a visit needs nobody spawned).
// Somebody new every time: a visit called off by an earlier run still texts that they can't make it.
func visitFriend(t *testing.T) NPC {
	t.Helper()
	tag := fmt.Sprintf("%s-%d", t.Name(), visitFriends.Add(1))
	// seen an hour ago: the people store's saver, which runs every minute once a test has loaded the store, drops an
	// ambient person not seen in 2 hours, and the Director sends nobody who was with the player in the last half hour
	n := NPC{Key: "visit-friend-" + tag, ID: "visit-friend-entity-" + tag, Name: "Visit test friend", LastSeen: time.Now().Add(-time.Hour)}
	id := n.ID
	npcMu.Lock()
	npcs[n.Key] = &n
	byEntity[id] = n.Key
	npcMu.Unlock()
	rk, ra, rb := pairKey(n.Key, "player")
	relMu.Lock()
	rels[rk] = &Relation{A: ra, B: rb, Familiarity: 100, Affinity: 40, Contact: true}
	relMu.Unlock()
	oldWorld := currentWorld()
	worldMu.Lock()
	wasC, wasAt, wasGT := connected, lastSnapAt, lastGTMove
	worldMu.Unlock()
	setWorld(snap(Ped{ID: id, Human: true, HP: 200, X: 60}))
	worldMu.Lock()
	connected, lastSnapAt, lastGTMove = true, time.Now().Add(time.Hour), time.Now().Add(time.Hour)
	worldMu.Unlock()
	t.Cleanup(func() {
		// a visit still under way is called off and seen out here, in this test's world: its loop only looks while
		// the game is there, so left alone it would wake up and finish in whatever world a later test loads
		relMu.Lock()
		delete(rels, rk) // no number any more: no text that they can't make it
		relMu.Unlock()
		visitMu.Lock()
		v := visits[n.Key]
		if v != nil && v.State != "arrived" {
			v.cancel = true
		}
		visitMu.Unlock()
		for end := time.Now().Add(6 * time.Second); v != nil && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			visitMu.Lock()
			st := v.State
			visitMu.Unlock()
			if st == "arrived" || st == "failed" && strings.Contains(strings.Join(npcSnapshot(n.Key).Memories, "\n"), "didn't make it") {
				break
			}
		}
		visitMu.Lock()
		delete(visits, n.Key)
		visitMu.Unlock()
		npcMu.Lock()
		delete(npcs, n.Key)
		delete(byEntity, id)
		npcMu.Unlock()
		relMu.Lock()
		delete(rels, rk)
		relMu.Unlock()
		phoneMu.Lock()
		delete(phoneData.Threads, n.Key)
		phoneMu.Unlock()
		prepMu.Lock()
		delete(prepLines, id)
		prepMu.Unlock()
		setWorld(oldWorld)
		worldMu.Lock()
		connected, lastSnapAt, lastGTMove = wasC, wasAt, wasGT
		worldMu.Unlock()
	})
	return n
}

// firstLinePrompt: what the model is asked for a visitor's first line.
type firstLinePrompt struct {
	mu sync.Mutex
	p  string
}

func (f *firstLinePrompt) take(p string) bool {
	if !strings.Contains(p, "You just walked up to") {
		return false
	}
	f.mu.Lock()
	f.p = p
	f.mu.Unlock()
	return true
}

func (f *firstLinePrompt) wait() string {
	for i := 0; i < 200; i++ {
		f.mu.Lock()
		p := f.p
		f.mu.Unlock()
		if p != "" {
			return p
		}
		time.Sleep(20 * time.Millisecond)
	}
	return ""
}

// The reason is on the visit before their first line is made.
func TestVisitFirstLineKnowsWhy(t *testing.T) {
	first := &firstLinePrompt{}
	visitModel(t, func(p string) string {
		if first.take(p) {
			return "hey there"
		}
		return "ok"
	})
	n := visitFriend(t)
	if _, err := startVisitPrep(n, "player", false, "ask about that night", "", "", false, visitBrief(n.Key, "ask about that night", "a talk")); err != nil {
		t.Fatal(err)
	}
	if v := visitOf(n.Key); v == nil || v.Reason != "ask about that night" || v.Expect != "a talk" {
		t.Fatalf("the visit: %+v", v)
	}
	if in, ok := visitIntentOf(n.Key); !ok || in.Reason != "ask about that night" {
		t.Fatalf("what they keep in mind once there: %+v", in)
	}
	if got := first.wait(); !strings.Contains(got, "nobody called or invited you. Why you came: ask about that night") {
		t.Fatalf("first line's prompt has no reason (%d chars)", len(got))
	}
}
