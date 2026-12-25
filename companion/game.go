package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Ped struct {
	ID       string   `json:"id"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
	Z        float64  `json:"z"`
	H        float64  `json:"h"`
	Model    int64    `json:"model"`
	Male     bool     `json:"male"`
	Human    bool     `json:"human"`
	HP       int      `json:"hp"`
	Dead     bool     `json:"dead"`
	DS       int      `json:"ds,omitempty"` // 2.0.18: the game's death state (4 downed, 5 dying, 6 dead), only when hurt
	Down     bool     `json:"-"`            // 2.0.18: downed: knocked out, alive
	Veh      bool     `json:"veh"`
	Combat   bool     `json:"combat"`
	Flee     bool     `json:"flee"`
	Shoot    bool     `json:"shoot"`
	Sil      bool     `json:"sil,omitempty"` // (2.1.91) shooting a silenced gun
	Armed    bool     `json:"armed"`
	Ragdoll  bool     `json:"ragdoll"`
	Wr       bool     `json:"wr,omitempty"` // 2.1.38: on the ground writhing or crawling, hurt but conscious
	Dmg      bool     `json:"dmg"`
	Wrp      bool     `json:"wrp"` // (2.0.89) teleported by ViceNet in the last 8 s: knocks from that aren't damage
	Rel      int      `json:"rel"`
	Voice    int64    `json:"voice"`
	Grp      int64    `json:"grp"`      // relationship group hash (COP = 0xA49E591C)
	PC       int64    `json:"pc"`       // persistent character hash (named characters), 0 for ambient peds
	Scen     bool     `json:"scen"`     // using a scenario (emote)
	Cash     int64    `json:"cash"`     // carried cash (GET_PED_MONEY)
	Follower bool     `json:"follower"` // following the player (ViceNet companion)
	Guard    bool     `json:"guard"`    // bodyguard
	MK       string   `json:"mk"`       // 64-bit model key (hex): what a respawn needs
	Prot     bool     `json:"prot"`
	Cov      *int     `json:"cov"`            // (2.1.57) something overhead: 1 covered, 0 out in the open, nil unknown
	Int      *int64   `json:"int"`            // interior id (0 = outside, nil/-1 = unknown)         // story character or a mission's ped: ViceNet only talks, never tasks
	Open     *bool    `json:"open"`           // in a vehicle: window down / on a bike (they can hear the player)
	Sees     *bool    `json:"sees"`           // while the player sneaks: has them in sight (nil = not sneaking / too far)
	Tgt      string   `json:"tgt"`            // in a fight: who they fight ("player" or a ped id)
	Scnt     int64    `json:"scnt"`           // the scenario type they're using (hash), 0 = none
	Vs       float64  `json:"vs"`             // their vehicle's speed (m/s), close vehicles only
	Inpv     bool     `json:"inpv"`           // riding in the player's vehicle
	Bo       bool     `json:"bo"`             // their vehicle is doing a burnout
	Hn       bool     `json:"hn"`             // pressing the horn
	Vf       bool     `json:"vf"`             // their vehicle is on fire
	Vr       bool     `json:"vr"`             // their vehicle rolled over
	Vc       bool     `json:"vc"`             // their vehicle hit something
	Bike     bool     `json:"bike"`           // on a motorbike or bicycle
	Hitv     bool     `json:"hitv"`           // was hit by a vehicle
	Cow      bool     `json:"cow,omitempty"`  // (2.2.1) cowering (the game's own check), within 40 m
	Bn       int      `json:"bn,omitempty"`   // (2.2.1) the bone their last hit landed on (joaat of its name; hurt, within 40 m)
	Hr       *bool    `json:"hr,omitempty"`   // (2.2.4) the game says they can hear the player right now (within 40 m; nil = not read)
	Pop      int      `json:"pop"`            // the game's population type
	Vmk      string   `json:"vmk"`            // their vehicle's model key (close vehicles only)
	Drv      bool     `json:"drv"`            // they're driving it
	Ph       bool     `json:"ph"`             // in a scenario and on their phone (the game's phone task)
	Conv     bool     `json:"conv"`           // in a scripted (story) conversation right now
	Mv       string   `json:"mv"`             // 1.16: walk, run, sprint, still, swim, underwater, climb, ladder, fall, jump, getin, jumpout, boat
	Aimg     bool     `json:"aimg"`           // aiming a weapon
	Mel      bool     `json:"mel"`            // in a fist fight / melee
	Stun     bool     `json:"stun"`           // being stunned
	Wpn      int64    `json:"wpn"`            // weapon in hand (hash), 0 = none
	Bwpn     int64    `json:"bwpn,omitempty"` // the long gun to be seen on their back (hash), 0 = none
	Wat      bool     `json:"wat"`            // in water
	Foot     string   `json:"foot"`           // road, sidewalk, offroad ("" = not read this time)
	Gix      string   `json:"gix"`            // the game's ped group handle (same = same group)
	Los      *bool    `json:"los,omitempty"`  // 1.17: the player has a clear line of sight to them (close peds only)
	Csee     *bool    `json:"csee,omitempty"` // 2.1.38: a cop with a clear line of sight to the player (wanted only, 8 cops within 120 m)
	Thr      *bool    `json:"thr,omitempty"`  // 1.21: the game's AI is responding to a threat (opt-in)
	SX       *float64 `json:"sx,omitempty"`   // head on screen (0..1), close peds only
	SY       *float64 `json:"sy,omitempty"`
}

type Player struct {
	ID       string   `json:"id"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
	Z        float64  `json:"z"`
	H        float64  `json:"h"`
	HP       int      `json:"hp"`
	MaxHP    int      `json:"maxhp"`
	Wanted   int      `json:"wanted"`
	Veh      bool     `json:"veh"`
	Speed    float64  `json:"speed"`
	Armed    bool     `json:"armed"`
	Shooting bool     `json:"shooting"`
	Sil      bool     `json:"sil,omitempty"` // (2.1.91) the gun in hand is silenced
	Combat   bool     `json:"combat"`
	Interior int64    `json:"interior"`
	Cov      *int     `json:"cov"` // (2.1.57) something overhead: 1 covered, 0 out in the open
	Male     bool     `json:"male"`
	Model    int64    `json:"model"`
	Aim      string   `json:"aim"`
	Grp      int64    `json:"grp"`
	PC       int64    `json:"pc"`
	Outfit   int64    `json:"outfit"` // story character outfit hash
	Street   int64    `json:"street"` // street name hash where the player is
	Cross    int64    `json:"cross"`  // crossing street hash
	MK       string   `json:"mk"`
	VehModel int64    `json:"vehmodel"`
	Phone    bool     `json:"phone"`   // the game's own phone is out
	Stealth  bool     `json:"stealth"` // sneaking (crouched)
	Conv     bool     `json:"conv"`    // a scripted (story) conversation is playing
	Vcol     bool     `json:"vcol"`    // the player's vehicle hit something
	Chits    []CarHit `json:"chits"`   // what it hit in the last 3 s (carhits.go); nil = an older plugin
	Vbo      bool     `json:"vbo"`     // burnout
	Vroll    bool     `json:"vroll"`   // rolled over
	Vfire    bool     `json:"vfire"`   // on fire
	Veng     *float64 `json:"veng"`    // engine health
	Wpn      int64    `json:"wpn"`     // 1.16: weapon in hand
	Bwpn     int64    `json:"bwpn"`    // the long gun to be seen on their back
	Radio    int64    `json:"radio"`   // radio station hash (in a vehicle)
	AnySp    bool     `json:"anysp"`   // any game speech playing
	Mv       string   `json:"mv"`
	Foot     string   `json:"foot"`
	VInfo    *VehInfo `json:"vinfo"`             // the player's vehicle state
	Look     *Look    `json:"look"`              // what the camera looks at
	Vmk      string   `json:"vmk"`               // 1.15: their vehicle's 64-bit model key
	VCare    *VehCare `json:"vcare"`             // 2.0.90: their car's fuel, health and paint (in it, or close to it)
	Drv      bool     `json:"drv"`               // driving it
	Carry    string   `json:"carry"`             // 2.0.6: the person the player is carrying
	Jkd      bool     `json:"jkd"`               // 2.0.6: being pulled out of their vehicle
	Trunk    bool     `json:"trunk"`             // 2.1.50: on foot by the car they were last in, its trunk open
	Arr      bool     `json:"arr"`               // 2.0.6: being arrested (busted)
	PDead    bool     `json:"pdead"`             // 2.0.6: dead / dying (wasted)
	SRel     *int     `json:"srel,omitempty"`    // 2.0.19: Jason & Lucia's relationship tier (0-3)
	SBroken  bool     `json:"sbroken,omitempty"` // 2.0.19: their relationship is broken
	STJ      int      `json:"stj,omitempty"`     // 2.0.19: Jason's criminal profile tier (2 psycho, 4 violent, 5 hardened, 7 professional)
	STL      int      `json:"stl,omitempty"`     // 2.0.19: Lucia's
	VFlat    int      `json:"vflat,omitempty"`   // 2.0.18: flat tyres on the player's vehicle
	VDoors   int      `json:"vdoors,omitempty"`  // 2.0.18: open doors (bits: 0-3 FL FR RL RR, 4 hood, 5 trunk)
	VStl     *bool    `json:"vstl,omitempty"`    // 2.0.56: the game's stolen flag on the car they're in
	Cash     *int64   `json:"cash,omitempty"`    // 2.0.56: wallet cash, as the game counts it
	Bank     *int64   `json:"bank,omitempty"`    // 2.0.56: bank account
	Stash    *int64   `json:"stash,omitempty"`   // 2.0.56: safehouse stash
	WTot     *int64   `json:"wtot,omitempty"`    // 2.0.56: everything together
}

