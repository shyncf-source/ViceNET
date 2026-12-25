// ViceNet.exe - the companion of ViceNet.asi (GTA VI story mode).
//
// ViceNet.asi starts it when the game starts and talks to it over \\.\pipe\ViceNet. It runs:
//   - the dashboard at http://localhost:8080 (providers, API keys, AI call logs, live feed, NPCs, actions...);
//   - the AI: NPC dialogue with embedded actions, the Game Master's NPC-to-NPC conversations, event narration;
//   - voices: text-to-speech played from the NPC's position, and push-to-talk speech-to-text;
//   - the in-game F3 menu, the NPC list and the text box (drawn by ViceNet.asi).
//
// It quits by itself when the game closes.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const version = "2.2.39"

var (
	baseDir string // ...\mods\ViceNet
	logger  *log.Logger
	logMu   sync.Mutex
	logTail []string // last lines, for the dashboard
)

func logf(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	logMu.Lock()
	logTail = append(logTail, time.Now().Format("15:04:05 ")+s)
	if len(logTail) > 300 {
		logTail = logTail[len(logTail)-300:]
	}
	logMu.Unlock()
	if logger != nil {
		logger.Println(s)
	}
	docWrite("log", s)
}

func main() {
	pid := flag.Int("pid", 0, "game process id: quit when it exits")
	dir := flag.String("dir", "", "ViceNet folder (default: the folder of ViceNet.exe)")
	flag.Parse()

	baseDir = *dir
	if baseDir == "" {
		exe, _ := os.Executable()
		baseDir = filepath.Dir(exe)
	}
	_ = os.MkdirAll(filepath.Join(baseDir, "logs"), 0o755)
	lf, err := os.OpenFile(filepath.Join(baseDir, "ViceNet.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	var w io.Writer = os.Stderr
	if err == nil {
		w = io.MultiWriter(lf, os.Stderr)
	}
	logger = log.New(w, "", log.LstdFlags)
	logf("ViceNet %s starting in %s (game pid %d)", version, baseDir, *pid)

	gamePID = uint32(*pid)
	if !singleInstance() {
		logf("another ViceNet.exe is already running; this one quits")
		return
	}

	loadConfig(baseDir)
	initDocLog()
	loadPrompts()
	loadGameData()
	loadRuntimeData()
	go resolveModelKeys()
	loadChain()
	loadNPCStore()
	repairCars() // (1.27) the stored car model keys were broken
	loadRelations()
	initCallLog()
	loadMemories()
	loadActions()
	loadTriggers()
	loadVoiceClones()

	go runWeb()
	go runGameLink()
	go runSpeech()
	go runGameMaster()
	go runGMReactions()
	go runGMFollowers()
	go needsLoop() // (2.2.29)
	go offersLoop()
	go staffSandboxLoop()
	go sxLoadLoop()
	go runProtection() // (2.2.39) friendly contact protection, fear and fight state
	go func() {        // (2.2.39) memories written with their events, checked against them once loaded
		time.Sleep(20 * time.Second)
		if n := recheckMemories(); n > 0 {
			logf("memory attribution: %d memories contradicted their events and were set aside", n)
		}
	}()
	// (2.2.38) dynamic bios retired: a bio is written once (or when you ask); diaries carry how people change
	go runEncounters()
	go runDiaries()
	go runVoiceSamples()
	go runAutoClone()
	go runQuickBios()
	go runOverlay()
	go runPlugins()
	go runMetaSweep() // (2.1) plugin fields of people who left
	go runLooks()     // (2.1) outfits and cars kept as they were
	go runTurns()
	go runUI()
	go runOmnisight()
	go runMemory()
	go runPackages()
	go runWhisper()
	go runQwen()        // (2.1) the local Qwen3-TTS server while it is the voice engine
	go autoVoiceBanks() // (2.1.67) the voice-bank recordings, once, when they're missing
	go runOutfits()     // (2.1.74) companions keep their outfit and dress for the place
	go runPocket()      // (2.1.14) the local Pocket-TTS: set up when picked, running while it is the voice engine
	go runLivingWorld() // (2.1.21) RageMC's Leonida Living World script, when turned on
	go runHarvester()
	go watchPersonas()
	go runNativeGuard()
	go runVoiceSampler()
	go runMeetings()
	go runMeetBlips() // (2.1) meet-ups on the map
	go runNPCMeetups()
	go runReturns()
	go runDestWatch() // (2.1) passengers know the GPS destination
	go gameMoodLoop() // (2.1.95) moods from what happens to people in the game
	go routineLoop()  // (2.2.2) getting home, leaving for work (events for mods)
	writeBlipIcons()  // (2.2.11) the custom map markers' pictures
	go runPlaceBlips()
	go runCustomers()      // (2.2.11) walk-in customers for customer-facing roles    // (2.2.6) workplaces and missions on the map
	go questLoop()         // (2.2.5) quests: offers running out, steps checked against the game
	go runQuestIntel()     // (2.2.7) IntelEngine writes jobs your contacts offer you
	go runQuestPresence()  // (2.2.7) the people in a quest step are where the step says
	go runQuestTagAlong()  // (2.2.24) mission people who come with you (someone you protect, someone you bring)
	go runQuestGreet()     // (2.2.14) the person a job sends you to speaks first when you walk up
	go runIntentRecovery() // (2.2.36) an opening that never came across is tried again
	go runGMTexts()
	go runGroupChatter() // 1.27
	go runCombatChatter()
	go runNameGen()   // (2.1.50) new names while you play
	go runDevBridge() // (2.1.51) VISE DevBridge, when it's switched on
	go runAmbient()
	go runVoicePrep()
	go runScheduleBackfill()
	go runWeatherReactions()

	if *pid > 0 {
		waitForProcessExit(*pid)
		logf("the game closed; ViceNet stops")
		closeSegments(true)
		saveNPCStore()
		saveMemories()
		saveRelations()
		stopWhisper()
		closeDocLog()
		return
	}
	select {}
}

func onConfigChanged() {
	sendGameSettings()
	uiDirty()
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
