package main

import (
	crand "crypto/rand"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// NPC is ViceNet's record of one character.
//
// Identity: GTA VI has no FormIDs. Named ("persistent") characters have a character hash
// (_GET_PERSCHAR_INDEX_FROM_PED_INDEX -> VI_GET_PERSCHAR_CHARACTER_HASH, the same for that character
// every time they spawn): their record key is "pc:<hash>" and their bio and memories persist across
// sessions. Ambient peds only have a temporary entity reference; their record lives as long as the ped
// does (ViceNet keeps the ones you talk to from despawning while you're around).
type NPC struct {
	Key             string            `json:"key"`
	UUID            string            `json:"uuid"` // ViceNet's own id for this person (dashboard URL /#npc/<uuid>); never reused
	ID              string            `json:"id"`   // current entity reference
	Persistent      bool              `json:"persistent"`
	PCHash          string            `json:"pc_hash,omitempty"`
	Name            string            `json:"name"`
	Male            bool              `json:"male"`
	Age             int               `json:"age"`
	Traits          []string          `json:"traits"`
	Occupation      string            `json:"occupation"`
	Model           int64             `json:"model"`
	GameVoice       int64             `json:"game_voice"`
	GameBank        uint32            `json:"game_bank,omitempty"`  // (2.1.65) the game voice bank they speak with (learned from their lines)
	BankVotes       map[string]int    `json:"bank_votes,omitempty"` // (2.1.65) each voice heard from them, and how often
	Group           string            `json:"group"`
	Police          bool              `json:"police"`
	FirstSeen       time.Time         `json:"first_seen"`
	LastSeen        time.Time         `json:"last_seen"`
	LastTalk        time.Time         `json:"last_talk"`
	Following       bool              `json:"following"`
	Guard           bool              `json:"guard"`
	Mood            string            `json:"mood"`
	GameMood        string            `json:"game_mood,omitempty"`     // (2.1.95) from what's happening to them in the game right now
	GameMoodWhy     string            `json:"game_mood_why,omitempty"` // and why
	History         []Line            `json:"history"`
	Memories        []string          `json:"memories"`
	Summarized      int               `json:"summarized"`          // history lines already turned into memories
	Items           []string          `json:"items"`               // ViceNet's inventory for them (the game's isn't readable per NPC)
	Bucked          int               `json:"bucked"`              // money the player sent them via BuckMe (ViceNet ledger)
	CashBase        *int64            `json:"cash_base,omitempty"` // what they started out with; Bucked is what came and went since
	Bio             *Bio              `json:"bio,omitempty"`
	Quick           *QuickBio         `json:"quick_bio,omitempty"` // 1.15: the Meta role's short sketch (quickbio.go)
	Car             *Car              `json:"car,omitempty"`       // 1.16.2: their own car (cars.go)
	CarEnt          string            `json:"car_ent,omitempty"`   // 2.0.2: the game entity of their car once it was spawned or tagged as theirs
	CarEntAt        time.Time         `json:"car_ent_at,omitempty"`
	ScooterAt       time.Time         `json:"scooter_at,omitempty"` // (2.1.50) when Scooter Bros last dropped their car off
	Deceased        bool              `json:"deceased,omitempty"`   // 2.0.5: died for good (persist after death)
	DiedAt          time.Time         `json:"died_at,omitempty"`
	DiedHow         string            `json:"died_how,omitempty"`
	KnownDeaths     []string          `json:"known_deaths,omitempty"`        // 2.1.40: people they know are dead ("Name: how, when"), always in their prompt
	KeepAfterDeath  *bool             `json:"persist_after_death,omitempty"` // 2.0.5: per NPC; nil = the setting
	HomeOrig        *Address          `json:"home_orig,omitempty"`           // 2.1.59: their home before the player set a new one
	WorkOrig        []ScheduleItem    `json:"work_orig,omitempty"`           // 2.1.59: their schedule before the player set a new workplace
	WorkSet         bool              `json:"work_set,omitempty"`
	Thoughts        []Thought         `json:"thoughts,omitempty"` // 1.17: their inner thoughts, newest last (thoughts.go)
	First           string            `json:"first,omitempty"`    // 1.18: name parts (names.go); Name is First until they've said 2 lines
	Middle          string            `json:"middle,omitempty"`
	Last            string            `json:"last,omitempty"`
	Spoken          int               `json:"spoken,omitempty"`         // lines they've said
	PlayerSaid      []string          `json:"player_said,omitempty"`    // 2.0.16: what the player told them about themselves
	AskedPlayer     []string          `json:"asked_player,omitempty"`   // 2.0.16: questions they asked the player
	Quirk           string            `json:"quirk,omitempty"`          // 2.0.15: their own specific kind of crazy (quirks.go)
	TraitsByHand    bool              `json:"traits_by_hand,omitempty"` // 2.0.14: set on the dashboard: no ped-type bounds
	Meta            map[string]any    `json:"meta,omitempty"`           // 2.0.13: plugin fields ("drunk.drunkness"), metadata.go
	MetaBy          map[string]string `json:"meta_by,omitempty"`        // (2.1.28) who set each field: the mod's name and when
	FirstNoted      bool              `json:"first_noted,omitempty"`    // 2.0.13: what they were doing / where, first time seen (social.go)
	FirstDoing      string            `json:"first_doing,omitempty"`
	FirstPlace      string            `json:"first_place,omitempty"`
	FirstSocial     int               `json:"first_social,omitempty"`
	WorkSpot        [2]float64        `json:"work_spot,omitempty"`         // 2.0.13: where they stood working when their usual day was written
	GameName        string            `json:"game_name,omitempty"`         // 2.0.13: the name the game's model gives them (cs_jada_watts: Jada Watts)
	GameNameChecked bool              `json:"game_name_checked,omitempty"` // the model was checked for a name
	KeepFirst       bool              `json:"keep_first,omitempty"`        // 2.0.9: their first name was given (a friend "Lainy"): naming keeps it
	Captive         bool              `json:"captive,omitempty"`           // 2.0.31: made to follow the player at gunpoint
	Waiting         bool              `json:"waiting,omitempty"`           // 1.19: a follower/bodyguard told to wait here
	Diary           []DiaryEntry      `json:"diary,omitempty"`             // 1.23: their own diary (diaries.go)
	DiaryUpTo       int64             `json:"diary_upto,omitempty"`        // (2.2.38) the last memory id a diary entry has covered
	Phone           string            `json:"phone,omitempty"`             // 1.23: their phone number, "(305) 555-0134"
	Numbers         []string          `json:"numbers,omitempty"`           // 1.23: keys of people whose number they have
	TraitVals       map[string]int    `json:"trait_values,omitempty"`      // 1.25: -100..100 per trait (traits.go)
	Nicknames       map[string]Nick   `json:"nicknames,omitempty"`         // 1.25: what they call people (key or "player")
	DetourUntil     time.Time         `json:"-"`                           // 1.22: off doing a LocalInteraction until then
	// v1.3 persistent NPCs (persist.go)
	VNID          string     `json:"vn_id,omitempty"` // ViceNet ID in this save chain
	PersistedAt   time.Time  `json:"persisted_at,omitempty"`
	PersistReason string     `json:"persist_reason,omitempty"`
	PrevName      string     `json:"prev_name,omitempty"`
	GameLabel     string     `json:"game_label,omitempty"` // the game's generic label: Local, Police Officer...
	Nickname      string     `json:"nickname,omitempty"`
	DOB           string     `json:"dob,omitempty"` // YYYY-MM-DD
	Appearance    Appearance `json:"appearance"`
	ModelKey      string     `json:"model_key,omitempty"`    // 64-bit model key (hex) for respawning
	Outfit        string     `json:"outfit,omitempty"`       // (2.0.67) the 12-byte outfit key (hex) they were seen in: the same look when respawned
	OutfitMK      string     `json:"outfit_mk,omitempty"`    // the model it was read on
	DynamicBio    *bool      `json:"dynamic_bio,omitempty"`  // (2.1.74) their bio rewritten once per in-game day (nil: the old all-companions switch)
	KeptClothes   []string   `json:"kept_clothes,omitempty"` // (2.1.74) the pieces a companion keeps on (16 hex each)
	// (2.2.38) the outfit set for them on the dashboard ("permanent"): put back on them after a respawn or a
	// restart, companion or not; the last few changes (revisions) and the last outfit verified with their whole
	// face and hair on (last known good)
	PersonalClothes []string       `json:"personal_clothes,omitempty"`
	LastGoodClothes []string       `json:"last_good_clothes,omitempty"`
	OutfitRevs      []OutfitRev    `json:"outfit_revs,omitempty"`
	DressBreaks     bool           `json:"dress_breaks_body,omitempty"` // (2.2.28) putting clothes on them takes part of their face or hair off: no automatic dressing
	OrigClothes     []string       `json:"orig_clothes,omitempty"`      // (2.1.74) what they first had on, when ViceNet read it
	OrigBody        []string       `json:"orig_body,omitempty"`         // (2.1.85) their own body items (face, head, hair, hands, skin) the first clean time they were read
	FaceClash       []string       `json:"face_clash,omitempty"`        // (2.2.4) clothing kits the game won't keep on together with their own face and hair (8 hex)
	SchedOverride   *SchedOverride `json:"sched_override,omitempty"`    // (2.2.2) their day on hold (a visit at home...), from the API
	CompSince       time.Time      `json:"comp_since,omitempty"`        // (2.1.90) with the player since (game time)
	CompSinceReal   time.Time      `json:"comp_since_real,omitempty"`
	Together        []Line         `json:"together,omitempty"`    // (2.1.90) notable things that happened with the player around (game time)
	OutfitDesc      string         `json:"outfit_desc,omitempty"` // (2.0.68) what that outfit is (garments and colours), from the Vision model
	FirstVoice      string         `json:"first_voice,omitempty"` // (2.0.76) "engine|voice": the voice they were first heard in, kept from then on
	OutfitDescAt    time.Time      `json:"outfit_desc_at,omitempty"`
	LastPos         [3]float64     `json:"last_pos"`
	MetAt           string         `json:"met_at,omitempty"`
	Despawned       bool           `json:"despawned,omitempty"`
	Respawns        int            `json:"respawns,omitempty"`
	// 1.14: what kind of ped the game made them
	ModelName string `json:"model_name,omitempty"` // the game's model name (from its 64-bit model key), e.g. a_m_m_aa_corporate_formal_mixed_high_00
	PedType   string `json:"ped_type,omitempty"`
	OccFitted bool   `json:"occ_fitted,omitempty"` // 1.15.2: the guessed job was picked from the ped model   // readable: ambient civilian, male, middle-aged, corporate, wealth high
	PopType   int    `json:"pop_type,omitempty"`   // the game's population type (ambient, scenario, mission...)
	KnowsName bool   `json:"knows_name,omitempty"` // 1.15: has heard the player's name (namesknown.go)
}

type Line struct {
	Time    time.Time `json:"time"`
	Speaker string    `json:"speaker"`
	Text    string    `json:"text"`
}

var (
	npcSaverOnce sync.Once
	npcMu        sync.Mutex
	npcs         = map[string]*NPC{}   // by key
	byEntity     = map[string]string{} // entity reference -> key
)

func seeded(id string, salt string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(id + salt))
	return h.Sum32()
}