type Snapshot struct {
	Ms     int64  `json:"ms"`
	GT     *int64 `json:"gt"` // game timer (stops while paused), -1 = unknown
	FG     *bool  `json:"fg"` // the game window has focus
	Player Player `json:"player"`
	Cam    struct {
		X, Y, Z, RX, RY, RZ float64
	} `json:"cam"`
	Clock struct {
		H   int `json:"h"`
		M   int `json:"m"`
		Dow int `json:"dow"`
		Day int `json:"day"`
		Mon int `json:"mon"`
		Yr  int `json:"yr"`
	} `json:"clock"`
	Weather struct {
		Prev int64    `json:"prev"`
		Next int64    `json:"next"`
		Rain *float64 `json:"rain"` // (2.0.88) GET_RAIN_LEVEL: how hard it's really raining (nil: unknown)
		Mix  *float64 `json:"mix"`  // (2.0.88) how far the change from prev to next has got (0..1; nil: unknown)
	} `json:"weather"`
	Explosion bool        `json:"explosion"`
	Peds      []Ped       `json:"peds"`
	Vehs      []VehInfo   `json:"vehs"`    // 1.15: vehicles within 60 m, closest 12
	Buddies   [][2]string `json:"buddies"` // 1.16: pairs the game put in one buddy group
	At        time.Time   `json:"-"`
}

