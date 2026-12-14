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
in-game phone (F2). Contacts are addressed by ViceNet ID (`vn-0001`), record key or name.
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

## Game

`GET /game/state` (player, world text, raw snapshot), `POST /game/command {"command": "ACT", "args": ["wait", id, "", ""]}`
(`ACT`, `PKG`, `NOTIFY` only), `POST /notify {"text": "..."}` (on-screen notification), `GET /config?key=hearing_radius`.

---
ViceNet is not affiliated with SkyrimNet; the API mirrors its design so its ideas (and modders) carry over.
