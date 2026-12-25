package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Persistent NPCs: the workaround for GTA VI's ambient people having no identity.
//
// An ambient ped becomes persistent when it matters: it gave the player its number (GiveContactToPlayer),
// it became the player's friend, or it is an acquaintance of someone already persistent (relations.go).
// Strangers who chimed in once are never persisted. A persistent NPC gets:
//   - a ViceNet ID for this save chain ("vn-0007"), never reused, never duplicated;
//   - its look: the 64-bit model key, its game voice, and what the vision model sees (build, skin, hair,
//     tattoos, clothes...), from a close-up of the Omnisight screenshot;
//   - a name from the Meta role that fits that look, and a date of birth;
//   - a bio written around those (CharacterProfileGeneration), plus its memories and relationships.
// ViceNet keeps up to KeepAliveMax of them from despawning while you play (so they look exactly the same
// when you meet again). After the game drops one (a new session, or too far for too long), recallPersona
// first confirms it is gone (EXISTS) and then spawns the same model again (SPAWN) and re-links it.
// Everything lives in mods\ViceNet\saves\<save chain>\.

type Appearance struct {
	Description string `json:"description"`
	ApparentAge int    `json:"apparent_age,omitempty"`
	Build       string `json:"build,omitempty"`
	Skin        string `json:"skin,omitempty"`
	Hair        string `json:"hair,omitempty"`
	Face        string `json:"face,omitempty"`
	Tattoos     string `json:"tattoos,omitempty"`
	Clothing    string `json:"clothing,omitempty"`
	Accessories string `json:"accessories,omitempty"`
	Heritage    string `json:"apparent_heritage,omitempty"`
	Portrait    string `json:"portrait,omitempty"` // file in saves\<chain>\portraits
	Source      string `json:"source"`             // vision | model only
}

var (
	persistMu  sync.Mutex
	chainMu    sync.Mutex
	chainState struct {
		Next    int       `json:"next"`
		Created time.Time `json:"created"`
	}
	pendingReplies = map[string]chan []byte{}
	replyMu        sync.Mutex
	reqSeq         int64
)

var chainNameRe = regexp.MustCompile(`[^A-Za-z0-9 _\-]`)

func chainDir() string {
	n := strings.TrimSpace(chainNameRe.ReplaceAllString(C().SaveChain, ""))
	if n == "" {
		n = "default"
	}
	return filepath.Join(baseDir, "saves", n)
}

func chainFile() string { return filepath.Join(chainDir(), "chain.json") }

// loadChain loads everything that belongs to the current save chain.
func loadChain() {
	dir := chainDir()
	_ = os.MkdirAll(filepath.Join(dir, "portraits"), 0o755)
	// 1.2 and older kept one set: it becomes the "default" chain
	for _, f := range []string{"npcs.json", "memories.json"} {
		old, now := filepath.Join(baseDir, f), filepath.Join(dir, f)
		if _, err := os.Stat(now); os.IsNotExist(err) {
			if _, err := os.Stat(old); err == nil && filepath.Base(dir) == "default" {
				_ = os.Rename(old, now)
			}
		}
	}
	chainMu.Lock()
	chainState.Next, chainState.Created = 1, time.Now()
	if b, err := os.ReadFile(chainFile()); err == nil {
		_ = json.Unmarshal(b, &chainState)
	}
	chainMu.Unlock()
	saveChainState()
	loadPhone()
	loadQuests() // (2.2.5)
	logf("save chain %q: %s", C().SaveChain, dir)
}

func saveChainState() {
	chainMu.Lock()
	b, _ := json.MarshalIndent(chainState, "", "  ")
	chainMu.Unlock()
	_ = os.WriteFile(chainFile(), b, 0o644)
}