type VehInfo struct {
	ID     string   `json:"id"` // 1.17: the vehicle's entity (for GoToNearestCar / HijackNearestCar)
	MK     string   `json:"mk"`
	X      float64  `json:"x"`
	Y      float64  `json:"y"`
	Z      float64  `json:"z"`
	Speed  float64  `json:"sp"`
	Driver string   `json:"drv"`
	Mine   bool     `json:"mine"`
	Cls    *int     `json:"cls"`    // 1.16: the game's vehicle class number
	Pax    int      `json:"pax"`    // people inside
	Eng    *bool    `json:"eng"`    // engine running
	Siren  bool     `json:"siren"`  // siren on
	HP     *float64 `json:"hp"`     // health (0-1 or 0-100)
	Park   bool     `json:"park"`   // parked
	Lights bool     `json:"lights"` // stopped at traffic lights
	Lock   *int     `json:"lock"`   // door lock status (1 = unlocked, 2+ = locked)
}

// Look: what the player's camera points at (1.16).
type Look struct {
	T  int     `json:"t"` // 1 ped, 2 vehicle, 3 object
	ID string  `json:"id"`
	MK string  `json:"mk"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	Z  float64 `json:"z"`
	D  float64 `json:"d"`
}

var noID = strings.Repeat("0", 32)

func (p Ped) Pos() (float64, float64, float64) { return p.X, p.Y, p.Z }

func dist(ax, ay, az, bx, by, bz float64) float64 {
	dx, dy, dz := ax-bx, ay-by, az-bz
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func (s *Snapshot) distToPlayer(p Ped) float64 {
	return dist(p.X, p.Y, p.Z, s.Player.X, s.Player.Y, s.Player.Z)
}

func (s *Snapshot) ped(id string) (Ped, bool) {
	for _, p := range s.Peds {
		if p.ID == id {
			return p, true
		}
	}
	return Ped{}, false
}

// Live positions while someone is being voiced (25 a second, see sendSpeakerPos in ViceNet.asi).
type sposFix struct {
	X, Y, Z, RZ float64
	At          time.Time
}

var (
	sposMu   sync.Mutex
	sposCam  sposFix
	sposPeds = map[string]sposFix{}
)

var (
	worldMu      sync.RWMutex
	world        *Snapshot
	connected    bool
	gameInfo     struct{ Version, Hook int64 }
	lastSnapAt   time.Time
	lastGTMove   time.Time // last time the game timer moved (it stops in the pause menu)
	inBackground bool      // another window has focus
	cmdCh        = make(chan string, 4096)
)

func currentWorld() *Snapshot {
	worldMu.RLock()
	defer worldMu.RUnlock()
	return world
}

func isConnected() bool {
	worldMu.RLock()
	defer worldMu.RUnlock()
	return connected && time.Since(lastSnapAt) < 5*time.Second
}

// gameState: "playing", "paused", "in the background" or "not running". AI calls and AI voices only run
// while playing: nothing is spent while the game is paused, alt-tabbed or closed.
func gameState() string {
	worldMu.RLock()
	defer worldMu.RUnlock()
	switch {
	case !connected || lastSnapAt.IsZero() || time.Since(lastSnapAt) > 5*time.Second:
		return "not running"
	case time.Since(lastGTMove) <= 1500*time.Millisecond && time.Since(lastSnapAt) <= 4*time.Second:
		// (2.0.31) the game's timer is running: it's being played, whatever has the focus (a dashboard on the
		// other screen, a windowed game). A focus check or one late snapshot put every AI call on hold for good
		// stretches: the voices stopped coming
		return "playing"
	case inBackground:
		return "in the background"
	}
	return "paused"
}

func init() {
	go func() { // (2.0.31) every change of the game's state is logged, so a long "on hold" can be traced
		last := ""
		for range time.Tick(time.Second) {
			if st := gameState(); st != last {
				if last != "" {
					logf("game state: %s -> %s", last, st)
				}
				last = st
			}
		}
	}()
}

func gameActive() bool { return gameState() == "playing" }

var manualAI atomic.Int32 // > 0 while the dashboard runs something you clicked (tests, bio generation)

// manually runs f with the game-state gate open: things you click on the dashboard work without the game.
func manually[T any](f func() T) T {
	manualAI.Add(1)
	defer manualAI.Add(-1)
	return f()
}

var errAIOff = errors.New("ViceNet's AI is switched off (AI On, in the game's ViceNet settings page or at the top of the dashboard)")

var errGameIdle = errors.New("the game isn't running (or is paused / in the background): AI calls are on hold")

// aiGate (1.26): while the game is paused, minimised or closed, AI calls STOP: background calls (Game Master,
// thoughts, bios, diaries, memories, texts...) are dropped at once instead of queuing up, so nothing is spent
// and nothing bursts out on resume; the loops make fresh calls once the game runs again. Only the reply to the
// player's own line (one player turn at a time) waits for the game to come back (dropped after two minutes).
func aiGate(who string) error {
	// (2.0.89) the AI on/off switch (in-game settings page, top of the dashboard): off, ViceNet makes no AI call at
	// all (talk, Game Master, texts, memories, voices, speech recognition); what you click on the dashboard still works
	if !C().AIOn && who != "test" && manualAI.Load() == 0 {
		aiDropped.Add(1)
		return errAIOff
	}
	if who == "test" || manualAI.Load() > 0 || gameActive() {
		return nil
	}
	if p0Active.Load() == 0 {
		aiDropped.Add(1)
		return errGameIdle
	}
	start := time.Now()
	for !gameActive() {
		if manualAI.Load() > 0 {
			return nil
		}
		if time.Since(start) > 2*time.Minute {
			return errGameIdle
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil
}

var aiDropped atomic.Int64 // calls not made because the game wasn't being played

// sendCmd queues one tab-separated command for ViceNet.asi.
func sendCmd(fields ...string) {
	for i := range fields {
		fields[i] = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(fields[i])
	}
	// Story-mode safety: no tasks, packages or voice sampling for story characters and mission peds
	// (ViceNet.asi refuses them too). Clearing a package is always allowed.
	if len(fields) >= 3 {
		id := ""
		switch fields[0] {
		case "ACT":
			if len(fields) >= 3 && fields[1] != "clear_wanted" && fields[1] != "raise_wanted" {
				id = fields[2]
			}
		case "PKG":
			if fields[2] != "clear" {
				id = fields[1]
			}
		case "SAMPLE", "FACE":
			id = fields[1]
		}
		// (2.2.39) the one hostility check: no attack on the player is ever sent for someone protected (a
		// companion, or a friendly contact), whatever part of ViceNet or which mod asked
		if fields[0] == "ACT" && len(fields) >= 3 {
			tg := ""
			if len(fields) >= 4 {
				tg = fields[3]
			}
			if !hostileGate(fields[1], fields[2], tg) {
				return
			}
		}
		// (2.2.39) emergencies first: someone ViceNet set on someone keeps their fight, and someone fleeing or
		// cowering from a real threat keeps the game's fear task: no conversation package, turn, walk or spot
		// activity replaces it (companions are left to their own script, unchanged)
		if (fields[0] == "ACT" || fields[0] == "PKG") && len(fields) >= 3 {
			actor, verb := fields[2], fields[1]
			if fields[0] == "PKG" {
				actor, verb = fields[1], "pkg:"+fields[2]
			}
			if why := emergencyBlocks(actor, verb); why != "" {
				noteCombat(actor, "kept", verb+" not given: "+why)
				return
			}
		}
		// While paused or alt-tabbed, nothing that moves or spawns people goes to the game.
		switch fields[0] {
		case "ACT", "SAMPLE", "SPAWN":
			if st := gameState(); st == "paused" || st == "in the background" {
				return
			}
		}
		if id != "" && pedProtected(id) {
			if fields[0] == "ACT" && fields[1] != "face" {
				refusedNotice(id, fields[1])
			}
			return
		}
	}
	select {
	case cmdCh <- strings.Join(fields, "\t"):
	default:
	}
}

func sendGameSettings() {
	c := C()
	keys := fmt.Sprintf("%d,%d,%d,%d,%d,%d", c.KeyMenu, c.KeyTalk, c.KeyPTT, c.KeyPhone, c.KeyContinue, c.KeyGameMenu)
	for i, k := range modWatchKeys() { // (2.0.21) other mods' hotkeys, to know when the player uses them
		if i < 10 && k > 0 {
			keys += "," + itoa(k)
		}
	}
	lastModKeys = keys
	sendCmd("KEYS", keys)
	nk := c.KeyNPCTalk & 0xFF // (2.1.36) the key that talks to the person you face (none: F)
	if nk == 0 {
		nk = 0x46
	}
	sendCmd("NPCKEY", itoa(nk))
	mode := "list"
	if c.VanillaMute == "all" {
		mode = "all"
	}
	sendCmd("MUTE", b01(c.VanillaMute != "none"), b01(c.MutePain), mode)
	sendCmd("LIPSYNC", b01(c.LipsyncGame))
	sendCmd("HEADLOOK", b01(c.HeadLook))
	sendCmd("VOICELOS", b01(c.VoiceOcclusion))
	sendCmd("THREATEV", b01(c.ThreatEvents))
	go maybeLoadViceHook()
	sendCmd("CALMNEAR", b01(c.CalmNear))
	sendCmd("OVERHEAD", "3", fmt.Sprintf("%.1f", math.Max(6, c.OverheadMaxDist)), fmt.Sprintf("%.2f", math.Max(0, math.Min(1, c.OverheadMinAlpha))))
	lastMuteIDs = ""
	sendCmd("RADIUS", fmt.Sprintf("%.0f", math.Max(45, c.HearingRadius+10)))
	for _, n := range c.DisabledNatives {
		sendCmd("NATOFF", n)
	}
}

func b01(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// notify: a game-style help box (top left); ViceHook's own corner message when game notices are off.
// notify (1.23): a card notice like the phone's, with an icon for what it's about (never the hint box).
func notify(text string) {
	t := strings.TrimSpace(text)
	// (2.2.29) nothing on screen about the AI being off or on hold: you switched it off for the story missions, and
	// every line, push-to-talk or scene that would have used it put "AI is switched off" up again. Logged only.
	if strings.Contains(t, errAIOff.Error()) || strings.Contains(t, errGameIdle.Error()) {
		docWrite("notice", "not shown: "+t)
		return
	}
	l := strings.ToLower(t)
	icon := "info"
	switch {
	case strings.HasPrefix(t, "📱") || strings.Contains(l, "number") || strings.Contains(l, "text"):
		icon = "sms"
	case strings.Contains(l, "$") || strings.Contains(l, "buckme") || strings.Contains(l, "bucked"):
		icon = "money"
	case strings.Contains(l, "error") || strings.Contains(l, "can't") || strings.Contains(l, "couldn't") || strings.Contains(l, "attack"):
		icon = "alert"
	case strings.Contains(l, "heads off") || strings.Contains(l, "meet") || strings.Contains(l, "waypoint") || strings.Contains(l, "destination") || strings.Contains(l, "going to"):
		icon = "pin"
	case strings.Contains(l, "wheel") || strings.Contains(l, " car") || strings.Contains(l, "drive") || strings.Contains(l, "ride"):
		icon = "car"
	case strings.Contains(l, "follow") || strings.Contains(l, "companion") || strings.Contains(l, "bodyguard") || strings.Contains(l, "with you"):
		icon = "people"
	}
	t = strings.TrimSpace(strings.TrimLeft(t, "📱💸📍❤️⚠️ "))
	uiNote(icon, "ViceNet", t)
}

// notifyAction (2.1.37): an action's result, in the action style.
func notifyAction(text string) {
	if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(text), "📱💸📍❤️⚠️ ")); t != "" {
		noticeAction(t)
	}
}

// handleGameLine processes one JSON line from ViceNet.asi.
func handleGameLine(line []byte) {
	var head struct {
		T string `json:"t"`
	}
	if json.Unmarshal(line, &head) != nil {
		return
	}
	switch head.T {
	case "hello":
		var h struct {
			V    string `json:"v"`
			Game int64  `json:"game"`
			Hook int64  `json:"hook"`
			Pid  uint32 `json:"pid"`
			Exe  string `json:"exe"`
		}
		_ = json.Unmarshal(line, &h)
		if h.Exe != "" {
			setGameExe(h.Exe)
		}
		onAppHello()      // (2.0.28) the settings page and the phone app's blocks are empty
		lastCompBlip = "" // a fresh ViceNet.asi: send the companions' icon look again
		resetMeetBlips()  // (2.0.86) and the meet-up blips
		resetPlaceBlips() // (2.2.6) workplaces and missions
		resetAreaWatch()  // (2.1.2) no area-change event for where a new game starts
		go wipeOnStart()  // (2.1.12) a share of the non-persistent people wiped at every game start
		if h.Pid != 0 && h.Pid != gamePID {
			gamePID = h.Pid // the voice harvester records this process's audio only
			if loopbackRunning() {
				loopbackStop()
			}
		}
		worldMu.Lock()
		connected = true
		gameInfo.Version, gameInfo.Hook = h.Game, h.Hook
		worldMu.Unlock()
		logf("game connected: ViceNet.asi %s, game build %d, ViceHook %d", h.V, h.Game, h.Hook)
		publish("system", "", "Game connected (ViceNet.asi "+h.V+")", nil)
		sendGameSettings()
		sendVoiceBankSetting() // (2.1.65)
		faceHookMu.Lock()
		faceHookOn = false // a new game session: asked again
		faceHookMu.Unlock()
		companionMenuReset()
		bagsAgain()
		sendFaceHook()  // (2.1.71)
		sendFormation() // (2.0.19)
		uiResend()
		go restoreCompanions() // (1.29) followers and bodyguards from before come back
	case "radiomenu":
		// (2.0.8) the real radio-wheel hotkey, pressed as a passenger: open ViceNet's own car-control menu
		// (carmenu.go) instead of the game's (which only opens for the driver).
		var rm struct {
			N int `json:"n"`
			I int `json:"i"`
		}
		if json.Unmarshal(line, &rm) == nil {
			openCarMenu(rm.N, rm.I)
		}
	case "spos":
		var sp struct {
			Cam struct{ X, Y, Z, RZ float64 } `json:"cam"`
			Pl  *struct{ X, Y, Z float64 }    `json:"pl"`
			P   []struct {
				ID      string `json:"id"`
				X, Y, Z float64
			} `json:"p"`
		}
		if json.Unmarshal(line, &sp) == nil {
			now := time.Now()
			sposMu.Lock()
			sposCam = sposFix{sp.Cam.X, sp.Cam.Y, sp.Cam.Z, camHeading(sp.Cam.X, sp.Cam.Y, sp.Cam.RZ, sp.Pl), now}
			for _, p := range sp.P {
				sposPeds[p.ID] = sposFix{p.X, p.Y, p.Z, 0, now}
			}
			sposMu.Unlock()
		}
	case "snap":
		var s Snapshot
		if err := json.Unmarshal(line, &s); err != nil {
			logf("bad snapshot from the game: %v", err)
			return
		}
		s.At = time.Now()
		gameHourNow.Store(int32(s.Clock.H))
		noteRoadTrail(&s)
		for i := range s.Peds {
			// (2.0.18) the game's own death state: downed (knocked out, alive) isn't dead
			if s.Peds[i].DS == 4 {
				s.Peds[i].Dead, s.Peds[i].Down = false, true
			}
			noteRagdoll(s.Peds[i], s.At)
			if s.Peds[i].Cash <= 0 && s.Peds[i].Human {
				s.Peds[i].Cash = pocketCash(s.Peds[i].ID) // (2.0.34) the game's own ped money can't be read
			}
		}
		worldMu.Lock()
		prev := world
		if s.GT == nil || *s.GT < 0 || prev == nil || prev.GT == nil || *prev.GT != *s.GT || lastGTMove.IsZero() {
			lastGTMove = s.At
		}
		inBackground = s.FG != nil && !*s.FG
		world = &s
		lastSnapAt = s.At
		connected = true
		worldMu.Unlock()
		observeNPCs(&s)
		trackTogether(&s)
		detectEvents(prev, &s)
		awOnSnapshot(&s) // 1.23: cars pulling up, people getting out, new activities
		uiOnSnapshot()
	case "scripts":
		var m struct {
			H []int64 `json:"h"`
		}
		if json.Unmarshal(line, &m) == nil {
			observeScripts(m.H)
		}
	case "vspeech":
		var v struct {
			ID     string `json:"id"`
			H      int64  `json:"h"`
			Player bool   `json:"player"`
		}
		if json.Unmarshal(line, &v) == nil {
			onVanillaSpeech(v.ID, uint32(v.H), v.Player)
			harvestStart(v.ID, v.Player)
		}
	case "vbank": // (2.1.65)
		handleVoiceBankLine(line)
	case "vbankhook":
		var v struct {
			On  bool   `json:"on"`
			Why string `json:"why"`
		}
		if json.Unmarshal(line, &v) == nil {
			onVoiceBankHook(v.On, v.Why)
		}
	case "vspeechend":
		var v struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(line, &v) == nil {
			harvestEnd(v.ID)
		}
	case "ui":
		var u struct {
			Labels     bool `json:"labels"`
			PromptText bool `json:"prompt_text"`
		}
		if json.Unmarshal(line, &u) == nil {
			nativeUIReport(u.Labels, u.PromptText)
		}
	case "hop_in":
		// (1.31) the player went for the driver's door of one of ViceNet's drivers: sent to a passenger seat
		var h struct {
			Driver string `json:"driver"`
		}
		if json.Unmarshal(line, &h) == nil {
			docWrite("vehicle", "you got in as a passenger with "+npcName(h.Driver)+" (not a carjack)")
			go onHopIn(h.Driver)
		}
	case "pmenu": // companionmenu.go: a choice in the Companion menu
		onCompanionMenu(line)
	case "pmenu_on":
		onCompanionMenuUp(line)
	case "bag": // baghandover.go
		onBagReply(line)
	case "bagfill":
		onBagFill(line)
	case "handhold":
		onHandhold(line)
	case "prompt2":
		onPrompt2(line)
	case "prompt_yield":
		promptYield()
		docWrite("ui", "the interact key went to the game's own prompt: no TALK prompt for 20 s")
	case "prompt":
		var pr struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(line, &pr) == nil {
			promptPressed(pr.ID)
		}
	case "lkey":
		var lk struct {
			K  string `json:"k"`
			Hi int    `json:"hi"`
		}
		if json.Unmarshal(line, &lk) == nil {
			listMenuKey(lk.K, lk.Hi)
		}
	case "decor":
		var d struct {
			OK bool `json:"ok"`
		}
		if json.Unmarshal(line, &d) == nil {
			decorReport(d.OK)
		}
	case "natfault":
		var f struct {
			H string `json:"h"`
		}
		if json.Unmarshal(line, &f) == nil && f.H != "" {
			go disableNative(strings.ToUpper(f.H), "VISE caught a fault in it")
		}
	case "anch":
		var a struct {
			A [][4]float64 `json:"a"`
		}
		if json.Unmarshal(line, &a) == nil {
			overlaySetAnchors(a.A)
		}
	case "gave_gun": // (2.0.88) the companion menu's Give Gun
		onGaveGun(line)
	case "givewpn": // (2.1.3) a real gun into someone's game inventory
		onGiveWpn(line)
	case "gunparts": // what's on the gun they were given
		onGunParts(line)
	case "weapon":
		var w struct {
			From  string `json:"from"`
			Hash  int64  `json:"hash"`
			OK    bool   `json:"ok"`
			Parts string `json:"parts"` // what's fitted on it
			// an NPC's gun straight into the player's inventory; why: it didn't work, they keep it
			Direct bool   `json:"direct"`
			Why    string `json:"why"`
		}
		if json.Unmarshal(line, &w) == nil {
			if w.Direct {
				go gunTaken(w.From, uint32(w.Hash), w.OK, w.Why)
			} else {
				go weaponHanded(w.From, uint32(w.Hash), w.OK, w.Parts)
			}
		}
	case "spawned", "spawnedveh", "node", "pedsafe", "wpget", "exists", "mhash", "waypoint", "takecar", "paired", "outfit", "vlook", "haswpn", "interior", "pay", "clothls", "clothset", "metause": // (2.0.85) outfit, vlook, haswpn, interior: their replies were dropped
		var v struct {
			Req string `json:"req"`
		}
		if json.Unmarshal(line, &v) == nil {
			deliverReply(v.Req, append([]byte(nil), line...))
		}
	case "detour_end":
		var v struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(line, &v) == nil {
			if n := npcSnapshot(v.ID); n.Key != "" {
				withNPC(n.Key, func(x *NPC) { x.DetourUntil = time.Time{} })
			}
		}
	case "mmem":
		onMapMem(line)
	case "open_settings": // (2.1.81) "ViceNet Settings" chosen in the game's pause menu: the settings open over it
		pausePageOn.Store(true)
		openMenu(pgSettings)
	case "pausepage": // (2.1.81) the pause menu page is ours / given back
		var m struct{ On bool }
		if json.Unmarshal(line, &m) == nil && !m.On {
			pausePageOn.Store(false)
		}
	case "comp_turned": // (2.1.82) the game had put a companion in a fight against you: taken off you
		var m struct{ ID string }
		if json.Unmarshal(line, &m) == nil {
			docWrite("combat", npcName(m.ID)+" had been turned on you by the game's own reaction (aiming at you): taken off you, back on their foe")
		}
	case "comp_turn_why": // (2.1.88) what the game says between a companion who turned on you and you
		var m struct {
			ID               string
			R1, R2           int
			Hurt, Own        bool
			Side, Mine, Prel int64
		}
		if json.Unmarshal(line, &m) == nil {
			fix := "their group and yours set to friends"
			if !m.Own {
				fix = "their group is one strangers share: left as it is"
			}
			docWrite("combat", fmt.Sprintf("%s turned on you: the game has them %s to you (you %s to them), hurt by you: %v; their group %08X, yours %08X, your partner's %08X; %s",
				npcName(m.ID), relWord(m.R1), relWord(m.R2), m.Hurt, uint32(m.Side), uint32(m.Mine), uint32(m.Prel), fix))
		}
	case "car_full": // (2.1.81) no seat left for this companion in your car: another car after you
		var m struct{ ID string }
		if json.Unmarshal(line, &m) == nil && C().OverflowCars {
			go onCarFull(m.ID)
		}
	case "carfol": // (2.2.31) the follow-in-car supervisor's state
		onCarFol(line)
	case "compnav": // (2.2.35) a companion's nav mode on foot (Debug → Locomotion & talk)
		onCompNav(line)
	case "loco": // (2.2.26) the locomotion controller in ViceNet.asi
		onLoco(line)
	case "prot": // (2.2.39) a fight with the player taken off a protected person
		var m struct{ ID, What string }
		if json.Unmarshal(line, &m) == nil {
			onProtEvent(m.ID, m.What)
		}
	case "compstuck": // (2.1.74) a companion stuck on the way to you (ViceNet.asi's follow)
		var m struct {
			ID, How string
			D, Try  int
		}
		if json.Unmarshal(line, &m) == nil {
			docWrite("follow", fmt.Sprintf("%s stuck %d m from you (try %d: %s)", npcName(m.ID), m.D, m.Try, map[string]string{"side": "a step clear to one side", "planner": "the route planner to you"}[m.How]))
		}
	case "facehook":
		onFaceHook(line) // (2.1.71)
	case "vmods":
		onViperMods(line)
	case "vev":
		onViperEvent(line)
	case "animdicts":
		onAnimDicts(line)
	case "nhud":
		onNativeHUD(line) // (2.0.20)
	case "ui_bridge":
		onUIBridge(line)
	case "app_bridge":
		onAppBridge(line) // (2.0.28)
	case "app_ev":
		onAppEvent(line)
	case "ui_answer":
		onUIAnswer(line)
	case "partner_rel": // (2.1.39) the story partner's relationship group, seen with the player: kept for later sessions
		var r struct {
			Rel   int64 `json:"rel"`
			Model int64 `json:"model"`
		}
		if json.Unmarshal(line, &r) == nil && r.Rel != 0 && r.Model != 0 {
			key := fmt.Sprint(r.Model)
			if C().PartnerRels[key] != r.Rel {
				updateConfig(func(c *Config) {
					if c.PartnerRels == nil {
						c.PartnerRels = map[string]int64{}
					}
					c.PartnerRels[key] = r.Rel
				})
				logf("companions: learned your partner's relationship group (%#x); bodyguards join it from now on, so the police treat them like your partner", uint32(r.Rel))
			}
		}
	case "comp_fire": // (2.1.38) a companion holding aim without firing was made to fire
		var r struct {
			ID  string  `json:"id"`
			Foe string  `json:"foe"`
			D   float64 `json:"d"`
		}
		if json.Unmarshal(line, &r) == nil {
			logf("combat: %s was aiming at %s (%.0f m) without firing: made to fire", npcName(r.ID), npcName(r.Foe), r.D)
		}
	case "comp_advance": // (2.1.38) combat positioning sent a companion toward who they fight
		var r struct {
			ID  string  `json:"id"`
			Foe string  `json:"foe"`
			D   float64 `json:"d"`
		}
		if json.Unmarshal(line, &r) == nil {
			logf("combat: %s is %.0f m from you while fighting %s: kept to the area around you", npcName(r.ID), r.D, npcName(r.Foe))
		}
	case "infight_stopped": // (2.1.20) the game had a companion fighting you or another companion: stopped
		var r struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(line, &r) == nil {
			logf("combat: %s turned on you or another companion (the game's combat AI): put back on whoever is after you (stopped if nobody is)", npcName(r.ID))
		}
	case "lost":
		var v struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(line, &v) == nil {
			onCompanionLost(v.ID)
		}
	case "phone_pad": // a controller button on the phone's display
		onPhonePad(line)
	case "key":
		var k struct {
			VK    int  `json:"vk"`
			Down  bool `json:"down"`
			Shift bool `json:"shift"`
			Ctrl  bool `json:"ctrl"`
			Alt   bool `json:"alt"`
			Ch    rune `json:"ch"`
		}
		if json.Unmarshal(line, &k) == nil {
			keyMods = 0
			if k.Ctrl {
				keyMods |= modCtrl
			}
			if k.Shift {
				keyMods |= modShift
			}
			if k.Alt {
				keyMods |= modAlt
			}
			if k.Ch == 0 && k.Down {
				k.Ch = vkChar(k.VK, k.Shift) // the plugin couldn't translate it (keyboard state): plain letters, digits, space
			}
			uiKey(k.VK, k.Down, k.Ch)
		}
	}
}

func onGameDisconnected() {
	worldMu.Lock()
	connected = false
	worldMu.Unlock()
	publish("system", "", "Game disconnected", nil)
	logf("game disconnected")
}

// Peds in front of the player, for "who am I talking to".
func pickTarget(s *Snapshot, maxDist float64) (Ped, bool) {
	if s == nil {
		return Ped{}, false
	}
	if s.Player.Aim != "" && s.Player.Aim != noID {
		if p, ok := s.ped(s.Player.Aim); ok && !p.Dead {
			return p, true
		}
	}
	best, bestScore := Ped{}, math.MaxFloat64
	// GTA headings: 0 = north (+y), counter-clockwise. Forward = (-sin h, cos h).
	h := s.Cam.RZ * math.Pi / 180
	fx, fy := -math.Sin(h), math.Cos(h)
	for _, p := range s.Peds {
		if p.Dead || !p.Human {
			continue
		}
		d := s.distToPlayer(p)
		if d > maxDist {
			continue
		}
		dx, dy := p.X-s.Player.X, p.Y-s.Player.Y
		l := math.Hypot(dx, dy)
		facing := 1.0
		if l > 0.01 {
			facing = (dx*fx + dy*fy) / l // 1 = straight ahead
		}
		score := d * (2.2 - facing) // ahead and close wins
		if score < bestScore {
			best, bestScore = p, score
		}
	}
	return best, bestScore < math.MaxFloat64
}

// sealedIn: in a car with the windows up (not one of the player's companions): they can't really hear the
// player. Older ViceNet.asi without the window check: any car counts as closed.
func sealedIn(p Ped) bool {
	if !p.Veh || p.Follower || p.Guard {
		return false
	}
	return p.Open == nil || !*p.Open
}

// pedProtected: a story character or a mission's ped (see ViceNet.asi): talk only, no tasks or packages.
func pedProtected(id string) bool {
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(id); ok {
			return p.Prot
		}
	}
	return false
}

// The pipe reader never runs game handlers itself: lines go to one worker, so a handler that waits (an AI call
// held while the game is paused, a lock) can't stop the pipe from being read. A stalled pipe used to be able to
// stall ViceNet.asi's writes, and with them the game's script thread (the "stuck after unpausing" hang).
var (
	gameLines     = make(chan []byte, 4096)
	gameLinesOnce sync.Once
	lineStarted   atomic.Int64 // unix ms the current handler started (0 = idle)
	lineKind      atomic.Value
)

func queueGameLine(line []byte) {
	gameLinesOnce.Do(func() {
		go func() {
			for l := range gameLines {
				lineStarted.Store(time.Now().UnixMilli())
				lineKind.Store(string(l[:min(len(l), 40)]))
				handleGameLine(l)
				lineStarted.Store(0)
			}
		}()
		go watchGameLines()
	})
	select {
	case gameLines <- line:
	default:
		// full (the handler is stuck): snapshots can go, everything else waits briefly
		if bytes.Contains(line[:min(len(line), 20)], []byte(`"snap"`)) || bytes.Contains(line[:min(len(line), 20)], []byte(`"spos"`)) {
			return
		}
		select {
		case gameLines <- line:
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// watchGameLines logs a handler that takes too long (with every goroutine's stack, to find out why).
func watchGameLines() {
	for {
		time.Sleep(time.Second)
		if t := lineStarted.Load(); t != 0 && time.Now().UnixMilli()-t > 3000 {
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, true)
			logf("game line handler busy for %d ms on %v; goroutines:\n%s", time.Now().UnixMilli()-t, lineKind.Load(), buf[:n])
			time.Sleep(30 * time.Second)
		}
	}
}

// sameSpace: can this ped hear the player across walls? Inside a building only people inside the same building
// (and the player's followers / bodyguards); outside, nobody who is inside a building.
func sameSpace(s *Snapshot, p Ped) bool {
	if p.Follower || p.Guard || p.Int == nil || *p.Int < 0 {
		return true
	}
	if s.Player.Interior != 0 {
		return *p.Int == s.Player.Interior
	}
	return *p.Int == 0
}

// sendMuteIDs: in list mode, the peds whose vanilla lines are muted: persistent NPCs (ViceNet is their voice
// now), and with "talked", everyone ViceNet has voiced.
var lastMuteIDs string

func sendMuteIDs() {
	c := C()
	if c.VanillaMute == "all" || c.VanillaMute == "none" {
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	var ids []string
	for _, p := range s.Peds {
		if p.Prot {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.VNID != "" || (c.VanillaMute == "talked" && !n.LastTalk.IsZero()) {
			ids = append(ids, p.ID)
		}
		if len(ids) >= 64 {
			break
		}
	}
	list := "-"
	if len(ids) > 0 {
		list = strings.Join(ids, ",")
	}
	if list != lastMuteIDs {
		lastMuteIDs = list
		sendCmd("MUTEIDS", list)
	}
}

var (
	refusedMu sync.Mutex
	refusedAt = map[string]time.Time{}
)

// refusedNotice: an action ViceNet won't do because the ped belongs to a story scene or mission right now.
func refusedNotice(id, action string) {
	refusedMu.Lock()
	recent := time.Since(refusedAt[id]) < 30*time.Second
	refusedAt[id] = time.Now()
	refusedMu.Unlock()
	if recent {
		return
	}
	// (2.0.64) the activity log only, never on screen ("X can't keep right now" for people in scenes was noise)
	docWrite("refused", fmt.Sprintf("%s can't %s right now: they're part of a story scene or mission.", npcName(id), strings.ReplaceAll(action, "_", " ")))
}

// vkChar: a typed character from a virtual key when the plugin sent none (US layout basics only).
func vkChar(vk int, shift bool) rune {
	switch {
	case vk >= 0x41 && vk <= 0x5A:
		if shift {
			return rune(vk)
		}
		return rune(vk + 32)
	case vk >= 0x30 && vk <= 0x39 && !shift:
		return rune(vk)
	case vk == 0x20:
		return ' '
	case vk >= 0x60 && vk <= 0x69: // numpad digits
		return rune('0' + vk - 0x60)
	}
	return 0
}

// relWord: the game's relationship numbers (0 companion ... 5 hate, 255 none)
func relWord(r int) string {
	switch r {
	case 0:
		return "companion"
	case 1:
		return "respect"
	case 2:
		return "like"
	case 3:
		return "neutral"
	case 4:
		return "dislike"
	case 5:
		return "hate"
	case 255:
		return "none"
	}
	return fmt.Sprintf("%d", r)
}
