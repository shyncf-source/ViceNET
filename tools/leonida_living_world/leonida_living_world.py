"""
Leonida Living World v2.0 — Official ViceNet Mod SDK Companion Daemon (0 MiB VRAM)

Built strictly on ViceNet's documented HTTP Mod SDK (/api/v1/*) with zero game hooks,
zero keybind conflicts, zero hardcoded user paths, and 0 MiB VRAM:

  1. AI Drama Director (RimWorld / Left 4 Dead tension curve + Recovery Mode)
  2. Nemesis System (Shadow of Mordor recurring rivals: Rival -> Blood Feud -> Arch-Nemesis,
     with threats via /api/v1/phone/npc-text and ambushes/visits via /api/v1/actors/{id}/visit)
  3. Real-Time Voice Tone Detection (Affective AI: mic RMS + prosody -> player_voice_tone)
  4. Voice-Activated GPS Waypoints (matches dialogue_player against ViceNet's locations.txt
     and drops live GPS routes via /api/v1/waypoint)
  5. Leonida Street Rumor Network & Dynamic Reputation (street_rumors, street_reputation)
  6. Debts, Favors & Meet-Up Ledger (active_obligations) + Per-NPC Emotional Drift (npc_mood_history)
  7. Reactive Weazel News / VCPD Scanner & Cinematic Milestone Narration (ViceNet_Narrate)
  8. Smallville Off-Screen Contact Life & Emergent Street Texts
"""
from __future__ import annotations

import argparse
import ctypes
import json
import math
import random
import re
import struct
import threading
import time
import urllib.request
from datetime import datetime
from pathlib import Path

VN_DIR = Path(__file__).resolve().parent
BASE_URL = "http://127.0.0.1:8080/api/v1"
STATE_PATH = VN_DIR / "leonida_world_state.json"
LOG_PATH = VN_DIR / "leonida_living_world.log"

NEWS_COOLDOWN_SEC = 240.0
GOSSIP_INJECT_COOLDOWN_SEC = 180.0
NARRATION_COOLDOWN_SEC = 600.0
DIRECTOR_HOOK_INTERVAL_SEC = 900.0  # ~15 min of quiet before Director sparks a hook

WAYPOINT_RE = re.compile(
    r"\b(?:set\s+(?:a\s+)?waypoint\s+to|mark|directions\s+to|route\s+to|gps\s+to|head\s+to|take\s+me\s+to)\s+([a-z0-9'&.\-\s]{3,48})",
    re.I,
)
PROMISE_RE = re.compile(
    r"\b(?:i\s+owe\s+you|i'll\s+meet\s+you|meet\s+me\s+at|i\s+promise|got\s+your\s+back|i'll\s+pay\s+you|count\s+on\s+me)\b",
    re.I,
)

DEFAULT_STATE = {
    "district": "Vice City",
    "area": "Vice City",
    "tension": 15.0,
    "director_mode": "cruise",  # cruise | tense | recovery
    "reputation": {
        "locals": 0,
        "vcpd_heat": 0,
        "street_cred": 10,
        "nightlife": 5,
    },
    "rumors": [],
    "nemeses": {},      # name -> {"id": str, "tier": str, "score": int, "reason": str, "district": str}
    "obligations": [],  # list of {"who": str, "detail": str, "ts": str}
    "moods": {},        # name -> {"score": int, "label": str}
    "voice_tone": "calm and conversational",
}


def log(msg: str) -> None:
    ts = datetime.now().strftime("%H:%M:%S")
    try:
        with LOG_PATH.open("a", encoding="utf-8") as f:
            f.write(f"[{ts}] {msg}\n")
    except Exception:
        pass


def single_instance() -> bool:
    try:
        ctypes.windll.kernel32.CreateMutexW(None, False, "Local\\LeonidaLivingWorldDaemon")
        return ctypes.windll.kernel32.GetLastError() != 183
    except Exception:
        return True


