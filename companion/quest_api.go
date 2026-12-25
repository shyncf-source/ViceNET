package main

// (2.2.5) The quest API (/api/v1/quests...). Nothing here completes a quest or pays a reward by itself: the
// quest manager does that from what the game shows.

import (
	"net/http"
	"sort"
	"strings"
)

func questPublic(q Quest) map[string]any {
	objs := []map[string]any{}
	for i, o := range q.Objectives {
		objs = append(objs, map[string]any{"id": o.ID, "type": o.Type, "params": o.Params, "status": o.Status, "progress": o.Progress,
			"description": objWords(q, o), "optional": o.Optional, "current": i == q.Current && q.Status == QInProgress, "reason": o.Reason})
	}
	out := map[string]any{"id": q.ID, "templateId": q.TemplateID, "title": q.Title, "category": q.Category, "summary": q.Summary,
		"giverId": q.GiverID, "giverName": q.GiverName, "status": q.Status, "decisionMode": q.DecisionMode,
		"participants": q.Participants, "locations": q.Locations, "objectives": objs, "currentObjective": q.Current,
		"rewards": q.Rewards, "source": q.Source, "messageId": q.MessageID, "offerText": q.OfferText,
		"createdAt": q.CreatedAt, "offeredAt": q.OfferedAt, "decidedAt": q.DecidedAt, "startedAt": q.StartedAt, "endedAt": q.EndedAt,
		"expiresAtGameMinute": q.OfferExpiresGame, "expiresAt": gameMinuteClock(q.OfferExpiresGame),
		"deadlineGameMinute": q.DeadlineGame, "deadline": gameMinuteClock(q.DeadlineGame), "tracked": q.Tracked, "endReason": q.EndReason,
		"offerDurationGameMinutes": q.OfferDurationGameMinutes, "completionDurationGameMinutes": q.CompletionDurationGameMinutes}
	if q.Status == QPending {
		out["availableDecisions"] = []string{"accept", "deny", "deny_silent"}
	}
	return out
}

