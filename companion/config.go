package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Provider is one AI service. Every chat provider speaks the OpenAI-compatible API.
type Provider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	NeedKey   bool   `json:"need_key"`
	Local     bool   `json:"local"`
	Notes     string `json:"notes"`
	Chat      bool   `json:"chat"`      // offers chat completions
	Decisions bool   `json:"decisions"` // the OpenRouter Decisions API (TypeSafe Jev)
	KeyFrom   string `json:"key_from"`  // use another provider's key (openrouter_decisions -> openrouter)
	STT       bool   `json:"stt"`       // offers /audio/transcriptions
	TTS       bool   `json:"tts"`       // offers /audio/speech (OpenAI-compatible) or ElevenLabs
}

// ModelParam is one model in a role's rotation (SkyrimNet's model_params).
type ModelParam struct {
	Name        string  `json:"name"`
	Temperature float64 `json:"temperature"`
}

// Role is one LLM job, SkyrimNet style: a provider and a rotation of models used in turn.
type Role struct {
	Provider  string       `json:"provider"`
	Models    []ModelParam `json:"models"`
	MaxTokens int          `json:"max_tokens"`
	TimeoutS  int          `json:"timeout_s"`
	// (2.2.38) optional, per role: how hard a reasoning model thinks (low / medium / high; empty = the
	// provider's default), whether replies must be JSON (structured output where the provider supports it), and
	// how many times a failed call is tried again
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	JSONOutput      bool   `json:"json_output,omitempty"`
	Retries         int    `json:"retries,omitempty"`
	// v1.0 fields, read once for migration
	Model       string  `json:"model,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
}

type ActionSetting struct {
	Enabled bool `json:"enabled"`
}

// MemWeights: SkyrimNet's retrieval score weights.
type MemWeights struct {
	Semantic  float64 `json:"semantic"`
	Temporal  float64 `json:"temporal"`
	Actor     float64 `json:"actor"`
	Emotional float64 `json:"emotional"`
	Location  float64 `json:"location"`
	Keyword   float64 `json:"keyword"`
}

type Config struct {
	Port      int                      `json:"port"`
	Providers []Provider               `json:"providers"`
	Roles     map[string]Role          `json:"roles"` // SkyrimNet's LLM roles: default, meta, combat, ... (roleDefs)
	Actions   map[string]ActionSetting `json:"actions"`

	// Keys (Windows virtual-key codes)
	KeyMenu int `json:"key_menu"`
	KeyTalk int `json:"key_talk"`
	// (2.1.36) the key that talks to the person you face (the TALK prompt): F by default, which uses the game's own
	// TALK prompt; any other key talks to them straight away (no game prompt shown)
	KeyNPCTalk int `json:"key_npc_talk"`
	// (2.1.37) the game HUD style for each kind of notice (Settings > Notices)
	NoticeAction  string `json:"notice_action"`
	NoticePicture string `json:"notice_picture"`
	NoticeInfo    string `json:"notice_info"`
	KeyPTT        int    `json:"key_ptt"`

	// Behaviour
	MuteVanillaSpeech  bool                   `json:"mute_vanilla_speech"`
	VanillaMute        string                 `json:"vanilla_mute"`       // whose vanilla lines are muted: persistent | talked | all | none
	TranscribeVanilla  bool                   `json:"transcribe_vanilla"` // write down what NPCs actually say (speech-to-text on the game's audio)
	MutePain           bool                   `json:"mute_pain"`
	HearingRadius      float64                `json:"hearing_radius"`
	EmbeddedActions    bool                   `json:"embedded_actions"`
	ActionsEnabled     bool                   `json:"actions_enabled"`
	ActionScaffold     bool                   `json:"action_scaffold"`     // (2.1.37) more than one action per line, via a second action call
	ActionScaffoldMax  int                    `json:"action_scaffold_max"` // most actions one line can run (default 3)
	Subtitles          bool                   `json:"subtitles"`
	GameMaster         bool                   `json:"game_master"`
	GMInterval         int                    `json:"gm_interval_s"`
	GMMaxLines         int                    `json:"gm_max_lines"`
	DefaultTone        string                 `json:"default_tone"` // tone of lines without one (1.5): not cheerful
	ToneVoices         bool                   `json:"tone_voices"`
	FaceAnims          bool                   `json:"face_anims"`    // mouth and mood facial clips while an AI line plays (best effort)
	FaceTalk           string                 `json:"face_talk"`     // "anim@dict" for talking
	FaceMoods          map[string]string      `json:"face_moods"`    // mood -> "anim@dict"      // each line's tone changes how TTS says it
	NearbyRadius       float64                `json:"nearby_radius"` // 1.8: only NPCs this close (m) make AI lines and are heard
	Plugins            map[string]PluginState `json:"plugins"`
	Formation          string                 `json:"formation"`            // 2.0.19: loose | line | column | wedge | circle
	FormationSpacing   float64                `json:"formation_spacing"`    // metres between companions
	CompanionPace      string                 `json:"companion_pace"`       // auto (your pace) | walk | run | sprint
	TTSPrices          map[string]float64     `json:"tts_prices,omitempty"` // 2.0.17: $ per 1M characters, per TTS provider (for the cost estimate)             // Plugin Hub (1.13)
	WorldEvents        bool                   `json:"world_events"`         // 1.13: crashes, burnouts, bikers coming off... NPCs react
	WorldEventsOff     []string               `json:"world_events_off"`     // catalog ids switched off
	CalmNear           bool                   `json:"calm_near"`            // standing close isn't a provocation
	GMFollowers        bool                   `json:"gm_followers"`         // the Game Master has followers/bodyguards talk
	GMFollowersS       int                    `json:"gm_followers_s"`       // every N seconds (10-60)
	GMFollowersChance  float64                `json:"gm_followers_chance"`  // 1.25: chance a companion speaks at each check-in (0-1, scaled by traits)
	RadioVoiceBoost    float64                `json:"radio_voice_boost"`
	FollowerLeashM     int                    `json:"follower_leash_m"`
	GroupChatter       bool                   `json:"group_chatter"`         // 1.27: group chats talk on their own now and then
	PersistAfterDeath  bool                   `json:"persist_after_death"`   // 2.0.5: a persistent NPC who dies stays dead (memories, narration, archived chat)
	MeetupRadiusM      float64                `json:"meetup_radius_m"`       // 1.31: NPC-to-NPC meetups happen when you're this close to the place
	MeetupWindowH      float64                `json:"meetup_window_h"`       // 1.31: ... within this many game hours after the time
	GroupChatterMin    int                    `json:"group_chatter_min"`     // ... at most every N minutes      // 1.26: a follower busy with something else is free within this radius     // 1.25: NPCs in your car talk this much louder over the radio (1 = off)
	MeetingWaypoint    bool                   `json:"meeting_waypoint"`      // 1.14: a meeting sets the map waypoint
	BizEvents          bool                   `json:"biz_events"`            // (2.1.60) IntelEngine events at your workplaces
	BizEventEveryMin   int                    `json:"biz_event_every_min"`   // (2.1.60) at most one per place this often
	BioBlocksPerLine   int                    `json:"bio_blocks_per_line"`   // (2.1.58) extra bio parts per dialogue line, in turn (0 = the whole bio)
	QuickBios          bool                   `json:"quick_bios"`            // 1.15: Meta role sketches ambient NPCs before they talk
	BioBudget          int                    `json:"bio_budget"`            // 2.0.31: bios started per 5 minutes at most (the person you talk to always gets one)
	BridgeLines        bool                   `json:"bridge_lines"`          // 1.16: a real game line while the AI reply is made
	NativePrompt       bool                   `json:"native_prompt"`         // 1.16: the game's "TALK" prompt on the person you face
	NativeMenu         bool                   `json:"native_menu"`           // 1.16: F3 menu rows in the game's own list menu
	NativeBlips        bool                   `json:"native_blips"`          // 1.16: contacts' homes and meetings as map blips (experimental)
	VoiceDesign        bool                   `json:"voice_design"`          // 1.15.1: design Inworld/ElevenLabs voices from speech styles
	VoiceDesignFirst   bool                   `json:"voice_design_first"`    // a designed voice before a cloned one
	VoiceDesignMatch   float64                `json:"voice_design_match"`    // share a designed voice at this fit (0-1), else design a new one
	VoiceDesignPerHour int                    `json:"voice_design_per_hour"` // at most this many new designs an hour
	Stealth            bool                   `json:"stealth"`               // 1.6: sneaking hides who you are from NPCs who haven't spotted you
	VoiceMemoryDays    float64                `json:"voice_memory_days"`     // NPCs who heard you speak recognise your voice for N game days
	SpeechNoise        bool                   `json:"speech_noise"`          // speaking while hidden draws unaware NPCs to the voice
	PhoneAnim          bool                   `json:"phone_anim"`            // F2 also plays the player's phone animation (it opens the game's blank phone)
	GameLines          string                 `json:"game_lines"`            // 1.10: off | short | all: NPCs say real recorded lines (their own voice) instead of TTS
	Thoughts           bool                   `json:"thoughts"`              // 1.17: every line comes with an inner thought (kept, indexed, shown back)
	ThoughtsKept       int                    `json:"thoughts_kept"`         // thoughts kept per NPC (default 15)
	ThoughtChance      int                    `json:"thought_chance"`        // (2.1.28) % of lines that come with a thought (default 35)
	DialectPass        bool                   `json:"dialect_pass"`          // 1.17: each line is re-said through the speaker's speech style (1.28: the Universal Translator page; off by default)
	TranslatorScenes   bool                   `json:"translator_scenes"`     // 1.28: ... Game Master scenes too
	TranslatorExtra    string                 `json:"translator_extra"`      // 1.28: the player's own extra instructions for it
	SelfTalk           bool                   `json:"self_talk"`             // 1.17: people alone mutter to themselves now and then
	SelfTalkS          int                    `json:"self_talk_s"`           // at most one every N seconds
	PlaceChatter       bool                   `json:"place_chatter"`         // 1.17: how much people talk follows the place and their role
	StaffInitiative    bool                   `json:"staff_initiative"`      // 1.17: people at work start conversations with customers
	Customers          bool                   `json:"customers"`             // (2.2.11) walk-in customers for customer-facing roles
	QuestPlaceRadius   float64                `json:"quest_place_radius"`    // (2.2.13) "at the place" for mission steps: within this many metres
	QuestMinTripM      float64                `json:"quest_min_trip_m"`      // (2.2.14) a job's start and end places at least this far apart
	CustomerEveryMin   float64                `json:"customer_every_min"`    // about one per employee every N real minutes
	CustomerMaxAt      int                    `json:"customer_max_at"`       // at most this many at one place at once
	CustomerCarPct     int                    `json:"customer_car_pct"`      // % who come by car (park 70-100 m off)
	CustomerOutsidePct int                    `json:"customer_outside_pct"`  // % who aren't from around here
	WeatherReactions   bool                   `json:"weather_reactions"`     // 1.17: people react when the weather changes
	ShoutRadius        float64                `json:"shout_radius"`          // 1.17: a shout reaches this far (m)
	VoiceOcclusion     bool                   `json:"voice_occlusion"`
	ThreatEvents       bool                   `json:"threat_events"`        // 1.21: IS_PED_RESPONDING_TO_THREAT as a native event (opt-in)
	LoadViceHook       bool                   `json:"load_vicehook"`        // 1.19: load plugins\ViceNet\vicehook\ViceHook.dll next to VISE (spawning through it)      // 1.17: voices behind walls, doors, car windows or out of sight are muffled
	Diaries            bool                   `json:"diaries"`              // 1.23: NPCs write diary entries
	DiaryMinutes       int                    `json:"diary_minutes"`        // 1.23: at most one entry per person per (real minutes)
	FollowerDetourS    int                    `json:"follower_detour_s"`    // 1.22: a follower off on a LocalInteraction comes back after this
	HeadLook           bool                   `json:"head_look"`            // 1.16.3: talkers turn their head to who they talk to
	LipsyncGame        bool                   `json:"lipsync_game"`         // 1.9: mouths move with the game's own visemes (a silent vanilla line under the AI voice)
	Visemes            bool                   `json:"visemes"`              // mouths follow the TTS audio's own word timing (Inworld, ElevenLabs)
	STTNameHints       bool                   `json:"stt_name_hints"`       // send nearby names to external speech-to-text
	STTNameHintsLocal  bool                   `json:"stt_name_hints_local"` // ... and to local Whisper (off: it can turn a line into "3.")
	SpeakerStrictness  string                 `json:"speaker_strictness"`   // chatty, balanced, strict
	MaxChainDepth      int                    `json:"max_chain_depth"`      // NPC-to-NPC replies in a row
	MaxRecentSpeech    int                    `json:"max_recent_speech"`    // lines from triggers/reactions/replies per window
	RecentSpeechWinS   int                    `json:"recent_speech_window_s"`
	KeyContinue        int                    `json:"key_continue"`    // continue the scene (0 = none; menu works too)
	DecisionMoods      bool                   `json:"decision_moods"`  // the decision model sets NPC moods
	GameMoods          bool                   `json:"game_moods"`      // (2.1.95) moods from what happens to them in the game, with reactions
	GameMoodFaces      bool                   `json:"game_mood_faces"` // (2.2.1) their face shows that mood (the game's facial moods)
	EmoteVerify        bool                   `json:"emote_verify"`    // 1.7: the vision role checks emotes it sees played and fixes wrong labels
	PairedAnims        string                 `json:"paired_anims"`    // 2.0.21: two-person animations (pairedanim.go), one per line
	TakeoverCars       bool                   `json:"takeover_cars"`   // 2.0.21: a visitor's car takes an ordinary traffic car's place
	MeetupBlips        bool                   `json:"meetup_blips"`    // 2.0.21: a named map icon on every planned meetup (gone an hour after)
	WorkplaceBlips     bool                   `json:"workplace_blips"` // (2.2.4) a blue map icon on every place you have people working at
	HostileGunPct      int                    `json:"hostile_gun_pct"` // (2.2.6) a hostile visitor (nemesis, payback) comes guns out this often; else fists first
	// (2.2.5) quests (phase 1)
	QuestsEnabled                 bool             `json:"quests_enabled"`
	QuestMaxActive                int              `json:"quest_max_active"`
	QuestMaxPending               int              `json:"quest_max_pending"`
	QuestOfferExpiration          int              `json:"quest_offer_expiration_minutes"` // game minutes to answer an offer
	QuestMaxReward                int              `json:"quest_max_reward"`
	QuestLedgerRewards            bool             `json:"quest_ledger_rewards_enabled"`
	QuestRelationshipConsequences bool             `json:"quest_relationship_consequences_enabled"`
	QuestAutoTrack                bool             `json:"quest_auto_track"`
	QuestNotifications            bool             `json:"quest_notifications_enabled"`
	QuestAllowMultipleActive      bool             `json:"quest_allow_multiple_active"`
	QuestDebug                    bool             `json:"quest_debug_enabled"`
	QuestIntel                    bool             `json:"quest_intel_enabled"` // (2.2.7) IntelEngine writes jobs your contacts offer you
	QuestIntelMinutes             int              `json:"quest_intel_minutes"` // (2.2.7) real minutes between IntelEngine's job offers (at least)
	QuestInPerson                 bool             `json:"quest_in_person"`     // (2.2.38) people you know ask you for help face to face
	QuestInPersonCooldownMin      int              `json:"quest_in_person_cooldown_min"`
	CompanionCasualQuests         bool             `json:"companion_casual_quests"` // (2.2.39) companions can ask for small things in person and be part of jobs (never receiving)
	MeetupIcon                    string           `json:"meetup_icon"`             // location | objective | dot
	CompanionIcon                 string           `json:"companion_icon"`          // location | objective | dot
	CompanionIconColour           string           `json:"companion_icon_colour"`   // friendly | yellow | blue | green | none
	BoneLipsync                   bool             `json:"bone_lipsync"`            // 2.0.21: the jaw moves with the AI voice (face rig, experimental)
	PreferBankVoice               bool             `json:"prefer_bank_voice"`       // 2.1.71: Inworld/ElevenLabs: a person with a game voice-bank recording speaks with its clone, before a designed or first voice
	OutfitKeep                    bool             `json:"outfit_keep"`             // 2.1.74: companions keep their outfit (put back on when it's gone)
	OutfitEnv                     bool             `json:"outfit_env"`              // 2.1.74: companions dress for the place (OutfitRules)
	OutfitEnvSay                  bool             `json:"outfit_env_say"`          // 2.1.74: ... and say so
	OutfitRules                   []OutfitRule     `json:"outfit_rules"`            // 2.1.74
	OutfitJudge                   bool             `json:"outfit_judge"`            // 2.1.75: people change by themselves when their clothes don't suit the place
	OutfitJudgeSay                bool             `json:"outfit_judge_say"`        // 2.1.75: ... and say so
	OutfitJudgeOthers             bool             `json:"outfit_judge_others"`     // 2.1.75: also people talking with the player (not just companions)
	OutfitJudgeGapMin             float64          `json:"outfit_judge_gap_min"`    // 2.1.75: at most one check every N minutes
	OutfitJudgeChance             float64          `json:"outfit_judge_chance"`     // 2.1.75: when someone would change, how often they really do
	BankMakeRoom                  bool             `json:"bank_make_room"`          // 2.1.73: at the plan's voice limit, ViceNet's own older voices make way for voice-bank clones
	VoiceBankVotes                int              `json:"voice_bank_votes"`        // 2.1.73: how many of someone's lines must agree on a voice bank before it's theirs
	LipsyncDelayMs                int              `json:"lipsync_delay_ms"`        // 2.1.71: VISE starts a line's audio this long after it's asked to; the mouth waits as long
	LipsyncStrength               int              `json:"lipsync_strength"`        // 2.1.71: how far mouths open and shape (%)
	AIOn                          bool             `json:"ai_on"`                   // 2.0.89: the master switch: off, no AI calls at all
	CompanionsCarShoot            bool             `json:"companions_car_shoot"`    // (2.1.28) companions riding with you shoot from the car in your fights
	CompanionCombatNav            bool             `json:"companion_combat_nav"`    // (2.1.38) in a fight companions keep to the player's side
	CombatLeashM                  int              `json:"combat_leash_m"`          // farther than this from the player in a fight: brought back
	CombatBackM                   int              `json:"combat_back_m"`           // brought back to this distance, then they fight on
	CopsTargetComps               bool             `json:"cops_target_companions"`  // (2.1.41) your enemies (the police too) fight your companions too
	PartnerRels                   map[string]int64 `json:"partner_rels,omitempty"`  // (2.1.39) the story partner's relationship group per player model, learned in game
	ExpPlayerRelGroup             bool             `json:"exp_player_rel_group"`    // (2.1.28 experimental) companions join the player's relationship group while theirs
	CompanionsDrawGuns            bool             `json:"companions_draw_guns"`    // 2.1: companions draw their guns when the player does
	HotWordMemories               bool             `json:"hot_word_memories"`       // 2.0.95: words many people overuse go into everyone's memory; off by default
	TalkPromptMode                string           `json:"talk_prompt_mode"`        // 2.0.92: what the TALK prompt (F) does: "textbox" (open it, them picked) or "voice" (pick them for voice chat)
	NPCOutfitVision               bool             `json:"npc_outfit_vision"`       // (2.1.28) the Vision model reads what kept NPCs wear (when no mod sent their pieces)
	PlayerOutfitVision            bool             `json:"player_outfit_vision"`    // 2.0.90: the Vision model reads what the player wears (once per outfit)
	CarStopEvents                 bool             `json:"car_stop_events"`         // 2.0.90: refuel / repair / respray events
	AreaEvents                    bool             `json:"area_events"`             // 2.1.2: county / town / district crossings are events
	StartupNPCWipe                string           `json:"startup_npc_wipe"`        // 2.1.12: off | half | 75 | all of the non-persistent people at game start
	SubsOffscreenBottom           bool             `json:"subs_offscreen_bottom"`   // 2.1.12: a nearby NPC's line moves to the bottom when they're off screen (off: it isn't shown)
	AreaReactions                 bool             `json:"area_reactions"`          // 2.1.2: a companion speaks up on a county or town change
	NPCManage                     bool             `json:"npc_manage"`              // 2.0.26: MANAGE in the corner menu (2.0.88: companions only, no PERSIST)
	NPCManageRange                float64          `json:"npc_manage_range"`        // 2.0.88: how close (m) you stand to a companion for MANAGE
	GamePhone                     bool             `json:"game_phone"`              // 2.0.28: the F2 phone drawn inside the game phone (VISE 0.4's phone app shell)
	SubtitleMode                  string           `json:"subtitle_mode"`           // overhead (AI lines of NPCs on screen above their head) or bottom
	OverheadHeight                float64          `json:"overhead_height"`         // metres above the NPC's position (about the top of the head = 1.0)
	OverheadSize                  float64          `json:"overhead_size"`           // text size
	OverheadMaxDist               float64          `json:"overhead_max_dist"`       // further than this: at the bottom
	OverheadVanilla               bool             `json:"overhead_vanilla"`
	OverheadMinAlpha              float64          `json:"overhead_min_alpha"` // overhead text at the max distance: this opaque (0..1)   // also the game's own lines (as written down)
	KnowledgeMax                  int              `json:"knowledge_max"`      // at most this many World Knowledge entries per prompt
	KnowledgeNearby               bool             `json:"knowledge_nearby"`   // NPCs know the named places around them
	KnowledgeBudget               int              `json:"knowledge_budget"`   // 2.0.11: at most this many characters of world knowledge per prompt
	LoreEnabled                   bool             `json:"lore_enabled"`       // 2.0.11: the Leonida lore pack (world_knowledge)
	GMReactions                   bool             `json:"gm_reactions"`       // nearby NPCs react to game lines and events on their own
	GMReactChance                 float64          `json:"gm_react_chance"`    // 0..1 per line/event
	GMReactGapS                   int              `json:"gm_react_gap_s"`     // at least this many seconds between reactions
	Narration                     bool             `json:"narration"`
	NarrationSpoken               bool             `json:"narration_spoken"`
	WitnessReactions              bool             `json:"witness_reactions"`
	EventTTLMinutes               int              `json:"event_ttl_minutes"`
	MetricTemperature             bool             `json:"metric_temperature"`

	// Voice
	TTSEngine      string   `json:"tts_engine"` // windows | openai | elevenlabs | inworld | gemini | piper | qwen3tts | off
	TTSProvider    string   `json:"tts_provider"`
	TTSModel       string   `json:"tts_model"`
	MaleVoices     []string `json:"male_voices"`
	FemaleVoices   []string `json:"female_voices"`
	NarratorVoice  string   `json:"narrator_voice"`
	ElevenLabsKey  string   `json:"elevenlabs_key"`
	Volume         float64  `json:"volume"`
	NarratorVolume float64  `json:"narrator_volume"` // 1.19
	STTProvider    string   `json:"stt_provider"`
	STTModel       string   `json:"stt_model"`
	STTLanguage    string   `json:"stt_language"`

	// SkyrimNet-style systems
	UseDecisions      bool              `json:"use_decisions"`        // Decisions LLM picks who you talk to / who speaks next
	SpeakerFollowUps  int               `json:"speaker_follow_ups"`   // max extra NPC lines after one exchange (0 = off)
	Emotes            bool              `json:"emotes"`               // NPCs may play an emote with their line
	EmoteMetaPick     bool              `json:"emote_meta_pick"`      // the Meta LLM picks among the best name matches
	OmnisightItems    bool              `json:"omnisight_items"`      // list the objects, goods and prices around (1.5)
	OmnisightInterval int               `json:"omnisight_interval_s"` // screenshot + vision description every N s (0 = off)
	AutoBios          bool              `json:"auto_bios"`            // write a character profile the first time you talk to someone
	MemorySummaries   bool              `json:"memory_summaries"`     // turn conversations into lasting memories
	LogVanillaSpeech  bool              `json:"log_vanilla_speech"`
	PlayerItems       []string          `json:"player_items"`         // the player's items ViceNet tracks (for giving to NPCs)
	PlayerBio         map[string]string `json:"player_bio,omitempty"` // 1.23: the player character's bio
	SetupDone         bool              `json:"setup_done"`           // 1.23: the setup wizard was finished or skipped
	PlayerName        string            `json:"player_name"`          // empty = Jason/Lucia from the game

	// v1.2 framework
	ConfigVersion               string              `json:"config_version"`
	PromptCaching               bool                `json:"prompt_caching"` // SkyrimNet cache layout + cache_control breakpoints
	TriggersEnabled             bool                `json:"triggers_enabled"`
	TriggerStates               map[string]bool     `json:"trigger_states"`      // trigger name -> enabled (overrides the file)
	TalkPackage                 bool                `json:"talk_package"`        // NPCs stop, face and follow who they talk to
	TalkPackageIdleS            int                 `json:"talk_package_idle_s"` // removed after this many seconds without a line
	CausalContext               bool                `json:"causal_context"`      // (2.2.28) a line's prompt has what they saw happen (15 min) and where their things came from
	GMDevelopments              bool                `json:"gm_developments"`
	SituationalAwareness        bool                `json:"situational_awareness"`          // (2.2.29) activity recognition, involvement, situation in prompts
	RelProgression              bool                `json:"relationship_progression"`       // (2.2.29) trust, respect, loyalty and the reward ledger
	RelRewards                  map[string]RelDelta `json:"relationship_rewards,omitempty"` // (2.2.29) overrides of the reward table, by kind
	NPCNeeds                    bool                `json:"npc_needs"`                      // (2.2.29) companions' hunger, boredom, stress... (deterministic)
	ConversationOffers          bool                `json:"conversation_offers"`            // (2.2.29) invitations and favors asked and answered in conversation
	ActivitySuggestCooldownMin  int                 `json:"activity_suggest_cooldown_min"`  // (2.2.29) minutes between a companion's suggestions
	StaffSandbox                bool                `json:"staff_sandbox"`                  // (2.2.29) occupation-based staff activity at work
	CompanionStealth            bool                `json:"companion_stealth"`              // (2.2.31) party stealth: whispering, fewer lines, crouch-follow
	CarFollowSupervisor         bool                `json:"car_follow_supervisor"`          // (2.2.31) FollowInCar driven by ViceNet.asi's supervisor (off: the old 6 s orders)
	CarFollowTask               string              `json:"car_follow_task"`                // (2.2.31) coord (default) | follow | escort
	CarFollowSupervisorOverflow bool                `json:"car_follow_supervisor_overflow"` // (2.2.31) the overflow car on the supervisor too (off until proven)
	// (2.2.37) the dialogue context compiler (ctxcompile.go)
	CtxOptimize       bool `json:"ctx_optimize"`        // compact, budgeted dialogue context (off: the old prompts, unchanged)
	CtxBudgetDefault  int  `json:"ctx_budget_default"`  // standard line (tokens)
	CtxBudgetSimple   int  `json:"ctx_budget_simple"`   // greetings, short replies
	CtxBudgetAmbient  int  `json:"ctx_budget_ambient"`  // NPC to NPC, muttering
	CtxBudgetTask     int  `json:"ctx_budget_task"`     // quests, business, staff, clothes, money
	CtxBudgetComplex  int  `json:"ctx_budget_complex"`  // groups, history, hard decisions
	CtxDynamicActions bool `json:"ctx_dynamic_actions"` // only the relevant actions (off: every eligible one, compact)
	CtxMaxActions     int  `json:"ctx_max_actions"`     // relevant actions for a normal line
	// (2.2.39) action retrieval, all tunable: how much each signal counts, what's required, how many get in
	RetrWExplicit          float64            `json:"retr_w_explicit"`     // what was just said to them
	RetrWRequest           float64            `json:"retr_w_request"`      // the open request being followed up
	RetrWConversation      float64            `json:"retr_w_conversation"` // the last lines of the conversation
	RetrWEntity            float64            `json:"retr_w_entity"`       // places and people just named
	RetrWCommitment        float64            `json:"retr_w_commitment"`   // what's on their mind / their situation
	RetrWState             float64            `json:"retr_w_state"`        // what they're doing (a tie-breaker)
	RetrConvoLines         int                `json:"retr_convo_lines"`    // how many recent lines count as the conversation
	RetrRequiredAt         float64            `json:"retr_required_at"`    // an explicit match this strong is required on the list
	RetrMinScore           float64            `json:"retr_min_score"`      // below this an action never gets in
	RetrRelativeCut        float64            `json:"retr_relative_cut"`   // and not below this share of the best match's score
	RetrCapSimple          int                `json:"retr_cap_simple"`
	RetrCapAmbient         int                `json:"retr_cap_ambient"`
	RetrCapStandard        int                `json:"retr_cap_standard"`
	RetrCapTask            int                `json:"retr_cap_task"`
	RetrCapComplex         int                `json:"retr_cap_complex"`
	RetrBias               map[string]float64 `json:"retr_bias,omitempty"`              // per action: added to its score (+ favours, - holds back)
	CtxMaxMemories         int                `json:"ctx_max_memories"`                 // memories for a normal line
	CtxMaxExchanges        int                `json:"ctx_max_exchanges"`                // recent exchanges in the history
	CtxKnowledge           bool               `json:"ctx_knowledge"`                    // world knowledge, retrieved by what's said
	CtxConditionalVehicles bool               `json:"ctx_conditional_vehicles"`         // cars around only when it's about cars or they're in one
	CtxConditionalEnv      bool               `json:"ctx_conditional_env"`              // things and spots around only when it's about them
	CtxDebug               bool               `json:"ctx_debug"`                        // keep each compiled prompt (and the old one) for Debug → Context
	StaffActivityWeights   map[string]float64 `json:"staff_activity_weights,omitempty"` // (2.2.28) GameMaster scenes start from what both people saw lately, not talked about yet
	MemoryMaxRecall        int                `json:"memory_max_recall"`
	MemoryConcurrency      int                `json:"memory_concurrency"`
	MemMaxGapS             int                `json:"mem_max_gap_s"`          // a segment closes after this quiet time
	MemMaxSegmentS         int                `json:"mem_max_segment_s"`      // ... or when it is this long
	MemMinSegmentS         int                `json:"mem_min_segment_s"`      // shorter segments are dropped
	MemMaxEvents           int                `json:"mem_max_events"`         // ... or has this many events
	MemMinEvents           int                `json:"mem_min_events"`         // segments with fewer are dropped
	MemPersistImportance   int                `json:"mem_persist_importance"` // (2.2.40) an event this important (0-10) makes a memory
	MemDiaryImportance     int                `json:"mem_diary_importance"`   // (2.2.40) ... this important: a note for their next diary entry
	MemDecayDays           float64            `json:"mem_decay_days"`
	MemSimilarityThreshold float64            `json:"mem_similarity_threshold"`
	MemMinRelevance        float64            `json:"mem_min_relevance"`
	MemWeights             MemWeights         `json:"mem_weights"`
	MemorySearchQuery      bool               `json:"memory_search_query"` // the meta role writes the memory search query
	EmbeddingProvider      string             `json:"embedding_provider"`  // "local" or a provider id with /embeddings
	EmbeddingModel         string             `json:"embedding_model"`
	WhisperAutoStart       bool               `json:"whisper_auto_start"` // run the bundled whisper.cpp server with ViceNet
	WhisperModel           string             `json:"whisper_model"`      // ggml model file name
	WhisperPort            int                `json:"whisper_port"`
	WhisperGPU             bool               `json:"whisper_gpu"`     // download the CUDA build
	VoiceCloning           bool               `json:"voice_cloning"`   // clone NPC voices from their reference WAVs (Inworld/ElevenLabs)
	HarvestSamples         bool               `json:"harvest_samples"` // record vanilla NPC lines as reference WAVs
	VoiceSampling          bool               `json:"voice_sampling"`
	FeedY                  float64            `json:"feed_y"`          // where phone-style notifications start (0..1 of the screen)
	KeyPhone               int                `json:"key_phone"`       // opens the ViceNet phone (Messages)
	KeyGameMenu            int                `json:"key_game_menu"`   // 2.0.87: opens ViceNet's settings page in the game (its own key, not the Mods page's F10)
	GMTexts                bool               `json:"gm_texts"`        // the Game Master has contacts text you
	GMTextMinutes          int                `json:"gm_text_minutes"` // at most one Game Master text every N minutes
	GameNotices            bool               `json:"game_notices"`    // game-style help box and phone notifications      // ask NPCs to say a few of their own lines to clone their voice
	GameVoiceFX            bool               `json:"game_voice_fx"`   // AI voices treated to sound like the game's dialogue
	InworldModel           string             `json:"inworld_model"`
	GeminiTTSModel         string             `json:"gemini_tts_model"`     // 2.0.49: Gemini TTS model
	GeminiTTSLang          string             `json:"gemini_tts_lang"`      // language code ("" = the model works it out)
	GeminiTTSStyle         string             `json:"gemini_tts_style"`     // base spoken style for every line
	GeminiMaleVoices       []string           `json:"gemini_male_voices"`   // the voices men are given (empty = all male voices)
	GeminiFemaleVoices     []string           `json:"gemini_female_voices"` // the voices women are given
	ElevenLabsModel        string             `json:"elevenlabs_model"`
	APICallbacksOnly       bool               `json:"api_local_only"` // the ViceNet API only answers this PC (always true)

	// v1.3: persistent NPCs, relationships, location, combat
	SaveChain                string            `json:"save_chain"`                  // persistent NPCs, memories and relationships belong to one save chain
	PersistFriends           bool              `json:"persist_friends"`             // friends of the player become persistent
	PersistFriendsOfContacts bool              `json:"persist_friends_of_contacts"` // acquaintances of persistent NPCs do too
	AcquaintanceAt           float64           `json:"acquaintance_at"`             // familiarity for "acquaintance"
	FriendAt                 float64           `json:"friend_at"`                   // familiarity for "friend" (with liking > 0)
	ConfidantFam             int               `json:"confidant_familiarity"`       // 2.0.64: familiarity for "confidant" (the player only)
	ConfidantAff             int               `json:"confidant_affinity"`          // 2.0.64: liking for "confidant"
	KeepAliveMax             int               `json:"keep_alive_max"`              // persistent NPCs kept from despawning at once
	NameTag                  bool              `json:"name_tag"`                    // "Name, Local" over the game's interaction prompt
	NameTagX                 float64           `json:"name_tag_x"`
	NameTagY                 float64           `json:"name_tag_y"`
	CombatChatter            bool              `json:"combat_chatter"` // NPCs keep talking during fights
	CombatChatterS           int               `json:"combat_chatter_s"`
	DevBridge                bool              `json:"dev_bridge"`       // (2.1.51) use VISE DevBridge to check ViceNet's work
	DevBridgeURL             string            `json:"dev_bridge_url"`   // default http://127.0.0.1:19660
	DevBridgeToken           string            `json:"dev_bridge_token"` // vise.ini's [dev_bridge] token, when set
	PhoneGlassFoot           string            `json:"phone_glass_foot"` // (2.1.51) "x y w h", 0..1 of the window; empty: measured
	PhoneGlassCar            string            `json:"phone_glass_car"`
	PhoneGlassFP             string            `json:"phone_glass_fp"`
	NameGen                  bool              `json:"name_gen"`                 // (2.1.50) the AI adds new names while you play
	NameGenEveryMin          int               `json:"name_gen_every_min"`       // minutes of play between batches
	NameGenCount             int               `json:"name_gen_count"`           // names per batch
	DynamicBios              bool              `json:"dynamic_bios"`             // 2.0.53: companions' bios rewritten once per in-game day
	CompKnowMoney            bool              `json:"comp_know_money"`          // 2.0.56: companions know how much money the player has
	CombatState              bool              `json:"combat_state"`             // 2.0.66: fighters react to their fight instead of chatting
	ModelPerSpeaker          bool              `json:"model_per_speaker"`        // 2.0.71: each character keeps one model of a role's list (prompt cache)
	Qwen3TTSModel            string            `json:"qwen3tts_model"`           // 2.0.71: local Qwen3-TTS: "0.6B" or "1.7B" (Base, clones from references)
	CompanionsFight          bool              `json:"companions_fight"`         // 2.0.72: every companion (not only bodyguards) joins your fights
	KeepPassengerSeat        bool              `json:"keep_passenger_seat"`      // 2.0.72: lose the struggle for the wheel as their passenger: kept in your seat
	OverflowCars             bool              `json:"overflow_cars"`            // 2.1.81: your car is full: the rest follow in one of their cars
	OutsideSeats             bool              `json:"outside_seats"`            // 2.1.81: companions may ride on a car's outside seats (hood, back)
	CompanionMenu            bool              `json:"companion_menu"`           // "Companion" beside the game's Greet / Taunt on your companions
	BackGuns                 bool              `json:"back_guns"`                // companions' put-away long guns shown on their backs, on the game's strap (on by default since 2.2.4)
	CompanionCarMPH          int               `json:"companion_car_mph"`        // 2.1.85: how fast companions drive after you in their own car (mph)
	CompanionCarRush         bool              `json:"companion_car_rush"`       // 2.1.88: through lights and round traffic instead of stopping
	CrouchSilence            bool              `json:"crouch_silence"`           // 2.1.90: companions keep quiet while you crouch
	CrouchHearPct            int               `json:"crouch_hear_pct"`          // 2.1.90: crouched, your voice carries this % of the usual distance
	HostilesInvestigate      bool              `json:"hostiles_investigate"`     // 2.1.90: hostiles come to look when they hear voices
	CompanionCatchUpM        int               `json:"companion_catch_up_m"`     // 2.0.75: a companion further than this is brought to you (0 = never)
	KeepFirstVoice           bool              `json:"keep_first_voice"`         // 2.0.76: an NPC keeps the voice they were first heard in
	NewVoiceOnPersist        bool              `json:"new_voice_on_persist"`     // 2.0.76: except: a new voice when they become persistent
	Language                 string            `json:"language"`                 // 2.0.76: what NPCs speak and the interface is shown in (code: en, es...)
	VISESpatialVoices        bool              `json:"vise_spatial_voices"`      // 2.0.86: NPC voices through VISE 0.5's spatial audio when it's there
	MeetBlips                bool              `json:"meet_blips"`               // 2.0.86: meet-ups get a temporary map blip (not the waypoint)
	Qwen3TTSPort             int               `json:"qwen3tts_port"`            // its local server's port (127.0.0.1)
	Qwen3TTSLanguage         string            `json:"qwen3tts_language"`        // English, Spanish... or Auto
	Qwen3TTSStream           bool              `json:"qwen3tts_stream"`          // 2.1.65: lines start playing as Qwen3-TTS makes them (faster-qwen3-tts)
	Qwen3TTSPocketFallback   bool              `json:"qwen3tts_pocket_fallback"` // 2.1.65: Pocket-TTS speaks when Qwen3-TTS can't
	LearnVoiceBanks          bool              `json:"learn_voice_banks"`        // 2.1.65: tie each ped to the game voice bank it speaks with (speech line hook)
	VoiceBankURL             string            `json:"voice_bank_url"`           // 2.1.67: where the voice-bank recordings are downloaded from
	VoiceBankAuto            bool              `json:"voice_bank_auto"`          // 2.1.67: downloaded and installed by itself when they're missing
	VoiceBankRefs            string            `json:"voice_bank_refs"`          // 2.1.65: folder (or .rar) of the voice-bank reference WAVs; "" = ViceNet\voices\bank
	PocketTTSPort            int               `json:"pockettts_port"`           // 2.1.14: the local Pocket-TTS server's port (127.0.0.1)
	PocketTTSClone           bool              `json:"pockettts_clone"`          // clone people from their recordings (off: stock voices only)
	PocketTTSThreads         int               `json:"pockettts_threads"`        // CPU threads it may use
	LivingWorld              bool              `json:"living_world"`             // 2.1.21: run RageMC's Leonida Living World script (off by default)
	HFToken                  string            `json:"hf_token"`                 // a Hugging Face read token (Pocket-TTS's voice-cloning weights are gated)
	CompanionScript          string            `json:"companion_script"`         // 2.0.57: "bodyguard" (default) or "follow": the in-game script a companion runs
	CompKnowCar              bool              `json:"comp_know_car"`            // 2.0.56: companions know whether the player's car is stolen
	FollowerIdleS            int               `json:"follower_idle_s"`          // 2.0.53: at most one unprompted companion line every N s when nothing is happening
	CarFollowNearS           int               `json:"car_follow_near_s"`        // 2.0.50: companions following in their car get a new destination every N s within 100 m
	CarFollowMidS            int               `json:"car_follow_mid_s"`         // ... within 300 m
	CarFollowFarS            int               `json:"car_follow_far_s"`         // ... further off
	GoOverRangeM             int               `json:"go_over_range_m"`          // 2.0.50: GoOver reaches people and things within this many metres
	GoOverReturnM            int               `json:"go_over_return_m"`         // a companion who went over follows again once you're this far from them
	StreetLabels             map[string]string `json:"street_labels"`            // street hash -> name
	PlayerActivities         bool              `json:"player_activities"`        // short-lived events for what the player does
	DisabledNatives          []string          `json:"disabled_natives"`         // natives that faulted in this game build: never called again

	// Script labels: game script hash -> what it is (labelled ones are narrated as events)
	ScriptLabels map[string]string `json:"script_labels"`
	// Voice overrides: game voice hash (hex) -> TTS voice name
	VoiceOverrides map[string]string `json:"voice_overrides"`
}

func defaultProviders() []Provider {
	return []Provider{
		{ID: "openrouter", Name: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", NeedKey: true, Chat: true,
			Notes: "One key, hundreds of models. Get a key at openrouter.ai/keys."},
		{ID: "openrouter_decisions", Name: "OpenRouter Decisions API", BaseURL: "https://openrouter.ai/api/alpha", NeedKey: true, Decisions: true, KeyFrom: "openrouter",
			Notes: "TypeSafe Jev structured decisions (who speaks, who you talk to). Uses your OpenRouter key."},
		{ID: "custom_decisions", Name: "Custom Decisions API (local)", BaseURL: "http://localhost:5000/alpha", Decisions: true, Local: true,
			Notes: "Your own server that speaks the Decisions API (POST {base}/decisions, like OpenRouter's). For a plain chat model, pick that model's provider for the Decisions role instead."},
		{ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", NeedKey: true, Chat: true, STT: true, TTS: true,
			Notes: "Chat, speech-to-text (whisper-1, gpt-4o-mini-transcribe) and text-to-speech (gpt-4o-mini-tts, tts-1)."},
		{ID: "groq", Name: "Groq", BaseURL: "https://api.groq.com/openai/v1", NeedKey: true, Chat: true, STT: true,
			Notes: "Very fast chat and Whisper speech-to-text (whisper-large-v3-turbo)."},
		{ID: "deepseek", Name: "DeepSeek", BaseURL: "https://api.deepseek.com/v1", NeedKey: true, Chat: true},
		{ID: "nvidia", Name: "NVIDIA NIM", BaseURL: "https://integrate.api.nvidia.com/v1", NeedKey: true, Chat: true,
			Notes: "NVIDIA's hosted models (OpenAI-compatible). Get a free key (nvapi-...) at build.nvidia.com/settings. Free trial with rate limits."},
		{ID: "nanogpt", Name: "NanoGPT", BaseURL: "https://nano-gpt.com/api/v1", NeedKey: true, Chat: true,
			Notes: "Pay-as-you-go access to many models through one OpenAI-compatible key. Get a key at nano-gpt.com/api."},
		{ID: "lmstudio", Name: "LM Studio (local)", BaseURL: "http://localhost:1234/v1", Local: true, Chat: true,
			Notes: "Start LM Studio's local server (Developer tab)."},
		{ID: "ollama", Name: "Ollama (local)", BaseURL: "http://localhost:11434/v1", Local: true, Chat: true},
		{ID: "koboldcpp", Name: "KoboldCpp (local)", BaseURL: "http://localhost:5001/v1", Local: true, Chat: true},
		{ID: "llamacpp", Name: "llama.cpp server (local)", BaseURL: "http://localhost:8082/v1", Local: true, Chat: true,
			Notes: "Start llama-server with --port 8082 (the dashboard uses 8080)."},
		{ID: "kokoro", Name: "Kokoro-FastAPI (local TTS)", BaseURL: "http://localhost:8880/v1", Local: true, TTS: true,
			Notes: "Local OpenAI-compatible text-to-speech with many voices."},
		{ID: "whisper_local", Name: "ViceNet Whisper (bundled, local)", BaseURL: "http://127.0.0.1:8178/v1", Local: true, STT: true,
			Notes: "whisper.cpp, installed with one click on the Whisper page and started together with ViceNet. Free, offline."},
		{ID: "whisper", Name: "Other local Whisper server", BaseURL: "http://localhost:8000/v1", Local: true, STT: true,
			Notes: "Any OpenAI-compatible transcription server, e.g. speaches / faster-whisper-server."},
		{ID: "elevenlabs", Name: "ElevenLabs", BaseURL: "https://api.elevenlabs.io/v1", NeedKey: true, TTS: true,
			Notes: "Voice cloning from each NPC's reference WAV (Instant Voice Clone), very natural speech."},
		{ID: "inworld", Name: "Inworld TTS", BaseURL: "https://api.inworld.ai", NeedKey: true, TTS: true,
			Notes: "Paste the Base64 API key from platform.inworld.ai. Instant voice cloning from 5-15 s of an NPC's voice."},
		{ID: "gemini_tts", Name: "Gemini TTS (Google)", BaseURL: "https://generativelanguage.googleapis.com/v1beta", NeedKey: true, TTS: true,
			Notes: "A Gemini API key from aistudio.google.com/apikey. 30 voices; each line's tone becomes how it's spoken."},
		{ID: "custom", Name: "Custom (OpenAI-compatible)", BaseURL: "http://localhost:5000/v1", Chat: true, STT: true, TTS: true},
	}
}

func defaultConfig() *Config {
	c := &Config{
		Port:                          8080,
		Providers:                     defaultProviders(),
		Roles:                         defaultRoles(),
		Actions:                       map[string]ActionSetting{},
		Plugins:                       map[string]PluginState{"kidnap": {Enabled: true}, "syndicate": {Enabled: true}}, // 2.0.21: idle unless their VIper mod runs
		KeyMenu:                       0x72,                                                                            // F3
		KeyNPCTalk:                    0x46,
		NoticeAction:                  "tip",
		NoticePicture:                 "card",
		NoticeInfo:                    "help",
		KeyTalk:                       0,    // none: F3 opens the text box (F4 is the game's)
		KeyPTT:                        0x4E, // N
		MuteVanillaSpeech:             true,
		VanillaMute:                   "persistent",
		TranscribeVanilla:             true,
		MutePain:                      false,
		HearingRadius:                 30,
		EmbeddedActions:               true,
		ActionsEnabled:                true,
		ActionScaffoldMax:             3,
		Subtitles:                     true,
		GameMaster:                    true,
		GMInterval:                    45, // 1.16.2: twice as often
		GMMaxLines:                    6,
		DefaultTone:                   "neutral",
		ToneVoices:                    true,
		FaceAnims:                     true,
		FaceTalk:                      "mic_chatter@mp_facial",
		FaceMoods:                     defaultFaceMoods(),
		NearbyRadius:                  16,
		WorldEvents:                   true,
		CalmNear:                      true,
		GMFollowers:                   true,
		GMFollowersS:                  35,
		BioBudget:                     10,
		GMFollowersChance:             0.6,
		RadioVoiceBoost:               1.25,
		FollowerLeashM:                100,
		GroupChatter:                  true,
		GroupChatterMin:               45, // (2.0.62) was 8
		MeetupRadiusM:                 150,
		PersistAfterDeath:             true,
		MeetupWindowH:                 4,
		MeetingWaypoint:               true,
		QuickBios:                     true,
		BioBlocksPerLine:              3,
		BridgeLines:                   false,
		NativePrompt:                  true,
		NativeMenu:                    false,
		NativeBlips:                   false,
		VoiceDesign:                   true,
		VoiceDesignFirst:              true,
		VoiceDesignMatch:              0.7,
		VoiceDesignPerHour:            60,
		Stealth:                       true,
		VoiceMemoryDays:               3,
		LipsyncGame:                   true,
		HeadLook:                      true,
		FollowerDetourS:               120,
		Diaries:                       true,
		DiaryMinutes:                  30,
		Thoughts:                      true,
		OverheadVanilla:               true,
		ThoughtsKept:                  15,
		ThoughtChance:                 35,
		DialectPass:                   false,
		TranslatorScenes:              true,
		SelfTalk:                      true,
		SelfTalkS:                     45,
		PlaceChatter:                  true,
		StaffInitiative:               true,
		Customers:                     true,
		QuestPlaceRadius:              200,
		QuestMinTripM:                 500,
		CustomerEveryMin:              4,
		CustomerMaxAt:                 2,
		CustomerCarPct:                35,
		CustomerOutsidePct:            10,
		WeatherReactions:              true,
		ShoutRadius:                   40,
		VoiceOcclusion:                true,
		Visemes:                       true,
		STTNameHints:                  true,
		SpeakerStrictness:             "balanced",
		MaxChainDepth:                 3,
		MaxRecentSpeech:               10,
		RecentSpeechWinS:              60,
		DecisionMoods:                 true,
		GameMoods:                     true,
		GameMoodFaces:                 true,
		EmoteVerify:                   true,
		SubtitleMode:                  "overhead", // (2.0.62) ViceNet's own subtitles again (not the game's)
		PairedAnims:                   defaultPairedAnims,
		TakeoverCars:                  true,
		MeetupBlips:                   true,
		WorkplaceBlips:                true, // (2.2.4)
		HostileGunPct:                 60,   // (2.2.6)
		QuestsEnabled:                 true, // (2.2.5)
		QuestMaxActive:                3,
		QuestMaxPending:               5,
		QuestOfferExpiration:          240,
		QuestMaxReward:                25000,
		QuestLedgerRewards:            true,
		QuestRelationshipConsequences: true,
		QuestAutoTrack:                true,
		QuestNotifications:            true,
		QuestAllowMultipleActive:      true,
		QuestIntel:                    true, // (2.2.7)
		QuestIntelMinutes:             40,   // (2.2.7)
		QuestInPerson:                 true, // (2.2.38)
		QuestInPersonCooldownMin:      45,
		CompanionCasualQuests:         true, // (2.2.39)
		MeetupIcon:                    "location",
		CompanionIcon:                 "location",
		CompanionIconColour:           "friendly",
		BoneLipsync:                   true, // (2.1.71) FaceEngine lip sync
		LipsyncDelayMs:                95,
		PreferBankVoice:               true,
		VoiceBankVotes:                1,
		OutfitKeep:                    true,
		OutfitEnv:                     true,
		OutfitEnvSay:                  true,
		OutfitRules:                   defaultOutfitRules(),
		OutfitJudge:                   true,
		OutfitJudgeSay:                true,
		OutfitJudgeOthers:             true,
		OutfitJudgeGapMin:             8,
		OutfitJudgeChance:             1,
		LipsyncStrength:               100,
		AIOn:                          true,
		CompanionsDrawGuns:            true,
		BackGuns:                      true, // (2.2.4)
		CompanionsCarShoot:            true,
		TalkPromptMode:                "textbox",
		PlayerOutfitVision:            true,
		NPCOutfitVision:               true,
		CarStopEvents:                 true,
		AreaEvents:                    true,
		StartupNPCWipe:                "half",
		SubsOffscreenBottom:           true,
		AreaReactions:                 true,
		NPCManage:                     false, // (2.0.89) off by default
		PhoneAnim:                     true,  // (2.0.89) on by default: the player holds the phone (stand_cellphone, 2.0.86)
		NPCManageRange:                2.5,
		GamePhone:                     true,
		OverheadHeight:                1.15,
		OverheadSize:                  0.021,
		OverheadMaxDist:               18,
		OverheadMinAlpha:              0.2,
		KnowledgeMax:                  12,
		KnowledgeNearby:               true,
		KnowledgeBudget:               1600,
		LoreEnabled:                   true,
		CompKnowMoney:                 true,
		CombatState:                   true,
		ModelPerSpeaker:               true,
		Qwen3TTSModel:                 "0.6B",
		CompanionsFight:               true,
		CompanionCombatNav:            true,
		CombatLeashM:                  10,
		CombatBackM:                   4,
		CopsTargetComps:               true,
		KeepPassengerSeat:             true,
		CompanionMenu:                 true,
		OverflowCars:                  true,
		CompanionCarMPH:               55, // (2.2.31) a ceiling now, not the speed they try to hold
		CompanionCarRush:              true,
		CrouchSilence:                 true,
		CrouchHearPct:                 45,
		HostilesInvestigate:           true,
		CompanionCatchUpM:             75,
		KeepFirstVoice:                true,
		Language:                      "en",
		VISESpatialVoices:             true,
		MeetBlips:                     true,
		Qwen3TTSPort:                  8890,
		Qwen3TTSLanguage:              "English",
		Qwen3TTSStream:                true,
		Qwen3TTSPocketFallback:        true,
		LearnVoiceBanks:               true,
		VoiceBankURL:                  defaultVoiceBankURL,
		VoiceBankAuto:                 true,
		PocketTTSPort:                 8891,
		PocketTTSClone:                true,
		PocketTTSThreads:              2,
		CompanionScript:               "bodyguard",
		CompKnowCar:                   true,
		GMReactions:                   true,
		GMReactChance:                 1.0, // 1.16.2: as many reactions as possible
		GMReactGapS:                   5,
		Narration:                     true,
		NarrationSpoken:               false,
		WitnessReactions:              true,
		EventTTLMinutes:               8,
		MetricTemperature:             false,
		TTSEngine:                     "windows",
		TTSProvider:                   "openai",
		TTSModel:                      "gpt-4o-mini-tts",
		Volume:                        1.3, // 1.19: 30% louder by default
		NarratorVolume:                1.0,
		STTProvider:                   "whisper_local",
		STTModel:                      "whisper-1",
		STTLanguage:                   "en",
		ScriptLabels:                  map[string]string{},
		VoiceOverrides:                map[string]string{},
		UseDecisions:                  true,
		SpeakerFollowUps:              2,
		Emotes:                        true,
		EmoteMetaPick:                 true,
		OmnisightItems:                true,
		OmnisightInterval:             180,
		AutoBios:                      true,
		MemorySummaries:               true,
		LogVanillaSpeech:              true,
		PlayerItems:                   []string{"phone", "wallet", "sunglasses", "car keys"},
		ConfigVersion:                 version,
		PromptCaching:                 true,
		TriggersEnabled:               true,
		TriggerStates:                 map[string]bool{},
		TalkPackage:                   true,
		CausalContext:                 true,
		SituationalAwareness:          true,
		RelProgression:                true,
		NPCNeeds:                      true,
		ConversationOffers:            true,
		ActivitySuggestCooldownMin:    25,
		StaffSandbox:                  true,
		CompanionStealth:              true,
		CarFollowSupervisor:           true,
		CtxOptimize:                   true, CtxBudgetDefault: 2000, CtxBudgetSimple: 800, CtxBudgetAmbient: 1200, CtxBudgetTask: 3000, CtxBudgetComplex: 4500,
		RetrWExplicit: 3.5, RetrWRequest: 2.5, RetrWConversation: 2.0, RetrWEntity: 1.0, RetrWCommitment: 0.7, RetrWState: 0.3, // (2.2.39)
		RetrConvoLines: 8, RetrRequiredAt: 2.5, RetrMinScore: 2.5, RetrRelativeCut: 0.4,
		RetrCapSimple: 3, RetrCapAmbient: 4, RetrCapStandard: 6, RetrCapTask: 10, RetrCapComplex: 12,
		CtxDynamicActions: true, CtxMaxActions: 8, CtxMaxMemories: 4, CtxMaxExchanges: 8, CtxKnowledge: true, CtxConditionalVehicles: true, CtxConditionalEnv: true,
		CarFollowTask:            "coord",
		GMDevelopments:           true,
		TalkPackageIdleS:         40, // (2.2.26) a 30-45 s grace after each line (was 10)
		MemoryMaxRecall:          5,
		MemoryConcurrency:        3,
		MemMaxGapS:               240,
		MemMaxSegmentS:           1200,
		MemMinSegmentS:           0,
		MemMaxEvents:             80,
		MemMinEvents:             5,
		MemPersistImportance:     5,
		MemDiaryImportance:       3,
		MemDecayDays:             14,
		MemSimilarityThreshold:   0.0,
		MemMinRelevance:          0.12,
		MemWeights:               MemWeights{Semantic: 0.45, Temporal: 0.15, Actor: 0.15, Emotional: 0.05, Location: 0.10, Keyword: 0.10},
		EmbeddingProvider:        "local",
		EmbeddingModel:           "text-embedding-3-small",
		WhisperAutoStart:         true,
		WhisperModel:             "ggml-base.en.bin",
		WhisperPort:              8178,
		VoiceCloning:             true,
		HarvestSamples:           true,
		VoiceSampling:            true,
		FeedY:                    0.30,
		KeyPhone:                 0, // (2.1.65) no F2: the ViceNet app on the game's phone
		KeyGameMenu:              0, // (2.1.29) no key: the settings page is on VISE's Mods page (F10) and the dashboard
		GMTexts:                  true,
		GMTextMinutes:            45, // (2.0.62) was 15
		GameNotices:              true,
		GameVoiceFX:              true,
		InworldModel:             "inworld-tts-2-flash",
		GeminiTTSModel:           "gemini-3.8-flash-tts",
		GeminiTTSLang:            "en-US",
		GeminiTTSStyle:           "A street-level Vice City local talking, not performing; natural, unscripted",
		ElevenLabsModel:          "eleven_flash_v2_5",
		APICallbacksOnly:         true,
		SaveChain:                "default",
		PersistFriends:           true,
		PersistFriendsOfContacts: true,
		AcquaintanceAt:           3,
		FriendAt:                 10,
		ConfidantFam:             40,
		ConfidantAff:             75,
		KeepAliveMax:             32, // (2.1.74) was 16
		NameTag:                  true,
		NameTagX:                 0.962,
		NameTagY:                 0.941,
		CombatChatter:            true,
		CombatChatterS:           4,
		NameGen:                  true,
		DevBridge:                true,
		NameGenEveryMin:          60,
		NameGenCount:             30,
		FollowerIdleS:            240,
		CarFollowNearS:           5,
		CarFollowMidS:            10,
		CarFollowFarS:            20,
		GoOverRangeM:             200,
		GoOverReturnM:            200,
		StreetLabels:             map[string]string{},
		PlayerActivities:         true,
	}
	for _, a := range actionDefs {
		c.Actions[a.Name] = ActionSetting{Enabled: a.DefaultOn}
	}
	return c
}

var (
	cfgMu   sync.RWMutex
	cfg     *Config
	cfgPath string
)

// maskedKeysLost: providers whose key an older version had saved masked (shown on the dashboard once).
var maskedKeysLost []string

func loadConfig(dir string) {
	cfgPath = filepath.Join(dir, "config.json")
	c := defaultConfig()
	b, err := os.ReadFile(cfgPath)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		if bb, e2 := os.ReadFile(cfgPath + ".bak"); e2 == nil {
			logf("config.json missing or empty: using config.json.bak")
			b, err = bb, nil
		}
	}
	if err == nil {
		// Decoding into the default slice would reuse its elements (and their fields): start empty;
		// missing presets are added back below.
		c.Providers = nil
		if err := json.Unmarshal(b, c); err != nil {
			logf("config.json can't be read (%v); using defaults and keeping a copy as config.bad.json", err)
			_ = os.WriteFile(filepath.Join(dir, "config.bad.json"), b, 0o644)
			c = defaultConfig()
		}
	}
	// New presets added in later versions; keep the user's keys and URLs for known ones.
	have := map[string]bool{}
	for _, p := range c.Providers {
		have[p.ID] = true
	}
	for _, p := range defaultProviders() {
		if !have[p.ID] {
			c.Providers = append(c.Providers, p)
		}
	}
	for _, a := range actionDefs {
		if _, ok := c.Actions[a.Name]; !ok {
			c.Actions[a.Name] = ActionSetting{Enabled: a.DefaultOn}
		}
	}
	migrateRoles(c)
	if c.ScriptLabels == nil {
		c.ScriptLabels = map[string]string{}
	}
	if c.VoiceOverrides == nil {
		c.VoiceOverrides = map[string]string{}
	}
	if c.StreetLabels == nil {
		c.StreetLabels = map[string]string{}
	}
	if c.SaveChain == "" {
		c.SaveChain = "default"
	}
	if versionLess(c.ConfigVersion, "1.3") {
		c.NameTag, c.CombatChatter, c.PlayerActivities, c.PersistFriends, c.PersistFriendsOfContacts = true, true, true, true, true
		if c.AcquaintanceAt == 0 {
			c.AcquaintanceAt, c.FriendAt, c.KeepAliveMax, c.CombatChatterS, c.NameTagX, c.NameTagY = 3, 10, 16, 9, 0.985, 0.80
		}
	}
	if c.TriggerStates == nil {
		c.TriggerStates = map[string]bool{}
	}
	if versionLess(c.ConfigVersion, "1.2") {
		// v1.2: the bundled local Whisper becomes the default speech-to-text (when no OpenAI key is set),
		// the ElevenLabs key moves to the ElevenLabs provider.
		hasOpenAI := false
		for i, p := range c.Providers {
			if p.ID == "openai" && p.APIKey != "" {
				hasOpenAI = true
			}
			if p.ID == "elevenlabs" && p.APIKey == "" && c.ElevenLabsKey != "" {
				c.Providers[i].APIKey = c.ElevenLabsKey
			}
		}
		if !hasOpenAI && (c.STTProvider == "openai" || c.STTProvider == "") {
			c.STTProvider, c.STTModel = "whisper_local", "whisper-1"
		}
	}
	// GET_PED_MONEY faulted in build 1.0.2.1 (ViceHook.log, 2026-12-08): off from the start
	if versionLess(c.ConfigVersion, "1.3.1") {
		c.DisabledNatives = append(c.DisabledNatives, "0x45784518C096EBA4")
	}
	if versionLess(c.ConfigVersion, "1.5.0") {
		// 1.5: vanilla lines stay on; only persistent NPCs (whose voice is ViceNet's) are muted
		c.VanillaMute, c.TranscribeVanilla = "persistent", true
		c.GMReactions, c.GMReactChance, c.GMReactGapS = true, 0.45, 20
		c.LogVanillaSpeech = true
		c.KnowledgeMax, c.KnowledgeNearby = 12, true
		c.DefaultTone, c.ToneVoices = "neutral", true
		c.OmnisightItems = true
		c.FaceAnims, c.FaceTalk = true, "mic_chatter@mp_facial"
	}
	if versionLess(c.ConfigVersion, "1.6.0") {
		c.Stealth, c.VoiceMemoryDays, c.SpeechNoise = true, 3, false
		c.PhoneAnim, c.Visemes = false, true
		c.KeyContinue = 0
		c.STTNameHints, c.STTNameHintsLocal = true, false
		c.SpeakerStrictness, c.MaxChainDepth, c.MaxRecentSpeech, c.RecentSpeechWinS = "balanced", 3, 6, 60
		c.DecisionMoods = true
	}
	if versionLess(c.ConfigVersion, "1.7.0") {
		c.EmoteVerify, c.SubtitleMode, c.OverheadHeight, c.OverheadSize, c.OverheadMaxDist = true, "overhead", 1.15, 0.021, 18
	}
	switch c.GameLines {
	case "off", "short", "all":
	default:
		c.GameLines = "off"
	}
	if versionLess(c.ConfigVersion, "1.15.0") {
		c.QuickBios = true
	}
	if versionLess(c.ConfigVersion, "1.19.0") {
		if c.Volume > 0 && c.Volume <= 1.05 {
			c.Volume = math.Round(c.Volume*1.3*100) / 100 // NPC voices 30% louder
		}
		if c.NarratorVolume <= 0 {
			c.NarratorVolume = 1.0
		}
	}
	if c.Volume <= 0 {
		c.Volume = 1.3
	}
	if c.Volume > 3 {
		c.Volume = 3
	}
	if versionLess(c.ConfigVersion, "1.18.0") {
		c.OverheadVanilla = true // the game's own lines show over heads too
		if c.VoiceDesignPerHour < 60 {
			c.VoiceDesignPerHour = 60
		}
		c.BridgeLines = false // a game line in the NPC's game voice, then the AI line in another voice: off
	}
	if versionLess(c.ConfigVersion, "1.17.0") {
		c.Thoughts, c.ThoughtsKept, c.DialectPass, c.SelfTalk, c.SelfTalkS = true, 15, true, true, 45
		c.PlaceChatter, c.StaffInitiative, c.WeatherReactions, c.ShoutRadius, c.VoiceOcclusion = true, true, true, 40, true
		c.GMFollowers, c.GMFollowersS = true, 12 // followers and bodyguards talk far more
		migrateChattyPlugins(c)
		if c.MaxRecentSpeech < 10 {
			c.MaxRecentSpeech = 10 // more talk: reactions, muttering, staff, weather
		}
	}
	if c.ThoughtsKept <= 0 {
		c.ThoughtsKept = 15
	}
	if c.ThoughtsKept > 200 {
		c.ThoughtsKept = 200
	}
	if c.SelfTalkS < 15 {
		c.SelfTalkS = 15
	}
	if versionLess(c.ConfigVersion, "1.23.0") {
		c.Diaries, c.DiaryMinutes = true, 30
	}
	if c.FollowerDetourS <= 0 {
		c.FollowerDetourS = 120
	} else if c.FollowerDetourS < 10 {
		c.FollowerDetourS = 10
	} else if c.FollowerDetourS > 600 {
		c.FollowerDetourS = 600
	}
	if c.ShoutRadius < 10 {
		c.ShoutRadius = 40
	}
	if versionLess(c.ConfigVersion, "1.16.3") {
		c.HeadLook = true
	}
	if versionLess(c.ConfigVersion, "1.16.2") {
		// twice the Game Master, reactions as often as possible, faster combat chatter
		if c.GMInterval > 12 {
			c.GMInterval /= 2
		} else {
			c.GMInterval = 6
		}
		c.GMReactions, c.GMReactChance, c.GMReactGapS = true, 1.0, 5
		c.WitnessReactions = true
		c.CombatChatter, c.CombatChatterS = true, 4
	}
	if versionLess(c.ConfigVersion, "1.16.0") {
		c.BridgeLines, c.NativePrompt = true, true
	}
	if versionLess(c.ConfigVersion, "1.15.1") {
		c.VoiceDesign, c.VoiceDesignFirst, c.VoiceDesignMatch, c.VoiceDesignPerHour = true, true, 0.7, 20
	}
	if versionLess(c.ConfigVersion, "1.14.0") {
		c.MeetingWaypoint = true
	}
	if versionLess(c.ConfigVersion, "1.13.0") {
		c.WorldEvents, c.CalmNear, c.GMFollowers, c.GMFollowersS = true, true, true, 30
	}
	if c.GMFollowersS < 6 {
		c.GMFollowersS = 6
	}
	if versionLess(c.ConfigVersion, "1.23.0") {
		c.GMFollowersS = 45 // (1.23) followers were too chatty on the way somewhere
	}
	if c.GMFollowersS > 300 {
		c.GMFollowersS = 300
	}
	if versionLess(c.ConfigVersion, "2.0.5") {
		c.PersistAfterDeath = true
	}
	if versionLess(c.ConfigVersion, "2.0.31") || c.BioBudget <= 0 {
		if c.BioBudget <= 0 {
			c.BioBudget = 10
		}
	}
	if versionLess(c.ConfigVersion, "2.0.31") {
		// (2.0.31) companions talk more: a check-in every 35 s (was 45) with a better chance each time
		if c.GMFollowersS >= 45 {
			c.GMFollowersS = 35
		}
		if c.GMFollowersChance < 0.6 {
			c.GMFollowersChance = 0.6
		}
	}
	if versionLess(c.ConfigVersion, "2.0.28") {
		c.GamePhone = true // (2.0.28) the F2 phone inside the game phone, where VISE 0.4's phone app shell is there
	}
	if versionLess(c.ConfigVersion, "2.0.26") {
		c.NPCManage = true
	}
	if versionLess(c.ConfigVersion, "2.0.24") {
		c.BoneLipsync = false // (2.0.24) lip sync on the face rig: off unless switched on
	}
	if versionLess(c.ConfigVersion, "2.1.71") {
		// (2.1.71) lip sync works now (FaceEngine): on, with VISE's measured start delay
		c.BoneLipsync = true
		c.PreferBankVoice = true // the game's voice-bank recordings first
		if c.LipsyncDelayMs == 0 {
			c.LipsyncDelayMs = 95
		}
		if c.LipsyncStrength == 0 {
			c.LipsyncStrength = 100
		}
	}
	if versionLess(c.ConfigVersion, "2.1.74") && c.KeepAliveMax == 16 {
		c.KeepAliveMax = 32 // (2.1.74) 32 persistent people alive at once (16 was the old default)
	}
	if c.CompanionCarMPH <= 0 { // (2.1.85) companions' car speed (it was a fixed 40)
		c.CompanionCarMPH = 55
	}
	if versionLess(c.ConfigVersion, "2.1.88") && c.CompanionCarMPH == 60 { // (2.1.88) the old default 60 -> 100
		c.CompanionCarMPH = 100
	}
	if versionLess(c.ConfigVersion, "2.1.90") { // (2.1.90) crouching is stealth; hostiles listen
		c.CrouchSilence, c.HostilesInvestigate = true, true
		if c.CrouchHearPct <= 0 {
			c.CrouchHearPct = 45
		}
	}
	if versionLess(c.ConfigVersion, "2.1.88") { // (2.1.88) companions' cars don't stop for lights or traffic
		c.CompanionCarRush = true
	}
	if versionLess(c.ConfigVersion, "2.1.81") { // (2.1.81) the rest of your followers follow in another car when yours is full
		c.OverflowCars = true
	}
	if versionLess(c.ConfigVersion, "2.1.75") { // (2.1.75) people change by themselves when their clothes don't suit the place
		c.OutfitJudge, c.OutfitJudgeSay, c.OutfitJudgeOthers = true, true, true
		if c.OutfitJudgeGapMin <= 0 {
			c.OutfitJudgeGapMin = 8
		}
		if c.OutfitJudgeChance <= 0 {
			c.OutfitJudgeChance = 1
		}
	}
	if versionLess(c.ConfigVersion, "2.1.74") { // (2.1.74) ViceNet's own clothes
		c.OutfitKeep, c.OutfitEnv, c.OutfitEnvSay = true, true, true
		if len(c.OutfitRules) == 0 {
			c.OutfitRules = defaultOutfitRules()
		}
	}
	if versionLess(c.ConfigVersion, "2.1.73") && c.VoiceBankVotes == 0 {
		c.VoiceBankVotes = 1 // (2.1.73) one clearly tied line is enough; later lines can still change it
	}
	if versionLess(c.ConfigVersion, "2.0.22") {
		// (2.0.22) map icons for meetups and companions, lip sync on the face rig
		c.MeetupBlips = true
		c.MeetupIcon, c.CompanionIcon, c.CompanionIconColour = "location", "location", "friendly"
	}
	if versionLess(c.ConfigVersion, "2.0.21") {
		c.SubtitleMode = "native" // (2.0.20) the game's own subtitles; 2.0.20's check turned them back to overhead
		if strings.TrimSpace(c.PairedAnims) == "" {
			c.PairedAnims = defaultPairedAnims
		}
		c.TakeoverCars = true
		if c.Plugins == nil {
			c.Plugins = map[string]PluginState{}
		}
		for _, id := range []string{"kidnap", "syndicate"} { // they only do anything while their VIper mod runs
			if st, ok := c.Plugins[id]; !ok || !st.Enabled {
				st.Enabled = true
				c.Plugins[id] = st
			}
		}
	}
	if versionLess(c.ConfigVersion, "2.2.7") {
		c.QuestIntel, c.QuestIntelMinutes = true, 40 // (2.2.7) new
	}
	if versionLess(c.ConfigVersion, "2.2.6") {
		c.HostileGunPct = 60 // (2.2.6) new
	}
	if versionLess(c.ConfigVersion, "2.2.5") { // (2.2.5) quests: new settings at their defaults
		d := defaultConfig()
		c.QuestsEnabled, c.QuestMaxActive, c.QuestMaxPending, c.QuestOfferExpiration, c.QuestMaxReward = d.QuestsEnabled, d.QuestMaxActive, d.QuestMaxPending, d.QuestOfferExpiration, d.QuestMaxReward
		c.QuestLedgerRewards, c.QuestRelationshipConsequences, c.QuestAutoTrack, c.QuestNotifications, c.QuestAllowMultipleActive = d.QuestLedgerRewards, d.QuestRelationshipConsequences, d.QuestAutoTrack, d.QuestNotifications, d.QuestAllowMultipleActive
	}
	if versionLess(c.ConfigVersion, "2.2.4") {
		c.WorkplaceBlips = true // (2.2.4) new
		c.BackGuns = true       // (2.2.4) companions carry long guns on their backs: on by default now (it shipped off)
	}
	if versionLess(c.ConfigVersion, "2.1.92") {
		// (2.1.92) IntelEngine's attacks on by default, ambushes up to 10: settings still at the old defaults move
		// to the new ones
		if st, ok := c.Plugins["intel"]; ok && st.Settings != nil {
			for _, k := range []string{"story_ambush", "story_grudge", "story_hijack", "story_driveby", "story_police_hit", "story_companion_hit"} {
				if v, ok := st.Settings[k].(bool); ok && !v {
					delete(st.Settings, k)
				}
			}
			if v, ok := st.Settings["ambush_max"].(float64); ok && v == 2 {
				delete(st.Settings, "ambush_max")
			}
			c.Plugins["intel"] = st
		}
	}
	if versionLess(c.ConfigVersion, "2.1.40") {
		// (2.1.40) Agency's new, calmer defaults: settings still at the old default move to the new one (ones you
		// changed stay as you set them)
		if st, ok := c.Plugins["agency"]; ok && st.Settings != nil {
			for k, old := range map[string]float64{"interval_min": 8, "cooldown_min": 15, "cue_gap_s": 180, "npc_gap_min": 8, "forcing": 0.1, "queue_max": 4} {
				if v, ok := st.Settings[k].(float64); ok && v == old {
					delete(st.Settings, k)
				}
			}
			c.Plugins["agency"] = st
		}
	}
	if versionLess(c.ConfigVersion, "2.0.16") {
		// (2.0.16) Agency was far too eager (a topic every ~30 s): new pacing, real minutes
		if st, ok := c.Plugins["agency"]; ok && st.Settings != nil {
			for _, k := range []string{"interval_min", "cooldown_min", "cue_gap_s", "forcing"} {
				delete(st.Settings, k) // back to the new defaults
			}
			c.Plugins["agency"] = st
		}
		if st, ok := c.Plugins["hearts"]; ok && st.Settings != nil {
			if v, ok := st.Settings["decay_h"].(float64); ok && v <= 2 {
				delete(st.Settings, "decay_h")
			}
		}
	}
	if versionLess(c.ConfigVersion, "2.0.13") {
		// (2.0.13) the new Drunkness plugin starts on (switch it off on the Plugin Hub)
		if c.Plugins == nil {
			c.Plugins = map[string]PluginState{}
		}
		if _, ok := c.Plugins["drunk"]; !ok {
			c.Plugins["drunk"] = PluginState{Enabled: true, Settings: map[string]any{}}
		}
	}
	if versionLess(c.ConfigVersion, "2.0.53") {
		// (2.0.53) the new Carried weapons plugin starts on
		if c.Plugins == nil {
			c.Plugins = map[string]PluginState{}
		}
		if _, ok := c.Plugins["weapon"]; !ok {
			c.Plugins["weapon"] = PluginState{Enabled: true, Settings: map[string]any{}}
		}
	}
	if versionLess(c.ConfigVersion, "2.0.11") {
		c.KnowledgeBudget, c.LoreEnabled = 1600, true // (2.0.11) the Leonida lore pack
	}
	if versionLess(c.ConfigVersion, "1.28.0") {
		c.DialectPass = false // (1.28) the Universal Translator is opt-in now (its own page)
		c.TranslatorScenes = true
	}
	if versionLess(c.ConfigVersion, "1.27.0") {
		c.GroupChatter, c.GroupChatterMin = true, 8
	}
	if c.MeetupRadiusM < 20 || c.MeetupRadiusM > 2000 {
		c.MeetupRadiusM = 150
	}
	if c.MeetupWindowH <= 0 || c.MeetupWindowH > 48 {
		c.MeetupWindowH = 4
	}
	if c.FollowerLeashM < 10 || c.FollowerLeashM > 1000 {
		c.FollowerLeashM = 100
	}
	if versionLess(c.ConfigVersion, "1.26.1") {
		// (1.26.1) the Universal Translator moves to Gemini 3 Flash (preview); a model picked by hand stays
		if r, ok := c.Roles["UniversalTranslator"]; ok {
			for i := range r.Models {
				if r.Models[i].Name == "google/gemini-2.5-flash" {
					r.Models[i].Name = "google/gemini-3-flash-preview"
				}
			}
			c.Roles["UniversalTranslator"] = r
		}
	}
	if versionLess(c.ConfigVersion, "1.25.0") {
		c.GMFollowersChance, c.RadioVoiceBoost = 0.5, 1.25
	}
	if c.GMFollowersChance < 0 || c.GMFollowersChance > 1 {
		c.GMFollowersChance = 0.5
	}
	if c.RadioVoiceBoost < 1 || c.RadioVoiceBoost > 2 {
		c.RadioVoiceBoost = 1.25
	}
	if versionLess(c.ConfigVersion, "1.12.0") {
		c.OverheadMinAlpha = 0.2
	}
	if versionLess(c.ConfigVersion, "1.9.0") {
		c.LipsyncGame = true
	}
	if versionLess(c.ConfigVersion, "1.8.0") || c.NearbyRadius <= 0 {
		c.NearbyRadius = 16 // about a street and its sidewalks
	}
	if c.SubtitleMode == "native" {
		c.SubtitleMode = "overhead" // (2.0.62) the game's subtitles are gone: back to ViceNet's own (overhead + bottom)
	}
	if c.SubtitleMode != "overhead" && c.SubtitleMode != "bottom" && c.SubtitleMode != "off" && c.SubtitleMode != "npc" {
		c.SubtitleMode = "overhead"
	}
	if c.OverheadSize <= 0 {
		c.OverheadSize = 0.021
	}
	switch c.SpeakerStrictness {
	case "chatty", "balanced", "strict":
	default:
		c.SpeakerStrictness = "balanced"
	}
	if c.MaxChainDepth <= 0 {
		c.MaxChainDepth = 3
	}
	if c.RecentSpeechWinS <= 0 {
		c.RecentSpeechWinS = 60
	}
	if c.FaceMoods == nil {
		c.FaceMoods = defaultFaceMoods()
	}
	if c.GMReactChance < 0 || c.GMReactChance > 1 {
		c.GMReactChance = 0.45
	}
	if c.GMReactGapS < 3 {
		c.GMReactGapS = 5
	}
	switch c.VanillaMute {
	case "persistent", "talked", "all", "none":
	default:
		c.VanillaMute = "persistent"
	}
	c.MuteVanillaSpeech = c.VanillaMute != "none"
	if versionLess(c.ConfigVersion, "1.4.5") {
		c.HarvestSamples = true // on by default (1.4.5)
		c.GameVoiceFX = true
	}
	if versionLess(c.ConfigVersion, "1.3.4") {
		c.VoiceSampling = true
	}
	{ // (2.1.37) essential natives are never off (PLAYER_PED_ID was switched off after the game closed while it
		// ran: no world snapshot, no NPCs around, companions never restored)
		keep := c.DisabledNatives[:0]
		for _, n := range c.DisabledNatives {
			if !isEssentialNative(n) {
				keep = append(keep, n)
			}
		}
		c.DisabledNatives = keep
	}
	if c.CombatBackM <= 0 || c.CombatLeashM <= 0 { // (2.1.38) new settings
		c.CombatBackM, c.CombatLeashM = 4, 10
	}
	if c.ActionScaffoldMax <= 0 { // (2.1.37) new setting (off by default; 3 when on)
		c.ActionScaffoldMax = 3
	} else if c.ActionScaffoldMax > 5 {
		c.ActionScaffoldMax = 5
	}
	if c.NoticeAction == "" { // (2.1.37) new settings
		c.NoticeAction, c.NoticePicture, c.NoticeInfo = "tip", "card", "help"
	}
	c.KeyPhone = 0         // (2.1.65) the F2 phone key is gone: ViceNet's Messages are the ViceNet app on the game's phone
	if c.KeyNPCTalk == 0 { // (2.1.36) new setting: F, as it always was
		c.KeyNPCTalk = 0x46
	}
	if versionLess(c.ConfigVersion, "1.4.1") && c.KeyTalk == 0x73 {
		c.KeyTalk = 0 // F4 belongs to the game: F3 alone opens the text box
	}
	if versionLess(c.ConfigVersion, "1.4.0") {
		c.FeedY, c.KeyPhone, c.GMTexts, c.GMTextMinutes, c.GameNotices = 0.30, 0x71, true, 15, true
	}
	if versionLess(c.ConfigVersion, "1.3.2") && c.NameTagX == 0.985 && c.NameTagY == 0.80 {
		c.NameTagX, c.NameTagY = 0.962, 0.941 // 1.3.2: over the game's own STRANGER label
	}
	if versionLess(c.ConfigVersion, "1.3.2") && (c.InworldModel == "" || c.InworldModel == "inworld-tts-1.5-max") {
		c.InworldModel = "inworld-tts-2-flash"
	}
	// (2.0.51) retired model names: DeepSeek retired deepseek-chat / deepseek-reasoner on Jul 24, 2026 (deepseek-flash
	// is their successor); Inworld discontinued TTS-1 / 1-Max on Jun 15, 2026 and retires 1.5 Mini on Dec 15, 2026
	for name, r := range c.Roles {
		if r.Provider != "deepseek" {
			continue
		}
		changed := false
		for i := range r.Models {
			if m := r.Models[i].Name; m == "deepseek-chat" || m == "deepseek-reasoner" {
				r.Models[i].Name, changed = "deepseek-flash", true
			}
		}
		if changed {
			c.Roles[name] = r
			logf("role %s: DeepSeek retired deepseek-chat/deepseek-reasoner (Jul 24, 2026): now deepseek-flash", name)
		}
	}
	switch c.InworldModel {
	case "inworld-tts-1", "inworld-tts-1.5-mini":
		c.InworldModel = "inworld-tts-2-flash"
	case "inworld-tts-1-max":
		c.InworldModel = "inworld-tts-2"
	}
	if c.FollowerIdleS <= 0 { // 2.0.53
		c.FollowerIdleS = 240
	}
	if versionLess(c.ConfigVersion, "2.0.62") {
		// (2.0.62) phone texts much less often: at least 45 min between unprompted texts and group-chat chatter
		c.GMTextMinutes = max(c.GMTextMinutes, 45)
		c.GroupChatterMin = max(c.GroupChatterMin, 45)
		if c.SubtitleMode == "native" {
			c.SubtitleMode = "overhead"
		}
	}
	if c.ConfidantFam <= 0 {
		c.ConfidantFam = 40 // (2.0.64)
	}
	if c.ConfidantAff <= 0 || c.ConfidantAff > 100 {
		c.ConfidantAff = 75
	}
	if c.CompanionScript != "follow" {
		c.CompanionScript = "bodyguard" // (2.0.57) the companion script: bodyguard unless set to follow
	}
	if versionLess(c.ConfigVersion, "2.1.12") {
		if c.StartupNPCWipe == "" {
			c.StartupNPCWipe = "half"
		}
		c.SubsOffscreenBottom = true
	}
	if versionLess(c.ConfigVersion, "2.1.16") { // the GTA VI 1.0.2.1 paired-animation catalog (PR #3)
		switch strings.TrimSpace(c.PairedAnims) {
		case "", strings.TrimSpace(oldPairedAnims):
			c.PairedAnims = defaultPairedAnims // the old list, unchanged (its GTA V dictionaries aren't in this game)
		default:
			if !strings.Contains(c.PairedAnims, "0x2534f4cb") {
				c.PairedAnims = mergePairedCatalog(c.PairedAnims) // your own list stays; the catalog is added
			}
		}
	}
	if versionLess(c.ConfigVersion, "2.1.28") {
		// (2.1.28) memories half as often (and twice as long, in the prompt): the old defaults doubled; your own values stay
		if c.MemMaxGapS == 120 {
			c.MemMaxGapS = 240
		}
		if c.MemMaxSegmentS == 600 {
			c.MemMaxSegmentS = 1200
		}
		if c.MemMaxEvents == 40 {
			c.MemMaxEvents = 80
		}
		if c.MemMinEvents == 3 {
			c.MemMinEvents = 5
		}
		c.NPCOutfitVision = true // (2.1.28) new setting: on, as before
		c.CompanionsCarShoot = true
		if c.ThoughtChance == 0 {
			c.ThoughtChance = 35
		}
	}
	if versionLess(c.ConfigVersion, "2.1.58") { // (2.1.58: PR #6 lands here; it only changes lines still as they came)
		c.PairedAnims = fixPairedList(c.PairedAnims) // the game's own hug, kiss and handshake
	}
	if c.PocketTTSPort == 0 { // (2.1.14) Pocket-TTS's settings
		c.PocketTTSPort, c.PocketTTSClone, c.PocketTTSThreads = 8891, true, 2
	}
	if c.ConfigVersion == "2.1.12" {
		c.VISESpatialVoices = true // (2.1.13) 2.1.12 turned it off for a lag that came from the experimental lip sync: back on
	}
	if versionLess(c.ConfigVersion, "2.1.2") {
		c.AreaEvents, c.AreaReactions = true, true
	}
	if versionLess(c.ConfigVersion, "2.1") {
		c.CompanionsDrawGuns = true
	}
	if c.TalkPromptMode != "voice" {
		c.TalkPromptMode = "textbox" // (2.0.92) the default, as before 2.0.91
	}
	if versionLess(c.ConfigVersion, "2.0.90") {
		c.PlayerOutfitVision, c.CarStopEvents = true, true
	}
	if versionLess(c.ConfigVersion, "2.0.89") {
		c.PhoneAnim = true  // (2.0.89) the phone animation is right now (stand_cellphone): on by default
		c.NPCManage = false // (2.0.89) Manage companions: off by default
		c.AIOn = true
	}
	if versionLess(c.ConfigVersion, "2.0.88") && c.NPCManageRange == 0 {
		c.NPCManageRange = 2.5
	}
	if versionLess(c.ConfigVersion, "2.1.58") && c.BioBlocksPerLine == 0 {
		c.BioBlocksPerLine = 3 // (2.1.58) new setting
	}
	if versionLess(c.ConfigVersion, "2.1.53") && c.TalkPackageIdleS == 20 {
		c.TalkPackageIdleS = 10 // (2.1.53) people carry on after 10 s of quiet (the old default only; a value you set stays)
	}
	if versionLess(c.ConfigVersion, "2.2.26") && c.TalkPackageIdleS == 10 {
		c.TalkPackageIdleS = 40 // (2.2.26) people stay with who they talk to for 40 s after each line (the old default only)
	}
	if versionLess(c.ConfigVersion, "2.1.29") {
		c.KeyGameMenu = 0 // (2.1.29) F5 opening the settings page is gone
	}
	if versionLess(c.ConfigVersion, "2.0.86") {
		c.VISESpatialVoices = true
		c.MeetBlips = true
	}
	if versionLess(c.ConfigVersion, "2.0.76") {
		c.KeepFirstVoice = true // (2.0.76) voices don't change when someone becomes persistent
	}
	if versionLess(c.ConfigVersion, "2.0.75") {
		c.CompanionCatchUpM = 75 // (2.0.75) companions far behind are brought to you
	}
	if versionLess(c.ConfigVersion, "2.0.72") {
		c.CompanionsFight = true // (2.0.72) every companion joins your fights
		c.KeepPassengerSeat = true
	}
	if versionLess(c.ConfigVersion, "2.0.71") {
		c.ModelPerSpeaker = true // (2.0.71) one model per character: their prompt stays cached
		if c.Qwen3TTSModel == "" {
			c.Qwen3TTSModel, c.Qwen3TTSPort, c.Qwen3TTSLanguage = "0.6B", 8890, "English"
		}
	}
	if versionLess(c.ConfigVersion, "2.0.66") {
		c.CombatState = true // (2.0.66) fight reactions: on
	}
	if versionLess(c.ConfigVersion, "2.0.56") {
		c.CompKnowMoney, c.CompKnowCar = true, true // (2.0.56) companions know your money and whether your car is stolen
	}
	if versionLess(c.ConfigVersion, "2.0.53") && c.OmnisightInterval == 45 {
		c.OmnisightInterval = 180 // 2.0.53: once every 3 minutes (was the 45 s default)
	}
	if c.CarFollowNearS <= 0 || c.CarFollowMidS <= 0 || c.CarFollowFarS <= 0 { // 2.0.50
		c.CarFollowNearS, c.CarFollowMidS, c.CarFollowFarS = 5, 10, 20
	}
	if c.GoOverRangeM <= 0 || c.GoOverReturnM <= 0 {
		c.GoOverRangeM, c.GoOverReturnM = 200, 200
	}
	if c.GeminiTTSModel == "" { // 2.0.49: Gemini TTS settings for configs from before it existed
		c.GeminiTTSModel, c.GeminiTTSLang = "gemini-3.8-flash-tts", "en-US"
		c.GeminiTTSStyle = "A street-level Vice City local talking, not performing; natural, unscripted"
	}
	// Keys that 1.4.2 and older replaced with their masked form can't be recovered: clear them so the
	// dashboard asks for them again (instead of sending "••••abcd" and getting HTTP 401).
	for i := range c.Providers {
		if strings.Contains(c.Providers[i].APIKey, "••••") {
			logf("the %s API key was damaged by an older ViceNet (saved masked): please paste it again", c.Providers[i].Name)
			c.Providers[i].APIKey = ""
			maskedKeysLost = append(maskedKeysLost, c.Providers[i].Name)
		}
	}
	if strings.Contains(c.ElevenLabsKey, "••••") {
		c.ElevenLabsKey = ""
	}
	if strings.Contains(c.HFToken, "••••") {
		c.HFToken = ""
	}
	c.ConfigVersion = version
	cfgMu.Lock()
	cfg = c
	cfgMu.Unlock()
	saveConfig()
}

func saveConfig() {
	cfgMu.RLock()
	b, err := json.MarshalIndent(cfg, "", "  ")
	cfgMu.RUnlock()
	if err != nil {
		return
	}
	// Never write a masked key (a guard: they can only come from a display copy).
	if bytes.Contains(b, []byte("••••")) {
		logf("config: refusing to save masked API keys")
		return
	}
	tmp := cfgPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		logf("config: can't write %s: %v", tmp, err)
		return
	}
	if err := os.Rename(tmp, cfgPath); err != nil {
		// Windows refuses to replace a file another program has open (an editor, an antivirus scan): write it
		// in place instead, so nothing is lost.
		if err2 := os.WriteFile(cfgPath, b, 0o600); err2 != nil {
			logf("config: can't save %s: %v / %v", cfgPath, err, err2)
			return
		}
		_ = os.Remove(tmp)
	}
	// A second copy, so settings survive a damaged config.json.
	_ = os.WriteFile(cfgPath+".bak", b, 0o600)
}

// C returns a deep copy of the current settings (safe to read and to change without locks). Before 1.4.3 it was
// a shallow copy: changing a copy's Providers (the session log masks the keys) changed the real settings, and
// the next save wrote the masked keys ("••••abcd") into config.json. Keys were "forgotten" and the services
// answered HTTP 401.
func C() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cloneConfig(cfg)
}

func cloneConfig(src *Config) Config {
	c := *src
	c.Providers = append([]Provider(nil), src.Providers...)
	c.Roles = make(map[string]Role, len(src.Roles))
	for k, r := range src.Roles {
		r.Models = append([]ModelParam(nil), r.Models...)
		c.Roles[k] = r
	}
	c.Actions = make(map[string]ActionSetting, len(src.Actions))
	for k, v := range src.Actions {
		c.Actions[k] = v
	}
	cp := func(m map[string]string) map[string]string {
		if m == nil {
			return nil
		}
		o := make(map[string]string, len(m))
		for k, v := range m {
			o[k] = v
		}
		return o
	}
	c.StreetLabels, c.ScriptLabels, c.VoiceOverrides = cp(src.StreetLabels), cp(src.ScriptLabels), cp(src.VoiceOverrides)
	if src.TriggerStates != nil {
		c.TriggerStates = make(map[string]bool, len(src.TriggerStates))
		for k, v := range src.TriggerStates {
			c.TriggerStates[k] = v
		}
	}
	c.MaleVoices = append([]string(nil), src.MaleVoices...)
	c.FemaleVoices = append([]string(nil), src.FemaleVoices...)
	c.PlayerItems = append([]string(nil), src.PlayerItems...)
	c.DisabledNatives = append([]string(nil), src.DisabledNatives...)
	return c
}

func updateConfig(f func(c *Config)) {
	cfgMu.Lock()
	f(cfg)
	cfgMu.Unlock()
	saveConfig()
	onConfigChanged()
}

func providerByID(id string) (Provider, bool) {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	for _, p := range cfg.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// nearbyR: how close an NPC must be to make AI lines and be heard (m).
func nearbyR() float64 {
	r := C().NearbyRadius
	if r < 5 {
		r = 16
	}
	return r
}

// versionLess compares dotted versions numerically ("1.10.0" is newer than "1.9.0"; "" is oldest).
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}