func keyFor(p Ped) string {
	if p.PC != 0 {
		return fmt.Sprintf("pc:%08X", uint32(p.PC))
	}
	return p.ID
}

func observeNPCs(s *Snapshot) {
	npcMu.Lock()
	defer npcMu.Unlock()
	now := time.Now()
	for _, p := range s.Peds {
		if !p.Human {
			continue
		}
		k := keyFor(p)
		// a persistent NPC (ViceNet ID) keeps its record for as long as it is this ped
		// (2.1.10) any persistent record, not only "vn:" keys: Wanda Washington's record is keyed "pc:0C895C75"
		// (the game's own character id of the ped she was first met as), so the ped spawned to play her was
		// never recognised as her and got a random record of its own ("Carly Fletcher")
		if vk, ok := byEntity[p.ID]; ok && (strings.HasPrefix(vk, "vn:") || strings.HasPrefix(vk, "pc:")) {
			// (2.1.7) sameModel: the key compared without case or leading zeros. A persistent person spawned for a
			// visit, whose model key was stored in lower case, wasn't recognised when they walked into view: they
			// got a second, random record ("Isabel") on the same ped as the person they were (Wanda Washington)
			if v := npcs[vk]; v != nil && v.ID == p.ID && sameModel(v.ModelKey, p.MK) {
				k = vk
			}
		}
		n := npcs[k]
		// GTA reuses entity references after a ped despawns: a different model is a different person.
		if n != nil && !n.Persistent && (n.Model != p.Model || n.Male != p.Male) {
			n = nil
		}
		if n == nil {
			n = newNPC(p)
			npcs[k] = n
		}
		if old, ok := byEntity[p.ID]; ok && old != k {
			if o := npcs[old]; o != nil && !o.Persistent {
				delete(npcs, old) // that entity reference belongs to someone else now
			}
		}
		byEntity[p.ID] = k
		n.ID = p.ID
		n.LastSeen = now
		if n.VNID != "" {
			n.Despawned = false
			n.LastPos = [3]float64{p.X, p.Y, p.Z}
			if n.ModelKey == "" {
				n.ModelKey = p.MK
			}
		}
		// 1.14: the game's "voice" value (GET_AMBIENT_VOICE_NAME_HASH) isn't an id in this build: it changes from
		// one read to the next for the same person (it looks like a memory address). An NPC's voice id is ViceNet's
		// own and never changes: it comes from their UUID (their recordings and clone belong to them).
		ensureIdentity(n)
		if p.MK != "" && n.ModelKey == "" {
			n.ModelKey = p.MK
		}
		if n.ModelName == "" && p.MK != "" {
			n.ModelName = modelNameFor(p.MK)
		}
		if p.Pop != 0 {
			n.PopType = p.Pop
		}
		if t := pedTypeText(n.ModelName, n.Male, n.Group, n.PopType); t != "" {
			n.PedType = t
		}
		if p.Grp != 0 {
			n.Group = groupName(uint32(p.Grp))
			n.Police = isCopGroup(p.Grp)
		}
		checkGameName(n)
		noteFirstSeen(n, p)
		fitToModel(n) // (2.0.13) after the group: OLDER_POP etc. set the age band when the model doesn't
		n.Following = p.Follower
		n.Guard = p.Guard
		if n.Following || n.Guard {
			noteCompanion(n) // (2.1.90) with the player since
		}
	}
}