func apiQuests(h func(string, func(http.ResponseWriter, *http.Request))) {
	get := func(w http.ResponseWriter, id string) (Quest, bool) {
		q, ok := questCopy(id)
		if !ok {
			fail(w, 404, "no such quest: "+id)
		}
		return q, ok
	}
	h("GET /api/v1/quests", func(w http.ResponseWriter, r *http.Request) {
		st, cat, actor := r.URL.Query().Get("status"), r.URL.Query().Get("category"), r.URL.Query().Get("actor")
		ak := ""
		if actor != "" {
			ak = questActorKey(actor)
		}
		out := []map[string]any{}
		for _, q := range allQuests() {
			if st != "" && !strings.EqualFold(string(q.Status), st) {
				continue
			}
			if cat != "" && !strings.EqualFold(q.Category, cat) {
				continue
			}
			if actor != "" && !questInvolves(q, ak) {
				continue
			}
			out = append(out, questPublic(q))
		}
		ok(w, out)
	})
	h("GET /api/v1/quests/{id}", func(w http.ResponseWriter, r *http.Request) {
		if q, found := get(w, r.PathValue("id")); found {
			ok(w, questPublic(q))
		}
	})
	// create (and validate); "offer": true texts it to you right away, with "message" as the text
	// (2.2.6) phase 3: IntelEngine writes a job and the giver texts it
	h("POST /api/v1/quests/generate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			GiverID  string   `json:"giverId"`
			Template string   `json:"template"` // (2.2.23) a template's id, "random", or "" (free)
			Blocks   []string `json:"blocks"`   // (2.2.23) the mission maker: 2-3 steps, in order
			Hint     string   `json:"hint"`
		}
		_ = readJSON(r, &in)
		var sh *intelShape
		switch {
		case len(in.Blocks) > 0:
			if err := checkBlocks(in.Blocks); err != nil {
				fail(w, 400, err.Error())
				return
			}
			sh = &intelShape{Name: "mission maker", Blocks: in.Blocks, Hint: strings.TrimSpace(in.Hint)}
		case in.Template == "random":
			if t, ok := randomTemplate(); ok {
				sh = &intelShape{Name: t.Name, Blocks: t.Blocks, Seed: t.Seed, Hint: strings.TrimSpace(in.Hint)}
			}
		case in.Template != "":
			t, ok := templateByID(in.Template)
			if !ok {
				fail(w, 400, "no template "+in.Template)
				return
			}
			if err := checkTemplateBlocks(t.Blocks); err != nil {
				fail(w, 400, err.Error())
				return
			}
			sh = &intelShape{Name: t.Name, Blocks: t.Blocks, Seed: t.Seed, Hint: strings.TrimSpace(in.Hint), Encounter: t.Encounter}
		}
		id, err := intelQuestShaped(in.GiverID, sh)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		q, _ := questCopy(id)
		ok(w, questPublic(q))
	})
	h("POST /api/v1/quests", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Quest
			Offer   bool   `json:"offer"`
			Message string `json:"message"`
			Mod     string `json:"mod"`
		}
		if err := readJSON(r, &in); err != nil {
			fail(w, 400, "bad JSON: "+err.Error())
			return
		}
		q := in.Quest
		src := "api"
		if in.Mod != "" || r.Header.Get("X-ViceNet-Mod") != "" {
			src = "mod:" + firstNonEmpty(in.Mod, r.Header.Get("X-ViceNet-Mod"))
		}
		c, err := createQuest(&q, src)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if in.Offer {
			if c, err = offerQuest(c.ID, in.Message); err != nil {
				fail(w, 409, "made "+q.ID+" but couldn't offer it: "+err.Error())
				return
			}
		}
		ok(w, questPublic(c))
	})
	h("POST /api/v1/quests/{id}/offer", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Message string `json:"message"`
		}
		_ = readJSON(r, &in)
		c, err := offerQuest(r.PathValue("id"), in.Message)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, questPublic(c))
	})
	h("POST /api/v1/quests/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Decision  string `json:"decision"`
			MessageID string `json:"messageId"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "decision is needed")
			return
		}
		c, err := decideQuest(r.PathValue("id"), in.Decision, in.MessageID)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, questPublic(c))
	})
	h("POST /api/v1/quests/{id}/abandon", func(w http.ResponseWriter, r *http.Request) {
		c, err := abandonQuest(r.PathValue("id"))
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, questPublic(c))
	})
	h("POST /api/v1/quests/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reason string `json:"reason"`
		}
		_ = readJSON(r, &in)
		c, err := cancelQuest(r.PathValue("id"), in.Reason)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, questPublic(c))
	})
	for _, t := range []struct {
		p  string
		on bool
	}{{"track", true}, {"untrack", false}} {
		on := t.on
		h("POST /api/v1/quests/{id}/"+t.p, func(w http.ResponseWriter, r *http.Request) {
			c, err := trackQuest(r.PathValue("id"), on)
			if err != nil {
				fail(w, 409, err.Error())
				return
			}
			ok(w, questPublic(c))
		})
	}
	h("GET /api/v1/quests/{id}/objectives", func(w http.ResponseWriter, r *http.Request) {
		if q, found := get(w, r.PathValue("id")); found {
			ok(w, questPublic(q)["objectives"])
		}
	})
	h("GET /api/v1/quests/{id}/participants", func(w http.ResponseWriter, r *http.Request) {
		q, found := get(w, r.PathValue("id"))
		if !found {
			return
		}
		out := []map[string]any{}
		add := func(id, role string, req bool) {
			m := map[string]any{"actorId": id, "role": role, "required": req}
			if n, ok := apiPerson(id); ok {
				m["name"], m["alive"], m["entity"] = n.Name, !n.Deceased, n.ID
				if s := currentWorld(); s != nil {
					_, m["inWorld"] = s.ped(n.ID)
				}
			}
			out = append(out, m)
		}
		add(q.GiverID, "giver", true)
		for _, p := range q.Participants {
			add(p.ActorID, p.Role, p.Required)
		}
		ok(w, out)
	})
	h("GET /api/v1/quests/{id}/history", func(w http.ResponseWriter, r *http.Request) {
		if q, found := get(w, r.PathValue("id")); found {
			ok(w, q.History)
		}
	})
	// (2.2.23) the mission maker's parts and the templates
	h("GET /api/v1/quests/blocks", func(w http.ResponseWriter, r *http.Request) {
		var bl []questBlock
		for _, b := range questBlocks {
			if h := objHandlers[b.Type]; h != nil && h.supported() {
				bl = append(bl, b)
			}
		}
		var ts []map[string]any
		for _, t := range questTemplates {
			ts = append(ts, map[string]any{"id": t.ID, "name": t.Name, "blocks": t.Blocks, "seed": t.Seed, "ok": checkBlocks(t.Blocks) == nil})
		}
		ok(w, map[string]any{"blocks": bl, "templates": ts})
	})
	h("GET /api/v1/quests/objective-types", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]any{}
		for _, name := range sortedKeys(objHandlers) {
			hd := objHandlers[name]
			ps := []map[string]any{}
			for _, p := range hd.Params {
				ps = append(ps, map[string]any{"name": p.Name, "type": p.Type, "description": p.Desc, "required": p.Required})
			}
			out = append(out, map[string]any{"type": name, "description": hd.Desc, "params": ps, "supported": hd.supported(), "phase": hd.Phase})
		}
		ok(w, out)
	})
	h("GET /api/v1/quests/capabilities", func(w http.ResponseWriter, r *http.Request) {
		var sup []string
		for _, name := range sortedKeys(objHandlers) {
			if objHandlers[name].supported() {
				sup = append(sup, name)
			}
		}
		c := C()
		ok(w, map[string]any{"phase": 1, "enabled": c.QuestsEnabled, "objectives": sup, "game_connected": isConnected(),
			"rewards": map[string]any{"ledger": c.QuestLedgerRewards, "game_wallet": false, "game_bank": false, "items": false,
				"note": "money is paid on BuckMe, ViceNet's ledger, from the giver's own cash; the game's wallet and bank aren't changed"},
			"phone_decisions": []string{"accept", "deny", "deny_silent"}, "generation": false, "templates": false, "chains": false})
	})
	h("GET /api/v1/quests/debug", func(w http.ResponseWriter, r *http.Request) {
		gm, okT := gameMinuteNow()
		var list []map[string]any
		for _, q := range allQuests() {
			m := questPublic(q)
			m["history"] = q.History
			if q.DecisionMode == "silent" {
				m["quietCheckGameMinute"] = q.QuietCheckGame
			}
			list = append(list, m)
		}
		ok(w, map[string]any{"gameMinute": gm, "clock": okT, "saveChain": C().SaveChain, "file": questFile(), "quests": list})
	})
	h("GET /api/v1/actors/{id}/quests", func(w http.ResponseWriter, r *http.Request) {
		n, found := apiPerson(r.PathValue("id"))
		if !found {
			fail(w, 404, "no such person")
			return
		}
		out := []map[string]any{}
		for _, q := range allQuests() {
			if questInvolves(q, n.Key) {
				out = append(out, questPublic(q))
			}
		}
		ok(w, out)
	})
}

func questInvolves(q Quest, key string) bool {
	if key == "" {
		return false
	}
	if q.GiverKey == key {
		return true
	}
	for _, p := range q.Participants {
		if questActorKey(p.ActorID) == key {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]*objHandler) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