def api_req(method: str, path: str, body: dict | None = None, timeout: float = 6.0) -> dict | list | None:
    data = json.dumps(body).encode("utf-8") if body is not None else None
    req = urllib.request.Request(
        f"{BASE_URL}{path}",
        data=data,
        method=method,
        headers={"Content-Type": "application/json"} if data is not None else {},
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            txt = r.read().decode("utf-8", errors="ignore").strip()
            return json.loads(txt) if txt else {}
    except Exception as ex:
        log(f"API {method} {path} err: {ex}")
        return None


def load_locations(vn_dir: Path) -> list[tuple[str, float, float, float]]:
    """Parse ViceNet's locations.txt (id|x|y|z|region|district|category|flags|name|area)."""
    locs: list[tuple[str, float, float, float]] = []
    p = vn_dir / "locations.txt"
    if not p.exists():
        return locs
    for ln in p.read_text(encoding="utf-8", errors="ignore").splitlines():
        if not ln or ln.startswith("#"):
            continue
        parts = ln.split("|")
        if len(parts) < 9:
            continue
        try:
            x, y, z = float(parts[1]), float(parts[2]), float(parts[3])
            name = parts[8].strip().strip('"').strip()
            if len(name) >= 3:
                locs.append((name, x, y, z))
        except ValueError:
            continue
    return locs


def match_location(query: str, locs: list[tuple[str, float, float, float]]) -> tuple[str, float, float, float] | None:
    q = re.sub(r"[^a-z0-9\s]", "", query.lower()).strip()
    q = re.sub(r"\b(?:on\s+my\s+map|please|right\s+now|now|for\s+me)\b", "", q).strip()
    if len(q) < 3:
        return None
    best = None
    best_score = 0.0
    q_words = set(q.split())
    for name, x, y, z in locs:
        nl = re.sub(r"[^a-z0-9\s]", "", name.lower()).strip()
        if nl == q:
            return (name, x, y, z)
        if q in nl:
            score = len(q) / max(1, len(nl)) + 0.5
        else:
            n_words = set(nl.split())
            overlap = len(q_words & n_words)
            score = overlap / max(1, len(q_words)) if overlap >= 1 and len(q_words) >= 2 else 0.0
        if score > best_score:
            best_score = score
            best = (name, x, y, z)
    return best if best_score >= 0.72 else None


class MicToneMonitor:
    """Lightweight pure-ctypes winmm shared mic RMS sampler (0 MiB VRAM, <0.1% CPU)."""

    def __init__(self) -> None:
        self.last_rms: float = 0.0
        self.peak_recent: float = 0.0
        self._stop = False
        self._thread = threading.Thread(target=self._run, daemon=True)
        self._thread.start()

    def _run(self) -> None:
        try:
            winmm = ctypes.windll.winmm
            if winmm.waveInGetNumDevs() < 1:
                return

            class WAVEFORMATEX(ctypes.Structure):
                _fields_ = [
                    ("wFormatTag", ctypes.c_uint16),
                    ("nChannels", ctypes.c_uint16),
                    ("nSamplesPerSec", ctypes.c_uint32),
                    ("nAvgBytesPerSec", ctypes.c_uint32),
                    ("nBlockAlign", ctypes.c_uint16),
                    ("wBitsPerSample", ctypes.c_uint16),
                    ("cbSize", ctypes.c_uint16),
                ]

            class WAVEHDR(ctypes.Structure):
                _fields_ = [
                    ("lpData", ctypes.c_void_p),
                    ("dwBufferLength", ctypes.c_uint32),
                    ("dwBytesRecorded", ctypes.c_uint32),
                    ("dwUser", ctypes.c_void_p),
                    ("dwFlags", ctypes.c_uint32),
                    ("dwLoops", ctypes.c_uint32),
                    ("lpNext", ctypes.c_void_p),
                    ("reserved", ctypes.c_void_p),
                ]

            sr = 8000
            fmt = WAVEFORMATEX(1, 1, sr, sr * 2, 2, 16, 0)
            hwi = ctypes.c_void_p()
            if winmm.waveInOpen(ctypes.byref(hwi), 0xFFFFFFFF, ctypes.byref(fmt), 0, 0, 0) != 0:
                return
            nsamp = 2000  # 250ms chunk
            buf = (ctypes.c_int16 * nsamp)()
            hdr = WAVEHDR(ctypes.cast(buf, ctypes.c_void_p), nsamp * 2, 0, 0, 0, 0, 0, 0)
            winmm.waveInPrepareHeader(hwi, ctypes.byref(hdr), ctypes.sizeof(hdr))
            winmm.waveInStart(hwi)
            while not self._stop:
                hdr.dwFlags &= ~1  # clear WHDR_DONE
                hdr.dwBytesRecorded = 0
                if winmm.waveInAddBuffer(hwi, ctypes.byref(hdr), ctypes.sizeof(hdr)) != 0:
                    break
                for _ in range(30):
                    if hdr.dwFlags & 1:
                        break
                    time.sleep(0.02)
                if hdr.dwBytesRecorded >= 400:
                    count = min(nsamp, hdr.dwBytesRecorded // 2)
                    sq = 0.0
                    for i in range(0, count, 4):
                        v = buf[i] / 32768.0
                        sq += v * v
                    rms = math.sqrt(sq / max(1, count // 4))
                    self.last_rms = rms
                    self.peak_recent = max(rms, self.peak_recent * 0.72)
                time.sleep(0.35)
            winmm.waveInStop(hwi)
            winmm.waveInUnprepareHeader(hwi, ctypes.byref(hdr), ctypes.sizeof(hdr))
            winmm.waveInClose(hwi)
        except Exception:
            return

    def classify(self, text: str) -> str:
        t = text.strip()
        rms = self.peak_recent
        if t.count("!") >= 2 or (len(t) >= 8 and sum(1 for c in t if c.isupper()) / max(1, len(t)) > 0.55) or rms >= 0.20:
            return "shouting / aggressive and loud"
        if rms > 0.004 and rms <= 0.024:
            return "speaking in a low, quiet whisper"
        if "?" in t and ("!" in t or rms >= 0.12):
            return "urgent and intense"
        if rms >= 0.11:
            return "firm and raised voice"
        return "calm and conversational"


def load_state() -> dict:
    try:
        if STATE_PATH.exists():
            d = json.loads(STATE_PATH.read_text(encoding="utf-8"))
            if isinstance(d, dict):
                merged = json.loads(json.dumps(DEFAULT_STATE))
                merged.update(d)
                return merged
    except Exception:
        pass
    return json.loads(json.dumps(DEFAULT_STATE))


def save_state(state: dict) -> None:
    try:
        STATE_PATH.write_text(json.dumps(state, indent=2) + "\n", encoding="utf-8")
    except Exception:
        pass


def clamp(v: float, lo: float, hi: float) -> float:
    return max(lo, min(hi, v))


def format_reputation(rep: dict, tension: float, mode: str) -> str:
    loc = int(rep.get("locals", 0))
    heat = int(rep.get("vcpd_heat", 0))
    cred = int(rep.get("street_cred", 0))
    loc_lbl = "well-liked" if loc >= 20 else ("distrusted" if loc <= -20 else "ordinary")
    heat_lbl = "high VCPD heat" if heat >= 50 else ("on VCPD radar" if heat >= 20 else "low police heat")
    cred_lbl = "notorious street cred" if cred >= 60 else ("known around town" if cred >= 25 else "low-key")
    return (
        f"Leonida standing: {loc_lbl} with locals ({loc:+d}), {heat_lbl} ({heat}/100), "
        f"{cred_lbl} ({cred}/100). City mood: {mode} (tension {int(tension)}/100)."
    )


def format_rumors(rumors: list[dict]) -> str:
    if not rumors:
        return "Vice City street talk is quiet right now."
    return "Recent Leonida street rumors:\n" + "\n".join(f"- [{r['district']}] {r['summary']}" for r in rumors[-5:])


def format_nemeses(nemeses: dict) -> str:
    if not nemeses:
        return ""
    items = sorted(nemeses.items(), key=lambda kv: -kv[1].get("score", 0))[:4]
    parts = [f"{nm} ({info['tier']} — {info['reason']} in {info['district']})" for nm, info in items]
    return "Active street rivals/grudges against the player: " + "; ".join(parts) + "."


def format_obligations(obs: list[dict]) -> str:
    if not obs:
        return ""
    return "Active player promises/meet-ups: " + "; ".join(f"{o['who']}: {o['detail']}" for o in obs[-4:]) + "."


def format_moods(moods: dict) -> str:
    if not moods:
        return ""
    items = list(moods.items())[-6:]
    return "Known NPC emotional standing: " + ", ".join(f"{nm} ({m['label']})" for nm, m in items) + "."


def register_with_vicenet(state: dict) -> bool:
    reg = api_req("POST", "/mods/register", {
        "name": "LeonidaLivingWorld",
        "version": "2.0.0",
        "author": "local",
        "description": "AI Drama Director, Nemesis System, Voice Tone Detection, Voice GPS Waypoints, Street Rumors, Reputation, Obligations & Emotional Drift.",
    })
    if reg is None:
        return False

    decs = [
        ("street_rumors", format_rumors(state["rumors"]), "Recent Leonida street rumors and Weazel News headlines."),
        ("street_reputation", format_reputation(state["reputation"], state["tension"], state["director_mode"]), "Live player reputation and city tension."),
        ("active_nemeses", format_nemeses(state["nemeses"]), "Shadow of Mordor style recurring rivals and active grudges."),
        ("active_obligations", format_obligations(state["obligations"]), "Tracked player promises, debts, and active meet-ups."),
        ("npc_mood_history", format_moods(state["moods"]), "Per-NPC long-term emotional drift toward the player."),
        ("player_voice_tone", f"Player's last spoken voice tone: {state['voice_tone']}.", "Acoustic & prosodic tone of the player's latest spoken line."),
    ]
    for name, val, desc in decs:
        api_req("POST", "/decorators", {
            "name": name,
            "mode": "value",
            "value": val,
            "description": desc,
            "category": "LeonidaLivingWorld",
        })
    log("Registered LeonidaLivingWorld v2.0 + all 6 decorators.")
    return True


def sync_decorators(state: dict) -> None:
    updates = {
        "street_rumors": format_rumors(state["rumors"]),
        "street_reputation": format_reputation(state["reputation"], state["tension"], state["director_mode"]),
        "active_nemeses": format_nemeses(state["nemeses"]),
        "active_obligations": format_obligations(state["obligations"]),
        "npc_mood_history": format_moods(state["moods"]),
        "player_voice_tone": f"Player's last spoken voice tone: {state['voice_tone']}.",
    }
    for k, v in updates.items():
        api_req("POST", f"/decorators/{k}/value", {"value": v})
    save_state(state)


def add_rumor(state: dict, summary: str) -> None:
    district = state.get("district") or state.get("area") or "Vice City"
    if state["rumors"] and state["rumors"][-1]["summary"] == summary:
        return
    state["rumors"].append({"ts": datetime.now().strftime("%H:%M"), "district": district, "summary": summary})
    state["rumors"] = state["rumors"][-10:]


def record_nemesis(state: dict, name: str, actor_id: str, reason: str, delta: int) -> None:
    if not name or name.lower() in ("player", "jason", "lucia", "unknown", "stranger"):
        return
    cur = state["nemeses"].get(name, {"id": actor_id, "score": 0, "tier": "Rival", "reason": reason, "district": state["district"]})
    if actor_id:
        cur["id"] = actor_id
    cur["score"] = int(clamp(cur["score"] + delta, 1, 100))
    cur["reason"] = reason
    cur["district"] = state["district"]
    cur["tier"] = "Arch-Nemesis" if cur["score"] >= 50 else ("Blood Feud" if cur["score"] >= 25 else "Rival")
    state["nemeses"][name] = cur
    shift_mood(state, name, -delta)


def shift_mood(state: dict, name: str, delta: int) -> None:
    if not name or name.lower() in ("player", "jason", "lucia", "unknown"):
        return
    cur = state["moods"].get(name, {"score": 0, "label": "neutral"})
    sc = int(clamp(cur["score"] + delta, -100, 100))
    lbl = "ride-or-die loyal" if sc >= 45 else ("warm" if sc >= 15 else ("furious" if sc <= -40 else ("wary" if sc <= -15 else "neutral")))
    state["moods"][name] = {"score": sc, "label": lbl}


def director_spark_hook(state: dict) -> None:
    """RimWorld/L4D AI Drama Director: spark an emergent world hook during long quiet stretches."""
    # 1. If there is a Nemesis with a ViceNet ID, chance to text a threat or visit!
    rivals = [(nm, info) for nm, info in state["nemeses"].items() if info.get("id")]
    if rivals and random.random() < 0.45:
        nm, info = random.choice(rivals)
        d = state.get("district") or "Vice City"
        api_req("POST", "/phone/npc-text", {
            "contact": info["id"],
            "text": f"Don't think I forgot about {info['reason']} in {info['district']}. Watch your back around {d}.",
        })
        if info.get("score", 0) >= 25 and random.random() < 0.40:
            api_req("POST", f"/actors/{info['id']}/visit", {"urgent": True, "target": "player", "by": ""})
            log(f"Drama Director: Nemesis {nm} ({info['tier']}) dispatched to visit player in {d}!")
        return

    # 2. Otherwise pick a real phone contact for Smallville off-screen life / street favor text
    contacts = api_req("GET", "/phone/contacts")
    if not isinstance(contacts, list) or not contacts:
        return
    eligible = [c for c in contacts if isinstance(c, dict) and c.get("vn_id") and not c.get("nearby")]
    if not eligible:
        return
    pick = random.choice(eligible)
    d = state.get("district") or "Vice City"
    if state["rumors"]:
        latest = state["rumors"][-1]
        msg = f"Word around {latest['district']} is wild — {latest['summary'].lower()} Swing by {d} if you need a hand."
    else:
        msg = f"Slow night out here. You around {d}? Got something to tell you in person."
    res = api_req("POST", "/phone/npc-text", {"contact": pick["vn_id"], "text": msg, "meet": d})
    if res is not None:
        log(f"Drama Director: Contact text from {pick.get('name', pick['vn_id'])}: {msg}")


def handle_event(ev: dict, state: dict, timers: dict, locs: list, mic: MicToneMonitor) -> None:
    etype = str(ev.get("eventType") or ev.get("type") or "").lower()
    if not etype:
        return
    data = ev.get("data") if isinstance(ev.get("data"), dict) else ev
    now = time.time()
    rep = state["reputation"]
    changed = False

    # Passive tension decay toward baseline
    dt_min = max(0.0, (now - timers["last_tick"]) / 60.0)
    timers["last_tick"] = now
    if dt_min > 0:
        state["tension"] = clamp(state["tension"] - dt_min * 4.0, 5.0, 100.0)
        if state["tension"] < 25.0 and state["director_mode"] != "cruise":
            state["director_mode"] = "cruise"

    if etype == "dialogue_player":
        line = str(data.get("dialogue") or ev.get("text") or "").strip()
        if line:
            state["voice_tone"] = mic.classify(line)
            changed = True
            # Voice-Activated GPS Waypoints
            m = WAYPOINT_RE.search(line)
            if m and locs:
                hit = match_location(m.group(1), locs)
                if hit:
                    nm, x, y, z = hit
                    api_req("POST", "/waypoint", {"x": x, "y": y, "z": z})
                    api_req("POST", "/notify", {"text": f"GPS SET: {nm}"})
                    log(f"Voice GPS -> {nm} ({x:.1f}, {y:.1f}, {z:.1f})")
            # Track explicit player promises/debts
            if PROMISE_RE.search(line):
                who = str(data.get("listener") or ev.get("target_name") or "a local")
                state["obligations"].append({"who": who, "detail": line[:90], "ts": datetime.now().strftime("%H:%M")})
                state["obligations"] = state["obligations"][-6:]

    elif etype == "district_change":
        to_d = str(data.get("to") or "").strip()
        if to_d:
            state["district"] = to_d
            changed = True
            if state["rumors"] and (now - timers["last_gossip"]) >= GOSSIP_INJECT_COOLDOWN_SEC:
                timers["last_gossip"] = now
                latest = state["rumors"][-1]
                api_req("POST", "/events/short-lived", {
                    "eventType": "street_rumor",
                    "description": f"Word spreading through {to_d}: {latest['summary']} (from {latest['district']}).",
                    "ttlMs": 300000,
                })

    elif etype == "area_change":
        to_a = str(data.get("to") or "").strip()
        if to_a:
            state["area"] = to_a
            changed = True

    elif etype == "wanted_level_changed":
        stars = int(data.get("stars") or 0)
        if stars >= 2:
            state["tension"] = clamp(state["tension"] + stars * 18.0, 0.0, 100.0)
            state["director_mode"] = "tense"
            rep["vcpd_heat"] = int(clamp(rep["vcpd_heat"] + stars * 6, 0, 100))
            rep["street_cred"] = int(clamp(rep["street_cred"] + stars * 3, 0, 100))
            rep["locals"] = int(clamp(rep["locals"] - 4, -100, 100))
            d = state.get("district") or "Vice City"
            headline = f"VCPD responding to a {stars}-star pursuit in {d}."
            add_rumor(state, headline)
            changed = True
            if (now - timers["last_news"]) >= NEWS_COOLDOWN_SEC:
                timers["last_news"] = now
                api_req("POST", "/notify", {"text": f"VCPD SCANNER: {stars}-star pursuit in {d}"})
                api_req("POST", "/events/short-lived", {"eventType": "weazel_news", "description": f"Weazel News Flash: {headline}", "ttlMs": 420000})

    elif etype == "wanted_lost":
        stars = int(data.get("stars") or 1)
        state["director_mode"] = "recovery"
        state["tension"] = clamp(state["tension"] * 0.45, 10.0, 100.0)
        rep["street_cred"] = int(clamp(rep["street_cred"] + stars * 4, 0, 100))
        rep["vcpd_heat"] = int(clamp(rep["vcpd_heat"] - 10, 0, 100))
        d = state.get("district") or "Vice City"
        add_rumor(state, f"Someone just gave VCPD the slip after a {stars}-star chase near {d}.")
        changed = True
        if stars >= 3 and (now - timers["last_narration"]) >= NARRATION_COOLDOWN_SEC:
            timers["last_narration"] = now
            api_req("POST", "/events/mod", {
                "event_name": "ViceNet_Narrate",
                "str_arg": f"The sirens fade behind {d}. Another narrow escape under the Leonida neon.",
            })

    elif etype == "explosion":
        state["tension"] = clamp(state["tension"] + 28.0, 0.0, 100.0)
        state["director_mode"] = "tense"
        rep["vcpd_heat"] = int(clamp(rep["vcpd_heat"] + 12, 0, 100))
        rep["locals"] = int(clamp(rep["locals"] - 8, -100, 100))
        d = state.get("district") or "Vice City"
        headline = f"Explosion reported in {d}; witnesses scrambling."
        add_rumor(state, headline)
        changed = True
        if (now - timers["last_news"]) >= NEWS_COOLDOWN_SEC:
            timers["last_news"] = now
            api_req("POST", "/notify", {"text": f"WEAZEL NEWS: Explosion reported in {d}"})
            api_req("POST", "/events/short-lived", {"eventType": "weazel_news", "description": f"Breaking Weazel News: {headline}", "ttlMs": 420000})

    elif etype in ("fight", "assault", "robbery"):
        state["tension"] = clamp(state["tension"] + 16.0, 0.0, 100.0)
        rep["street_cred"] = int(clamp(rep["street_cred"] + 4, 0, 100))
        rep["locals"] = int(clamp(rep["locals"] - 4, -100, 100))
        tname = str(ev.get("target_name") or data.get("target_name") or "").strip()
        tid = str(ev.get("target") or data.get("target") or "").strip()
        record_nemesis(state, tname, tid, etype, 15 if etype == "robbery" else 12)
        d = state.get("district") or "Vice City"
        add_rumor(state, f"A {etype} just broke out in {d}.")
        changed = True

    elif etype == "item_given":
        rep["locals"] = int(clamp(rep["locals"] + 6, -100, 100))
        rep["nightlife"] = int(clamp(rep["nightlife"] + 4, -50, 100))
        tname = str(ev.get("target_name") or data.get("target_name") or "").strip()
        shift_mood(state, tname, 14)
        changed = True

    elif etype == "meeting_planned":
        who = str(ev.get("originator_name") or data.get("name") or "Contact")
        place = str(data.get("place") or state["district"])
        state["obligations"].append({"who": who, "detail": f"Meet-up planned at {place}", "ts": datetime.now().strftime("%H:%M")})
        state["obligations"] = state["obligations"][-6:]
        changed = True

    elif etype == "car_resprayed":
        rep["vcpd_heat"] = int(clamp(rep["vcpd_heat"] - 15, 0, 100))
        changed = True

    if changed:
        sync_decorators(state)

    # AI Drama Director quiet-pacing hook
    if state["director_mode"] == "cruise" and state["tension"] < 25.0 and (now - timers["last_director_hook"]) >= DIRECTOR_HOOK_INTERVAL_SEC:
        timers["last_director_hook"] = now
        director_spark_hook(state)


def stream_loop(state: dict, locs: list, mic: MicToneMonitor) -> None:
    timers = {
        "last_tick": time.time(),
        "last_news": 0.0,
        "last_gossip": 0.0,
        "last_narration": 0.0,
        "last_director_hook": time.time(),
    }
    while True:
        if not register_with_vicenet(state):
            time.sleep(5.0)
            continue
        try:
            req = urllib.request.Request(f"{BASE_URL}/events/stream", headers={"Accept": "text/event-stream"})
            with urllib.request.urlopen(req, timeout=65) as resp:
                log(f"Connected to ViceNet SSE ({len(locs)} GPS locations indexed).")
                for raw_line in resp:
                    line = raw_line.decode("utf-8", errors="ignore").strip()
                    if not line.startswith("data:"):
                        continue
                    payload = line[5:].strip()
                    if not payload:
                        continue
                    try:
                        ev = json.loads(payload)
                        if isinstance(ev, dict):
                            handle_event(ev, state, timers, locs, mic)
                    except Exception:
                        continue
        except Exception as ex:
            log(f"SSE reconnecting ({ex})...")
            time.sleep(5.0)


def main() -> None:
    global BASE_URL, VN_DIR, STATE_PATH, LOG_PATH
    ap = argparse.ArgumentParser(description="Leonida Living World — ViceNet Mod SDK Daemon")
    ap.add_argument("--vicenet-dir", default=str(VN_DIR), help="Path to ViceNet directory containing locations.txt")
    ap.add_argument("--api-url", default=BASE_URL, help="ViceNet HTTP API base URL")
    args = ap.parse_args()
    VN_DIR = Path(args.vicenet_dir)
    BASE_URL = args.api_url.rstrip("/")
    STATE_PATH = VN_DIR / "leonida_world_state.json"
    LOG_PATH = VN_DIR / "leonida_living_world.log"

    if not single_instance():
        return
    log("LeonidaLivingWorld v2.0 starting...")
    state = load_state()
    locs = load_locations(VN_DIR)
    mic = MicToneMonitor()
    stream_loop(state, locs, mic)


if __name__ == "__main__":
    main()