// switchChain saves this chain and loads another (dashboard: Persistent NPCs > Save chain).
func switchChain(name string) error {
	name = strings.TrimSpace(chainNameRe.ReplaceAllString(name, ""))
	if name == "" {
		return errors.New("a save chain needs a name (letters, digits, spaces, - and _)")
	}
	saveNPCStore()
	saveMemories()
	saveRelations()
	npcMu.Lock()
	npcs = map[string]*NPC{}
	byEntity = map[string]string{}
	npcMu.Unlock()
	memMu.Lock()
	memories = map[string][]*Memory{}
	pending = map[string][]Observation{}
	memMu.Unlock()
	updateConfig(func(c *Config) { c.SaveChain = name })
	loadChain()
	loadNPCStore()
	repairCars()
	loadMemories()
	loadRelations()
	publish("system", "", "Save chain: "+name, nil)
	return nil
}

func listChains() []string {
	d, _ := os.ReadDir(filepath.Join(baseDir, "saves"))
	var out []string
	for _, e := range d {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// ---------------------------------------------------------------- replies from ViceNet.asi

func newReq() (string, chan []byte) {
	replyMu.Lock()
	defer replyMu.Unlock()
	reqSeq++
	id := fmt.Sprintf("r%d", reqSeq)
	ch := make(chan []byte, 1)
	pendingReplies[id] = ch
	return id, ch
}

func deliverReply(req string, b []byte) {
	replyMu.Lock()
	ch := pendingReplies[req]
	delete(pendingReplies, req)
	replyMu.Unlock()
	if ch != nil {
		ch <- b
	}
}

func awaitReply(id string, ch chan []byte, d time.Duration) ([]byte, error) {
	select {
	case b := <-ch:
		return b, nil
	case <-time.After(d):
		replyMu.Lock()
		delete(pendingReplies, id)
		replyMu.Unlock()
		return nil, errors.New("the game didn't answer (is it running?)")
	}
}

// ---------------------------------------------------------------- who becomes persistent

// considerPersistence runs after every relationship change.
func considerPersistence(a, b string, r Relation) {
	c := C()
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		me, other := pair[0], pair[1]
		if me == "player" || isPersisted(me) {
			continue
		}
		lvl := relationLevel(r)
		switch {
		case other == "player" && c.PersistFriends && (lvl == "friend" || lvl == "close friend" || lvl == "confidant"):
			go persistNPC(me, "became "+playerName()+"'s "+lvl)
		case other != "player" && c.PersistFriendsOfContacts && isPersisted(other) && r.Familiarity >= c.AcquaintanceAt*2 && r.Affinity >= 0:
			go persistNPC(me, "knows "+npcName(other)+" ("+lvl+")")
		}
	}
}

func isPersisted(id string) bool {
	if id == "" || id == "player" {
		return false
	}
	npcMu.Lock()
	defer npcMu.Unlock()
	n := lookup(id)
	return n != nil && n.VNID != ""
}

func gameLabel(n *NPC) string {
	switch {
	case n.Police:
		return "Police Officer"
	case strings.Contains(n.Group, "SECURITY"):
		return "Security Guard"
	case n.Group == "MEDIC":
		return "Paramedic"
	case n.Group == "FIREMAN":
		return "Firefighter"
	case strings.HasPrefix(n.Group, "GANG") || strings.HasPrefix(n.Group, "AMBIENT_GANG"):
		return "Gang Member"
	}
	return "Local"
}

// nameTag: "Generated Name, Local" for the name tag under the game's interaction prompt ("" = no tag).
func nameTag(id string) string {
	npcMu.Lock()
	defer npcMu.Unlock()
	n := lookup(id)
	if n == nil || n.Persistent && n.PCHash != "" && n.VNID == "" {
		return "" // the game's own named characters already show their names
	}
	if strings.TrimSpace(n.Name) == "" {
		return ""
	}
	label := n.GameLabel
	if label == "" {
		label = gameLabel(n)
	}
	if label == "Local" {
		label = "Stranger" // what the game's own prompt calls them
	}
	return n.Name + ", " + label
}

// persistNPC makes someone persistent (no-op, returning the existing ID, if they already are).
func persistNPC(id, reason string) (string, error) {
	if pedProtected(id) {
		return "", errors.New("story characters and mission characters aren't made persistent")
	}
	persistMu.Lock()
	npcMu.Lock()
	n := lookup(id)
	if n == nil {
		npcMu.Unlock()
		persistMu.Unlock()
		return "", errors.New("no such NPC")
	}
	if n.VNID != "" {
		v := n.VNID
		npcMu.Unlock()
		persistMu.Unlock()
		return v, nil
	}
	// one person, one ID: the same entity must not get a second record
	for _, o := range npcs {
		if o.VNID != "" && o.ID == n.ID && o.ID != "" {
			v := o.VNID
			npcMu.Unlock()
			persistMu.Unlock()
			return v, nil
		}
	}
	chainMu.Lock()
	if chainState.Next < 1 {
		chainState.Next = 1
	}
	vn := fmt.Sprintf("vn-%04d", chainState.Next)
	chainState.Next++
	chainMu.Unlock()
	oldKey := n.Key
	newKey := "vn:" + vn
	n.VNID = vn
	n.Persistent = true
	n.PersistedAt = time.Now()
	n.PersistReason = reason
	if n.Car == nil && n.ModelName != "" {
		n.Car = assignCar(*n) // (1.16.2) everyone persistent has their own car
	}
	n.GameLabel = gameLabel(n)
	n.PrevName = n.Name
	ent := n.ID
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(ent); ok {
			n.ModelKey = p.MK
			n.LastPos = [3]float64{p.X, p.Y, p.Z}
			n.MetAt = describeLocation(p.X, p.Y, s.Player.Interior)
		}
	}
	if n.PCHash == "" {
		// re-key: the record (and its memories and relationships) now lives under the ViceNet ID
		delete(npcs, oldKey)
		n.Key = newKey
		npcs[newKey] = n
		if ent != "" {
			byEntity[ent] = newKey
		}
	}
	if C().NewVoiceOnPersist {
		n.FirstVoice = "" // (2.0.76) the setting: a new voice (from their new bio) once they're persistent
	}
	key := n.Key
	npcMu.Unlock()
	if key != oldKey {
		rekeyMemories(oldKey, key)
		rekeyRelations(oldKey, key)
	}
	saveChainState()
	persistMu.Unlock()
	keepAlive(ent)
	logf("persistent NPC %s (%s): %s", vn, npcName(key), reason)
	docWrite("persist", vn+" "+reason)
	go func() {
		enrichPersona(key)
		emitEvent("npc_persisted", map[string]any{"vn_id": vn, "reason": reason}, ent, "player", EmitOpts{ShortLived: false, Text: npcName(key) + " is now a persistent character (" + reason + ")"})
		saveNPCStore()
		saveRelations()
	}()
	return vn, nil
}

