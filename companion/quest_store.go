package main

// (2.2.5) Quests are kept in the save chain: saves/<chain>/quests/quests.json. Written to a temporary file and
// renamed over the old one, so a crash mid-write leaves the last good copy.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const questSchemaVersion = 1

var (
	questMu   sync.Mutex
	questByID = map[string]*Quest{}
	questNext = 1
	msgNext   = 1
)

func questDir() string { return filepath.Join(chainDir(), "quests") }

func questFile() string { return filepath.Join(questDir(), "quests.json") }

type questFileData struct {
	Version int          `json:"version"`
	Next    int          `json:"next"`
	MsgNext int          `json:"msgNext"`
	Quests  []questSaved `json:"quests"`
}

// loadQuests: the chain's quests (called when a save chain is loaded).
func loadQuests() {
	questMu.Lock()
	defer questMu.Unlock()
	questByID, questNext, msgNext = map[string]*Quest{}, 1, 1
	b, err := os.ReadFile(questFile())
	if err != nil {
		return
	}
	var d questFileData
	if json.Unmarshal(b, &d) != nil {
		// a damaged file is kept aside, never overwritten silently
		_ = os.Rename(questFile(), questFile()+".damaged")
		logf("quests: quests.json couldn't be read; kept as quests.json.damaged")
		return
	}
	for i := range d.Quests {
		q := d.Quests[i].Quest
		q.QuietCheckGame, q.QuietDone = d.Quests[i].QuietCheckGame, d.Quests[i].QuietDone
		qq := q
		questByID[q.ID] = &qq
	}
	if d.Next > questNext {
		questNext = d.Next
	}
	if d.MsgNext > msgNext {
		msgNext = d.MsgNext
	}
	reconcileTxnsLocked() // (2.2.36) a payment left half-way is never made again on its own
}

// saveQuestsLocked: written whole, atomically (caller holds questMu).
func saveQuestsLocked() {
	d := questFileData{Version: questSchemaVersion, Next: questNext, MsgNext: msgNext}
	for _, q := range questsSortedLocked() {
		d.Quests = append(d.Quests, questSaved{Quest: *q, QuietCheckGame: q.QuietCheckGame, QuietDone: q.QuietDone})
	}
	b, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(questDir(), 0o755)
	tmp := questFile() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, questFile())
	}
}

func questsSortedLocked() []*Quest {
	out := make([]*Quest, 0, len(questByID))
	for _, q := range questByID {
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