func newNPC(p Ped) *NPC {
	k := keyFor(p)
	r := seeded(k, fmt.Sprint(p.Model))
	n := &NPC{
		Key:        k,
		ID:         p.ID,
		Persistent: p.PC != 0,
		Male:       p.Male,
		First:      pickFirstName(r, p.Male, p.X, p.Y, groupName(uint32(p.Grp))), // 1.21: by likely background
		Last:       pickLastName(r, p.X, p.Y, groupName(uint32(p.Grp))),          // (2.1.50) fits their background; the quick bio can still change it
		Age:        19 + int((r>>16)%50),
		Occupation: occupations[(r>>4)%uint32(len(occupations))],
		Model:      p.Model,
		FirstSeen:  time.Now(),
		Mood:       "neutral",
		Police:     isCopGroup(p.Grp),
		Group:      groupName(uint32(p.Grp)),
	}
	ensureIdentity(n)
	n.Name = n.First
	if p.PC != 0 {
		n.PCHash = fmt.Sprintf("%08X", uint32(p.PC))
		if name := knownCharacter(uint32(p.PC)); name != "" {
			n.Name = name
		}
	}
	if n.Police {
		n.Occupation = "Vice City police officer (VCPD), on duty"
	}
	t1 := traits[(r>>12)%uint32(len(traits))]
	t2 := traits[(r>>20)%uint32(len(traits))]
	n.Traits = []string{t1}
	if t2 != t1 {
		n.Traits = append(n.Traits, t2)
	}
	n.Items = startingItems(k, n)
	return n
}

