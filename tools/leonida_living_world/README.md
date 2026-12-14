# Leonida Living World — ViceNet Mod SDK Extension Pack

An optional, zero-VRAM, pure-Python companion mod built **100% on ViceNet's official HTTP Mod SDK** (`/api/v1/*`), SkyrimNet-format YAML triggers, and Inja prompt decorators — zero game hooks and zero keybind conflicts.

## What's Included

1. **`leonida_living_world.py`** (Pure Python standard library — zero pip dependencies on Windows)
   - **AI Drama Director** (*RimWorld / Left 4 Dead* pacing): tracks a live `0–100` city tension curve from `/api/v1/events/stream`, entering Recovery Mode after chases/shootouts and sparking organic world hooks during quiet stretches.
   - **Nemesis System** (*Shadow of Mordor*): tracks named NPCs from `fight` / `assault` / `robbery` events across escalating tiers (`Rival -> Blood Feud -> Arch-Nemesis`), injects active grudges via `active_nemeses()`, and dispatches rival threats (`/api/v1/phone/npc-text`) or neighborhood visits (`/api/v1/actors/{id}/visit`).
   - **Real-Time Voice Tone Detection** (*Affective AI*): lightweight shared `winmm.dll` mic RMS + text prosody classifier feeding `player_voice_tone()` so NPCs react naturally to shouting vs. whispering.
   - **Voice-Activated GPS Waypoints**: parses `dialogue_player` on SSE against ViceNet's `locations.txt` and sets live GPS routes via `POST /api/v1/waypoint`.
   - **Citywide Street Rumor Network & Dynamic Reputation**: updates `street_rumors()` and `street_reputation()` live, injects short-lived gossip on district changes, and posts rate-limited Weazel News / VCPD Scanner notices.
   - **Debts/Favors Ledger (`active_obligations()`), Emotional Drift (`npc_mood_history()`), & Cinematic Milestone Narration (`ViceNet_Narrate`)**.

2. **15 SkyrimNet-Format Reactive & Dynamic-Bio Triggers (`triggers/*.yaml`)**
   - Drop into `ViceNet/triggers/` (or register via `POST /api/v1/triggers`): explosion panic, street brawl crowd reactions, robbery witness memories, post-chase companion relief, respray banter, district/city road-trip commentary, weather shifts, gas-stop banter, interior reactions, `dynamic_bio_update` chase-bond & brawl-rivalry evolution, and `npc_thought` inner monologues.

3. **Prompt Snippet (`world_awareness_snippet.prompt`)**
   - Safe `{% if %}`-guarded decorator calls + anti-instant-forgiveness grudge rules for `prompts/submodules/world_awareness.prompt`.

## Usage

```bash
python leonida_living_world.py --vicenet-dir "/path/to/ViceNet" --api-url "http://127.0.0.1:8080/api/v1"
```
