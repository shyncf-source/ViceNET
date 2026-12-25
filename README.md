![Cover Image](assets/cover.png)
# ViceNet
[![Version](https://img.shields.io/github/v/release/trevaun23/ViceNET?style=for-the-badge&label=Version&color=0078D4)](https://github.com/trevaun23/ViceNET/releases/latest)
[![Total Downloads](https://img.shields.io/github/downloads/trevaun23/ViceNET/total?style=for-the-badge&label=Downloads&color=brightgreen)](https://github.com/trevaun23/ViceNET/releases)
[![Join Community](https://img.shields.io/badge/Fluxer-Join%20Community-8557D3?style=for-the-badge)](https://fluxer.gg/3O0Ld3NX)

<h2 align="center">Gameplay Showcase</h2>

<p align="center">
  <a href="https://youtu.be/fKSPGksc2Ko">
    <img src="https://img.youtube.com/vi/fKSPGksc2Ko/maxresdefault.jpg" alt="ViceNET Gameplay Showcase" width="800">
  </a>
</p>

<p align="center">
  <a href="https://youtu.be/fKSPGksc2Ko">
    <img src="https://img.shields.io/badge/YouTube-Watch%20Showcase-FF0000?style=for-the-badge&logo=youtube&logoColor=white" alt="Watch Showcase">
  </a>
</p>
**AI NPCs for GTA VI story mode.** Talk to anyone in Vice City by typing or with your microphone, and they answer
out loud, remember you, text you, come over and get on with their own lives.

[**⬇ Download the latest release**](../../releases/latest) · [Changelog](CHANGELOG.md) · [Actions](docs/ACTIONS.md) · [Triggers](docs/TRIGGERS.md) · [API](docs/API.md)

Current version: **2.2.37**

---

## What is ViceNet?

ViceNet gives every person in GTA VI's story mode a mind of their own. Walk up to anyone and talk: they work out
that you're talking to them, answer in a voice that fits who they are, and act on what they say. They follow you,
give you a ride, call the cops, throw hands, hand you their number. The people you get to know become persistent
characters with a name, a bio, a daily schedule, memories and relationships that carry over between sessions.
They text you on ViceNet's phone, show up where you'd expect them, and talk among themselves while you're around.

ViceNet follows the design of [SkyrimNet](https://github.com/FatelessAI/SkyrimNet-GamePlugin): LLM roles,
Jinja prompts, YAML actions and triggers, decorators, an event bus and a memory system. It brings that design to
GTA VI through the VISE plugin loader. Everything is visible and editable on a local dashboard, and other mods
can extend it through an HTTP API.

> Story mode only. ViceNet never touches GTA Online, never decrypts game archives and never extracts keys.
> Everything it does in the game goes through VISE's public plugin API and the game's own natives.

---

## Contents

- [Get started](#get-started)
  - [Install](#install)
  - [Choosing an AI](#choosing-an-ai)
- [Highlights](#highlights)
- [How it works](#how-it-works)
- [What leaves your computer (privacy)](#what-leaves-your-computer-privacy)
- [Documentation](#documentation)
- [Requirements](#requirements)
- [The Setup Wizard in detail](#the-setup-wizard-in-detail)
- [Controls](#controls)
- [The dashboard](#the-dashboard)
- [AI providers (LLMs)](#ai-providers-llms)
- [Voices (text-to-speech) and speech-to-text](#voices-text-to-speech-and-speech-to-text)
- [Game voice banks (npc_refs.rar)](#game-voice-banks-npc_refsrar)
- [Bundled voice library](#bundled-voice-library)
- [Settings](#settings)
- [Gameplay systems](#gameplay-systems)
- [Content](#content)
- [For mod authors: the ViceNet API](#for-mod-authors-the-vicenet-api)
- [Files and folders](#files-and-folders)
- [How it's built](#how-its-built)
- [Building from source](#building-from-source)
- [Limits: what isn't possible](#limits-what-isnt-possible)
- [Troubleshooting](#troubleshooting)
- [Contributing and support](#contributing-and-support)
- [Credits and licences](#credits-and-licences)
- [Licence](#licence)

---

## Get started

### Install

You need GTA VI (story mode) on any **VIctory-based build** (larp, Ignition or another) with **VISE** installed in it (see [Requirements](#requirements)). **Where ViceNet goes:** find `vise_core.dll` in your build. The `plugins` folder next to it is where mods go, and where ViceNet goes. In most builds now `vise_core.dll` and `plugins` sit in the build folder itself (`<build folder>\plugins\`); in others they're in `bin` (`<build folder>\bin\plugins\`) or a fork folder such as `vodka\bin`. The installer finds all of these.

1. **Download** `ViceNet-2.2.37-vise.zip` from the [Releases](../../releases/latest) page and unzip it anywhere.
2. **Close the game and run `install.bat`** from the unzipped folder. It looks for `vise_core.dll` (in the build folder, its `bin`, or a fork folder) and installs into the `plugins` folder next to it. It searches next to the zip, the running game, your usual folders, the top of each drive. If it can't find it, drag the build folder onto the window or paste its path.
3. **Start your game** the way you always do.
4. **Open [http://localhost:8080](http://localhost:8080)** in your browser and follow the Setup Wizard.
5. **In game, press F3** and type to whoever is in front of you (or hold **N** and speak).

That's it. To update, do the same with the new release: your settings, keys, saves and voices are kept.

<details>
<summary>What the installer does, and installing by hand</summary>

`install.bat` copies `ViceNet.asi` (the in-game part) and the `ViceNet` folder (the companion `ViceNet.exe`,
prompts, actions, triggers, voices and data) into the `plugins` folder next to `vise_core.dll` (or the folder
`plugins_dir` names in `vise.ini`). It also offers to download
the local Whisper (about 150 MB) for push-to-talk; `install-whisper.bat` does that on its own later.

By hand: copy what's inside the zip's `bin\plugins` folder (`ViceNet.asi` and the `ViceNet` folder) into the
`plugins` folder next to your `vise_core.dll` (merge, replace files), so you get `<plugins folder>\ViceNet.asi`
and `<plugins folder>\ViceNet\`. If there's no `plugins` folder next to `vise_core.dll` yet, create it. Your
settings and saves there are kept. Or paste one line, with your two folders filled in:

```bat
xcopy /e /i /y "C:\Downloads\ViceNet-2.2.37-vise\bin\plugins" "C:\Games\MyBuild\plugins"
```

```powershell
Copy-Item -Recurse -Force "C:\Downloads\ViceNet-2.2.37-vise\bin\plugins\*" "C:\Games\MyBuild\plugins\"
```

The first path is the unzipped folder that has `install.bat` in it, then `\bin\plugins`; the second is the
`plugins` folder next to your `vise_core.dll` (`C:\Games\MyBuild\bin\plugins` if it's in `bin`).
</details>

### Choosing an AI

ViceNet needs a language model to write what people say. The Setup Wizard asks which one; you can change it any
time on the dashboard.

- **OpenRouter (easiest).** One key covers every role with ViceNet's tuned defaults and hundreds of models. Pay as
  you go; what a session costs depends on the models (every call's cost is shown on the dashboard). Make a key at openrouter.ai and paste it into the wizard.
- **Your own cloud account.** OpenAI, DeepSeek, Groq, NanoGPT, or any OpenAI-compatible service: enter its key and
  one model name, used for every role (fine-tune each role later).
- **Run it locally.** LM Studio, Ollama, KoboldCpp or a llama.cpp server on your own PC (or another PC on your
  network): your prompts never leave your computer. You need a GPU that can run a capable model next to the game; smaller
  models make simpler NPCs.

Voices work the same way: **Inworld** (recommended) or ElevenLabs in the cloud, or free local voices (Piper,
Kokoro, Windows voices). Push-to-talk uses a local Whisper by default.

---

## Highlights

- **Talk to anyone.** Press a key and type, or hold push-to-talk and speak. ViceNet works out who you mean
  from who you're facing, what was just said, and any name you use. The person stops, turns to you and answers
  out loud from where they stand.
- **People who are somebody.** Each person gets a name, age, job, income, home and speech style from their
  ped model, the district and their look. How they talk follows who they are: a corporate lawyer is concise
  and educated, a line cook swears and talks about the shift.
- **Traits.** 54 opposing traits on a -100 to +100 scale, including Cautious/Reckless Driver, Law-Abiding/Crime-Loving,
  Calm/Hot-Tempered, Introverted/Extroverted, Patient/Impatient, Proper/Crude and Faithful/Unfaithful. They're
  written with each person's quick bio and are the lens for how they talk, what they say, what they think and how they
  remember things. You can drag them on the NPC page's Traits tab.
- **They know where they are.** Each person knows the place, street, time, weather (and whether they're
  sheltered from it), the cars and people around them, what those people are doing, who is armed, and what
  just happened within sight.
- **They act on what they say.** These are SkyrimNet-style embedded actions: follow you, walk away, flee,
  fight (a fist brawl that stops at half health), hand over money or items, give you a ride, drive somewhere,
  sit down or join an activity nearby, bring a friend, share a phone number, and more.
- **They remember.** Conversations become memories with embeddings and weighted recall. Characters keep
  diaries, bios and relationships across sessions in your save chain.
- **The phone.** NPCs who give you their number become contacts with real-looking numbers (Leonida area
  codes by where they live). You can text them, make group chats with @ mentions, add a contact by number,
  plan meetings for later, and get visits or pickups.
- **A living world.** A Game Master starts conversations between NPCs, and the Intel Director has
  persistent people turn up at home, at work and at their usual spots. Big events are narrated and
  witnesses react to them.
- **Relationships.** The Vice Hearts plugin covers dating, exclusivity, affairs that can be caught, proposals,
  marriage, breakups and divorce, between you and NPCs and between NPCs.
- **The game's own UI.** Notices appear as the game's HUD cards, toasts and choices through VISE's Game UI
  bridge, with ViceNet's own overlay as a fallback. Subtitles can show above heads, along the bottom, only for
  NPCs, or not at all.
- **A dashboard for everything** at `http://localhost:8080`. Every setting, prompt, action, trigger, memory,
  voice and AI call can be seen and edited there.

Everything is described in detail below, and every action and trigger is listed in [docs/ACTIONS.md](docs/ACTIONS.md) and [docs/TRIGGERS.md](docs/TRIGGERS.md).

---

## How it works

1. **The game side.** `ViceNet.asi` is a VISE plugin. Several times a second it reads the world through the
   game's own natives: you, the people and cars around you, weather, time, wanted level, what just happened.
   It sends that snapshot to the companion over a local pipe (`\\.\pipe\ViceNet`) and carries out what the
   companion asks: make a ped walk, follow, drive, sit, fight, face someone, spawn a persistent NPC, play a
   facial clip.
2. **The companion.** `ViceNet.exe` runs next to the game. When you talk (text box or push-to-talk), it works out
   who you mean and builds a prompt for that person: who they are (bio, traits, mood), where they are, what they
   saw, what they remember about you, your relationship and the conversation so far. Prompts are editable Jinja
   templates.
3. **The AI.** The prompt goes to the language model you chose for that role (dialogue, decisions, memory,
   vision...). The reply is a line, sometimes with a tone, a short `*roleplay*` beat and one action.
4. **Back in the game.** The line is voiced by your TTS engine (the `*roleplay*` part is never spoken; the tone
   drives the delivery), shown as a subtitle, and the action runs through the plugin. What happened becomes an
   event other people can react to, and a memory for the people involved.
5. **Between conversations.** The Game Master starts conversations between NPCs, the Intel Director brings
   persistent people back around their usual places, contacts text you, and plugins (all experimental) add
   relationships, debts and more.

Everything is visible and editable on the dashboard: every AI call (request, reply, tokens, cost; also by clicking
a line in the Live Feed), every prompt, action, trigger and setting.

## What leaves your computer (privacy)

ViceNet has no server, no account, no analytics and no telemetry. It only sends data to the services **you**
configure, with **your** keys, and only while the game is running and in focus:

| What | Sent to | When |
|---|---|---|
| Prompts: the NPC's bio and memories, the conversation, the scene as text (place, time, people nearby, events), your player name and bio | Your LLM provider(s) (OpenRouter, OpenAI, DeepSeek, Groq, NanoGPT, or any OpenAI-compatible server; a local server keeps it on your PC) | Every AI call (dialogue, decisions, memories, diaries, bios, plugins) |
| The text of each NPC line, its tone, and a voice description when a voice is designed | Your TTS provider (Inworld, ElevenLabs, OpenAI). Piper, Kokoro and Windows voices are local | Each spoken line; voice design once per NPC |
| Your microphone audio while you hold push-to-talk | Your speech-to-text service (local Whisper by default; OpenAI or Groq Whisper if you pick them) | Only while the key is held |
| Game screenshots (the game window only) | The vision model you set for the vision role | Only with Omnisight or emote checking switched on |
| Memory text, for embeddings | Your embedding provider, only if you set one (the default embedder is offline) | When memories are saved or searched |
| Downloads of whisper.cpp, Piper and their models | GitHub and Hugging Face | Only when you click install |

Your keys stay in `config.json` on your PC. Saves, memories, phone threads and logs stay in
`bin\plugins\ViceNet\`. The dashboard and the API listen on `localhost` only. What a provider does with what it
receives is up to its own privacy policy.

## Documentation

- [docs/ACTIONS.md](docs/ACTIONS.md): every action NPCs can take (in person, by phone, and plugin actions),
  with parameters and eligibility rules.
- [docs/TRIGGERS.md](docs/TRIGGERS.md): the trigger format, operators, response types, every event type and the
  triggers that ship.
- [docs/API.md](docs/API.md): the HTTP API for mod authors and tools.
- [CHANGELOG.md](CHANGELOG.md): what changed in each version.
- [docs/GAME_FILES.md](docs/GAME_FILES.md): which game data ViceNet uses.

## Requirements

| Need | Notes |
|---|---|
| GTA VI build **1.0.2.1**, story mode | |
| **A VIctory-based build** (larp, Ignition, ...) with **VISE 0.3.2+** | Run `Install-VISE.cmd` from the bundle. VISE loads `bin\plugins\*.asi`; the Game UI bridge needs the `bin\scripts` folder VISE creates. |
| Windows 10/11, 64-bit | The companion is a Windows program. |
| Borderless or windowed mode | Only for ViceNet's own overlay (text box, subtitles, phone); VISE has no drawing API for plugins. |
| An LLM | An OpenRouter key is the easiest route. Any OpenAI-compatible provider or local server works too. |
| Optional: a voice service | Inworld (recommended) or ElevenLabs. Free local options are Piper, Kokoro and Windows voices. |
| Optional: a microphone | For push-to-talk, using a local Whisper (one click) or a hosted Whisper. |

No other runtime is needed. The companion is a single Go executable with no dependencies.

## The Setup Wizard in detail

The first time you open **http://localhost:8080** the Setup Wizard appears (if 8080 is busy, the F3 menu in game
shows the real address):

1. **Welcome.** Choose *Set up ViceNet* or *Skip*. Once you finish or skip, it won't show again on its own;
   it stays under **System → Setup Wizard** in the side menu.
2. **Language models.** Pick the AI that writes dialogue, memories and decisions. **OpenRouter is recommended**
   because one key covers every role with ViceNet's tuned defaults. With another provider you enter one model
   name, used for every role (fine-tune each role later on *LLM Roles & Providers*). Local servers ask for
   their address instead of a key.
3. **Voices.** Choose text-to-speech for NPCs (**Inworld is recommended**; ElevenLabs, OpenAI/Kokoro, Piper,
   Windows voices or off) and speech-to-text for your microphone (bundled local Whisper with a one-click
   install, OpenAI Whisper, Groq Whisper, or another Whisper server).
4. **Keybinds.** Click a key button, then press the key or combination you want (for example `F3`,
   `Ctrl+Shift+T`, `Alt+N`). Esc cancels and ✕ clears the bind.

Then, in game: press the text-box key (F3 by default) and type, or hold push-to-talk (N) and speak.

### Provider logos

The wizard shows a logo next to each service when one exists in `bin\plugins\ViceNet\logos\<id>.png`
(`openrouter.png`, `nanogpt.png`, `inworld.png`, `elevenlabs.png`, `piper.png`, `whisper_local.png`...).
Logos are the services' trademarks, so none ship with ViceNet. Without one the wizard shows the service's
initials.

## Controls

All keys can be changed in the Setup Wizard or under **Settings → Keys**. Any key works, with or without
Ctrl / Shift / Alt.

| Default | What |
|---|---|
| **F3** | Text box at the bottom of the screen. Type and press Enter. Everyone nearby is listed under it: press Down, then Left/Right to pick who hears you (teal; they still get it after walking off, *Auto* lets ViceNet decide). Up opens the menu above it (settings, instructions); Backspace goes back and Esc closes. Commands: `/buck 50`, `/give sunglasses`. |
| **N** (hold) | Push-to-talk. Speak, then release to send. |
| **ViceNet app (phone)** | The ViceNet phone, opened from the ViceNet app on the game's phone (no F2 key since 2.1.65): contacts, texts, group chats, add a contact by number. Enter opens or sends, Esc goes back, `@` mentions someone in a group. |
| *(none)* | Extra text-box key. |
| *(none)* | Continue the scene: the next person in the conversation says their line. |

AI calls and voices pause while the game is paused, minimised or closed. Your build may use other F keys itself (larp uses F6, F7, F9 and F10).

## The dashboard

`http://localhost:8080` (local only). Pages:

| Section | Pages |
|---|---|
| **Overview** | Dashboard (status, latest screenshot, nearby people, events, recent AI calls), Live Feed |
| **People** | NPCs (you and everyone met, searchable, with filters and portraits). Each NPC page has tabs: Meta Data, Voices, Character Bios, Memories & Thoughts (with diaries), Traits (draggable sliders), Actions. *Design Bio with AI* is available for NPCs and for your own character. |
| **AI** | LLM Roles & Providers, API Keys, Prompts (every template, with a live preview), Actions (YAML, toggles, who's eligible now), Triggers, NPC Packages |
| **World** | Memory and World Knowledge, Game Assets (events, decorators, emotes, weather, groups, places, voices, scripts), Event Bus, Phone |
| **Voices** | Voices & Cloning, the designed-voice library, the sample harvester, Whisper, Piper |
| **System** | Settings (searchable, with a description under every setting), Plugins, ViceNet API, Log, **Setup Wizard** |

Every AI request is logged with its full prompt, reply, timing and cached tokens (`logs\ai_calls-DATE.jsonl`,
and in the dashboard).

## AI providers (LLMs)

ViceNet uses SkyrimNet's **LLM roles**. Each role has its own provider, models (a rotation with temperatures),
token limit and timeout:

| Role | Used for |
|---|---|
| default | Dialogue (what NPCs say) |
| combat | Lines during fights |
| meta | Names, quick bios, schedules, speech styles |
| action_evaluation | Picking actions after a line |
| gamemaster_evaluation | NPC-to-NPC scenes and the Intel Director |
| memory | Turning conversations into memories |
| CharacterProfileGeneration | Full bios |
| vision | Omnisight (screenshots of the game) |
| decisions | Who you're talking to, and yes/no checks |
| Universal Translator | The optional speech-style pass (off by default; its own dashboard page; default model `google/gemini-3-flash-preview`) |
| Diary Generation | NPC diaries (default: `qwen/qwen3-235b-a22b-2507`) |

Supported providers. Anything OpenAI-compatible can be added as *Custom*:

| Provider | Kind |
|---|---|
| **OpenRouter** (recommended) | Hosted, one key for hundreds of models; also the Decisions API |
| NanoGPT | Hosted, pay as you go |
| OpenAI | Hosted |
| DeepSeek | Hosted |
| Groq | Hosted, fast |
| LM Studio | Local |
| Ollama | Local |
| KoboldCpp | Local |
| llama.cpp server | Local |
| Custom | Any OpenAI-compatible endpoint |

Prompts are Jinja templates in `bin\plugins\ViceNet\prompts\`. They are editable on disk or on the Prompts page,
and SkyrimNet's cache layout keeps hosted prompt caching effective.

## Voices (text-to-speech) and speech-to-text

**Text-to-speech engines**

| Engine | Notes |
|---|---|
| **Inworld** (recommended) | Designs a voice for each person from their speech style. People who sound alike share a voice. Can also clone from game-voice samples. |
| ElevenLabs | Designed and cloned voices. |
| OpenAI-compatible | OpenAI's voices, or **Kokoro** running locally. |
| Piper | Free and offline; one-click install with voice downloads. |
| Windows voices | Free and offline, built into Windows. |
| Off | Subtitles only. |

Audio plays through Windows, positioned in stereo from where the speaker stands, and re-aimed as you move.
Vanilla ambient speech of nearby people can be muted so it doesn't talk over them.

**Speech-to-text (push-to-talk):** bundled local Whisper (whisper.cpp, one-click install, optional GPU), OpenAI
Whisper, Groq Whisper, or any OpenAI-compatible Whisper server. Names of people nearby can be sent as hints.

**Voice samples:** reference WAVs go in `voices\npc\<character>.wav` (one person) or `voices\game\<VOICE HASH>\`
(everyone with that game voice). The **Voice Sample Harvester** can record NPCs' own lines while you play.

## Game voice banks (npc_refs.rar)

The game's own recording of each of its voice banks: 704 WAVs, about 200 MB, in one archive on Google Drive.
**Download: [npc_refs.rar on Google Drive](https://drive.google.com/file/d/1Aobajk8TGGW1MHp78_T8xdUSaqUsRTEP/view?usp=sharing)**

ViceNet learns which voice bank each person speaks with while they talk. With the recordings installed, Qwen3-TTS,
Pocket-TTS, Inworld and ElevenLabs clone each person from their voice bank's recording, so they sound the way they do
in the game. The same file works for every voice engine.

Installing it: dashboard > **LLM Roles & Providers** > **Text-to-speech** > **Game voice banks** (shown for every
voice engine).

1. **Download and install**: ViceNet downloads the archive from the Google Drive link and unpacks it.
2. Or download it in your browser from the link above, then press **Choose the file…** and pick it.
3. Or by hand: put `npc_refs.rar` in `plugins\ViceNet\voices\bank` (ViceNet unpacks it there), or unpack its .wav files
   into `plugins\ViceNet\voices\bank\refs`. Don't rename them.

**Delete the recordings** removes them from your PC and forgets the clones made from them, for every engine.
They aren't downloaded again by themselves after that until you install them again.

## Bundled voice library

ViceNet ships the voices designed for it in Inworld (24 voices, 16 with sample recordings) in
`voices\bundled\`. They're added to your voice library on first start and matched to people by speech style.

Inworld's designed voices belong to the workspace that made them. On another Inworld account ViceNet
recreates a bundled voice by cloning its sample the first time it's needed. A voice without a sample is dropped
from your library, and the person gets a newly designed voice instead.

## Settings

Everything is configurable on the dashboard's **Settings** page. Each setting has a short description under its
name, and the search box filters across all of them. Sections:

- **Keys:** every bind, with combinations.
- **Subtitles:** above heads, bottom of the screen, *only NPC lines (above heads)*, or **off**.
- **Game audio / Nearby / Stealth:** muting vanilla speech, hearing range, who notices you.
- **Conversations, Talk & thoughts, Game Master, Dialogue:** follower check-ins (10 to 300 s, default 45 s),
  NPC-to-NPC frequency, inner thoughts, line length.
- **Events & narration, World events:** what's detected, who reacts, what gets narrated.
- **Memory, bios, vision / Memory (SkyrimNet memory system):** recall weights, World Knowledge, Omnisight.
- **Voices, Voice cloning & Whisper:** tone, cloning, the sample harvester.
- **The game's own UI, Notices & phone, Game lines:** VISE Game UI bridge, notice styles, the game's TALK prompt.
- **Persistent NPCs & relationships, Combat & activities:** follower detour time (default 2 minutes), map blips,
  brawls.
- **Framework, Game safety, Dashboard:** natives that faulted, ports, and the rest.

Plugins (Vice Hearts, Sever...) have their own options on the Plugins page.

Settings live in `bin\plugins\ViceNet\config.json` and are kept across updates.

## Gameplay systems

- **Who you're talking to.** A Decisions call combines who you face, distance, the conversation so far and names
  said. The text-box menu can also pick someone directly.
- **Traits and demeanour.** Most people are calm, friendly and decent, city locals especially. Hard cases come from
  their traits. Friends of your friends are extremely nice to you. Followers speak up at a check-in by chance, and
  talkative people more often. People in your car talk louder over the radio.
- **Nicknames.** Friends use first names, short forms and nicknames. A nickname someone gives is remembered,
  with the reason.
- **Persistent NPCs.** Ask for someone's number and they become a persistent character in your save chain,
  with an ID, a name that fits their look, a date of birth, a bio, a schedule, memories and relationships.
  Up to 16 are kept from despawning while you play, and the Intel Director brings them back around their usual
  places.
- **Continuity.** Followers and bodyguards come back next to you when the game is restarted, and pick up where they left off.
- **Save chains.** The game doesn't tell plugins which save is loaded, so you pick a chain per playthrough.
- **Followers and companions.** Followers can be named and get a map blip. They check in with you, leave for a
  local interaction and come back, ride with you, and can quit.
- **Rides and travel.** NPCs use their own car (model, colour and plate on record) for trips over 250 m. Rides
  include *GiveRide*, *PickUpPlayer* (texted) and *GiveRideToPerson*, to the destination you named or your
  waypoint.
- **Phone.** Numbers follow the format `(XXX) XXX-XXXX` with area codes from where people live (visitors get
  out-of-state or foreign codes). Contacts can be shared in person, friends know each other's numbers, and
  meetings can be planned for later with a reminder in the HUD 30 game minutes before. Encounters are
  summarised into the text thread.
- **Groups.** People out together (couples, friends, family) know each other. Your followers are your crew.
- **Diaries and bios.** NPCs write diaries; a new entry refreshes their public profile.
- **Events and narration.** Gunfire, crashes, fights, deaths, police and robberies are detected from the
  world; witnesses react and big moments are narrated.
- **Guardrails.** Lines that repeat what was just said are rewritten or dropped, filler words are capped, and
  animals never talk.

## Content

ViceNet's prompts are written for a gritty, adult crime setting: swearing, violence and NSFW talk are allowed;
slurs are not. Every prompt can be edited. What your LLM provider allows is up to the provider.

## For mod authors: the ViceNet API

A local HTTP API at `http://localhost:8080/api/v1`, modelled on SkyrimNet's Papyrus API. It can:

- register decorators, actions (YAML), event schemas, events, triggers and NPC packages;
- send custom prompts, narrate and make NPCs speak;
- read and write actors, bios, memories, relationships, persistent NPCs and the phone;
- list persistent NPCs by place (`/persistent-places`, `/persistent-near`), and read rides and hotkeys.

The full reference is [docs/API.md](docs/API.md), also on the dashboard's *ViceNet API* page
with a request tester. ViceNet's own plugins (Vice Hearts, Sever...) use the same framework.

## Files and folders

Everything lives in the `plugins` folder next to `vise_core.dll` (`<build folder>\plugins\` or `<build folder>\bin\plugins\`):

```
ViceNet.asi                     in-game plugin (VISE)
ViceNet\
  ViceNet.exe                   companion: AI, voices, dashboard
  config.json                   all settings and keys
  prompts\                      Jinja prompt templates (editable)
  actions\  triggers\           YAML actions and triggers (editable)
  saves\<chain>\                persistent NPCs, relationships, phone, memories per playthrough
  voices\                       samples, clones, designed voices, bundled\ library
  whisper\  piper\              local speech-to-text / text-to-speech (after install)
  logos\                        optional provider logos for the Setup Wizard
  logs\                         AI call logs
..\scripts\vicenet_ui.luau      (the scripts folder next to plugins) written by ViceNet.asi at start: the Game UI bridge
```

Session logs also go to `Documents\GTA VI Mods\ViceNet-logs`.

## How it's built

```
GTA VI ── VISE ── ViceNet.asi ─── \\.\pipe\ViceNet ─── ViceNet.exe ─── http://localhost:8080
                  (in the game)     JSON lines up,       (companion)     dashboard + API
                  reads the world   commands down        AI, voices,     AI providers
                  runs actions                           memory, UI
          └─ vicenet_ui.luau (VISE Game UI bridge, written by ViceNet.asi)
```

- **`plugin/`: ViceNet.asi** (C++, freestanding, no CRT). It does only what must run inside the game: world
  snapshots several times a second (player, peds, vehicles, weather, events), hotkeys, actions through game
  natives, spawning (adapted from ViceHook's spawner, MIT), vanilla speech muting, and the Luau bridge mailbox.
  A native that faults is switched off and remembered instead of taking the game down.
- **`companion/`: ViceNet.exe** (Go, standard library only). It runs the template engine, decorators, event bus,
  actions, triggers, memory, prompts, LLM roles, TTS/STT, the phone, plugins, the dashboard and the API.
- **`tests/`**: `integration.py` runs a simulated game on the real pipe protocol plus a mock LLM, end to end.
- **`package/`**: installer scripts, INSTALL.txt, licences and the bundled voice library.

## Building from source

On Linux (CI-style):

```sh
bash build.sh
```

This needs Go 1.22+, clang and lld (the plugin is cross-compiled with `clang` + `lld-link` against
`plugin/defs/*.def`, with no Windows SDK), and Python 3. The script runs the Go unit tests, builds
`ViceNet.exe` (Windows) and a Linux test build, runs the end-to-end integration test, and writes
`build/ViceNet-<version>-vise.zip`.

- Plugin only: `sh plugin/build.sh`
- Companion only: `cd companion && GOOS=windows GOARCH=amd64 go build -o ViceNet.exe`

## Limits: what isn't possible

ViceNet only does what the game and VISE actually allow:

- AI voices can't play through GTA VI's own audio engine; they play through Windows, positioned in stereo.
- There's no true lip sync for external audio. The mouth moves with a silent game line under the AI voice, and
  a talking facial clip (`PLAY_FACIAL_ANIM`, experimental) fills in when that doesn't play.
- Clothing can't be read or re-applied, so a returning persistent NPC may wear a different outfit.
- NPCs can't be given real game weapons. Items they receive live in ViceNet's own inventory.
- Money you send on BuckMe leaves your bank, then your wallet (game build 1.0.2.1 only). Money you receive is only tracked by ViceNet.
- The game doesn't expose which save is loaded, so you pick a save chain.
- VISE has no drawing API for plugins, so the text box, phone and subtitles are a see-through overlay window
  (borderless or windowed mode).
- There's no temperature native; temperature is estimated from weather and time.

## Troubleshooting

- **Nothing happens on F3:** check `bin\vise.log` for "ViceNet loaded", and that `ViceNet.exe` is running.
  The Log page on the dashboard shows the companion's side.
- **No game-UI notices:** VISE 0.3.2+ and a `bin\scripts` folder are needed. Otherwise ViceNet falls back to its
  own cards.
- **NPCs are silent:** the TTS engine and key are under *LLM Roles & Providers → Text-to-speech*. Run the
  Setup Wizard again from the side menu.
- **Push-to-talk does nothing:** the Whisper page shows whether the local server is installed and running.
- **A provider fails:** every AI call and its error is on the Dashboard and in `logs\`.

## Contributing and support

- **Bugs and ideas:** open an issue on this repository's Issues page. The dashboard's Log page and `logs\` folder
  (AI calls, dialogue, the session log) help a lot; check them for keys before you attach them.
- **Pull requests:** welcome. `bash build.sh` runs every test, including a simulated game end to end.
- **Mods on top of ViceNet:** see [docs/API.md](docs/API.md), [docs/ACTIONS.md](docs/ACTIONS.md) and
  [docs/TRIGGERS.md](docs/TRIGGERS.md).

## Credits and licences

- Design after **SkyrimNet** (the framework, roles, prompts and API shape).
- **VISE**: the plugin loader and APIs. **ViceHook** (MIT; natives database CC BY 4.0): the spawner and SDK
  headers. **Kerosene** (MIT): weather names, locations and the nearby-ped scan approach. Licence texts are in
  `package/licenses/`.
- whisper.cpp, Piper and Kokoro are downloaded on request from their own projects under their own licences.
- GTA VI is a trademark of Take-Two Interactive / Rockstar Games. ViceNet is an unofficial fan mod, not
  affiliated with or endorsed by them.

## Licence

ViceNet is open source under the [MIT licence](LICENSE). Third-party parts keep their own licences
(`package/licenses/`).