// lookup resolves an entity reference (or a key) to its record. Caller holds npcMu.
func lookup(id string) *NPC {
	if k, ok := byEntity[id]; ok {
		if n := npcs[k]; n != nil {
			return n
		}
	}
	if n := npcs[id]; n != nil {
		return n
	}
	if len(id) == 36 && strings.Count(id, "-") == 4 {
		for _, n := range npcs {
			if n.UUID == id {
				return n
			}
		}
	}
	return nil
}

func getNPC(id string) *NPC {
	npcMu.Lock()
	defer npcMu.Unlock()
	n := lookup(id)
	if n == nil {
		if s := currentWorld(); s != nil {
			if p, ok := s.ped(id); ok {
				n = newNPC(p)
				npcs[n.Key] = n
				byEntity[id] = n.Key
			}
		}
	}
	return n
}

func npcName(id string) string {
	if id == "" || id == noID || id == "player" {
		return playerName()
	}
	if n := getNPC(id); n != nil {
		return n.Name
	}
	return "someone"
}

func withNPC(id string, f func(n *NPC)) {
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := lookup(id); n != nil {
		f(n)
	}
}

func addHistory(id, speaker, text string) {
	if speaker != playerName() && speaker != "player" && speaker != "" && isCompanionNPC(npcSnapshot(id)) {
		countDriveNag(id, text) // (2.0.83)
	}
	withNPC(id, func(n *NPC) {
		n.History = append(n.History, Line{Time: time.Now(), Speaker: speaker, Text: text})
		n.LastTalk = time.Now()
		if len(n.History) > 60 {
			cut := len(n.History) - 60
			n.History = n.History[cut:]
			n.Summarized -= cut
			if n.Summarized < 0 {
				n.Summarized = 0
			}
		}
	})
}

