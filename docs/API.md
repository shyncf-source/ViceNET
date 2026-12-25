# ViceNet API (v1)

ViceNet is a framework: everything it does in the game (actions, triggers, packages, memories, prompts,
events) can be extended by other mods. The ViceNet API is SkyrimNet's Papyrus API as local HTTP + JSON, so
a mod can be a ViceHook `.asi`, a Python script, a Node tool, anything that can make an HTTP request.

- **Base URL:** `http://localhost:8080/api/v1` (the dashboard's port; ViceNet uses the next free one if 8080
  is taken, it is shown in the F3 menu). Only this PC can connect.
- **Bodies** are JSON. Errors are `{"error": "..."}` with a 4xx/5xx status.
- **Identify your mod** with the header `X-ViceNet-Mod: YourModName` (or a `"mod"` field) and register it once
  with `POST /mods/register`. Other mods and templates can then check `is_plugin_loaded("YourModName")`.
- **Actors** are named by UUID: `"player"`, a ped's entity reference (32 hex characters, from `/actors`), or a
  persistent character key `pc:XXXXXXXX` (named characters keep it across sessions).
- **Templates** use SkyrimNet's Jinja/Inja syntax: `{{ decnpc(npc.UUID).name }}`, `{% if ... %}`, `{% for %}`,
  `{% set %}`, `{% include "submodules/x" %}`, filters `| upper`, `| default("x")`. Every decorator is a function.

| SkyrimNet (Papyrus) | ViceNet API |
|---|---|
| RegisterDecorator | `POST /decorators` |
| RegisterAction / IsActionRegistered | `POST /actions`, `GET /actions/{name}` |
| RegisterSubCategory / RegisterTag | `POST /actions/categories`, `POST /actions/tags` |
| RegisterShortLivedEvent | `POST /events/short-lived` |
| RegisterEvent | `POST /events` |
| SendModEvent (mod_event triggers) | `POST /events/mod` |
| RegisterEventSchema / ValidateEventData / FormatEvent / GetSchemaInfo / GetAllEventTypes | `POST /schemas`, `POST /schemas/{type}/validate`, `POST /schemas/{type}/format`, `GET /schemas/{type}`, `GET /schemas` |
| RegisterDialogue / RegisterDialogueToListener | `POST /dialogue` (with `listener`) |
| DirectNarration | `POST /narration` |
| RegisterPackage / UnregisterPackage / HasPackage | `POST /packages`, `POST /packages/remove`, `GET /packages/has` |
| ScheduleDelayedPackageRemoval / CancelPendingPackageTasks | `POST /packages/schedule-removal`, `POST /packages/cancel-pending` |
| ClearAllPackages / ClearAllPackagesGlobally | `POST /packages/clear`, `POST /packages/clear-all` |
| OnPackageAdded / OnPackageRemoved | events `package_apply` / `package_remove` on `GET /events/stream` |
| SendCustomPromptToLLM | `POST /llm/custom-prompt` |
| RenderTemplate / ParseString | `POST /templates/render`, `POST /templates/parse` |
| UpdateActorDynamicBio | `POST /actors/{id}/bio` |
| Config getters | `GET /config?key=...` |
| TriggerRecordSpeechPressed/Released, TriggerTextInput, TriggerToggleGameMaster, TriggerContinueNarration | `POST /hotkeys/{name}` |
| (memories) | `GET/POST /actors/{id}/memories`, `POST /actors/{id}/memories/search` |
| (triggers) | `GET/POST /triggers` |
| (persistent NPCs, 1.3) | `GET /persistent`, `POST /persistent`, `POST /persistent/{vn}/recall` |
| (relationships, 1.3) | `GET/POST /relationships` |
| (save chains, 1.3) | `GET/POST /savechain` |
| (schedules, homes, work; 2.2.2) | `GET/POST /actors/{id}/schedule`, `POST /actors/{id}/home`, `POST /actors/{id}/workplace` |
| (a day on hold; 2.2.2) | `POST /actors/{id}/home-visit`, `POST /actors/{id}/schedule/override`, `POST /actors/{id}/schedule/resume` |
| (tourists, hotels; 2.2.2) | `GET/POST /actors/{id}/stay`, `GET /tourists`, `GET /hotels` |
| (bonds, households; 2.2.2) | `GET/POST/DELETE /bonds`, `GET/POST /households`, `POST /households/{hid}/leave` |
| (moods, companions, employees, visits, stories, outfits; 2.2.2) | see "What 2.1.47-2.2.3 added" |

---

## Mods

`POST /mods/register` `{"name": "BribeMod", "version": "1.0", "author": "you", "description": "..."}`
`GET /mods` - who is connected.

## Decorators

`GET /decorators` - every decorator with its category, arguments, return type, description and example.

`POST /decorators` - add your own. Three kinds:
```json
{"name": "bribe_count", "mode": "value", "value": 0, "description": "Bribes paid today", "category": "BribeMod"}
{"name": "is_rich", "mode": "template", "template": "{{ decnpc(args[0]).cash > 1000 }}"}
{"name": "gang_of", "mode": "url", "url": "http://127.0.0.1:5123/decorators/gang_of"}
```
- `value`: update it any time with `POST /decorators/{name}/value {"value": 3}`.
- `template`: rendered on each call; the call's arguments are `args`.
- `url`: ViceNet POSTs `{"decorator": "gang_of", "args": [...]}` to your callback (on this PC, 400 ms timeout,
  cached 1 s) and uses `{"value": ...}` from the answer.

`POST /decorators/{name}/call {"args": ["player"]}` -> `{"value": ...}`.