func rekeyMemories(from, to string) {
	memMu.Lock()
	defer memMu.Unlock()
	if l, ok := memories[from]; ok {
		for _, m := range l {
			m.Actor = to
		}
		memories[to] = append(memories[to], l...)
		delete(memories, from)
		memDirty = true
	}
	if o, ok := pending[from]; ok {
		pending[to] = append(pending[to], o...)
		delete(pending, from)
	}
}

func rekeyRelations(from, to string) {
	relMu.Lock()
	defer relMu.Unlock()
	for k, r := range rels {
		if r.A != from && r.B != from {
			continue
		}
		delete(rels, k)
		if r.A == from {
			r.A = to
		}
		if r.B == from {
			r.B = to
		}
		nk, a, b := pairKey(r.A, r.B)
		r.A, r.B = a, b
		if old := rels[nk]; old != nil { // merge, never duplicate
			old.Familiarity += r.Familiarity
			old.Affinity = math.Max(-100, math.Min(100, old.Affinity+r.Affinity))
			old.Interactions += r.Interactions
			old.Contact = old.Contact || r.Contact
		} else {
			rels[nk] = r
		}
	}
}

// keepAlive stops the game despawning a persistent NPC (up to KeepAliveMax; the longest unseen is let go).
func keepAlive(ent string) {
	if ent == "" {
		return
	}
	sendCmd("ACT", "keep", ent, noID, "")
	max := C().KeepAliveMax
	if max <= 0 {
		return
	}
	var kept []NPC
	for _, n := range allNPCs() {
		if n.VNID != "" && n.ID != "" && !n.Despawned {
			kept = append(kept, n)
		}
	}
	if len(kept) <= max {
		return
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].LastSeen.Before(kept[j].LastSeen) })
	for _, n := range kept[:len(kept)-max] {
		if n.ID != ent && !n.Following && !isEmployee(n.Key) { // (2.1.61) employees are always kept
			sendCmd("ACT", "release", n.ID, noID, "")
		}
	}
}