func addMemory(id, text string) {
	withNPC(id, func(n *NPC) {
		n.Memories = append(n.Memories, time.Now().Format("Jan 2 15:04")+": "+text)
		if len(n.Memories) > 60 {
			n.Memories = n.Memories[len(n.Memories)-60:]
		}
	})
}

var (
	followMu      sync.Mutex
	followChanged = map[string]time.Time{}
)

// (2.0.4) dismissals: when someone was told to stop following, so nothing started earlier (an errand that
// ends, a fetch) puts them back on your tail.
var dismissedAt sync.Map

func markDismissed(id string) {
	dismissedAt.Store(id, time.Now())
	if k := npcSnapshot(id).Key; k != "" {
		dismissedAt.Store(k, time.Now())
	}
}

func dismissedSince(id string, t time.Time) bool {
	if v, ok := dismissedAt.Load(id); ok && v.(time.Time).After(t) {
		return true
	}
	if k := npcSnapshot(id).Key; k != "" {
		if v, ok := dismissedAt.Load(k); ok && v.(time.Time).After(t) {
			return true
		}
	}
	return false
}

func setFollowing(id string, on, guard bool) {
	guard = on && companionGuard() // (2.0.16) following means the companion script; (2.0.57) bodyguard or plain follow
	followMu.Lock()
	followChanged[id] = time.Now()
	followMu.Unlock()
	withNPC(id, func(n *NPC) {
		n.Following = on
		n.Guard = on && guard
		if !on {
			n.Waiting = false
			n.Captive = false                                       // (2.0.31) let go
			n.CompSince, n.CompSinceReal = time.Time{}, time.Time{} // (2.1.90) a new stretch next time
		} else {
			noteCompanion(n)
		}
	})
	go companionPackages(id, on, guard) // (1.26) following / bodyguarding are packages
	if on {
		go weaponCheck(id) // (2.0.53) their game inventory against the weapon on record
	}
	go func() {
		// (1.29) a follower becomes a persistent character, so they can come back after the game restarts
		if on {
			// after two minutes of following (a quick "follow me" / "never mind" stays ambient)
			time.Sleep(2 * time.Minute)
			if n := npcSnapshot(id); n.VNID == "" && (n.Following || n.Guard) {
				persistNPC(id, "has been following "+playerName())
			}
		}
		saveNPCStore()
	}()
	what := "stopped following " + playerName()
	if on && guard {
		what = "is now hanging out with " + playerName() // (2.1.44) not "became their bodyguard"
	} else if on {
		what = "started following " + playerName()
	}
	go emitEvent("follower_changed", map[string]any{"following": on, "bodyguard": on && guard}, id, "player",
		EmitOpts{Text: npcName(id) + " " + what, ShortLived: true, Importance: 3})
}

func npcSnapshot(id string) NPC {
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := lookup(id); n != nil {
		c := *n
		c.History = append([]Line(nil), n.History...)
		c.Memories = append([]string(nil), n.Memories...)
		c.Traits = append([]string(nil), n.Traits...)
		c.Items = append([]string(nil), n.Items...)
		if n.Bio != nil {
			b := *n.Bio
			c.Bio = &b
		}
		if n.Quick != nil {
			q := *n.Quick
			c.Quick = &q
		}
		return c
	}
	return NPC{ID: id, Name: "someone"}
}