Built-in decorators (see the dashboard's Game Assets > Decorators for the full list with examples):
Actor (`decnpc`, `isValidActor`, `is_follower`, `is_bodyguard`, `is_police`, `is_in_combat`, `is_in_vehicle`,
`is_armed`, `is_fleeing`, `is_knocked_down`, `is_using_scenario`, `get_health`, `get_cash`, `get_mood`, `get_bio`,
`get_group`, `is_in_group`/`is_in_faction`, `distance_between`, `distance_to_player`, `is_hostile_to_actor`,
`get_relationship_rank`), Packages (`has_package`, `get_packages`), Equipment (`get_inventory`, `has_item`),
Player (`player`, `get_wanted_level`, `player_in_vehicle`, `player_is_armed`, `player_is_aiming`, `get_followers`...),
World (`currentWeather`, `gameTime`, `short_time`, `gameTimeJson`, `location`, `is_indoors`, `world_context`),
Scene (`get_nearby_npc_list`, `nearby_npc_count`, `get_active_short_lived_events`, `get_short_lived_events_by_type`,
`get_short_lived_events_by_entity`, `get_recent_events`, `get_recent_dialogue`, `get_scene_description`),
Memory (`get_relevant_memories`, `get_memory_count`), Mood, Actions (`get_eligible_actions`, `is_action_enabled`),
Game System (`is_caching_enabled`, `is_plugin_loaded`, `is_game_connected`), String and Utility helpers.

## Actions

Actions are what NPCs can decide to do. Built-in ones are YAML files in `ViceNet\actions\` (SkyrimNet action
format); you can also drop your own YAML there. `POST /actions` registers one at runtime:
```json
{
  "name": "AcceptBribe",
  "description": "Take {{ player.name }}'s bribe and look the other way. Only if you were offered money and you're that kind of cop.",
  "category": "Police",
  "parameterMapping": [{"type": "speaker"}, {"type": "dynamic", "name": "amount", "description": "dollars"}],
  "eligibilityRules": [
    {"conditions": [{"decoratorName": "is_police", "arguments": ["currentActor"], "comparisonOperator": "==", "expectedValue": true}],
     "logicalOperator": "AND", "required": true}
  ],
  "eventString": "{{ actor.name }} took a bribe from {{ player.name }}",
  "callbackUrl": "http://127.0.0.1:5123/actions/accept_bribe",
  "defaultPriority": 5
}
```
- **Eligibility**: every `required` rule must pass; a rule combines its conditions with `logicalOperator`.
  Arguments `currentActor` and `player` are replaced; `{{ ... }}` strings are rendered. Operators: `== != > < >= <=
  contains not_contains is_null is_not_null is_empty is_not_empty`.
- **Execution** (`executor`): `{"type": "http", "url": ...}` - ViceNet POSTs `{"action", "speaker", "params", "player"}`
  to your mod when an NPC picks it; `{"type": "game", "command": "scenario", "target": "player", "arg": "{{ params.hash }}:8000"}`
  runs a ViceNet.asi command; `{"type": "builtin", "name": "FollowPlayer"}` reuses a built-in.
- `GET /actions` (all, with definitions), `GET /actions/{name}` (registered? enabled?), `DELETE /actions/{name}`,
  `POST /actions/{name}/check {"actor": id}` (eligibility with every condition's value),
  `POST /actions/{name}/execute {"actor": id, "params": {...}}`, `GET /actors/{id}/eligible-actions`.

ViceNet.asi commands for `game` executors: `follow`, `bodyguard`, `stop_following`, `fight_alongside`, `walk_away`, `flee`,
`attack`, `hands_up`, `cower`, `wait`, `face`, `approach`, `calm_down`, `leave_vehicle`, `enter_vehicle`, `call_police`,
`knock_off_prop`, `add_money` (arg dollars), `keep`, `release`, `scenario` (arg `hash:ms`, hashes on Game Assets > Emotes),
`clear_wanted`, `raise_wanted` (arg stars), `sit` (nearest seat), `stand`, `goto` (arg `x,y,z`), `drive_to` (arg `x,y,z`),
`car_follow`, `place` (arg `x,y,z`, teleport), `unblock`.

## Events

Everything that happens goes over one event bus: game events (gunfire, death, crash, wanted level, weather, location...),
dialogue (`dialogue`, `dialogue_player`, `dialogue_background`, `dialogue_npc` for vanilla lines), actions, packages,
memories, thoughts, narration, and your events. NPCs get short-lived events as recent context; triggers and the
memory system watch the bus.

- `POST /events/short-lived` `{"eventType": "bribe_offer", "description": "Jason offered the cop $200", "sourceActor": "player", "targetActor": id, "ttlMs": 300000, "data": {...}}`
- `POST /events` `{"eventType": "<registered type>", "data": {...}, "originator": id, "target": id, "shortLived": true}`
- `POST /events/mod` `{"event_name": "BribeMod_Paid", "str_arg": "200", "num_arg": 200, "actor": id}` (for `mod_event` triggers)
- `GET /events?actor=id` - active short-lived events.
- `GET /events/stream?types=dialogue,death` - **server-sent events**, one JSON event per bus event, live.

```python
import json, requests
with requests.get("http://localhost:8080/api/v1/events/stream", stream=True) as r:
    for line in r.iter_lines():
        if line.startswith(b"data: "):
            e = json.loads(line[6:]); print(e["type"], e["text"])
```

## Event schemas

`POST /schemas`:
```json
{"eventType": "bribe_paid", "displayName": "Bribe paid", "description": "The player bribed someone",
 "fields": [{"name": "amount", "type": "number", "required": true}],
 "formatTemplates": {"compact": "{{ originator_name }} paid {{ target_name }} ${{ data.amount }}"},
 "isEphemeral": true, "defaultTTLMs": 600000}
```
`GET /schemas`, `GET /schemas/{type}`, `POST /schemas/{type}/validate {"data": {...}}`, `POST /schemas/{type}/format {"data": {...}, "format": "compact"}`.

## Dialogue and narration

- `POST /dialogue` `{"speaker": id, "listener": id|"player", "text": "...", "voiced": true}` - an NPC says your line (TTS, subtitles, logs, memories).
  `"remember": false` says and shows it but keeps it out of the dialogue log and both people's histories (for moans and
  other sounds that would push real conversation out of the history).
- `POST /dialogue/respond` `{"npc": id, "target": "player", "trigger": "*The cop sees the cash on the dashboard.*"}` - the NPC answers in character.
- `POST /dialogue/player` `{"text": "...", "target": ""}` - as if the player said it (empty target: ViceNet decides who hears it).
- `POST /narration` `{"content": "A car alarm starts wailing.", "originator": id, "target": id}` - SkyrimNet DirectNarration: narrated, then an NPC reacts.
- `POST /dialogue/purge` - PurgeDialogue: clears audio, the line being written and every waiting request to speak.
- `GET /dialogue/turns` - the speech-turn queue: what's waiting and what's being written.

### Speech turns (1.6): triggers and narration take turns

Every request to speak is queued. A conversation has at most one line playing and one being prepared; waiting
requests are ranked, merged and expired:

- **P0 player**: player input and Continue. Runs at once; never merged or capped (waits 30 s for a busy NPC).
- **P1 directed**: `/narration` and `/dialogue/respond` (not fired by a trigger), Game Master cues. Waits 15 s (cues never expire). Each call is its own line: call once if you want one line.
- **P2 urgent**: anything a trigger fires. Waits 10 s; repeats of the same trigger merge, and the other firings are listed in the line's prompt.
- **P3 reaction**: events NPCs react to, vanilla and background lines. Waits 8 s; different reactions waiting together get one reply to the newest.
- **P4 continuation**: NPC-to-NPC replies. Waits 6 s; ends after Max chain depth.

`max_recent_speech` per `recent_speech_window_s` caps P2-P4. A higher priority replaces a line still being written, never
one speaking. `interrupt: true` cuts speech as before. ViceNet does not react to its own lines.

Template authors: `speech_turn` (`mode`, `merged_count`, `conversation_depth`, `also_events`) describes the other
requests a line also answers; `submodules/merged_events` renders them when `merged_count > 1`.

## Packages

Short-term behaviours (SkyrimNet packages). ViceNet's own: `ViceNet_TalkPackage` ([ENGAGED]: stops, faces and follows
the conversation partner, removed after the idle time).
`POST /packages` `{"actor": id, "packageName": "BribeMod_Waiting", "priority": 60, "behaviour": "hold", "target": "player", "removeAfterSeconds": 30, "isPersistent": false}`
- behaviour: `talk` (stop, face, follow at talking distance), `hold` (stand still), `follow` (follow the target), `none` (bookkeeping only).
- The highest-priority package's behaviour is what the ped does; removing it falls back to the next one.
- `POST /packages/remove`, `POST /packages/schedule-removal {"actor", "packageName", "delaySeconds"}`, `POST /packages/cancel-pending`,
  `POST /packages/clear {"actor"}`, `POST /packages/clear-all {"includePersistent": false}`, `GET /packages?actor=`, `GET /packages/has?actor=&name=`.

## LLM

`POST /llm/custom-prompt` `{"promptName": "bribemod/offer", "vars": {...}, "actor": id, "role": "default", "temperature": 0.8, "maxTokens": 200}`
-> `{"response": "..."}`. `promptName` is a file in `ViceNet\prompts\` (e.g. `prompts\bribemod\offer.prompt`), or send
`"template"` inline. Add `"callbackUrl"` to get the answer POSTed to you instead (`{"response", "success", "error"}`).
Roles are the dashboard's LLM roles (default, combat, meta, memory, ...).

`POST /templates/render` `{"template": "...", "vars": {...}, "actor": id}` or `{"promptName": ...}`; `POST /templates/parse` checks syntax.

## Actors, bios, memories

`GET /actors` (nearby, with `decnpc` info), `GET /actors/{id}`,
`POST /actors/{id}/bio {"update": "He just got fired from the dealership."}` (the profile is rewritten with it) or `{"bio": {...}}`,
`GET /actors/{id}/memories`, `POST /actors/{id}/memories {"content", "importance": 0-1, "emotion", "tags"}`,
`POST /actors/{id}/memories/search {"query", "max"}` (scores with their parts: semantic, temporal, actor, emotional, location, keyword, importance).

### Bio, home and waypoints (1.14)
- `GET /api/v1/actors/{id}/bio`: the character bio (SkyrimNet bio blocks: summary, interject_summary, background, personality, appearance, aspirations, relationships, occupation, skills, speech_style) with `date_of_birth`, `address` (`text`, `kind` apartment/house/motel/trailer/cabin/homeless, `x`,`y`,`z`, `district`, `wealth`) and the ped type. `{id}` can be an entity id, an NPC key or the NPC's ViceNet UUID.
- `POST /api/v1/actors/{id}/bio/regenerate` `{"extra": "...", "new_address": false}`: writes the bio again (it's written once on its own, the first time you talk). The home stays unless `new_address` is true.
- `POST /api/v1/waypoint` `{"x":..,"y":..,"z":..}` or `{"actor": id, "to": "home"|"position"}` or `{"off": true}`: sets the in-game map waypoint (GPS route).
- Every NPC has a ViceNet UUID (`uuid` in records, `vnUuid` in decorators) that never changes; the dashboard page for a person is `/#npc/<uuid>`.
- `POST /api/v1/actors/{id}/visit` `{"urgent": false, "target": "player", "by": "car"|"foot"|""}` (1.29): they come to see the player. `car`: in their own car (spawned out of sight unless they're already within 250 m), they park at the curb near the player, get out and walk up. If the player is driving faster than 10 mph the visitor drives after them, shouting out of the window, and pulls up when the player slows down.

## Persistent NPCs (1.3)

Ambient people in GTA VI have no identity; ViceNet gives the ones who matter a ViceNet ID in the current **save chain**
(`vn-0007`), a name from the Meta role that fits their look, a date of birth, their look (vision close-up: build, skin,
hair, tattoos, clothes, portrait), a bio, memories and relationships. It happens when an NPC gives the player their
number (action `GiveContactToPlayer`), becomes the player's friend, or is an acquaintance of someone already persistent.
One ped never gets two IDs.

- `GET /persistent` - all of them, with `vn_id`, `name`, `nickname`, `dob`, `appearance`, `model_key`, `relations`, `online`, `despawned`.
- `GET /persistent/{vn}`, `POST /persistent {"actor": id, "reason": "..."}` (persist someone; returns the existing ID if they already are).
- `POST /persistent/{vn}/recall {"walkUp": true}` - bring them to the player: if the game still has them they come over
  (placed out of sight nearby when far); if the game confirms they're gone, the same model is spawned and re-linked.
  Returns `{"how": "nearby" | "moved" | "respawned", "entity": id}`. The base for NPC visits and phone meet-ups.
- Events: `npc_persisted`, `npc_respawned`.
- `GET /savechain`, `POST /savechain {"name": "Playthrough 2"}` - switch save chain (persistent NPCs, memories, relationships).

## Relationships (1.3)

Acquaintance/friendship between any two people (the player is `"player"`): familiarity grows with every line exchanged
and things done together; affinity (-100..100) with gifts, money, help, and drops with attacks. Levels: stranger, met once,
acquaintance, friend, close friend, enemy.
- `GET /relationships?actor=id` (everyone they know) or `GET /relationships` (all pairs)
- `POST /relationships {"a": id, "b": "player", "familiarity": 2, "affinity": 10, "note": "helped with the car", "contact": true}`
- Decorators: `get_relationship(a, b)`, `get_relationship_level`, `get_familiarity`, `get_affinity`, `is_acquainted`,
  `is_friend`, `get_acquaintances(actor)`, `has_contact(actor)`, `get_contacts()`, `is_persisted`, `get_persistent_id`,
  `get_persistent_npcs()`, `get_date_of_birth`, `get_appearance`, `get_relationship_group`, `get_relationship_group_meaning`,
  `get_game_label`, `get_location(actor)`, `get_street(actor)`.

## Phone (1.4)

Text conversations between the player and persistent NPCs who gave them their number (`contact`), on ViceNet's
in-game phone (the ViceNet app on the game's phone). Contacts are addressed by ViceNet ID (`vn-0001`), record key or name.
- `GET /phone/contacts`: `[{vn_id, name, label, level, unread, last, last_time, typing, nearby}]`
- `GET /phone/threads/{id}`: `{contact, name, messages: [{from: "npc"|"player", text, time, game_time, read, action, source}]}`
- `POST /phone/npc-text {"contact": "vn-0001", "text": "yo where you at", "meet": "Ocean Beach"}`: the NPC texts the
  player (notification in game unless that conversation is open). `meet` (optional) plans a meeting there.
- `POST /phone/player-text {"contact": "vn-0001", "text": "you around?", "no_reply": false}`: as if the player texted;
  the NPC answers like in game (prompt `phone_text`), and may use a phone action.
- `POST /phone/gamemaster`: the Game Master picks the contact who would text now and what they say (prompt
  `gamemaster_text`, role `gamemaster_evaluation`); returns `{contact}` (empty when nobody would). It also runs on its own
  every `gm_text_minutes` at most while the player is playing.
- `GET /phone/meetings`, `POST /phone/meetings {"contact", "place"}`: meetings. The NPC walks or drives there; if the
  game despawned them, they are respawned at the place (same model, same ViceNet ID) when the player gets within ~130 m.
  States: pending, traveling, waiting, met, expired, cancelled.
- `POST /phone/read/{id}`: mark a conversation read.
- `DELETE /phone/contacts/{id}` (1.31): remove a contact (their thread is deleted, they leave your group chats, open
  plans are cancelled; they still know you).
- `GET /phone/groups`, `DELETE /phone/groups/{id}` (1.31): group chats `[{id, name, members, messages}]`; delete one.
- Phone actions NPCs can add to a text: `MeetPlayer {"place"}` (acquaintance or closer), `BuckPlayer {"amount"}`
  (affinity 30+), `CancelMeeting`.
- Events: `phone_message`, `meeting_planned`, `meeting_started`.
- Decorators: `get_phone_contacts()`, `is_contact(actor)`, `get_text_thread(actor, count)`, `get_meeting(actor)`.

## Triggers

`POST /triggers {"yaml": "name: ...\neventCriteria: ..."}` registers a trigger (SkyrimNet trigger format) at runtime;
`GET /triggers` lists all with fire counts. File triggers live in `ViceNet\triggers\`.

## Hotkeys

`POST /hotkeys/{name}`: `record-speech-pressed`, `record-speech-released`, `text-input` (`{"text", "target"}`),
`toggle-game-master`, `continue-narration` / `game-master-scene`, `omnisight`.

## Dashboard data (1.31)

These are the dashboard's own endpoints (under `/api`, not `/api/v1`); read-only and handy for tools:
- `GET /api/feed`: the Live feed. Items are `{id, time, kind, who, text, data}`; a spoken line or text has
  `data.call`, the ID of the AI call that wrote it.
- `GET /api/calls`, `GET /api/calls/{id}`: AI calls (newest first; the last 1000). One call has the full request
  messages, the response, HTTP status, latency, prompt/completion/cached tokens and the estimated cost.
- `GET /api/meetups`: NPC-to-NPC meetups (the `PlanMeetup` action): `[{id, a_name, b_name, place, at, state, note}]`.
  States: planned, happening, happened, expired, cancelled. Both NPCs are placed there only when the player comes
  within `meetup_radius_m` of the place within `meetup_window_h` game hours after the time.

## Paired animations

`POST /animations/paired`: any two people (the player or NPCs) play the two halves of a two-person animation, with
the mod's own dictionaries and clips, through the same code as the PairedAnim actions. Mods' animations don't have to
be in the Settings list the AI picks gestures from.

```json
{"anchor": "<id>|player", "mover": "<id>|player",
 "anchorDict": "...", "anchorClip": "...", "moverDict": "...", "moverClip": "...",
 "forward": 0.6, "side": 0, "heading": 180, "loop": false, "ms": 0, "maxApart": 4}
```

Dictionaries and clips are names or `0x` hashes (`anchorDict` defaults to `moverDict`). The mover is placed relative
to the anchor (`forward`/`side` metres, turned by `heading` degrees; all 0 = the same spot, for animations built round
one origin) and both start on the same frame. `ms` > 0 stops it after that long. `maxApart` > 0 refuses two people
further apart than that (metres). 409 when the game isn't connected, the two are too far apart, or the game refused
(the reason is in `error`). `POST /animations/paired/stop` stops it. One pair plays at a time.

## Status tags

`POST /actors/{id}/status {"text": "topless", "ttlMs": 0}`: a mod's few words on a person (`id` can be `player`).
ViceNet shows them where it says what people have on: after the person's line in everyone's nearby list
(`| topless`), and in their own prompt (`Right now: topless.`). It's one short line that is always current, instead of
events that pile up. Each mod (from `X-ViceNet-Mod`, or `"mod"` in the body) has its own tag on a person, and several
are joined with `; `. Empty text removes it, and `ttlMs` > 0 lets it run out by itself.
`GET /actors/{id}/status` returns `{"mods": {mod: text}, "text": "..."}`.

## Your own fields on people (2.1.28)

`POST /actors/{id}/meta {"key": "loyalty", "value": 72, "description": "...", "prompt": true}`: keeps a value of yours on
a person. The field is `<mod>.<key>` (the mod from `"mod"` in the body or `X-ViceNet-Mod`), defined on first use with
its type taken from the value (number, true/false or text). The NPC's page shows it with your mod's name and when it was
set, and your mod's page on the Plugin Hub lists it. `"value": null` removes it. `"prompt": true` also puts it in the
person's own prompt as `loyalty: 72 (from YourMod)`. `GET /actors/{id}/meta` lists every field on them, each with its
source (`by`).

## What someone wears (2.1.28)

`POST /actors/{id}/worn {"items": ["1A2B3C4D", ...], "street": true}`: the clothing pieces a person has on, as the short
ids Hot-CofVIe shows (`id` can be `player`). ViceNet names each piece from the game's clothing catalogue and uses those
names for what everyone sees on that person, ahead of the Vision model's description (which then isn't asked about
them). `"street": true` adds "plus street clothes" (unnamed pieces). Unknown ids come back in `unknown`. An empty list
with `"street": false` removes it. `GET /actors/{id}/worn` returns `{"items": [names], "street": bool}`.

## People's lives (2.2.2)

`{id}` is an entity id, a record key, a ViceNet ID (`vn-0007`), a UUID or a name, everywhere below.

### Their day, home and work
- `GET /actors/{id}/schedule` -> `{person, schedule: [{startTime, category, locationName, locationCoords, days}], home, workplace, now, on_hold}`.
  `now` is the part of the day they're in (or the day on hold); `on_hold` is the override, if any.
- `POST /actors/{id}/schedule {"schedule": [{"startTime": "08:30" | 8.5, "category": "work|home|relax|errands", "location": "a place name | home | work", "locationCoords": [x,y,z], "days": "daily|weekdays|weekends"}]}`:
  their whole day, replaced. Places must be real (the game's place list). Their own schedule is kept, and
  `POST /actors/{id}/workplace {"reset": true}` brings it back. They remember the change.
- `POST /actors/{id}/home`, with one of these bodies:
  - `{"place": "Aurum Condominiums", "text": "Apt 7C, Aurum Condominiums"}`
  - `{"text": "...", "x": .., "y": .., "z": .., "kind": "apartment"}`
  - `{"here": true, "text": "my place"}` (where the player is)
  - `{"reset": true}` (the home they had)
- `POST /actors/{id}/workplace`, with one of these bodies:
  - `{"place": "Fleeca Bank, Vice Beach", "start": "09:00", "end": "17:00", "days": "weekdays"}`: their work hours, at that place.
  - `{"here": true, "name": "..."}`
  - `{"reset": true}`

### Tourists and hotel rooms
- `GET /actors/{id}/stay` -> `{person, tourist, visitor_kind, hometown, staying_at (address), hotel, room}`. `visitor_kind` is
  `tourist`, `international` or `snowbird` when the game made them a visitor. `room` is read from their address ("Room 214, ...").
- `POST /actors/{id}/stay {"hotel": "a hotel or motel by name", "room": "214", "hometown": "Columbus, Ohio"}` (any of them):
  they're a visitor staying there.
- `GET /tourists`: everyone ViceNet keeps who's a visitor, with where they're staying.
- `GET /hotels[?occupied=1]`: the game's hotels and motels, each with its `guests` (who's staying there, and their room).

### Getting home, leaving for work (events)
Every 10 s, each person with a ViceNet ID is checked against their day (or the day on hold). A move to the next part of
the day sends events on `GET /events/stream`, for triggers and mods:
- `npc_schedule_changed`: any move (`from`, `category`, `place`).
- `npc_left_home`: from home.
- `npc_left_for_work`: to work.
- `npc_arrived_home`, `npc_arrived_at_work`, `npc_arrived` (anywhere else): once they're there.
  `by: "seen"` means they were seen within 40 m of it in the game. `by: "schedule"` means they're not in the world:
  it's after the trip's time by car.

Each event's data: `vn_id`, `key`, `name`, `category`, `place`, `x`, `y`, `from`, `from_place`, `on_hold`. Companions with
the player aren't on their day, so nothing is sent for them. The first check on someone only learns where they are.

### A day on hold (a visit at home)
- `POST /actors/{id}/home-visit {"minutes": 90, "who": "Jason", "reason": "..."}` (or `"until": "22:00"`): they stay home
  until then. Their day is on hold, and they remember why.
- `POST /actors/{id}/schedule/override {"category": "home|work|relax|errands|visit", "location": "home | work | a place name", "x":..,"y":..,"z":.., "minutes": 60 | "until": "in 2 hours", "reason": "..."}`:
  anywhere, for a while.
- `POST /actors/{id}/schedule/resume`: their usual day goes on now. It also goes on by itself when the time is up.

The day on hold is what their schedule says while it lasts: where they are for the visit pin, texts, `GET .../schedule`
and the events above (staying home sends `npc_left_...` and `npc_arrived_home`). Events: `npc_schedule_override`,
`npc_schedule_resumed`.

### Bonds and households
A bond is what two people are to each other for good:
- `spouse`, `partner`, `parent`, `child`, `sibling`, `family`
- `roommate`, `household`
- `friend`, `coworker`, `ex`, `other`

Words like `sister`, `husband` or `mom` work too. Bonds are kept both ways (a parent's child is the child's parent) and in
the save chain (`bonds.json`). People bonded to each other:
- **Names:** they know each other's names.
- **Relationship:** they start well acquainted (familiarity, affinity).
- **Prompts:** their prompt lists their people ("Your people: Rosa Reyes (your older sister), ...").

Endpoints:
- `GET /bonds[?actor=id]`
- `POST /bonds {"a": id, "b": id, "kind": "sister", "label": "her older sister", "note": "..."}`
- `DELETE /bonds?a=id&b=id[&kind=sibling]`

A household is people who live together:
- `GET /households`, `GET /households/{hid}` (members with their bonds)
- `POST /households {"name": "the Reyes family", "kind": "family|couple|roommates|household", "members": [ids], "home_of": id}`:
  - **Home:** everyone moves in to one home: `home_of` is the member whose home it becomes (or give `"home": {address}`;
    by default it's the first member's). Each member's own home is kept and comes back when they leave.
  - **Bonds:** everyone is bonded to everyone else (family; `couple`: partners; `roommates`: roommates), unless `"bonds": false`.
  - **One each:** a person is in one household at a time.
  - **Changing one:** send `"id": "hh-3"` to change a household.
  - **Prompts:** a member's prompt says who they live with and where.
- `POST /households/{hid}/leave {"actor": id}` (back to their own home)
- `DELETE /households/{hid}`

Events: `npc_bond_set`, `npc_household_set`.

## What 2.1.47-2.2.3 added

| Feature | API |
|---|---|
| Moods from the game (2.1.95, 2.2.1) | `GET /actors/{id}/mood` -> `{game_mood, why, lasting, mood, talk_mood}`; `GET /moods` (everyone near in a mood); event `mood_change` (`mood`, `why`, `loud`); triggers `vicenet_mood_<mood>` |
| Companions (how long, what happened) | `GET /companions` (with `since`, `together`, `mood`); `POST /actors/{id}/follow {"on": true, "guard": false}` |
| Give All Gun (2.1.88) | `POST /companions/give-gun` (a plain copy of the gun in the player's hand, to every companion) |
| Real gun hand-overs (2.2.3) | the actions `AcceptItemFromPlayer` (the player hands a gun over: "take this Kozlov", in their hands or put away) and `GiveItemToPlayer` / `GiveItemToPerson`, through `POST /actions/{name}/execute`. The gun changes hands in the game with its parts and colours (kept per person in the save chain's `given_parts.json`). An NPC who gives you a gun puts it in your inventory. Results and failures come as `item` notices on `GET /events/stream`. An empty `gunparts_off.txt` beside ViceNet.exe turns parts off (plain guns, dropped at your feet as before). |
| Companion menu | the setting `companion_menu` (`GET/POST /config`, on by default): "Companion" beside the game's Greet / Taunt when the player focuses on a companion, with Give Item, Give... (Give Weapon, Give Bag), Take... (Take Weapon, Take Bag), Handhold and Anims. A bag someone holds for the player, and what is in it, is kept per person in the save chain's `held_bags.json`. Holding hands and the animations are for adults only. |
| Long guns on companions' backs (2.2.3) | the setting `back_guns` (`GET/POST /config`, off by default). Strangers near enough to see the gun know that person is armed. |
| Getting hurt stays with them (2.1.91) | `GET /actors/{id}/ordeal` |
| Employees (2.1.60-2.1.64) | `GET /employees`; hire, fire, raise, train, collect: the actions `HireNPC`, `FireNPC`, `GiveRaise`, `TrainEmployee`, `CollectEarnings`, `UpdateNPCRole` through `POST /actions/{name}/execute` |
| Business visits (2.1.75, 2.1.92-2.1.95) | `GET /business-visits` (the last 30, how each ended, and the ones going on); `POST /business-visits {"place", "kind"}` |
| IntelEngine stories | `GET /intel/stories` |
| Nemeses (2.1.93) | `GET /nemeses` (score, reasons, crew) |
| Outfits (2.1.76-2.1.94) | `GET /actors/{id}/outfit` (items, named pieces, kept and original clothes); `POST /actors/{id}/outfit/fix-face`, `/outfit/original`, `/outfit/copy {"from": "player" or id}`; dressing by description: the actions `ChangeOutfit`, `DressInStyle`, `WearClothes`, `TakeOffClothes`, `CopyOutfit`, `RemoveOutfit` through `POST /actions/{name}/execute` |
| Crouching is stealth (2.1.90) | `GET /player/stealth` -> `{crouching, speech_radius_m}` |
| Silenced guns, hurt cries, crews, visits | events `gunfire_silenced`, `npc_visit_arrived`, `meeting_planned`; `GET /visits`, `GET /rides` |

## Quests (2.2.5, phase 1)

A quest is a job one of your contacts offers you by text. The offer text carries the quest. Under it, in the in-game phone and on the dashboard: **Accept**, **Deny**, **Deny (Silent)**. The quest manager owns every change of state. Steps are checked against the game's own snapshots, never decided by the AI. Quests are saved per save chain in `saves/<chain>/quests/quests.json` (atomic writes).

**Statuses:** `draft` → `pending` (offered) → `in_progress` → `completed`; or `pending` → `declined` / `expired` / `cancelled`; `in_progress` → `failed` / `abandoned` / `cancelled`. A finished status never changes again. Deny and Deny (Silent) are both `declined`; `decisionMode` is `explicit` or `silent`.

**Deny (Silent):** nothing is sent and the giver is told nothing. In their prompts and in the `get_quest_status` decorator it reads as unanswered. Some game time later (1-3 hours) they may text again, as someone left on read. It has no relationship cost.

**Phase 1 objective types** (`GET /quests/objective-types` lists all of them, with the phase that brings the rest):

| Type | Params | Done when |
|---|---|---|
| `GoToLocation` | `locationKey`, `radius` (25) | you're within the radius of the place |
| `VisitLocation` | `locationKey`, `radius` (40) | the same, for an establishment's area |
| `MeetNPC` | `actorId`, `radius` (6) | they're in the game, alive, and you're within the radius |
| `WaitForDuration` | `minutes` (game) | that much game time has passed |
| `RemainInArea` | `locationKey`, `radius` (30), `minutes` | you've stayed that long (leaving starts the count again) |

A quest that uses any other type is refused with the phase it comes in.

**Locations** (`locations: {key: {...}}`): `{"place": "Ocean Beach"}` (a place ViceNet knows), `{"locationType": "home"|"work", "actorId": "vn-0021"}`, or `{"x":..,"y":..,"z":..}`. They're resolved when the quest is made; one ViceNet can't find refuses the quest.

**Rewards:** `rewards.money` is paid once when the quest is completed, on BuckMe (ViceNet's ledger, from the giver's own cash; your game wallet isn't changed), with transaction id `qtx_<questId>`. A payment that fails stays `owed` and is tried again. `rewards.affinity` (-20..20) changes how the giver feels about you.

| Endpoint | |
|---|---|
| `GET /api/v1/quests?status=&category=&actor=` | all quests |
| `GET /api/v1/quests/{id}` | one quest (with `availableDecisions` while pending) |
| `POST /api/v1/quests` | create and validate; `"offer": true` and `"message"` text it to you at once |
| `POST /api/v1/quests/{id}/offer` | `{"message"}`: the giver texts the offer |
| `POST /api/v1/quests/{id}/decision` | `{"decision": "accept"\|"deny"\|"deny_silent", "messageId"}` |
| `POST /api/v1/quests/{id}/abandon`, `/cancel`, `/track`, `/untrack` | |
| `GET /api/v1/quests/{id}/objectives`, `/participants`, `/history` | |
| `GET /api/v1/quests/objective-types`, `/capabilities`, `/debug` | |
| `GET /api/v1/actors/{id}/quests` | quests a person gives or is in |
| `POST /api/v1/phone/npc-text` | `questId` (one of their drafts): that text offers it |
| `GET /api/v1/phone/threads/{id}` | now with `quests`: each attached quest as it stands |

Example:

```json
POST /api/v1/quests
{"title": "Stranded at the Beach", "giverId": "vn-0021", "summary": "Come get me at the beach",
 "locations": {"pickup": {"place": "Ocean Beach"}},
 "objectives": [{"type": "GoToLocation", "params": {"locationKey": "pickup", "radius": 25}},
                {"type": "MeetNPC", "params": {"actorId": "vn-0021", "radius": 6}}],
 "rewards": {"money": 250, "affinity": 5}, "offerDurationGameMinutes": 120, "completionDurationGameMinutes": 240,
 "offer": true, "message": "Hey, my car died at the beach. Can you come get me? I'll give you $250."}
```

**Events** (on the bus, not short-lived: NPCs aren't told them by themselves): `quest_generated`, `quest_offered`, `quest_accepted`, `quest_declined`, `quest_silently_declined` (internal), `quest_started`, `quest_completed`, `quest_failed`, `quest_expired`, `quest_abandoned`, `quest_cancelled`, `quest_objective_started`, `quest_objective_completed`, `quest_objective_failed`, `quest_reward_paid`, `quest_reward_failed`. The rest of the spec's names are registered for later phases. Data: `questId`, `questType`, `questTitle`, `objectiveId`, `previousState`, `newState`, `reason`, `gameMinute`, `saveChain`.

**Decorators:** `has_active_quest(actor)`, `has_pending_quest(actor)`, `get_active_quests()`, `get_quest_status(questId)`.

**Settings** (dashboard: Quests > Settings): `quests_enabled`, `quest_max_pending`, `quest_max_active`, `quest_allow_multiple_active`, `quest_offer_expiration_minutes`, `quest_max_reward`, `quest_ledger_rewards_enabled`, `quest_relationship_consequences_enabled`, `quest_auto_track`, `quest_notifications_enabled`, `quest_debug_enabled`.

**Not in phase 1:** IntelEngine writing quests by itself, templates, chains, follow-ups (phase 3); spawned participants, combat and vehicle steps (phase 4); quest items (phase 5); following, races and photos (phase 6).

## What 2.2.4 added

| What | Where | Notes |
|---|---|---|
| `npc_flee_changed` event | event bus, triggers | The game's own flee flag on someone changed. Data: `fleeing` (bool), `name`. Default trigger `vicenet_flee_stopped` makes them say something when they stop running (starting to flee is the `vicenet_mood_terrified` trigger). |
| `can_hear_player` decorator / `canHearPlayer` field | decorators, actor info | The game's own hearing check (`_CAN_PED_HEAR_TARGET_PED`) on the player, for people within 40 m. Missing when it wasn't read. Something the player does quietly where they stand doesn't reach people who can't hear or see them, so they can't talk about it or pass it on. Loud things (gunfire, crashes, sirens, shouts) still carry. |
| `ViceNet_TalkToPlayerPackage` | packages | The talk package when the partner is the player: stop, face, follow at talking distance, kept on until 30 s after their last word. `ViceNet_TalkPackage` is now for people talking with each other only. People in the same game group (walking together) get neither: they keep going. |
| Hit location | `mood_change` `why`, hurt lines | The last-hit bone the game reports is the joaat of the bone's name (`skel_r_hand`, `skel_l_calf`...), not a GTA V skeleton id. Bones ViceNet doesn't know are logged and not named in the line. |
| `workplace_blips` setting | `/api/settings` | Blue, named map icon on each place with at least one employee posted. |

## What 2.2.6 added

| What | Where | Notes |
|---|---|---|
| `entity`, `vn_id`, `name` on action events | `action` event `data` | Every action event now carries the live ped id (`entity`), the persistent id (`vn_id`, empty for someone who isn't persistent) and the name. |
| `hostile_gun_pct` setting | `/api/settings` | Chance (0-100, default 60) that a hostile visitor or crew comes with guns out and shooting. Otherwise they come with fists up first. Rolled per visit, never from what the player is holding. |
| SMS notices | game | Incoming texts use VISE 0.9.7's native phone notification (`VISE::_PHONE_NOTIFY`): the game's bottom-right pill with its sound. On an older VISE, the previous card is used. |
| Map icons | game | Workplaces (blue, "<place> (N working)") and each in-progress quest's current step (yellow, "Mission: <title> - <step>") are drawn through VISE's game UI blips, every 4 s. |
| Urgent lines cut in | speech | A line from the combat model, or from a fear, threat, pain or shock trigger (`trigger:vicenet_mood_*`, `vicenet_flee_stopped`, combat/hurt/aim keys), stops an ordinary line that is playing and starts at once. Ordinary lines still queued are dropped. |
| Questions between NPCs | dialogue | A line said to another NPC that asks something always gets that NPC's answer, past `speaker_follow_ups`, `max_chain_depth` and the speaker-choice model. Not when they're over 25 m apart, can't hear it, are in a fight, or stay busy for 4 s. A chain of questions stops after 12 lines. |
| `POST /api/fw/employees/{key}` `do: "edit"` | dashboard | Body fields: `role`, `desc`, `terms`, `start`, `end`, `work`, `pay`, `cut`, `manager`, `allday`, `armed`. Only the fields sent change. |
| `POST /api/fw/employees/{key}` `do: "outfit"` | dashboard | `mode`: `role` (the role's outfit), `none`, `custom` (what they wear now is kept as their work outfit), or `like:<key>` (another person's look). |
| `POST /api/fw/roles` `do: "apply_role"` / `"apply_all"` | dashboard | Puts a role's outfit on everyone in that role, or on all employees. Managers keep their own look unless `managers: true`. |
| Business visitors aren't staff | `POST /api/v1/packages`, `POST /api/v1/actors/{id}/memories` | While someone is a visitor on a business visit, a package or memory saying they work there or for the player (works for/at/here, my/your boss, employee, payroll...) gets 409 `this person is a visitor on a business visit, not staff`. Everything else is accepted as before. |
| Quest card fields | quests, phone | The phone card shows "Why:" (the quest's `summary`) and "Job:" (its steps in order). The giver is told the steps and not to ask for anything beyond them. |

## What 2.2.7 added

| What | Where | Notes |
|---|---|---|
| Quest steps, phase 2 | `/api/v1/quests` objectives | `SpeakToNPC` {actorId (default giver), exchanges (2)}, `TransportNPC` {actorId, locationKey, radius 30}, `EscortNPC` {actorId, locationKey, radius 30}, `ReportBack` {actorId (default giver), how: text, person or either}, `RecruitNPC` {actorId}, `ReturnToNPC` {actorId (default giver), radius 6}. |
| Quest steps, phase 3 | `/api/v1/quests` objectives | `PersuadeNPC` {actorId, goal}, `ObtainInformation` {actorId, info}, `IntroduceNPCs` {actorId, otherId}, `MakeDecision` {options: 2-4 strings, actorId (default giver)}; the choice is written to the objective's `params.chosen`. `AttendEvent` {locationKey, hour, minute, minutes 20, radius 40}, `EndVisit` {actorId}. Phase 4 and later are still refused. |
| `POST /api/v1/quests/generate` | quests | `{"giverId": "vn-..."}` or `{}` (IntelEngine picks a contact). IntelEngine writes a job and the giver texts it. Answers the quest, or 409 with the reason. |
| `quest_intel_enabled`, `quest_intel_minutes` | `/api/settings` | IntelEngine's own job offers (default on, at least 40 real minutes apart). |
| `POST /api/v1/actors/{id}/goto` | actors | Body: `x`, `y`, `z` or `place`, plus `radius` (2.5 m), `timeoutSeconds` (120, at most 1800) and `run`. Answers `gotoId`, `vn_id`, `entity`. A companion's following is paused for the trip and given back afterwards. |
| `actor_goto_finished` event | event bus | Data: `gotoId`, `result` (arrived, failed or timeout), `reason`, `vn_id`, `entity`, `x`, `y`, `z`. |
| Fight detection | combat state, decorators | Someone counts as fighting only when shooting, in a fist fight, or in the game's combat or flee state with a threat they can see or hear. The game's flags alone no longer count. |
| `end_combat` | ViceNet.asi `game` executors | Takes someone out of the game's combat task (on foot at once; in a car the normal clear). |

## What 2.2.8 added

| What | Where | Notes |
|---|---|---|
| `locationKey` on person steps | quest objectives | `MeetNPC`, `SpeakToNPC`, `ReturnToNPC`, `ReportBack`, `RecruitNPC`, `PersuadeNPC`, `ObtainInformation`, `MakeDecision` and `IntroduceNPCs` take an optional `locationKey`: where the person is for the step. Left out, it's the quest place the step's `description` names, or where the step before ends. A key that isn't in the quest's locations is refused. |
| Presence | quests | Within 180 m of a person step's place, the people it needs are brought there (walked, placed out of sight, or made again out of sight). The player's companions are never moved. |
| After a step | quests | `TransportNPC` done: the passenger gets out and walks to the place. `EscortNPC` done: someone who joined only for it stops following. |

## What 2.2.9 added

| What | Where | Notes |
|---|---|---|
| Off-limits places | quest validation | A quest location at, or within 60 m of, a restricted or hostile place is refused with the reason. That means police, prisons, bases, airside, industrial and utility sites, gated sites, and places the player was warned off. All quest steps are non-violent. |
| Person step place fallback | quest objectives | A person step with no `locationKey` that names no place and follows no place-ending step gets a `where_<vn_id>` location: the person's work, else their home. |
| `PEDSAFE <req> <x,y,z> <flags>` | ViceNet.asi pipe | The game's safe spot for a person near a point (`GET_SAFE_COORD_FOR_PED`), plus the interior it's in. Quest placement uses it. |
| `player_said`, `player_antagonized`, `player_bought`, `player_atm` events | event bus | Importance 1, short-lived. The player's interaction lines, with data `context` and `to`. Purchases, with data `amount`, `place` and `ate`. ATM use, with data `amount` and `kind` (withdraw or deposit). Purchase and ATM witnesses are only those with line of sight to the player, or within 3 m. |
| Map icon on people | game | A person step's icon and the tracked waypoint follow the person's exact position (2 m, every 2 s) whenever they're in the world. |

## What 2.2.10 added

| What | Where | Notes |
|---|---|---|
| Quest steps, phase 4 | objectives | `DefeatHostiles`, `SurviveEncounter`, `ProtectNPC` (with `count` 1-6, `who`, `style` gun or fists, `locationKey`; `seconds` for survive; `actorId` for protect). `DefeatNPC` and `CompleteBrawl` (with `actorId`). `LoseWantedLevel`. `AcquireVehicle` (with `ownerId` or `model`, and `locationKey`). `DeliverVehicle` and `ProtectVehicle` (with `locationKey`, `radius`, `minHealth`), and `KeepVehicleIntact` (with `minHealth`, `seconds`): these three need an `AcquireVehicle` step before them. |
| Quest steps, phase 5 | objectives | `AcquireItem` and `DeliverItem` (with `item`, `actorId`): handed over in person, tracked by the quest. `CollectMoney` and `TransferMoney` (with `actorId`, `amount`): real money. Phase 6 is still refused. |
| Business visit endings | `bizPick` | `if_yes`, `if_no`, `if_no_do` (attack, leave_angry or leave), `amount`, `payer` (player, them or none). Filled in by kind when missing. |
| `BizAgreed`, `BizRefused` actions | actions | Eligible on an undecided business visit (decorator `business_visit_open`). |
| `manager_notes` | `POST /api/fw/employees/{key}` with `do: "edit"`, and the employee JSON | The player's notes for a manager. |
| `despawn_hard` | ViceNet.asi `game` executors | Deletes a ped the deferred delete left behind (out of its car and tasks, then `DELETE_PED`), or hides it for good. |
| `standing_close` event | event bus | Short-lived. Data: `distance`, `threat` (1-5, also the importance). Actors: who's standing close, then the person. |
| `SetPace` action | removed | The pace is set with `/pace` or the menus. |

## What 2.2.40 added

- `GET /api/v1/memory/eligibility`: memory eligibility. Returns:
  - `stats`: memories generated, plain records, insignificant events rejected, witness entries rejected, duplicates prevented, deferred to diary, memory calls avoided, queued jobs purged, background waits for the player, and rejected by type.
  - `recent`: the latest 100 decisions. Each has the event, its type, the importance, the decision (`rejected` / `diary` / `queued` / `memory` / `plain_record`), the reason, the witnesses, the people it was kept for, whether a memory call was made, and the memories made.
  - `thresholds`, `pending_observations`, `diary_notes_waiting` and `player_reply_pending`.
- `GET /api/v1/memory/cleanup`: a dry run listing old segment memories that only record a greeting or nothing happening.
- `POST /api/v1/memory/cleanup`:
  - `{"apply":true}` sets those memories aside. They're kept on file and marked unused.
  - `{"restore":true}` puts them back.
- `GET /api/v1/dialogue/player_replies`: every line you said to someone. Each has its status (`pending` / `delivered` / `failed` / `cancelled` / `superseded`), the reason when there was no answer, the number of tries and how long it took.
- `GET /api/v1/locomotion`: each walk now also has:
  - `independent`, `arrival_radius_m`, `standing_spot`, `slot`, `speed` and `restart_reason`;
  - `arrival_detected` and `completion_acknowledged`;
  - `distance_to_target_m` and `distance_to_spot_m`;
  - `not_stopped_why`, `pending_intent` and `arrived_not_said`.
  
  The top level adds `stale_updates_rejected` and `duplicate_arrivals_ignored`.
- Settings: `mem_persist_importance` (default 5) and `mem_diary_importance` (default 3).
- Loco reports from ViceNet.asi (`{"t":"loco"}`) carry, for independent walks, `arr`, `dm`, `slot`, `sx`/`sy`/`sz`, `spd`, `rs` and `indep`.

## What 2.2.39 added

- **Settings:** `retr_w_explicit`, `retr_w_request`, `retr_w_conversation`, `retr_w_entity`, `retr_w_commitment`, `retr_w_state`, `retr_convo_lines`, `retr_required_at`, `retr_min_score`, `retr_relative_cut`, `retr_cap_simple|ambient|standard|task|complex`, `retr_bias` (a map of action name to number, replaced whole on save) and `companion_casual_quests`.
- **POST /api/v1/dialogue/respond**
  - `npc` and `target` take any of a person's IDs.
  - `target: "auto"` lets the recipient be chosen.
  - An unknown target answers 404; it no longer defaults to the player. An empty target still means the player.
  - The answer includes the resolved `npc` and `target`.
- **POST /api/v1/dialogue:** `speaker` and `listener` take any ID; an unknown `listener` answers 404.
- **GET /api/v1/dialogue/routing:** each line's routing (requested, subject, candidates, final, name_known, reason, fallback, fallback_why, ai_picked, responder, dropped).
- **GET /api/v1/combat:** people's combat, fear and protection state, and the recorded changes.
- **GET /api/v1/memory/attribution?npc=:** that person's memories with the events behind them (facts: initiator, recipient, subject, executor, utterance, outcome, as_given), the replaced summaries and the recalled context.
- **GET /api/v1/clothing/slots[?item=]:** where the game's slots came from, the IS_META_PED_USING_COMPONENT state, slot names, and an item's slots.
- **Memories** have `events`, `facts` and `invalid`.
- **Decorators:** `can_attack_player`; `can_ask_player_for_help` is now really set.
- **ViceNet.asi commands:** `METAUSE <req> <ped> <hash,...>` and `PROTECT <ped> <1|0>`. It sends `{"t":"prot"}` when it takes a fight with the player off a protected person.

## What 2.2.38 added

- `GET /api/v1/context/reports` now has `role_failures` (failed calls of roles with retries/JSON output: time, role, provider, model, who, why) and `by_role` (calls, tokens, cost per role). Each report's `retrieval` explains the action shortlist: the utterance, concepts, open request, follow-up flag, references, and each action's scores (required, selected or excluded, with reasons).
- Roles (`GET/POST /api/roles`): `reasoning_effort` (low, medium, high or empty), `json_output` (bool) and `retries` (0-3) per role. There's a new role, `IntelEngine`.
- `POST /api/fw/outfits/{id}` takes `persist` (`permanent` by default, `temporary` or `uniform`). The answer has `result` (the verified outfit result: status, applied, rejected, removed, actual, note) for wear and change, and `persist` (a message, for uniform).
- `POST /api/v1/employees/bulk` `{keys:[...], do:"fire"|"fix_outfit"|"outfit_none"}`.
- `GET /api/fw/employees`: each employee has `uniform` `{state, why, at, tries}`. Roles have `male_pieces` / `female_pieces`. `POST /api/fw/roles` `do:"clear_outfit_male"|"clear_outfit_female"`.
- `POST /api/v1/workplace/spot` `{id, do:"remove"|"archive"|"restore"}`. Spots have `archived`.
- `GET /api/v1/navigation/tasks`: independent NPCs' supervised trips (state, attempts, why, log). Companions never appear.
- New actions: `RequestAssistance`, `AcceptAssistanceQuest`, `DeclineAssistanceQuest`. New decorators: `can_ask_player_for_help`, `assistance_ask_open`.
- Settings: `quest_in_person`, `quest_in_person_cooldown_min`.
- NPC records: `diary_upto`, `personal_clothes`, `last_good_clothes`, `outfit_revs`.

## What 2.2.37 added

- The dialogue context compiler: each dialogue line's prompt is built for what it needs (profiles simple, ambient, standard, task, complex, each with a token budget), with only the relevant actions in a compact form. Settings: `ctx_optimize` (off = the old prompts), `ctx_budget_simple` / `_ambient` / `_default` / `_task` / `_complex`, `ctx_dynamic_actions`, `ctx_max_actions`, `ctx_max_memories`, `ctx_max_exchanges`, `ctx_knowledge`, `ctx_conditional_vehicles`, `ctx_conditional_env`, `ctx_debug`.
- `GET /api/v1/context/reports`: the last 60 compiled dialogue contexts (`profile`, `budget_tokens`, `estimated_tokens`, `section_tokens`, `eligible_actions`, `selected_actions`, `excluded_actions`, `memories`, `events`, `evicted`, `compile_ms`, `actual_input_tokens`, `cached_input_tokens`; with `ctx_debug` also `prompt` and `legacy_prompt` / `legacy_tokens`), plus `median_estimated` / `median_actual`. Each dialogue entry in the AI call log carries `context` (the same breakdown).
- `POST /api/v1/actions` takes optional retrieval metadata (all optional; existing calls work unchanged): `compactDescription`, `intentTags`, `contextTags`, `categoryTags`, `priority`, `examples`, `requiredContext` (older name `contextRequirements`), `alwaysInclude` (still only when eligible, within the action cap and the budget, and when its required context matches). Registering, changing or deleting an action updates the index at once. A shortlisted mod action without a compactDescription gets its full parameter definitions; actions that aren't shortlisted never send their parameters.
- `POST /api/v1/decorators` takes optional dialogue metadata: `includeInDialogue`, `topics`, `npcStates` (companion, in_vehicle, on_foot, combat, police, at_work, employee), `priority`, `tokenBudget` (trimmed at a sentence boundary), `essential` (never cut), `actions` (included whenever one of these actions is shortlisted). Called with the speaker's id.
- New prompts `dialogue_system_compact` and `dialogue_user_compact` (editable). If you've edited the old dialogue prompts (`dialogue_system`, `dialogue_user`, `submodules/character`, `submodules/voice`, `submodules/rules`), lines keep using the old layout with your edits.

## What 2.2.36 added

- `GET /api/v1/intents`: conversation intents (why someone came over and whether it was really said): `intent_id`, `speaker`, `live_entity`, `name`, `target`, `reason`, `source` (visit, business, quest, approach, goover, intro), `topic`, `needs_intro`, `required`, `want_reply`, `state` (pending, queued, delivered, awaiting, completed, deferred, failed, cancelled), `attempts`, `quest_id`, `objective_id`, `visit_id`, `delivered_line`, plus a `log`.
- New event `npc_intent_delivered` (`intent_id`, `source`, `topic`, `quest_id`, `objective_id`, `visit_id`): a line that carries the reason was actually played to the target.
- `ApproachPlayer` params: `purpose`, `initiateConversation` (true by default when there is a purpose), `urgency`. With a purpose they say it on arrival and it stays owed until said; without one the approach is silent.
- `outfit_changed` payload (2.2.36): `actor_id`, `requested_outfit`, `applied_components`, `rejected_components`, `actual_components`, `actual_description`, `status` (applied, partially_applied, rejected, repaired, rolled_back, unverified), `identity_preserved`. Only sent when something really changed. `GET /api/v1/outfits/transactions`: the recent verified changes.
- Quest objectives: `SpeakToNPC` takes `topic`, `requiredIntent`, `requirePlayerInitiation`, `requireAcknowledgement`. `CollectMoney` takes `topic`, `agreement` (`required` by default, or `none`), `reason`. `TransferMoney` takes `autoPay`. New `VisitPlayer` (`actorId`, `destinationMode`, `locationKey`, `purpose`, `requiredTopic`, `requireConversation`, `requirePlayerResponse`, `allowReschedule`) and `BusinessVisitStage` (`stage`: arrive, yes, no, depart; used by business visits).
- Branching on any objective: `onSuccess`, `onFailure`, `onDecision` (MakeDecision option → objective id), `outcomeId`, `endsQuest`. Without them, objectives run in order as before.
- Quests carry `transactions` (`transactionId`, `questId`, `objectiveId`, `kind`, `senderId`, `senderName`, `recipientId`, `recipientName`, `amount`, `currency`, `item`, `reason`, `status`: pending, completed, ledger, failed, uncertain) and `followUpOf`. `POST /api/v1/quests/{id}/transactions/{objectiveId}` `{"status":"completed"|"failed"}` settles an uncertain one. New event `quest_transaction`.
- Templates: `debt_collector` is now MeetNPC, SpeakToNPC, CollectMoney, ReportBack. New `business_protection_visit` and `personal_assistance_visit` (`encounter: true`: the giver comes to you; no text offer). Templates can have 2 to 5 steps (the mission maker still takes 2 or 3).

## What 2.2.35 added

- `GET /api/v1/locomotion` now also returns `companions` (each companion on foot: `mode` — FormationFollow, NativeRouteFollow, BreadcrumbRoute, NarrowPassage, Recovering, Arrived — `distance_m`, `to_spot_m`, `separated`, `recovery_step`, `single_file`, `on_your_path`, `mode_since`), `introductions` (per NPC pair: `state` unknown / ready / introduced / deferred / declined, `exchanges`, `need`) and `routing` (why a line did or didn't get a continuation).
- New event `npc_introduced_self` (`vn_id`, `name`, `to`): an NPC told another NPC their first name; the listener knows it from then on (kept, source "they introduced themselves").
- Prompt data: `TargetNameKnown` (false when the speaker doesn't know the name of who they talk to; `TargetName` is then a description, never the name).

## What 2.2.34 added

- Decorators `asked_along(actor)` (the player or a companion asked them to come along in the last 2 minutes) and `with_player_or_asked(actor)`. The built-in rules: FollowPlayer needs `asked_along == true`; BecomeCompanion and FollowPlayerInCar need `with_player_or_asked == true`.

## What 2.2.33 added

- Nothing new in the API: a fix to the phone screen script (scripts\lib\vicenet_phone_screen.luau).

## What 2.2.32 added

- Nothing new in the API: PR #103 (bag hand-overs) merged with 2.2.31.

## What 2.2.31 added

- `GET /api/v1/stealth`: the party's stealth state (Normal, Cautious, Stealth, Combat, Recovering), where you are (Authorized, Public, Restricted, Unauthorized, Unknown), whether you're crouched or told them to keep quiet, the whisper radius (4 m), lines held back, and who whispers.
- `GET /api/v1/carfollow`: Follow-in-car sessions (generation id, convoy slot) and the supervisor's state per driver every second: mode (following, catching_up, decelerating, approaching_stationary, parking, parked_waiting, need_driver), gap, height difference, both speeds, closing speed, braking distance needed, cruise speed asked, the top speed, task reissues, driving style.
- Plugin command `CARFOL <driver> <veh> <max m/s> <rush 0|1> <slot> <task 0 coord|1 follow|2 escort> <gen>` / `CARFOL <driver> off <gen>`; state lines `{"t":"carfol",...}`.
- Settings: `companion_stealth`, `car_follow_supervisor` (default on), `car_follow_task` (coord | follow | escort), `car_follow_supervisor_overflow` (default off). `companion_car_mph` is a ceiling now (55 for new configs).
- Dialogue lines carry `whisper` (heard within 4 m); the dialogue event of a companion's whisper has no words.
- Event `item_handed` has `via_menu` (false: said in talk, which uses the game's hand-over too since PR #102).

## What 2.2.30 added

- Inner thoughts are removed: no prompt asks for a THOUGHT line, none are kept, shown or fed back, and the `player_thought` / `npc_thought` trigger responses make no AI call (they do nothing). A THOUGHT line a model writes anyway is still cut from the reply, never spoken. The `thoughts`, `thoughts_kept` and `thought_chance` settings no longer do anything.
- Live Feed items carry their AI call (`llm`) more often: besides an explicit `call` id, the newest call of a role that makes that kind of line, made in the last 20 s for the person the line is from (or a person a Game Master line names).

## What 2.2.29 added

Situational awareness (`situational_awareness`):
- `GET /api/v1/situation`: activity sessions going on and recently ended (type, status suspected / recognized / active / interrupted / resumed / completed / abandoned, confidence, evidence and contradicting evidence, each person's part: participant, passenger, witness, staff, unaware), the recognition log and the player observer log.
- `GET /api/v1/situation/npc?id=`: one person's awareness: their activities and role, the evidence they saw, the prompt text, the events they know (working memory), their shared experiences.
- `POST /api/v1/situation/observe` `{type, text, actor?, target?, confidence?}`: a mod reports an interaction it detected (event `ext_interaction`).
- Recognised: time_together, dining, drinks, shopping, transport, combat, suspected_robbery, business (your place), medical. Deterministic rules on the snapshot and events; no model calls.
- Events: `activity_started`, `activity_recognized`, `activity_updated`, `activity_interrupted`, `activity_resumed`, `activity_completed`, `activity_abandoned`, `activity_participant_added`, `shared_experience_created`, `player_movement`, `player_building`, `player_weapon`, `ext_interaction`.
- Shared experiences are kept in `saves/<profile>/sharedexp.json` (one per kind, person and day; repeats are counted).
- Native coverage: `docs/NATIVE_EVENT_COVERAGE.md`.

Relationships (`relationship_progression`):
- `GET /api/v1/relationship?id=`: affinity, trust, respect, loyalty, familiarity (0-100), romantic, level (Hostile … Trusted Companion), loyalty tier for staff and crew.
- `GET /api/v1/relationship/history?id=`: the ledger (every change, its source, base and applied values, the diminishing factor).
- `GET /api/v1/relationship/rewards`: the reward kinds and values. Override them with the `relationship_rewards` setting (by kind).
- `POST /api/v1/relationship/apply` `{id, tx, kind | deltas, reason?, requested?, romantic?}`: a validated change (deltas within ±15 each); the same tx is never applied twice. Event `relationship_changed`.
- Trust, respect, loyalty and romantic interest are kept in `saves/<profile>/relattrs.json`; affinity and familiarity stay in relationships.json.

Invitations, favors and needs (`conversation_offers`, `npc_needs`, `activity_suggest_cooldown_min`):
- `GET /api/v1/offers`: invitations and favors and where they are (pending, open, accepted, declined, postponed, done, abandoned, expired, cancelled).
- `GET /api/v1/needs`: companions' hunger, thirst, fatigue, boredom, stress, social need, fun.
- `POST /api/v1/offers/generate` `{id, kind?, why?}`: have someone ask (kind: dining, drinks, shopping, beach, park, time, ride; empty: their own pick, which may be nothing).

Staff and vehicles:
- `GET /api/v1/workplace`: scenario spots seen used at your workplaces (occupied, reserved, failures), boundaries, the activity log, occupation profiles.
- `POST /api/v1/workplace/boundary` `{place, radius}` (5-120 m); `POST /api/v1/workplace/occupation` `{profile, scenarios: [scenario name prefixes]}`.
- Settings `staff_sandbox`, `staff_activity_weights` (occupation, environment, coworker, observe, walk, phone).
- `GET /api/v1/business/visits`: business visits going on with their lifecycle (Traveling, Arrived, Waiting, In Conversation, Awaiting Decision, Resolved, Failed).
- `GET /api/v1/vehicles/spawn-spot?x=&y=&z=&min=&max=&purpose=`: a safe roadside spot (reserved 3 minutes); `GET /api/v1/vehicles/reservations`.

## What 2.2.28 added

- `GET /api/v1/social/identity?a=&b=`: what person a knows about person b (name or only their look, how they know them, b's role as a sees it, where it came from). a and b: entity id, NPC key or name.
- `GET /api/v1/social/known?id=`: one person's view of everyone around the player.
- `GET /api/v1/social/learned`: the names learned this save chain, with how and when (`saves/<profile>/social.json`). Names learned before 2.2.28 still count; their source reads "learned earlier".
- New knowledge rules: a visitor and the crew they came with know each other's names; a customer and the employee serving them know each other's role, not their name.
- A line's prompt has the person's job now (their role at your place) before the bio's occupation.
- Event `npc_name_learned` (`name`, `how`): someone learned another person's name.
- `GET /api/v1/dialogue/traces`: every NPC line timed by stage (prompt_built, first_words, spoken, voice_requested, total), the last 300, with median / p90 / p95. Shown on Debug → Dialogue timing.
- `GET /api/v1/memory/working?id=`: what a person saw or did in the last 15 minutes, where their things came from (hand-overs and purchases, `saves/<profile>/provenance.json`) and the text their prompt gets. Shown on Debug → Who knows what.
- Settings `causal_context` (default on): a line's prompt has that working memory and where their things came from. `gm_developments` (default on): GameMaster scenes start from what both people saw lately and haven't discussed (an hour per pair); what only one saw is marked.
- StopFollowing chosen by the AI needs words for it: their line (or your last words to them) has to be about leaving; menu, dashboard and the game's own reasons still work as before.
- Someone who quits while riding in your car stays seated until you get out or the car stands still for 20 s.

## What 2.2.27 added

- **`GET /api/v1/locomotion`** returns `{"walks":[{"id","name","req","owner","state","why","distance_m","to","priority","reassigns","x","y","z","at","started","recoveries"}]}`, newest first.
- **Events:** `locomotion_started`, `locomotion_completed`, `locomotion_failed`, `locomotion_suspended`, `locomotion_recovery_started`, `locomotion_target_unreachable` (data: `owner`, `why`, `distance`). These aren't kept as NPC context.
- **ViceNet.asi `{"t":"loco"}` lines:** `id`, `req`, `owner`, `ev` (started, completed, failed, suspended, cancelled, recovery, refused), `why`, `d`, `type`, `prio`, `re`, `to`, `x/y/z`.
- **Owners and priorities:** `approach` 50, `goto` 50, `talk_follow` 40.
- **CLOTHSET:** first the new pieces are put in, then the game's copy of what the ped wears (`_COPY_PED_OUTFIT_TO_COLLECTION`) is added into the same outfit. This is used only when every new piece and every body item is in and nothing in the remove list is. Otherwise the outfit is rebuilt item by item, refusing any change that would lose a body item.

## What 2.2.26 added

- **Events:** `hand_hold` (data `via_menu`), `hand_hold_end` (`why`), `item_handed` (`item`), `gun_given` and `gun_received` (`gun`), `paired_anim` (`anim`, `with_player`, `via_menu`). There are five new default triggers that react to them.
- **ViceNet.asi `ACT talk_hold <companion> <whoever> <seconds>`:** holds a companion's following while they talk to someone (0 ends it). `approach` to anyone but the player sets 45 s by itself.
- **ViceNet.asi `approach`:** uses the route planner at any distance, ignores a repeat while the ped is already on its way to the same target, and stops at 1.6-2.6 m.
- **`talk_package_idle_s`:** the default is now 40 (it was 10). It's migrated only from the old default.
- **Quests:** `questPersonOK` rejects people who are down or dead, gang members (`REL_GANG_*`), and anyone with a grudge (nemesis score 10+) as a step's `actorId`/`otherId`, except in `DefeatNPC` and `CompleteBrawl`. `offLimitsAt` adds gang ground.

## What 2.2.25 added

No new endpoints or settings. Merged with PR #100 (the companion menu); see its own section.

- **ViceNet.asi `ACT despawn_hard`:** a ped on the "gone" list (after `despawn`) is still acted on when the game's nearby-ped list has it this tick.

## What 2.2.24 added

No new endpoints or settings.

- **Mission tag-along (`runQuestTagAlong`, every 2 s):** the person in a running `ProtectNPC` step becomes a companion once the player is within 25 m or the hostiles have spawned. The person being brought in an `IntroduceNPCs` step (`actorId`) becomes one when they're within 15 m of the player and the meeting place is elsewhere. They're released (stop following) when no current step needs them, unless they were already a companion.
- **`travel`:** the employee "due at work" redirect is skipped while `questKeepsThem` is true.

## What 2.2.23 added

- **`GET /api/v1/quests/blocks`** returns `{"blocks":[{"type","label","needs","fight"}], "templates":[{"id","name","blocks","seed","ok"}]}`. These are the mission maker's parts (objective types the game can check now) and the 30 templates.
- **`POST /api/v1/quests/generate`** takes the new fields `blocks` (2 or 3 objective types, in order), `template` (a template id, `"random"`, or `""` for free) and `hint`. With a shape, the job's objectives must be exactly those types in that order. Otherwise IntelEngine is told why and tries again (up to 3 tries).
- **Phone threads for the player** (`GET /api/v1/phone/threads/{id}`, the in-game phone, the contact list) show only the newest in-person note, shortened. The stored thread and what the NPC is given are unchanged.

## What 2.2.22 added

No new endpoints or settings.

- **ViceNet.asi personal space (`spaceTick`, every 400 ms):** covers peds given `approach` to the player, `goto` to a spot within 6 m of the player, or a talk or follow package aimed at the player in the last 60 s. Within 1.8 m, still moving (over 0.6 m/s) and heading at the player, they're cleared and turned to face the player. Companions are left alone.
- **Downed witnesses:** `noteDowns` records who was within 25 m when someone first showed as down. A companion's worried mood says "just went down" only for a witness, within 2 minutes.

## What 2.2.21 added

No new endpoints or settings.

- **Player target choice:** with no target picked, `selectTarget` tries `partnerTarget` first. That is the last 3 people the player talked with in the last 5 minutes who are still within speech range. A name in the line, a question from one of them, or facing one of them decides. Otherwise the Decisions LLM chooses between them only. A greeting to someone new within 4 m falls through to the facing rule.
- **"Said and done since you last spoke"** now also lists the last 5 minutes of the player's conversation with others, as heard by the speaker.
- **Game Master scenes:** a pair is skipped when neither is a companion and either is in `inPlayerConvo`. With the player in earshot, the player's lines are left out of the scene's heard lines and events, and a topic matching them (`topicFromPlayerTalk`) is dropped. The Agency conversation lens follows the same rules.
- **ViceNet.asi:** companions on the follow task probe 1.6 m ahead (LOS probe, flags 19) at knee and chest height, then vault or route round.

## What 2.2.20 added

| What | Where | Notes |
|---|---|---|
| `place_info` as an override | customers, `[PLACE]` note, business event planning, IntelEngine employee jobs, staff visit texts, missed-visit outcomes | Framed as what the place really is, over its name and category. |

## What 2.2.19 added

| What | Where | Notes |
|---|---|---|
| Name masking | `maskUnknownNames` | Never masks the speaker's own name parts, the player's name, names of anyone the speaker knows, or place-name words. One-word names only for people within 60 m or seen in the last 10 minutes. |

## What 2.2.18 added

| What | Where | Notes |
|---|---|---|
| Visit text | business visits | The place's manager (else staff) texts the player when a visit is announced. Source `business_visit`, no extra notice. A second text gives the outcome when the player wasn't there for the end (missed, or more than 150 m away). |
| Crew timing | hostile visits | The crew spawns when the leader is within 220 m. The leader waits at 30 m until every live crew member is within 35 m of the target (max 60 s). `Visit.CrewIDs`. |

## What 2.2.17 added

| What | Where | Notes |
|---|---|---|
| Streaming | `chatStream` (llm.go) | `"stream": true` on OpenAI-style providers, read as SSE. A non-streamed answer is used whole. |
| Reply order | `dialogue_system` / `submodules/guidelines` and `submodules/rules` prompts | TONE, line, THOUGHT, EMOTE, ACTION, VIBE. `lineReady` speaks the line once the next label begins. |
| Player replies | dialogue | No claim wait; quick bio wait 0.9 s. |

## What 2.2.16 added

| What | Where | Notes |
|---|---|---|
| Quest validation | IntelEngine | Companions (or bodyguards) are refused as any person in a job. The places list is per giver: 30 random real places 0.3-4 km away, excluding the last 8 jobs' places. |
| Items | quests | Item names match by their words. A completed earlier acquire step counts as having it. |
| Intros | quests, business visits | Made ahead within 50 m, owed until said. If the player speaks first, the answer carries it. |
| TALK prompt | native UI | Shown on persistent people and on peds ViceNet put in an animation, even in a scenario. |

## What 2.2.15 added

| What | Where | Notes |
|---|---|---|
| Quest greeting | quests | The current step's person speaks first when the player is within 14 m (once per step). |
| Names | `knowsNameOf` | A job's giver and the people in its steps know each other's names. |
| Waiting spot | quest presence | Per job and step, 3-15 m around the place, kept. Idle emotes about every 75 s. |
| Customers | `customers.go` | They walk. The employee approaches. A quiet talk is picked back up after 12 s (up to 5 times). |

## What 2.2.14 added

| What | Where | Notes |
|---|---|---|
| `quest_min_trip_m` | config | Default 500: an IntelEngine job's first and last places must be at least this far apart (0: off). |
| Quest validation | IntelEngine | A step is refused only when it names a different place. A ```json-wrapped answer is read. Employees' `work` is their workplace. |

## What 2.2.13 added

| What | Where | Notes |
|---|---|---|
| `quest_place_radius` | config | Default 200 (metres): the least distance that counts as "at the place" for place steps (`GoToLocation`, `VisitLocation`, `RemainInArea`, `TransportNPC`, `EscortNPC`, `AttendEvent`, `DeliverVehicle`, `ProtectVehicle`). A step's own `radius` can only raise it. |
| `AcquireVehicle` `items` | objectives | What's in the car, `;`-separated: yours once you're in it. IntelEngine folds in-car `AcquireItem` steps right after the car step into this. |
| `AcquireVehicle` | objectives | Done at the wheel of the owner's own car anywhere. The owner's car already near the place is used instead of a new one. |

## What 2.2.12 added

| What | Where | Notes |
|---|---|---|
| `vinfo.id` | game snapshot | The entity of the car the player is in. |
| Quest validation | IntelEngine | A step's description must name its location (or call it home/work). Business names must be quest locations. Places near both the giver's home and work are refused. |
| `itemFromCar` | `AcquireItem` | An item "in the trunk / glovebox / car" after a completed `AcquireVehicle` is got on entering the car. |
| Visits | every source | Refused for the giver of an in-progress quest, or someone in a current step (dashboard visits excepted). |
| Quest card | phone | No `Why:` line. |

## What 2.2.11 added

| What | Where | Notes |
|---|---|---|
| `customer_facing` | `StaffRole` (the `roles` list of `GET /api/fw/employees`), `POST /api/fw/roles {"role", "do": "customer_facing", "on": true}`, and `POST /api/fw/employees/{key}` with `do: "edit"` | The role gets walk-in customers. |
| Customer settings | config | `customers`, `customer_every_min`, `customer_max_at`, `customer_car_pct`, `customer_outside_pct`. |
| `ServeCustomer`, `TurnAwayCustomer`, `CustomerDone` actions | actions | Decorators `customer_at_counter` and `is_customer`. |
| `despawn_car` | ViceNet.asi `ACT` | Removes the target vehicle (never one the player is using). |
| `POST /api/fw/workplaces {"place", "info"}` | employees | The player's note about a workplace (`""` deletes it). Shown as `info` in `places`, stored as `place_info`. |
| `new_people` | IntelEngine quest JSON | Up to 3 entries, each `{key, name, gender, role, about}`. Steps use `new:<key>` as an actor ID. The quest records them in `newPeople`. |
| Quest validation | IntelEngine | Locations must be an exact `place` name or `locationType` home/work. Every place within 150 m of the giver's home and work is refused. Money and item words in talk, visit or report steps are refused. |
| `knows_name` | relations | The names someone has heard or been told. |
| `mission_handover` | decorator | `GiveItemToPlayer` is eligible for the person of a live `AcquireItem` step. |
| Map markers | `UI blip` | The 4th field is `mission` or `work:<rgb>`. Sprites are written to `vicenet_pics/blip_mission.png` and `blip_work.png`. |

## Game

`GET /game/state` (player, world text, raw snapshot), `POST /game/command {"command": "ACT", "args": ["wait", id, "", ""]}`
(`ACT`, `PKG`, `NOTIFY` only), `POST /notify {"text": "..."}` (on-screen notification), `GET /config?key=hearing_radius`.

---
ViceNet is not affiliated with SkyrimNet; the API mirrors its design so its ideas (and modders) carry over.