// ---------------------------------------------------------------- look, name, date of birth, bio

var appearanceJSONRe = regexp.MustCompile(`(?s)\{.*\}`)

// describeAppearance: a close-up of the NPC from the latest screenshot, described by the vision role.
func describeAppearance(key string) Appearance {
	a := Appearance{Source: "model only"}
	n := npcSnapshot(key)
	s := currentWorld()
	if s == nil || !roleUsable("vision") {
		return a
	}
	p, ok := s.ped(n.ID)
	if !ok || p.SX == nil || p.SY == nil || *p.SX < 0.05 || *p.SX > 0.95 || *p.SY < 0.05 || *p.SY > 0.95 {
		return a // not on screen: the description waits for the next meeting (dashboard: Describe again)
	}
	img, err := captureGame()
	if err != nil {
		return a
	}
	crop := cropAround(img, *p.SX, *p.SY+0.18, s.distToPlayer(p))
	crop = downscale(crop, 640)
	var jb bytes.Buffer
	_ = jpeg.Encode(&jb, crop, &jpeg.Options{Quality: 85})
	portrait := filepath.Join(chainDir(), "portraits", strings.ReplaceAll(n.Key, ":", "_")+".jpg")
	if os.WriteFile(portrait, jb.Bytes(), 0o644) == nil {
		a.Portrait = filepath.Base(portrait)
	}
	out, err := chat("vision", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: renderPrompt("describe_person", map[string]any{"gender": map[bool]string{true: "man", false: "woman"}[n.Male]})},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jb.Bytes())}},
	}}}, n.Name)
	if err != nil {
		return a
	}
	var r struct {
		Description string `json:"description"`
		Age         int    `json:"apparent_age"`
		Build       string `json:"build"`
		Skin        string `json:"skin"`
		Hair        string `json:"hair"`
		Face        string `json:"face"`
		Tattoos     string `json:"tattoos"`
		Clothing    string `json:"clothing"`
		Accessories string `json:"accessories"`
		Heritage    string `json:"apparent_heritage"`
	}
	if m := appearanceJSONRe.FindString(out); m != "" && json.Unmarshal([]byte(m), &r) == nil && r.Description != "" {
		return Appearance{Description: r.Description, ApparentAge: r.Age, Build: r.Build, Skin: r.Skin, Hair: r.Hair, Face: r.Face,
			Tattoos: r.Tattoos, Clothing: r.Clothing, Accessories: r.Accessories, Heritage: r.Heritage, Portrait: a.Portrait, Source: "vision"}
	}
	desc := strings.TrimSpace(stripThinking(out))
	if visionRefusalRe.MatchString(desc) { // (2.0.64) "I cannot fulfill this request..." isn't how someone looks
		a.Source = "model only (vision refused)"
		return a
	}
	return Appearance{Description: desc, Portrait: a.Portrait, Source: "vision"}
}

var visionRefusalRe = regexp.MustCompile(`(?i)^\s*(i cannot|i can't|i can not|i'm unable|i am unable|sorry|i'm sorry|unable to)\b`)