func describePersona(n NPC) string {
	g := "man"
	if !n.Male {
		g = "woman"
	}
	if n.Bio != nil && n.Bio.Summary != "" {
		s := fmt.Sprintf("%s, a %s in Vice City. %s Traits: %s.", n.Name, g, n.Bio.Summary, traitsLens(n, 8))
		if _, ok := employeeByKey(n.Key); ok { // (2.1.64) memories too: they work for the player now
			s += " Their job now: " + occupationNow(n)
		}
		if sx := sexualNote(n); sx != "" {
			s += " " + sx // (2.0.80)
		}
		return s
	}
	who := fmt.Sprintf("%s, a %d-year-old %s from Vice City; %s; personality: %s", n.Name, n.Age, g, n.Occupation, strings.Join(n.Traits, ", "))
	if visitorKind(n) != "" {
		who = strings.Replace(who, "from Vice City", "visiting Vice City", 1)
	}
	if n.PedType != "" {
		who += " (the game made them: " + n.PedType + ")"
	}
	who += ". Traits: " + traitsLens(n, 8) + "."
	if sx := sexualNote(n); sx != "" {
		who += " " + sx // (2.0.80) for Game Master scenes and the like too
	}
	return who
}

func playerName() string {
	if n := strings.TrimSpace(C().PlayerName); n != "" {
		return n
	}
	if s := currentWorld(); s != nil {
		switch uint32(s.Player.PC) {
		case 0x072B3FF4:
			return "Jason"
		case 0xD058819F:
			return "Lucia"
		}
	}
	return "the player"
}

// knownCharacter: persistent characters ViceNet can name (from Kerosene's research: Jason, Lucia).
func knownCharacter(h uint32) string {
	switch h {
	case 0x072B3FF4:
		return "Jason Duval"
	case 0xD058819F:
		return "Lucia Caminos"
	}
	return ""
}

// The game voice decides the TTS voice: every ped with the same in-game voice gets the same TTS voice.
func voiceFor(n NPC) string {
	c := C()
	key := ""
	if n.GameVoice != 0 {
		key = fmt.Sprintf("%08X", uint32(n.GameVoice))
		cfgMu.RLock()
		v := cfg.VoiceOverrides[key]
		cfgMu.RUnlock()
		if v != "" && (c.TTSEngine != "gemini" || geminiVoiceOK(v)) {
			return v
		}
	} else {
		key = n.Key
	}
	if c.TTSEngine == "gemini" { // (2.0.49) Gemini's own voices (the other engines' voice lists don't apply)
		pool := geminiPool(n.Male)
		return pool[seeded(key, "voice")%uint32(len(pool))]
	}
	pool := c.MaleVoices
	if !n.Male {
		pool = c.FemaleVoices
	}
	if len(pool) == 0 {
		pool = defaultVoicePool(n.Male)
	}
	if len(pool) == 0 {
		return ""
	}
	return pool[seeded(key, "voice")%uint32(len(pool))]
}

type VoiceRow struct {
	Hash     string   `json:"hash"`
	Male     bool     `json:"male"`
	Peds     int      `json:"peds"`
	Names    []string `json:"names"`
	TTS      string   `json:"tts"`
	Override string   `json:"override"`
	Own      int      `json:"own"`
	// (2.1.15) when: the first time someone with this game voice was seen, the latest, and its first recording
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
	RecordedAt time.Time `json:"recorded_at"`
}

func voiceTable() []VoiceRow {
	npcMu.Lock()
	list := make([]NPC, 0, len(npcs))
	for _, n := range npcs {
		list = append(list, *n)
	}
	npcMu.Unlock()
	rows := map[string]*VoiceRow{}
	for _, n := range list {
		if n.GameVoice == 0 {
			continue
		}
		k := fmt.Sprintf("%08X", uint32(n.GameVoice))
		r := rows[k]
		if r == nil {
			cfgMu.RLock()
			ov := cfg.VoiceOverrides[k]
			cfgMu.RUnlock()
			r = &VoiceRow{Hash: k, Male: n.Male, TTS: voiceFor(n), Override: ov}
			rows[k] = r
		}
		if _, src := effectiveVoice(n); src != "stock" && src != "override" {
			r.Own++ // (1.21.1) speaks in a designed/cloned/matched voice, not this row's stock voice
		}
		r.Peds++
		if !n.FirstSeen.IsZero() && (r.FirstSeen.IsZero() || n.FirstSeen.Before(r.FirstSeen)) {
			r.FirstSeen = n.FirstSeen
		}
		if n.LastSeen.After(r.LastSeen) {
			r.LastSeen = n.LastSeen
		}
		if len(r.Names) < 4 {
			r.Names = append(r.Names, n.Name)
		}
	}
	out := []VoiceRow{}
	for _, r := range rows {
		_, r.RecordedAt, _ = fileTimes(sampleFiles(r.Hash))
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Peds > out[j].Peds })
	return out
}