func cropAround(img image.Image, sx, sy, dist float64) image.Image {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	// a person ~1.8 m tall: about h * 1.3/dist pixels; frame them head to knees
	ch := math.Min(h, math.Max(h*0.18, h*1.5/math.Max(dist, 1)))
	cw := ch * 0.8
	cx, cy := sx*w, sy*h
	r := image.Rect(int(cx-cw/2), int(cy-ch/2), int(cx+cw/2), int(cy+ch/2)).Intersect(b)
	if si, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok && !r.Empty() {
		return si.SubImage(r)
	}
	return img
}

type nameOut struct {
	First    string `json:"first"`
	Middle   string `json:"middle"`
	Last     string `json:"last"`
	Nickname string `json:"nickname"`
}

func takenNames() map[string]bool {
	t := map[string]bool{}
	for _, n := range allNPCs() {
		if n.VNID != "" {
			t[strings.ToLower(n.Name)] = true
		}
	}
	return t
}

// enrichPersona: look -> name (Meta role) -> date of birth -> bio, for a freshly persisted NPC.
func enrichPersona(key string) {
	ap := describeAppearance(key)
	n := npcSnapshot(key)
	s := currentWorld()
	year := 2026
	if s != nil && s.Clock.Yr > 1900 {
		year = s.Clock.Yr
	}
	age := n.Age
	if ap.ApparentAge >= 16 && ap.ApparentAge <= 95 {
		age = ap.ApparentAge
	}
	if a := clampAge(n, age); a > 0 {
		age = a // the model's age band wins over a guess from a close-up
	}
	name := n.Name
	var no nameOut
	if roleUsable("meta") && (n.GameName == "" || n.KeepFirst) { // (2.0.13) the game named them: no new name; (2.1.6) unless they were given a first name
		taken := takenNames()
		for try := 0; try < 3; try++ {
			out, err := chatMin(charRole(), []Msg{{Role: "user", Content: renderPrompt("persona_name", map[string]any{
				"gender": map[bool]string{true: "man", false: "woman"}[n.Male], "age": age, "appearance": ap, "occupation": n.Occupation,
				"group": n.Group, "location": n.MetAt, "taken": keysOf(taken), "label": n.GameLabel, "model_truth": modelTruth(n),
				"first": func() string {
					if n.Spoken > 0 || n.KeepFirst {
						return n.First
					}
					return ""
				}(), "middle_rule": middleNameRule(),
			})}}, n.Name, 300)
			if err != nil {
				break
			}
			if m := appearanceJSONRe.FindString(out); m != "" && json.Unmarshal([]byte(m), &no) == nil && no.First != "" {
				full := strings.Join(strings.Fields(no.First+" "+no.Middle+" "+no.Last), " ")
				if !taken[strings.ToLower(full)] {
					name = full
					break
				}
			}
		}
	}
	dob := time.Date(year-age, time.Month(1+rand.Intn(12)), 1+rand.Intn(28), 0, 0, 0, 0, time.UTC)
	withNPC(key, func(x *NPC) {
		x.Name, x.Nickname, x.Age, x.DOB, x.Appearance = name, no.Nickname, age, dob.Format("2006-01-02"), ap
		if x.GameName != "" && !x.KeepFirst {
			x.Name = x.GameName
			name = x.GameName
		} else if x.Last != "" && x.First != "" {
			applyName(x) // (2.0.53) already has a full name: kept (Marisol Alvarez → Carmen Vega → Whitaker → Ruiz)
			name = x.Name
		} else if no.First != "" {
			keep := x.First
			x.First, x.Middle, x.Last = cleanNamePart(no.First), cleanNamePart(no.Middle), cleanNamePart(no.Last)
			if x.KeepFirst && keep != "" {
				x.First = keep // (2.0.9) the name they were brought in by stays, whatever the model picked
			}
			applyName(x)
			name = x.Name
		} else if x.KeepFirst {
			name = x.Name
		}
	})
	extra := fmt.Sprintf("Name: %s. Born %s (age %d). Appearance: %s", name, dob.Format("January 2, 2006"), age, appearanceText(ap))
	// (2.2.38) becoming persistent never rewrites who they are: a bio they already have is kept (only the name,
	// birth date and looks fill in); one is written only if they had none
	var b *Bio
	if cur := npcSnapshot(key); cur.Bio != nil {
		bb := *cur.Bio
		b = &bb
	} else {
		var err error
		b, err = generateBio(key, extra)
		if err != nil || b == nil {
			b = &Bio{Source: "persist", Generated: time.Now()}
		}
	}
	b.FullName, b.DateOfBirth, b.Looks, b.Tattoos, b.Clothing = name, dob.Format("2006-01-02"), ap.Description, ap.Tattoos, ap.Clothing
	withNPC(key, func(x *NPC) { x.Bio = b })
	// (2.0.64) the "Shared their number" card only for someone who really gave you their number (it came up for
	// everyone made persistent: friends of friends, followers, people who know someone you know)
	if hasContact(key) {
		uiCard(key, name, "Shared their number. Text them from the ViceNet app on your phone.")
	}
	publish("persist", name, fmt.Sprintf("%s is persistent: %s, born %s. %s", name, n.VNID, dob.Format("Jan 2 2006"), appearanceText(ap)), nil)
}

func keysOf(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func appearanceText(a Appearance) string {
	var p []string
	add := func(l, v string) {
		if v = strings.TrimSpace(v); v != "" && !strings.EqualFold(v, "none") {
			p = append(p, l+v)
		}
	}
	add("", a.Description)
	add("Tattoos: ", a.Tattoos)
	add("Wearing: ", a.Clothing)
	add("Accessories: ", a.Accessories)
	if len(p) == 0 {
		return "not seen up close yet"
	}
	return strings.Join(p, ". ")
}

// ---------------------------------------------------------------- recall / respawn

type RecallResult struct {
	VNID    string `json:"vn_id"`
	Entity  string `json:"entity"`
	How     string `json:"how"` // nearby | moved | respawned
	Message string `json:"message"`
}

// recallPersona brings a persistent NPC to the player: if the game still has them they walk over (or are
// placed nearby, out of sight, when far); if the game confirms they're gone, the same model is spawned and
// linked to the same record.
func recallPersona(vn string, walkUp bool) (RecallResult, error) {
	// Asked from the dashboard while the game is in the background (or paused): the game isn't running its
	// scripts, so nothing can be checked or spawned now. It happens as soon as you're back in the game.
	if !gameActive() {
		n, ok := personaByID(vn)
		if !ok {
			return RecallResult{}, errors.New("no persistent NPC " + vn)
		}
		go func() {
			for t0 := time.Now(); !gameActive(); time.Sleep(500 * time.Millisecond) {
				if time.Since(t0) > 15*time.Minute {
					return
				}
			}
			time.Sleep(1500 * time.Millisecond)
			if r, err := recallPersonaNow(vn, walkUp); err != nil {
				notify("Couldn't bring " + n.Name + ": " + err.Error())
			} else {
				notify(r.Message)
			}
		}()
		return RecallResult{VNID: vn, How: "queued", Message: n.Name + " will be brought to you as soon as you're back in the game"}, nil
	}
	return recallPersonaNow(vn, walkUp)
}

// recallLocks (2.2.4): one recall per person at a time. Two callers at once (the after-load restore, a dropped
// companion, the dashboard) each found them gone and each spawned one: "Brianna Butler is back" twice at
// 05:38:18, two of her in the game. The second now waits, and finds the first one's ped.
var recallLocks sync.Map // vn -> *sync.Mutex

func recallPersonaNow(vn string, walkUp bool) (RecallResult, error) {
	mu, _ := recallLocks.LoadOrStore(vn, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	n, ok := personaByID(vn)
	if !ok {
		return RecallResult{}, errors.New("no persistent NPC " + vn)
	}
	if n.Deceased {
		return RecallResult{}, errors.New(n.Name + " is dead")
	}
	s := currentWorld()
	if s == nil {
		return RecallResult{}, errors.New("the game isn't connected")
	}
	res := RecallResult{VNID: vn}
	behind := func(d float64) (float64, float64, float64) {
		h := s.Player.H * math.Pi / 180
		return s.Player.X + math.Sin(h)*d, s.Player.Y - math.Cos(h)*d, s.Player.Z
	}
	if n.ID != "" {
		req, ch := newReq()
		sendCmd("EXISTS", req, n.ID)
		b, err := awaitReply(req, ch, 3*time.Second)
		if err != nil {
			return res, err
		}
		var ex struct {
			Exists bool   `json:"exists"`
			MK     string `json:"mk"`
		}
		_ = json.Unmarshal(b, &ex)
		// the handle may now belong to someone else (the NPC despawned and the game reused it)
		same := ex.MK == "" || n.ModelKey == "" || strings.EqualFold(strings.TrimLeft(ex.MK, "0"), strings.TrimLeft(n.ModelKey, "0"))
		if ex.Exists && !same {
			docWrite("persist", fmt.Sprintf("%s: entity %s is another ped now (model %s, not %s): respawning", n.Name, n.ID, ex.MK, n.ModelKey))
		}
		if ex.Exists && same {
			res.Entity, res.How = n.ID, "nearby"
			if p, ok := s.ped(n.ID); !ok || s.distToPlayer(p) > 60 {
				x, y, z := behind(18)
				placePed(n.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
				res.How = "moved"
			}
			if walkUp {
				sendCmd("ACT", "approach", n.ID, noID, "")
			}
			res.Message = n.Name + " is on the way"
			return res, nil
		}
	}
	// (1.27) the same person under another entity (their first name and look, or linked to their record): them
	if id, ok := inWorld(s, n); ok && id != n.ID {
		linkEntity(n.Key, id)
		res.Entity, res.How = id, "nearby"
		if walkUp {
			sendCmd("ACT", "approach", id, noID, "")
		}
		res.Message = n.Name + " is on the way"
		return res, nil
	}
	// gone: confirmed by the game (or never had an entity this session)
	if n.ModelKey == "" || strings.Trim(n.ModelKey, "0") == "" {
		return res, errors.New(n.Name + " can't be respawned: their model wasn't recorded")
	}
	// (1.19) spawned for real (ViceHook's spawner in ViceNet.asi): close behind the player (far spawns out of view
	// can be culled at once); if the new ped doesn't show in the game's ped list, one more try a bit closer. If
	// spawning fails, an ambient ped of the same model nearby takes over (1.14).
	var sp struct {
		OK  bool   `json:"ok"`
		ID  string `json:"id"`
		Why string `json:"why"`
	}
	spawnErr := error(nil)
	for try, d := range []float64{9, 5} {
		x, y, z := behind(d)
		id, err := spawnPersonAt(n, x, y, z, s.Player.H)
		if err != nil {
			spawnErr = err
			break
		}
		sp.OK, sp.ID = true, id
		seen := false
		for t0 := time.Now(); time.Since(t0) < 2500*time.Millisecond && !seen; time.Sleep(250 * time.Millisecond) {
			if w := currentWorld(); w != nil {
				_, seen = w.ped(sp.ID)
			}
		}
		if seen || try == 1 {
			break
		}
		docWrite("persist", n.Name+": the spawned ped didn't show up, spawning again closer")
	}
	if !sp.OK {
		docWrite("persist", fmt.Sprintf("%s: spawn failed (%v): a same-model ped nearby, if any", n.Name, spawnErr))
		// 1.14: an ambient ped of the same model nearby takes over (same look, and a ped the game made itself is
		// always fully dressed and visible); only when there's none is a new one spawned.
		if w := currentWorld(); w != nil {
			taken := map[string]bool{}
			for _, o := range personas() {
				if o.ID != "" {
					taken[o.ID] = true
				}
			}
			best, bestD := Ped{}, 1e9
			for _, p := range w.Peds {
				if p.Dead || !p.Human || p.Prot || p.PC != 0 || p.Follower || p.Guard || taken[p.ID] || p.Veh {
					continue
				}
				if !strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) {
					continue
				}
				if d := w.distToPlayer(p); d < bestD && d < 150 {
					best, bestD = p, d
				}
			}
			if best.ID != "" {
				linkEntity(n.Key, best.ID)
				keepAlive(best.ID)
				if bestD > 40 {
					x, y, z := behind(14)
					placePed(best.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
				}
				if walkUp {
					sendCmd("ACT", "approach", best.ID, noID, "")
				}
				res.Entity, res.How = best.ID, "recast"
				res.Message = n.Name + " is on the way"
				withNPC(n.Key, func(x *NPC) { x.Despawned = false })
				docWrite("persist", fmt.Sprintf("%s: an ambient ped of the same model (%s) took their place", n.Name, best.ID))
				return res, nil
			}
		}
		return res, errors.New("spawn failed: " + fmt.Sprint(spawnErr) + "; and nobody of the same look is nearby to play them")
	}
	linkEntity(n.Key, sp.ID)
	keepAlive(sp.ID)
	if walkUp {
		sendCmd("ACT", "approach", sp.ID, noID, "")
	}
	res.Entity, res.How = sp.ID, "respawned"
	res.Message = n.Name + " was respawned (same model; the game may dress them differently than before)"
	withNPC(n.Key, func(x *NPC) { x.Respawns++; x.Despawned = false })
	emitEvent("npc_respawned", map[string]any{"vn_id": vn}, sp.ID, "player", EmitOpts{Text: n.Name + " is back"})
	return res, nil
}

// linkEntity: a (re)spawned ped is that persistent NPC from now on.
func linkEntity(key, ent string) {
	npcMu.Lock()
	defer npcMu.Unlock()
	n := npcs[key]
	if n == nil {
		return
	}
	if n.ID != "" && byEntity[n.ID] == key {
		delete(byEntity, n.ID)
	}
	// that entity may have had a throwaway ambient record: drop it (never two records for one ped)
	if old, ok := byEntity[ent]; ok && old != key {
		if o := npcs[old]; o != nil && o.VNID == "" {
			delete(npcs, old)
		}
	}
	n.ID = ent
	byEntity[ent] = key
}

func personaByID(vn string) (NPC, bool) {
	for _, n := range allNPCs() {
		if n.VNID == vn {
			return n, true
		}
	}
	return NPC{}, false
}

// personas: the persistent NPCs who are alive (the dead are only in personasAll: dashboard, archived chats).
func personas() []NPC {
	var out []NPC
	for _, n := range allNPCs() {
		if n.VNID != "" && !n.Deceased {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].VNID < out[j].VNID })
	return out
}

// personasAll (2.0.5): the persistent NPCs, the dead included.
func personasAll() []NPC {
	var out []NPC
	for _, n := range allNPCs() {
		if n.VNID != "" {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].VNID < out[j].VNID })
	return out
}

// watchPersonas marks persistent NPCs as despawned when their entity is gone (checked with the game).
func watchPersonas() {
	t := time.NewTicker(15 * time.Second)
	for range t.C {
		s := currentWorld()
		if s == nil || !isConnected() {
			continue
		}
		for _, n := range personas() {
			if n.ID == "" || n.Despawned {
				continue
			}
			if _, ok := s.ped(n.ID); ok {
				continue
			}
			req, ch := newReq()
			sendCmd("EXISTS", req, n.ID)
			b, err := awaitReply(req, ch, 3*time.Second)
			if err != nil {
				continue
			}
			var ex struct {
				Exists bool `json:"exists"`
			}
			_ = json.Unmarshal(b, &ex)
			if !ex.Exists {
				withNPC(n.Key, func(x *NPC) { x.Despawned = true })
				logf("persistent NPC %s (%s) despawned", n.VNID, n.Name)
			}
		}
	}
}