// ensureIdentity: every NPC gets a UUID once (kept forever) and a voice id derived from it.
func ensureIdentity(n *NPC) {
	if n.UUID == "" {
		n.UUID = newUUID()
	}
	if v := voiceIDFor(n.UUID); n.GameVoice != v {
		n.GameVoice = v
	}
}

func newUUID() string {
	var b [16]byte
	_, _ = crand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// voiceIDFor: a stable 32-bit voice id from the UUID (never 0).
func voiceIDFor(uuid string) int64 {
	h := uint32(2166136261)
	for i := 0; i < len(uuid); i++ {
		h ^= uint32(uuid[i])
		h *= 16777619
	}
	if h == 0 {
		h = 1
	}
	return int64(h)
}

func allNPCs() []NPC {
	npcMu.Lock()
	defer npcMu.Unlock()
	out := make([]NPC, 0, len(npcs))
	for _, n := range npcs {
		out = append(out, *n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}

func npcStorePath() string { return filepath.Join(chainDir(), "npcs.json") }

func loadNPCStore() {
	if b, err := os.ReadFile(npcStorePath()); err == nil {
		var m map[string]*NPC
		if json.Unmarshal(b, &m) == nil {
			npcMu.Lock()
			for k, n := range m {
				if n.Key == "" {
					n.Key = k
				}
				if n.VNID != "" {
					// a new game session: last session's entity references mean nothing now
					n.ID, n.Despawned = "", true
				}
				ensureIdentity(n)
				repairFromBio(n)          // (2.0.53)
				namesFromPersistReason(n) // (2.1.5) who already knew the player's name before persistence stopped meaning it
				if n.First == "" {
					splitNameParts(n) // 1.18: older records
					applyName(n)
				}
				if n.ModelName != "" {
					enforceModelJob(n) // (2.0.25) saved with a job their model doesn't do: their schedule refits this session
				}
				npcs[n.Key] = n
				if n.ID != "" {
					byEntity[n.ID] = n.Key
				}
			}
			npcMu.Unlock()
		}
	}
	npcSaverOnce.Do(func() {
		go func() {
			for range time.Tick(time.Minute) {
				saveNPCStore()
				saveRelations()
			}
		}()
	})
}

func saveNPCStore() {
	npcMu.Lock()
	// Persistent characters are kept for good; ambient ones while seen in the last 2 hours.
	keep := map[string]*NPC{}
	for k, n := range npcs {
		if n.Persistent || time.Since(n.LastSeen) < 2*time.Hour {
			keep[k] = n
		} else {
			delete(byEntity, n.ID)
		}
	}
	npcs = keep
	b, err := json.Marshal(keep)
	npcMu.Unlock()
	if err == nil {
		tmp := npcStorePath() + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil {
			_ = os.Rename(tmp, npcStorePath())
		}
	}
}

// (2.1.12) cheap lookups for hot paths (audio callbacks 25 times a second, every AI call): no copy of the
// record (npcSnapshot copies its history and memories; allNPCs copies every record and sorts them).
func npcKeyFor(id string) string {
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := lookup(id); n != nil {
		return n.Key
	}
	return ""
}

func npcDeceased(id string) bool {
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := lookup(id); n != nil {
		return n.Deceased
	}
	return false
}

// npcsNamed: key and entity of every record with exactly this name.
func npcsNamed(name string) [][2]string {
	npcMu.Lock()
	defer npcMu.Unlock()
	var out [][2]string
	for _, n := range npcs {
		if n.Name == name {
			out = append(out, [2]string{firstNonEmpty(n.Key, n.ID), n.ID})
		}
	}
	return out
}
