// ViceNet.asi - the in-game half of ViceNet (GTA VI story mode, ViceHook).
//
// It does only what has to happen inside the game, and leaves everything else to ViceNet.exe
// (the companion in mods\ViceNet, started from here):
//   - reads the world 4x a second (player, camera, clock, weather, nearby peds, explosions, scripts)
//     and sends it to the companion over the named pipe \\.\pipe\ViceNet as JSON lines;
//   - forwards hotkeys (and every key while a ViceNet menu or text box is open);
//   - draws what the companion tells it to draw (menus, text input, subtitles);
//   - runs NPC actions (follow, flee, hands up, ...) and keeps vanilla NPC speech muted.
//
// Built freestanding (no C runtime): no global constructors, no heap, fixed-size buffers.
// The nearby-ped scan follows Kerosene's (MIT, github.com/ACDevkit/Kerosene, game.cpp).

#define VICEHOOK_BUILDING 1  // the ViceHook-style functions are ours (on VISE), not imported
#include "natives.h"
#include "vise.h"
#include "modmee/adult_tables.inc"  // the adults-only check of the two-person animations

extern "C" int _fltused = 0;
extern "C" void* memcpy(void* d, const void* s, size_t n) {
    void* r = d;
    __asm__ volatile("rep movsb" : "+D"(d), "+S"(s), "+c"(n) : : "memory");
    return r;
}
extern "C" void* memset(void* d, int c, size_t n) {
    void* r = d;
    __asm__ volatile("rep stosb" : "+D"(d), "+c"(n) : "a"(c) : "memory");
    return r;
}

#define VN_VERSION "2.2.40"

namespace {

// ---------------------------------------------------------------- small helpers
HMODULE g_module;
volatile bool g_running;

size_t slen(const char* s) { size_t n = 0; while (s[n]) ++n; return n; }
void scpy(char* d, const char* s, size_t cap) { size_t i = 0; for (; s[i] && i + 1 < cap; ++i) d[i] = s[i]; d[i] = 0; }
bool sstarts(const char* s, const char* p) { while (*p) if (*s++ != *p++) return false; return true; }
bool seq(const char* a, const char* b) { while (*a && *a == *b) { ++a; ++b; } return *a == *b; }
float fabsf_(float v) { return v < 0 ? -v : v; }
float dist3(const Vector3& a, const Vector3& b) {
    float dx = a.x - b.x, dy = a.y - b.y, dz = a.z - b.z;
    return __builtin_sqrtf(dx * dx + dy * dy + dz * dz);
}
uint64_t nowMs() { return GetTickCount64(); }
constexpr float RAD2DEG = 57.29578f;  // GTA VI 1.0.2.1 headings and camera rotations are radians

// Text output buffer (one JSON line at a time).
struct Out {
    char buf[192 * 1024];  // (2.0.30) 80 people in a snapshot
    size_t n;
    void reset() { n = 0; }
    void ch(char c) { if (n + 1 < sizeof(buf)) buf[n++] = c; }
    void raw(const char* s) { while (*s) ch(*s++); }
    void str(const char* s) {  // JSON string
        ch('"');
        for (; *s; ++s) {
            unsigned char c = (unsigned char)*s;
            if (c == '"' || c == '\\') { ch('\\'); ch((char)c); }
            else if (c < 0x20) { raw("\\u00"); ch("0123456789abcdef"[c >> 4]); ch("0123456789abcdef"[c & 15]); }
            else ch((char)c);
        }
        ch('"');
    }
    void u64(uint64_t v) { char t[24]; int i = 0; do { t[i++] = char('0' + v % 10); v /= 10; } while (v); while (i) ch(t[--i]); }
    void i64(int64_t v) { if (v < 0) { ch('-'); u64(uint64_t(-v)); } else u64(uint64_t(v)); }
    void f2(float v) {  // two decimals
        if (v != v) { ch('0'); return; }
        if (v < 0) { ch('-'); v = -v; }
        if (v > 1e9f) v = 1e9f;
        uint64_t w = uint64_t(v * 100.0f + 0.5f);
        u64(w / 100); ch('.'); ch(char('0' + (w / 10) % 10)); ch(char('0' + w % 10));
    }
    void f3(float v) {  // four decimals (screen positions)
        if (v != v) { ch('0'); return; }
        if (v < 0) { ch('-'); v = -v; }
        if (v > 1e6f) v = 1e6f;
        uint64_t w = uint64_t(v * 10000.0f + 0.5f);
        u64(w / 10000); ch('.'); ch(char('0' + (w / 1000) % 10)); ch(char('0' + (w / 100) % 10)); ch(char('0' + (w / 10) % 10)); ch(char('0' + w % 10));
    }
    void hex(uint64_t v, int digits) { for (int i = digits - 1; i >= 0; --i) ch("0123456789abcdef"[(v >> (i * 4)) & 15]); }
    void id(const Entity& e) { ch('"'); hex(e.a, 16); hex(e.b, 16); ch('"'); }
    void key(const char* k) { if (n && buf[n - 1] != '{' && buf[n - 1] != '[') ch(','); str(k); ch(':'); }
    void kb(const char* k, bool v) { key(k); raw(v ? "true" : "false"); }
    void ki(const char* k, int64_t v) { key(k); i64(v); }
    void kf(const char* k, float v) { key(k); f2(v); }
};
Out g_out;
uint64_t g_shotsAt;  // (2.1.74) the last gunshot near the player (anyone's, the player's included)
void walletOut(Out& o);  // (2.0.56) the player's money: defined with the other game-address features

uint64_t parseHex(const char* s, int digits) {
    uint64_t v = 0;
    for (int i = 0; i < digits && s[i]; ++i) {
        char c = s[i];
        v <<= 4;
        if (c >= '0' && c <= '9') v |= uint64_t(c - '0');
        else if (c >= 'a' && c <= 'f') v |= uint64_t(c - 'a' + 10);
        else if (c >= 'A' && c <= 'F') v |= uint64_t(c - 'A' + 10);
    }
    return v;
}
// (2.1.51) peds ViceNet deleted: on 1.0.2.1 a deleted entity's handle still finds the freed entity, and any
// native called on it (DOES_ENTITY_EXIST too) reads freed memory (VISE 0.7.1's Clear Area crash, #305). An id from
// ViceNet.exe that names one of them comes back invalid, so nothing is ever asked about it again.
Entity g_gone[64]; int g_goneN;
bool goneEnt(const Entity& e) { for (int i = 0; i < 64; ++i) if (g_gone[i].a == e.a && g_gone[i].b == e.b && (e.a || e.b)) return true; return false; }
Entity parseId(const char* s) {
    Entity e;
    if (slen(s) >= 32) { e.a = parseHex(s, 16); e.b = parseHex(s + 16, 16); }
    if (goneEnt(e)) return Entity{};
    return e;
}
float parseF(const char* s) {
    float sign = 1, v = 0, frac = 0.1f;
    if (*s == '-') { sign = -1; ++s; }
    while (*s >= '0' && *s <= '9') v = v * 10 + float(*s++ - '0');
    if (*s == '.') for (++s; *s >= '0' && *s <= '9'; ++s) { v += float(*s - '0') * frac; frac *= 0.1f; }
    return sign * v;
}
int64_t parseI(const char* s) {
    int64_t sign = 1, v = 0;
    if (*s == '-') { sign = -1; ++s; }
    if (s[0] == '0' && (s[1] == 'x' || s[1] == 'X')) return sign * int64_t(parseHex(s + 2, 16));
    while (*s >= '0' && *s <= '9') v = v * 10 + (*s++ - '0');
    return sign * v;
}

// ---------------------------------------------------------------- natives that might be missing
// Checked once with nativeExists; uncertain audio natives are skipped if the build doesn't have them.
struct NativeCheck { uint64_t id; int state; };  // state: 0 unknown, 1 ok, 2 missing
NativeCheck g_checks[200];
bool g_voiceLos = true;  // VOICELOS 0|1 (1.17): send line of sight for close peds (voice occlusion)
bool g_threatEv = false; // THREATEV 0|1 (1.21): the game's own threat responses of close peds (opt-in: a ped query)
constexpr uint64_t N_RESPONDING_THREAT = 0xBCC0D32988ADA440ull;  // PED::IS_PED_RESPONDING_TO_THREAT (ViceHook's native DB)
// The companion turns off a native that faulted (it reads ViceHook.log): "NATOFF <id hex>".
// (2.1.37) natives ViceNet can't work without (the player, positions, entities, the clock): they're called all
// the time, so a game that closes (or crashes elsewhere) is often "inside" one of them. Switching one off broke
// everything for good (PLAYER_PED_ID off: no world snapshot, no NPCs around, companions never came back).
// These are never switched off, whatever the crash crumb or a fault says.
bool essentialNative(uint64_t id) {
    switch (id) {
    case 0x6471F11FF69D8A77ull:  // PLAYER_PED_ID
    case 0x6C660BB25792A0F9ull:  // GET_ENTITY_COORDS
    case 0xD1F0E9882BD42914ull:  // DOES_ENTITY_EXIST
    case 0x582C0998B0981713ull:  // GET_GAME_TIMER
    case 0x158C3F087DC97878ull:  // GET_ENTITY_HEALTH
    case 0x91D0AAF83DCF226Aull:  // GET_ENTITY_HEADING
    case 0x18AFB44582A4E077ull:  // IS_ENTITY_DEAD
        return true;
    }
    return false;
}
void nativeOff(uint64_t id) {
    if (essentialNative(id)) return;
    for (auto& c : g_checks) {
        if (c.id == id) { c.state = 2; return; }
        if (c.id == 0) { c.id = id; c.state = 2; return; }
    }
}
bool nativeIsOff(uint64_t id) {
    for (auto& c : g_checks) {
        if (c.id == id) return c.state == 2;
        if (c.id == 0) return false;
    }
    return false;
}
bool nativeOk(uint64_t id) {
    for (auto& c : g_checks) {
        if (c.id == id) return c.state == 1;
        if (c.id == 0) { c.id = id; c.state = nativeExists(id) ? 1 : 2; return c.state == 1; }
    }
    return nativeExists(id) != FALSE;
}
constexpr uint64_t N_NEARBY_PEDS = 0x8173B594DC070A03ull;
constexpr uint64_t N_NEARBY_VEHS = 0x05DEF27D30079634ull;   // GET_PED_NEARBY_VEHICLES (managed array, like the peds)
constexpr uint64_t N_SEAT_PED = 0x8F49AC9944BF22DDull;      // GET_PED_IN_VEHICLE_SEAT (vehicle, seat) -> ped
constexpr uint64_t N_INTO_VEH = 0x61E3F9C208A4F29Dull;
constexpr uint64_t N_SHUFFLE = 0x4259BC148557FDF6ull;
constexpr uint64_t N_ROLL_DOWN_ALL = 0x96BAA334B9DDFC73ull, N_ROLL_UP = 0xDA11EA31D6B94BA3ull, N_VEH_LIGHTS = 0x6AD351829D60F5F1ull,
                   N_SKIP_RADIO = 0x71D163DA92244226ull;
// (2.0.8) the real control input, so a passenger can use the game's own radio hotkey/button (whatever it's
// bound to - key, mouse or pad) instead of a typed command: IS_CONTROL_JUST_PRESSED(padIndex, control).
// These control IDs (INPUT_VEH_NEXT_RADIO / INPUT_VEH_RADIO_WHEEL) are RAGE's standard ones, unchanged across
// GTA IV/V and RDR2; if Rockstar remapped them for VI this stops firing and needs updating.
constexpr uint64_t N_IS_CTRL_JP = 0xE224B6D0A7FBE8EFull;     // IS_CONTROL_JUST_PRESSED
constexpr int C_VEH_NEXT_RADIO = 95, C_VEH_RADIO_WHEEL = 85;
constexpr uint64_t N_TEMP_ACTION = 0x4CC61ED63BD62311ull;   // TASK_VEHICLE_TEMP_ACTION (driver, vehicle, action, ms)
constexpr uint64_t N_NUM_STATIONS = 0xAF1FE2180E9DF134ull;  // GET_NUM_UNLOCKED_RADIO_STATIONS
constexpr uint64_t N_STATION_IDX = 0x3F95236C1750883Bull;   // GET_PLAYER_RADIO_STATION_INDEX
constexpr uint64_t N_CARRYING = 0xB0D3D66927F932D5ull, N_BEING_JACKED = 0x20E676EC65B6801Dull, N_PED_ARRESTED = 0xBA0129776F5F60C5ull;
constexpr uint64_t N_DRIVE_WANDER = 0x62CC82FFB7FEBD6Aull;  // TASK_VEHICLE_DRIVE_WANDER      // TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT
constexpr uint64_t N_GETTING_IN = 0xA8DDB87144F9D4D4ull, N_VEH_ENTERING = 0x27C85A0306D96E51ull,
    N_SEAT_TRYING = 0x29BE432D90B37A53ull, N_SEAT_FREE = 0x355B131B1FAD3E4Eull, N_MAX_PASS = 0xEA19D1F9563AA0E3ull;
      // SET_PED_INTO_VEHICLE (ped, vehicle, seat)
constexpr uint64_t N_DRIVE_TO = 0x9A6288581D5D55D0ull;      // TASK_VEHICLE_DRIVE_TO_COORD
constexpr uint64_t N_CUR_WEAPON_GUID = 0xC498B5E24B6DE1D7ull, N_REMOVE_WEAPON_GUID = 0x6E7EEB7AAE3C48EAull,
                   N_CUR_WEAPON = 0x465FE2ABC5781BB4ull;
constexpr uint64_t N_STOP_AMBIENT_SPEECH = 0x90F124F047413F35ull;
constexpr uint64_t N_STOP_PED_SPEAKING = 0xAADF1C2C629B28BFull;
constexpr uint64_t N_DISABLE_PAIN = 0x6BF04F17565BE3E1ull;
constexpr uint64_t N_VOICE_VOLUME = 0xDBD39D942FA529E0ull;
constexpr uint64_t N_VOICE_HASH = 0xAB0564C417F0A05Full;
constexpr uint64_t N_EXPLOSION = 0x27D3446F29D227B9ull;
constexpr uint64_t N_THREAD_RESET = 0x232797B2C6C7D147ull;
constexpr uint64_t N_THREAD_NEXT = 0x817C8283C31C04E9ull;
constexpr uint64_t N_THREAD_HASH = 0xCA4D7C2F8DB34762ull;
constexpr uint64_t N_TURN_TO_FACE = 0xEEACAC53A52DC2BFull;
// (2.0.19) its real arguments (VIper's notes): (ped, target, i32 ms, i32, f32); ViceHook's header passes six
bool handHeld(const Entity& p);  // companionmenu.h
// Hand in hand the turn would take the place of the hold's own task, and the hand let go with every line: the head still turns.
inline void turnToFace(const Entity& p, const Entity& t, int ms) { if (!handHeld(p)) vh::invoke<void>(N_TURN_TO_FACE, p, t, ms, 0, 0.f); }
constexpr uint64_t N_GO_TO_ENTITY = 0x14F2E77D95F8EDBAull;
constexpr uint64_t N_RAISE_WANTED = 0x88C97E5E37D82C5Full;
constexpr uint64_t N_PERSCHAR_FROM_PED = 0xC2AFEF69CD5E1C47ull;
constexpr uint64_t N_PERSCHAR_HASH = 0xE14D40F7F7B2B95Dull;
constexpr uint64_t N_SPEECH_PLAYING = 0x66F840526F8D374Bull;
constexpr uint64_t N_LAST_SPEECH = 0x897996699400483Dull;
constexpr uint64_t N_KNOCK_OFF_PROP = 0xC99EA0B790287E95ull;
constexpr uint64_t N_ENTER_VEHICLE = 0xB92F63573DF1AF55ull;
constexpr uint64_t N_LAW_BEHAVIOUR = 0x0E8BD0B87E6522A1ull;
constexpr uint64_t N_HATED_TARGETS = 0x5D642A687E7D4A9Eull;
constexpr uint64_t N_USING_SCENARIO = 0x7F07AEBCA854B5CFull;
constexpr uint64_t N_GROUP_HASH = 0x9D26A0FB82422FB7ull;
// 1.3
constexpr uint64_t N_STREET_AT = 0x4B3E1B3FD14BEF8Dull;
constexpr uint64_t N_SCREEN_COORD = 0x3374F13934AF2850ull;
constexpr uint64_t N_NEAREST_SCENARIO = 0x9991D4F1CDD40215ull;
constexpr uint64_t N_GO_ANY_MEANS = 0x8705C177A43BB734ull;
constexpr uint64_t N_ESCORT = 0xA0CFDBFFF0591B48ull;
constexpr uint64_t N_VEH_FOLLOW = 0xF9D91C4903ABA560ull;     // (2.0.32) TASK_VEHICLE_FOLLOW (driver, veh, target, speed, style, min dist, ?)
constexpr uint64_t N_DRIVER_ABILITY = 0xFBD03A3C4E6A0057ull, N_DRIVER_AGGR = 0x35EFB1C358CE09F7ull;
constexpr uint64_t N_CRUISE_SPEED = 0x82CE26F7A3647B42ull;  // (2.0.33) SET_DRIVE_TASK_CRUISE_SPEED
constexpr uint64_t N_CLOSEST_VEH = 0xC9BAE7E4AD0BA2FCull;
constexpr uint64_t N_SET_COORDS = 0xF9F5FD94F97BC258ull;
constexpr uint64_t N_PERSCHAR_OUTFIT = 0x8213FCAC2369AA2Bull;
constexpr uint64_t N_ENTITY_MODEL = 0x6DEF2C9A2589560Cull;
constexpr uint64_t N_BLOCK_EVENTS = 0x9268240B607556B2ull;
constexpr uint64_t N_LOADING_SCREEN = 0x6F9A64F38E2B40A7ull;
constexpr uint64_t N_FADED_IN = 0x0430B50DC8065BD9ull;
constexpr uint64_t N_GAME_TIMER = 0x582C0998B0981713ull;  // MISC::GET_GAME_TIMER: stops while the game is paused
constexpr uint64_t N_DAMAGED_BY = 0xEEBC537984918413ull;
constexpr uint64_t N_REL_BETWEEN = 0xF1508EDE145A52C5ull;
constexpr uint64_t N_SCEN_TYPE = 0xAA78625DD2FA8E44ull;  // _GET_SCENARIO_POINT_TYPE_PED_IS_USING
constexpr uint64_t N_ANY_CONV = 0x0FE6A1905D353621ull;   // _IS_ANY_CONVERSATION_PLAYING: a scripted (story) conversation
constexpr uint64_t N_PED_IN_CONV = 0xEE263907AB4E780Eull; // _IS_PED_IN_ANY_CONVERSATION
// vehicles and collisions (openrage's GTA VI native DB, "listing" confidence)
constexpr uint64_t N_WAYPOINT_AT = 0x43D5F41AED047FF0ull;   // _SET_NEW_WAYPOINT_AT_COORD (x, y, z, flags)
constexpr uint64_t N_DRIVE_TO_COORD = 0x9A6288581D5D55D0ull;  // TASK_VEHICLE_DRIVE_TO_COORD (ped, veh, v3, speed, int, model, style, stop range, straight-line)
constexpr uint64_t N_WAYPOINT_ACTIVE = 0x3954A11BDFD4E440ull, N_WAYPOINT_OFF = 0xFDF2CBC60573BE17ull,
                   N_WAYPOINT_COORDS = 0x3C0878C4D64CF2F8ull;  // _GET_WAYPOINT_COORDS
constexpr uint64_t N_HASH64 = 0xD37EFD1FF61FC00Aull;        // _GET_SCRIPT_HASH_KEY_64 (string -> 64-bit key)
constexpr uint64_t N_POP_TYPE = 0x492847A4521D779Dull;      // GET_ENTITY_POPULATION_TYPE
constexpr uint64_t N_COLLIDED = 0x38B06F0020E78AE1ull;      // ENTITY::HAS_ENTITY_COLLIDED_WITH_ANYTHING
constexpr uint64_t N_COWERING = 0x0A8FE2EB4F79373Full;     // (2.2.1) PED::_IS_PED_COWERING -> int
constexpr uint64_t N_CAN_HEAR = 0x5C4FE9FEF1561534ull;     // (2.2.4) PED::_CAN_PED_HEAR_TARGET_PED(ped, target) -> bool
constexpr uint64_t N_LAST_BONE = 0x42615B6328A69F09ull;    // (2.2.1) PED::GET_PED_LAST_DAMAGE_BONE(ped, int*) -> bool
constexpr uint64_t N_FACE_MOOD = 0x59791CA11BEAE9E6ull;    // (2.2.1) PED::_SET_PLAYER_FACIAL_MOOD(ped, u32 mood, u32 prio 0..6)
constexpr uint64_t N_FACE_MOOD_CLR = 0xCFD4D778F92C407Cull; // (2.2.1) PED::_CLEAR_PLAYER_FACIAL_MOOD(ped)
constexpr uint64_t N_HIT_BY_VEH = 0x219A3BDC96A283D9ull;    // ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ANY_VEHICLE
constexpr uint64_t N_BURNOUT = 0x03F9F3B7C0AFD657ull;       // VEHICLE::IS_VEHICLE_IN_BURNOUT
constexpr uint64_t N_HORN = 0x379EC409C764E2E7ull;          // PED::_IS_PED_PRESSING_HORN
constexpr uint64_t N_VEH_FIRE = 0xAC4B03AA1BBE659Cull;      // VEHICLE::IS_VEHICLE_ON_FIRE
constexpr uint64_t N_VEH_ROLLED = 0xE8C4A6C5DC9806C9ull;    // VEHICLE::_IS_VEHICLE_ROLLED_OVER
constexpr uint64_t N_ENGINE_HP = 0xBC4DDF7E6F240053ull;     // VEHICLE::GET_VEHICLE_ENGINE_HEALTH
constexpr uint64_t N_DUCKING = 0xD694CD2B5ED980B4ull;      // PED::IS_PED_DUCKING (openrage native DB; 0x4A3A... is _IS_PED_EFFECT_ACTIVE)
constexpr uint64_t N_COMBAT_MOVE = 0x65042FA8B2635EFFull;   // SET_PED_COMBAT_MOVEMENT (ped, 0 still .. 2 offensive)
constexpr uint64_t N_COMBAT_RANGE = 0x4DC1B684C39F98B8ull;  // SET_PED_COMBAT_RANGE (ped, 0 near .. 2 far)
constexpr uint64_t N_REMOVE_DEFAREA = 0xEF8BAF568B2B1FD7ull; // REMOVE_PED_DEFENSIVE_AREA (ped, bool)
constexpr uint64_t N_SPHERE_DEFAREA = 0x8C68B7FB62CEAE5Cull; // SET_PED_SPHERE_DEFENSIVE_AREA (ped, Vec3, radius, bool, bool, bool)
constexpr uint64_t N_LOS_ENTITY = 0xD2DC5E5303200848ull;   // ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY
constexpr uint64_t N_SILENCED = 0x272EFAD142263DCAull;     // (2.1.91) _IS_PED_CURRENT_WEAPON_SILENCED (ped) -> bool
constexpr uint64_t N_FACING_PED = 0xF5ABA55C28E9B624ull;   // PED::IS_PED_FACING_PED
constexpr uint64_t N_IN_COMBAT_WITH = 0x9959D871B7A60E03ull; // PED::IS_PED_IN_COMBAT(ped, target)

// The full 64-bit model key (GTA VI models are 64-bit keys; natives.h types GET_ENTITY_MODEL as 32-bit).
uint64_t modelKey(const Entity& e) { return vh::invoke<uint64_t>(N_ENTITY_MODEL, e); }

// ViceHook's spawnPed, looked up at run time so an older ViceHook without it still loads ViceNet.asi.
typedef BOOL (*SpawnPedFn)(uint64_t, Vector3, float, Entity*);
SpawnPedFn g_spawnPed;
bool g_spawnLooked;
SpawnPedFn spawnPedFn() {
    if (!g_spawnLooked) {
        g_spawnLooked = true;
        HMODULE vh = GetModuleHandleA("ViceHook.dll");
        if (vh) g_spawnPed = reinterpret_cast<SpawnPedFn>(GetProcAddress(vh, "spawnPed"));
    }
    return g_spawnPed;
}

Vector3 v3(float x, float y, float z) { Vector3 v; v.x = x; v.y = y; v.z = z; return v; }
// "x,y,z"
Vector3 parseXYZ(const char* s) {
    float f[3] = {0, 0, 0};
    for (int i = 0; i < 3 && *s; ++i) {
        f[i] = parseF(s);
        while (*s && *s != ',') ++s;
        if (*s == ',') ++s;
    }
    return v3(f[0], f[1], f[2]);
}
// Combat behaviour flag ids of game build 1.0.2.1, from Kerosene's build table (verified in game there).
constexpr int CF_ALWAYS_FIGHT = 7, CF_ALWAYS_FLEE = 8, CF_FIGHT_ARMED_UNARMED = 23, CF_NO_FLEE_FROM_COMBAT = 43;

// ---------------------------------------------------------------- keyboard (window thread -> fiber)
struct KeyEv { uint16_t vk; uint8_t down; uint8_t pad; uint32_t ch; };
KeyEv g_keys[256];
volatile uint32_t g_keyHead, g_keyTail;  // head: handler writes; tail: fiber reads
volatile bool g_capture;                  // companion says: forward every key, block the game's
uint16_t g_watch[16] = {0x72, 0x4E};  // F3 menu + text box, N push-to-talk (the companion sends the real ones)
volatile int g_watchCount = 2;
uint16_t g_menuKey = 0x72, g_talkKey = 0;
volatile uint64_t g_capturePendingUntil;  // the text box key was pressed: capture at once, until ViceNet.exe confirms

bool watched(DWORD vk) {
    for (int i = 0; i < g_watchCount; ++i) if (g_watch[i] == vk) return true;
    return false;
}

// Shift / Ctrl / Alt / Caps Lock as the keyboard handler saw them (the game reads input its own way, so
// GetKeyboardState and GetAsyncKeyState can't be trusted for them on this thread).
volatile bool g_shift, g_ctrl, g_alt, g_caps;
bool g_capsInit;

void OnKeyboard(DWORD key, WORD, BYTE scanCode, BOOL, BOOL isWithAlt, BOOL wasDownBefore, BOOL isUpNow) {
    bool down = !isUpNow;
    switch (key) {
    case 0x10: case 0xA0: case 0xA1: g_shift = down; break;   // VK_SHIFT, VK_LSHIFT, VK_RSHIFT
    case 0x11: case 0xA2: case 0xA3: g_ctrl = down; break;    // VK_CONTROL, VK_LCONTROL, VK_RCONTROL
    case 0x12: case 0xA4: case 0xA5: g_alt = down; break;     // VK_MENU, VK_LMENU, VK_RMENU
    case 0x14: if (down && !wasDownBefore) g_caps = !g_caps; break;  // Caps Lock
    }
    if (!g_capsInit) { g_capsInit = true; g_caps = (GetKeyState(0x14) & 1) != 0; }
    if (down && wasDownBefore && !g_capture) return;  // ignore auto-repeat unless typing
    // (1.14) The text box opens on the companion's side, a round trip away: keys typed right after the text box
    // key used to arrive before CAPTURE did and were lost. Capturing starts here at once; ViceNet.exe confirms it
    // (CAPTURE 1) or it lapses after 1.5 s.
    bool opener = down && !wasDownBefore && !g_capture && (key == g_menuKey || (g_talkKey && key == g_talkKey));
    if (!g_capture && !watched(key)) return;
    uint32_t ch = 0;
    if (down && g_capture) {
        BYTE ks[256];
        WCHAR w[4];
        for (int i = 0; i < 256; ++i) ks[i] = 0;
        bool shift = g_shift || (GetAsyncKeyState(0x10) & 0x8000) != 0;
        if (shift) { ks[0x10] = 0x80; ks[0xA0] = 0x80; }
        if (g_ctrl && (g_alt || isWithAlt)) { ks[0x11] = 0x80; ks[0x12] = 0x80; ks[0xA2] = 0x80; ks[0xA5] = 0x80; }  // AltGr
        if (g_caps) ks[0x14] = 0x01;
        int r = ToUnicode(UINT(key), UINT(scanCode), ks, w, 4, 0);
        if (r == 1 && w[0] >= 0x20) ch = uint32_t(w[0]);
        else if (r < 0) { ToUnicode(UINT(key), UINT(scanCode), ks, w, 4, 0); }  // a dead key: clear it, no char
    }
    if (opener) { g_capture = true; g_capturePendingUntil = nowMs() + 1500; }
    uint32_t h = __atomic_load_n(&g_keyHead, __ATOMIC_RELAXED);
    uint32_t t = __atomic_load_n(&g_keyTail, __ATOMIC_ACQUIRE);
    if (h - t >= 256) return;  // full
    g_keys[h & 255] = KeyEv{uint16_t(key), uint8_t(down ? 1 : 0), 0, ch};
    __atomic_store_n(&g_keyHead, h + 1, __ATOMIC_RELEASE);
}

// ---------------------------------------------------------------- pipe to ViceNet.exe
HANDLE g_pipe = INVALID_HANDLE_VALUE;
bool g_outsideSeats;  // (2.1.81) companions may use a car's outside seats (the hood, the back): SEATS 1
volatile long g_pauseClose;  // (2.1.81) PAUSEPAGE 0 came: the pause menu gets its focus back (pausePageTick)
uint64_t g_nextConnect, g_launchedAt;
int g_launches;
char g_inbuf[256 * 1024];
size_t g_inlen;
char g_dir[520];  // ...\mods\ (with trailing backslash)

// Outgoing lines wait here and go out without ever blocking the game: the pipe is in non-blocking mode, so a
// busy or stalled ViceNet.exe (or a game coming out of pause with a backlog) can never freeze the script thread.
char g_pend[1 << 20];
size_t g_pendN;
uint64_t g_dropped;
// A ViceNet.exe has just connected: what the plugin says only once is said again (tellAgain). One started anew while the game runs
// never heard what the game's UI can do, so TALK and the Companion menu stayed away until the next game start.
bool g_tellAgain;

uint64_t g_discSince;  // when the pipe last went down (0 = never connected yet)
void closePipe(const char* why = nullptr) {
    if (g_pipe != INVALID_HANDLE_VALUE) {
        CloseHandle(g_pipe);
        if (why) { char m[160]; scpy(m, "ViceNet: lost ViceNet.exe (", sizeof(m)); size_t n = slen(m); scpy(m + n, why, sizeof(m) - n); n = slen(m); scpy(m + n, "), reconnecting", sizeof(m) - n); logLine(m); }
        g_discSince = nowMs();
    }
    g_pipe = INVALID_HANDLE_VALUE;
    g_inlen = 0;
    g_pendN = 0;
    g_capture = false;
}

void flushPipe() {
    if (g_pipe == INVALID_HANDLE_VALUE || g_pendN == 0) return;
    DWORD w = 0;
    if (!WriteFile(g_pipe, g_pend, DWORD(g_pendN), &w, nullptr)) {
        // ERROR_NO_DATA (232) = the other end is gone; anything else in NOWAIT mode: try again next frame
        { DWORD e = GetLastError(); if (e == 232 || e == 109) closePipe("write: pipe closed"); }
        return;
    }
    if (w >= g_pendN) { g_pendN = 0; return; }
    size_t rest = g_pendN - w;
    for (size_t i = 0; i < rest; ++i) g_pend[i] = g_pend[w + i];  // overlapping move, front to back
    g_pendN = rest;
}

bool sendLine() {  // queues g_out + '\n'
    if (g_pipe == INVALID_HANDLE_VALUE) return false;
    g_out.ch('\n');
    if (g_pendN + g_out.n > sizeof(g_pend)) {  // ViceNet.exe isn't reading: drop this line, keep the game running
        if ((g_dropped++ % 500) == 0) logLine("ViceNet: ViceNet.exe is behind; dropping updates");
        return false;
    }
    memcpy(g_pend + g_pendN, g_out.buf, g_out.n);
    g_pendN += g_out.n;
    flushPipe();
    return true;
}

void launchCompanion() {
    char exe[600];
    scpy(exe, g_dir, sizeof(exe));
    size_t n = slen(exe);
    scpy(exe + n, "ViceNet\\ViceNet.exe", sizeof(exe) - n);
    if (GetFileAttributesA(exe) == INVALID_FILE_ATTRIBUTES) {
        if (g_launches == 0) logLine("ViceNet: plugins\\ViceNet\\ViceNet.exe is missing; reinstall ViceNet");
        g_launches = 1;
        return;
    }
    char cmd[800];
    Out& o = g_out; o.reset();
    o.ch('"'); o.raw(exe); o.raw("\" --pid "); o.u64(GetCurrentProcessId());
    o.ch(0);
    scpy(cmd, o.buf, sizeof(cmd));
    char wd[600];
    scpy(wd, g_dir, sizeof(wd)); n = slen(wd); scpy(wd + n, "ViceNet", sizeof(wd) - n);
    STARTUPINFOA si; memset(&si, 0, sizeof(si)); si.cb = sizeof(si);
    PROCESS_INFORMATION pi; memset(&pi, 0, sizeof(pi));
    if (CreateProcessA(exe, cmd, nullptr, nullptr, FALSE, CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP, nullptr, wd, &si, &pi)) {
        CloseHandle(pi.hThread); CloseHandle(pi.hProcess);
        logLine("ViceNet: started ViceNet.exe");
    } else {
        logLine("ViceNet: couldn't start ViceNet.exe");
    }
    ++g_launches;
    g_launchedAt = nowMs();
}

void ofCarClearAll();  // (2.1.85) below g_comp
void tryConnect() {
    uint64_t now = nowMs();
    if (now < g_nextConnect) return;
    g_nextConnect = now + 1000;
    HANDLE h = CreateFileA("\\\\.\\pipe\\ViceNet", GENERIC_READ | GENERIC_WRITE, 0, nullptr, OPEN_EXISTING, 0, nullptr);
    if (h == INVALID_HANDLE_VALUE) {
        // Not running: start it (again after 20 s, at most 5 times a session).
        if (g_launches < 5 && (g_launches == 0 || now - g_launchedAt > 20000)) launchCompanion();
        return;
    }
    DWORD mode = 0x00000001;  // PIPE_READMODE_BYTE | PIPE_NOWAIT: reads and writes never block
    SetNamedPipeHandleState(h, &mode, nullptr, nullptr);
    g_pipe = h;
    g_inlen = 0;
    g_pendN = 0;
    // (2.1.85) a new ViceNet.exe has no overflow cars running: nobody stays out of the companion loop for one
    ofCarClearAll();
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("hello"); o.key("v"); o.str(VN_VERSION);
    o.ki("pid", GetCurrentProcessId()); o.ki("game", getGameVersion()); o.ki("hook", getHookVersion());
    { char ex[520]; DWORD n = GetModuleFileNameA(nullptr, ex, sizeof(ex)); if (n && n < sizeof(ex)) { ex[n] = 0; o.key("exe"); o.str(ex); } }  // (2.0.21) VIper mods keep their files next to it
    o.ch('}');
    sendLine();
    g_tellAgain = true;
    logLine("ViceNet: connected to ViceNet.exe");
}

// ---------------------------------------------------------------- draw list (from the companion)
struct DrawCmd { uint8_t type; uint8_t align; uint16_t text; float x, y, w, h; uint32_t rgba; };
struct DrawList { DrawCmd cmd[600]; int n; char text[48 * 1024]; int tn; Entity anchor[32]; int an; };
DrawList g_lists[2];
int g_front;   // drawn every frame
bool g_building;
struct AppMail {
    char magic[8];
    volatile uint32_t setSeq;  // +8
    uint32_t setLen;           // +12
    volatile uint32_t phSeq;   // +16
    uint32_t phLen;            // +20
    volatile uint32_t openSeq; // +24: (2.0.30) open the settings page (Up in ViceNet's text box)
    uint32_t pad;              // +28
    char set[16384];           // +32
    char ph[16384];            // +32 + 16384
    // (2.0.77) ViceNet's whole HUD (subtitles, overhead lines, the text box, the phone, notices), drawn by the
    // script in the game's own frame, so screenshots and streams have it: the draw list and the overhead anchors
    volatile uint32_t hudSeq;
    uint32_t hudLen;
    volatile uint32_t anchSeq;
    uint32_t anchN;
    float anch[32 * 4];        // on, x, y, fade per anchor
    char hud[49152];
    // (2.0.86) NPC voices played by the script with VISE 0.5's spatial audio (vise.audio.play_at): per slot, the
    // file, its range and loudness, and where the speaker is (updated every frame)
    struct VSlot { volatile uint32_t seq, stop; float x, y, z, nearM, farM, vol; char path[192]; } vs[4];
};
alignas(16) AppMail g_app = {{'V', 'N', 'A', 'P', 'P', 'S', '1', 0}, 0, 0, 0, 0, 0, 0, {0}, {0}, 0, 0, 0, 0, {0}, {0}, {}};
bool g_hudLive = false;  // (2.0.77) the script reports it draws the HUD
bool g_visAudio = false; // (2.0.86) the script can play sounds in the world (VISE 0.5 vise.audio.play_at)
Entity g_vsPed[4];       // (2.0.86) who each voice slot follows

// Images (avatars, the BuckMe badge): loaded once per path with ViceHook's createTexture. Looked up at run
// time, so an older ViceHook without images still runs ViceNet (just without pictures).
typedef int (*CreateTextureFn)(const char*);
typedef void (*DrawImageFn)(int, float, float, float, float, float);
CreateTextureFn g_createTex;
DrawImageFn g_drawImage;
bool g_imgLooked;
bool imagesOk() {
    if (!g_imgLooked) {
        g_imgLooked = true;
        HMODULE vh = GetModuleHandleA("ViceHook.dll");
        if (vh) {
            g_createTex = reinterpret_cast<CreateTextureFn>(GetProcAddress(vh, "createTexture"));
            g_drawImage = reinterpret_cast<DrawImageFn>(GetProcAddress(vh, "drawImage"));
        }
    }
    return g_createTex && g_drawImage;
}
int scmp(const char* a, const char* b) { while (*a && *a == *b) { ++a; ++b; } return int(uint8_t(*a)) - int(uint8_t(*b)); }
struct TexEntry { char path[200]; int id; uint64_t retryAt; };
TexEntry g_tex[48];
int textureFor(const char* path) {
    TexEntry* freeSlot = nullptr;
    for (auto& t : g_tex) {
        if (t.path[0] && !scmp(t.path, path)) {
            if (t.id < 0 && nowMs() >= t.retryAt) { t.id = g_createTex(path); t.retryAt = nowMs() + 2000; }
            return t.id;
        }
        if (!t.path[0] && !freeSlot) freeSlot = &t;
    }
    if (!freeSlot) freeSlot = &g_tex[(nowMs() / 7) % 48];  // full: reuse one
    scpy(freeSlot->path, path, sizeof(freeSlot->path));
    freeSlot->id = g_createTex(path);
    freeSlot->retryAt = nowMs() + 2000;
    return freeSlot->id;
}

// Overhead text ('A'): a line drawn above a ped's head, placed every frame from where the head is on screen
// right now (so it tracks the NPC smoothly). x = height above the head (m), y = screen offset of this line,
// w = anchor index, h = text size. Hidden when the head is off screen.
float g_ohNear = 3.f, g_ohFar = 18.f, g_ohMinA = 0.2f;  // OVERHEAD: fade with distance

bool headOnScreen(const Entity& p, float up, float& sx, float& sy, float& fade) {
    if (!p.valid() || !nativeOk(N_SCREEN_COORD) || !ENTITY::DOES_ENTITY_EXIST(p)) return false;
    Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
    alignas(16) float ax[4] = {-1, 0, 0, 0}, ay[4] = {-1, 0, 0, 0};
    if (!GRAPHICS::GET_SCREEN_COORD_FROM_WORLD_COORD(v3(c.x, c.y, c.z + up), reinterpret_cast<Any>(ax), reinterpret_cast<Any>(ay))) return false;
    if (ax[0] < 0.02f || ax[0] > 0.98f || ay[0] < 0.02f || ay[0] > 0.98f) return false;
    sx = ax[0]; sy = ay[0];
    // further from the PLAYER (not the camera) = more transparent: full up to near, down to minA at far
    Vector3 cc = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE);
    float d = dist3(c, cc), t = (d - g_ohNear) / (g_ohFar > g_ohNear ? g_ohFar - g_ohNear : 1.f);
    t = t < 0 ? 0 : t > 1 ? 1 : t;
    fade = 1.f - t * (1.f - g_ohMinA);
    return true;
}

// VISE has no drawing for plugins: ViceNet.exe draws the UI in its own overlay window over the game. What
// only the game knows is where each overhead line's ped is on screen: that goes out ~30x a second
// ({"t":"anch","a":[[on,x,y,fade],...]} in the order the anchors appear in the frame).
uint64_t g_nextAnch;
uint32_t g_anchSig;
void drawFront() {
    DrawList& d = g_lists[g_front];
    uint64_t now = nowMs();
    // (2.1.12) the in-game HUD gets the heads' screen positions every frame (it was 30 times a second: overhead
    // lines stuttered behind a moving head at a higher frame rate). The pipe message for ViceNet.exe's own overlay
    // stays at 30 a second, and isn't sent at all while the game's HUD script draws.
    bool pipe = !g_hudLive && now >= g_nextAnch;
    if (pipe) g_nextAnch = now + 33;
    if (d.an == 0) {
        if (g_app.anchN) { g_app.anchN = 0; ++g_app.anchSeq; }
        if (pipe && g_anchSig != 0) { g_anchSig = 0; Out& o = g_out; o.reset(); o.raw("{\"t\":\"anch\",\"a\":[]}"); sendLine(); }
        return;
    }
    // the height above the head of each anchor: the first 'A' line that uses it
    float up[32]; for (int k = 0; k < 32; ++k) up[k] = 1.0f;
    bool got[32] = {false};
    for (int i = 0; i < d.n; ++i) {
        const DrawCmd& c = d.cmd[i];
        if (c.type == 'A') { int k = int(c.w); if (k >= 0 && k < 32 && !got[k]) { got[k] = true; up[k] = c.x; } }
    }
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"anch\",\"a\":[");
    uint32_t sig = 2166136261u;
    for (int k = 0; k < d.an; ++k) {
        float x = 0, y = 0, f = 0;
        bool on = headOnScreen(d.anchor[k], up[k], x, y, f);
        if (k) o.ch(',');
        o.ch('['); o.raw(on ? "1" : "0"); o.ch(','); o.f3(x); o.ch(','); o.f3(y); o.ch(','); o.f3(f); o.ch(']');
        g_app.anch[k * 4] = on ? 1.f : 0.f; g_app.anch[k * 4 + 1] = x; g_app.anch[k * 4 + 2] = y; g_app.anch[k * 4 + 3] = f;  // (2.0.77)
        sig = (sig ^ uint32_t(on) ^ uint32_t(x * 2000) ^ (uint32_t(y * 2000) << 11)) * 16777619u;
    }
    o.raw("]}");
    g_app.anchN = uint32_t(d.an); ++g_app.anchSeq;
    if (pipe && sig != g_anchSig) { g_anchSig = sig; sendLine(); }
}

// ---------------------------------------------------------------- world state
constexpr int MAXPEDS = 80;  // (2.0.30) 32 nearby + the people ViceNet spawned or keeps (g_ours, 48)
Entity g_peds[MAXPEDS];
int g_pedCount;
bool g_pedProt[MAXPEDS];
uint32_t g_pedVoice[MAXPEDS];   // game voice of each ped (from the last snapshot)
uint32_t g_needVoice[32];       // game voices ViceNet has no recording of yet: those peds aren't muted
int g_needCount;
Entity g_needPeds[32]; int g_needPedCount;   // NEEDPEDS: NPCs with no voice recording yet (by entity)
bool voiceNeeded(int i) {
    for (int k = 0; k < g_needPedCount; ++k) if (g_needPeds[k].valid() && g_needPeds[k] == g_peds[i]) return true;
    for (int k = 0; k < g_needCount; ++k) if (g_needVoice[k] && g_needVoice[k] == g_pedVoice[i]) return true;
    return false;
}  // story characters and the game's own mission peds: ViceNet only talks to them

// ---------------------------------------------------------------- story-mode safety
// Story characters (they have a persistent-character record) and peds a mission script owns (mission entities
// ViceNet didn't make) are never muted, tasked, packaged, sampled or moved by ViceNet: changing them could break
// a mission. ViceNet's own peds (respawned persistent NPCs, ones it keeps around) are mission entities too, so
// it remembers them.
constexpr uint64_t N_IS_MISSION_ENTITY = 0xB24B442EEC7E6F09ull;
Entity g_ours[160];  // (2.0.31) was 48: a busy night (keep-alives, Vice Hearts) pushed visitors out of it
void markOurs(const Entity& e) {
    for (auto& o : g_ours) if (o == e) return;
    for (auto& o : g_ours) if (!o.valid() || !ENTITY::DOES_ENTITY_EXIST(o)) { o = e; return; }
    // (2.0.40) full: the one furthest from the player makes room (was a random slot: a ride driver on her way
    // to you could drop off the list and out of ViceNet.exe's picture, and never be seen to arrive)
    Vector3 mp = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE);
    int far = 0; float fd = -1.f;
    for (int i = 0; i < 160; ++i) { float d = dist3(ENTITY::GET_ENTITY_COORDS(g_ours[i], FALSE), mp); if (d > fd) { fd = d; far = i; } }
    g_ours[far] = e;
}
bool isOurs(const Entity& e) {
    for (auto& o : g_ours) if (o.valid() && o == e) return true;
    return false;
}
uint32_t persCharOf(const Entity& p);
uint32_t g_partnerRel;  // (2.0.6) the story partner's relationship group (seen with the player), 0 until seen
// (2.1.39) the partner's group as learned in earlier sessions, per player model (ViceNet.exe keeps them and sends
// them back with PREL), so bodyguards are in it from the start even when the partner isn't around
struct PrelPair { uint64_t model; uint32_t rel; };
PrelPair g_prelStore[4];
uint32_t partnerRelNow(const Entity& me) {
    if (g_partnerRel) return g_partnerRel;
    uint64_t m = modelKey(me);
    for (auto& x : g_prelStore) if (x.model && x.model == m) return x.rel;
    return 0;
}
constexpr uint64_t N_GROUP_MEMBER = 0xCB98EE6E644FE1C7ull;
bool g_storyNear;  // a story character (other than the player) is near: probably a mission or story scene
// CLEAR_PED_TASKS also ends what is in the hand: a coffee just handed over was gone the moment they turned or walked. Someone who
// still holds what was handed to them only has their main task replaced; the next one follows at once.
bool givenHeld(const Entity& p);  // handeditems.h
void clearFeet(const Entity& p) { if (givenHeld(p)) TASK::TASK_STAND_STILL(p, 500); else TASK::CLEAR_PED_TASKS(p, FALSE, FALSE); }
bool isProtected(const Entity& p) {
    if (!p.valid()) return false;
    if (isOurs(p)) return false;
    if (persCharOf(p) != 0) return true;
    // Shop staff and other ambient peds are also mission entities (their place's script owns them): those are
    // only off-limits while a story scene is going on nearby.
    return g_storyNear && nativeOk(N_IS_MISSION_ENTITY) && ENTITY::IS_ENTITY_A_MISSION_ENTITY(p);
}
bool pedProtected(const Entity& p) {
    for (int i = 0; i < g_pedCount; ++i) if (g_peds[i] == p) return g_pedProt[i];
    return isProtected(p);
}
float g_radius = 45.f;
bool g_muteSpeech, g_mutePain;
// Mute only these peds (list mode, MUTEIDS): e.g. persistent NPCs, whose voice is ViceNet's now. Everyone else
// keeps their vanilla lines.
bool g_muteList;
Entity g_muteIds[64];
int g_muteN;
bool shouldMute(int i) {
    if (!g_muteList) return true;
    for (int k = 0; k < g_muteN; ++k) if (g_muteIds[k] == g_peds[i]) return true;
    return false;
}
Entity g_speaking[8];
struct FacePend { Entity p; uint32_t anim = 0, dict = 0; uint64_t until = 0; } g_facePend;  // (1.31) a facial clip waiting for its dictionary
Entity g_reshow; uint64_t g_reshowUntil;  // a just-spawned ped is made visible again for a few seconds

bool readable(uint64_t p, size_t n) {
    if (p < 0x10000 || p + n < p) return false;
    // One byte of each page is read through the system, which says no instead of faulting. VirtualQuery did this
    // before: it walks the whole region to tell its size, 1.2 ms a call in the game's 500 MB blocks (measured in game
    // 2026-12-20), against 0.002 ms for this.
    for (uint64_t q = p & ~0xFFFull; q < p + n; q += 0x1000) {
        char one; SIZE_T got = 0;
        if (!ReadProcessMemory(reinterpret_cast<HANDLE>(-1ll), reinterpret_cast<const void*>(q < p ? p : q), &one, 1, &got) || got != 1) return false;
    }
    return true;
}

// GET_PED_NEARBY_PEDS writes a pointer to the game's managed array into the first cell (Kerosene's finding,
// seen in game 2026-12-02): {type, ?, count, ?, element type, then 16-byte entity references from qword 5}.
void scanPeds(const Entity& self, const Vector3& c) {
    g_pedCount = 0;
    if (!nativeOk(N_NEARBY_PEDS)) return;
    alignas(16) uint64_t buf[8] = {};
    PED::GET_PED_NEARBY_PEDS(self, reinterpret_cast<Any>(buf), -1);
    uint64_t arr = buf[0];
    if (!readable(arr, 0x30)) return;
    const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
    uint64_t count = q[2];
    if (count > 512 || !readable(arr + 0x28, size_t(count) * 16)) return;
    for (uint64_t i = 0; i < count && g_pedCount < 32; ++i) {
        Entity e; e.a = q[5 + i * 2]; e.b = q[6 + i * 2];
        if (!e.valid() || e == self) continue;
        bool dup = false;
        for (int k = 0; k < g_pedCount; ++k) if (g_peds[k] == e) dup = true;
        if (dup) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(e) || !ENTITY::IS_ENTITY_A_PED(e) || PED::IS_PED_A_PLAYER(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), c) > g_radius) continue;
        g_peds[g_pedCount++] = e;
    }
    // (2.0.30) the people ViceNet spawned or keeps, even when the game's nearby list leaves them out: that list
    // holds only the nearest few, so in a crowd (a bar, a club) a visitor spawned 30 m away was never in it,
    // ViceNet.exe never saw them arrive and called the visit off ("the spawned driver didn't show up").
    for (auto& e : g_ours) {
        if (g_pedCount >= MAXPEDS) break;
        if (!e.valid() || e == self) continue;
        bool dup = false;
        for (int k = 0; k < g_pedCount; ++k) if (g_peds[k] == e) dup = true;
        if (dup) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(e) || !ENTITY::IS_ENTITY_A_PED(e) || PED::IS_PED_A_PLAYER(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), c) > 300.f) continue;
        g_peds[g_pedCount++] = e;
    }
    // story characters first, then who is protected
    Entity me = PLAYER::PLAYER_PED_ID();
    Vector3 mp = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    g_storyNear = false;
    Entity myGroup = PED::GET_PED_GROUP_INDEX(me);
    for (int i = 0; i < g_pedCount; ++i) {
        if (persCharOf(g_peds[i]) == 0) continue;
        Vector3 q = ENTITY::GET_ENTITY_COORDS(g_peds[i], FALSE);
        float dx = q.x - mp.x, dy = q.y - mp.y;
        if (dx * dx + dy * dy < 30.f * 30.f) g_storyNear = true;
        // (2.0.6) the story partner (Lucia / Jason): a story character in the player's own ped group. Their
        // relationship group is what bodyguards join, so the police treat them like the partner.
        if (myGroup.valid() && nativeOk(N_GROUP_MEMBER) && PED::IS_PED_GROUP_MEMBER(g_peds[i], myGroup, FALSE)) {
            uint32_t rg = PED::GET_PED_RELATIONSHIP_GROUP_HASH(g_peds[i]);
            if (rg && rg != g_partnerRel) {
                g_partnerRel = rg;
                // (2.1.39) told to ViceNet.exe (kept for later sessions), and the bodyguards you have now join it
                Out& o = g_out; o.reset();
                o.ch('{'); o.key("t"); o.str("partner_rel"); o.ki("rel", int64_t(rg)); o.ki("model", int64_t(modelKey(me))); o.ch('}');
                sendLine();
                extern void guardsToPartnerRel();
                guardsToPartnerRel();
            }
        }
    }
    for (int i = 0; i < g_pedCount; ++i) g_pedProt[i] = isProtected(g_peds[i]);
}

// Vanilla speech is muted with the voice volume (not STOP_PED_SPEAKING), so the game still starts its lines
// silently and ViceNet can log who said what kind of line before stopping it.
// ---------------------------------------------------------------- voice sampling
// "SAMPLE <id> <speech name>": the NPC says one of its own vanilla lines (greeting, chat...), unmuted, so
// ViceNet can record its real game voice and clone it. GTA VI's PLAY_PED_AMBIENT_SPEECH_NATIVE takes a
// params struct (as in RDR2): speech name, voice (null = the ped's own), variation, params hash, listener...
struct SpeechParams {
    const char* speechName;
    const char* voiceName;
    alignas(8) int32_t variation;
    alignas(8) uint32_t paramsHash;
    alignas(8) Entity listener;
    alignas(8) int32_t sync;
    alignas(8) int32_t v7;
    alignas(8) int32_t v8;
};
constexpr uint64_t N_PLAY_AMBIENT_SPEECH = 0xD72BDB9D71FB0122ull;
Entity g_sampling;
uint64_t g_samplingUntil;
char g_sampleName[64];

uint32_t persCharOf(const Entity& p) {
    if (!nativeOk(N_PERSCHAR_FROM_PED) || !nativeOk(N_PERSCHAR_HASH)) return 0;
    Entity rec = PERSCHAR::_GET_PERSCHAR_INDEX_FROM_PED_INDEX(p);
    return rec.valid() ? uint32_t(PERSCHAR::VI_GET_PERSCHAR_CHARACTER_HASH(rec)) : 0;
}
constexpr uint64_t N_PHONE_TASK = 0x7D0DA88AD501AD08ull;
// (2.0.18) script commands whose argument layouts VIper's notes (github.com/viper-community/viper) document for this game; called
// here through VISE's native invoke by hash, so they work under any VISE-based launcher.
constexpr uint64_t N_WRITHE = 0xD91829BF21492ADEull;       // IS_PED_IN_WRITHE (ped)
constexpr uint64_t N_DEATH_STATE = 0x7B4746AD264EF619ull;   // GET_PED_DEATH_STATE (ped) -> 0 alive, 4 downed, 5 dying, 6 dead
constexpr uint64_t N_RAIN_LEVEL = 0x3ECFDDB46CE4A0B3ull;   // (2.0.88) GET_RAIN_LEVEL () -> f32: how hard it's actually raining (VISE verified)
constexpr uint64_t N_WEATHER_STATE = 0xCBD0EB0DF539864Dull; // (2.0.88) GET_CURR_WEATHER_STATE (Hash* prev, Hash* next, float* mix) (VISE verified)
constexpr uint64_t N_GIVE_WPN_COLL = 0x338DA2FB7665FB50ull; // (2.0.88) _GIVE_WEAPON_COLLECTION_TO_PED (ped, u32 loadout, u32 reason): VISE 0.5 verified
constexpr uint64_t N_DROP_WEAPON = 0x1ACCEB7BC3D619F5ull;   // DROP_PED_WEAPON (ped, bool, bool animated)
constexpr uint64_t N_TYRE_BURST = 0x0522993D57192214ull;    // IS_VEHICLE_TYRE_BURST (veh, u32 wheel 0..5, bool on_rim) -> bool
constexpr uint64_t N_WHEEL_COUNT = 0x3FFEBA819F9FD60Aull;   // GET_VEHICLE_WHEEL_COUNT (veh) -> i32
constexpr uint64_t N_DOOR_COUNT = 0x187C68171888220Cull;    // GET_VEHICLE_DOOR_COUNT (veh) -> i32 (hood and trunk included)
constexpr uint64_t N_DOOR_RATIO = 0x098A5D55219FEBD4ull;
constexpr uint64_t N_HAS_WEAPON = 0x770BD74372134FD0ull;   // (2.0.53) HAS_PED_GOT_WEAPON (ped, u32 weapon, int, bool): read only
constexpr uint64_t N_REMOVE_WEAPON = 0xFF803F19DF75E777ull; // (2.0.20) REMOVE_WEAPON_FROM_PED (ped, u32 weapon): queued inventory removal
constexpr uint64_t N_SHOOT_AT = 0xF3B516B4BECDC0B1ull;      // SET_PED_SHOOTS_AT_COORD (ped, Vec3, i32 ms, u32 pattern, bool force)
constexpr uint64_t N_VEH_TINT = 0xF572D40E6E37C972ull;      // SET_VEHICLE_TINT_RGB (veh, r, g, b)
struct GunId { uint64_t a = 0, b = 0; };
GunId gunPartsRead(const Entity& ped, uint32_t gun);  // gunparts.h: which very gun, and its parts for gunPartsKey
void gunPartsKey(Out& o);
bool gunTake(const Entity& from, const Entity& me, uint32_t gun);
void lentNote(const Entity& p, uint32_t gun, bool given);  // handover.h: a gun he gave them, watched
void gunTakeDone(const char* why);
void gunRemove(const Entity& ped, const GunId& id);
void gunPartsCmd(const Entity& p, uint32_t gun, const char* list);
void gunPartsStep();
struct PendRm { Entity ped; uint32_t w; uint64_t at; GunId id; } g_pendRm;
// (2.1.3) an NPC handing over a holstered gun draws it first and drops it a moment later; ShowWeapon puts the
// gun away again after a few seconds
struct PendDrop { Entity ped; uint64_t at; } g_pendDrop;
void giveWeaponCmd(const Entity& p, uint32_t h);  // (2.1.3) givewpn
struct PendHolster { Entity ped; uint64_t at; } g_pendHolster[4];    // GET_VEHICLE_DOOR_ANGLE_RATIO (veh, i32 door) -> f32 0..1
constexpr uint64_t N_PLAY_FACIAL = 0x5363FF121E19A357ull, N_REQ_DICT = 0xCDE06B4B579D5D52ull, N_DICT_LOADED = 0xFF64BF35D8009017ull;
constexpr uint64_t N_INTERIOR_OF = 0xA89B909E4BE89767ull;
constexpr uint64_t N_DOOR_FULLY_OPEN = 0xC3856EF8851E6EEBull;  // (2.1.50) IS_VEHICLE_DOOR_FULLY_OPEN (vehicle, door)
constexpr uint64_t N_ON_BIKE = 0x94C74948338D2A83ull, N_VEH_USING = 0xE5D157829F6B52FEull,
                   N_SEAT_USING = 0xDDD5FF1AB18934A8ull, N_WINDOW_INTACT = 0xC1FA4ED3F186EF59ull;

// "Unarmed" in the game's own weapon list (gamedata/runtime/items/weapons.tsv), not joaat("weapon_unarmed")
constexpr uint32_t W_UNARMED = 0x5595784Fu;
uint32_t joaat(const char* s) {
    uint32_t h = 0;
    for (; *s; ++s) {
        char c = *s;
        if (c >= 'A' && c <= 'Z') c = char(c + 32);
        h += uint8_t(c); h += h << 10; h ^= h >> 6;
    }
    h += h << 3; h ^= h >> 11; h += h << 15;
    return h;
}

bool isSampling(const Entity& p) { return g_sampling.valid() && p == g_sampling && nowMs() < g_samplingUntil; }

void startSample(const Entity& p, const char* name, const Entity& listener) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || !nativeOk(N_PLAY_AMBIENT_SPEECH) || pedProtected(p)) return;
    g_sampling = p;
    g_samplingUntil = nowMs() + 6000;
    scpy(g_sampleName, name, sizeof(g_sampleName));
    if (nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(p, 1.0f);
    alignas(16) SpeechParams sp{};
    sp.speechName = g_sampleName;
    sp.voiceName = nullptr;
    sp.variation = 0;
    sp.paramsHash = joaat("SPEECH_PARAMS_FORCE_NORMAL");
    (void)listener; // left empty: the handle layout in this struct isn't known for GTA VI
    AUDIO::PLAY_PED_AMBIENT_SPEECH_NATIVE(p, reinterpret_cast<Any>(&sp));
}

void applyMute(bool on) {
    for (int i = 0; i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        if (on && isSampling(p)) continue;
        if (g_pedProt[i]) continue;  // never mute story characters or mission peds
        if (on && (voiceNeeded(i) || !shouldMute(i))) { if (nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(p, 1.0f); continue; }
        if (nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(p, on ? 0.0f : 1.0f);
        if (!on && nativeOk(N_STOP_PED_SPEAKING)) AUDIO::STOP_PED_SPEAKING(p, FALSE);  // undo 1.0's muting
    }
}

// ---------------------------------------------------------------- companions (followers and bodyguards)
bool aimingNow(const Entity& p);  // (2.1.78) AimAt, below
void aimDrop(const Entity& p);
struct Companion { Entity ped; bool ofCar = false; /* (2.1.85) driving or riding in the other car after you: the companion loop leaves them alone */ uint64_t vzSince = 0; bool guard = false; uint32_t origGroup = 0, origHome = 0; bool waiting = false; uint64_t nextHold = 0; uint64_t freeUntil = 0; uint64_t outUntil = 0; uint64_t busyUntil = 0; float leash = 100.f; int lastGait = 0; int lastForm = -1; uint64_t groupAt = 0; bool inGroup = false; float freeFar = 90.f; bool freeStay = false; bool freeArmed = false; uint64_t fightAt = 0; uint64_t followAt = 0; bool footOk = false, idle = false, hasSlot = false; float sx = 0, sy = 0; uint64_t slotAt = 0, faceAt = 0;
    float px = 0, py = 0; uint64_t movedAt = 0, unstuckUntil = 0; int stuckN = 0;
    bool crouched = false, climbTried = false, navUp = false; uint64_t navAt = 0, coverAt = 0;
    bool sneakMove = false; uint64_t crouchTryAt = 0;  // (2.2.31) following you crouched while you move
    // (2.2.35) locomotion phase 3: nav mode (for the debug report), single file while their formation spot isn't
    // standable ground (a car, a wall, a doorframe), and the side steps already tried (not the same one twice)
    uint8_t navMode = 0; bool single = false; uint64_t singleAt = 0, spotChkAt = 0, sepAt = 0; int sideTried = 0; uint64_t sideAt = 0;
    uint64_t breakUntil = 0, doorAt = 0;
    uint64_t fullAt = 0;  // (2.1.81) the last "car_full" sent for them
    bool navFar = false; float bestD = 0; uint64_t progAt = 0, warpAt = 0;
    Entity foe; uint64_t foeAt = 0;
    uint64_t cnAt = 0, cnLogAt = 0, infAt = 0; Vector3 defAt{}; bool defArea = false;  // (2.1.39) combat positioning: the defensive area around you
    uint64_t fireAt = 0, shotAt = 0, fireLogAt = 0;  // (2.1.38) holding aim without firing: made to fire
    uint64_t dbAt = 0, dbUntil = 0;  // (2.1.28) shooting from your car at whoever's fighting you
    uint64_t offMeAt = 0;  // (2.1.88) taken off you by the per-frame check (offMeTick)
    bool relSet = false;  // (2.1.28 experimental) put in the player's relationship group: theirs comes back on release
    Entity boat;  // (2.1.21) standing on your boat (attached to it): there was no free seat for them
    uint64_t inVehAt = 0;  // (2.1.53) last seen in a vehicle
    uint64_t exitSeen = 0, exitWalkUntil = 0;  // (2.2.26) the inVehAt of the car ride they've walked away from; walking to their spot until
    float goodD = 0; uint64_t goodAt = 0;  // (2.1.10) the closest they've got lately, and when  // (2.1.8) who they were set on, and when (retargeting in a fight)
    bool rt = false; uint32_t rtSeq = 0, rtSent = 0; uint64_t rtSince = 0, rtAt = 0, rtProg = 0; float rtBest = 0; int rtSkips = 0;
    int obKnee = 0, obChest = 0; uint64_t obAt = 0, obActAt = 0;  // (2.2.21) what's in front of them on the follow task
    bool liftInv = false; uint64_t liftStillAt = 0;  // (2.2.26) riding a lift with you
    uint64_t talkUntil = 0; float talkX = 0.f, talkY = 0.f;  // (2.2.26) off talking to someone (the follow waits)
};  // (2.1.7) retracing your path  // (2.0.75) route planner when far; progress; catch-up  // (2.0.72) broke off a fight to stay with you; walking to their car door  // (2.0.69) crouch, cover, vault, levels  // (2.0.68) caught on something: routed around it
Companion g_comp[8];
// (2.2.21) the line-of-sight probe and its result (the same natives as lookProbe's, below)
constexpr uint64_t N_OB_PROBE = 0xC22B06F181160A27ull, N_OB_RESULT = 0xAEF704E212175383ull;
float vnSin(float x);
float vnCos(float x);
void holdAgain(uint64_t now);  // companionmenu.h
bool holdMakesWay(const char* name, const Entity& p);
void ofCarClearAll() { for (auto& c : g_comp) c.ofCar = false; }
// (2.0.89) people ViceNet just teleported (into your car, aboard, onto your trail, back to you after a respawn,
// placed by a command): the knocks and "hit by a car" a warp can cause aren't real damage, so for 8 s their
// snapshot says "wrp" and ViceNet.exe keeps it out of memories, fights and events.
// Their health is also put back for those 8 s (a warp into a moving car can knock some off).
constexpr uint64_t N_SET_HEALTH = 0x742054EA53D89812ull; // ENTITY::SET_ENTITY_HEALTH (entity, i32, instigator, b, b): VISE verified
struct Warped { Entity p; uint64_t t; int hp; };
Warped g_warped[16];
void compWarpReset(const Entity& p);
void markWarped(Entity p) {
    compWarpReset(p);  // (2.1.51)
    uint64_t now = nowMs(); int slot = 0; uint64_t oldest = ~0ull;
    for (int i = 0; i < 16; ++i) {
        if (g_warped[i].p == p) { slot = i; break; }
        if (g_warped[i].t < oldest) { oldest = g_warped[i].t; slot = i; }
    }
    g_warped[slot].p = p; g_warped[slot].t = now;
    g_warped[slot].hp = ENTITY::DOES_ENTITY_EXIST(p) ? ENTITY::GET_ENTITY_HEALTH(p) : 0;
}
// (2.1) You draw a gun: your companions on foot draw their best gun too (GET_BEST_PED_WEAPON, SET_CURRENT_PED_WEAPON:
// both VISE-verified for 1.0.2.1); you put it away: they put theirs away (not while they're fighting). Only someone
// who has a gun can draw one; checked every 300 ms, acted on when it changes.
bool g_drawWithMe = true;  // (2.1) companions draw their guns when you do (7th field)
enum PayResult { PAY_FAIL = -2, PAY_OFF = -1, PAY_SHORT = 0, PAY_OK = 1 };
PayResult playerPay(int64_t amount);  // the player's money, taken for BuckMe (defined with the wallet)
void appendU(char* d, size_t cap, uint64_t v);
void appendS(char* d, size_t cap, const char* s);
bool g_meDrawn = false; uint64_t g_drawAt = 0;
constexpr uint64_t N_BEST_WEAPON = 0x7477751D7B7C1671ull, N_SET_CUR_WEAPON = 0xAB6883F352096D4Dull;
// The gun someone can draw, 0 for none. GET_BEST_PED_WEAPON answers 0 for a companion whose gun HAS_PED_GOT_WEAPON
// confirms. Then: the gun ViceNet gave them, else the first gun of the game's own list they have.
struct GivenGun { Entity ped; uint32_t hash; } g_givenGun[16];
int g_givenGunNext = 0;
void rememberGun(const Entity& p, uint32_t h) {
    for (auto& k : g_givenGun) if (k.ped.valid() && k.ped == p) { k.hash = h; return; }
    g_givenGun[g_givenGunNext] = GivenGun{p, h};
    g_givenGunNext = (g_givenGunNext + 1) % 16;
}
bool isGun(uint32_t h) { return h && h != W_UNARMED && h != joaat("weapon_unarmed"); }
// every gun of the game's own lists, without the knives, the fishing rod and Unarmed
constexpr uint32_t kGameGuns[] = {0x01B42DD9u, 0x298D4E30u, 0x5DD5E66Du, 0xEDDA1BF8u, 0x13A8DC79u, 0xF238661Cu, 0x5EA6E528u,
    0x5875B5DCu, 0x362C337Eu, 0x63701876u, 0xE685E32Fu, 0xB0942FB7u, 0xF6A49C8Cu, 0x5694B416u,  // items/weapons.tsv
    0x1CDD313Eu, 0x1FEF3CBDu, 0x218CBD7Du, 0x241C85A2u, 0x29EB8AE0u, 0x2E40179Cu, 0x2F824957u,  // label_tables/weapons.tsv
    0x3A7F4DE1u, 0x3B209582u, 0x3DB03763u, 0x40C2BFB8u, 0x42A2194Au, 0x58A6DAA2u, 0x5DDF8E20u,
    0x62315124u, 0x63900E61u, 0x6EE185ACu, 0x7115D13Au, 0x73C0E6BDu, 0x77080F3Eu, 0x78F78BADu,
    0x796A1F2Au, 0x817F229Bu, 0x8A47693Cu, 0x9A605B86u, 0x9B877501u, 0x9FCAD864u, 0xA0F6D6A7u,
    0xA4C51AAEu, 0xA96D4140u, 0xACBF3E81u, 0xB371B958u, 0xB46F4EFEu, 0xC4E9D4EDu, 0xCF339C0Du,
    0xD1882243u, 0xD20C3144u, 0xDD26FA33u, 0xF2FB85F4u, 0xF6F083A9u};
uint32_t gunOf(const Entity& p) {
    uint32_t best = nativeOk(N_BEST_WEAPON) ? vh::invoke<uint32_t>(N_BEST_WEAPON, p, FALSE, FALSE) : 0u;
    if (!nativeOk(N_HAS_WEAPON)) return isGun(best) ? best : 0;
    auto has = [&](uint32_t h) { return isGun(h) && vh::invoke<bool>(N_HAS_WEAPON, p, h, 0, FALSE); };
    if (has(best)) return best;  // "best" can name a gun they handed over: told to draw that, they drew nothing
    for (auto& k : g_givenGun) if (k.ped.valid() && k.ped == p && has(k.hash)) return k.hash;
    for (uint32_t h : kGameGuns) if (has(h)) return h;
    return 0;
}
bool handingOver();  // handover.h
struct PutAway { Entity ped; uint64_t at; bool asked; } g_putAway[8];  // asked: for the gesture (stow.h)
void putAway(const Entity& p);
void putAwayStop(const Entity& p);
void drawWithMeTick() {
    uint64_t now = nowMs();
    if (now < g_drawAt) return;
    g_drawAt = now + 300;
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || PED::IS_PED_DEAD_OR_DYING(me, TRUE)) return;
    bool drawn = WEAPON::IS_PED_ARMED(me, 4) != FALSE;  // 4: a gun in hand (not fists or a melee weapon)
    if (drawn == g_meDrawn) return;
    g_meDrawn = drawn;
    if (handingOver()) return;  // that gun is drawn to be handed over: nobody copies it
    if (!g_drawWithMe || !nativeOk(N_SET_CUR_WEAPON)) return;
    for (auto& c : g_comp) {
        Entity p = c.ped;
        if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE) || PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) continue;
        if (drawn) {
            putAwayStop(p);
            if (uint32_t gun = gunOf(p)) vh::invoke<void>(N_SET_CUR_WEAPON, p, gun, FALSE, 0, FALSE, FALSE, 4);
        } else if (!PED::IS_PED_IN_COMBAT(p, Entity{})) {
            putAway(p);
        }
    }
}
void warpTick() {
    uint64_t now = nowMs();
    for (int i = 0; i < 16; ++i) {
        Warped& w = g_warped[i];
        if (!w.p.valid() || now - w.t >= 8000 || w.hp <= 0) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(w.p) || PED::IS_PED_DEAD_OR_DYING(w.p, TRUE)) { w.hp = 0; continue; }
        int hp = ENTITY::GET_ENTITY_HEALTH(w.p);
        if (hp > 0 && hp < w.hp && nativeOk(N_SET_HEALTH)) vh::invoke<void>(N_SET_HEALTH, w.p, w.hp, Entity{}, FALSE, FALSE);
    }
}
bool warpedRecently(Entity p) {
    uint64_t now = nowMs();
    for (int i = 0; i < 16; ++i) if (g_warped[i].p == p && now - g_warped[i].t < 8000) return true;
    return false;
}

Companion* findComp(const Entity& p) {
    for (auto& c : g_comp) if (c.ped.valid() && c.ped == p) return &c;
    return nullptr;
}

// (2.0.19) Formations and gait for everyone following the player. FORM <kind> <spacing> <gait> from ViceNet.exe:
// kind 0 loose (the old staggered pair), 1 line (abreast), 2 column (single file behind), 3 wedge (a V behind),
// 4 circle (around you); gait 0 match the player's pace, 1 walk, 2 run, 3 sprint. Follow task: TASK_FOLLOW_OFFSET
// (ped, target, offset, moveBlendRatio, ms, flags; flag bit 0 keeps following after arriving), whose arguments
// VIper's notes document; the old TASK_FOLLOW_TO_OFFSET_OF_ENTITY is the fallback.
constexpr uint64_t N_FOLLOW_OFFSET = 0x1FBF2ED19E1C9F48ull;
int g_formKind = 0, g_formGait = 0; float g_formSpacing = 2.0f;
int compCount() { int n = 0; for (auto& c : g_comp) if (c.ped.valid()) ++n; return n; }
float fatan2(float y, float x) {  // (2.0.34) small atan2 (no libm here), ~0.005 rad error
    if (x == 0.f && y == 0.f) return 0.f;
    float ax = x < 0 ? -x : x, ay = y < 0 ? -y : y;
    float a = (ax > ay ? ay / ax : ax / ay), s2 = a * a;
    float r = ((-0.0464964749f * s2 + 0.15931422f) * s2 - 0.327622764f) * s2 * a + a;
    if (ay > ax) r = 1.57079637f - r;
    if (x < 0) r = 3.14159274f - r;
    if (y < 0) r = -r;
    return r;
}
float fsin(float x) {  // small sin (no libm here): wrap to -pi..pi, Bhaskara approximation
    const float PI = 3.14159265f;
    while (x > PI) x -= 2 * PI;
    while (x < -PI) x += 2 * PI;
    float sg = x < 0 ? -1.f : 1.f; x = x < 0 ? -x : x;
    float q = x * (PI - x);
    return sg * 16.f * q / (5.f * PI * PI - 4.f * q);
}
Vector3 formOffset(int i, int n) {
    Vector3 o; float sp = g_formSpacing;
    float side = (i % 2 == 0) ? 1.f : -1.f, row = float(i / 2 + 1);
    switch (g_formKind) {
    case 1: o.x = side * sp * row; o.y = 0.f; break;                    // line: abreast, right and left
    case 2: o.x = 0.f; o.y = -sp * float(i + 1); break;                 // column: single file behind
    case 3: o.x = side * sp * row; o.y = -sp * row; break;              // wedge: a V behind
    case 4: {                                                           // circle: around, starting behind
        float a = 3.14159265f + 6.2831853f * float(i) / float(n < 1 ? 1 : n);
        o.x = fsin(a) * sp; o.y = fsin(a + 1.5707963f) * sp; break; }
    // (2.0.59) loose: the first two at your shoulders (a little behind, right and left), the next two a step
    // further back. Who takes which spot goes by which side of you they're already on (maintainFootFollow)
    default: o.x = side * 1.15f; o.y = -0.6f - 1.5f * float(i / 2);
    }
    return o;
}
// the pace to follow at: fixed, or the player's (walking, running, sprinting)
int followGait(const Entity& me) {
    if (g_formGait >= 1 && g_formGait <= 3) return g_formGait;
    float v = ENTITY::GET_ENTITY_SPEED(me);
    return v < 2.2f ? 1 : v < 5.5f ? 2 : 3;
}
void followTask(const Entity& p, const Entity& me, int slot) {
    if (handHeld(p)) return;  // hand in hand they walk by the hold's own task: a follow order would let go of the hand
    Vector3 off = formOffset(slot, compCount());
    if (Companion* k = findComp(p)) if (k->hasSlot) { off.x = k->sx; off.y = k->sy; }  // (2.0.59) their side of you
    int gait = followGait(me);
    // (2.0.55) no catch-up teleport any more: a companion more than 25 m behind runs (sprints past 60 m) to you
    float behind = dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), ENTITY::GET_ENTITY_COORDS(me, FALSE));
    if (behind > 60.f) gait = 3; else if (behind > 25.f && gait < 2) gait = 2;
    // (2.0.56) a time limit of 60 s, given again before it runs out (maintainComps). The "no limit" (-1) ViceNet
    // passed since 2.0.19 ends the task at once in this build (VIper's notes on TASK_FOLLOW_OFFSET): companions
    // never walked after you on ViceNet's task at all - the game's ped group moved them, by popping them over
    if (nativeOk(N_FOLLOW_OFFSET)) vh::invoke<void>(N_FOLLOW_OFFSET, p, me, off, float(gait), 60000, 1u);
    else TASK::TASK_FOLLOW_TO_OFFSET_OF_ENTITY(p, me, off, float(gait), -1, 0.75f, TRUE, FALSE, FALSE, FALSE, FALSE);
    PED::SET_PED_KEEP_TASK(p, TRUE);
    if (Companion* c = findComp(p)) { c->lastGait = gait; c->lastForm = g_formKind; c->followAt = nowMs(); }
}
// (2.0.56) still on the follow task (script task 79: 0 waiting, 1 running, 2 paused by an event; 7 done)
constexpr uint64_t N_TASK_STATUS = 0x79CD772A880E4147ull;
bool following(const Entity& p) {
    if (!nativeOk(N_TASK_STATUS)) return false;
    int st = vh::invoke<int>(N_TASK_STATUS, p, 79u, FALSE);
    return st == 0 || st == 1 || st == 2;
}

// (2.0.34b) the game's ped group is what teleports companions: a group member left far behind is popped
// next to (or into the car of) the leader, and SET_PED_CAN_TELEPORT_TO_GROUP_LEADER evidently doesn't hold in
// this build (re-adding someone to the group every 2 s may reset it too). So a companion is only in your ped
// group while within 45 m; further off they're taken out of it, and ViceNet's own follow and drive tasks bring
// them back on their own feet or wheels. Already a member: not re-added.
constexpr uint64_t N_IS_GROUP_MEMBER = 0xCB98EE6E644FE1C7ull, N_REMOVE_FROM_GROUP = 0x04EB943D128BFF80ull;
// (2.0.55) companions are no longer in your ped group on foot or in their own car - at all. The game's group AI
// was still what teleported them: a member left behind was popped next to you on foot, and a member following you
// in her own car was pulled out of it to run to you (or popped next to you, the car left far behind) the moment you
// got out of yours (Marisol, 16:08-16:11). Taking them out of the group didn't always hold, so a companion who
// isn't sharing a car with you is moved into ViceNet's own group, which has no leader (a ped is in one group at a
// time; a group without a leader does nothing). ViceNet's own follow and drive tasks keep them with you; a
// bodyguard steps into your fights on its own (maintainComps). They're in your group only while you share a car or
// you're getting into theirs (joinGroupNow): to the game, riding with someone outside your group is a carjack.
Entity g_vnGroup;
bool boardingCarOf(const Entity& p);  // (2.0.52) defined with the hop-in code
void leaveGroup(const Entity& p) {
    if (!ENTITY::DOES_ENTITY_EXIST(p)) return;
    if (nativeOk(N_REMOVE_FROM_GROUP)) PED::REMOVE_PED_FROM_GROUP(p);
    // only with the game's own check that the group exists (a loaded save can drop it: made again then)
    if (nativeOk(0xF011E5C26FC8F141ull) && nativeOk(0x060BF4418394F3DDull)) {
        if (g_vnGroup.valid() && !PED::DOES_GROUP_EXIST(g_vnGroup)) g_vnGroup = Entity{};
        if (!g_vnGroup.valid()) g_vnGroup = PED::CREATE_GROUP(0);
        Entity mine = PED::GET_PED_GROUP_INDEX(PLAYER::PLAYER_PED_ID());
        if (g_vnGroup.valid() && g_vnGroup != mine && PED::DOES_GROUP_EXIST(g_vnGroup)) PED::SET_PED_AS_GROUP_MEMBER(p, g_vnGroup);
    }
    if (Companion* c = findComp(p)) { c->inGroup = false; c->groupAt = nowMs(); }
    // (2.0.56) a line in the log if the game still has them in your group afterwards (once a minute at most)
    static uint64_t saidAt;
    Entity mine2 = PED::GET_PED_GROUP_INDEX(PLAYER::PLAYER_PED_ID());
    if (mine2.valid() && nativeOk(N_IS_GROUP_MEMBER) && PED::IS_PED_GROUP_MEMBER(p, mine2, FALSE) && nowMs() - saidAt > 60000) {
        saidAt = nowMs();
        logLine("ViceNet: a companion is still in your ped group after being taken out of it");
    }
}
void joinGroup(const Entity& p, const Entity& group) {
    (void)group;
    if (!ENTITY::DOES_ENTITY_EXIST(p)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    bool together = veh.valid() && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE) &&
                    PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(p, FALSE) == veh;
    if (together || boardingCarOf(p)) return;  // riding together: joinGroupNow keeps them in your group
    Companion* c = findComp(p);
    // out of your group: at once after sharing a car, otherwise re-asserted every 10 s (cheap; nothing re-tasked)
    if (c && !c->inGroup && c->groupAt && nowMs() - c->groupAt < 10000) return;
    leaveGroup(p);
}

// (2.0.54) an emote (scenario) that was just started is left alone for its length: the conversation package's
// face-turning / stand-still and the companions' follow task re-tasked the ped within a second or two, so the
// emote never showed (the vision check saw them "standing still")
struct EmoteHold { Entity ped; uint64_t until = 0; };
EmoteHold g_emoteHold[16];
void emoteHoldSet(const Entity& p, uint64_t ms) {
    EmoteHold* slot = nullptr;
    for (auto& e : g_emoteHold) if (e.ped == p) slot = &e;
    if (!slot) for (auto& e : g_emoteHold) if (!e.ped.valid() || nowMs() > e.until) { slot = &e; break; }
    if (!slot) slot = &g_emoteHold[0];
    slot->ped = p; slot->until = nowMs() + ms;
}
bool emoting(const Entity& p) {
    for (auto& e : g_emoteHold) if (e.ped == p && nowMs() < e.until) return true;
    return false;
}
void emoteHoldClear(const Entity& p) { for (auto& e : g_emoteHold) if (e.ped == p) e = EmoteHold{}; }
// (2.0.48) a companion you're getting into a car with (or sharing one with) is in your ped group, whatever the
// 4-minute limit above says: to the game, getting into a car a stranger drives is a carjack (they bail out or
// throw you out), while riding with a member of your group is a passenger ride. 2.0.35 took companions out of the
// group beyond 45 m and 2.0.47 held back re-adding them - which turned "get in as the passenger" into a jack.
void joinGroupNow(const Entity& p) {
    Companion* c = findComp(p);
    if (!c || !ENTITY::DOES_ENTITY_EXIST(p)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    Entity group = PED::GET_PED_GROUP_INDEX(me);
    if (!group.valid()) return;
    bool member = nativeOk(N_IS_GROUP_MEMBER) ? PED::IS_PED_GROUP_MEMBER(p, group, FALSE) != FALSE : c->inGroup;
    if (member) return;
    PED::SET_PED_AS_GROUP_MEMBER(p, group);
    PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(p, group, FALSE);
    c->groupAt = nowMs(); c->inGroup = true;
}

// A bodyguard is one of yours: Kerosene's enlist() (MIT) - kept alive, no law role, your relationship group,
// shielded from your side, in your ped group (no teleport-to-leader pop), events blocked, fights to the end.
void makeGuard(const Entity& p, const Entity& me) {
    ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
    // (2.0.6) no "no law role" any more: a bodyguard is part of the law system like your partner, so when you're
    // wanted the police go after them too. They join your partner's relationship group (Lucia's / Jason's) when
    // it's known, else yours.
    uint32_t prel = partnerRelNow(me);
    uint32_t side = prel ? prel : PED::GET_PED_RELATIONSHIP_GROUP_HASH(me);
    if (side) {
        PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, side);
        PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, side);
        // (2.1.39) your shots don't hurt them: the shield is against your own group (the partner's group when
        // they're in it, as before, would leave your bullets hurting them)
        uint32_t mine = PED::GET_PED_RELATIONSHIP_GROUP_HASH(me);
        ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, FALSE, mine ? mine : side);
    }
    Entity group = PED::GET_PED_GROUP_INDEX(me);
    if (group.valid()) {
        joinGroup(p, group);
    }
    PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
    PED::SET_PED_KEEP_TASK(p, TRUE);
    PED::SET_PED_ACCURACY(p, 60);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, TRUE);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_NO_FLEE_FROM_COMBAT, TRUE);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FLEE, FALSE);
}

// (2.1.39) the bodyguards you have now into the partner's group (not with the experimental "your relationship
// group" setting, which puts them in yours)
void guardsToPartnerRel() {
    extern bool g_expRel;
    Entity me = PLAYER::PLAYER_PED_ID();
    uint32_t prel = partnerRelNow(me);
    if (!prel || g_expRel) return;
    for (auto& c : g_comp) {
        if (!c.ped.valid() || !c.guard || !ENTITY::DOES_ENTITY_EXIST(c.ped)) continue;
        PED::SET_PED_RELATIONSHIP_GROUP_HASH(c.ped, prel);
        PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(c.ped, prel);
    }
}

// (2.1.28 experimental) a companion in the player's own relationship group while they're yours; releaseComp puts
// their own back (origGroup / origHome were kept when they joined)
void applyPlayerRel(const Entity& p, const Entity& me);

bool addComp(const Entity& p, bool guard) {
    Companion* c = findComp(p);
    if (!c) for (auto& x : g_comp) if (!x.ped.valid()) { c = &x; break; }
    if (!c) return false;
    if (!c->ped.valid()) {
        c->ped = p;
        c->origGroup = PED::GET_PED_RELATIONSHIP_GROUP_HASH(p);
        c->origHome = PED::GET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p);
    }
    c->guard = c->guard || guard;
    return true;
}

// (2.1.9) no infighting: a companion of yours is never set on you or on another of your companions (whatever
// asked: an action, a brawl, fighting "alongside" with the wrong target)
bool noInfighting(const Entity& p, const Entity& t) {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!findComp(p) || !t.valid()) return false;
    if (t == me || findComp(t)) { logLine("ViceNet: a companion was told to fight you or another companion: ignored"); return true; }
    return false;
}

void applyPlayerRel(const Entity& p, const Entity& me) {
    extern bool g_expRel;
    Companion* c = findComp(p);
    if (!g_expRel || !c || !nativeOk(N_GROUP_HASH)) return;
    uint32_t side = PED::GET_PED_RELATIONSHIP_GROUP_HASH(me);
    if (!side) return;
    PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, side);
    PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, side);
    ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, FALSE, side);
    c->relSet = true;
}

// (2.1.51) a companion moved by ViceNet (Teleport All, a warp to you): whatever pinned them to where they were
// is dropped, so they don't run back there. Their fight area (the defensive sphere around where you were) and
// their old fight target go; the next tick sets them up around you again.
void compWarpReset(const Entity& p) {
    Companion* c = findComp(p);
    if (!c) return;
    if (c->defArea && ENTITY::DOES_ENTITY_EXIST(p) && nativeOk(N_REMOVE_DEFAREA)) PED::REMOVE_PED_DEFENSIVE_AREA(p, FALSE);
    c->defArea = false;
    c->foe = Entity{};
    c->fightAt = 0;
}

void bagLeave(const Entity& p);  // baghandover.h: the player's bag on their back is kept
void releaseComp(const Entity& p) {
    Companion* c = findComp(p);
    if (!c) return;
    if (c->defArea && ENTITY::DOES_ENTITY_EXIST(p) && nativeOk(N_REMOVE_DEFAREA)) PED::REMOVE_PED_DEFENSIVE_AREA(p, FALSE);  // (2.1.39)
    c->defArea = false;
    if (ENTITY::DOES_ENTITY_EXIST(p) && c->relSet) {  // (2.1.28) their own relationship group back
        Entity me = PLAYER::PLAYER_PED_ID();
        uint32_t side = nativeOk(N_GROUP_HASH) ? PED::GET_PED_RELATIONSHIP_GROUP_HASH(me) : 0;
        if (side) ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, TRUE, side);
        if (c->origGroup) PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, c->origGroup);
        if (c->origHome) PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, c->origHome);
        c->relSet = false;
    }
    if (ENTITY::DOES_ENTITY_EXIST(p)) {
        if (c->boat.valid() && ENTITY::IS_ENTITY_ATTACHED(p)) ENTITY::DETACH_ENTITY(p, TRUE, TRUE);  // (2.1.21)
        PED::REMOVE_PED_FROM_GROUP(p);
        if (c->guard) {
            PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, FALSE);
            PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
            if (c->origGroup) PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, c->origGroup);
            if (c->origHome) PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, c->origHome);
        }
        PED::SET_PED_KEEP_TASK(p, FALSE);
        // (2.2.28) riding in your car: they stay in their seat (a wander task pulled Rosario out of the car the
        // moment she quit, with you at the wheel); ViceNet lets them out once you stop or get out
        Entity meV = PED::GET_VEHICLE_PED_IS_USING(PLAYER::PLAYER_PED_ID(), FALSE);
        bool ridingWithMe = meV.valid() && PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(p, FALSE) == meV;
        if (!PED::IS_PED_DEAD_OR_DYING(p, TRUE)) bagLeave(p);  // (PR #103) the bag they carry for you is kept
        if (!ridingWithMe) {
            TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
            TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
            Entity q = p;
            ENTITY::SET_PED_AS_NO_LONGER_NEEDED(reinterpret_cast<Any>(&q));
        }
    }
    *c = Companion{};
}

// Every 2 s: drop the dead and gone, re-assert a guard (game scripts reset peds), keep everyone close,
// and get them into your vehicle.
// (2.0.69) natives for getting around, crouching and cover. TASK_NAV_TO_ENTITY / TASK_NAV_TO_COORD / TASK_CROUCH:
// arguments from VIper's command table (build 1.0.2.1). TASK_CLIMB (climb or vault whatever is in front of the
// ped), IS_PED_CLIMBING and IS_PED_GOING_INTO_COVER: from the game's native list (the game says if they exist).
constexpr uint64_t N_NAV_TO_ENTITY = 0x42DF04CF8F2D2B40ull;  // (ped, target, f32 moveBlendRatio, i32)
constexpr uint64_t N_NAV_TO_COORD = 0xE2890029CD45BC3Aull;   // (ped, Vec3, f32 moveBlendRatio)
constexpr uint64_t N_TASK_CROUCH = 0x679453DC5EB4A040ull;    // (ped, i32 ms)
constexpr uint64_t N_TASK_CLIMB = 0xBCAEED0E7626033Dull;     // (ped, bool)
constexpr uint64_t N_IS_CLIMBING = 0xB74019DCAC1734B0ull;    // (ped) -> bool
constexpr uint64_t N_GOING_COVER = 0xC81A652A609A243Aull;    // (ped) -> int
constexpr uint64_t N_AIM_COVER = 0x95CCFF1AC6674ED8ull;      // (ped) -> int
extern bool g_sneaking;
int g_crouchMoveOK = -1;  // (2.2.31) does a companion keep the crouch while following? -1 not tried yet
uint64_t g_coverAt; float g_coverX, g_coverY;  // the player went into cover there
bool g_compFight = true;  // (2.0.72) every companion joins your fights (FORM's 4th field)
// (2.1.39) combat positioning (FORM fields 10-12): in a fight companions keep to your side: the game's defensive
// area, a sphere of g_cnAdv around you (g_cnStop is no longer used)
bool g_combatNav = true;
float g_cnAdv = 10.f, g_cnStop = 4.f;
float segDist(const Vector3& q, const Vector3& a, const Vector3& b) {
    float dx = b.x - a.x, dy = b.y - a.y, dz = b.z - a.z;
    float l2 = dx * dx + dy * dy + dz * dz;
    float t = l2 > 0.f ? ((q.x - a.x) * dx + (q.y - a.y) * dy + (q.z - a.z) * dz) / l2 : 0.f;
    if (t < 0.f) t = 0.f; else if (t > 1.f) t = 1.f;
    Vector3 p = a; p.x += dx * t; p.y += dy * t; p.z += dz * t;
    return dist3(q, p);
}
// (2.1.38) nobody of yours on the line of fire: you and the other companions at least 1.5 m from it
bool fireLineClear(const Vector3& from, const Vector3& to, const Entity& me, const Entity& self) {
    Vector3 mp = ENTITY::GET_ENTITY_COORDS(me, FALSE); mp.z += 0.4f;
    if (segDist(mp, from, to) < 1.5f) return false;
    for (auto& k : g_comp) {
        if (!k.ped.valid() || k.ped == self || !ENTITY::DOES_ENTITY_EXIST(k.ped)) continue;
        Vector3 kp = ENTITY::GET_ENTITY_COORDS(k.ped, FALSE); kp.z += 0.4f;
        if (segDist(kp, from, to) < 1.5f) return false;
    }
    return true;
}
void combatSetup(Companion& c) {
    if (!g_combatNav) return;
    if (nativeOk(N_COMBAT_MOVE)) PED::SET_PED_COMBAT_MOVEMENT(c.ped, 1);  // defensive: takes and holds cover
    if (nativeOk(N_COMBAT_RANGE)) PED::SET_PED_COMBAT_RANGE(c.ped, 1);
}
bool g_carShoot = true;   // (2.1.28) ... and from your car: passengers shoot out of it (FORM's 8th field)
bool g_expRel = false;    // (2.1.28 experimental) companions join the player's relationship group (FORM's 9th field)
constexpr uint64_t N_DRIVE_BY = 0xD88C5E8ED0750F17ull;  // TASK_DRIVE_BY (ped, targetPed, targetVeh, Vec3, f32 dist, i32 accuracy, BOOL underDriving, Hash firing): 12 cells
// driveBy: p shoots out of the vehicle they sit in at t. The two trailing cells the game reads are passed as 0.
void driveBy(const Entity& p, const Entity& t) {
    if (!nativeOk(N_DRIVE_BY) || !t.valid()) return;
    vh::invoke<void>(N_DRIVE_BY, p, t, Entity{}, v3(0.f, 0.f, 0.f), 80.f, 55, TRUE, 0xD31265F2u /* FIRING_PATTERN_BURST_FIRE_DRIVEBY */, 0, 0);
    PED::SET_PED_KEEP_TASK(p, TRUE);
}
bool g_keepSeat = true;   // (2.0.72) keep you in your passenger seat if you lose the struggle for the wheel (5th field)
bool locoBusy(const Entity& p);  // (2.2.26) the locomotion controller (below)
float g_warpDist = 75.f;  // (2.0.75) a companion further than this (m) is brought to you (FORM's 6th field; 0 = never)
// (2.2.26) you riding a lift: going up or down faster than 0.5 m/s with almost no movement across, on foot, not
// falling, ragdolling or on a ladder. Companions who got in with you sometimes died on the way: something moved
// them during the ride (a follow order, a step toward their spot), and they fell down the shaft. While it lasts and
// for 4 s after, companions within 4 m across of you stand still and can't be hurt; when it stops, anyone of them
// left more than 3 m above or below you is put beside you.
float g_liftZ = 0.f, g_liftX = 0.f, g_liftY = 0.f; uint64_t g_liftAt = 0, g_liftUntil = 0; bool g_liftOn = false;
bool liftRiding(uint64_t now) { return g_liftOn && now < g_liftUntil; }
// (2.0.75) where you've been: a spot every 2 m you move (on foot or in a car), the last 48. A companion who has
// fallen too far behind is put on one of these: ground you actually walked or drove over, behind you.
// (2.1.7) a crumb also when you go up or down 1.5 m without moving across (a ladder, a lift, stairs on the spot),
// numbered (seq) so a companion can walk your path crumb by crumb: through the door you took, to the ladder you
// climbed
// (2.1.58) "climb": a crumb dropped going up or down on the spot (on a ladder): a step of your path, but no
// ground to stand on, so nobody is ever put there
struct Trail { float x, y, z; uint32_t seq; bool climb; };
Trail g_trail[48]; int g_trailN = 0, g_trailHead = 0; uint32_t g_trailSeq = 0;
void trailAdd(const Vector3& p) {
    bool climb = false;
    if (g_trailN) {
        const Trail& l = g_trail[(g_trailHead + 47) % 48];
        float dz = l.z - p.z; if (dz < 0) dz = -dz;
        float h2 = (l.x - p.x) * (l.x - p.x) + (l.y - p.y) * (l.y - p.y);
        if (h2 < 4.f && dz < 1.5f) return;
        climb = h2 < 4.f;  // up or down without going across
    }
    if (g_liftOn) climb = true;  // (2.2.35) laid while riding a lift: the shaft, no floor under it
    g_trail[g_trailHead] = Trail{p.x, p.y, p.z, ++g_trailSeq, climb};
    g_trailHead = (g_trailHead + 1) % 48;
    if (g_trailN < 48) ++g_trailN;
}
// the crumb numbered seq (false: gone from the ring, or not laid yet)
bool trailAt(uint32_t seq, Trail& out) {
    if (!g_trailN || seq == 0 || seq > g_trailSeq || g_trailSeq - seq >= uint32_t(g_trailN)) return false;
    out = g_trail[(g_trailHead + 48 - int(g_trailSeq - seq) - 1) % 48];
    return out.seq == seq;
}
// the crumb a companion at p should start retracing from: the closest one within 14 m (same level, roughly),
// the newer one on a tie; 0 when none
uint32_t trailNearest(const Vector3& p) {
    uint32_t best = 0; float bd = 14.f * 14.f;
    for (int k = 0; k < g_trailN; ++k) {
        const Trail& c = g_trail[k];
        float dz = c.z - p.z; if (dz < 0) dz = -dz;
        if (dz > 3.f) continue;
        float d2 = (c.x - p.x) * (c.x - p.x) + (c.y - p.y) * (c.y - p.y);
        if (d2 < bd || (d2 == bd && c.seq > best)) { bd = d2; best = c.seq; }
    }
    return best;
}
// (2.1.74) how far it is along your path from crumb seq to your newest crumb (-1: not in the ring)
float trailLeft(uint32_t seq) {
    Trail a, b;
    if (!trailAt(seq, a)) return -1.f;
    float len = 0.f;
    for (uint32_t s = seq + 1; s <= g_trailSeq; ++s) {
        if (!trailAt(s, b)) break;
        float dx = b.x - a.x, dy = b.y - a.y, dz = b.z - a.z;
        len += __builtin_sqrtf(dx * dx + dy * dy + dz * dz);
        a = b;
    }
    return len;
}
// (2.1.74) the crumb to retrace your path from, for a companion at p who is d from you: the one within 14 m (same
// level, roughly) with the shortest way to you (to the crumb, then along your path), and only when that way is no
// more than about twice the straight distance (+15 m). The closest crumb alone could be an old one: after you turned
// back past them, they walked your whole old path away from you first ("walking the wrong way").
uint32_t trailRouteStart(const Vector3& p, float d) {
    uint32_t best = 0; float bc = 1e9f;
    for (int k = 0; k < g_trailN; ++k) {
        const Trail& c = g_trail[k];
        float dz = c.z - p.z; if (dz < 0) dz = -dz;
        if (dz > 3.f) continue;
        float d2 = (c.x - p.x) * (c.x - p.x) + (c.y - p.y) * (c.y - p.y);
        if (d2 > 14.f * 14.f) continue;
        float left = trailLeft(c.seq);
        if (left < 0.f) continue;
        float cost = __builtin_sqrtf(d2) + left;
        if (cost < bc) { bc = cost; best = c.seq; }
    }
    if (best && bc > 2.f * d + 15.f) return 0;  // the long way round: the route planner goes straight to you instead
    return best;
}
// the newest crumb at least 14 m from you (out of your way, usually out of view behind you), at most 45 m
// safeBehind (2.2.26): the game's safe spot for a person (GET_SAFE_COORD_FOR_PED, as PEDSAFE uses it) 8 m behind
// you, on your level. A companion left far behind was only brought to you onto your own path (trailBehind): with
// no crumbs 14-45 m behind you (you'd come by car, a taxi, a cutscene, or turned back), nobody was brought at all.
bool safeBehind(const Entity& me, const Vector3& mc, Vector3& out) {
    if (!nativeOk(0x75BE663549E37178ull)) return false;
    float hh = ENTITY::GET_ENTITY_HEADING(me);  // radians in this build (as everywhere here)
    Vector3 b = mc; b.x += fsin(hh) * 8.f; b.y -= fsin(hh + 1.5707963f) * 8.f;
    const int fls[3] = {4 | 8, 8, 0};
    for (int fl : fls) {
        alignas(16) float sp[4] = {0, 0, 0, 0};
        if (vh::invoke<bool>(0x75BE663549E37178ull, b, TRUE, reinterpret_cast<Any>(sp), fl) && (sp[0] != 0.f || sp[1] != 0.f)) {
            float dz = sp[2] - mc.z; if (dz < 0) dz = -dz;
            if (dz > 3.f) continue;
            out = v3(sp[0], sp[1], sp[2] + 0.1f);
            return true;
        }
    }
    return false;
}
bool trailBehind(const Vector3& me, Vector3& out) {
    for (int k = 1; k <= g_trailN; ++k) {
        const Trail& c = g_trail[(g_trailHead + 48 - k) % 48];
        float d2 = (c.x - me.x) * (c.x - me.x) + (c.y - me.y) * (c.y - me.y);
        if (d2 > 45.f * 45.f) break;
        float dz = c.z - me.z; if (dz < 0) dz = -dz;
        if (d2 >= 14.f * 14.f && !c.climb && dz <= 2.5f) { out = me; out.x = c.x; out.y = c.y; out.z = c.z; return true; }  // (2.2.35) your level only
    }
    return false;
}
// floorSpot (2.1.58): a spot on YOUR floor, 1.5-15 m from you, where you actually stood (so there's ground under
// it): the newest crumb within 1 m of your height, not one dropped on a ladder. Coming up after you onto a roof,
// a companion was put 2 m behind you (past the edge, over the drop) and fell.
bool floorSpot(const Vector3& me, Vector3& out) {
    for (int k = 1; k <= g_trailN; ++k) {
        const Trail& c = g_trail[(g_trailHead + 48 - k) % 48];
        float d2 = (c.x - me.x) * (c.x - me.x) + (c.y - me.y) * (c.y - me.y);
        float dz = c.z - me.z; if (dz < 0) dz = -dz;
        if (d2 > 15.f * 15.f) break;
        if (c.climb || dz > 1.f || d2 < 1.5f * 1.5f) continue;
        out = me; out.x = c.x; out.y = c.y; out.z = c.z; return true;
    }
    return false;
}
// landSafe (2.2.35): a companion is only ever put somewhere with ground under it, on your level. Your companions
// died on a rooftop bar: one stuck among the tables for 20 s was put "2 m behind you" (past the railing, over the
// drop) or on a crumb laid in the lift shaft, and fell. The spot must be within 2.5 m of your height (ref: whose
// level counts), and the game's own safe spot for a person there (GET_SAFE_COORD_FOR_PED, on its navmesh) must be
// within 2.5 m of it across and 1.5 m in height; that spot is used. No such spot: nobody is moved.
bool landSafe(const Vector3& ref, Vector3& to) {
    float dz = to.z - ref.z; if (dz < 0) dz = -dz;
    if (dz > 2.5f || !nativeOk(0x75BE663549E37178ull)) return false;
    const int fls[3] = {4 | 8, 8, 0};
    for (int fl : fls) {
        alignas(16) float sp[4] = {0, 0, 0, 0};
        if (!vh::invoke<bool>(0x75BE663549E37178ull, to, TRUE, reinterpret_cast<Any>(sp), fl) || (sp[0] == 0.f && sp[1] == 0.f)) continue;
        float h2 = (sp[0] - to.x) * (sp[0] - to.x) + (sp[1] - to.y) * (sp[1] - to.y);
        float vz = sp[2] - to.z; if (vz < 0) vz = -vz;
        if (h2 > 2.5f * 2.5f || vz > 1.5f) continue;
        to = v3(sp[0], sp[1], sp[2] + 0.15f);
        return true;
    }
    return false;
}
// (2.2.35) navSpotOK: a formation spot (world coordinates) is standable ground on your level: the game's safe
// ped coordinate for it lies within 0.9 m (a spot inside a parked car, a wall, a counter or a doorframe gets one
// further off, or none). Same native as landSafe; checked at most every 1.5 s per companion.
bool navSpotOK(const Vector3& ref, const Vector3& w) {
    if (!nativeOk(0x75BE663549E37178ull)) return true;  // can't tell: the formation as asked
    alignas(16) float sp[4] = {0, 0, 0, 0};
    if (!vh::invoke<bool>(0x75BE663549E37178ull, w, TRUE, reinterpret_cast<Any>(sp), 8) || (sp[0] == 0.f && sp[1] == 0.f)) return false;
    float h2 = (sp[0] - w.x) * (sp[0] - w.x) + (sp[1] - w.y) * (sp[1] - w.y);
    float vz = sp[2] - ref.z; if (vz < 0) vz = -vz;
    return h2 <= 0.9f * 0.9f && vz <= 1.8f;
}
inline bool atSpotNow(float toSpot, bool sep) { return toSpot < 1.6f && !sep; }
// nav modes (debug): what owns a companion's feet right now
enum : uint8_t { NM_FORM = 0, NM_ROUTE, NM_TRAIL, NM_SINGLE, NM_RECOVER, NM_ARRIVED, NM_WAIT, NM_LIFT };
const char* navModeName(uint8_t m) {
    static const char* const k[] = {"FormationFollow", "NativeRouteFollow", "BreadcrumbRoute", "NarrowPassage", "Recovering", "Arrived", "Waiting", "Lift"};
    return m < 8 ? k[m] : "?";
}
// foeOfPlayer (2.0.72, wider in 2.0.74): who your companions take on. Within 60 m of you, alive, not one of yours:
//  - someone fighting you (the game's combat with you), or fighting one of your companions
//  - someone who hurt you and is still fighting
//  - the one you're shooting at (you aiming at them while shooting)
//  - danger: someone armed, hostile to you (the game's relationship: dislike / hate) and fighting or shooting
// Nearest to the companion first, after the ones fighting you.
// (2.1.31) knocked out / downed counts as out of the fight, not only dead or dying
// (2.1.84) and writhing on the ground, wounded (IS_PED_IN_WRITHE): companions stood over Lazaro Cruz for two
// minutes, guns on him, while he lay there groaning; a writhing foe is out of the fight for them now
bool foeDown(const Entity& f) {
    if (!f.valid() || !ENTITY::DOES_ENTITY_EXIST(f) || PED::IS_PED_DEAD_OR_DYING(f, TRUE)) return true;
    if (nativeOk(N_DEATH_STATE)) { int ds = vh::invoke<int>(N_DEATH_STATE, f); if (ds >= 4) return true; }
    if (nativeOk(N_WRITHE) && TASK::IS_PED_IN_WRITHE(f)) return true;
    return false;
}
// (2.1.46) the score of one possible foe for one companion (lower is better), or < 0 when they aren't one.
// Nearest first, all the way round (behind them counts the same as in front: this is ViceNet's own scan of the
// people around, not what the companion happens to be looking at). On top of the distance:
//  - shooting at / fighting THIS companion, within 20 m: 8 m better (whoever's on them right now comes first)
//  - already taken on by other companions: 6 m worse for each (they spread out instead of all shooting one man)
//  - running away, or 35 m+ off: only when there's nobody else
struct FoeCtx { Entity me, aim; Vector3 mc; bool wanted; };
FoeCtx foeCtx(const Entity& me, const Vector3& mc) {
    FoeCtx f; f.me = me; f.mc = mc;
    int pi = PLAYER::GET_PLAYER_INDEX();
    f.wanted = PLAYER::GET_PLAYER_WANTED_LEVEL(me) > 0;  // (2.1.8)
    if (PED::IS_PED_SHOOTING(me) && PLAYER::IS_PLAYER_FREE_AIMING(pi)) PLAYER::GET_ENTITY_PLAYER_IS_FREE_AIMING_AT(pi, reinterpret_cast<Any>(&f.aim));
    return f;
}
float foeScore(const FoeCtx& f, const Entity& e, const Vector3& from, const Entity& self) {
    const Entity& me = f.me;
    if (!e.valid() || e == me || !ENTITY::DOES_ENTITY_EXIST(e) || foeDown(e)) return -1.f;
    // (2.1.31) people ViceNet spawned or keeps (IntelEngine attackers and their crews, visitors, persistent
    // people) count, but only when they're really fighting you or a companion (or you aim at / were hit by them).
    bool mine = isOurs(e);
    for (auto& k : g_comp) if (k.ped.valid() && k.ped == e) return -1.f;
    Vector3 ep = ENTITY::GET_ENTITY_COORDS(e, FALSE);
    if (dist3(ep, f.mc) > 60.f) return -1.f;
    float dself = dist3(ep, from);
    float rank = 2.f;  // lower wins
    bool onSelf = false;
    // (2.1.38) only people who are after you (or your companions) are targets: the game's "in combat with you"
    // first, then whoever fights this companion or another one, then the one you're shooting at or who hurt you
    // while fighting
    if (PED::IS_PED_IN_COMBAT(e, me)) rank = 0.f;
    if (self.valid() && PED::IS_PED_IN_COMBAT(e, self)) { onSelf = true; if (rank > 0.3f) rank = 0.3f; }
    if (rank > 0.5f) {
        bool fighting = PED::IS_PED_IN_COMBAT(e, Entity{}) != FALSE;
        for (auto& k : g_comp) if (rank > 0.5f && k.ped.valid() && PED::IS_PED_IN_COMBAT(e, k.ped)) rank = 0.5f;
        if (rank > 1.f && f.aim.valid() && f.aim == e) rank = 1.f;
        if (rank > 1.f && fighting && nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(me, e, TRUE, TRUE)) rank = 1.f;
        // (2.1.46) someone in a fight, armed, who hates you (the game's relationship) and is closing in (within
        // 25 m of you or this companion): before the game has them "in combat with you" they were ignored while
        // they walked right up
        if (rank > 0.7f && fighting && nativeOk(N_REL_BETWEEN) && WEAPON::IS_PED_ARMED(e, 7) &&
            (dself < 25.f || dist3(ep, f.mc) < 25.f) && !mine) {
            int r = int(PED::GET_RELATIONSHIP_BETWEEN_PEDS(e, me));
            if (r == 5) rank = 0.7f;
        }
        // (2.1.8) you're wanted: an armed cop near you is after you (searching, drawing down, closing in)
        if (rank > 0.8f && f.wanted && nativeOk(N_GROUP_HASH) && WEAPON::IS_PED_ARMED(e, 7)) {
            uint32_t g = uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(e));
            if (g == 0xA49E591Cu || g == joaat("REL_PLAYER_COP")) rank = 0.8f;
        }
        if (rank > 1.9f) return -1.f;
        if (mine && rank > 1.f) return -1.f;
    }
    float sc = dself + rank * 4.f;
    if (onSelf && dself < 20.f) sc -= 8.f;
    // (2.1.88) how dangerous they are, not only how near: shooting right now 10 m better, holding a gun 4 m better,
    // nothing in their hands (fists) 8 m worse
    if (PED::IS_PED_SHOOTING(e)) sc -= 10.f;
    if (WEAPON::IS_PED_ARMED(e, 4)) sc -= 4.f;          // 4: guns
    else if (!WEAPON::IS_PED_ARMED(e, 7)) sc += 8.f;   // 7: any weapon at all; none
    // and far off counts more: past 20 m every metre counts double
    if (dself > 20.f) sc += dself - 20.f;
    int others = 0;
    for (auto& k : g_comp) if (k.ped.valid() && k.ped != self && k.foe.valid() && k.foe == e) ++others;
    sc += 6.f * float(others);
    if (dself > 35.f || PED::IS_PED_FLEEING(e)) sc += 500.f;
    return sc < 0.f ? 0.f : sc;
}
Entity foeOfPlayer(const Entity& me, const Vector3& mc, const Vector3& from, const Entity& self) {
    FoeCtx f = foeCtx(me, mc);
    // (2.1.88) the best 3 by score, then: one this companion can't see (a wall, a car between them) 12 m worse, so
    // they take the one they can actually shoot
    Entity top[3]; float ts[3] = {1e9f, 1e9f, 1e9f};
    for (int i = 0; i < g_pedCount; ++i) {
        float d = foeScore(f, g_peds[i], from, self);
        if (d < 0.f) continue;
        for (int k = 0; k < 3; ++k) {
            if (d < ts[k]) {
                for (int m = 2; m > k; --m) { ts[m] = ts[m - 1]; top[m] = top[m - 1]; }
                ts[k] = d; top[k] = g_peds[i];
                break;
            }
        }
    }
    Entity best; float bd = 1e9f;
    for (int k = 0; k < 3; ++k) {
        if (!top[k].valid()) continue;
        float d = ts[k];
        if (self.valid() && nativeOk(N_LOS_ENTITY) && !ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(self, top[k], 17, FALSE)) d += 12.f;
        if (d < bd) { bd = d; best = top[k]; }
    }
    return best;
}
int freeSeatN(const Entity& veh, int n);
int freeSeatCount(const Entity& veh);  // (2.1.85)
bool scriptRide(const Entity& veh);
// (2.1) which free seat a companion takes: their place among the companions NOT yet in that vehicle (lowest slot
// first), so the free seats fill in order - front passenger, rear left, rear right, then any others - with no gaps.
// It used to be their slot among all companions: one already seated shifted everyone after them one seat on, and
// the rear left stayed empty while someone ended up clinging to the side of the car.
int boardRank(const Entity& veh, int slot) {
    int r = 0;
    for (int i = 0; i < slot && i < 8; ++i) {
        Entity q = g_comp[i].ped;
        if (!q.valid() || !ENTITY::DOES_ENTITY_EXIST(q) || PED::IS_PED_DEAD_OR_DYING(q, TRUE)) continue;
        if (PED::IS_PED_IN_ANY_VEHICLE(q, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(q, FALSE) == veh) continue;
        // (2.1.85) someone who isn't getting in (held by another action, like the other car after you; told to
        // wait; stepped out or off on their own for a bit) doesn't keep a seat from the ones behind them
        const Companion& qc = g_comp[i];
        uint64_t tn = nowMs();
        if (qc.ofCar || qc.waiting || (qc.busyUntil && tn < qc.busyUntil) || (qc.outUntil && tn < qc.outUntil) || (qc.freeUntil && tn < qc.freeUntil)) continue;
        ++r;
    }
    return r;
}
constexpr uint64_t N_VEH_CLASS_E = 0xB9A1D69F41F0839Eull;  // GET_VEHICLE_CLASS (also N_VEH_CLASS, defined further down)
// (2.1.20) Companions never fight you or each other, whatever started it (a stray shot of yours, a hit, the
// game's own threat reactions). Every frame: a companion in combat with you or another companion drops it at
// once, doesn't react for 2 s (so the combat AI can't pull them straight back), and is then put on whoever is
// really after you by maintainComps, or goes back to following.
// (2.1.47) a companion never hurts you: you stood right next to one in a fight, they hit you with their gun and
// it killed you. Every frame:
//  - a companion within 3 m of you in a fight: you can't be damaged by their relationship group for that moment
//    (the game's own SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP), taken off again once nobody is that close
//  - damage from a companion that still got through (a stray shot): your health goes back to what it was a frame
//    before, and the game forgets who hit you
constexpr uint64_t N_CLEAR_LAST_DMG = 0xB23102F044E65382ull;  // CLEAR_ENTITY_LAST_DAMAGE_ENTITY (entity)
uint32_t g_ffGroups[8]; int g_ffN;
int g_ffLastHp;
// (2.1.60) Employees (ViceNet's hire system): on your side like companions without following you. While one is
// registered (STAFF): kept, in your partner's relationship group (yours if none), your shots don't hurt them, a hit
// from them on you is undone, they join a fight you're in within 60 m, and at work they keep to their workplace
// (the game's wander-in-area there, back to it when they stray), holding their gun out when told to.
struct Staff { Entity ped; Vector3 work; float radius; int mode; bool armed; uint32_t origGroup; uint64_t next, wanderAt, idleFor; int lastHp, step; uint64_t spotSince = 0, spotFor = 0, busySince = 0; };
Staff g_staff[32];
uint32_t kissRand(uint32_t n);
bool staffHitPlayer(const Entity& me) {
    bool hit = false;
    for (auto& f : g_staff) {
        if (!f.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(f.ped)) continue;
        if (nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(me, f.ped, TRUE, TRUE)) hit = true;
    }
    return hit;
}
Staff* findStaff(const Entity& p) { for (auto& f : g_staff) if (f.ped.valid() && f.ped == p) return &f; return nullptr; }
void staffSide(const Entity& p, const Entity& me, bool on, uint32_t orig) {
    if (!nativeOk(N_GROUP_HASH)) return;
    uint32_t prel = partnerRelNow(me);
    uint32_t mine = PED::GET_PED_RELATIONSHIP_GROUP_HASH(me);
    uint32_t side = prel ? prel : mine;
    if (on && side) {
        PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, side);
        PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, side);
        ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, FALSE, mine ? mine : side);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FLEE, FALSE);
        // (2.2.6) in a fight they move: take cover, advance and flank (they stood on the spot and shot)
        PED::SET_PED_COMBAT_ATTRIBUTES(p, 0, TRUE);  // can use cover
        if (nativeOk(N_COMBAT_MOVE)) PED::SET_PED_COMBAT_MOVEMENT(p, 2);  // offensive: moves up on the enemy
        if (nativeOk(N_COMBAT_RANGE)) PED::SET_PED_COMBAT_RANGE(p, 1);    // medium range
    } else if (!on) {
        if (mine) ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, TRUE, mine ? mine : side);
        if (orig) { PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, orig); PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, orig); }
    }
}
void staffTick() {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid()) return;
    uint64_t now = nowMs();
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    bool fight = PED::IS_PED_IN_COMBAT(me, Entity{}) != FALSE;
    for (auto& f : g_staff) {
        if (!f.ped.valid()) continue;
        if (now < f.next) continue;
        f.next = now + 1000;
        if (goneEnt(f.ped) || !ENTITY::DOES_ENTITY_EXIST(f.ped)) { f = Staff{}; continue; }
        if (PED::IS_PED_DEAD_OR_DYING(f.ped, TRUE) || findComp(f.ped)) continue;  // a companion now: the companion code runs them
        // your shots never hurt them: health put back
        int hp = ENTITY::GET_ENTITY_HEALTH(f.ped);
        if (nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(f.ped, me, TRUE, TRUE)) {
            if (f.lastHp > 0 && hp < f.lastHp && nativeOk(N_SET_HEALTH)) { vh::invoke<void>(N_SET_HEALTH, f.ped, f.lastHp, Entity{}, FALSE, FALSE); hp = f.lastHp; }
            if (nativeOk(N_CLEAR_LAST_DMG)) vh::invoke<void>(N_CLEAR_LAST_DMG, f.ped);
        }
        // (2.2.29) your crew never fights itself: an employee in a fight with another employee or one of your
        // companions is taken out of it, and a hit from one of them is undone (health back, the game forgets who)
        {
            bool fixed = false;
            auto crewMate = [&](const Entity& o) {
                if (!o.valid() || o == f.ped || !ENTITY::DOES_ENTITY_EXIST(o)) return;
                if (nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(f.ped, o, TRUE, TRUE)) {
                    if (f.lastHp > 0 && hp < f.lastHp && nativeOk(N_SET_HEALTH)) { vh::invoke<void>(N_SET_HEALTH, f.ped, f.lastHp, Entity{}, FALSE, FALSE); hp = f.lastHp; }
                    if (nativeOk(N_CLEAR_LAST_DMG)) vh::invoke<void>(N_CLEAR_LAST_DMG, f.ped);
                }
                if (nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(o, f.ped, TRUE, TRUE) && nativeOk(N_CLEAR_LAST_DMG))
                    vh::invoke<void>(N_CLEAR_LAST_DMG, o);
                if (PED::IS_PED_IN_COMBAT(f.ped, o)) { TASK::CLEAR_PED_TASKS(f.ped, TRUE, FALSE); fixed = true; }
                if (PED::IS_PED_IN_COMBAT(o, f.ped)) TASK::CLEAR_PED_TASKS(o, TRUE, FALSE);
            };
            for (auto& g : g_staff) if (g.ped.valid() && g.ped != f.ped) crewMate(g.ped);
            for (auto& c : g_comp) if (c.ped.valid()) crewMate(c.ped);
            if (fixed) { f.lastHp = hp; continue; }
        }
        f.lastHp = hp;
        Vector3 pc = ENTITY::GET_ENTITY_COORDS(f.ped, FALSE);
        bool inVeh = PED::IS_PED_IN_ANY_VEHICLE(f.ped, FALSE, FALSE, FALSE) != FALSE;
        bool busy = PED::IS_PED_IN_COMBAT(f.ped, Entity{}) != FALSE;
        // your fight, near them: they join it
        if (fight && !busy && !inVeh && dist3(pc, mc) < 60.f && nativeOk(N_HATED_TARGETS)) {
            TASK::TASK_COMBAT_HATED_TARGETS(f.ped, mc, 60.f, 0, 0, 0, 0, 0.f);
            continue;
        }
        // (2.2.6) the game left them in its combat task after a fight that's over (you're not fighting, and they
        // stand still: not moving, shooting or swinging): after 15 s of that they're taken out of it. They used to stand frozen for good.
        if (busy && !fight && !inVeh) {
            if (!f.busySince) f.busySince = now;
            // really fighting: moving, shooting, in a fist fight or knocked about. Frozen on the spot isn't.
            bool active = ENTITY::GET_ENTITY_SPEED(f.ped) > 0.4f || PED::IS_PED_SHOOTING(f.ped) || (nativeOk(0xE152AEA6B1DF64D3ull) && PED::IS_PED_IN_MELEE_COMBAT(f.ped)) || PED::IS_PED_RAGDOLL(f.ped);
            if (active) f.busySince = now;
            if (now - f.busySince > 15000) {
                if (nativeOk(0x834CDF67555CB075ull)) TASK::CLEAR_PED_TASKS_IMMEDIATELY(f.ped, FALSE, FALSE);
                else TASK::CLEAR_PED_TASKS(f.ped, FALSE, FALSE);
                f.busySince = 0; f.wanderAt = 0; f.idleFor = 0;
                continue;
            }
        } else f.busySince = 0;
        if (busy) continue;
        if (f.armed && nativeOk(N_SET_CUR_WEAPON)) {
            uint32_t g = gunOf(f.ped);
            if (g) vh::invoke<void>(N_SET_CUR_WEAPON, f.ped, g, TRUE, 0, FALSE, FALSE, 4);
        }
        if (f.mode != 1 || inVeh) continue;  // 1 = at work; otherwise ViceNet.exe sends them where they go
        float d = dist3(pc, f.work);
        // (2.2.4) at one of the activity spots around the workplace (up to 45 m off): left there
        float area = (f.radius < 40.f ? 40.f : f.radius) + 8.f;  // where they may go about at work
        bool atSpot = d < area && nativeOk(N_USING_SCENARIO) && PED::IS_PED_USING_ANY_SCENARIO(f.ped, FALSE);
        // (2.2.6) a spot is theirs for a while (1 to 3 minutes), then they get up and go to another one: they
        // used to stay at the first spot for good. You right next to them (talking) keeps them there.
        if (atSpot) {
            if (!f.spotSince) { f.spotSince = now; f.spotFor = 60000 + (uint64_t)kissRand(120000); }
            if (now - f.spotSince < f.spotFor || dist3(pc, mc) < 6.f) { f.wanderAt = now; f.idleFor = 4000; continue; }
            TASK::CLEAR_PED_TASKS(f.ped, FALSE, FALSE);  // up and on to the next one
            f.spotSince = 0; f.wanderAt = now; f.idleFor = 3000;
            continue;
        }
        f.spotSince = 0;
        if (d > area) {
            if (now - f.wanderAt > 15000) {
                f.wanderAt = now;
                if (nativeOk(N_NAV_TO_COORD)) { vh::invoke<void>(N_NAV_TO_COORD, f.ped, f.work, 1.2f); PED::SET_PED_KEEP_TASK(f.ped, TRUE); }
                else if (nativeOk(N_GO_ANY_MEANS)) TASK::TASK_GO_TO_COORD_ANY_MEANS(f.ped, f.work, 1.2f, Entity{}, FALSE, 786603u, -1.f);
            }
        } else {
            // (2.1.62) settled at work: the game's own activity spots around the workplace first (a bench, a wall to
            // lean on, a smoke, a drink), with stretches on the phone and a short walk around in between. Someone
            // already in one is left to it: never walked off every minute.
            // emoting, or you right next to them (talking): left be (in a spot is handled above)
            if (emoting(f.ped) || dist3(pc, mc) < 6.f) { f.wanderAt = now; f.idleFor = 20000; continue; }
            if (now - f.wanderAt < f.idleFor) continue;
            f.wanderAt = now;
            // (2.2.4) the activity spots are looked for well around the workplace (40 m at least, not just its 15 m
            // radius, where there often was none: they walked round and round the spot you set), tried from their
            // own position too, and the walk around comes once in six steps, in a small circle
            float far = f.radius < 40.f ? 40.f : f.radius;
            // (2.2.6) each try is from a different random point around the workplace, so it's a different spot each
            // time (a seat, a wall, a smoke, a drink), not the same nearest one again
            static const float dirs[8][2] = {{1.f, 0.f}, {0.707f, 0.707f}, {0.f, 1.f}, {-0.707f, 0.707f}, {-1.f, 0.f}, {-0.707f, -0.707f}, {0.f, -1.f}, {0.707f, -0.707f}};
            uint32_t di = kissRand(8);
            float rr = 6.f + (float)kissRand(1000) / 1000.f * (far - 6.f);
            Vector3 rp = f.work; rp.x += rr * dirs[di][0]; rp.y += rr * dirs[di][1];
            // (2.2.29) the phone is one step in twenty now (it was one in six, the fallback everyone saw); the
            // role's own activities come from ViceNet.exe (an occupation scenario in place, a free spot it has seen
            // used at this workplace), and this loop fills the time between with the game's own spots and walks
            switch (f.step++ % 20) {
            case 4: case 14:
                TASK::TASK_WANDER_IN_AREA(f.ped, rp, 10.f, 4.f, 8.f, FALSE);
                PED::SET_PED_KEEP_TASK(f.ped, TRUE);
                f.idleFor = 20000;
                break;
            case 9:
                TASK::TASK_START_SCENARIO_IN_PLACE_HASH(f.ped, 0xA98783F1u, 20000, TRUE, 0, -1.0f, FALSE);  // stand_cellphone
                f.idleFor = 22000;
                break;
            case 1: case 11:
                if (nativeOk(N_NEAREST_SCENARIO)) { TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(f.ped, f.work, far, -1, FALSE, TRUE, FALSE, FALSE); PED::SET_PED_KEEP_TASK(f.ped, TRUE); }
                f.idleFor = 12000;
                break;
            default:
                if (nativeOk(N_NEAREST_SCENARIO)) { TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(f.ped, rp, 15.f, -1, FALSE, TRUE, FALSE, FALSE); PED::SET_PED_KEEP_TASK(f.ped, TRUE); }
                f.idleFor = 12000;  // none free there: the next try comes soon
            }
        }
    }
}

void friendlyFireTick(const Entity& me) {
    if (PED::IS_PED_DEAD_OR_DYING(me, TRUE)) { g_ffLastHp = 0; return; }
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    uint32_t want[8]; int wn = 0;
    int hp = ENTITY::GET_ENTITY_HEALTH(me);
    bool hitByComp = false;
    if (staffHitPlayer(me)) hitByComp = true;  // (2.1.60) your employees never hurt you either
    for (auto& c : g_comp) {
        if (!c.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        if (nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(me, c.ped, TRUE, TRUE)) hitByComp = true;
        if (!nativeOk(N_GROUP_HASH) || wn >= 8) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > 3.f || !PED::IS_PED_IN_COMBAT(c.ped, Entity{})) continue;
        uint32_t g = uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(c.ped));
        if (!g || g == 0xA49E591Cu) continue;  // never against the police group
        bool dup = false;
        for (int i = 0; i < wn; ++i) if (want[i] == g) dup = true;
        if (!dup) want[wn++] = g;
    }
    for (int i = 0; i < wn; ++i) {
        bool have = false;
        for (int k = 0; k < g_ffN; ++k) if (g_ffGroups[k] == want[i]) have = true;
        if (!have && g_ffN < 8) { ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(me, FALSE, want[i]); g_ffGroups[g_ffN++] = want[i]; }
    }
    for (int k = 0; k < g_ffN;) {
        bool keep = false;
        for (int i = 0; i < wn; ++i) if (want[i] == g_ffGroups[k]) keep = true;
        if (keep) { ++k; continue; }
        ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(me, TRUE, g_ffGroups[k]);
        g_ffGroups[k] = g_ffGroups[--g_ffN];
    }
    if (hitByComp) {
        if (g_ffLastHp > 0 && hp > 0 && hp < g_ffLastHp && nativeOk(N_SET_HEALTH)) {
            vh::invoke<void>(N_SET_HEALTH, me, g_ffLastHp, Entity{}, FALSE, FALSE);
            hp = g_ffLastHp;
            static uint64_t s_at;
            if (nowMs() - s_at > 10000) { s_at = nowMs(); logLine("ViceNet: a companion hit you: the damage was undone"); }
        }
        if (nativeOk(N_CLEAR_LAST_DMG)) vh::invoke<void>(N_CLEAR_LAST_DMG, me);
    }
    g_ffLastHp = hp;
}
void friendlyFireOff() {
    Entity me = PLAYER::PLAYER_PED_ID();
    for (int k = 0; k < g_ffN; ++k) if (me.valid()) ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(me, TRUE, g_ffGroups[k]);
    g_ffN = 0;
}
void infightTick() {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid()) return;
    uint64_t t = nowMs();
    friendlyFireTick(me);
    staffTick();  // (2.1.60)
    for (auto& c : g_comp) {
        if (!c.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        if (!PED::IS_PED_IN_COMBAT(c.ped, Entity{})) continue;
        bool bad = PED::IS_PED_IN_COMBAT(c.ped, me) != FALSE;
        for (auto& k : g_comp)
            if (!bad && k.ped.valid() && k.ped != c.ped && ENTITY::DOES_ENTITY_EXIST(k.ped) && PED::IS_PED_IN_COMBAT(c.ped, k.ped)) bad = true;
        if (!bad) continue;
        // (2.1.41) put straight onto someone who's really after you, so they keep fighting. Your log showed
        // companions doing well at first, then being stopped again and again ("turned on you … stopped") and
        // standing there: each stop left them out of the fight for 2 s, and the combat AI pulled them back the
        // same way. Only when nobody is after you are they stopped and held back as before.
        if (t < c.infAt) continue;
        c.infAt = t + 1500;
        Vector3 cpos = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
        Entity real = foeOfPlayer(me, ENTITY::GET_ENTITY_COORDS(me, FALSE), cpos, c.ped);
        if (real.valid() && real != me && !findComp(real)) {
            TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
            combatSetup(c);
            TASK::TASK_COMBAT_PED(c.ped, real, 0, 16, 0, 0);
            PED::SET_PED_KEEP_TASK(c.ped, TRUE);
            c.foe = real; c.foeAt = t; c.fightAt = t + 4000;
        } else {
            TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
            if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(c.ped, TRUE);
            if (c.breakUntil < t + 2000) c.breakUntil = t + 2000;
            c.foe = Entity{}; c.fightAt = t + 2000;
        }
        static uint64_t s_logAt;
        if (t - s_logAt > 3000) {
            s_logAt = t;
            logLine("ViceNet: a companion turned on you or another companion: stopped");
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("infight_stopped"); o.key("id"); o.id(c.ped); o.ch('}');
            sendLine();
        }
    }
}

// (2.1.41) Your enemies fight your companions too: the police and anyone else fighting you. REGISTER_TARGET
// (2.1.38) didn't change anything you could see. Now, every 2 s, about half of the people in combat with you
// within 60 m (cops included) are given the nearest of your companions (within 40 m of them) to fight
// (TASK_COMBAT_PED, the same task companions get), for 20 s at a time; anyone already fighting a companion counts
// towards that half. With only one of them, they take on a companion who's closer to them than you are. Anyone
// fighting a companion who dies, is gone or gets too far is left to the game again. FORM field 13.
bool g_copsTargetComps = true;
struct EnemyOnComp { Entity e, comp; uint64_t until; };
EnemyOnComp g_eoc[16];
// (2.1.43) While you're wanted, your companions' relationship group and the police hate each other. Your
// 01:11-01:13 log showed why companions failed against the police after the first fight: they aimed at a cop 2 m
// away and didn't fire ("aiming at Cody (2 m) without firing"), and the cops never went for them. The game's
// combat AI won't open fire on, or be fired on by, a group it doesn't hate. The relationships as they were (read
// from a companion and a cop, both ways) are put back when you're no longer wanted.
constexpr uint64_t N_REL_GROUPS = 0xC8A5C85240DA1476ull;  // SET_RELATIONSHIP_BETWEEN_GROUPS (rel, group, group)
struct WantedRel { uint32_t side; int sc, cs; bool on; };
WantedRel g_wrel[4];
void wantedRelTick(const Entity& me) {
    bool wanted = g_copsTargetComps && PLAYER::GET_PLAYER_WANTED_LEVEL(me) > 0 && !PED::IS_PED_DEAD_OR_DYING(me, TRUE);
    if (!wanted) {
        for (auto& w : g_wrel) {
            if (!w.on) continue;
            if (nativeOk(N_REL_GROUPS)) {
                PED::SET_RELATIONSHIP_BETWEEN_GROUPS(w.sc, w.side, 0xA49E591Cu);
                PED::SET_RELATIONSHIP_BETWEEN_GROUPS(w.cs, 0xA49E591Cu, w.side);
            }
            logLine("ViceNet: not wanted any more: your companions and the police are back to how they were");
            w = WantedRel{};
        }
        return;
    }
    if (!nativeOk(N_REL_GROUPS) || !nativeOk(N_GROUP_HASH) || !nativeOk(N_REL_BETWEEN)) return;
    // a cop to read the relationships from
    Entity cop;
    for (int i = 0; i < g_pedCount && !cop.valid(); ++i) {
        Entity e = g_peds[i];
        if (e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && !PED::IS_PED_DEAD_OR_DYING(e, TRUE) &&
            uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(e)) == 0xA49E591Cu) cop = e;
    }
    if (!cop.valid()) return;
    for (auto& c : g_comp) {
        if (!c.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        uint32_t side = uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(c.ped));
        if (!side || side == 0xA49E591Cu) continue;
        bool have = false;
        for (auto& w : g_wrel) if (w.on && w.side == side) have = true;
        if (have) continue;
        WantedRel* slot = nullptr;
        for (auto& w : g_wrel) if (!w.on) { slot = &w; break; }
        if (!slot) break;
        int sc = int(PED::GET_RELATIONSHIP_BETWEEN_PEDS(c.ped, cop)), cs = int(PED::GET_RELATIONSHIP_BETWEEN_PEDS(cop, c.ped));
        if (sc < 0 || (sc > 5 && sc != 255)) sc = 3;
        if (cs < 0 || (cs > 5 && cs != 255)) cs = 3;
        *slot = WantedRel{side, sc, cs, true};
        PED::SET_RELATIONSHIP_BETWEEN_GROUPS(5, side, 0xA49E591Cu);
        PED::SET_RELATIONSHIP_BETWEEN_GROUPS(5, 0xA49E591Cu, side);
        logLine("ViceNet: you're wanted: your companions and the police are now hostile to each other");
    }
}

// (2.1.85) Someone hostile to you (the game's relationship: hate) who hasn't noticed you yet but has one of your
// companions in sight goes for that companion: before, they only did once they were in a fight with you, so a
// gang member could stand looking at your companion and do nothing. In sight = facing them (120 degrees) with a
// clear line between them, within 50 m. Not your companions, not your staff, not people already fighting; at most
// 12 sight checks per pass (every 2 s). Same setting as the rest: "Your enemies fight your companions too".
void hostileSeesCompTick(const Entity& me, uint64_t now) {
    if (!nativeOk(N_REL_BETWEEN) || !nativeOk(N_LOS_ENTITY) || !nativeOk(N_FACING_PED)) return;
    for (auto& a : g_eoc) {
        if (!a.e.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(a.e) || foeDown(a.e) || !ENTITY::DOES_ENTITY_EXIST(a.comp) || PED::IS_PED_DEAD_OR_DYING(a.comp, TRUE) || now > a.until) a = EnemyOnComp{};
    }
    Entity comps[8]; Vector3 cpos[8]; int nc = 0;
    for (auto& c : g_comp) {
        if (nc >= 8 || !c.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        comps[nc] = c.ped; cpos[nc] = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE); ++nc;
    }
    if (!nc) return;
    int checks = 0;
    for (int i = 0; i < g_pedCount && checks < 12; ++i) {
        Entity e = g_peds[i];
        if (!e.valid() || e == me || !ENTITY::DOES_ENTITY_EXIST(e) || foeDown(e) || findComp(e) || findStaff(e)) continue;
        if (!PED::IS_PED_HUMAN(e)) continue;
        // (2.1.88) also someone already coming for you: they walked straight past your companions to get to you.
        // Fighting you with a companion clearly nearer to them (5 m or more) in plain view: they take that
        // companion on instead. Fighting someone else: left alone.
        bool inCombat = PED::IS_PED_IN_COMBAT(e, Entity{}) != FALSE;
        bool vsMe = inCombat && PED::IS_PED_IN_COMBAT(e, me) != FALSE;
        if (inCombat && !vsMe) continue;
        // a mission's own people (a game script owns them, ViceNet didn't make them) are left to their script:
        // re-tasking them could break the mission
        if (nativeOk(N_IS_MISSION_ENTITY) && ENTITY::IS_ENTITY_A_MISSION_ENTITY(e) && !isOurs(e)) continue;
        if (!vsMe && int(PED::GET_RELATIONSHIP_BETWEEN_PEDS(e, me)) != 5) continue;
        bool assigned = false;
        for (auto& a : g_eoc) if (a.e.valid() && a.e == e) assigned = true;
        if (assigned) continue;
        Vector3 ep = ENTITY::GET_ENTITY_COORDS(e, FALSE);
        float dMe = dist3(ep, ENTITY::GET_ENTITY_COORDS(me, FALSE));
        int best = -1; float bd = 50.f;
        for (int k = 0; k < nc && checks < 12; ++k) {
            float d = dist3(ep, cpos[k]);
            if (d >= bd) continue;
            if (vsMe) {
                if (d > dMe - 5.f) continue;  // you're as near: they stay on you
            } else if (d > 20.f && !PED::IS_PED_FACING_PED(e, comps[k], 120.f)) {
                continue;  // (2.1.88) within 20 m a companion is noticed whichever way they face
            }
            ++checks;
            if (!ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(e, comps[k], 17, FALSE)) continue;
            bd = d; best = k;
        }
        if (best < 0) continue;
        TASK::TASK_COMBAT_PED(e, comps[best], 0, 16, 0, 0);
        for (auto& a : g_eoc) if (!a.e.valid()) { a = EnemyOnComp{e, comps[best], now + 20000}; break; }
        static uint64_t s_logAt;
        if (now - s_logAt > 10000) { s_logAt = now; logLine(vsMe ? "ViceNet: someone coming for you had a companion nearer and in sight: they went for the companion" : "ViceNet: someone hostile to you saw one of your companions and went for them"); }
    }
}
void copTargetsTick(const Entity& me) {
    static uint64_t s_at;
    uint64_t now = nowMs();
    if (now < s_at) return;
    s_at = now + 2000;
    wantedRelTick(me);  // (2.1.43)
    if (!g_copsTargetComps) return;
    if (PED::IS_PED_DEAD_OR_DYING(me, TRUE)) return;
    // (2.1.84) also when only your companions are fighting (you not in it yourself): it only ran while you were
    bool anyFight = PED::IS_PED_IN_COMBAT(me, Entity{}) != FALSE;
    for (auto& c : g_comp) if (!anyFight && c.ped.valid() && ENTITY::DOES_ENTITY_EXIST(c.ped) && PED::IS_PED_IN_COMBAT(c.ped, Entity{})) anyFight = true;
    if (!anyFight) return;
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    // companions who can be fought: alive, on foot or not, near you
    Entity comps[8]; Vector3 cpos[8]; int nc = 0;
    for (auto& c : g_comp) {
        if (nc >= 8 || !c.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        Vector3 p = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
        if (dist3(p, mc) > 80.f) continue;
        comps[nc] = c.ped; cpos[nc] = p; ++nc;
    }
    // forget finished assignments
    for (auto& a : g_eoc) {
        if (!a.e.valid()) continue;
        bool gone = !ENTITY::DOES_ENTITY_EXIST(a.e) || foeDown(a.e) || !ENTITY::DOES_ENTITY_EXIST(a.comp) || PED::IS_PED_DEAD_OR_DYING(a.comp, TRUE) || now > a.until;
        if (gone) a = EnemyOnComp{};
    }
    if (!nc) return;
    // the people fighting you
    Entity foes[24]; int nf = 0, onComp = 0;
    for (int i = 0; i < g_pedCount && nf < 24; ++i) {
        Entity e = g_peds[i];
        if (!e.valid() || e == me || !ENTITY::DOES_ENTITY_EXIST(e) || foeDown(e) || findComp(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), mc) > 60.f) continue;
        bool onMe = PED::IS_PED_IN_COMBAT(e, me) != FALSE, onC = false;
        for (int k = 0; k < nc && !onC; ++k) onC = PED::IS_PED_IN_COMBAT(e, comps[k]) != FALSE;
        for (auto& a : g_eoc) if (a.e.valid() && a.e == e) onC = true;
        if (!onMe && !onC) continue;
        foes[nf++] = e;
        if (onC) ++onComp;
    }
    // (2.1.84) about two in three of them go for your companions (it was one in two), always one left on you
    int want = nf >= 2 ? nf - (nf / 3 > 1 ? nf / 3 : 1) : 0;
    for (int i = 0; i < nf; ++i) {
        Entity e = foes[i];
        bool assigned = false;
        for (auto& a : g_eoc) if (a.e.valid() && a.e == e) assigned = true;
        if (assigned) continue;
        bool alreadyOnComp = false;
        for (int k = 0; k < nc && !alreadyOnComp; ++k) alreadyOnComp = PED::IS_PED_IN_COMBAT(e, comps[k]) != FALSE;
        if (alreadyOnComp) continue;
        Vector3 ep = ENTITY::GET_ENTITY_COORDS(e, FALSE);
        int best = -1; float bd = 40.f;
        for (int k = 0; k < nc; ++k) { float d = dist3(ep, cpos[k]); if (d < bd) { bd = d; best = k; } }
        if (best < 0) continue;
        bool closer = bd < dist3(ep, mc);
        if (!(onComp < want || (nf == 1 && closer))) continue;
        TASK::TASK_COMBAT_PED(e, comps[best], 0, 16, 0, 0);
        for (auto& a : g_eoc) if (!a.e.valid()) { a = EnemyOnComp{e, comps[best], now + 20000}; break; }
        ++onComp;
        static uint64_t s_logAt;
        if (now - s_logAt > 10000) { s_logAt = now; logLine("ViceNet: someone fighting you now takes on one of your companions too"); }
    }
}

void maintainComps() {
    Entity me = PLAYER::PLAYER_PED_ID();
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    if (me.valid()) copTargetsTick(me);  // (2.1.41) your enemies fight your companions too
    int slot = 0;
    for (auto& c : g_comp) {
        if (!c.ped.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) {
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("lost"); o.key("id"); o.id(c.ped); o.ch('}');
            sendLine();
            c = Companion{};
            continue;
        }
        c.footOk = false;  // (2.0.59) set again below only when they're simply walking with you
        bool inCombat = PED::IS_PED_IN_COMBAT(c.ped, Entity{}) != FALSE;
        bool pedInVeh = PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE) != FALSE;
        // (2.1.82) a companion is never in a fight with you. The game's own reactions (your gun swinging past them,
        // a stray hit, a group they share with someone you're fighting) could put them in combat against you: they
        // aimed at you in your fights. Caught on every pass: their fight with you is taken off them at once, and
        // they're put back on the foe they had, if that one is still standing.
        if (PED::IS_PED_IN_COMBAT(c.ped, me)) {
            // (2.1.88) why the game keeps doing it (your 17:27 log: Kayla turned on you every 3 s): what the game
            // says the two of you are to each other, and whether you hurt them, goes in the log; and whatever it
            // was, it's undone at the root, not just the task: their side and yours become friends (when their
            // side is a group of their own: your partner's or yours, never a group strangers share), and the hit
            // they remember from you is cleared
            {
                int r1 = nativeOk(N_REL_BETWEEN) ? int(PED::GET_RELATIONSHIP_BETWEEN_PEDS(c.ped, me)) : -1;
                int r2 = nativeOk(N_REL_BETWEEN) ? int(PED::GET_RELATIONSHIP_BETWEEN_PEDS(me, c.ped)) : -1;
                bool hurt = nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(c.ped, me, TRUE, TRUE);
                uint32_t side = nativeOk(N_GROUP_HASH) ? uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(c.ped)) : 0;
                uint32_t mine = nativeOk(N_GROUP_HASH) ? uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(me)) : 0;
                uint32_t prel = partnerRelNow(me);
                bool own = side && (side == mine || (prel && side == prel));
                if (own && side != mine && mine && nativeOk(N_REL_GROUPS)) {
                    PED::SET_RELATIONSHIP_BETWEEN_GROUPS(0, side, mine);  // 0: companion
                    PED::SET_RELATIONSHIP_BETWEEN_GROUPS(0, mine, side);
                }
                if (hurt && nativeOk(N_CLEAR_LAST_DMG)) vh::invoke<void>(N_CLEAR_LAST_DMG, c.ped);
                static uint64_t s_whyAt;
                if (nowMs() - s_whyAt > 5000) {  // to ViceNet.exe's log (comp_turn_why)
                    s_whyAt = nowMs();
                    Out& o = g_out; o.reset();
                    o.ch('{'); o.key("t"); o.str("comp_turn_why"); o.key("id"); o.id(c.ped);
                    o.ki("r1", r1); o.ki("r2", r2); o.kb("hurt", hurt); o.ki("side", int64_t(side)); o.ki("mine", int64_t(mine));
                    o.ki("prel", int64_t(prel)); o.kb("own", own); o.ch('}');
                    sendLine();
                }
            }
            TASK::CLEAR_PED_TASKS(c.ped, TRUE, FALSE);
            if (c.foe.valid() && c.foe != me && ENTITY::DOES_ENTITY_EXIST(c.foe) && !foeDown(c.foe) && !findComp(c.foe))
                TASK::TASK_COMBAT_PED(c.ped, c.foe, 0, 16, 0, 0);
            if (nowMs() >= c.fireLogAt) {
                c.fireLogAt = nowMs() + 15000;
                logLine("ViceNet: a companion had turned on you (the game's reaction): taken off you");
                Out& o = g_out; o.reset();
                o.ch('{'); o.key("t"); o.str("comp_turned"); o.key("id"); o.id(c.ped); o.ch('}');
                sendLine();
            }
            ++slot; continue;
        }
        // (2.1.85) in the other car after you (ViceNet.exe's overflow car, OFCAR): nothing here touches them, the
        // way nothing touches the IntelEngine crew in their car. No follow, no boarding your car, no catch-up, no
        // fight handling (which cleared their driving task and their hold), no ped group (the group AI pulls a
        // member out of their car to follow you).
        if (c.ofCar || handHeld(c.ped)) { ++slot; continue; }  // holding hands: companionmenu.h
        // (2.1.78) holding a gun on someone (AimAt): nothing here touches them (no follow, no combat positioning,
        // no burst of fire), or the aim and those took turns every couple of seconds. You getting in a car ends it.
        if (aimingNow(c.ped)) {
            if (veh.valid()) aimDrop(c.ped);
            else { ++slot; continue; }
        }
        if (pedInVeh || veh.valid()) { c.inVehAt = nowMs(); c.goodAt = 0; }  // (2.1.53) riding isn't being stuck
        // (2.1.21) standing on your boat: they stay put (nothing else moves them) while you're aboard it; you off
        // it (or in another vehicle), and they're let go where they stand, on the deck or the dock beside it
        if (c.boat.valid()) {
            if (veh.valid() && veh == c.boat && ENTITY::DOES_ENTITY_EXIST(c.boat) && !pedInVeh) { ++slot; continue; }
            if (ENTITY::IS_ENTITY_ATTACHED(c.ped)) ENTITY::DETACH_ENTITY(c.ped, TRUE, TRUE);
            c.boat = Entity{};
            c.movedAt = nowMs(); c.px = mc.x; c.py = mc.y; c.navFar = false; c.bestD = 0; c.unstuckUntil = 0;
            logLine("ViceNet: a companion who rode standing on your boat was let go");
        }
        // (2.0.72) you've left the fight (you aren't in one any more, and you're 40 m off or getting away in a car):
        // they break off and come with you instead of fighting on where it happened. 12 s without reacting to the
        // threats around them (or the combat AI pulls them straight back in), then their own reactions again.
        {
            Vector3 cp = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
            float dme = dist3(cp, mc);
            uint64_t now = nowMs();
            // (2.1.28) sitting in your car with you while you're in a fight: a passenger shoots out of the window at
            // whoever's fighting you (every 5 s the target is checked again). Nobody climbs out for it; once you get
            // out of the car, everything below runs as before.
            if (g_carShoot && g_compFight && !c.waiting && veh.valid() && pedInVeh && PED::GET_VEHICLE_PED_IS_USING(c.ped, FALSE) == veh) {
                bool driving = nativeOk(N_SEAT_PED) && vh::invoke<Entity>(N_SEAT_PED, veh, -1) == c.ped;
                // (2.1.48) checked every 1 s (was 5 s, and then stuck on that target for 6 s): the same choice as on
                // foot (foeScore: closest to them all the way round, whoever's shooting at them first, spread over the
                // enemies). They stay on their target unless another scores 3 m+ better or theirs no longer counts.
                if (!driving && now >= c.dbAt && PED::IS_PED_IN_COMBAT(me, Entity{})) {
                    c.dbAt = now + 1000;
                    Entity foe = foeOfPlayer(me, mc, cp, c.ped);
                    if (foe.valid() && (foe == me || findComp(foe) || dist3(ENTITY::GET_ENTITY_COORDS(foe, FALSE), cp) >= 70.f)) foe = Entity{};
                    bool keep = false;
                    if (c.dbUntil && now < c.dbUntil && c.foe.valid()) {
                        FoeCtx fc = foeCtx(me, mc);
                        float cur = foeScore(fc, c.foe, cp, c.ped);
                        keep = cur >= 0.f && dist3(ENTITY::GET_ENTITY_COORDS(c.foe, FALSE), cp) < 70.f &&
                               (!foe.valid() || foe == c.foe || foeScore(fc, foe, cp, c.ped) + 3.f >= cur);
                    }
                    if (keep) {
                        c.dbUntil = now + 6000;
                    } else if (foe.valid()) {
                        driveBy(c.ped, foe);
                        c.dbUntil = now + 6000;
                        c.foe = foe; c.foeAt = now;
                    }
                }
                if (c.dbUntil && now < c.dbUntil) { ++slot; continue; }
            }
            if (c.dbUntil && (now >= c.dbUntil || !pedInVeh)) c.dbUntil = 0;
            // (2.0.76) you in a car (or getting in): they drop the fight at once, at any distance, and come along;
            // and nobody sitting in a car fights (they'd climb out to)
            if (inCombat && !c.waiting && (veh.valid() || pedInVeh || (PED::IS_PED_IN_COMBAT(me, Entity{}) == FALSE && dme > 40.f))) {
                TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(c.ped, TRUE);
                c.breakUntil = now + ((veh.valid() || pedInVeh) ? 4000 : 12000);
                if (c.busyUntil) {
                    c.busyUntil = 0;
                    Out& o = g_out; o.reset();
                    o.ch('{'); o.key("t"); o.str("busy_end"); o.key("id"); o.id(c.ped); o.kb("far", true); o.ch('}');
                    sendLine();
                }
                inCombat = false;
                logLine("ViceNet: a companion broke off the fight to stay with you");
            }
            // (2.0.76) you or they in a car: they don't react to threats around them (the game's combat AI would have
            // them climb out to fight); 3 s after you're both out, their own reactions again
            if (veh.valid() || pedInVeh) {
                if (!c.breakUntil && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(c.ped, TRUE);
                if (c.breakUntil < now + 3000) c.breakUntil = now + 3000;
            }
            if (c.breakUntil && now >= c.breakUntil) {
                c.breakUntil = 0;
                if (!c.guard && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(c.ped, FALSE);
            }
            // (2.0.72) every companion joins your fights (bodyguard or not): you in a fight, them on foot near you
            // and not fighting yet - they take on the nearest person fighting you (again every 6 s while it lasts)
            // (2.1.8) and already fighting: every 4 s they're checked against who's after you now. Someone fighting
            // the wrong person (a bystander who bumped them), or whose target is down or gone, is put on the one who
            // is: whoever fights you first, then your companions' attackers, then (you wanted) the armed cops near you.
            // (2.1.31) a foe who's knocked out counts as gone, and so does one 15 m+ away (someone closer may be on them)
            // (2.1.39) combat positioning: while you're in a fight, each fighting companion gets the game's own
            // defensive area, a sphere around you (SET_PED_SPHERE_DEFENSIVE_AREA, the leash as its radius), moved
            // with you every 1.5 s. Their combat AI keeps fighting the whole time; it just picks its positions and
            // cover inside that sphere, so they stay at your side and shoot from there. (2.1.38 walked them back
            // with TASK_GO_TO_ENTITY instead, which took them out of the fight every few seconds: they never shot.)
            // The area comes off when the fight is over.
            if (g_combatNav && c.foe.valid() && !c.waiting && !c.breakUntil && !pedInVeh && !veh.valid()) {
                bool foeGone = foeDown(c.foe) || PED::IS_PED_IN_COMBAT(me, Entity{}) == FALSE;
                if (foeGone) c.shotAt = 0;
                if (!foeGone && now >= c.cnAt && nativeOk(N_SPHERE_DEFAREA)) {
                    c.cnAt = now + 1500;
                    if (!c.defArea || dist3(mc, c.defAt) > 3.f) {
                        PED::SET_PED_SPHERE_DEFENSIVE_AREA(c.ped, mc, g_cnAdv, FALSE, FALSE, FALSE);
                        c.defAt = mc; c.defArea = true;
                        if (dme > g_cnAdv * 2.f && now >= c.cnLogAt) {
                            c.cnLogAt = now + 15000;
                            Out& o = g_out; o.reset();
                            o.ch('{'); o.key("t"); o.str("comp_advance"); o.key("id"); o.id(c.ped); o.key("foe"); o.id(c.foe);
                            o.kf("d", dme); o.ch('}');
                            sendLine();
                        }
                    }
                }
                // (2.1.38) aiming at their foe but not firing (a rooftop, a ledge: the combat AI holds aim when it
                // wants a better spot it can't reach): with a clear line to them for 3 s without a shot, they fire
                // a burst at them (SET_PED_SHOOTS_AT_COORD, as the warning shots use). Never when you or another
                // companion is within 1.5 m of the line of fire.
                if (!foeGone && now >= c.fireAt && nativeOk(N_SHOOT_AT) && nativeOk(N_LOS_ENTITY) && WEAPON::IS_PED_ARMED(c.ped, 6)) {
                    c.fireAt = now + 500;
                    if (PED::IS_PED_SHOOTING(c.ped)) c.shotAt = now;
                    else if (!c.shotAt) c.shotAt = now;
                    else if (now - c.shotAt > 3000) {
                        Vector3 fp = ENTITY::GET_ENTITY_COORDS(c.foe, FALSE); fp.z += 0.4f;
                        if (dist3(fp, cp) < 80.f && ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(c.ped, c.foe, 17, FALSE) && fireLineClear(cp, fp, me, c.ped)) {
                            vh::invoke<void>(N_SHOOT_AT, c.ped, fp, 1500, 0u, TRUE);
                            c.shotAt = now; c.fireAt = now + 2000;
                            if (now >= c.fireLogAt) {
                                c.fireLogAt = now + 15000;
                                Out& o = g_out; o.reset();
                                o.ch('{'); o.key("t"); o.str("comp_fire"); o.key("id"); o.id(c.ped); o.key("foe"); o.id(c.foe); o.kf("d", dist3(fp, cp)); o.ch('}');
                                sendLine();
                            }
                        }
                    }
                }
            }
            if (c.defArea && (!c.foe.valid() || PED::IS_PED_IN_COMBAT(me, Entity{}) == FALSE || pedInVeh || veh.valid() || !g_combatNav)) {
                c.defArea = false;
                if (nativeOk(N_REMOVE_DEFAREA)) PED::REMOVE_PED_DEFENSIVE_AREA(c.ped, FALSE);
            }
            bool retarget = inCombat && now >= c.fightAt && (!c.foe.valid() || foeDown(c.foe) ||
                            !PED::IS_PED_IN_COMBAT(c.ped, c.foe) || dist3(ENTITY::GET_ENTITY_COORDS(c.foe, FALSE), mc) > 60.f ||
                            dist3(ENTITY::GET_ENTITY_COORDS(c.foe, FALSE), cp) > 15.f);
            // (2.1.45) every 1.5 s in a fight: someone after you who's clearly closer to this companion (3 m+) than the
            // one they're on, or the one they're on running away: they switch to the closest. They used to stay on
            // their first target until it went down, even as it ran off.
            // (2.1.46) by the same score as the choice itself (closest all the way round, whoever's shooting at this
            // companion first, spread over the enemies): 3 m better than the one they're on and they switch, and every
            // 1 s. Their current foe no longer counting (gone, fled, no longer after you) is a switch too.
            if (inCombat && now >= c.fightAt && !retarget && c.foe.valid()) {
                Entity nf = foeOfPlayer(me, mc, cp, c.ped);
                if (nf.valid() && nf != c.foe && !findComp(nf)) {
                    FoeCtx fc = foeCtx(me, mc);
                    float cur = foeScore(fc, c.foe, cp, c.ped), nw = foeScore(fc, nf, cp, c.ped);
                    if (cur < 0.f || nw + 3.f < cur) retarget = true;
                }
            }
            if (inCombat && now >= c.fightAt && !retarget) c.fightAt = now + 1000;
            if (g_compFight && !c.waiting && !c.breakUntil && (!inCombat || retarget) && !pedInVeh && !veh.valid() && dme < 60.f && now >= c.fightAt) {
                Entity foe = foeOfPlayer(me, mc, cp, c.ped);
                if (inCombat && foe.valid() && foe == c.foe) foe = Entity{};  // already on them
                if (inCombat && !foe.valid()) {
                    c.fightAt = now + 4000;
                    // (2.1.31) the one they were on is down (knocked out or dead) and nobody else is after you: the
                    // fight's over for them, back to following (they stood in combat over someone out cold)
                    if (c.foe.valid() && foeDown(c.foe)) {
                        TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                        c.foe = Entity{};
                        followTask(c.ped, me, slot);
                        logLine("ViceNet: a companion's opponent is down: back to following");
                        ++slot; continue;
                    }
                }
                if (foe.valid()) {
                    c.fightAt = now + (inCombat ? 1000 : 6000);
                    c.foe = foe; c.foeAt = now;
                    PED::SET_PED_COMBAT_ATTRIBUTES(c.ped, CF_ALWAYS_FIGHT, TRUE);
                    PED::SET_PED_COMBAT_ATTRIBUTES(c.ped, CF_NO_FLEE_FROM_COMBAT, TRUE);
                    PED::SET_PED_COMBAT_ATTRIBUTES(c.ped, CF_FIGHT_ARMED_UNARMED, TRUE);
                    PED::SET_PED_COMBAT_ATTRIBUTES(c.ped, CF_ALWAYS_FLEE, FALSE);
                    combatSetup(c);
                    TASK::TASK_COMBAT_PED(c.ped, foe, 0, 16, 0, 0);  // (2.1.8) threat response 16, as VISE's npc_director
                    PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                    ++slot; continue;
                }
            }
        }
        // (2.0.54) in an emote, you close by and not in a car: the follow task waits until it's done
        if (emoting(c.ped) && !inCombat && !veh.valid() && dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) < 12.f) { ++slot; continue; }
        if (c.freeUntil) {
            // (1.22) off doing something nearby (LocalInteraction): out of the follow loop and out of your ped group
            // (the group AI would pull them straight back) until the time is up, a fight starts, you get in a car
            // or you're far away. Then they rejoin and catch up.
            uint64_t now = nowMs();
            // (2.0.50) GoOver: out of the follow loop until you're 200 m away (your car doesn't end it)
            bool far = dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > c.freeFar;
            // (2.0.53) GoOver: you getting into a car after they went over ends it at once, at any distance (being in
            // one already when they went doesn't: you have to have been on foot since)
            bool gotIn = false;
            if (c.freeStay) {
                if (!veh.valid()) c.freeArmed = true;
                else if (c.freeArmed) gotIn = true;
            }
            if (now < c.freeUntil && !inCombat && (c.freeStay || !veh.valid()) && !far && !gotIn) { ++slot; continue; }
            c.freeUntil = 0; c.freeFar = 90.f; c.freeStay = false; c.freeArmed = false;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(c.ped, group); }
            if (!inCombat && !veh.valid()) { clearFeet(c.ped); followTask(c.ped, me, slot); }
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("detour_end"); o.key("id"); o.id(c.ped); o.ch('}');
            sendLine();
        }
        if (c.talkUntil) {  // (2.2.26) off talking to someone (talkHold)
            uint64_t now = nowMs();
            float tdx = mc.x - c.talkX, tdy = mc.y - c.talkY;
            if (now < c.talkUntil && !inCombat && !veh.valid() && tdx * tdx + tdy * tdy < 50.f * 50.f) { ++slot; continue; }
            c.talkUntil = 0;
            if (!veh.valid() && !inCombat) { c.idle = false; followTask(c.ped, me, slot); }
            logLine("ViceNet: a companion's talk is over (or you moved on): following you again");
        }
        if (c.busyUntil) {
            // (1.26) ViceNet_BusyPackage: another action has them (a car they got into, a seat, an errand nearby...).
            // They're free within the leash (100 m by default): no pulling them back to your side, no dragging them
            // out of a car. Back to following when it's over, a fight starts, or you're further than the leash.
            uint64_t now = nowMs();
            bool far = dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > c.leash;
            if (now < c.busyUntil && !(inCombat && c.guard) && !far) {
                // (2.0.52) busy (following you in their own car, a ride...): out of your ped group unless you share a
                // car with them or you're getting into theirs. In the group, the game's group AI pulled a companion
                // who was following you in her car out of it to run over and sit in yours (Marisol, 15:06-15:12)
                joinGroup(c.ped, Entity{});  // (2.0.55) out of your group unless you share a car (leaveGroup)
                ++slot; continue;
            }
            c.busyUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(c.ped, group); }
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("busy_end"); o.key("id"); o.id(c.ped); o.kb("far", far); o.ch('}');
            sendLine();
        }
        if (c.outUntil) {
            // (1.25) stepped out of your car (StepOutOfCar): they stand next to it, out of your ped group (the group
            // AI would put them straight back in), until the time is up, you get out, a fight starts, or you drive
            // off (then they get back in / catch up as usual).
            uint64_t now = nowMs();
            bool drove = veh.valid() && dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > 25.f;
            if (now < c.outUntil && !inCombat && veh.valid() && !drove) {
                if (!pedInVeh && now >= c.nextHold) {
                    TASK::TASK_STAND_STILL(c.ped, 10000);
                    PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                    c.nextHold = now + 8000;
                }
                ++slot;
                continue;
            }
            c.outUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(c.ped, group); }
            TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("step_out_end"); o.key("id"); o.id(c.ped); o.ch('}');
            sendLine();
        }
        if (c.waiting) {
            // (1.19) told to wait: they stay where they are (still yours: a bodyguard still fights if it comes to them)
            uint64_t now = nowMs();
            if (!inCombat && !pedInVeh && now >= c.nextHold) {
                TASK::TASK_STAND_STILL(c.ped, 20000);
                PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                c.nextHold = now + 8000;
            }
            ++slot;
            continue;
        }
        // (2.0.75) fallen too far behind (stuck, lost, left behind while you drove off): brought to you. In your car:
        // into a free seat. On foot: onto a spot of your own path 14-45 m behind you, then they walk up. Not while
        // they're fighting or sitting in a car of their own (they get out first), not while you're down; at most
        // every 10 s.
        if (g_warpDist > 0.f && !inCombat && !pedInVeh && nativeOk(N_SET_COORDS) && !PED::IS_PED_DEAD_OR_DYING(me, TRUE) &&
            !(veh.valid() && scriptRide(veh))) {  // (2.1.41) not chasing a RydeMe: they catch up when you get out
            Vector3 cp = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
            uint64_t now = nowMs();
            // (2.1) a different floor counts too (a parking garage, stairs they can't find): more than 6 m above or
            // below you for 6 s, however close they are across
            float dzv = cp.z - mc.z; if (dzv < 0) dzv = -dzv;
            if (dzv > 6.f) { if (!c.vzSince) c.vzSince = now; } else c.vzSince = 0;
            bool otherFloor = c.vzSince && now - c.vzSince > 6000;
            // (2.2.26) how far across (not counting height: a different floor is otherFloor's job)
            float hd2 = (cp.x - mc.x) * (cp.x - mc.x) + (cp.y - mc.y) * (cp.y - mc.y);
            if (liftRiding(now)) otherFloor = false;  // riding a lift with you: never pulled out of it mid-ride
            if ((hd2 > g_warpDist * g_warpDist || otherFloor) && now >= c.warpAt && !c.talkUntil) {
                c.vzSince = 0;
                c.warpAt = now + 10000;
                int wr = veh.valid() ? boardRank(veh, slot) : 0;
                int seat = veh.valid() ? freeSeatN(veh, wr) : -1;
                // (2.1.85) the same seat count as getting in: someone ranked past the free seats isn't put in the
                // last one (a boat, a helicopter or a plane keeps the old way)
                if (seat >= 0) {
                    int wc = nativeOk(N_VEH_CLASS_E) ? vh::invoke<int>(N_VEH_CLASS_E, veh) : -1;
                    if (wc != 14 && wc != 15 && wc != 16 && wr >= freeSeatCount(veh)) seat = -1;
                }
                Vector3 to = v3(0.f, 0.f, 0.f);
                if (seat >= 0 && nativeOk(N_INTO_VEH)) {
                    TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                    markWarped(c.ped);
                    vh::invoke<void>(N_INTO_VEH, c.ped, veh, seat);
                    joinGroupNow(c.ped);
                    logLine("ViceNet: a companion who fell far behind was put in your car");
                    // (2.0.81) done for this round: the boarding code below still thought they were on foot and
                    // walked them to their door, so they got out (at speed: hurt or killed) to get back in
                    ++slot; continue;
                } else if (trailBehind(mc, to) || otherFloor || safeBehind(me, mc, to)) {
                    // (2.1) brought up from another floor: onto YOUR floor (the path behind you can still be on
                    // the floor below in a garage), 2 m behind you
                    float tz = to.z - mc.z; if (tz < 0) tz = -tz;
                    if (otherFloor && (tz > 3.f || (to.x == 0.f && to.y == 0.f))) {
                        // (2.1.58) onto a spot of your floor you walked on (ground under it); none yet (you've only
                        // just stepped off the ladder): right where you are, a step to the side, never out over
                        // the edge behind you
                        if (!floorSpot(mc, to)) {
                            float hh = ENTITY::GET_ENTITY_HEADING(me);
                            to = mc; to.x -= fsin(hh) * 0.7f; to.y += fsin(hh + 1.5707963f) * 0.7f;  // a step ahead of you
                        }
                        to.z += 0.3f;
                    }
                    if (!landSafe(mc, to)) {  // (2.2.35) ground under it, on your level, or nobody is moved
                        logLine("ViceNet: no safe ground near you to bring a companion to: left where they are");
                    } else {
                        TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                        markWarped(c.ped);
                        ENTITY::SET_ENTITY_COORDS(c.ped, to, FALSE, FALSE, FALSE, FALSE, 0.f);
                        c.movedAt = now; c.px = to.x; c.py = to.y; c.navFar = false; c.bestD = 0; c.unstuckUntil = 0; c.navUp = false;
                        if (!veh.valid()) followTask(c.ped, me, slot);
                        logLine("ViceNet: a companion who fell far behind was brought to you");
                    }
                }
            }
        }
        if (c.guard) makeGuard(c.ped, me);
        else { Entity group = PED::GET_PED_GROUP_INDEX(me); joinGroup(c.ped, group); }
        // (2.0.55) out of your ped group a bodyguard doesn't get the group's "defend the leader" reflex any more:
        // you in a fight, them close and not fighting yet - they take on whoever's hostile around you (tried
        // again every 8 s while it lasts; the follow below waits meanwhile)
        if (c.guard && !inCombat && !pedInVeh && !veh.valid() && PED::IS_PED_IN_COMBAT(me, Entity{}) &&
            dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) < 60.f) {
            uint64_t now = nowMs();
            // (2.1.38) whoever is after you (foeOfPlayer), not everyone the game says they hate within 60 m
            Entity gfoe = (now >= c.fightAt) ? foeOfPlayer(me, mc, ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), c.ped) : Entity{};
            if (gfoe.valid()) {
                c.fightAt = now + 8000;
                c.foe = gfoe; c.foeAt = now;
                combatSetup(c);
                TASK::TASK_COMBAT_PED(c.ped, gfoe, 0, 16, 0, 0);
                PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                ++slot; continue;
            }
            if (now < c.fightAt) { ++slot; continue; }
        }
        if (veh.valid() && pedInVeh && PED::GET_VEHICLE_PED_IS_USING(c.ped, FALSE) == veh) joinGroupNow(c.ped);  // (2.0.48) in your car
        if (veh.valid() && !pedInVeh && !inCombat && !(PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(c.ped, FALSE) == veh)) {
            // (2.0.15) a free passenger seat only: never a seat someone (you) is in, so nobody gets dragged out
            int rank = boardRank(veh, slot);
            int seat = freeSeatN(veh, rank);
            // (2.0.84) a boat (or a helicopter or plane): there's no door to walk to, and getting aboard from the
            // dock or the water doesn't work for them. Once you're aboard (in any seat) they're put straight into a
            // free seat, wherever they are.
            int vcls = nativeOk(N_VEH_CLASS_E) ? vh::invoke<int>(N_VEH_CLASS_E, veh) : -1;
            // (2.1.85) a car: the ones ranked past its free seats don't fit, and are told so now (car_full below:
            // the other car after you). They used to be sent to the last free seat too and only learned the car was
            // full once the others had sat down (7.6 s after you got in, 11:18:35-11:18:43).
            if (vcls != 14 && vcls != 15 && vcls != 16 && rank >= freeSeatCount(veh)) seat = -3;
            // (2.1.21) a boat with no seat left for them: wherever they are (on the dock, far behind, in the water),
            // they're brought aboard and ride standing on the deck - near you, between you and the middle of the
            // boat, each a little further along - held there (attached to the boat) until you get off
            if (seat < 0 && vcls == 14) {
                bool meAboard = false;
                for (int s2 = -1; s2 < 8 && !meAboard; ++s2) meAboard = vh::invoke<Entity>(N_SEAT_PED, veh, s2) == me;
                if (meAboard && ENTITY::GET_ENTITY_SPEED(veh) < 25.f) {
                    int k = 0;
                    for (auto& o : g_comp) if (&o != &c && o.ped.valid() && o.boat == veh) ++k;
                    Vector3 vp = ENTITY::GET_ENTITY_COORDS(veh, FALSE);
                    float hd = ENTITY::GET_ENTITY_HEADING(veh);
                    float fx = -fsin(hd), fy = fsin(hd + 1.5707963f);  // forward
                    float rx = fy, ry = -fx;                            // right
                    float dx = mc.x - vp.x, dy = mc.y - vp.y;
                    float lx = dx * rx + dy * ry, ly = dx * fx + dy * fy, lz = mc.z - vp.z;  // you, in the boat's frame
                    float oy = ly > 0.4f ? ly - 1.1f - 0.7f * (k / 2) : ly + 1.1f + 0.7f * (k / 2);  // toward the middle
                    float ox = (k % 2 == 0 ? 0.55f : -0.55f);
                    if (lx > 0.3f) ox -= 0.3f; else if (lx < -0.3f) ox += 0.3f;
                    TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                    markWarped(c.ped);
                    ENTITY::ATTACH_ENTITY_TO_ENTITY(c.ped, veh, 0, Vector3{ox, oy, lz}, Vector3{0.f, 0.f, 0.f}, FALSE, FALSE, FALSE, TRUE, 2);
                    c.boat = veh;
                    joinGroupNow(c.ped);
                    logLine("ViceNet: no seat left on your boat: a companion rides standing on deck");
                }
                ++slot; continue;
            }
            if (seat >= 0 && (vcls == 14 || vcls == 15 || vcls == 16) && nativeOk(N_INTO_VEH)) {
                bool meAboard = false;
                for (int s2 = -1; s2 < 8 && !meAboard; ++s2) meAboard = vh::invoke<Entity>(N_SEAT_PED, veh, s2) == me;
                if (meAboard) {
                    TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                    markWarped(c.ped);
                    vh::invoke<void>(N_INTO_VEH, c.ped, veh, seat);
                    joinGroupNow(c.ped);
                    logLine("ViceNet: a companion was put aboard with you");
                }
                ++slot; continue;
            }
            // (2.1.81) a car with no seat left for them (and you sitting in it): ViceNet.exe is told, and puts them in
            // another car after you (one of theirs) instead of leaving them standing there
            if (seat < 0 && vcls != 14 && vcls != 15 && vcls != 16) {
                bool meIn = false;
                for (int s2 = -1; s2 < 8 && !meIn; ++s2) meIn = vh::invoke<Entity>(N_SEAT_PED, veh, s2) == me;
                uint64_t tnow = nowMs();
                if (meIn && tnow >= c.fullAt) {
                    c.fullAt = tnow + 4000;
                    Out& o = g_out; o.reset();
                    o.ch('{'); o.key("t"); o.str("car_full"); o.key("id"); o.id(c.ped); o.key("veh"); o.id(veh); o.ch('}');
                    sendLine();
                }
                ++slot; continue;
            }
            if (seat >= 0 && nativeOk(N_ENTER_VEHICLE)) {
                // (2.0.72) the first one in used to take the driver's door while you were still getting in, pull you
                // out and shuffle across. Now: nobody gets in until you're sitting in it, and each first walks to
                // the door of their own seat (front passenger: the right side), so that's the door the game uses
                bool meSeated = false;
                for (int s2 = -1; s2 < 4 && !meSeated; ++s2) meSeated = vh::invoke<Entity>(N_SEAT_PED, veh, s2) == me;
                Vector3 vp = ENTITY::GET_ENTITY_COORDS(veh, FALSE);
                float vh_ = ENTITY::GET_ENTITY_HEADING(veh);
                float vfx = -fsin(vh_), vfy = fsin(vh_ + 1.5707963f), vrx = vfy, vry = -vfx;
                float side = (seat % 2 == 0) ? 1.f : -1.f, along = seat == 0 ? 0.3f : -0.9f;
                Vector3 door = vp; door.x += vrx * side * 1.7f + vfx * along; door.y += vry * side * 1.7f + vfy * along;
                Vector3 cp = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
                float dd = (cp.x - door.x) * (cp.x - door.x) + (cp.y - door.y) * (cp.y - door.y);
                uint64_t now = nowMs();
                // (2.0.89) close enough (at their door, or right up against the car on any side, where they kept
                // walking into it): they simply take their seat, no door animation for the game to get wrong
                float dv = (cp.x - vp.x) * (cp.x - vp.x) + (cp.y - vp.y) * (cp.y - vp.y);
                if (meSeated && (dd < 2.6f * 2.6f || dv < 3.4f * 3.4f) && nativeOk(N_INTO_VEH)) {
                    clearFeet(c.ped);
                    markWarped(c.ped);
                    vh::invoke<void>(N_INTO_VEH, c.ped, veh, seat);
                    joinGroupNow(c.ped);
                    logLine("ViceNet: a companion at your car took their seat");
                    ++slot; continue;
                }
                if ((!meSeated || dd > 2.2f * 2.2f) && nativeOk(N_NAV_TO_COORD)) {
                    if (now >= c.doorAt) {
                        c.doorAt = now + 1500;
                        // (2.1.85) you're in and waiting: they hurry over (a run), not stroll
                        vh::invoke<void>(N_NAV_TO_COORD, c.ped, door, (meSeated || dd > 15.f * 15.f) ? 2.0f : 1.4f);
                    }
                } else {
                    TASK::TASK_ENTER_VEHICLE(c.ped, veh, -1, seat, 1.4f, 1);
                }
            }
        } else if (!veh.valid() && !inCombat && pedInVeh && dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > 6.f) {
            TASK::TASK_LEAVE_ANY_VEHICLE(c.ped, 0, 0);
        } else if (!veh.valid() && !inCombat && !pedInVeh) {
            c.footOk = true;  // (2.0.59) walking with you: maintainFootFollow (every 0.4 s) does the following
        } else {
            c.idle = false;
        }
        ++slot;
    }
}

// (2.1.85) Getting in with you, without the wait. maintainComps runs every 2 s, so a companion who had reached
// their door stood there up to 2 s before being seated, and the people who don't fit waited for the next pass to
// be told. Every 0.4 s, for a car you're sitting in: a companion simply following you (not fighting, not held by
// another action, not waiting, not off on their own), on foot, at their seat's door or right against the car,
// takes the seat at once (the same seat and the same check maintainComps uses). Nothing else is done here.
// (2.1.88) Riders in the other car after you (the overflow car, Follow in car: OFCAR) shoot out of it, as your own
// passengers do (2.1.28): the companion loop skips those cars, so they sat there through every fight. Every 1 s,
// each armed rider (not the driver): you in a fight, the one the same choice as your passengers makes
// (foeOfPlayer); else anyone fighting them or another companion within 70 m in plain view. The drive-by task
// keeps the car's driver driving. Same settings: "Companions join your fights" and "Companions shoot from the car".
void ofCarShootTick(uint64_t now) {
    if (!g_carShoot || !g_compFight || !nativeOk(N_DRIVE_BY) || !nativeOk(N_SEAT_PED)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || PED::IS_PED_DEAD_OR_DYING(me, TRUE)) return;
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    bool meFight = PED::IS_PED_IN_COMBAT(me, Entity{}) != FALSE;
    for (auto& c : g_comp) {
        if (!c.ped.valid() || !c.ofCar || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        if (!PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE) || now < c.dbAt) continue;
        c.dbAt = now + 1000;
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(c.ped, FALSE);
        if (!veh.valid() || vh::invoke<Entity>(N_SEAT_PED, veh, -1) == c.ped || !gunOf(c.ped)) continue;
        Vector3 cp = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
        if (c.dbUntil && now < c.dbUntil && c.foe.valid() && ENTITY::DOES_ENTITY_EXIST(c.foe) && !foeDown(c.foe) &&
            dist3(ENTITY::GET_ENTITY_COORDS(c.foe, FALSE), cp) < 70.f) continue;  // still on a good one
        Entity foe;
        if (meFight) foe = foeOfPlayer(me, mc, cp, c.ped);
        if (foe.valid() && (foe == me || findComp(foe) || dist3(ENTITY::GET_ENTITY_COORDS(foe, FALSE), cp) >= 70.f)) foe = Entity{};
        if (!foe.valid()) {
            float bd = 70.f;
            for (int i = 0; i < g_pedCount; ++i) {
                Entity e = g_peds[i];
                if (!e.valid() || e == me || findComp(e) || !ENTITY::DOES_ENTITY_EXIST(e) || foeDown(e) || !PED::IS_PED_IN_COMBAT(e, Entity{})) continue;
                bool onUs = PED::IS_PED_IN_COMBAT(e, me) != FALSE;
                for (auto& k : g_comp) if (!onUs && k.ped.valid() && ENTITY::DOES_ENTITY_EXIST(k.ped) && PED::IS_PED_IN_COMBAT(e, k.ped)) onUs = true;
                if (!onUs) continue;
                float d = dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), cp);
                if (d >= bd) continue;
                if (nativeOk(N_LOS_ENTITY) && !ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(c.ped, e, 17, FALSE)) continue;
                bd = d; foe = e;
            }
        }
        if (!foe.valid()) { c.dbUntil = 0; continue; }
        driveBy(c.ped, foe);
        c.foe = foe; c.foeAt = now; c.dbUntil = now + 6000;
        static uint64_t s_logAt;
        if (now - s_logAt > 10000) { s_logAt = now; logLine("ViceNet: a rider in the other car after you is shooting out of it"); }
    }
}

// (2.1.88) A companion's target, looked at again every 0.5 s in a fight (it was once per 2 s companion pass):
// the one they're on is down (dead, dying, writhing, knocked out), or someone clearly better by foeScore (nearer,
// shooting, armed, in sight: 3 m or more better), and they switch at once. Only companions simply fighting on
// foot near you (not aiming on an order, not held, not waiting, not in a car).
void compFoeTick(uint64_t now) {
    if (!g_compFight) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || PED::IS_PED_DEAD_OR_DYING(me, TRUE)) return;
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    FoeCtx fc = foeCtx(me, mc);
    for (auto& c : g_comp) {
        if (!c.ped.valid() || c.ofCar || c.waiting || (c.busyUntil && now < c.busyUntil) || (c.breakUntil && now < c.breakUntil)) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE) || aimingNow(c.ped)) continue;
        if (PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE) || !PED::IS_PED_IN_COMBAT(c.ped, Entity{}) || PED::IS_PED_IN_COMBAT(c.ped, me)) continue;
        Vector3 cp = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
        if (dist3(cp, mc) > 60.f) continue;
        bool down = !c.foe.valid() || foeDown(c.foe);
        Entity nf = foeOfPlayer(me, mc, cp, c.ped);
        if (!nf.valid() || nf == c.foe || findComp(nf)) continue;
        if (!down) {
            float cur = foeScore(fc, c.foe, cp, c.ped), nw = foeScore(fc, nf, cp, c.ped);
            if (cur >= 0.f && nw + 3.f >= cur) continue;
        }
        TASK::TASK_COMBAT_PED(c.ped, nf, 0, 16, 0, 0);
        PED::SET_PED_KEEP_TASK(c.ped, TRUE);
        c.foe = nf; c.foeAt = now; c.fightAt = now + 1000;
    }
}

// (2.1.88) You aimed at a companion by accident and they aimed back and shot at you: the game's threat reaction to
// being aimed at puts them in combat with you, and the check for that ran once per 2 s companion pass, long
// enough for shots. Now every frame: a companion in combat with you is taken off you at once (back on their foe,
// if they have one standing) - at most every 0.3 s per companion; and while your aim is on one of them, their
// side and yours are made friends right away (as the 2 s check does), so the game has no reason to react.
void offMeTick(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid()) return;
    int pi = PLAYER::GET_PLAYER_INDEX();
    Entity aimed;
    if (PLAYER::IS_PLAYER_FREE_AIMING(pi)) PLAYER::GET_ENTITY_PLAYER_IS_FREE_AIMING_AT(pi, reinterpret_cast<Any>(&aimed));
    for (auto& c : g_comp) {
        if (!c.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        if (aimed.valid() && aimed == c.ped && now >= c.offMeAt && nativeOk(N_REL_GROUPS) && nativeOk(N_GROUP_HASH)) {
            uint32_t side = uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(c.ped)), mine = uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(me));
            uint32_t prel = partnerRelNow(me);
            if (side && mine && side != mine && prel && side == prel) {  // their own group (your partner's): never one strangers share
                PED::SET_RELATIONSHIP_BETWEEN_GROUPS(0, side, mine);
                PED::SET_RELATIONSHIP_BETWEEN_GROUPS(0, mine, side);
            }
        }
        if (now < c.offMeAt || !PED::IS_PED_IN_COMBAT(c.ped, me)) continue;
        c.offMeAt = now + 300;
        TASK::CLEAR_PED_TASKS(c.ped, TRUE, FALSE);
        if (c.foe.valid() && c.foe != me && ENTITY::DOES_ENTITY_EXIST(c.foe) && !foeDown(c.foe) && !findComp(c.foe))
            TASK::TASK_COMBAT_PED(c.ped, c.foe, 0, 16, 0, 0);
        static uint64_t s_logAt;
        if (now - s_logAt > 5000) { s_logAt = now; logLine("ViceNet: a companion went for you (aimed at, or the game's reaction): taken off you at once"); }
    }
}

void boardTick() {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || !nativeOk(N_INTO_VEH) || !nativeOk(N_SEAT_PED)) return;
    if (!PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) return;
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    if (!veh.valid() || !ENTITY::DOES_ENTITY_EXIST(veh) || scriptRide(veh)) return;
    int vcls = nativeOk(N_VEH_CLASS_E) ? vh::invoke<int>(N_VEH_CLASS_E, veh) : -1;
    if (vcls == 14 || vcls == 15 || vcls == 16) return;  // boats, helicopters, planes: maintainComps seats them
    bool meSeated = false;
    for (int s2 = -1; s2 < 4 && !meSeated; ++s2) meSeated = vh::invoke<Entity>(N_SEAT_PED, veh, s2) == me;
    if (!meSeated) return;
    uint64_t now = nowMs();
    int slot = 0;
    for (auto& c : g_comp) {
        if (!c.ped.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;  // not counted, as in maintainComps
        int mySlot = slot++;
        if (c.ofCar || c.waiting || c.boat.valid() || (c.busyUntil && now < c.busyUntil) || c.outUntil || c.freeUntil) continue;
        if (PED::IS_PED_IN_COMBAT(c.ped, Entity{}) || PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE) || aimingNow(c.ped)) continue;
        int rank = boardRank(veh, mySlot);
        if (rank >= freeSeatCount(veh)) continue;
        int seat = freeSeatN(veh, rank);
        if (seat < 0) continue;
        Vector3 vp = ENTITY::GET_ENTITY_COORDS(veh, FALSE);
        float vh_ = ENTITY::GET_ENTITY_HEADING(veh);
        float vfx = -fsin(vh_), vfy = fsin(vh_ + 1.5707963f), vrx = vfy, vry = -vfx;
        float side = (seat % 2 == 0) ? 1.f : -1.f, along = seat == 0 ? 0.3f : -0.9f;
        Vector3 door = vp; door.x += vrx * side * 1.7f + vfx * along; door.y += vry * side * 1.7f + vfy * along;
        Vector3 cp = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
        float dd = (cp.x - door.x) * (cp.x - door.x) + (cp.y - door.y) * (cp.y - door.y);
        float dv = (cp.x - vp.x) * (cp.x - vp.x) + (cp.y - vp.y) * (cp.y - vp.y);
        float dz = cp.z - vp.z; if (dz < 0) dz = -dz;
        if ((dd < 2.6f * 2.6f || dv < 3.4f * 3.4f) && dz < 3.f) {
            TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
            markWarped(c.ped);
            vh::invoke<void>(N_INTO_VEH, c.ped, veh, seat);
            joinGroupNow(c.ped);
            logLine("ViceNet: a companion at your car took their seat");
        }
    }
}

// (2.0.59) Walking with you, more naturally. Every 0.4 s, for companions who are simply walking with you (no car,
// no fight, not busy, waiting, off somewhere or in an emote):
//   - you stand still (1.2 s) and they're within 5.5 m: they stop where they are and turn to face you, instead of
//     circling round to a spot behind you every time you turn on the spot; they set off again when you walk on
//     or they're more than 7 m away;
//   - you walk: they keep to the side of you they're already on (with two or more, ordered left to right as they
//     are, so nobody crosses over), changing spots at most every 3 s;
//   - the follow task is only given again when it ended, is about to run out, their spot changed or the pace did.
uint64_t g_meStillSince;

// (2.2.35) the locomotion debug line: a companion's nav mode, distance to you and to their spot, whether something
// is between you, the recovery step, single file; sent when the mode changes and every 3 s otherwise (Debug →
// Locomotion on the dashboard). Only for modes reached at the end of the loop (the ones that "continue" early
// report on their next pass through).
void navReport(Companion& c, float d, float toSpot, bool sep, uint64_t now) {
    static uint64_t lastAt[8]; static uint8_t lastMode[8];
    int k = int(&c - g_comp); if (k < 0 || k >= 8) return;
    if (c.navMode == lastMode[k] && now - lastAt[k] < 3000) return;
    lastMode[k] = c.navMode; lastAt[k] = now;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("compnav"); o.key("id"); o.id(c.ped); o.key("mode"); o.str(navModeName(c.navMode));
    o.ki("d10", int64_t(d * 10)); o.ki("spot10", int64_t(toSpot * 10)); o.ki("sep", sep ? 1 : 0); o.ki("stuck", c.stuckN);
    o.ki("single", c.single ? 1 : 0); o.ki("trail", c.rt ? 1 : 0); o.ch('}');
    sendLine();
}
void maintainFootFollow(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid()) return;
    if (!PED::IS_PED_DEAD_OR_DYING(me, TRUE)) trailAdd(ENTITY::GET_ENTITY_COORDS(me, FALSE));  // (2.0.75)
    if (PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) { g_meStillSince = 0; return; }
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    float v = ENTITY::GET_ENTITY_SPEED(me);
    bool liftEnded = false;
    {  // (2.2.26) a lift
        if (g_liftAt && now > g_liftAt) {
            float dt = float(now - g_liftAt) / 1000.f;
            float vz = (mc.z - g_liftZ) / dt; if (vz < 0) vz = -vz;
            float hx = mc.x - g_liftX, hy = mc.y - g_liftY, hs = __builtin_sqrtf(hx * hx + hy * hy) / dt;
            bool ladder = nativeOk(N_IS_CLIMBING) && vh::invoke<bool>(N_IS_CLIMBING, me);
            if (dt < 2.f && vz > 0.5f && hs < 0.6f && !ladder && !PED::IS_PED_RAGDOLL(me)) {
                if (!g_liftOn) logLine("ViceNet: you're in a lift: companions with you stand still until it stops");
                g_liftOn = true; g_liftUntil = now + 4000;
            }
        }
        if (g_liftOn && now >= g_liftUntil) { g_liftOn = false; liftEnded = true; }
        g_liftZ = mc.z; g_liftX = mc.x; g_liftY = mc.y; g_liftAt = now;
        if (!g_liftOn && now - g_liftUntil > 5000)  // never left unhurtable (someone not walking with you at the end)
            for (auto& c : g_comp) if (c.liftInv) { c.liftInv = false; if (c.ped.valid() && ENTITY::DOES_ENTITY_EXIST(c.ped)) ENTITY::SET_ENTITY_INVINCIBLE(c.ped, FALSE); }
    }
    if (v < 0.5f) { if (!g_meStillSince) g_meStillSince = now; } else g_meStillSince = 0;
    bool still = g_meStillSince && now - g_meStillSince >= 1200;
    bool walking = v > 1.0f;
    // (2.0.69) you in cover: going into cover starts it; it lasts while you stay near that spot (sliding along it,
    // peeking and aiming from it). You crouching (the game's ducking state): they crouch with you when you stop.
    if (nativeOk(N_GOING_COVER) && vh::invoke<int>(N_GOING_COVER, me) != 0) { g_coverAt = now; g_coverX = mc.x; g_coverY = mc.y; }
    if (g_coverAt && nativeOk(N_AIM_COVER) && vh::invoke<int>(N_AIM_COVER, me) != 0) g_coverAt = now;
    if (g_coverAt) {
        float cdx = mc.x - g_coverX, cdy = mc.y - g_coverY;
        if (cdx * cdx + cdy * cdy > 16.f || v > 2.5f || now - g_coverAt > 120000) g_coverAt = 0;
    }
    bool inCover = g_coverAt != 0;
    bool crouching = nativeOk(N_DUCKING) && vh::invoke<bool>(N_DUCKING, me);
    float h = ENTITY::GET_ENTITY_HEADING(me);  // radians
    float fx = -fsin(h), fy = fsin(h + 1.5707963f), rx = fy, ry = -fx;
    // who's walking with you, and how far to your right each of them is
    Companion* list[8]; float lat[8]; int n = 0;
    for (auto& c : g_comp) {
        if (!c.ped.valid() || !c.footOk || n >= 8 || handHeld(c.ped)) continue;  // footOk may be from before the hands joined
        if (c.talkUntil) continue;  // (2.2.26) off talking to someone: maintainComps ends it when it's over
        if (locoBusy(c.ped)) continue;  // (2.2.26) the locomotion controller is walking them somewhere: following waits
        if (!ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) continue;
        if (PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE) || PED::IS_PED_IN_COMBAT(c.ped, Entity{}) || emoting(c.ped)) continue;
        Vector3 pc = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
        list[n] = &c; lat[n] = (pc.x - mc.x) * rx + (pc.y - mc.y) * ry; ++n;
    }
    if (!n) return;
    // spots for that many, ordered left to right; the i-th companion from the left takes the i-th spot
    Vector3 spots[8];
    for (int i = 0; i < n; ++i) spots[i] = formOffset(i, n);
    bool sided = g_formKind == 0 || g_formKind == 1 || g_formKind == 3;
    int order[8];
    for (int i = 0; i < n; ++i) order[i] = i;
    if (sided) {
        for (int i = 1; i < n; ++i) for (int j = i; j > 0 && lat[order[j]] < lat[order[j - 1]]; --j) { int t = order[j]; order[j] = order[j - 1]; order[j - 1] = t; }
        for (int i = 1; i < n; ++i) for (int j = i; j > 0 && spots[j].x < spots[j - 1].x; --j) { Vector3 t = spots[j]; spots[j] = spots[j - 1]; spots[j - 1] = t; }
    }
    for (int i = 0; i < n; ++i) {
        Companion& c = *list[order[i]];
        Vector3 cpos = ENTITY::GET_ENTITY_COORDS(c.ped, FALSE);
        float d = dist3(cpos, mc);
        {  // (2.2.26) the lift: those riding with you stand still and can't be hurt; at the end, put beside you if
           // they were left above or below
            float lx = cpos.x - mc.x, ly = cpos.y - mc.y, lz = cpos.z - mc.z; if (lz < 0) lz = -lz;
            bool across = lx * lx + ly * ly <= 4.f * 4.f;
            if (liftRiding(now) && (across || c.liftInv)) {
                if (!c.liftInv) { c.liftInv = true; ENTITY::SET_ENTITY_INVINCIBLE(c.ped, TRUE); clearFeet(c.ped); }
                if (now - c.liftStillAt > 3000) { c.liftStillAt = now; TASK::TASK_STAND_STILL(c.ped, 4000); }
                c.idle = true; c.movedAt = now; c.goodAt = now; c.progAt = now;
                continue;
            }
            if (c.liftInv) {
                if (lz > 3.f && nativeOk(N_SET_COORDS)) {
                    Vector3 to;
                    if (!floorSpot(mc, to)) { to = mc; to.x += rx * (order[i] % 2 ? -0.8f : 0.8f); to.y += ry * (order[i] % 2 ? -0.8f : 0.8f); }
                    to.z += 0.2f;
                    if (landSafe(mc, to)) {  // (2.2.35) ground under it, or not moved
                        markWarped(c.ped);
                        ENTITY::SET_ENTITY_COORDS(c.ped, to, FALSE, FALSE, FALSE, FALSE, 0.f);
                        logLine("ViceNet: a companion left above or below you in a lift was put beside you");
                    }
                }
                if (now - g_liftUntil > 3000 || liftEnded) {  // can be hurt again a moment after the ride
                    c.liftInv = false; ENTITY::SET_ENTITY_INVINCIBLE(c.ped, FALSE);
                    c.idle = false; followTask(c.ped, me, int(order[i]));
                }
                continue;
            }
        }
        // (2.2.31) crouched is a posture, not standing still. You crouched (or in cover):
        //  - not moving: they come in close (a spot beside you, on the route planner) and crouch there (2.0.69)
        //  - moving: they keep following you on the game's navigation, crouched where the game lets a ped keep
        //    the crouch while walking (tried once a session: TASK_CROUCH, then the follow task, then IS_PED_DUCKING
        //    on them while they walk; if the crouch doesn't survive the follow they walk upright, and crouch again
        //    when you stop); never crouch-stand-crouch on every step
        //  - you stand up: they get up and follow as usual
        bool sneakNow = (crouching || inCover) && d <= 25.f && nativeOk(N_TASK_CROUCH);
        if (sneakNow && v < 0.6f) {
            if (c.sneakMove) {  // were following you crouched, you stopped: they stop and crouch where they are
                c.sneakMove = false; c.idle = true; c.crouched = true;
                if (!(nativeOk(N_DUCKING) && vh::invoke<bool>(N_DUCKING, c.ped))) { clearFeet(c.ped); vh::invoke<void>(N_TASK_CROUCH, c.ped, -1); }
                continue;
            }
            float side = (order[i] % 2 ? -1.f : 1.f) * (1.1f + 0.7f * float(order[i] / 2));
            Vector3 spot = mc; spot.x += rx * side - fx * 0.6f; spot.y += ry * side - fy * 0.6f;
            float ds = dist3(cpos, spot);
            if (ds > 1.6f && !c.crouched) {
                if (now - c.coverAt > 1500 && nativeOk(N_NAV_TO_COORD)) {
                    c.coverAt = now;
                    vh::invoke<void>(N_NAV_TO_COORD, c.ped, spot, d > 8.f ? 2.0f : 1.0f);
                }
                c.idle = true;
                continue;
            }
            if (!c.crouched) {
                c.crouched = true; c.idle = true;
                clearFeet(c.ped);
                vh::invoke<void>(N_TASK_CROUCH, c.ped, -1);
            }
            continue;
        }
        if (sneakNow) {  // you're moving crouched
            if (!c.sneakMove) {
                c.sneakMove = true; c.crouched = true; c.idle = false; c.movedAt = now; c.progAt = now;
                if (g_crouchMoveOK != 0 && !(nativeOk(N_DUCKING) && vh::invoke<bool>(N_DUCKING, c.ped))) vh::invoke<void>(N_TASK_CROUCH, c.ped, -1);
                followTask(c.ped, me, int(order[i]));  // the follow on top, no clearing in between
                c.crouchTryAt = now;
            } else if (g_crouchMoveOK < 0 && c.crouchTryAt && now - c.crouchTryAt > 1500 && ENTITY::GET_ENTITY_SPEED(c.ped) > 0.5f && nativeOk(N_DUCKING)) {
                g_crouchMoveOK = vh::invoke<bool>(N_DUCKING, c.ped) ? 1 : 0;
                c.crouchTryAt = 0;
                logLine(g_crouchMoveOK ? "ViceNet: a companion keeps the crouch while following you: companions sneak along with you"
                                       : "ViceNet: in this build the crouch doesn't carry into a companion's walk: they walk upright while you sneak and crouch when you stop");
            }
        } else if (c.crouched) {  // you stood up: they get up and follow
            c.crouched = false; c.sneakMove = false; c.idle = false; c.movedAt = now;
            clearFeet(c.ped);
            followTask(c.ped, me, int(order[i]));
            continue;
        }
        // (2.2.26) just out of a car: off the road to their spot beside you, even if you're standing right there.
        // Rosario got out and stood in the middle of the road: you were within 7 m and not walking, which counted
        // as "standing with you", so nothing moved her.
        if (c.inVehAt && c.inVehAt != c.exitSeen && now - c.inVehAt < 6000) {
            c.exitSeen = c.inVehAt; c.exitWalkUntil = now + 5000; c.idle = false; c.movedAt = now; c.progAt = now; c.bestD = d;
            followTask(c.ped, me, int(order[i]));
            continue;
        }
        // (2.2.35) separated from you though close: another interior, no line of sight, or another level. Close
        // isn't "with you": 2 m away on the other side of a wall or a car door they were left standing for good.
        bool sep = false;
        {
            float sz = cpos.z - mc.z; if (sz < 0) sz = -sz;
            int myI = nativeOk(N_INTERIOR_OF) ? INTERIOR::GET_INTERIOR_FROM_ENTITY(me) : 0;
            int thI = nativeOk(N_INTERIOR_OF) ? INTERIOR::GET_INTERIOR_FROM_ENTITY(c.ped) : 0;
            sep = sz > 2.2f || myI != thI || (nativeOk(N_LOS_ENTITY) && !ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(c.ped, me, 17, FALSE));
            if (!sep) c.sepAt = 0; else if (!c.sepAt) c.sepAt = now;
        }
        // their formation spot in the world, and how far they are from it (progress is judged by this, not by
        // the distance to you)
        float hh0 = ENTITY::GET_ENTITY_HEADING(me);  // radians in this build
        float fx0 = -fsin(hh0), fy0 = fsin(hh0 + 1.5707963f), rx0 = fy0, ry0 = -fx0;
        Vector3 offU = c.hasSlot ? v3(c.sx, c.sy, 0.f) : spots[i];
        Vector3 spotW = v3(mc.x + rx0 * offU.x + fx0 * offU.y, mc.y + ry0 * offU.x + fy0 * offU.y, mc.z);
        float toSpot = __builtin_sqrtf((cpos.x - spotW.x) * (cpos.x - spotW.x) + (cpos.y - spotW.y) * (cpos.y - spotW.y));
        // standing with you (and really with you: not on the other side of something for more than 2 s)
        bool withYou = !sep || (c.sepAt && now - c.sepAt < 2000);
        if (still && withYou && now >= c.exitWalkUntil && (d <= 5.5f || (c.idle && d <= 7.f))) {
            c.navMode = NM_ARRIVED;
            if (!c.idle) {
                c.idle = true;
                c.faceAt = now + 8000;
                clearFeet(c.ped);
                if (nativeOk(N_TURN_TO_FACE)) turnToFace(c.ped, me, 2000);
            } else if (now >= c.faceAt) {
                c.faceAt = now + 8000;
                if (nativeOk(N_TURN_TO_FACE) && ENTITY::GET_ENTITY_SPEED(c.ped) < 0.3f) turnToFace(c.ped, me, 2000);
            }
            continue;
        }
        if (c.idle && withYou && !walking && d <= 7.f && now >= c.exitWalkUntil) continue;  // you're only shuffling about: they stay put
        bool wasIdle = c.idle;
        c.idle = false;
        // (2.0.68, 2.0.69) getting to you. The follow task steers toward its spot beside you, so it can stay pressed
        // against a wall, a fence or a car, and it doesn't take ladders or stairs to another level. So:
        //  - you're on another level (more than 2.2 m up or down): the game's route planner takes them to you
        //    (TASK_NAV_TO_ENTITY: the navigation mesh, with its stairs, ladders and climb-overs);
        //  - not moving for 2 s while more than 4 m from you: first they try to climb or vault what's in front of
        //    them (the game's climb task: nothing climbable, nothing happens), then, still stuck, the route planner;
        //  - once they're with you again (close, same level), the follow task.
        {
            float dz = cpos.z - mc.z; if (dz < 0) dz = -dz;
            // (2.1.10) stuck for good: 20 s without getting 2 m closer to you, standing still against a fence or a
            // wall while more than 6 m away (everything below tried and failed). Then the catch-up (only when
            // catch-up teleports are on): onto your own path behind you, or 2 m behind you.
            if (!c.goodAt || d < c.goodD - 2.f || d <= 5.f) { c.goodD = d; c.goodAt = now; }
            if (c.rt && now - c.rtProg < 5000) c.goodAt = now;  // walking your path: that's progress
            // (2.1.53) not within 15 s of getting out of a car: the time they sat in it counted as "stuck", and the
            // moment they got out they were put somewhere on the road you'd driven (9 times in one session)
            if (d > 6.f && now - c.goodAt > 20000 && now - c.inVehAt > 15000 && ENTITY::GET_ENTITY_SPEED(c.ped) < 1.f && g_warpDist > 0.f && nativeOk(N_SET_COORDS)) {
                Vector3 to;
                if (!trailBehind(mc, to) && !floorSpot(mc, to)) { float hh = ENTITY::GET_ENTITY_HEADING(me); to = mc; to.x += fsin(hh) * 2.f; to.y -= fsin(hh + 1.5707963f) * 2.f; }
                if (!landSafe(mc, to)) { c.goodAt = now; logLine("ViceNet: a stuck companion had no safe ground near you to be put on: left where they are"); continue; }  // (2.2.35)
                TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                markWarped(c.ped);
                ENTITY::SET_ENTITY_COORDS(c.ped, to, FALSE, FALSE, FALSE, FALSE, 0.f);
                c.goodAt = now; c.goodD = 0; c.rt = false; c.navFar = false; c.navUp = false; c.unstuckUntil = 0; c.movedAt = now; c.px = to.x; c.py = to.y;
                followTask(c.ped, me, int(order[i]));
                logLine("ViceNet: a companion stuck for 20 s was brought onto your path");
                continue;
            }
            float mv = (cpos.x - c.px) * (cpos.x - c.px) + (cpos.y - c.py) * (cpos.y - c.py);
            if (!c.movedAt || mv > 0.8f * 0.8f) { c.px = cpos.x; c.py = cpos.y; c.movedAt = now; c.climbTried = false; }
            float mbr = d > 15.f ? 2.0f : 1.4f;
            // (2.0.75) progress: the closest they've got to you; no metre gained in 3 s counts as stuck too (sliding
            // along a wall or fence still moves them, so "not moving" alone missed it)
            // (2.2.35) "arrived" is being at their spot with nothing between you, not merely being within 4-5 m
            bool atSpot = toSpot < 1.6f && !sep;
            if (!c.progAt || d < c.bestD - 1.f || atSpot) { c.bestD = d; c.progAt = now; }
            if (!atSpot && d > 1.8f && now - c.progAt > 3000 && v < 2.5f) { c.movedAt = now - 2500; c.progAt = now; c.bestD = d; }
            // (2.0.75) more than 12 m from you: the game's route planner the whole way (around buildings, fences, cars,
            // up and down stairs), not the follow task steering straight at its spot; the follow task again within 8 m
            // (2.0.80) doors and interiors: you on the other side of a wall or a door from them (no line of sight),
            // in another interior than them, or inside anywhere (rooms and corridors are too tight for the follow
            // task's straight line): the route planner from 4 m, through the doors
            bool blocked = false;
            {  // (2.2.35) at any distance (it was only checked past 3.5 m)
                int myInt = nativeOk(N_INTERIOR_OF) ? INTERIOR::GET_INTERIOR_FROM_ENTITY(me) : 0;
                int theirInt = nativeOk(N_INTERIOR_OF) ? INTERIOR::GET_INTERIOR_FROM_ENTITY(c.ped) : 0;
                blocked = myInt != theirInt || myInt != 0 || (nativeOk(N_LOS_ENTITY) && !ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(c.ped, me, 17, FALSE));
            }
            float farAt = blocked ? 4.f : 12.f, nearAt = blocked ? 2.5f : 8.f;
            // (2.1.7) the way you went. The route planner toward you often can't find the door you took into a
            // building or the ladder you climbed, and the follow task walks them into walls. When you're behind a
            // wall or a door from them, in another interior, or they're stuck, they walk YOUR path: crumb by crumb
            // (one every 2 m, and at every 1.5 m up or down), each on the route planner, so they go through the
            // same doorway and to the same ladder. A crumb that goes straight up or down (a ladder) they can't
            // climb by task: once they're at the bottom (or top), stuck there for 3 s, they're put on the next
            // crumb, as if they'd climbed it - only if catch-up teleports are on (FORM's 6th field above 0).
            // Back to the follow task when they're within 3.5 m of you with nothing in between, after 45 s, or
            // when your path ran out.
            if (c.rt) {
                c.navMode = NM_TRAIL;
                Trail cur, nx;
                bool done = d < 3.5f && !sep;  // (2.2.35) not while something is between you, however close
                if (!done && (now - c.rtSince > 45000 || !trailAt(c.rtSeq, cur))) {
                    uint32_t k = trailRouteStart(cpos, d);
                    if (!k || now - c.rtSince > 45000) done = true; else { c.rtSeq = k; trailAt(k, cur); }
                }
                if (!done && !trailAt(c.rtSeq + 1, nx)) done = true;  // at your newest crumb: you're right there
                if (!done) {  // (2.1.74) you came back toward them: your path from here is now the long way round
                    float left = trailLeft(c.rtSeq);
                    if (left > 2.f * d + 15.f) done = true;
                }
                if (done) {
                    c.rt = false; c.movedAt = now; c.progAt = now; c.bestD = d;
                    followTask(c.ped, me, int(order[i]));
                    continue;
                }
                float hx = cpos.x - nx.x, hy = cpos.y - nx.y, hz = cpos.z - nx.z; if (hz < 0) hz = -hz;
                float h2 = hx * hx + hy * hy;
                if (h2 < 1.6f * 1.6f && hz < 1.8f) {  // reached it: the next one
                    c.rtSeq++; c.rtProg = now; c.rtBest = 1e9f; c.rtSkips = 0;
                    continue;
                }
                float sz = nx.z - cur.z; if (sz < 0) sz = -sz;
                float sxy = (nx.x - cur.x) * (nx.x - cur.x) + (nx.y - cur.y) * (nx.y - cur.y);
                bool ladder = sz > 1.8f && sxy < 3.f * 3.f;
                if (h2 < c.rtBest - 0.5f) { c.rtBest = h2; c.rtProg = now; }
                if (ladder) {
                    float bx = cpos.x - cur.x, by = cpos.y - cur.y;
                    bool atFoot = bx * bx + by * by < 2.5f * 2.5f;
                    // (2.1.58) put where you stepped OFF the ladder (the first crumb after the climb that has
                    // ground under it), not on a crumb dropped on the ladder itself: that's beside the ladder, in
                    // the air, and they fell. Still on the ladder (no step-off yet): they wait at the foot.
                    Trail off; uint32_t offSeq = c.rtSeq + 1; bool offOk = false;
                    for (int g = 0; g < 24; ++g) {
                        Trail t2;
                        if (!trailAt(offSeq, t2)) break;
                        if (!t2.climb) { off = t2; offOk = true; break; }
                        ++offSeq;
                    }
                    Vector3 offV = v3(off.x, off.y, off.z);
                    if (atFoot && offOk && now - c.rtProg > 3000 && g_warpDist > 0.f && nativeOk(N_SET_COORDS) && landSafe(offV, offV)) {  // (2.2.35)
                        TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
                        markWarped(c.ped);
                        ENTITY::SET_ENTITY_COORDS(c.ped, offV, FALSE, FALSE, FALSE, FALSE, 0.f);
                        c.rtSeq = offSeq; c.rtProg = now; c.rtBest = 1e9f; c.px = off.x; c.py = off.y; c.movedAt = now;
                        logLine("ViceNet: a companion followed you up/down a ladder (put where you stepped off it)");
                        continue;
                    }
                    if (!atFoot && (c.rtSent != c.rtSeq || now - c.rtAt > 3000) && nativeOk(N_NAV_TO_COORD)) {
                        c.rtSent = c.rtSeq; c.rtAt = now;
                        vh::invoke<void>(N_NAV_TO_COORD, c.ped, v3(cur.x, cur.y, cur.z), mbr);  // to the foot of it
                    }
                    continue;
                }
                if (now - c.rtProg > 4000) {  // no closer for 4 s: that crumb is skipped (3 in a row: back to the planner)
                    c.rtProg = now; c.rtBest = 1e9f;
                    if (++c.rtSkips > 3) { c.rt = false; c.unstuckUntil = 0; c.navFar = false; c.movedAt = now - 2500; continue; }
                    c.rtSeq++;
                    continue;
                }
                if ((c.rtSent != c.rtSeq || now - c.rtAt > 3000) && nativeOk(N_NAV_TO_COORD)) {
                    c.rtSent = c.rtSeq; c.rtAt = now;
                    vh::invoke<void>(N_NAV_TO_COORD, c.ped, v3(nx.x, nx.y, nx.z), d > 15.f ? 2.0f : mbr);
                    PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                }
                continue;
            }
            bool stuckNow = !atSpot && d > 1.8f && now - c.movedAt > 2000 && c.climbTried;
            // (2.2.35) separated from you by a wall or a door even close by: your path (through the same doorway)
            if (nativeOk(N_NAV_TO_COORD) && ((((blocked && d > 4.f) || (sep && c.sepAt && now - c.sepAt > 2000)) && d < 60.f) || stuckNow) && now - c.rtSince > 6000) {
                if (uint32_t k = trailRouteStart(cpos, d)) {
                    c.rt = true; c.rtSeq = k; c.rtSent = 0; c.rtSince = now; c.rtProg = now; c.rtBest = 1e9f; c.rtSkips = 0;
                    c.navFar = false; c.navUp = false; c.unstuckUntil = 0;
                    clearFeet(c.ped);
                    continue;
                }
            }
            if (!c.navUp && !c.unstuckUntil && nativeOk(N_NAV_TO_ENTITY) && (d > farAt || (c.navFar && d > nearAt))) {
                c.navMode = NM_ROUTE;
                if (!c.navFar || now - c.navAt > 5000) {
                    c.navFar = true; c.navAt = now;
                    vh::invoke<void>(N_NAV_TO_ENTITY, c.ped, me, d > 25.f ? 2.0f : mbr, 0);
                    PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                }
                if (!atSpot && d > 1.8f && now - c.movedAt > 2000 && !c.climbTried && nativeOk(N_TASK_CLIMB)) {
                    c.climbTried = true; c.movedAt = now;
                    vh::invoke<void>(N_TASK_CLIMB, c.ped, FALSE);
                    c.navAt = now - 3500;  // the route planner again in a moment
                }
                continue;
            }
            if (c.navFar) {
                c.navFar = false; c.movedAt = now;
                followTask(c.ped, me, int(order[i]));
                continue;
            }
            if (dz > 2.2f && d > 3.f && nativeOk(N_NAV_TO_ENTITY)) {
                if (!c.navUp || now - c.navAt > 4000) {
                    c.navUp = true; c.navAt = now;
                    vh::invoke<void>(N_NAV_TO_ENTITY, c.ped, me, mbr, 0);
                    PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                }
                continue;
            }
            if (c.navUp) {  // same level again
                if (d > 6.f && now - c.navAt < 20000) continue;
                c.navUp = false; c.movedAt = now;
                followTask(c.ped, me, int(order[i]));
                continue;
            }
            if (c.unstuckUntil) {
                if (now < c.unstuckUntil && !atSpot) continue;  // routing around it (2.2.35: until at their spot, not just within 3.5 m)
                c.unstuckUntil = 0; c.movedAt = now;
                followTask(c.ped, me, int(order[i]));
                continue;
            }
            if (!atSpot && d > 1.8f && now - c.movedAt > 2000) {  // (2.2.35) at any range: 2 m away against a car is stuck too
                c.navMode = NM_RECOVER;
                // (2.2.35) the staged recovery's last step before any catch-up: your path, from where they are
                if (c.stuckN >= 3 && now - c.rtSince > 6000 && nativeOk(N_NAV_TO_COORD)) {
                    if (uint32_t k = trailRouteStart(cpos, d)) {
                        c.rt = true; c.rtSeq = k; c.rtSent = 0; c.rtSince = now; c.rtProg = now; c.rtBest = 1e9f; c.rtSkips = 0;
                        c.navFar = false; c.navUp = false; c.unstuckUntil = 0; c.stuckN++;
                        clearFeet(c.ped);
                        continue;
                    }
                }
                if (!c.climbTried && nativeOk(N_TASK_CLIMB)) {
                    c.climbTried = true; c.movedAt = now - 800;  // a second and a bit to climb, then the route planner
                    vh::invoke<void>(N_TASK_CLIMB, c.ped, FALSE);
                    continue;
                }
                c.stuckN++;
                c.movedAt = now;
                clearFeet(c.ped);
                // (2.1.74) every other try they first get clear of what holds them: 3 m to one side of the line to
                // you (left, then right next time) on the route planner, for 2.5 s, then the planner to you again.
                // The planner to you alone, again and again, left them pressed against the same car or post.
                if (c.stuckN % 2 == 0 && nativeOk(N_NAV_TO_COORD)) {
                    float tx = mc.x - cpos.x, ty = mc.y - cpos.y, tl = __builtin_sqrtf(tx * tx + ty * ty);
                    if (tl < 0.1f) tl = 0.1f;
                    // (2.2.35) the side step goes only to standable ground (not into the car or the wall they're
                    // against): this side, else the other, a little further, else the planner to you. A side that
                    // failed isn't tried again for 20 s (no back and forth between the same two spots).
                    if (now - c.sideAt > 20000) c.sideTried = 0;
                    bool went = false;
                    for (int tryN = 0; tryN < 4 && !went; ++tryN) {
                        float sgn = ((c.stuckN / 2 + tryN) % 2 == 0) ? 1.f : -1.f;
                        int bit = sgn > 0 ? 1 : 2;
                        float dist = tryN < 2 ? 3.f : 4.5f;
                        if (tryN < 2 && (c.sideTried & bit)) continue;
                        Vector3 side = cpos; side.x += -ty / tl * dist * sgn - tx / tl * 0.8f; side.y += tx / tl * dist * sgn - ty / tl * 0.8f;
                        if (!landSafe(cpos, side)) continue;
                        vh::invoke<void>(N_NAV_TO_COORD, c.ped, side, 1.4f);
                        c.sideTried |= bit; c.sideAt = now;
                        went = true;
                    }
                    if (went) c.unstuckUntil = now + 2500;
                    else { c.unstuckUntil = now + 5000; if (nativeOk(N_NAV_TO_ENTITY)) vh::invoke<void>(N_NAV_TO_ENTITY, c.ped, me, mbr, 0); }
                } else {
                    c.unstuckUntil = now + (c.stuckN > 3 ? 9000 : 5000);
                    if (nativeOk(N_NAV_TO_ENTITY)) vh::invoke<void>(N_NAV_TO_ENTITY, c.ped, me, mbr, 0);
                    else if (nativeOk(N_GO_ANY_MEANS)) TASK::TASK_GO_TO_COORD_ANY_MEANS(c.ped, mc, mbr, Entity{}, FALSE, 786603u, -1.f);
                }
                PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                {  // (2.1.74) in ViceNet's log, so a companion getting stuck can be seen there
                    Out& o = g_out; o.reset();
                    o.ch('{'); o.key("t"); o.str("compstuck"); o.key("id"); o.id(c.ped); o.ki("d", int64_t(d)); o.ki("try", c.stuckN);
                    o.key("how"); o.str(c.stuckN % 2 == 0 ? "side" : "planner"); o.ch('}');
                    sendLine();
                }
                continue;
            }
            if (atSpot) { c.stuckN = 0; c.sideTried = 0; }  // (2.2.35) at their spot, not merely within 6 m
            // (2.2.26) the 2.2.21 obstacle probes are gone: they replaced the follow task with the route planner or a
            // vault whenever a ray ahead hit something, even while the game was already steering round it (and they
            // read the heading as degrees: in this build it's radians, so they mostly looked the wrong way)
        }
        // their spot: kept for at least 3 s
        Vector3 want = spots[i];
        // (2.2.35) the formation is a preference: a spot that isn't standable ground (in a parked car, a wall, a
        // doorframe, a counter) or a narrow way (you inside, they outside) puts them in single file behind you;
        // back to their spot once it's been good ground for 4 s
        if (now - c.spotChkAt > 1500) {
            c.spotChkAt = now;
            Vector3 w = v3(mc.x + rx0 * want.x + fx0 * want.y, mc.y + ry0 * want.x + fy0 * want.y, mc.z);
            bool ok = (g_formKind == 2) || (!sep && navSpotOK(mc, w));
            if (!ok) { if (!c.single) logLine("ViceNet: a companion's formation spot isn't standable ground here: single file behind you"); c.single = true; c.singleAt = now; }
            else if (c.single && now - c.singleAt > 4000) c.single = false;
        }
        if (c.single) { want = v3(0.f, -g_formSpacing * float(i + 1), 0.f); c.navMode = NM_SINGLE; }
        else if (c.navMode != NM_RECOVER || atSpotNow(toSpot, sep)) c.navMode = NM_FORM;
        bool newSpot = !c.hasSlot || ((want.x != c.sx || want.y != c.sy) && (now - c.slotAt >= 3000 || c.single));
        if (newSpot) { c.sx = want.x; c.sy = want.y; c.hasSlot = true; c.slotAt = now; }
        int gait = followGait(me);
        if (d > 60.f) gait = 3; else if (d > 25.f && gait < 2) gait = 2;
        bool on = following(c.ped) && now - c.followAt < 50000;
        if (wasIdle || newSpot || !on || c.lastForm != g_formKind || c.lastGait != gait) followTask(c.ped, me, int(order[i]));
        navReport(c, d, toSpot, sep, now);
    }
}

// ---------------------------------------------------------------- voice banks (2.1.65)
// Which game voice bank a ped speaks with. The ambient-voice native returns a pointer on this build (and crashed),
// so it isn't used. Instead the game's line function (RVA 0x02A91C10, VISE's ambient-speech notes: its first
// argument is the speaker id, whose low 32 bits are the voice hash = joaat of the voice bank's file name) is hooked
// through VISE's hook API (ABI 1.6, "hooks"); the hook only copies the two arguments into a ring and jumps on to
// the game's own code, every register as it was. Each call is then paired with a ped whose line started at the same
// moment (trackSpeech), and only when it can't be anyone else: exactly one line start within 0.4 s of exactly one
// call. Off unless ViceNet.exe asks for it (VBANK 1).
extern "C" void vbankHook(bool on);
extern "C" void faceHookOn();
struct SpkEv { uint64_t spk, key, ms; };
SpkEv g_spk[64];
volatile uint32_t g_spkW, g_spkR;
extern "C" void* g_spkOrig;
void* g_spkOrig;
volatile bool g_spkOn;
extern "C" void vnSpkRecord(uint64_t spk, uint64_t key) {
    if (!g_spkOn) return;
    uint32_t i = __atomic_fetch_add(&g_spkW, 1, __ATOMIC_ACQ_REL) & 63;
    g_spk[i].ms = 0;  // marked unfinished while it's written
    g_spk[i].spk = spk;
    g_spk[i].key = key;
    __atomic_store_n(&g_spk[i].ms, GetTickCount64(), __ATOMIC_RELEASE);
}
// the detour: keep the four argument registers and xmm0-3, record, restore, then on to the game's function
__asm__(
    ".text\n"
    ".globl vnSpkDetour\n"
    "vnSpkDetour:\n"
    ".intel_syntax noprefix\n"
    "  push rcx\n  push rdx\n  push r8\n  push r9\n"
    "  sub rsp, 0x68\n"
    "  movdqu [rsp+0x20], xmm0\n  movdqu [rsp+0x30], xmm1\n  movdqu [rsp+0x40], xmm2\n  movdqu [rsp+0x50], xmm3\n"
    "  call vnSpkRecord\n"
    "  movdqu xmm0, [rsp+0x20]\n  movdqu xmm1, [rsp+0x30]\n  movdqu xmm2, [rsp+0x40]\n  movdqu xmm3, [rsp+0x50]\n"
    "  add rsp, 0x68\n"
    "  pop r9\n  pop r8\n  pop rdx\n  pop rcx\n"
    "  jmp qword ptr [rip+g_spkOrig]\n"
    ".att_syntax prefix\n");
extern "C" void vnSpkDetour();

struct LineStart { Entity ped; uint64_t ms; bool player; };
LineStart g_lstart[32];
uint32_t g_lstartW;
vise_handle_t g_spkHook;
bool g_spkHooked;
void vbankStart(const Entity& p, bool isPlayer) {
    if (!g_spkHooked || !g_spkOn) return;
    g_lstart[g_lstartW++ & 31] = LineStart{p, nowMs(), isPlayer};
}
// pairs calls at least 0.6 s old with the line starts around them; each call is looked at once
void vbankMatch() {
    if (!g_spkHooked || !g_spkOn || g_pipe == INVALID_HANDLE_VALUE) return;
    uint64_t now = nowMs();
    uint32_t w = __atomic_load_n(&g_spkW, __ATOMIC_ACQUIRE);
    if (w - g_spkR > 64) g_spkR = w - 64;  // fell behind: the oldest are gone
    while (g_spkR != w) {
        SpkEv e = g_spk[g_spkR & 63];
        uint64_t ems = __atomic_load_n(&g_spk[g_spkR & 63].ms, __ATOMIC_ACQUIRE);
        if (!ems) break;                // still being written
        if (now - ems < 600) break;     // line starts after it may still come
        ++g_spkR;
        int n = 0, near = 0;
        LineStart hit{};
        for (auto& l : g_lstart) {
            if (!l.ped.valid() || l.ms == 0) continue;
            int64_t dt = int64_t(l.ms) - int64_t(ems);
            if (dt < -400 || dt > 400) continue;
            ++n;
            hit = l;
        }
        if (n == 1) {  // and no other call around that line start
            for (uint32_t k = w - 64; k != w; ++k) {
                uint64_t m = __atomic_load_n(&g_spk[k & 63].ms, __ATOMIC_ACQUIRE);
                if (m && (int64_t(m) - int64_t(hit.ms)) > -400 && (int64_t(m) - int64_t(hit.ms)) < 400) ++near;
            }
        }
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("vbank");
        if (n == 1 && near == 1 && !hit.player) { o.key("id"); o.id(hit.ped); }
        o.ki("voice", int64_t(uint32_t(e.spk & 0xFFFFFFFFu)));
        o.ki("spkhi", int64_t(uint32_t(e.spk >> 32)));
        o.ki("key", int64_t(uint32_t(e.key & 0xFFFFFFFFu)));
        o.ki("starts", n); o.ki("calls", near); o.kb("player", n == 1 && hit.player);
        o.ch('}');
        sendLine();
    }
}

// ---------------------------------------------------------------- vanilla speech (logged, then muted)
struct SpeechTrack { Entity ped; bool on = false; uint32_t seen = 0; };
SpeechTrack g_track[48];
uint32_t g_frame;

void trackSpeech(const Entity& p, bool isPlayer) {
    bool on = AUDIO::IS_AMBIENT_SPEECH_PLAYING(p) != FALSE;
    SpeechTrack* t = nullptr;
    for (auto& x : g_track) if (x.ped.valid() && x.ped == p) { t = &x; break; }
    if (!t) {
        if (!on) return;
        for (auto& x : g_track) if (!x.ped.valid() || g_frame - x.seen > 600) { t = &x; *t = SpeechTrack{p, false, g_frame}; break; }
        if (!t) return;
    }
    t->seen = g_frame;
    if (on && !t->on) {
        vbankStart(p, isPlayer);  // (2.1.65) which voice bank said it: paired with the line function's speaker id
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("vspeech"); o.key("id"); o.id(p);
        o.ki("h", nativeOk(N_LAST_SPEECH) ? int64_t(uint32_t(AUDIO::_GET_LAST_PLAYED_SPEECH_FOR_PED(p))) : 0);
        o.kb("player", isPlayer); o.ch('}');
        sendLine();
    } else if (!on && t->on) {
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("vspeechend"); o.key("id"); o.id(p); o.ch('}');
        sendLine();
    }
    t->on = on;
}

// Speakers' positions and the camera, 25 times a second while ViceNet is voicing someone, so the companion can
// pan and fade the voice as the NPC and the camera move (the full snapshot only comes 4 times a second).
void sendSpeakerPos() {
    bool any = false;
    for (auto& sp : g_speaking) if (sp.valid()) { any = true; break; }
    if (!any) return;
    Vector3 cc = CAM::GET_FINAL_RENDERED_CAM_COORD();
    Vector3 cr = CAM::GET_FINAL_RENDERED_CAM_ROT(2);
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("spos"); o.ki("ms", int64_t(nowMs()));
    o.key("cam"); o.ch('{'); o.kf("x", cc.x); o.kf("y", cc.y); o.kf("z", cc.z); o.kf("rz", cr.z * RAD2DEG); o.kf("rx", cr.x * RAD2DEG); o.ch('}');
    {   // the player too: the camera looks at them, which gives where the camera faces whatever units the rotation uses
        Vector3 pp = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE);
        o.key("pl"); o.ch('{'); o.kf("x", pp.x); o.kf("y", pp.y); o.kf("z", pp.z); o.ch('}');
    }
    o.key("p"); o.ch('[');
    bool first = true;
    for (auto& sp : g_speaking) {
        if (!sp.valid() || !ENTITY::DOES_ENTITY_EXIST(sp)) continue;
        Vector3 c = ENTITY::GET_ENTITY_COORDS(sp, FALSE);
        if (!first) o.ch(',');
        first = false;
        o.ch('{'); o.key("id"); o.id(sp); o.kf("x", c.x); o.kf("y", c.y); o.kf("z", c.z + 0.6f); o.ch('}');
    }
    o.ch(']'); o.ch('}');
    sendLine();
}

bool g_sneaking;

// Standing close isn't a provocation (1.13): ambient peds right next to an unarmed, non-aiming player don't react
// to the game's own "you're in my space" events (that's what turned them hostile); whether they get hostile is
// up to them in the conversation (AttackPlayer). Released once the player steps away or draws a weapon.
bool g_calmNear = true;
Entity g_calmed[16];
// (2.2.39) danger near the player: shots fired, an explosion, or a fight going on around. The calm (no reactions
// to bumps and passing scares near an unarmed player) is dropped at once then, so the game's own fear reactions
// (running from gunfire, cowering, panicking) work for everyone, ViceNet's people included.
constexpr uint64_t N_EXPLOSION_NEAR = 0x27D3446F29D227B9ull;  // (2.2.39) IS_EXPLOSION_IN_SPHERE
uint64_t g_dangerUntil;
bool dangerNear(const Entity& me, const Vector3& pc) {
    uint64_t now = nowMs();
    if (now < g_dangerUntil) return true;
    bool d = PED::IS_PED_SHOOTING(me) || (nativeOk(N_EXPLOSION_NEAR) && FIRE::IS_EXPLOSION_IN_SPHERE(-1, pc, 60.f));
    for (int i = 0; !d && i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        if (!ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), pc) > 50.f) continue;
        if (PED::IS_PED_SHOOTING(p) || (PED::IS_PED_IN_COMBAT(p, Entity{}) && !findComp(p))) d = true;
    }
    if (d) g_dangerUntil = now + 15000;  // and for a while after: people don't calm down at once
    return d;
}
void calmNear(const Entity& me, const Vector3& pc) {
    if (!nativeOk(N_BLOCK_EVENTS)) return;
    bool armed = WEAPON::IS_PED_ARMED(me, 7) || PLAYER::IS_PLAYER_FREE_AIMING(PLAYER::GET_PLAYER_INDEX()) || dangerNear(me, pc);
    for (auto& e : g_calmed) {
        if (!e.valid()) continue;
        bool keep = g_calmNear && !armed && ENTITY::DOES_ENTITY_EXIST(e) && !PED::IS_PED_DEAD_OR_DYING(e, TRUE) &&
                    dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), pc) < (isOurs(e) ? 8.f : 6.f) && !PED::IS_PED_IN_COMBAT(e, Entity{});
        if (!keep) { if (ENTITY::DOES_ENTITY_EXIST(e) && !isOurs(e) && !findComp(e)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(e, FALSE); e = Entity{}; }
    }
    if (!g_calmNear || armed) return;
    for (int i = 0; i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        // (1.28) ViceNet's own people (persistent NPCs it brought back, visitors) are calmed too, from a bit further:
        // a visitor standing next to you used to take your closeness as a provocation and turn on you
        if (g_pedProt[i] || findComp(p) || PED::IS_PED_IN_COMBAT(p, Entity{})) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), pc) > (isOurs(p) ? 4.5f : 2.8f)) continue;
        bool have = false;
        for (auto& e : g_calmed) if (e == p) have = true;
        if (have) continue;
        for (auto& e : g_calmed) if (!e.valid()) { e = p; PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE); break; }
    }
}
// (2.2.39) Temporary event blocking with an owner, a purpose and a lifetime. ViceNet blocks the game's ambient
// reactions only for a reason (someone it set on a fight keeps fighting; someone talked down doesn't jump back
// in), and gives them back afterwards: before, an attack or a talk-down left a person deaf to gunfire for good.
// Only people blocked here are unblocked here (never a companion: their script keeps its own settings).
enum : uint8_t { EVB_ATTACK = 1, EVB_CALMDOWN = 2 };
struct EvBlock { Entity p; uint8_t owners; uint64_t until, quietSince; };
EvBlock g_evb[32];
void evBlock(const Entity& p, uint8_t owner, uint64_t ms) {
    if (!p.valid() || findComp(p) || !nativeOk(N_BLOCK_EVENTS)) return;
    EvBlock* b = nullptr;
    for (auto& x : g_evb) if (x.p == p) { b = &x; break; }
    if (!b) for (auto& x : g_evb) if (!x.p.valid()) { b = &x; break; }
    if (!b) return;
    if (!b->p.valid()) *b = EvBlock{};
    b->p = p; b->owners |= owner; b->quietSince = 0;
    uint64_t u = nowMs() + ms;
    if (u > b->until) b->until = u;
    PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
}
void evRelease(const Entity& p, uint8_t owners) {
    for (auto& x : g_evb) {
        if (x.p != p) continue;
        x.owners &= uint8_t(~owners);
        if (!x.owners) {
            if (ENTITY::DOES_ENTITY_EXIST(p) && !findComp(p) && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
            x = EvBlock{};
        }
    }
}
void evBlockTick() {
    uint64_t now = nowMs();
    for (auto& x : g_evb) {
        if (!x.p.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(x.p) || PED::IS_PED_DEAD_OR_DYING(x.p, TRUE)) { x = EvBlock{}; continue; }
        if (findComp(x.p)) { x = EvBlock{}; continue; }  // became a companion: theirs now
        if (x.owners & EVB_ATTACK) {
            bool fighting = PED::IS_PED_IN_COMBAT(x.p, Entity{});
            if (fighting) x.quietSince = 0; else if (!x.quietSince) x.quietSince = now;
            // the fight is over (10 s without one, after the first 10 s) or 5 minutes passed: reactions back
            if ((x.quietSince && now - x.quietSince > 10000 && now + 290000 > x.until) || now > x.until) evRelease(x.p, EVB_ATTACK);
        }
        if (x.p.valid() && (x.owners & EVB_CALMDOWN) && now > x.until) evRelease(x.p, EVB_CALMDOWN);
    }
}

// (2.2.39) Friendly contact protection, in the game. The exe tells which people around are protected (a friend in
// the player's contacts, or a companion). An attack order on the player for one of them is refused here too, and
// one found in the game's own combat with the player (a collision, gunfire, a group fight) has that fight taken off
// them: a companion's script takes them back; anyone else backs away from the player (or cowers when the player has
// a gun out). Fights with anyone else are left alone: they still defend themselves and fight real enemies.
Entity g_prot[48];
uint64_t g_protFixAt[48];
int g_protFixes[48];
bool isFriendProt(const Entity& p) {
    if (!p.valid()) return false;
    for (auto& e : g_prot) if (e == p) return true;
    return false;
}
void setProtected(const Entity& p, bool on) {
    for (int i = 0; i < 48; ++i) if (g_prot[i] == p) { if (!on) { g_prot[i] = Entity{}; g_protFixes[i] = 0; } return; }
    if (!on) return;
    for (int i = 0; i < 48; ++i) if (!g_prot[i].valid()) { g_prot[i] = p; g_protFixAt[i] = 0; g_protFixes[i] = 0; return; }
}
void protTick(const Entity& me, const Vector3& pc) {
    uint64_t now = nowMs();
    bool meArmed = WEAPON::IS_PED_ARMED(me, 6) || PLAYER::IS_PLAYER_FREE_AIMING(PLAYER::GET_PLAYER_INDEX());
    for (int i = 0; i < 48; ++i) {
        Entity& p = g_prot[i];
        if (!p.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(p)) { p = Entity{}; continue; }
        if (PED::IS_PED_DEAD_OR_DYING(p, TRUE) || dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), pc) > 100.f) continue;
        if (!PED::IS_PED_IN_COMBAT(p, me)) continue;
        if (now - g_protFixAt[i] < 1500) continue;  // the fix is under way: not re-given every frame
        g_protFixAt[i] = now; ++g_protFixes[i];
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);  // the attack on you, not their whole state
        if (!findComp(p)) {
            if (meArmed) TASK::TASK_COWER(p, 6000, me, 0);
            else TASK::TASK_FLEE_PED(p, me, 0, 0);  // backs off from you
        }
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("prot"); o.key("id"); o.id(p); o.ki("n", g_protFixes[i]);
        o.key("what"); o.str(findComp(p) ? "companion in a fight with you" : (meArmed ? "in a fight with you: cowering" : "in a fight with you: backing away"));
        o.ch('}');
        sendLine();
    }
}
bool g_lipsync = true;  // LIPSYNC 0|1 from the companion
uint64_t g_lipNext;
int g_lipN;

// ---------------------------------------------------------------- 1.16: senses (plan phases 1-2)
// What people are doing, driving and carrying; where they stand; who walks with whom; what the player looks at.
// Every native here goes through nativeOk: one that faults is switched off for good (natfault).
constexpr uint64_t N_PED_SWIM = 0xED6A4B3D621CD89Cull, N_PED_UNDERWATER = 0xAC66D0CB3FDB7965ull,
                   N_PED_CLIMB = 0xB74019DCAC1734B0ull, N_PED_LADDER = 0x4972AD4AA69BCBDBull,
                   N_PED_FALLING = 0x0E3B205C046D5EFDull, N_PED_JUMPING = 0xFF5F4068312543A6ull,
                   N_PED_GETIN = 0xA8DDB87144F9D4D4ull, N_PED_JUMPOUT = 0xDFBB49C9BCC22001ull,
                   N_PED_BOAT = 0xF73BB8B4588F1292ull, N_PED_SPRINT = 0xD3F03E97A81BA832ull,
                   N_PED_RUN = 0xE890D75D3AD79003ull, N_PED_WALK = 0xD464F8E521B3E7B4ull,
                   N_PED_STOPPED = 0x0B475DEBACF6BB09ull, N_PED_AIMING = 0x4A3021953243129Dull,
                   N_PED_MELEE = 0xE152AEA6B1DF64D3ull, N_PED_STUNNED = 0x4BEC7117B045331Cull,
                   N_PED_GROUP = 0x4B18598A0E9D1ECCull, N_SAME_BUDDY = 0xAB7822DC01A10F2Dull,
                   N_POINT_ON_ROAD = 0x03AC94F6EDA40B54ull, N_CLOSEST_NODE = 0x34DBCCABDC3002B3ull,
                   N_IN_WATER = 0x53BB98DC221A3EDAull,
                   N_VEH_CLASS = 0xB9A1D69F41F0839Eull, N_VEH_PAX = 0x8832864DA60C0E9Aull,
                   N_VEH_ENGINE_ON = 0xD33613CFE552CF8Aull, N_VEH_SIREN = 0x2BD8340A7E0612F6ull,
                   N_VEH_PCT_HP = 0x1721E2C44D50D142ull, N_VEH_PARKED = 0x37092468DD860B52ull,
                   N_VEH_AT_LIGHTS = 0xA6F8F9EADD35F464ull, N_VEH_LOCK = 0xB0DB962C379802EBull,
                   N_RADIO_HASH = 0x0329D4DB2FC4C2D5ull, N_ANY_SPEECH = 0xA05C61368D6F8DCAull,
                   N_LOS_PROBE = 0xC22B06F181160A27ull, N_SHAPE_RESULT = 0xAEF704E212175383ull,
                   N_ENTITY_TYPE = 0x5B994B1F68096953ull;

// sin/cos without a C runtime (for the camera's look direction)
float vnSin(float x) {
    const float PI = 3.14159265f, TWO = 6.2831853f;
    while (x > PI) x -= TWO;
    while (x < -PI) x += TWO;
    float x2 = x * x;
    return x * (1.f - x2 / 6.f * (1.f - x2 / 20.f * (1.f - x2 / 42.f * (1.f - x2 / 72.f))));
}
float vnCos(float x) { return vnSin(x + 1.5707963f); }

bool pedIs(uint64_t n, const Entity& p) { return nativeOk(n) && vh::invoke<bool>(n, p); }

// movement: the first that applies
const char* moveState(const Entity& p, bool inVeh) {
    if (inVeh) return pedIs(N_PED_BOAT, p) ? "boat" : nullptr;
    if (pedIs(N_PED_UNDERWATER, p)) return "underwater";
    if (pedIs(N_PED_SWIM, p)) return "swim";
    if (pedIs(N_PED_LADDER, p)) return "ladder";
    if (pedIs(N_PED_CLIMB, p)) return "climb";
    if (pedIs(N_PED_FALLING, p)) return "fall";
    if (pedIs(N_PED_JUMPING, p)) return "jump";
    if (pedIs(N_PED_SPRINT, p)) return "sprint";
    if (pedIs(N_PED_RUN, p)) return "run";
    if (pedIs(N_PED_WALK, p)) return "walk";
    if (ENTITY::GET_ENTITY_SPEED(p) < 0.2f) return "still";  // IS_PED_STOPPED crashes the game (1.16.3)
    return nullptr;
}

// footing: on the road, on the sidewalk (off the road but within 7 m of a road node), or away from roads
const char* footing(const Vector3& c) {
    if (nativeOk(N_POINT_ON_ROAD) && vh::invoke<bool>(N_POINT_ON_ROAD, v3(c.x, c.y, c.z))) return "road";
    if (!nativeOk(N_CLOSEST_NODE)) return nullptr;
    alignas(16) float np[4] = {0, 0, 0, 0}, hd[4] = {0, 0, 0, 0};
    if (!vh::invoke<bool>(N_CLOSEST_NODE, v3(c.x, c.y, c.z), reinterpret_cast<Any>(np), reinterpret_cast<Any>(hd), 1)) return nullptr;
    float dx = np[0] - c.x, dy = np[1] - c.y;
    if (np[0] == 0 && np[1] == 0) return nullptr;
    return dx * dx + dy * dy < 49.f ? "sidewalk" : "offroad";
}

uint32_t pedWeapon(const Entity& p) {
    if (!nativeOk(N_CUR_WEAPON)) return 0;
    alignas(16) uint64_t hb[2] = {0, 0};
    vh::invoke<bool>(N_CUR_WEAPON, p, reinterpret_cast<Any>(hb), 0, FALSE);
    return uint32_t(hb[0]);
}

uint32_t g_rota;  // which quarter of the peds gets the slow reads (footing) this snapshot

namespace backgun { uint32_t seenOn(const Entity& p); uint32_t seenOnPlayer(const Entity& me); }  // backgun.h
// The extra fields for one ped (inside its JSON object).
void pedSenses(Out& o, const Entity& p, const Vector3& c, float d, bool inVeh, bool armed, int i) {
    if (d > 60.f) return;
    if (const char* mv = moveState(p, inVeh)) { o.key("mv"); o.str(mv); }
    if (d < 40.f) {
        if (!inVeh && pedIs(N_PED_AIMING, p)) o.kb("aimg", true);
        if (pedIs(N_PED_MELEE, p)) o.kb("mel", true);
        if (pedIs(N_PED_STUNNED, p)) o.kb("stun", true);
        if (armed) { uint32_t w = pedWeapon(p); if (w) o.ki("wpn", int64_t(w)); }
        if (!inVeh) if (uint32_t w = backgun::seenOn(p)) o.ki("bwpn", int64_t(w));  // the long gun on their back
        if (!inVeh && pedIs(N_IN_WATER, p)) o.kb("wat", true);
        if (!inVeh && d < 35.f && (uint32_t(i) & 3) == (g_rota & 3)) {
            if (const char* f = footing(c)) { o.key("foot"); o.str(f); }
        }
        if (nativeOk(N_PED_GROUP)) {
            Entity g = vh::invoke<Entity>(N_PED_GROUP, p);
            if (g.valid()) { o.key("gix"); o.ch('"'); o.hex(g.a, 16); o.hex(g.b, 16); o.ch('"'); }
        }
    }
}

// pairs of people within 4 m of each other that the game put in one buddy group (couples, friends)
void buddyPairs(Out& o, const Vector3& pc) {
    if (!nativeOk(N_SAME_BUDDY)) return;
    o.key("buddies"); o.ch('[');
    int calls = 0, n = 0;
    for (int i = 0; i < g_pedCount && calls < 24; ++i) {
        Vector3 a = ENTITY::GET_ENTITY_COORDS(g_peds[i], FALSE);
        if (dist3(a, pc) > 35.f) continue;
        for (int j = i + 1; j < g_pedCount && calls < 24; ++j) {
            Vector3 b = ENTITY::GET_ENTITY_COORDS(g_peds[j], FALSE);
            if (dist3(a, b) > 4.f) continue;
            ++calls;
            if (vh::invoke<bool>(N_SAME_BUDDY, g_peds[i], g_peds[j])) {
                if (n++) o.ch(',');
                o.ch('['); o.id(g_peds[i]); o.ch(','); o.id(g_peds[j]); o.ch(']');
            }
        }
    }
    o.ch(']');
}

// one vehicle's state (inside its JSON object)
// (2.0.90) The state of the player's car that a stop changes: fuel (refuelled), engine/body health (repaired) and
// its paint (resprayed). Your current car, or the last one you were in while you're within 25 m of it (you got
// out at the pump). All four natives are from VISE's 1.0.2.1 research: the health getters verified, the fuel
// getter (_GET_VEHICLE_PETROL_CAPACITY_AND_LEVEL) and the paint slot read (_GET_CURRENT_MOD_ITEM_IN_SLOT_ON_VEHICLE
// with PAINT1_COLOUR) disassembled; each is used only if the game has it.
constexpr uint64_t N_PETROL_CAP_LVL = 0x9D3825FF88C2ACF0ull;
constexpr uint64_t N_ENGINE_HEALTH = 0xBC4DDF7E6F240053ull;
constexpr uint64_t N_BODY_HEALTH = 0x81CC3E91BDEEC47Aull;
constexpr uint64_t N_MOD_IN_SLOT = 0x5F92584040AFFA8Bull;
void vehCare(Out& o, const Entity& me, const Entity& veh, const Vector3& pc) {
    Entity v = veh;
    if (!v.valid()) {
        v = PED::GET_VEHICLE_PED_IS_USING(me, TRUE);
        if (!v.valid() || !ENTITY::DOES_ENTITY_EXIST(v) || dist3(ENTITY::GET_ENTITY_COORDS(v, FALSE), pc) > 25.f) return;
    }
    o.key("vcare"); o.ch('{');
    o.key("id"); o.id(v);
    o.kb("in", veh.valid());
    if (nativeOk(N_PETROL_CAP_LVL)) {
        alignas(16) float cap[4] = {0, 0, 0, 0}, lvl[4] = {0, 0, 0, 0};
        vh::invoke<void>(N_PETROL_CAP_LVL, v, reinterpret_cast<Any>(cap), reinterpret_cast<Any>(lvl));
        if (cap[0] > 0.5f && cap[0] < 100000.f && lvl[0] >= 0.f && lvl[0] <= cap[0] * 1.01f) o.kf("fuel", lvl[0] / cap[0]);
    }
    if (nativeOk(N_ENGINE_HEALTH)) { float h = vh::invoke<float>(N_ENGINE_HEALTH, v); if (h == h && h >= 0.f && h <= 1.01f) o.kf("eh", h); }
    if (nativeOk(N_BODY_HEALTH)) { float h = vh::invoke<float>(N_BODY_HEALTH, v); if (h == h && h >= 0.f && h <= 1.01f) o.kf("bh", h); }
    if (nativeOk(N_MOD_IN_SLOT)) { uint32_t p = vh::invoke<uint32_t>(N_MOD_IN_SLOT, v, 0xFDB508CBu); if (p) o.ki("paint", int64_t(p)); }
    o.ch('}');
}

void vehSenses(Out& o, const Entity& v) {
    if (nativeOk(N_VEH_CLASS)) o.ki("cls", vh::invoke<int>(N_VEH_CLASS, v));
    if (nativeOk(N_VEH_PAX)) o.ki("pax", vh::invoke<int>(N_VEH_PAX, v, TRUE, FALSE));
    if (nativeOk(N_VEH_ENGINE_ON)) o.kb("eng", vh::invoke<bool>(N_VEH_ENGINE_ON, v));
    if (nativeOk(N_VEH_SIREN) && vh::invoke<bool>(N_VEH_SIREN, v)) o.kb("siren", true);
    if (nativeOk(N_VEH_PCT_HP)) o.kf("hp", vh::invoke<float>(N_VEH_PCT_HP, v));
    if (nativeOk(N_VEH_PARKED) && vh::invoke<bool>(N_VEH_PARKED, v)) o.kb("park", true);
    if (nativeOk(N_VEH_AT_LIGHTS) && vh::invoke<bool>(N_VEH_AT_LIGHTS, v)) o.kb("lights", true);
    if (nativeOk(N_VEH_LOCK)) o.ki("lock", vh::invoke<int>(N_VEH_LOCK, v));
}

// What the player looks at: a line-of-sight probe from the camera, 30 m out, read a tick later.
int g_probe;            // shape test handle, 0 = none pending
uint64_t g_probeAt;
Entity g_lookEnt; Vector3 g_lookPos; int g_lookType; bool g_lookHit;
void lookProbe(const Entity& me) {
    if (!nativeOk(N_LOS_PROBE) || !nativeOk(N_SHAPE_RESULT)) return;
    uint64_t now = nowMs();
    if (g_probe) {
        alignas(16) uint64_t hit[2] = {0, 0}, endc[2] = {0, 0}, norm[2] = {0, 0};
        alignas(16) Entity ent;
        int st = vh::invoke<int>(N_SHAPE_RESULT, g_probe, reinterpret_cast<Any>(hit), reinterpret_cast<Any>(endc), reinterpret_cast<Any>(norm), reinterpret_cast<Any>(&ent));
        if (st == 1 && now - g_probeAt < 1000) return;  // not ready yet
        g_probe = 0;
        g_lookHit = (hit[0] & 0xFF) != 0;
        memcpy(&g_lookPos, endc, 12);
        g_lookEnt = ent;
        g_lookType = (g_lookHit && ent.valid() && nativeOk(N_ENTITY_TYPE)) ? vh::invoke<int>(N_ENTITY_TYPE, ent) : 0;
        return;
    }
    if (now - g_probeAt < 250) return;
    Vector3 cc = CAM::GET_FINAL_RENDERED_CAM_COORD();
    Vector3 cr = CAM::GET_FINAL_RENDERED_CAM_ROT(2);  // radians
    float cp = vnCos(cr.x);
    Vector3 to; to.x = cc.x - vnSin(cr.z) * cp * 30.f; to.y = cc.y + vnCos(cr.z) * cp * 30.f; to.z = cc.z + vnSin(cr.x) * 30.f;
    g_probe = vh::invoke<int>(N_LOS_PROBE, v3(cc.x, cc.y, cc.z), v3(to.x, to.y, to.z), 31, me, 7);
    g_probeAt = now;
}
void lookOut(Out& o, const Vector3& pc) {
    if (!g_lookHit) return;
    o.key("look"); o.ch('{');
    o.ki("t", g_lookType);
    if (g_lookEnt.valid()) {
        o.key("id"); o.id(g_lookEnt);
        if (nativeOk(N_ENTITY_MODEL) && ENTITY::DOES_ENTITY_EXIST(g_lookEnt)) { o.key("mk"); o.ch('"'); o.hex(modelKey(g_lookEnt), 16); o.ch('"'); }
    }
    o.kf("x", g_lookPos.x); o.kf("y", g_lookPos.y); o.kf("z", g_lookPos.z); o.kf("d", dist3(g_lookPos, pc));
    o.ch('}');
}

// (2.1.57) Under cover or out in the open: a line-of-sight probe straight up from someone's head (30 m) against the
// world, objects and foliage. Something above them (a roof, an awning, a bridge, a tree's canopy where the game
// gives it collision) = covered: out of the sun and the rain. One probe at a time, round-robin over you and the
// people near you (each one re-checked every 3 s); the answer goes in the snapshot as "cov" (1 covered, 0 open).
struct CovEnt { Entity e; uint64_t at; int8_t cov; };
CovEnt g_cov[32];
int g_covProbe; uint64_t g_covProbeAt; Entity g_covFor;
int covOf(const Entity& e) {
    uint64_t now = nowMs();
    for (auto& c : g_cov) if (c.e.valid() && c.e == e) return (c.cov >= 0 && now - c.at < 10000) ? c.cov : -1;
    return -1;
}
void covWant(const Entity& e) {  // keep e on the list to check
    for (auto& c : g_cov) if (c.e.valid() && c.e == e) return;
    CovEnt* old = &g_cov[0];
    for (auto& c : g_cov) { if (!c.e.valid()) { old = &c; break; } if (c.at < old->at) old = &c; }
    *old = CovEnt{e, 0, -1};
}
void covTick() {
    if (!nativeOk(N_LOS_PROBE) || !nativeOk(N_SHAPE_RESULT)) return;
    uint64_t now = nowMs();
    if (g_covProbe) {
        alignas(16) uint64_t hit[2] = {0, 0}, endc[2] = {0, 0}, norm[2] = {0, 0};
        alignas(16) Entity ent;
        int st = vh::invoke<int>(N_SHAPE_RESULT, g_covProbe, reinterpret_cast<Any>(hit), reinterpret_cast<Any>(endc), reinterpret_cast<Any>(norm), reinterpret_cast<Any>(&ent));
        if (st == 1 && now - g_covProbeAt < 1000) return;  // not ready yet
        g_covProbe = 0;
        if (st == 2)
            for (auto& c : g_cov) if (c.e.valid() && c.e == g_covFor) { c.cov = (hit[0] & 0xFF) != 0 ? 1 : 0; c.at = now; }
        return;
    }
    if (now - g_covProbeAt < 100) return;
    CovEnt* next = nullptr;
    for (auto& c : g_cov) {
        if (!c.e.valid()) continue;
        if (goneEnt(c.e) || !ENTITY::DOES_ENTITY_EXIST(c.e)) { c = CovEnt{}; continue; }
        if (now - c.at < 3000) continue;
        if (!next || c.at < next->at) next = &c;
    }
    if (!next) return;
    Vector3 h = ENTITY::GET_ENTITY_COORDS(next->e, FALSE);
    next->at = now;  // tried (the result lands in a tick or two)
    g_covFor = next->e;
    g_covProbe = vh::invoke<int>(N_LOS_PROBE, v3(h.x, h.y, h.z + 0.9f), v3(h.x, h.y, h.z + 30.f), 1 | 16 | 256, next->e, 7);
    g_covProbeAt = now;
}

// ---------------------------------------------------------------- 1.16: the game's own UI (plan phase 5, route A)
// World interaction prompts ("TALK" on the person you face), the game's list menu for ViceNet's F3 menu, and map
// blips. VISE's own natives (VISE::_SET_TEXT_LABEL, _SET_INTERACTION_PROMPT_TEXT) are found by name.
constexpr uint64_t N_REG_INTERACTION = 0x80354D9FD1E3C19Full, N_GRANT_INTERACTION = 0x1E2183CFA8476A5Bull,
                   N_INTERACTION_DONE = 0xBBCAC00C33D6CC3Cull, N_UNREG_INTERACTION = 0x00F6E2618E1D85F7ull,
                   N_INTERACTION_VALID = 0xBF3072E0CFFAE89Eull,  // "PLAYER::IS_PLAYER_CONTROL_ON" in the name table
                   N_LIST_CLEAR = 0x868B9264EC2C9BAAull, N_LOC_TEXT = 0x2383CE86E9D52467ull,
                   N_LIST_INSERT = 0x3D12B03B73A11760ull, N_LIST_OPEN = 0x99E3B31A96BBCDB7ull,
                   N_LIST_HIGHLIGHT = 0x2C6E0E183E98C78Full, N_LIST_CLOSE = 0x147BAA06E0592E15ull,
                   N_CONTROL_JUST = 0xE224B6D0A7FBE8EFull, N_BLIP_ADD_COORDS = 0x09692FFDAAB262ACull,
                   N_BLIP_REMOVE = 0xB8555AB50D3C3625ull;
const vise_host_api_v1* g_host;
uint64_t g_nSetLabel, g_nClearLabel, g_nPromptText;  // VISE:: natives, by name
bool g_namesLooked;
uint64_t resolveName(const char* name) {
    if (!g_host || !g_host->resolve_native_name) return 0;
    uint64_t h = 0;
    if (g_host->resolve_native_name(g_host->ctx, vise_str_view_t{name, slen(name)}, &h) != VISE_OK) return 0;
    return h;
}
void uiTell();
void lookNames() {
    if (g_namesLooked) return;
    g_namesLooked = true;
    g_nSetLabel = resolveName("VISE::_SET_TEXT_LABEL");
    g_nClearLabel = resolveName("VISE::_CLEAR_TEXT_LABEL");
    g_nPromptText = resolveName("VISE::_SET_INTERACTION_PROMPT_TEXT");
    uiTell();
}
void uiTell() {
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"ui\",\"labels\":"); o.raw(g_nSetLabel ? "true" : "false");
    o.raw(",\"prompt_text\":"); o.raw(g_nPromptText ? "true" : "false"); o.raw("}");
    sendLine();
}

// the talk prompt: at most one, on one ped
int g_prompt; Entity g_promptOn; char g_promptText[64];
void promptClear() {
    if (g_prompt && nativeOk(N_UNREG_INTERACTION)) {
        if (!nativeOk(N_INTERACTION_VALID) || vh::invoke<bool>(N_INTERACTION_VALID, g_prompt)) vh::invoke<void>(N_UNREG_INTERACTION, g_prompt);
    }
    g_prompt = 0; g_promptOn = Entity{}; g_promptText[0] = 0;
}
bool g_keyDown[256];
uint64_t g_promptHoldUntil, g_ePressAt; bool g_eWas, g_doneSinceE;
// (2.1.36) the key that talks to the person you face (ViceNet setting "Talk to the person you face"): F (0x46) uses
// the game's TALK interaction prompt as before; any other key skips the game's prompt (its key is fixed by the
// game) and a tap of that key talks to the person the prompt would be on.
uint16_t g_npcTalkKey = 0x46;
bool customTalkKey() { return g_npcTalkKey && g_npcTalkKey != 0x46; }
void promptSet(const Entity& p, const char* text) {
    if (!p.valid() || !*text) { promptClear(); return; }
    if (customTalkKey()) {  // no game prompt: just remember who it would be on
        if (g_prompt) promptClear();
        g_promptOn = p; scpy(g_promptText, text, sizeof(g_promptText));
        return;
    }
    if (nowMs() < g_promptHoldUntil) { promptClear(); return; }  // the game's own prompt needed the slot
    if (g_prompt && p == g_promptOn && seq(text, g_promptText)) return;
    promptClear();
    if (!nativeOk(N_REG_INTERACTION) || !nativeOk(N_GRANT_INTERACTION) || !ENTITY::DOES_ENTITY_EXIST(p)) return;
    int id = vh::invoke<int>(N_REG_INTERACTION, int32_t(0x86466347u), v3(0, 0, 0), p, v3(0, 0, 0), FALSE, FALSE, 0, FALSE);
    if (!id) return;
    if (g_nPromptText) {
        char buf[64]; scpy(buf, text, sizeof(buf));
        vh::invoke<void>(g_nPromptText, id, reinterpret_cast<Any>(buf));
    }
    vh::invoke<void>(N_GRANT_INTERACTION, id);
    g_prompt = id; g_promptOn = p; scpy(g_promptText, text, sizeof(g_promptText));
}
bool g_promptWas, g_fWas;
uint64_t g_prompt2FiredAt;  // (2.0.26) the PERSIST / MANAGE interaction fired: that press wasn't for TALK
uint64_t g_promptFiredAt, g_fPressAt;
extern volatile bool g_nearOurCar;
extern volatile uint64_t g_eBlockUntil;  // (2.0.64) E kept from the game after E put you in their passenger seat
uint64_t g_captureOffAt; bool g_captureWas;
extern bool g_phoneOut;
// (2.1.18) TALK is a tap: a press that fires while E or F is still down waits for the release, and is dropped when
// the key was held (a hold is for the game: a hold-to interaction, getting into a car, the phone).
bool g_talkPend; uint64_t g_talkKeyAt; uint64_t g_fDownAt, g_eDownAt;
bool talkCarNear() {  // any car within 6 m: F there is the game's get-in, never a missed TALK
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid()) return false;
    if (nativeOk(N_GETTING_IN) && vh::invoke<bool>(N_GETTING_IN, me)) return true;
    if (!nativeOk(N_CLOSEST_VEH)) return true;  // can't tell: assume a car is there
    Entity v = VEHICLE::GET_CLOSEST_VEHICLE(ENTITY::GET_ENTITY_COORDS(me, FALSE), 6.0f, 0, 70);
    return v.valid() && ENTITY::DOES_ENTITY_EXIST(v);
}
void talkSend() {
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("prompt"); o.key("id"); o.id(g_promptOn); o.ch('}');
    sendLine();
    g_promptFiredAt = nowMs();
}
uint64_t g_ckDownAt; bool g_ckWas;
// customTalkPoll (2.1.36): a tap (under 450 ms) of the custom talk key, not while typing or just after, not on the
// phone: talks to the person you face.
void customTalkPoll() {
    if (g_captureWas && !g_capture) g_captureOffAt = nowMs();
    g_captureWas = g_capture;
    bool k = g_keyDown[g_npcTalkKey & 0xFF];
    uint64_t t = nowMs();
    if (g_capture || t - g_captureOffAt < 900) { g_ckWas = k; g_ckDownAt = 0; return; }
    if (k && !g_ckWas) g_ckDownAt = t;
    if (!k && g_ckWas && g_ckDownAt) {
        if (t - g_ckDownAt <= 450 && !g_phoneOut && g_promptOn.valid() && ENTITY::DOES_ENTITY_EXIST(g_promptOn) && t - g_promptFiredAt > 800)
            talkSend();
        g_ckDownAt = 0;
    }
    g_ckWas = k;
    if (g_promptOn.valid() && !ENTITY::DOES_ENTITY_EXIST(g_promptOn)) { g_promptOn = Entity{}; g_promptText[0] = 0; }
}
void promptPoll() {
    if (customTalkKey()) { customTalkPoll(); return; }
    if (!g_prompt || !nativeOk(N_INTERACTION_DONE)) return;
    bool now = vh::invoke<bool>(N_INTERACTION_DONE, g_prompt);
    // (2.0.21) While the text box has the keyboard, and for a moment after it closes, the E and F typed into a
    // message (or the Enter that sent it) are not a talk press: the box used to open again right after sending.
    if (g_captureWas && !g_capture) g_captureOffAt = nowMs();
    g_captureWas = g_capture;
    if (g_capture || nowMs() - g_captureOffAt < 900) {
        g_ePressAt = 0; g_fPressAt = 0; g_eWas = g_keyDown[0x45]; g_fWas = g_keyDown[0x46]; g_talkPend = false;
        if (now) {  // used up by typing: re-arm quietly
            Entity e = g_promptOn; char t[64]; scpy(t, g_promptText, sizeof(t));
            promptClear();
            promptSet(e, t);
        }
        g_promptWas = false;
        return;
    }
    {
        uint64_t t = nowMs();
        if (g_keyDown[0x46]) { if (!g_fDownAt) g_fDownAt = t; } else g_fDownAt = 0;
        if (g_keyDown[0x45]) { if (!g_eDownAt) g_eDownAt = t; } else g_eDownAt = 0;
        if (g_talkPend) {
            bool down = g_keyDown[0x46] || g_keyDown[0x45];
            if (g_phoneOut) g_talkPend = false;                                   // the phone came out: not TALK
            else if (down && t - g_talkKeyAt > 450) g_talkPend = false;           // held: it's a hold, not TALK
            else if (!down) { g_talkPend = false; if (t - g_talkKeyAt <= 450) talkSend(); }
        }
    }
    // (1.18) E pressed with our TALK prompt up but it didn't fire: the game used the press for its own
    // interaction (an elevator, a door, a counter). Step aside for 20 s.
    bool e = g_keyDown[0x45];
    if (e && !g_eWas) { g_ePressAt = nowMs(); g_doneSinceE = false; }
    g_eWas = e;
    if (now) g_doneSinceE = true;
    if (g_ePressAt && nowMs() - g_ePressAt > 450) {
        if (!g_doneSinceE && nowMs() - g_prompt2FiredAt > 1000) {
            promptClear();
            g_promptHoldUntil = nowMs() + 20000;
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"prompt_yield\"}");
            sendLine();
            g_ePressAt = 0;
            return;
        }
        g_ePressAt = 0;
    }
    if (now && !g_promptWas) {
        if (g_phoneOut) {}  // (2.1.18) on the phone: no TALK
        else if (g_keyDown[0x46] || g_keyDown[0x45]) {  // still held: TALK only if it's let go quickly
            g_talkPend = true; g_talkKeyAt = g_keyDown[0x46] ? g_fDownAt : g_eDownAt;
            if (!g_talkKeyAt) g_talkKeyAt = nowMs();
        } else talkSend();
        // (2.0.9) re-arm right away: the game can leave a used interaction "done" until it's registered again,
        // and then the next press did nothing (talk needed two presses). A fresh one is ready for the next press.
        Entity e = g_promptOn; char t[64]; scpy(t, g_promptText, sizeof(t));
        promptClear();
        promptSet(e, t);
        g_promptWas = false;
        return;
    }
    // (2.0.9) F pressed with the TALK prompt up but the game's interaction didn't register it (it can miss a
    // press while it's still settling a just-registered prompt): count it as the talk press after 350 ms, once.
    // (2.1.18) only a quick tap (let go within 350 ms), never on the phone, and never with a car within 6 m: F there
    // is the game's get-in (it fired TALK when you went to get into a car, or while holding F, or on the phone).
    bool f = g_keyDown[0x46];
    if (f && !g_fWas) g_fPressAt = nowMs();
    if (!f && g_fWas && g_fPressAt) {
        uint64_t held = nowMs() - g_fPressAt;
        if (held <= 350 && !now && !g_talkPend && !g_phoneOut && nowMs() - g_promptFiredAt > 1200 && nowMs() - g_prompt2FiredAt > 1000 &&
            ENTITY::DOES_ENTITY_EXIST(g_promptOn) && !talkCarNear())
            talkSend();
        g_fPressAt = 0;
    }
    g_fWas = f;
    g_promptWas = now;
    if (!ENTITY::DOES_ENTITY_EXIST(g_promptOn)) promptClear();
}

// (2.0.26) A second interaction on the same person: PERSIST (not persistent yet) or MANAGE (the companion,
// wait/follow and contact options). The game lists it beside TALK in the person's interaction menu.
int g_prompt2; Entity g_prompt2On; char g_prompt2Text[64]; bool g_prompt2Was;
void prompt2Clear() {
    if (g_prompt2 && nativeOk(N_UNREG_INTERACTION)) {
        if (!nativeOk(N_INTERACTION_VALID) || vh::invoke<bool>(N_INTERACTION_VALID, g_prompt2)) vh::invoke<void>(N_UNREG_INTERACTION, g_prompt2);
    }
    g_prompt2 = 0; g_prompt2On = Entity{}; g_prompt2Text[0] = 0; g_prompt2Was = false;
}
void prompt2Set(const Entity& p, const char* text) {
    if (!p.valid() || !*text) { prompt2Clear(); return; }
    if (nowMs() < g_promptHoldUntil) { prompt2Clear(); return; }  // the game's own prompt needed the slot
    if (g_prompt2 && p == g_prompt2On && seq(text, g_prompt2Text)) return;
    prompt2Clear();
    if (!nativeOk(N_REG_INTERACTION) || !nativeOk(N_GRANT_INTERACTION) || !ENTITY::DOES_ENTITY_EXIST(p)) return;
    int id = vh::invoke<int>(N_REG_INTERACTION, int32_t(0x86466347u), v3(0, 0, 0), p, v3(0, 0, 0), FALSE, FALSE, 0, FALSE);
    if (!id) return;
    if (g_nPromptText) { char buf[64]; scpy(buf, text, sizeof(buf)); vh::invoke<void>(g_nPromptText, id, reinterpret_cast<Any>(buf)); }
    vh::invoke<void>(N_GRANT_INTERACTION, id);
    g_prompt2 = id; g_prompt2On = p; scpy(g_prompt2Text, text, sizeof(g_prompt2Text));
}
void prompt2Poll() {
    if (!g_prompt2 || !nativeOk(N_INTERACTION_DONE)) return;
    bool now = vh::invoke<bool>(N_INTERACTION_DONE, g_prompt2);
    if (now && !g_prompt2Was) {
        g_prompt2FiredAt = nowMs();
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("prompt2"); o.key("id"); o.id(g_prompt2On); o.key("text"); o.str(g_prompt2Text); o.ch('}');
        sendLine();
        Entity e = g_prompt2On; char t[64]; scpy(t, g_prompt2Text, sizeof(t));
        prompt2Clear();
        prompt2Set(e, t);  // re-armed for the next press
        return;
    }
    g_prompt2Was = now;
    if (!ENTITY::DOES_ENTITY_EXIST(g_prompt2On)) prompt2Clear();
}

// The game's list menu. Rows of ViceNet's words borrow labels the game rarely shows.
const char* const g_labelPool[12] = {"INTERACT_DEFUSE", "INTERACT_THREATEN", "INTERACT_INTIMIDATE", "INTERACT_LOOT",
    "INTERACT_ROB", "INTERACT_INSPECT", "INTERACT_SEARCH", "INTERACT_SELL", "INTERACT_GIVE", "INTERACT_HELP",
    "INTERACT_BUY", "INTERACT_DRINK"};
bool g_lmOpen; int g_lmRows, g_lmHi; uint32_t g_lmSig; uint64_t g_lmQuietAt;
void lmenuLabels(bool clear) {
    if (!g_nClearLabel) return;
    for (int i = 0; i < 12; ++i) vh::invoke<bool>(g_nClearLabel, joaat(g_labelPool[i]));
    (void)clear;
}
void lmenuClose() {
    if (!g_lmOpen) return;
    if (nativeOk(N_LIST_CLOSE)) vh::invoke<void>(N_LIST_CLOSE);
    lmenuLabels(true);
    g_lmOpen = false; g_lmSig = 0;
}
// rows: up to 12, separated by \x1f
void lmenuShow(char* rows, int hi) {
    if (!g_nSetLabel || !nativeOk(N_LIST_CLEAR) || !nativeOk(N_LOC_TEXT) || !nativeOk(N_LIST_INSERT) || !nativeOk(N_LIST_OPEN)) return;
    uint32_t sig = joaat(rows);
    if (g_lmOpen && sig == g_lmSig) {  // same rows: only the highlight, and never on the tick of a press
        if (hi != g_lmHi && nowMs() > g_lmQuietAt && nativeOk(N_LIST_HIGHLIGHT)) { vh::invoke<void>(N_LIST_HIGHLIGHT, hi); g_lmHi = hi; }
        return;
    }
    vh::invoke<void>(N_LIST_CLEAR);
    int n = 0;
    char* s = rows;
    while (*s && n < 12) {
        char* e = s; while (*e && *e != '\x1f') ++e;
        char save = *e; *e = 0;
        uint32_t lab = joaat(g_labelPool[n]);
        vh::invoke<bool>(g_nSetLabel, lab, reinterpret_cast<Any>(s));
        uint64_t txt = vh::invoke<uint64_t>(N_LOC_TEXT, 0, lab, uint64_t(0));
        vh::invoke<void>(N_LIST_INSERT, txt, TRUE, TRUE, TRUE, -1);
        ++n;
        *e = save; s = *e ? e + 1 : e;
    }
    if (!n) { lmenuClose(); return; }
    if (nativeOk(N_LIST_HIGHLIGHT)) vh::invoke<void>(N_LIST_HIGHLIGHT, hi);
    vh::invoke<void>(N_LIST_OPEN, v3(0, 0, 0), 0.f, 0);
    g_lmOpen = true; g_lmRows = n; g_lmHi = hi; g_lmSig = sig; g_lmQuietAt = nowMs() + 300;
}
// the pad while the list is open: up/down/accept/back go to ViceNet as keys (the game moves its own highlight)
void lmenuPoll() {
    if (!g_lmOpen || !nativeOk(N_CONTROL_JUST)) return;
    static uint32_t up, down, ok, back;
    if (!up) { up = joaat("INPUT_GAME_MENU_UP"); down = joaat("INPUT_GAME_MENU_DOWN"); ok = joaat("INPUT_GAME_MENU_ACCEPT"); back = joaat("INPUT_GAME_MENU_CANCEL"); }
    const char* k = nullptr;
    if (vh::invoke<bool>(N_CONTROL_JUST, 0, up)) { k = "up"; g_lmHi = g_lmHi > 0 ? g_lmHi - 1 : g_lmRows - 1; }
    else if (vh::invoke<bool>(N_CONTROL_JUST, 0, down)) { k = "down"; g_lmHi = g_lmHi + 1 < g_lmRows ? g_lmHi + 1 : 0; }
    else if (vh::invoke<bool>(N_CONTROL_JUST, 0, ok)) k = "accept";
    else if (vh::invoke<bool>(N_CONTROL_JUST, 0, back)) k = "back";
    if (!k) return;
    g_lmQuietAt = nowMs() + 400;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("lkey"); o.key("k"); o.str(k); o.ki("hi", g_lmHi); o.ch('}');
    sendLine();
}

// Game decorators on entities (plan phase 3, an experiment): can a plugin register one this late and read it
// back? Tried once on the first ped; the answer goes to ViceNet.exe ({"t":"decor","ok":...}).
constexpr uint64_t N_DECOR_REGISTER = 0xB1C3C94CF4DAC29Bull, N_DECOR_SET_INT = 0xAD59F6F01770B280ull,
                   N_DECOR_GET_INT = 0x889D0264BB249D8Dull, N_DECOR_EXIST_ON = 0xCB9B2320262E3240ull;
bool g_decorTried;
void decorTest() {
    if (g_decorTried || g_pedCount == 0) return;
    g_decorTried = true;
    static char nm[] = "vicenet_id";
    bool ok = false;
    if (nativeOk(N_DECOR_REGISTER) && nativeOk(N_DECOR_SET_INT) && nativeOk(N_DECOR_GET_INT)) {
        vh::invoke<void>(N_DECOR_REGISTER, reinterpret_cast<Any>(nm), 3);
        Entity p = g_peds[0];
        vh::invoke<bool>(N_DECOR_SET_INT, p, reinterpret_cast<Any>(nm), 4242);
        ok = vh::invoke<int>(N_DECOR_GET_INT, p, reinterpret_cast<Any>(nm)) == 4242;
    }
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"decor\",\"ok\":"); o.raw(ok ? "true" : "false"); o.raw("}");
    sendLine();
}

// map blips: ViceNet's own, by slot (0-15)
bool blipName(int id, const char* text);  // (2.0.21) further down: the game's own blip naming, byte-checked
int g_blips[16];
void blipSet(int slot, const char* arg, const char* name) {
    if (slot < 0 || slot >= 16) return;
    if (g_blips[slot] && nativeOk(N_BLIP_REMOVE)) { int b = g_blips[slot]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
    g_blips[slot] = 0;
    if (!*arg || sstarts(arg, "off") || !nativeOk(N_BLIP_ADD_COORDS)) return;
    // "x,y,z[,type hex[,style hex]]"
    Vector3 at = parseXYZ(arg);
    const char* st = arg; int commas = 0;
    while (*st && commas < 3) { if (*st == ',') ++commas; ++st; }
    uint32_t type = *st ? uint32_t(parseHex(st, 8)) : 0x9A7FB0BFu;  // BLIP_STYLE_DEBUG_PINK (the one VISE verified)
    uint32_t style = 0;
    while (*st && *st != ',') ++st;
    if (*st == ',') style = uint32_t(parseHex(st + 1, 8));
    g_blips[slot] = vh::invoke<int>(N_BLIP_ADD_COORDS, type, v3(at.x, at.y, at.z));  // u32 type + packed v3 (VISE Map::add_blip_for_coords)
    if (!g_blips[slot] && type != 0x9A7FB0BFu) g_blips[slot] = vh::invoke<int>(N_BLIP_ADD_COORDS, 0x9A7FB0BFu, v3(at.x, at.y, at.z));
    if (g_blips[slot] && style && nativeOk(0xB8122E322D15FD34ull)) vh::invoke<bool>(0xB8122E322D15FD34ull, g_blips[slot], TRUE, int(style));
    if (g_blips[slot] && name && *name) blipName(g_blips[slot], name);
}

// (1.23) followers and bodyguards on the map: a blip that follows each one, named after them (the name borrows a
// game text label VISE can rewrite; if none of the candidates exists the blip has no name).
constexpr uint64_t N_BLIP_ADD_ENTITY = 0x2591839EDC08B3D0ull, N_BLIP_EXISTS = 0xBF7F4C4E327D05E8ull,
                   N_BLIP_TEXT = 0xDDBB343E2839E45Eull, N_BLIP_COLOUR = 0xB8122E322D15FD34ull;
int g_compBlip[8];
Entity g_compBlipOn[8];
uint32_t g_compBlipType = 0xE4229E31u, g_compBlipStyle = 0xFAAB68A9u;  // (2.0.21) BLIP_STYLE_LOCATION + FRIENDLY: an icon, not a waypoint
bool g_compBlipNamed[8];
char g_compName[8][48];
Entity g_compNameFor[8];
uint32_t g_compLabel[8];
const char* const g_blipLabelTry[] = {"INTERACT_HUG", "INTERACT_KISS", "INTERACT_PAY", "INTERACT_ASK", "INTERACT_CALL",
    "INTERACT_WAVE", "INTERACT_FLIRT", "INTERACT_HIGHFIVE", "INTERACT_FISTBUMP", "INTERACT_CHAT", "INTERACT_PET",
    "INTERACT_CHEER", "INTERACT_TAUNT", "INTERACT_COMPLIMENT", "INTERACT_INSULT", "INTERACT_APOLOGIZE"};
int g_blipLabelNext;
void compName(const Entity& p, const char* name) {
    for (int i = 0; i < 8; ++i) if (g_comp[i].ped.valid() && g_comp[i].ped == p) {
        if (g_compNameFor[i] == p && sstarts(g_compName[i], name) && slen(g_compName[i]) == slen(name)) return;
        scpy(g_compName[i], name, sizeof(g_compName[i])); g_compNameFor[i] = p; g_compLabel[i] = 0; g_compBlipNamed[i] = false;
    }
}
// (2.0.25) Companions' map icons are point blips (the same kind as meetup icons, which the game always shows),
// moved onto the companion several times a second by writing the blip's own position (VIper's layout: blip +176 is
// its point provider, tag 0x168 at +8, position at +16). Without that memory path the icon is put back where the
// companion is whenever they've moved more than 12 m. The old entity-blip script command was unreliable for
// companions brought back by ViceNet (no icon at all).
bool blipMove(int id, const Vector3& p);
bool blipLive(int id);
Vector3 g_compBlipAt[8];
uint64_t g_compBlipLog;
void compBlipMake(int i, const Entity& e) {
    if (g_compBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_compBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
    g_compBlip[i] = 0; g_compBlipOn[i] = e; g_compLabel[i] = 0; g_compBlipNamed[i] = false;
    if (!nativeOk(N_BLIP_ADD_COORDS)) return;
    Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE);
    g_compBlip[i] = vh::invoke<int>(N_BLIP_ADD_COORDS, g_compBlipType, v3(c.x, c.y, c.z));
    if (!g_compBlip[i] && g_compBlipType != 0x9A7FB0BFu) g_compBlip[i] = vh::invoke<int>(N_BLIP_ADD_COORDS, 0x9A7FB0BFu, v3(c.x, c.y, c.z));
    g_compBlipAt[i] = c;
    if (g_compBlip[i] && g_compBlipStyle && nativeOk(N_BLIP_COLOUR)) vh::invoke<bool>(N_BLIP_COLOUR, g_compBlip[i], TRUE, int(g_compBlipStyle));
    if (nowMs() - g_compBlipLog > 3000) {
        g_compBlipLog = nowMs();
        char m[96]; Out& o = g_out; o.reset(); o.raw("ViceNet: companion map icon "); o.raw(g_compBlip[i] ? "made, id " : "NOT made, id "); o.i64(g_compBlip[i]); o.ch(0);
        scpy(m, o.buf, sizeof m); logLine(m);
    }
}
// (2.0.59) visitors on their way to you: a map icon that moves with them (same look as the companions'), named
// "<name> (on the way)". VBLIP <slot 0-3> <ped> <name> | VBLIP <slot> off, from ViceNet.exe's visits.
Entity g_visEnt[4]; int g_visBlip[4]; char g_visName[4][64]; bool g_visNamed[4]; Vector3 g_visAt[4];
void visBlipOff(int i) {
    if (g_visBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_visBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
    g_visBlip[i] = 0; g_visNamed[i] = false;
}
void visBlipTick() {
    for (int i = 0; i < 4; ++i) {
        Entity e = g_visEnt[i];
        if (!e.valid()) { if (g_visBlip[i]) visBlipOff(i); continue; }
        if (!ENTITY::DOES_ENTITY_EXIST(e) || PED::IS_PED_DEAD_OR_DYING(e, TRUE) || findComp(e)) { visBlipOff(i); continue; }  // a companion has their own icon
        Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE);
        if (!g_visBlip[i] || !blipLive(g_visBlip[i])) {
            g_visBlip[i] = 0; g_visNamed[i] = false;
            if (!nativeOk(N_BLIP_ADD_COORDS)) continue;
            g_visBlip[i] = vh::invoke<int>(N_BLIP_ADD_COORDS, g_compBlipType, v3(c.x, c.y, c.z));
            if (!g_visBlip[i] && g_compBlipType != 0x9A7FB0BFu) g_visBlip[i] = vh::invoke<int>(N_BLIP_ADD_COORDS, 0x9A7FB0BFu, v3(c.x, c.y, c.z));
            if (g_visBlip[i] && g_compBlipStyle && nativeOk(N_BLIP_COLOUR)) vh::invoke<bool>(N_BLIP_COLOUR, g_visBlip[i], TRUE, int(g_compBlipStyle));
            g_visAt[i] = c;
        } else if (dist3(c, g_visAt[i]) >= 1.f) {
            if (blipMove(g_visBlip[i], c)) g_visAt[i] = c;
            else if (dist3(c, g_visAt[i]) > 12.f) { visBlipOff(i); continue; }
        }
        if (g_visBlip[i] && !g_visNamed[i] && g_visName[i][0]) {
            char nm[96]; scpy(nm, g_visName[i], sizeof nm); size_t n = slen(nm); scpy(nm + n, " (on the way)", sizeof(nm) - n);
            g_visNamed[i] = true;
            blipName(g_visBlip[i], nm);
        }
    }
}
// every 250 ms: the icons follow their companions
void compBlipMove() {
    visBlipTick();
    for (int i = 0; i < 8; ++i) {
        if (!g_compBlip[i] || !(g_compBlipOn[i] == g_comp[i].ped)) continue;
        Entity e = g_comp[i].ped;
        if (!e.valid() || !ENTITY::DOES_ENTITY_EXIST(e)) continue;
        Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE);
        if (dist3(c, g_compBlipAt[i]) < 1.f) continue;
        if (blipMove(g_compBlip[i], c)) g_compBlipAt[i] = c;
        else if (dist3(c, g_compBlipAt[i]) > 12.f) { compBlipMake(i, e); }
    }
}
bool g_compBlipWait[8];
void compBlips() {
    lookNames();
    for (int i = 0; i < 8; ++i) {
        Entity e = g_comp[i].ped;
        // (2.0.41) waiting companions keep their marker too (you need to find them again), named "(waiting)"
        bool want = e.valid() && ENTITY::DOES_ENTITY_EXIST(e);
        bool have = g_compBlip[i] && g_compBlipOn[i] == e && blipLive(g_compBlip[i]);
        if (have && g_compBlipWait[i] != g_comp[i].waiting) { g_compBlipNamed[i] = false; g_compLabel[i] = 0; }
        g_compBlipWait[i] = g_comp[i].waiting;
        if (!want) {
            if (g_compBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_compBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
            g_compBlip[i] = 0; g_compBlipOn[i] = Entity{};
            continue;
        }
        if (!have) compBlipMake(i, e);
        // the blip's name as plain text through the game's own blip naming (any length), else a borrowed label
        if (g_compBlip[i] && !g_compBlipNamed[i] && g_compName[i][0] && g_compNameFor[i] == e) {
            char nm[96]; scpy(nm, g_compName[i], sizeof nm); size_t n = slen(nm); scpy(nm + n, g_comp[i].waiting ? " (waiting)" : " (with you)", sizeof(nm) - n);
            if (blipName(g_compBlip[i], nm)) { g_compBlipNamed[i] = true; g_compLabel[i] = 1; }
        }
        if (g_compBlip[i] && !g_compLabel[i] && g_compName[i][0] && g_compNameFor[i] == e && g_nSetLabel && nativeOk(N_BLIP_TEXT)) {
            for (int k = 0; k < int(sizeof(g_blipLabelTry) / sizeof(g_blipLabelTry[0])); ++k) {
                uint32_t lab = joaat(g_blipLabelTry[(g_blipLabelNext + k) % (sizeof(g_blipLabelTry) / sizeof(g_blipLabelTry[0]))]);
                bool inUse = false;
                for (int j = 0; j < 8; ++j) if (j != i && g_compLabel[j] == lab) inUse = true;
                if (inUse) continue;
                if (vh::invoke<bool>(g_nSetLabel, lab, reinterpret_cast<Any>(g_compName[i]))) {
                    g_compLabel[i] = lab;
                    vh::invoke<void>(N_BLIP_TEXT, g_compBlip[i], lab);
                    break;
                }
            }
            if (!g_compLabel[i]) g_compLabel[i] = 1;
        }
    }
}

#include "carhit.h"  // what the player's car hit
void sendSnapshot() {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || !ENTITY::DOES_ENTITY_EXIST(me)) return;
    Vector3 pc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    scanPeds(me, pc);
    calmNear(me, pc);
    evBlockTick();      // (2.2.39)
    protTick(me, pc);   // (2.2.39)
    if (g_muteSpeech) applyMute(true);
    if (g_mutePain && nativeOk(N_DISABLE_PAIN))
        for (int i = 0; i < g_pedCount; ++i) if (!g_pedProt[i]) AUDIO::DISABLE_PED_PAIN_AUDIO(g_peds[i], TRUE);

    int pi = PLAYER::GET_PLAYER_INDEX();
    Entity aim;
    if (PLAYER::IS_PLAYER_FREE_AIMING(pi)) PLAYER::GET_ENTITY_PLAYER_IS_FREE_AIMING_AT(pi, reinterpret_cast<Any>(&aim));
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);

    ++g_rota;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("snap"); o.ki("ms", int64_t(nowMs()));
    o.key("player"); o.ch('{');
    o.key("id"); o.id(me);
    o.kf("x", pc.x); o.kf("y", pc.y); o.kf("z", pc.z);
    o.kf("h", ENTITY::GET_ENTITY_HEADING(me) * RAD2DEG);  // the game gives radians (VISE RE); ViceNet uses degrees
    o.ki("hp", ENTITY::GET_ENTITY_HEALTH(me));
    o.ki("maxhp", ENTITY::GET_ENTITY_MAX_HEALTH(me, FALSE));
    o.ki("wanted", PLAYER::GET_PLAYER_WANTED_LEVEL(me));
    o.kb("veh", veh.valid());
    o.kf("speed", ENTITY::GET_ENTITY_SPEED(veh.valid() ? veh : me));
    if (veh.valid()) {  // the player's vehicle: collisions (crashes), burnouts, damage
        o.kb("vcol", nativeOk(N_COLLIDED) && vh::invoke<bool>(N_COLLIDED, veh));
        carhit::write(o);
        o.kb("vbo", nativeOk(N_BURNOUT) && vh::invoke<bool>(N_BURNOUT, veh));
        o.kb("vroll", nativeOk(N_VEH_ROLLED) && vh::invoke<bool>(N_VEH_ROLLED, veh));
        o.kb("vfire", nativeOk(N_VEH_FIRE) && vh::invoke<bool>(N_VEH_FIRE, veh));
        if (nativeOk(N_ENGINE_HP)) o.kf("veng", vh::invoke<float>(N_ENGINE_HP, veh));
        // (2.0.18) flat tyres and open doors, once a second (riders notice a flat, a door left open)
        static uint64_t vcondAt; static int vflat, vdoors; static Entity vcondVeh;
        if (nowMs() >= vcondAt || veh != vcondVeh) {
            vcondAt = nowMs() + 1000; vcondVeh = veh; vflat = 0; vdoors = 0;
            if (nativeOk(N_TYRE_BURST) && nativeOk(N_WHEEL_COUNT)) {
                int wc = vh::invoke<int>(N_WHEEL_COUNT, veh); if (wc > 6) wc = 6;
                for (int w = 0; w < wc; ++w) if (vh::invoke<bool>(N_TYRE_BURST, veh, uint32_t(w), FALSE)) ++vflat;
            }
            if (nativeOk(N_DOOR_COUNT) && nativeOk(N_DOOR_RATIO)) {
                int dc = vh::invoke<int>(N_DOOR_COUNT, veh); if (dc > 6) dc = 6;
                for (int d = 0; d < dc; ++d) if (vh::invoke<float>(N_DOOR_RATIO, veh, d) > 0.3f) vdoors |= 1 << d;
            }
        }
        if (vflat) o.ki("vflat", vflat);
        if (vdoors) o.ki("vdoors", vdoors);
    }
    o.kb("armed", WEAPON::IS_PED_ARMED(me, 7));
    o.kb("shooting", PED::IS_PED_SHOOTING(me));
    // (2.1.91) a silenced gun (_IS_PED_CURRENT_WEAPON_SILENCED): ViceNet.exe keeps the shots from everyone but
    // your companions, and nearby talk isn't cut off for them
    bool silMe = nativeOk(N_SILENCED) && vh::invoke<bool>(N_SILENCED, me);
    if (silMe) o.kb("sil", true);
    if (PED::IS_PED_SHOOTING(me) && !silMe) g_shotsAt = nowMs();
    o.kb("combat", PED::IS_PED_IN_COMBAT(me, Entity{}));
    o.ki("interior", INTERIOR::GET_INTERIOR_FROM_ENTITY(me));
    o.kb("male", PED::IS_PED_MALE(me));
    o.ki("model", ENTITY::GET_ENTITY_MODEL(me));
    o.key("aim"); o.id(aim);
    o.ki("grp", nativeOk(N_GROUP_HASH) ? int64_t(uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(me))) : 0);
    {
        uint32_t pch = 0;
        if (nativeOk(N_PERSCHAR_FROM_PED) && nativeOk(N_PERSCHAR_HASH)) {
            Entity rec = PERSCHAR::_GET_PERSCHAR_INDEX_FROM_PED_INDEX(me);
            if (rec.valid()) pch = uint32_t(PERSCHAR::VI_GET_PERSCHAR_CHARACTER_HASH(rec));
        }
        o.ki("pc", pch);
        // what the player wears (the story characters' outfit): a change is "changed clothes"
        o.ki("outfit", (pch && nativeOk(N_PERSCHAR_OUTFIT)) ? int64_t(uint32_t(PERSCHAR::_GET_PERSCHAR_OUTFIT(pch))) : 0);
    }
    {
        alignas(16) uint64_t street[2] = {0, 0}, cross[2] = {0, 0};
        if (nativeOk(N_STREET_AT)) PATHFIND::GET_STREET_NAME_AT_COORD(pc, reinterpret_cast<Any>(street), reinterpret_cast<Any>(cross));
        o.ki("street", uint32_t(street[0])); o.ki("cross", uint32_t(cross[0]));
        o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(me) : 0, 16); o.ch('"');
        o.ki("vehmodel", veh.valid() ? int64_t(uint32_t(ENTITY::GET_ENTITY_MODEL(veh))) : 0);
        if (veh.valid() && nativeOk(N_ENTITY_MODEL)) { o.key("vmk"); o.ch('"'); o.hex(modelKey(veh), 16); o.ch('"'); }
        if (veh.valid() && nativeOk(N_SEAT_PED)) o.kb("drv", vh::invoke<Entity>(N_SEAT_PED, veh, -1) == me);
        // (2.0.6) carrying someone, being pulled out of a car, being arrested, wasted
        if (nativeOk(N_CARRYING)) { Entity c = vh::invoke<Entity>(N_CARRYING, me); if (c.valid() && ENTITY::DOES_ENTITY_EXIST(c) && ENTITY::IS_ENTITY_A_PED(c)) { o.key("carry"); o.id(c); } }
        if (nativeOk(N_BEING_JACKED)) o.kb("jkd", vh::invoke<bool>(N_BEING_JACKED, me));
        // (2.1.50) on foot by the car you were last in, its trunk open (door 5, the boot: the door index the game's
        // own scripts use for it, as in V; unconfirmed for VI until it's seen in a log)
        if (!veh.valid() && nativeOk(N_VEH_USING) && nativeOk(N_DOOR_FULLY_OPEN)) {
            Entity lv = PED::GET_VEHICLE_PED_IS_USING(me, TRUE);
            if (lv.valid() && ENTITY::DOES_ENTITY_EXIST(lv) && dist3(ENTITY::GET_ENTITY_COORDS(lv, FALSE), pc) < 6.f)
                o.kb("trunk", vh::invoke<bool>(N_DOOR_FULLY_OPEN, lv, 5));
        }
        if (nativeOk(N_PED_ARRESTED)) o.kb("arr", vh::invoke<int>(N_PED_ARRESTED, me) != 0);
        o.kb("pdead", PED::IS_PED_DEAD_OR_DYING(me, TRUE) != FALSE);
        // (2.0.19) story state, every 5 s: Jason & Lucia's relationship tier and each one's criminal profile
        // (temperament). Read-only script commands VIper's notes document (story.rs); skipped where missing.
        {
            static uint64_t stAt; static int stRel = -1, stBroken = 0, stJ = 0, stL = 0;
            constexpr uint64_t N_REL_TIER = 0x079CC8ACD422F8FDull, N_REL_BROKEN = 0xD91F18C8268DCF73ull, N_TEMP_TIER = 0x6FD083FFCF8D1155ull;
            if (nowMs() >= stAt) {
                stAt = nowMs() + 5000;
                if (nativeOk(N_REL_TIER)) stRel = vh::invoke<int>(N_REL_TIER);
                if (nativeOk(N_REL_BROKEN)) stBroken = vh::invoke<bool>(N_REL_BROKEN) ? 1 : 0;
                if (nativeOk(N_TEMP_TIER)) {
                    const uint32_t jc[2] = {0x072B3FF4u, 0x257E5BACu}, lc[2] = {0xD058819Fu, 0x2FE5AF54u};
                    stJ = 0; stL = 0;
                    for (uint32_t h : jc) { uint32_t t = vh::invoke<uint32_t>(N_TEMP_TIER, h); if (t != 6 && t) { stJ = int(t); break; } }
                    for (uint32_t h : lc) { uint32_t t = vh::invoke<uint32_t>(N_TEMP_TIER, h); if (t != 6 && t) { stL = int(t); break; } }
                }
            }
            if (stRel >= 0) o.ki("srel", stRel);
            if (stBroken) o.kb("sbroken", true);
            if (stJ) o.ki("stj", stJ);
            if (stL) o.ki("stl", stL);
        }
        // the game's own phone is out (ViceNet then shows where its Messages are)
        o.kb("phone", nativeOk(N_PHONE_TASK) && PED::IS_PED_RUNNING_MOBILE_PHONE_TASK(me, FALSE));
        g_sneaking = nativeOk(N_DUCKING) && vh::invoke<bool>(N_DUCKING, me);
        o.kb("stealth", g_sneaking);
        o.kb("conv", nativeOk(N_ANY_CONV) && AUDIO::_IS_ANY_CONVERSATION_PLAYING(FALSE));
        // 1.16: the weapon in hand, the radio station, any game speech playing, what the camera looks at
        if (WEAPON::IS_PED_ARMED(me, 7)) { uint32_t w = pedWeapon(me); if (w) o.ki("wpn", int64_t(w)); }
        if (!veh.valid()) if (uint32_t w = backgun::seenOnPlayer(me)) o.ki("bwpn", int64_t(w));
        if (veh.valid() && nativeOk(N_RADIO_HASH)) o.ki("radio", int64_t(vh::invoke<uint32_t>(N_RADIO_HASH)));
        if (nativeOk(N_ANY_SPEECH)) o.kb("anysp", vh::invoke<bool>(N_ANY_SPEECH));
        if (const char* mv = moveState(me, veh.valid())) { o.key("mv"); o.str(mv); }
        if (!veh.valid()) { if (const char* f = footing(pc)) { o.key("foot"); o.str(f); } }
        // (2.2.11) the car's own entity too: a mission's "get in the car" step compares it with the car it parked
        // (it was never sent, so getting into the car never counted)
        if (veh.valid()) { o.key("vinfo"); o.ch('{'); o.key("id"); o.id(veh); vehSenses(o, veh); o.ch('}'); }
        vehCare(o, me, veh, pc);  // (2.0.90) fuel, repairs, paint: gas stops, repairs and resprays
        // (2.0.56) the game's own stolen flag on the car you're in (IS_VEHICLE_STOLEN)
        if (veh.valid() && nativeOk(0x14E9193CDDCCA2CFull)) o.kb("vstl", VEHICLE::IS_VEHICLE_STOLEN(veh) != FALSE);
        walletOut(o);  // (2.0.56) your money, as the game counts it
        lookProbe(me);
        lookOut(o, pc);
        covWant(me); covTick();  // (2.1.57)
        { int cv = covOf(me); if (cv >= 0) o.ki("cov", cv); }
    }
    o.ch('}');

    Vector3 cc = CAM::GET_FINAL_RENDERED_CAM_COORD();
    Vector3 cr = CAM::GET_FINAL_RENDERED_CAM_ROT(2);
    o.key("cam"); o.ch('{'); o.kf("x", cc.x); o.kf("y", cc.y); o.kf("z", cc.z);
    o.kf("rx", cr.x * RAD2DEG); o.kf("ry", cr.y * RAD2DEG); o.kf("rz", cr.z * RAD2DEG); o.ch('}');

    // Paused / in the background: the game timer stops in the pause menu; fg = the game window has focus.
    o.ki("gt", nativeOk(N_GAME_TIMER) ? int64_t(MISC::GET_GAME_TIMER()) : -1);
    {
        DWORD fpid = 0;
        void* fw = GetForegroundWindow();
        if (fw) GetWindowThreadProcessId(fw, &fpid);
        o.kb("fg", fpid == GetCurrentProcessId());
    }
    o.key("clock"); o.ch('{');
    o.ki("h", CLOCK::GET_CLOCK_HOURS()); o.ki("m", CLOCK::GET_CLOCK_MINUTES());
    o.ki("dow", CLOCK::GET_CLOCK_DAY_OF_WEEK()); o.ki("day", CLOCK::GET_CLOCK_DAY_OF_MONTH());
    o.ki("mon", CLOCK::GET_CLOCK_MONTH()); o.ki("yr", CLOCK::GET_CLOCK_YEAR());
    o.ch('}');
    o.key("weather"); o.ch('{');
    o.ki("prev", MISC::GET_PREV_WEATHER_TYPE_HASH_NAME()); o.ki("next", MISC::GET_NEXT_WEATHER_TYPE_HASH_NAME());
    // (2.0.88) what's really falling (the weather type's name said "showers" while it was dry) and how far the
    // change from prev to next has got (0..1)
    if (nativeOk(N_RAIN_LEVEL)) { float rl = vh::invoke<float>(N_RAIN_LEVEL); if (rl == rl && rl >= 0.f && rl < 100.f) o.kf("rain", rl); }
    if (nativeOk(N_WEATHER_STATE)) {
        alignas(16) uint64_t wp[2] = {0, 0}, wn[2] = {0, 0}; alignas(16) float wm[4] = {0, 0, 0, 0};
        vh::invoke<void>(N_WEATHER_STATE, reinterpret_cast<Any>(wp), reinterpret_cast<Any>(wn), reinterpret_cast<Any>(wm));
        if (wm[0] == wm[0] && wm[0] >= 0.f && wm[0] <= 1.f) o.kf("mix", wm[0]);
    }
    o.ch('}');
    o.kb("explosion", nativeOk(N_EXPLOSION) && FIRE::IS_EXPLOSION_IN_SPHERE(-1, pc, 80.f));

    o.key("peds"); o.ch('[');
    // 1.16.1: GET_AMBIENT_VOICE_NAME_HASH crashed the game under VISE (it reads a ped's audio entity without a
    // null check). Voices come from the ViceNet ID now, so it is never called.
    bool voiceOk = false;
    // (2.1.38) wanted: which cops have a clear line of sight to you (the 8 checked per update, within 120 m)
    bool wantedNow = PLAYER::GET_PLAYER_WANTED_LEVEL(me) > 0;
    int copLos = 0;
    static const uint32_t kPlayerCop = joaat("REL_PLAYER_COP");
    for (int i = 0; i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
        if (i) o.ch(',');
        o.ch('{');
        o.key("id"); o.id(p);
        o.kf("x", c.x); o.kf("y", c.y); o.kf("z", c.z);
        o.kf("h", ENTITY::GET_ENTITY_HEADING(p) * RAD2DEG);
        o.ki("model", ENTITY::GET_ENTITY_MODEL(p));
        o.kb("male", PED::IS_PED_MALE(p));
        o.kb("human", PED::IS_PED_HUMAN(p));
        int hpNow = ENTITY::GET_ENTITY_HEALTH(p);
        carhit::g_seen[i] = {p, hpNow};
        o.ki("hp", hpNow);
        o.kb("dead", PED::IS_PED_DEAD_OR_DYING(p, TRUE));
        // (2.0.18) downed (knocked out, alive) vs dying vs dead, from the game itself: only when it can matter
        if (nativeOk(N_DEATH_STATE) && (ENTITY::GET_ENTITY_HEALTH(p) < 160 || PED::IS_PED_RAGDOLL(p) || dist3(c, pc) < 30.f)) {  // (2.0.34) knocked out with health left too
            int ds = vh::invoke<int>(N_DEATH_STATE, p);
            if (ds) o.ki("ds", ds);
        }
        bool inVeh = PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE);
        o.kb("veh", inVeh);
        // vehicles around: speed (crash = a sudden stop), burnouts, horns, fire, rollovers, who rides with the player
        if (inVeh && dist3(c, pc) < 80.f) {
            Entity pv = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
            if (pv.valid()) {
                o.kf("vs", ENTITY::GET_ENTITY_SPEED(pv));
                if (nativeOk(N_ENTITY_MODEL)) { o.key("vmk"); o.ch('"'); o.hex(modelKey(pv), 16); o.ch('"'); }
                if (nativeOk(N_SEAT_PED) && vh::invoke<Entity>(N_SEAT_PED, pv, -1) == p) o.kb("drv", true);
                if (pv == PED::GET_VEHICLE_PED_IS_USING(me, FALSE)) o.kb("inpv", true);
                if (nativeOk(N_BURNOUT) && vh::invoke<bool>(N_BURNOUT, pv)) o.kb("bo", true);
                if (nativeOk(N_HORN) && vh::invoke<bool>(N_HORN, p)) o.kb("hn", true);
                if (nativeOk(N_VEH_FIRE) && vh::invoke<bool>(N_VEH_FIRE, pv)) o.kb("vf", true);
                if (nativeOk(N_VEH_ROLLED) && vh::invoke<bool>(N_VEH_ROLLED, pv)) o.kb("vr", true);
                if (nativeOk(N_COLLIDED) && carhit::bumped(pv)) o.kb("vc", true);  // not the road
                if (nativeOk(N_ON_BIKE) && PED::IS_PED_ON_ANY_BIKE(p)) o.kb("bike", true);
            }
        }
        if (nativeOk(N_HIT_BY_VEH) && dist3(c, pc) < 60.f && vh::invoke<bool>(N_HIT_BY_VEH, p)) o.kb("hitv", true);
        o.kb("combat", PED::IS_PED_IN_COMBAT(p, Entity{}));
        o.kb("flee", PED::IS_PED_FLEEING(p));
        // (2.2.1) cowering (fear without running), and where the last hit landed (hurt people close by only)
        if (dist3(c, pc) < 40.f) {
            if (nativeOk(N_COWERING) && vh::invoke<int>(N_COWERING, p) != 0) o.kb("cow", true);
            // (2.2.4) can they hear you right now (the game's own hearing check, _CAN_PED_HEAR_TARGET_PED)
            if (nativeOk(N_CAN_HEAR)) o.kb("hr", vh::invoke<bool>(N_CAN_HEAR, p, me));
            if (nativeOk(N_LAST_BONE) && ENTITY::GET_ENTITY_HEALTH(p) < 200 && !PED::IS_PED_DEAD_OR_DYING(p, TRUE)) {
                int bone = 0;
                if (vh::invoke<bool>(N_LAST_BONE, p, reinterpret_cast<Any>(&bone)) && bone != 0) o.ki("bn", bone);
            }
        }
        bool shootingP = PED::IS_PED_SHOOTING(p);
        o.kb("shoot", shootingP);
        bool silP = shootingP && nativeOk(N_SILENCED) && vh::invoke<bool>(N_SILENCED, p);  // (2.1.91)
        if (silP) o.kb("sil", true);
        if (shootingP && !silP && dist3(c, pc) < 90.f) g_shotsAt = nowMs();  // (2.1.74) gunfire near you: talk packages let go
        bool armedP = WEAPON::IS_PED_ARMED(p, 7);
        o.kb("armed", armedP);
        pedSenses(o, p, c, dist3(c, pc), inVeh, armedP, i);
        o.kb("ragdoll", PED::IS_PED_RAGDOLL(p));
        // (2.1.38) shot or beaten down but conscious: on the ground, crawling or writhing (the game's writhe task)
        if (nativeOk(N_WRITHE) && dist3(c, pc) < 60.f && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && TASK::IS_PED_IN_WRITHE(p)) o.kb("wr", true);
        o.kb("dmg", nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(p, me, TRUE, TRUE));
        if (warpedRecently(p)) o.kb("wrp", true);  // (2.0.89) just teleported by ViceNet
        o.ki("rel", nativeOk(N_REL_BETWEEN) ? PED::GET_RELATIONSHIP_BETWEEN_PEDS(p, me) : 255);
        uint32_t vh = voiceOk ? uint32_t(AUDIO::GET_AMBIENT_VOICE_NAME_HASH(p)) : 0;
        g_pedVoice[i] = vh;
        o.ki("voice", int64_t(int32_t(vh)));
        uint32_t grpH = nativeOk(N_GROUP_HASH) ? uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(p)) : 0;
        o.ki("grp", int64_t(grpH));
        // (2.1.38) a cop's line of sight to you while you're wanted (the same LOS check as "los", from their side)
        if (wantedNow && copLos < 8 && grpH && (grpH == 0xA49E591Cu || grpH == kPlayerCop) && dist3(c, pc) < 120.f &&
            nativeOk(N_LOS_ENTITY) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE)) {
            ++copLos;
            o.kb("csee", ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(p, me, 17, FALSE));
        }
        uint32_t pch = persCharOf(p);
        o.ki("pc", pch);
        o.kb("prot", g_pedProt[i]);
        o.ki("int", nativeOk(N_INTERIOR_OF) ? INTERIOR::GET_INTERIOR_FROM_ENTITY(p) : -1);
        if (dist3(c, pc) < 30.f) { covWant(p); int cv = covOf(p); if (cv >= 0) o.ki("cov", cv); }  // (2.1.57) under cover
        // (1.17) line of sight from the player, for voice occlusion (close peds only; the same check stealth uses)
        if (g_threatEv && dist3(c, pc) < 25.f && nativeOk(N_RESPONDING_THREAT) && !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE))
            o.kb("thr", vh::invoke<bool>(N_RESPONDING_THREAT, p));
        if (g_voiceLos && dist3(c, pc) < 25.f && nativeOk(N_LOS_ENTITY)) o.kb("los", ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(me, p, 17, FALSE));
        // In a car with the windows up, they can't hear the player (bikes and open windows: they can).
        if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            bool open = nativeOk(N_ON_BIKE) && PED::IS_PED_ON_ANY_BIKE(p);
            if (!open && nativeOk(N_VEH_USING) && nativeOk(N_SEAT_USING) && nativeOk(N_WINDOW_INTACT)) {
                Entity v = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
                int seat = PED::GET_SEAT_PED_IS_USING(p);
                if (v.valid() && seat >= -1 && seat <= 2) open = !VEHICLE::IS_VEHICLE_WINDOW_INTACT(v, seat + 1);
            }
            o.kb("open", open);
        }
        bool scen = nativeOk(N_USING_SCENARIO) && PED::IS_PED_USING_ANY_SCENARIO(p, FALSE);
        o.kb("scen", scen);
        if (nativeOk(N_PED_IN_CONV) && dist3(c, pc) < 30.f) o.kb("conv", AUDIO::_IS_PED_IN_ANY_CONVERSATION(p, FALSE));
        // which scenario (its type hash): what ambient peds really do, to check the emote labels against
        if (scen && nativeOk(N_SCEN_TYPE)) o.ki("scnt", int64_t(uint32_t(TASK::_GET_SCENARIO_POINT_TYPE_PED_IS_USING(p))));
        // on their phone right now (the game's own phone task): which scenarios really are phone ones
        if (scen && nativeOk(N_PHONE_TASK)) o.kb("ph", PED::IS_PED_RUNNING_MOBILE_PHONE_TASK(p, FALSE));
        // Stealth: while the player sneaks, who has them in sight (facing them, clear line of sight, close
        // enough) and who has detected them (in combat with them).
        if (g_sneaking && dist3(c, pc) < 45.f) {
            bool sees = nativeOk(N_FACING_PED) && nativeOk(N_LOS_ENTITY) && PED::IS_PED_FACING_PED(p, me, 120.f) &&
                        ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(p, me, 17, FALSE);
            o.kb("sees", sees);
        }
        // A fight: who this ped is fighting (the player first, then the other peds near), for the sides.
        if (nativeOk(N_IN_COMBAT_WITH) && PED::IS_PED_IN_COMBAT(p, Entity{})) {
            if (PED::IS_PED_IN_COMBAT(p, me)) { o.key("tgt"); o.str("player"); }
            else for (int j = 0; j < g_pedCount; ++j) {
                if (j == i || dist3(c, ENTITY::GET_ENTITY_COORDS(g_peds[j], FALSE)) > 60.f) continue;
                if (PED::IS_PED_IN_COMBAT(p, g_peds[j])) { o.key("tgt"); o.id(g_peds[j]); break; }
            }
        }
        Companion* cp = findComp(p);
        o.kb("follower", cp != nullptr); o.kb("guard", cp && cp->guard);
        o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(p) : 0, 16); o.ch('"');
        if (nativeOk(N_POP_TYPE)) o.ki("pop", int64_t(vh::invoke<uint32_t>(N_POP_TYPE, p)));
        // where the head is on screen (for the portrait the vision model describes), close peds only
        if (nativeOk(N_SCREEN_COORD) && dist3(c, pc) < 45.f) {
            alignas(16) float sx[4] = {-1, 0, 0, 0}, sy[4] = {-1, 0, 0, 0};
            if (GRAPHICS::GET_SCREEN_COORD_FROM_WORLD_COORD(v3(c.x, c.y, c.z + 0.65f), reinterpret_cast<Any>(sx), reinterpret_cast<Any>(sy))) {
                o.kf("sx", sx[0]); o.kf("sy", sy[0]);
            }
        }
        o.ch('}');
    }
    o.ch(']');
    // buddyPairs(o, pc): off (1.16.1): its signature is unverified; companions come from the ped group and movement
    // vehicles around (parked or driving): model key, where, speed, driven or not; the closest 12 in 60 m
    if (nativeOk(N_NEARBY_VEHS)) {
        alignas(16) uint64_t vb[8] = {};
        vh::invoke<void>(N_NEARBY_VEHS, me, reinterpret_cast<Any>(vb));
        uint64_t arr = vb[0];
        o.key("vehs"); o.ch('[');
        if (readable(arr, 0x30)) {
            const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
            uint64_t count = q[2];
            if (count <= 256 && readable(arr + 0x28, size_t(count) * 16)) {
                int n = 0;
                Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
                for (uint64_t k = 0; k < count && n < 12; ++k) {
                    Entity v; v.a = q[5 + k * 2]; v.b = q[6 + k * 2];
                    if (!v.valid() || !ENTITY::DOES_ENTITY_EXIST(v)) continue;
                    Vector3 vc = ENTITY::GET_ENTITY_COORDS(v, FALSE);
                    if (dist3(vc, pc) > 60.f) continue;
                    if (n++) o.ch(',');
                    o.ch('{'); o.key("id"); o.id(v); o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(v) : 0, 16); o.ch('"');
                    o.kf("x", vc.x); o.kf("y", vc.y); o.kf("z", vc.z); o.kf("sp", ENTITY::GET_ENTITY_SPEED(v));
                    if (nativeOk(N_SEAT_PED)) { Entity d = vh::invoke<Entity>(N_SEAT_PED, v, -1); if (d.valid()) { o.key("drv"); o.id(d); } }
                    if (v == mine) o.kb("mine", true);
                    if (n <= 8 && dist3(vc, pc) < 40.f) vehSenses(o, v);
                    o.ch('}');
                }
            }
        }
        o.ch(']');
    }
 o.ch('}');
    sendLine();
}

void sendScripts() {
    if (!nativeOk(N_THREAD_RESET) || !nativeOk(N_THREAD_NEXT) || !nativeOk(N_THREAD_HASH)) return;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("scripts"); o.key("h"); o.ch('[');
    SCRIPT::SCRIPT_THREAD_ITERATOR_RESET();
    for (int i = 0; i < 400; ++i) {
        int id = SCRIPT::SCRIPT_THREAD_ITERATOR_GET_NEXT_THREAD_ID();
        if (id == 0) break;
        if (i) o.ch(',');
        o.u64(uint32_t(SCRIPT::_GET_HASH_OF_THREAD(id)));
    }
    o.ch(']'); o.ch('}');
    sendLine();
}

// ---------------------------------------------------------------- actions
struct PendingFollow { Entity ped, veh; uint64_t until = 0; };
PendingFollow g_pendingFollow;

// FollowInCar driving (2.0.32-39). The game's escort task only steers relative to your car: it holds the spot
// behind you when they're already on your road going your way, but it doesn't route - on the other side of a
// divided road, a parallel service lane or facing the wrong way it just drives alongside and never turns
// round (the "can't get behind me"). So each follower is a "chaser" this plugin re-judges twice a second:
//   - right behind you (within 45 m, not ahead of you, facing roughly your way): the escort, "behind" position;
//   - anywhere else: a real route (TASK_VEHICLE_DRIVE_TO_COORD, road network, U-turns and wrong-way allowed)
//     to a point 10 m behind your car, refreshed every 2.5 s as you move;
//   - you on foot: drive to you.
// Chase driving style (avoid cars/peds/objects, wrong way allowed, shortest path, change lanes round
// obstructions; no stopping for cars or lights), top driver ability and aggression, events blocked.
struct Chaser { Entity ped; uint64_t until = 0, next = 0, retask = 0; int mode = 0; float tx = 0, ty = 0; int nearS = 5, midS = 10, farS = 20; Entity hardVeh; };
Chaser g_chase[8];
// (2.0.60) every drive ViceNet gives is the game's normal everyday driving now: the style a companion you dismiss
// drives off with (TASK_VEHICLE_DRIVE_WANDER, 786603: stops for cars, peds and lights, keeps to its lane, no wrong
// way) at town speeds. The old chase style (round traffic, through lights, wrong way, 70 m/s, aggression 1.0)
// and the "fast" hurry style were the chaos.
constexpr uint32_t kCalm = 786603u;
constexpr float kCalmSpeed = 15.f;      // m/s (~34 mph): to a place
constexpr float kCalmFollowSpeed = 20.f;  // m/s (~45 mph): after your car, so they keep up a little
constexpr uint32_t kChase = kCalm;
// (2.1.88) your companions' cars after you (drive_car ",rush"): no stopping at lights and no queuing behind cars,
// they steer round cars, people and things instead, and back up when stuck. Still on their side of the road (no
// wrong way: the old chase style's chaos). The bits as GTA V's driving styles have them (786603, kCalm, reads the
// same way here): 4 round vehicles, 8 round empty vehicles, 16 round peds, 32 round objects,
// 262144 + 524288 as in kCalm; left out from kCalm: 1 stop for vehicles, 2 stop for peds, 128 stop at lights.
// (2.1.89) no 1024 (reverse) any more: with it they reversed far too much, whole stretches backwards
constexpr uint32_t kRush = 4u | 8u | 16u | 32u | 262144u | 524288u;

// (2.2.31) Follow-in-car supervisor: one companion driver after you, run here every 200 ms instead of a drive order
// from ViceNet.exe every 6 s. ViceNet.exe still owns who drives which car (CARFOL <driver> <veh> <max m/s> <rush>
// <slot> <task> <gen>; "CARFOL <driver> off <gen>"); this keeps the driving task and its speed:
//  - one driving task, kept: issued again only when the target changes (your car, you on foot, the spot near you),
//    the mode changes, it has clearly ended (stopped far from you while you move, 6 s), or after parking
//  - the speed is set on the running task (SET_DRIVE_TASK_CRUISE_SPEED) every tick, never by recreating the task:
//    up to your speed plus a catch-up that shrinks with the gap, capped by "Companions' car speed"; braking
//    distance from the closing speed (v^2 / 2a, a 5 m/s^2, plus their following gap) starts slowing them early;
//    a stopped target gets the approach ceilings (35/25/15/8/4 mph by distance, 100/60/35/20/10 m), then a stop
//  - more than 8 m up or down from you counts as not close (another road or level), so nobody brakes for a bridge
//  - you on foot: never your exact spot: the nearest road node to you, offset by their convoy slot
//  - task kind: "coord" (the drive-to-coordinate task, as before: the default), "follow" (TASK_VEHICLE_FOLLOW on
//    your car) or "escort" (TASK_VEHICLE_ESCORT): Settings, so the old way stays when the native ones misbehave
//  - the driver seat is checked (GET_PED_IN_VEHICLE_SEAT): not at the wheel, it says so (need_driver) and does nothing
//  - a state line goes to ViceNet.exe every second (carfol): mode, speeds, gap, closing speed, braking need,
//    cruise speed asked, task reissues
struct CarFol { Entity p, veh, target; int gen = 0, slot = 0, task = 0, reissues = 0, mode = 0; float maxS = 24.f; bool rush = false;
                uint64_t next = 0, issuedAt = 0, stillSince = 0, moveSince = 0, stuckSince = 0, report = 0; float lastCruise = -1.f; Vector3 dest{}; bool parked = false; };
CarFol g_carfol[8];
const char* kCfMode[] = {"idle", "following", "catching_up", "decelerating", "approaching_stationary", "parking", "parked_waiting", "need_driver"};
CarFol* carfolFind(const Entity& p) { for (auto& f : g_carfol) if (f.p.valid() && f.p == p) return &f; return nullptr; }
bool carfolActive(const Entity& p) { return carfolFind(p) != nullptr; }
float cfStationaryCap(float d) {
    if (d > 100.f) return 15.6f; if (d > 60.f) return 11.2f; if (d > 35.f) return 6.7f; if (d > 20.f) return 3.6f; if (d > 10.f) return 1.8f; return 0.f;
}
void carfolTick(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid()) return;
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    Entity mv = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    bool meIn = mv.valid() && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE);
    float ms = ENTITY::GET_ENTITY_SPEED(meIn ? mv : me);
    for (auto& f : g_carfol) {
        if (!f.p.valid() || now < f.next) continue;
        f.next = now + 200;
        if (!ENTITY::DOES_ENTITY_EXIST(f.p) || PED::IS_PED_DEAD_OR_DYING(f.p, TRUE) || !ENTITY::DOES_ENTITY_EXIST(f.veh)) { f = CarFol{}; continue; }
        if (PED::IS_PED_IN_COMBAT(f.p, Entity{})) continue;  // a fight comes first: the game's combat AI has them
        int mode = f.mode;
        bool atWheel = nativeOk(N_SEAT_PED) && vh::invoke<Entity>(N_SEAT_PED, f.veh, -1) == f.p;
        Vector3 vc = ENTITY::GET_ENTITY_COORDS(f.veh, FALSE);
        float vs = ENTITY::GET_ENTITY_SPEED(f.veh);
        if (!atWheel) { mode = 7; }
        else {
            // the target: you moving in a car (your car), else a road spot near you
            if (ms < 1.5f) { if (!f.stillSince) f.stillSince = now; f.moveSince = 0; } else { if (!f.moveSince) f.moveSince = now; if (now - f.moveSince > 1000) f.stillSince = 0; }
            bool stationary = f.stillSince && now - f.stillSince > 1500;
            Vector3 tp = meIn ? ENTITY::GET_ENTITY_COORDS(mv, FALSE) : mc;
            float dz = vc.z - tp.z; if (dz < 0) dz = -dz;
            float dx = vc.x - tp.x, dy = vc.y - tp.y;
            float d = __builtin_sqrtf(dx * dx + dy * dy);
            float effD = dz > 8.f ? (d < 150.f ? 150.f : d) : d;  // another road or level: not "close"
            float gap = 10.f + 9.f * float(f.slot);
            float closing = vs - ms;  // roughly: how much faster they go than you
            float brakeNeed = closing > 0.f ? (closing * closing) / 10.f + gap : gap;
            float want;
            if (f.parked) {
                if ((meIn && (effD > 35.f || ms >= 4.f)) || (!meIn && effD > 60.f)) { f.parked = false; f.issuedAt = 0; }
            }
            if (f.parked) { mode = 6; want = 0.f; }
            else if (stationary) {
                float cap = cfStationaryCap(effD - 10.f * float(f.slot));
                want = cap;
                mode = effD > 35.f ? 4 : 3;
                if (effD <= 25.f + 8.f * float(f.slot) && vs < 3.f) {
                    f.parked = true; mode = 5;
                    if (nativeOk(N_TEMP_ACTION)) vh::invoke<void>(N_TEMP_ACTION, f.p, f.veh, 6, 8000);  // brake to a stop
                    PED::SET_PED_KEEP_TASK(f.p, TRUE);
                    want = 0.f;
                }
            } else {
                want = ms + 0.25f * (effD - gap);
                if (effD - gap < brakeNeed) want = ms < want ? ms : want;
                mode = effD > 120.f ? 2 : 1;
            }
            if (want > f.maxS) want = f.maxS;
            if (want < 0.f) want = 0.f;
            // the task: issued once, again only when it has to be
            Entity wantTarget = meIn ? mv : Entity{};
            bool targetChanged = wantTarget != f.target;
            bool ended = !f.parked && !stationary && vs < 1.f && effD > 40.f && f.issuedAt && now - f.issuedAt > 6000;
            if (!f.stuckSince && ended) f.stuckSince = now; if (!ended) f.stuckSince = 0;
            bool needDest = !meIn && (f.dest.x == 0.f || (f.dest.x - mc.x) * (f.dest.x - mc.x) + (f.dest.y - mc.y) * (f.dest.y - mc.y) > 30.f * 30.f);
            if (!f.parked && (!f.issuedAt || targetChanged || needDest || (meIn && f.task == 0 && now - f.issuedAt > 6000 && effD > 30.f) || (f.stuckSince && now - f.stuckSince > 6000))) {
                f.target = wantTarget; f.issuedAt = now; f.stuckSince = 0; ++f.reissues;
                if (nativeOk(N_DRIVER_ABILITY)) vh::invoke<void>(N_DRIVER_ABILITY, f.p, 1.0f);
                if (nativeOk(N_DRIVER_AGGR)) vh::invoke<void>(N_DRIVER_AGGR, f.p, f.rush ? 0.3f : 0.1f);
                PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(f.p, TRUE);
                uint32_t style = f.rush ? kRush : kCalm;
                float sp = want > 5.f ? want : 5.f;
                if (meIn && f.task == 1 && nativeOk(N_VEH_FOLLOW)) {
                    vh::invoke<void>(N_VEH_FOLLOW, f.p, f.veh, mv, sp, int(style), int(gap), 0);
                } else if (meIn && f.task == 2 && nativeOk(N_ESCORT)) {
                    vh::invoke<void>(N_ESCORT, f.p, f.veh, mv, -1, sp, int(style), gap, 0, 20.f);
                } else if (nativeOk(N_DRIVE_TO_COORD)) {
                    Vector3 dest = tp;
                    if (!meIn) {  // you on foot: the road near you, never your exact spot
                        alignas(16) float np[4] = {0, 0, 0, 0}, hd[4] = {0, 0, 0, 0};
                        if (nativeOk(N_CLOSEST_NODE) && vh::invoke<bool>(N_CLOSEST_NODE, v3(mc.x, mc.y, mc.z), reinterpret_cast<Any>(np), reinterpret_cast<Any>(hd), 1) && (np[0] != 0 || np[1] != 0)) {
                            float hr = hd[0] * 0.0174533f;
                            dest = v3(np[0] - fsin(hr) * 9.f * float(f.slot), np[1] + fsin(hr + 1.5707963f) * 9.f * float(f.slot), np[2]);
                        }
                        f.dest = v3(mc.x, mc.y, mc.z);
                    }
                    vh::invoke<void>(N_DRIVE_TO_COORD, f.p, f.veh, dest, sp, 1, 0u, int(style), meIn ? gap : 15.f, -1.f);
                }
                PED::SET_PED_KEEP_TASK(f.p, TRUE);
                f.lastCruise = sp;
            } else if (!f.parked && nativeOk(N_CRUISE_SPEED) && (f.lastCruise < 0.f || want - f.lastCruise > 0.5f || f.lastCruise - want > 0.5f)) {
                vh::invoke<void>(N_CRUISE_SPEED, f.p, want);  // the speed, on the running task
                f.lastCruise = want;
            }
            if (now >= f.report) {
                f.report = now + 1000;
                Out& o = g_out; o.reset();
                o.ch('{'); o.key("t"); o.str("carfol"); o.key("id"); o.id(f.p); o.ki("gen", f.gen); o.key("mode"); o.str(kCfMode[mode]);
                o.kf("d", effD); o.kf("dz", dz); o.kf("my", vs); o.kf("you", ms); o.kf("closing", closing); o.kf("brake_m", brakeNeed); o.kf("cruise", f.lastCruise < 0 ? 0 : f.lastCruise);
                o.kf("max", f.maxS); o.ki("reissues", f.reissues); o.ki("task", f.task); o.ki("style", int(f.rush ? kRush : kCalm)); o.kb("parked", f.parked); o.ch('}');
                sendLine();
            }
        }
        if (mode == 7 && now >= f.report) {
            f.report = now + 1000;
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("carfol"); o.key("id"); o.id(f.p); o.ki("gen", f.gen); o.key("mode"); o.str(kCfMode[7]); o.kf("my", vs); o.ch('}');
            sendLine();
        }
        f.mode = mode;
    }
}
void chaseTask(Chaser& c, bool force) {
    Entity p = c.ped;
    Entity me = PLAYER::PLAYER_PED_ID();
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
    if (!veh.valid() || !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) return;
    Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    bool inCar = mine.valid() && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE);
    uint64_t now = nowMs();
    // (2.0.58) their car, once, made harder to wreck: an engine that doesn't wear down, tyres that don't burst,
    // parts that don't come off - a car the game reads as wrecked is one a driver gets out of
    if (c.hardVeh != veh) {
        c.hardVeh = veh;
        if (nativeOk(0x58E3D977B71B3EC8ull)) VEHICLE::SET_VEHICLE_ENGINE_CAN_DEGRADE(veh, FALSE);
        if (nativeOk(0xCAEF901A142F5B16ull)) VEHICLE::SET_VEHICLE_TYRES_CAN_BURST(veh, FALSE);
        if (nativeOk(0x4B9B99EE3A1262A6ull)) VEHICLE::SET_VEHICLE_CAN_BREAK(veh, FALSE);
    }
    // (2.0.50) always a set destination (they drive well to one; the escort and follow tasks wandered): where
    // you are - 10 m behind your car when you drive - refreshed on a timer by distance: every 5 s within 100 m,
    // 10 s within 300 m, 20 s further off (the seconds come with drive_after from ViceNet.exe's settings)
    int mode = 3;  // 2 you're driving, 3 you're on foot
    Vector3 pv = ENTITY::GET_ENTITY_COORDS(inCar ? mine : me, FALSE), cv = ENTITY::GET_ENTITY_COORDS(veh, FALSE);
    // (2.1.80) exactly the IntelEngine crew's driving (crewcar.go: drive_car "x,y,z,10,fast"), which drives well:
    // to where you ARE (not a point worked out 10 m behind your car, which could fall off the road or in the
    // other lane and kept changing the route), 18 m/s, the everyday style, driver ability 1.0, stopping 10 m
    // short, a fresh route every 6 s, no cruise-speed override
    Vector3 dest = pv;
    if (inCar) mode = 2;
    float dx = cv.x - pv.x, dy = cv.y - pv.y;
    float d = __builtin_sqrtf(dx * dx + dy * dy);
    // (2.0.55) you on foot: they pull up and stop within 50 m of you (mode 4, parked; driving again past 60 m).
    // You getting out changes the mode, so the new destination (you) goes out on the next check (0.5 s)
    if (!inCar && (d <= 50.f || (c.mode == 4 && d <= 60.f))) {
        if (c.mode == 4 && !force) return;
        c.mode = 4;
        c.retask = now + 5000;
        if (nativeOk(N_TEMP_ACTION)) vh::invoke<void>(N_TEMP_ACTION, p, veh, 6, 8000);  // brake to a stop
        PED::SET_PED_KEEP_TASK(p, TRUE);
        return;
    }
    int every = 6;  // (2.1.80) the crew's 6 s (the near/mid/far seconds aren't used for this any more)
    bool due = force || mode != c.mode || now >= c.retask;
    if (!due) return;
    c.mode = mode;
    c.retask = now + uint64_t(every) * 1000;
    c.tx = dest.x; c.ty = dest.y;
    if (nativeOk(N_DRIVER_ABILITY)) vh::invoke<void>(N_DRIVER_ABILITY, p, 1.0f);  // skill (steering), not aggression
    PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
    if (nativeOk(N_DRIVE_TO_COORD))  // the same call drive_car makes with ",fast" (2.1.80)
        vh::invoke<void>(N_DRIVE_TO_COORD, p, veh, dest, 18.f, 1, 0u, int(kCalm), inCar ? 10.f : 40.f, -1.f);  // (2.0.55) on foot: arrive 40 m out
    PED::SET_PED_KEEP_TASK(p, TRUE);
}
void chaseDrop(const Entity& p) {
    for (auto& c : g_chase) if (c.ped == p) c = Chaser{};
    // (2.0.58) a plain follower (not a bodyguard) reacts to the world again once they stop chasing you
    if (Companion* k = findComp(p)) if (!k->guard && ENTITY::DOES_ENTITY_EXIST(p)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
}
void driveAfter(const Entity& p, const char* arg = "") {
    Chaser* c = nullptr;
    for (auto& x : g_chase) if (x.ped == p) { c = &x; break; }
    if (!c) for (auto& x : g_chase) if (!x.ped.valid()) { c = &x; break; }
    if (!c) c = &g_chase[0];
    bool fresh = c->ped != p || c->mode == 0;
    if (c->ped != p) { *c = Chaser{}; c->ped = p; }
    // (2.0.50) "near,mid,far" seconds between destination updates (within 100 m / 300 m / further)
    if (arg && *arg >= '0' && *arg <= '9') {
        int v[3] = {c->nearS, c->midS, c->farS}, k = 0;
        const char* q = arg;
        while (k < 3 && *q) {
            int x = 0; bool any = false;
            while (*q >= '0' && *q <= '9') { x = x * 10 + (*q - '0'); ++q; any = true; }
            if (any && x >= 1 && x <= 120) v[k] = x;
            ++k;
            if (*q == ',') ++q; else break;
        }
        c->nearS = v[0]; c->midS = v[1]; c->farS = v[2];
    }
    c->until = nowMs() + 20 * 60 * 1000;  // renewed by every drive_after (FollowInCar sends one every 15 s)
    chaseTask(*c, fresh);  // (2.0.41) a running chase isn't restarted by the 15 s reminder
}
void maintainChasers(uint64_t now) {
    for (auto& c : g_chase) {
        if (!c.ped.valid()) continue;
        if (now > c.until || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) { c = Chaser{}; continue; }
        if (now < c.next) continue;
        c.next = now + 500;
        if (!PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE)) { c.mode = 0; continue; }  // out: a fresh task once back in
        if (PED::IS_PED_IN_COMBAT(c.ped, Entity{})) { c.mode = 0; continue; }  // a fight: the combat AI has them
        // (2.0.58) at the wheel after you, nothing around them gets them out: a crash, a horn, someone yelling are
        // events the game reacts to (getting out to look, to argue, to run), so events stay blocked every check
        // (2.0.57's plain follow script, and anything else that unblocks them, can't open that up again)
        PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(c.ped, TRUE);
        PED::SET_PED_KEEP_TASK(c.ped, TRUE);
        chaseTask(c, false);
    }
}

// car_follow: once the ped is in the car, start escorting the player's car.
void maintainPendingFollow(uint64_t now) {
    PendingFollow& f = g_pendingFollow;
    if (!f.ped.valid() || now > f.until) { f = PendingFollow{}; return; }
    if (!ENTITY::DOES_ENTITY_EXIST(f.ped) || !PED::IS_PED_IN_ANY_VEHICLE(f.ped, FALSE, FALSE, FALSE)) return;
    // (2.1.82) in their car: ViceNet.exe drives them now, with the IntelEngine crew's exact drive_car every 6 s
    // (the chaser that took over here drove differently)
    PED::SET_PED_KEEP_TASK(f.ped, TRUE);
    f = PendingFollow{};
}

// (1.27) "Going inside" a shop or a place: GTA VI's businesses are mostly not walk-in interiors for ambient peds
// (they touched the door and walked off), so someone who goes in is taken out of the world for the visit:
// hidden, no collision, frozen in the doorway, and back out after it. Always restored on time, also without
// the companion.
struct Inside { Entity ped; uint64_t until = 0; };
Inside g_inside[8];
void goInside(const Entity& p, uint64_t ms) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || pedProtected(p)) return;
    Inside* slot = nullptr;
    for (auto& x : g_inside) if (x.ped.valid() && x.ped == p) slot = &x;
    if (!slot) for (auto& x : g_inside) if (!x.ped.valid()) { slot = &x; break; }
    if (!slot) return;
    TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    ENTITY::SET_ENTITY_VISIBLE(p, FALSE);
    ENTITY::SET_ENTITY_COLLISION(p, FALSE, FALSE, FALSE);
    ENTITY::FREEZE_ENTITY_POSITION(p, TRUE);
    ENTITY::SET_ENTITY_INVINCIBLE(p, TRUE);
    slot->ped = p; slot->until = nowMs() + (ms < 5000 ? 5000 : ms > 600000 ? 600000 : ms);
}
void comeOutside(Inside& x) {
    Entity p = x.ped;
    x = Inside{};
    if (!ENTITY::DOES_ENTITY_EXIST(p)) return;
    ENTITY::FREEZE_ENTITY_POSITION(p, FALSE);
    ENTITY::SET_ENTITY_COLLISION(p, TRUE, TRUE, TRUE);
    ENTITY::SET_ENTITY_VISIBLE(p, TRUE);
    ENTITY::SET_ENTITY_INVINCIBLE(p, FALSE);
    if (!findComp(p)) TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("came_out"); o.key("id"); o.id(p); o.ch('}');
    sendLine();
}
uint64_t g_nextShowOurs;
void maintainInside(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    // (1.30) every 3 s: ViceNet's own people near the player are visible (the game sometimes leaves a spawned or
    // respawned ped hidden: heard, never seen), except the ones "inside" a building
    if (now >= g_nextShowOurs) {
        g_nextShowOurs = now + 3000;
        Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
        for (auto& o : g_ours) {
            if (!o.valid() || !ENTITY::DOES_ENTITY_EXIST(o) || PED::IS_PED_DEAD_OR_DYING(o, TRUE)) continue;
            bool inside = false;
            for (auto& x : g_inside) if (x.ped.valid() && x.ped == o) inside = true;
            if (!inside && dist3(ENTITY::GET_ENTITY_COORDS(o, FALSE), mc) < 60.f) ENTITY::SET_ENTITY_VISIBLE(o, TRUE);
        }
    }
    for (auto& x : g_inside) {
        if (!x.ped.valid()) continue;
        // a follower comes back out when you leave (more than 60 m)
        bool far = findComp(x.ped) && dist3(ENTITY::GET_ENTITY_COORDS(x.ped, FALSE), ENTITY::GET_ENTITY_COORDS(me, FALSE)) > 60.f;
        if (now >= x.until || far) comeOutside(x);
    }
}

void pkgClear(const Entity& p);
// ---------------------------------------------------------------- locomotion controller (2.2.26, phase 2)
// One place that walks people somewhere for ViceNet: "approach" (to a person), "goto" (to a spot) and the talk
// package's follow go through it. ViceNet decides where; the game decides how (its route planner,
// TASK_NAV_TO_ENTITY / TASK_NAV_TO_COORD, round furniture, cars and walls, through doors).
//  - one request per person, with an owner and a priority: a lower priority doesn't take over a higher one; the
//    same request again while they're on their way leaves the route alone (no new order to the game)
//  - a spot is checked first: the game's safe spot for a person (GET_SAFE_COORD_FOR_PED) within 4 m of it, so
//    nobody is sent into a table, a wall or a car
//  - progress is how far they've actually moved, not how much closer they got in a straight line (a route round
//    a building first goes away from the goal)
//  - staged recovery: 3 s without progress, nothing (the game may be planning); 6 s, the route asked for again;
//    12 s, a spot beside the person / spot instead; 20 s, given up and reported. Never a teleport.
//  - arriving: stopped short of a person (1.6-2.6 m, more when they come fast) and turned to them; at a spot, the
//    game's own stop
//  - every start, arrival, failure and takeover is sent to ViceNet.exe ({"t":"loco",...}) for its events
enum : uint8_t { L_NONE = 0, L_ENTITY = 1, L_COORD = 2 };
// (2.2.40) arrival for people who aren't companions (companions keep everything exactly as it was): each walk has an
// arrival radius by what it's for (to a person 1.8 m, a spot 1.5 m), is aimed at a free standing spot around a
// person (never the spot the person stands on; the game's safe spot, kept on their floor, a different spot for each
// one walking to the same person), counts as arrived before any stall or recovery check (close enough and stopped,
// or the spot reached), never across floors or without a clear line to the person, and once arrived the same order
// again is ignored while they're still close (3 m: hysteresis); a walk that got too close steps back once.
struct Loco {
    Entity p, t; Vector3 at, lastPos; uint8_t type = L_NONE, prio = 0; char owner[16] = {};
    uint32_t id = 0; float sp = 1.f, stop = 1.f; uint64_t issued = 0, started = 0, progAt = 0, until = 0; int stage = 0, reassigns = 0;
    // (2.2.40) independent walks only
    bool indep = false, useSpot = false, backing = false; float arrive = 0.f; Vector3 spot{}, tAt{}; int slot = 0;
    uint64_t stillSince = 0; char restart[24] = {};
};
Loco g_loco[24];
uint32_t g_locoSeq = 0;
// (2.2.40) the last arrival of each independent walk to a person: the same order again while they're still there
// starts nothing
struct LocoArrived { Entity p, t; uint32_t id = 0; uint64_t at = 0; };
LocoArrived g_locoArr[24];
Loco* locoFind(const Entity& p) { for (auto& l : g_loco) if (l.p.valid() && l.p == p) return &l; return nullptr; }
bool locoBusy(const Entity& p) { return locoFind(p) != nullptr; }
inline float hdist(const Vector3& a, const Vector3& b) { float dx = a.x - b.x, dy = a.y - b.y; return __builtin_sqrtf(dx * dx + dy * dy); }
void locoEvent(const Loco& l, const char* ev, const char* why, float d) {
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("loco"); o.key("id"); o.id(l.p); o.ki("req", l.id); o.key("owner"); o.str(l.owner);
    o.key("ev"); o.str(ev); o.key("why"); o.str(why ? why : ""); o.ki("d", int64_t(d));
    o.ki("type", l.type); o.ki("prio", l.prio); o.ki("re", l.reassigns);
    if (l.type == L_ENTITY) { o.key("to"); o.id(l.t); }
    o.kf("x", l.at.x); o.kf("y", l.at.y); o.kf("z", l.at.z);
    if (l.indep) {  // (2.2.40) for the diagnostics
        o.kf("arr", l.arrive); o.kf("dm", d); o.ki("slot", l.slot);
        if (l.useSpot) { o.kf("sx", l.spot.x); o.kf("sy", l.spot.y); o.kf("sz", l.spot.z); }
        if (l.p.valid() && ENTITY::DOES_ENTITY_EXIST(l.p)) o.kf("spd", ENTITY::GET_ENTITY_SPEED(l.p));
        if (l.restart[0]) { o.key("rs"); o.str(l.restart); }
        o.ki("indep", 1);
    }
    o.ch('}');
    sendLine();
}
// the game's safe spot for a person within 4 m of (x,y,z), or the spot as it is
Vector3 locoValid(const Vector3& c) {
    if (!nativeOk(0x75BE663549E37178ull)) return c;
    const int fls[2] = {8, 0};
    for (int fl : fls) {
        alignas(16) float sp[4] = {0, 0, 0, 0};
        if (vh::invoke<bool>(0x75BE663549E37178ull, c, TRUE, reinterpret_cast<Any>(sp), fl) && (sp[0] != 0.f || sp[1] != 0.f)) {
            float dx = sp[0] - c.x, dy = sp[1] - c.y, dz = sp[2] - c.z;
            if (dx * dx + dy * dy <= 16.f && dz < 3.f && dz > -3.f) return v3(sp[0], sp[1], sp[2]);
        }
    }
    return c;
}
// (2.2.40) a free standing spot around the person t for the walker p: toward where p comes from, turned by the
// walker's slot (each one walking to the same person gets another side), the game's safe spot for a person, on
// the person's floor, 1-3 m from them and not on someone else's spot. false: none found (the person's own route then).
bool locoStandSpot(const Entity& p, const Entity& t, float r, int slot, Vector3& out) {
    Vector3 tc = ENTITY::GET_ENTITY_COORDS(t, FALSE), pc = ENTITY::GET_ENTITY_COORDS(p, FALSE);
    float dx = pc.x - tc.x, dy = pc.y - tc.y, l = __builtin_sqrtf(dx * dx + dy * dy);
    if (l < 0.1f) { dx = 1.f; dy = 0.f; l = 1.f; }
    dx /= l; dy /= l;
    static const float kTurn[7] = {0.f, 0.7f, -0.7f, 1.4f, -1.4f, 2.2f, -2.2f};  // radians
    for (int k = 0; k < 7; ++k) {
        float a = kTurn[(slot + k) % 7], ca = fsin(a + 1.5707963f), sa = fsin(a);
        Vector3 c = v3(tc.x + (dx * ca - dy * sa) * r, tc.y + (dx * sa + dy * ca) * r, tc.z);
        Vector3 v = locoValid(c);
        float dt = hdist(v, tc), dz = v.z - tc.z;
        if (dt < 1.0f || dt > 3.0f || dz > 1.4f || dz < -1.4f) continue;  // not beside them, or another floor
        bool taken = false;
        for (auto& o : g_loco) if (o.p.valid() && !(o.p == p) && o.useSpot && hdist(o.spot, v) < 0.9f) taken = true;
        if (taken) continue;
        out = v;
        return true;
    }
    return false;
}
void locoIssue(Loco& l, const Vector3* alt) {
    l.issued = GetTickCount64(); ++l.reassigns;
    if (PED::IS_PED_IN_ANY_VEHICLE(l.p, FALSE, FALSE, FALSE)) return;
    if (alt) { if (nativeOk(N_NAV_TO_COORD)) vh::invoke<void>(N_NAV_TO_COORD, l.p, *alt, l.sp); }
    else if (l.type == L_ENTITY && l.useSpot && nativeOk(N_NAV_TO_COORD)) vh::invoke<void>(N_NAV_TO_COORD, l.p, l.spot, l.sp);  // (2.2.40)
    else if (l.type == L_ENTITY) {
        if (nativeOk(N_NAV_TO_ENTITY)) vh::invoke<void>(N_NAV_TO_ENTITY, l.p, l.t, l.sp, 0);
        else if (nativeOk(N_GO_TO_ENTITY)) TASK::TASK_GO_TO_ENTITY(l.p, l.t, -1, l.stop, l.sp);
    } else {
        if (nativeOk(N_NAV_TO_COORD)) vh::invoke<void>(N_NAV_TO_COORD, l.p, l.at, l.sp);
        else if (nativeOk(N_GO_ANY_MEANS)) TASK::TASK_GO_TO_COORD_ANY_MEANS(l.p, l.at, l.sp, Entity{}, FALSE, 786603u, -1.f);
    }
    PED::SET_PED_KEEP_TASK(l.p, TRUE);
}
// (2.2.40) aimed at a standing spot beside the person (independent walks to a person); the slot is how many others
// are walking to the same person
void locoAim(Loco& l, const char* why) {
    if (!l.indep || l.type != L_ENTITY) return;
    int others = 0;
    for (auto& o : g_loco) if (o.p.valid() && !(o.p == l.p) && o.type == L_ENTITY && o.t == l.t) ++others;
    l.slot = others;
    l.tAt = ENTITY::GET_ENTITY_COORDS(l.t, FALSE);
    l.useSpot = locoStandSpot(l.p, l.t, l.arrive > 1.6f ? l.arrive - 0.2f : 1.6f, l.slot, l.spot);
    if (why) scpy(l.restart, why, sizeof(l.restart));
}
// (2.2.40) arrived at a person: within the arrival radius (more when they come fast), on their floor, with a clear
// line to them past 1.2 m; or at their standing spot and within 3 m of them
bool locoArrivedPerson(const Loco& l, const Vector3& cur, const Vector3& goal, float speed, float& stopAt) {
    float h = hdist(cur, goal), dz = cur.z - goal.z;
    stopAt = l.arrive + speed * 0.25f; if (stopAt > 2.6f) stopAt = 2.6f;
    if (dz > 1.6f || dz < -1.6f) return false;
    bool los = h <= 1.2f || !nativeOk(N_LOS_ENTITY) || ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(l.p, l.t, 17, FALSE);
    if (!los) return false;
    if (h < stopAt) return true;
    return l.useSpot && hdist(cur, l.spot) < 0.8f && h < 3.0f;
}
void locoArrive(Loco& l, const char* why, float d) {
    bool fight = PED::IS_PED_IN_COMBAT(l.p, Entity{}) || PED::IS_PED_FLEEING(l.p);
    if (!fight && ENTITY::GET_ENTITY_SPEED(l.p) > 0.2f) clearFeet(l.p);  // only their walk: never a fight or a fear reaction
    if (l.type == L_ENTITY && !fight && nativeOk(N_TURN_TO_FACE)) turnToFace(l.p, l.t, 2500);
    locoEvent(l, "completed", why, d);
    if (l.indep && l.type == L_ENTITY) {
        LocoArrived* slot = nullptr;
        for (auto& a : g_locoArr) if (a.p == l.p) slot = &a;
        if (!slot) { slot = &g_locoArr[0]; for (auto& a : g_locoArr) if (a.at < slot->at) slot = &a; }
        *slot = LocoArrived{l.p, l.t, l.id, GetTickCount64()};
    }
    l = Loco{};
}
// a request: true when it's theirs now (or already was: nothing new given to the game)
bool locoRequest(const Entity& p, uint8_t type, const Entity& t, Vector3 at, float sp, float stop, const char* owner, uint8_t prio) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return false;
    uint64_t now = GetTickCount64();
    if (type == L_ENTITY) { if (!t.valid() || !ENTITY::DOES_ENTITY_EXIST(t)) return false; at = ENTITY::GET_ENTITY_COORDS(t, FALSE); }
    else at = locoValid(at);
    bool indep = !findComp(p);
    // (2.2.40) the same order for someone who just got there and is still close (3 m, the same floor): ignored
    if (indep && type == L_ENTITY) {
        for (auto& a : g_locoArr) {
            if (!(a.p == p) || !(a.t == t) || now - a.at > 120000) continue;
            Vector3 pc = ENTITY::GET_ENTITY_COORDS(p, FALSE);
            float h = hdist(pc, at), dz = pc.z - at.z;
            float exitR = now - a.at < 3000 ? 5.f : 3.f;  // just arrived: a person shifting a step doesn't count
            if (h <= exitR && dz < 1.6f && dz > -1.6f) return true;
        }
    }
    Loco* ex = locoFind(p);
    if (ex) {
        bool same = ex->type == type && (type == L_ENTITY ? ex->t == t : dist3(ex->at, at) < 2.f);
        if (same && (sp > 1.5f) == (ex->sp > 1.5f)) {  // the same walk: kept, route and all
            ex->until = now + 90000; ex->stop = stop;
            if (prio > ex->prio) ex->prio = prio;
            return true;
        }
        if (prio < ex->prio) { locoEvent(*ex, "refused", owner, 0.f); return false; }  // a lower priority doesn't take over
        locoEvent(*ex, "suspended", owner, 0.f);
    } else {
        for (auto& l : g_loco) if (!l.p.valid()) { ex = &l; break; }
        if (!ex) { ex = &g_loco[0]; for (auto& l : g_loco) if (l.prio <= ex->prio && l.started < ex->started) ex = &l; locoEvent(*ex, "suspended", "no free slot", 0.f); }
    }
    Loco& l = *ex;
    l = Loco{};
    l.p = p; l.t = t; l.at = at; l.type = type; l.prio = prio; l.sp = sp; l.stop = stop; l.id = ++g_locoSeq;
    scpy(l.owner, owner, sizeof(l.owner));
    l.started = now; l.progAt = now; l.until = now + 90000; l.lastPos = ENTITY::GET_ENTITY_COORDS(p, FALSE);
    l.indep = indep;
    if (indep) l.arrive = type == L_ENTITY ? (stop > 1.8f ? stop : 1.8f) : (stop > 1.5f ? stop : 1.5f);
    float d = dist3(l.lastPos, at);
    if (indep) {
        float h = hdist(l.lastPos, at), dz = l.lastPos.z - at.z;
        bool here = h <= l.arrive + (type == L_ENTITY ? 0.3f : 0.f) && dz < 1.6f && dz > -1.6f;
        if (here && type == L_ENTITY && h > 1.2f && nativeOk(N_LOS_ENTITY) && !ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(p, t, 17, FALSE)) here = false;
        if (here) { locoArrive(l, "already there", h); return true; }
        locoAim(l, nullptr);
    } else {
        float stopNow = type == L_ENTITY ? stop + 0.3f : stop;
        if (d <= stopNow) {  // already there
            if (type == L_ENTITY && nativeOk(N_TURN_TO_FACE)) turnToFace(p, t, 2500);
            locoEvent(l, "completed", "already there", d);
            l = Loco{};
            return true;
        }
    }
    locoIssue(l, nullptr);
    locoEvent(l, "started", "", d);
    return true;
}
void locoCancel(const Entity& p, const char* why) {
    for (auto& l : g_loco) if (l.p.valid() && (l.p == p || (l.type == L_ENTITY && l.t == p))) { if (why) locoEvent(l, "cancelled", why, 0.f); l = Loco{}; }
}
// (2.2.40) an independent walk's tick: arrival first, then the walk itself (re-aim, staged recovery)
void locoTickIndep(Loco& l, uint64_t now, const Vector3& cur, const Vector3& goal, float speed) {
    float h = hdist(cur, goal), dz = cur.z - goal.z;
    bool sameFloor = dz < 1.6f && dz > -1.6f;
    if (l.backing) {  // stepping back out of someone's space: done when there, stopped, or after 3 s
        if (hdist(cur, l.spot) < 0.6f || (now - l.issued > 1200 && speed < 0.3f) || now > l.until) locoArrive(l, "stepped back out of their space", h);
        return;
    }
    if (speed < 0.3f) { if (!l.stillSince) l.stillSince = now; } else l.stillSince = 0;
    bool still = l.stillSince && now - l.stillSince > 1500;
    if (l.type == L_ENTITY) {
        float stopAt;
        if (sameFloor && h < 0.9f) {  // walked right into them: stopped, then one step back to a free spot
            bool fight = PED::IS_PED_IN_COMBAT(l.p, Entity{}) || PED::IS_PED_FLEEING(l.p);
            Vector3 back;
            if (!fight && locoStandSpot(l.p, l.t, 1.6f, l.slot, back) && nativeOk(N_NAV_TO_COORD)) {
                clearFeet(l.p);
                l.spot = back; l.useSpot = true; l.backing = true; l.until = now + 3000; l.issued = now;
                vh::invoke<void>(N_NAV_TO_COORD, l.p, back, 1.0f);
                return;
            }
            locoArrive(l, "right beside them", h);
            return;
        }
        if (locoArrivedPerson(l, cur, goal, speed, stopAt)) { locoArrive(l, "", h); return; }
        // close enough and stopped (a car, a table, a crowd between them): that's arriving, not being stuck
        if (still && sameFloor && h < 3.2f && (h <= 1.2f || !nativeOk(N_LOS_ENTITY) || ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(l.p, l.t, 17, FALSE))) {
            locoArrive(l, "close enough (stopped)", h);
            return;
        }
        // the person moved on (3 m): a new standing spot near where they are now, at most every 2.5 s
        if (hdist(goal, l.tAt) > 3.f && now - l.issued > 2500) { l.at = goal; locoAim(l, "they moved on"); locoIssue(l, nullptr); return; }
    } else {
        if (sameFloor && h < l.arrive) { locoArrive(l, "", h); return; }
        if (still && sameFloor && h < 2.0f) { locoArrive(l, "close enough (stopped)", h); return; }
    }
    // progress: actually moving (1 m since the last mark), not just getting closer in a straight line
    if (dist3(cur, l.lastPos) > 1.f) { l.lastPos = cur; l.progAt = now; if (l.stage) l.stage = 0; l.until = now + 90000; }
    uint64_t stall = now - l.progAt;
    if (stall > 20000) { locoEvent(l, "failed", sameFloor ? "unreachable: no progress for 20 s" : "unreachable: another floor", h); l = Loco{}; return; }
    if (stall > 12000 && l.stage < 3) {  // another way in: another standing spot (a person) or a spot beside it
        l.stage = 3;
        if (l.type == L_ENTITY) {
            l.slot += 1;
            Vector3 s2;
            if (locoStandSpot(l.p, l.t, l.arrive > 1.6f ? l.arrive - 0.2f : 1.6f, l.slot, s2)) { l.spot = s2; l.useSpot = true; }
            scpy(l.restart, "another side", sizeof(l.restart));
            locoIssue(l, nullptr);
        } else {
            Vector3 a = goal, toward = v3(cur.x - goal.x, cur.y - goal.y, 0.f);
            float tl = __builtin_sqrtf(toward.x * toward.x + toward.y * toward.y); if (tl < 0.1f) tl = 0.1f;
            float side = (l.reassigns % 2) ? 1.f : -1.f;
            a.x += (-toward.y / tl) * 1.8f * side + toward.x / tl * 1.2f; a.y += (toward.x / tl) * 1.8f * side + toward.y / tl * 1.2f;
            a = locoValid(a);
            scpy(l.restart, "a spot beside it", sizeof(l.restart));
            locoIssue(l, &a);
        }
        locoEvent(l, "recovery", l.restart, h);
        return;
    }
    if (stall > 6000 && l.stage < 2 && now - l.issued > 8000) {
        l.stage = 2; scpy(l.restart, "no progress", sizeof(l.restart));
        locoIssue(l, nullptr);
        locoEvent(l, "recovery", "the route asked for again", h);
        return;
    }
    if (stall > 3000 && l.stage < 1) l.stage = 1;  // waiting: the game may be planning or stepping round someone
}
void locoTick(uint64_t now) {
    for (auto& l : g_loco) {
        if (!l.p.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(l.p) || PED::IS_PED_DEAD_OR_DYING(l.p, TRUE)) { l = Loco{}; continue; }
        if (PED::IS_PED_IN_ANY_VEHICLE(l.p, FALSE, FALSE, FALSE)) { locoEvent(l, "cancelled", "in a vehicle", 0.f); l = Loco{}; continue; }
        if (l.type == L_ENTITY && (!ENTITY::DOES_ENTITY_EXIST(l.t) || PED::IS_PED_DEAD_OR_DYING(l.t, TRUE))) { locoEvent(l, "failed", "the one they were going to is gone", 0.f); l = Loco{}; continue; }
        if (now > l.until && !l.backing) { locoEvent(l, "failed", "timed out", 0.f); l = Loco{}; continue; }
        Vector3 cur = ENTITY::GET_ENTITY_COORDS(l.p, FALSE);
        Vector3 goal = l.type == L_ENTITY ? ENTITY::GET_ENTITY_COORDS(l.t, FALSE) : l.at;
        float speed = ENTITY::GET_ENTITY_SPEED(l.p);
        if (l.indep) { locoTickIndep(l, now, cur, goal, speed); continue; }  // (2.2.40)
        // ---- a companion's walk: exactly as before
        float d = dist3(cur, goal);
        float stopAt = l.stop;
        if (l.type == L_ENTITY) { stopAt = 1.6f + speed * 0.25f; if (l.stop > stopAt) stopAt = l.stop; if (stopAt > 2.6f && l.stop <= 2.6f) stopAt = 2.6f; }
        if (d < stopAt) {
            if (l.type == L_ENTITY) {
                if (speed > 0.2f) clearFeet(l.p);
                if (nativeOk(N_TURN_TO_FACE)) turnToFace(l.p, l.t, 2500);
            }
            locoEvent(l, "completed", "", d);
            l = Loco{};
            continue;
        }
        // the one they walk to moved on: asked again toward where they are now (at most every 2.5 s)
        if (l.type == L_ENTITY && dist3(goal, l.at) > 3.f && now - l.issued > 2500) { l.at = goal; locoIssue(l, nullptr); continue; }
        // progress: actually moving (1 m since the last mark), not just getting closer in a straight line
        if (dist3(cur, l.lastPos) > 1.f) { l.lastPos = cur; l.progAt = now; if (l.stage) l.stage = 0; }
        uint64_t stall = now - l.progAt;
        if (stall > 20000) { locoEvent(l, "failed", "no progress for 20 s", d); l = Loco{}; continue; }
        if (stall > 12000 && l.stage < 3) {  // another way in: a spot beside the goal
            l.stage = 3;
            Vector3 a = goal, toward = v3(cur.x - goal.x, cur.y - goal.y, 0.f);
            float tl = __builtin_sqrtf(toward.x * toward.x + toward.y * toward.y); if (tl < 0.1f) tl = 0.1f;
            float side = (l.reassigns % 2) ? 1.f : -1.f;
            a.x += (-toward.y / tl) * 1.8f * side + toward.x / tl * 1.2f; a.y += (toward.x / tl) * 1.8f * side + toward.y / tl * 1.2f;
            a = locoValid(a);
            locoIssue(l, &a);
            locoEvent(l, "recovery", "a spot beside it", d);
            continue;
        }
        if (stall > 6000 && l.stage < 2) { l.stage = 2; locoIssue(l, nullptr); locoEvent(l, "recovery", "the route asked for again", d); continue; }
        if (stall > 3000 && l.stage < 1) l.stage = 1;  // waiting: the game may be planning or stepping round someone
    }
}
// (2.2.26) a companion off talking to someone: their follow waits (no walking back, no "stuck" catch-up onto your
// path) for ms, renewed by every line they say to that person, until you're 50 m from where you stood when it began
// (or you get in a car, or a fight starts): then they follow again. They walked over to someone, were put back on
// your path behind you off screen ("stuck for 20 s") and walked back to you.
void talkHold(const Entity& p, uint64_t ms) {
    Companion* c = findComp(p);
    if (!c) return;
    uint64_t now = nowMs();
    if (!ms) { c->talkUntil = 0; return; }
    if (!c->talkUntil || now >= c->talkUntil) {
        Vector3 mc = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE);
        c->talkX = mc.x; c->talkY = mc.y;
    }
    c->talkUntil = now + ms;
}
// (2.2.21) personal space. People ViceNet sent walking (approach, goto, a talk or follow package) kept walking into
// the player: a go-to aimed 2 m short of where the player WAS (re-aimed only every 2 s), or the route planner, which
// doesn't stop short of a person at all. Whoever ViceNet tasked in the last 60 s and is now within 1.8 m of the
// player, still moving toward them, is stopped there and turned to face them (checked every 400 ms). Companions
// keep their own follow (their formation spot is beside you).
struct Space { Entity p; uint64_t until, stopAt; };
Space g_space[24];
void spaceAdd(const Entity& p) {
    if (!p.valid()) return;
    uint64_t now = GetTickCount64();
    int slot = -1;
    for (int i = 0; i < 24; ++i) {
        if (g_space[i].p == p) { slot = i; break; }
        if (slot < 0 && (!g_space[i].p.valid() || now > g_space[i].until)) slot = i;
    }
    if (slot < 0) slot = 0;
    uint64_t st = g_space[slot].p == p ? g_space[slot].stopAt : 0;
    g_space[slot] = Space{p, now + 60000, st};
}
void spaceTick(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) return;
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    for (auto& s : g_space) {
        if (!s.p.valid()) continue;
        if (now > s.until || !ENTITY::DOES_ENTITY_EXIST(s.p) || PED::IS_PED_DEAD_OR_DYING(s.p, TRUE)) { s = Space{}; continue; }
        if (findComp(s.p) || PED::IS_PED_IN_ANY_VEHICLE(s.p, FALSE, FALSE, FALSE) || PED::IS_PED_IN_COMBAT(s.p, Entity{}) || PED::IS_PED_FLEEING(s.p)) continue;
        if (now - s.stopAt < 1200) continue;  // just stopped: give the stop a moment
        Vector3 a = ENTITY::GET_ENTITY_COORDS(s.p, FALSE);
        float dx = mc.x - a.x, dy = mc.y - a.y, dz = mc.z - a.z;
        float d2 = dx * dx + dy * dy;
        if (d2 > 1.8f * 1.8f || dz > 2.f || dz < -2.f || ENTITY::GET_ENTITY_SPEED(s.p) < 0.6f) continue;
        float hh = ENTITY::GET_ENTITY_HEADING(s.p), fx = -fsin(hh), fy = fsin(hh + 1.5707963f);
        float l = __builtin_sqrtf(d2); if (l < 0.05f) l = 0.05f;
        if ((fx * dx + fy * dy) / l < 0.5f) continue;  // walking past or away: fine
        clearFeet(s.p);
        if (nativeOk(N_TURN_TO_FACE)) turnToFace(s.p, me, 3000);
        s.stopAt = now;
        if (Loco* l = locoFind(s.p)) {  // their walk over is done
            if (l->indep) locoArrive(*l, "stopped short of you", 1.8f);  // (2.2.40) recorded: the same order again is ignored
            else { locoEvent(*l, "completed", "stopped short of you", 1.8f); *l = Loco{}; }
        }
    }
}
void apprTick() {  // (2.2.26) the locomotion controller's tick (every 400 ms), and personal space
    uint64_t now = GetTickCount64();
    spaceTick(now);
    locoTick(now);
}
bool standingFree(const Entity& p);
void headLook(const Entity& p, const Entity& t);
void pkgEngage(const Entity& p);
bool pkgEngaged(const Entity& p);
// (2.1.50) AimAt: someone pulls their gun and holds it on a person (a threat, or to defend themselves), without
// firing. The game's go-to-coord-while-aiming-at-entity task (0x152651B84D5E9BBB, in this build's script
// command table) with the spot they stand on as the destination, re-issued every 2 s so they keep the aim; their
// shoot rate is 0 while they only aim (back to 100 after). The task's argument list is the one its script call
// sites use (ped, coord, entity, float, float, int, int, hash, entity); everything past the aim target is 0.
// Until it's confirmed in a log, a ped that fires while only aiming is logged and their aim is dropped.
//  - the one aimed at is shot or hit by them: they (a person, not the player) fight back at once, and the
//    aimer fights too
//  - the aimer is hurt by the one they aim at: they fight back
//  - fireAt (hostile visitors and ambushes): after their line they open fire
constexpr uint64_t N_GOTO_AIM_ENT = 0x152651B84D5E9BBBull;  // TASK_GO_TO_COORD_WHILE_AIMING_AT_ENTITY
constexpr uint64_t N_SHOOT_RATE = 0x66F8AD239EB25FDDull;    // SET_PED_SHOOT_RATE (ped, int)
struct AimState { Entity aimer, target; uint64_t until, fireAt, issued; bool warned; bool combat; };  // combat (2.1.78): in the game's combat at the last check
AimState g_aims[16];
void aimIssue(AimState& a) {
    // (2.1.59) while only aiming, a hostile visitor or ambusher ignores the game's own threat reactions: they went
    // straight into a fight on their own the moment they saw you (so they never said their piece, and your
    // companions joined in before a word). Their line first; the fight when it's time, or when someone's hurt.
    if (!findComp(a.aimer) && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(a.aimer, TRUE);
    Vector3 at = ENTITY::GET_ENTITY_COORDS(a.aimer, FALSE);
    vh::invoke<void>(N_GOTO_AIM_ENT, a.aimer, at, a.target, 0.0f, 0.5f, 0, 0, 0u, Entity{});
    a.issued = nowMs();
}
void aimEnd(AimState& a, bool clear) {
    if (a.aimer.valid() && ENTITY::DOES_ENTITY_EXIST(a.aimer)) {
        if (nativeOk(N_SHOOT_RATE)) vh::invoke<void>(N_SHOOT_RATE, a.aimer, 100);
        if (!findComp(a.aimer) && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(a.aimer, FALSE);  // (2.1.59)
        if (clear && !PED::IS_PED_DEAD_OR_DYING(a.aimer, TRUE)) TASK::CLEAR_PED_TASKS(a.aimer, FALSE, FALSE);
    }
    a = AimState{};
}
void aimFight(AimState& a, const char* why) {
    Entity aimer = a.aimer, target = a.target;
    aimEnd(a, false);
    if (ENTITY::DOES_ENTITY_EXIST(aimer) && !PED::IS_PED_DEAD_OR_DYING(aimer, TRUE)) TASK::TASK_COMBAT_PED(aimer, target, 0, 16, 0, 0);
    char b[160]; scpy(b, "ViceNet: AimAt turned into a fight: ", sizeof(b)); size_t n = slen(b); scpy(b + n, why, sizeof(b) - n); logLine(b);
}
void aimTick() {
    Entity me = PLAYER::PLAYER_PED_ID();
    uint64_t now = nowMs();
    for (auto& a : g_aims) {
        if (!a.aimer.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(a.aimer) || PED::IS_PED_DEAD_OR_DYING(a.aimer, TRUE)) { aimEnd(a, false); continue; }
        if (!ENTITY::DOES_ENTITY_EXIST(a.target) || (ENTITY::IS_ENTITY_A_PED(a.target) && PED::IS_PED_DEAD_OR_DYING(a.target, TRUE))) { aimEnd(a, true); continue; }
        // (2.1.88) a companion holding a gun on someone (AimAt) while a fight is on: the companion loop skips anyone
        // aiming, so they stood next to enemies doing nothing, the aim on one person for 25 s (17:24:53: the AI
        // chose AimAt mid-fight). The one they aim at is down (dead, dying, writhing, knocked out): the aim ends and
        // the companion loop picks the next one. A fight on (you, the one aimed at, or the companion in combat, or
        // the one aimed at shooting): they fight that one instead of holding the aim.
        if (findComp(a.aimer) && ENTITY::IS_ENTITY_A_PED(a.target)) {
            if (foeDown(a.target)) { aimEnd(a, true); logLine("ViceNet: AimAt: the one a companion aimed at is down: aim ended"); continue; }
            if (PED::IS_PED_IN_COMBAT(me, Entity{}) || PED::IS_PED_IN_COMBAT(a.target, Entity{}) || PED::IS_PED_SHOOTING(a.target) ||
                (PED::IS_PED_IN_COMBAT(a.aimer, Entity{}) && now - a.issued > 1500)) {
                aimFight(a, "a fight is on: the companion fights instead of only aiming");
                continue;
            }
        }
        // shot or hit by the one aiming at them: the target fights back (a person; you decide for yourself)
        if (nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(a.target, a.aimer, TRUE, TRUE)) {
            if (a.target != me && ENTITY::IS_ENTITY_A_PED(a.target)) TASK::TASK_COMBAT_PED(a.target, a.aimer, 0, 16, 0, 0);
            aimFight(a, "the one aimed at got hurt by them");
            continue;
        }
        if (nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(a.aimer, a.target, TRUE, TRUE)) { aimFight(a, "the aimer got hurt by the one they aimed at"); continue; }
        if (a.fireAt && now >= a.fireAt) { aimFight(a, "they opened fire after their line"); continue; }
        if (now >= a.until) { aimEnd(a, true); continue; }
        if (!a.fireAt && !a.warned && PED::IS_PED_SHOOTING(a.aimer)) {
            a.warned = true;
            logLine("ViceNet: AimAt: someone fired while only aiming (the aim task's arguments need a look): their aim is dropped");
            aimEnd(a, true);
            continue;
        }
        // (2.1.78) the aim task again only when the game's combat AI just took them over (after 1 s), or every 8 s to be
        // sure: re-issued every 2 s, the gun came down and up each time
        bool ic = PED::IS_PED_IN_COMBAT(a.aimer, Entity{}) != FALSE;
        if ((ic && !a.combat && now - a.issued > 1000) || now - a.issued > 8000) aimIssue(a);
        a.combat = ic;
    }
}
bool aimingNow(const Entity& p) { for (auto& a : g_aims) if (a.aimer == p) return true; return false; }
void aimDrop(const Entity& p) { for (auto& a : g_aims) if (a.aimer.valid() && a.aimer == p) aimEnd(a, false); }  // (2.1.59) another order ends the aim

void purgeEnt(const Entity& p);
bool pairing(const Entity& p);  // defined with the paired animations (PR #6)
void pairStop();
void bagStart(const Entity& p, const char* arg);  // baghandover.h
void runAction(const char* name, const Entity& p, const Entity& target, const char* arg) {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (handHeld(p) && !holdMakesWay(name, p)) return;  // the hand is let go for another task, before that task begins
    // (2.0.39) anything that gives a follower-in-their-car another job ends the chasing
    if (sstarts(name, "park") || sstarts(name, "leave_vehicle") || sstarts(name, "drive_car") || sstarts(name, "board_last_car") ||
        sstarts(name, "stop_following") || sstarts(name, "dismiss") || sstarts(name, "unbusy") || sstarts(name, "clear"))
        chaseDrop(p);
    // Player-level actions don't need a living NPC.
    if (sstarts(name, "clear_wanted")) { PLAYER::CLEAR_PLAYER_WANTED_LEVEL(me); return; }
    if (sstarts(name, "raise_wanted")) {
        int cur = PLAYER::GET_PLAYER_WANTED_LEVEL(me), want = int(parseI(arg));
        if (want <= cur) want = cur + 1;
        if (want > 5) want = 5;
        if (nativeOk(N_RAISE_WANTED)) PLAYER::VI_RAISE_PLAYER_WANTED_LEVEL(me, want);
        return;
    }
    if (sstarts(name, "aim_at")) {
        // (2.1.50) arg "secs[,fireMs]": hold a gun on target for secs (max 120); fireMs > 0: open fire after that
        Entity tg = target.valid() ? target : PLAYER::PLAYER_PED_ID();  // no target: the player
        if (!p.valid() || !tg.valid() || tg == p || !ENTITY::DOES_ENTITY_EXIST(p) || !ENTITY::DOES_ENTITY_EXIST(tg) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
        if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || !nativeOk(N_GOTO_AIM_ENT) || !nativeOk(N_SET_CUR_WEAPON)) return;
        if (findComp(p) && (tg == PLAYER::PLAYER_PED_ID() || findComp(tg))) return;  // a companion never aims at you or another companion
        uint32_t gun = gunOf(p);
        if (!gun) { logLine("ViceNet: AimAt: they have no gun"); return; }
        int secs = 25; int64_t fireMs = 0;
        if (arg && *arg >= '0' && *arg <= '9') {
            secs = int(parseI(arg));
            const char* c = arg; while (*c && *c != ',') ++c;
            if (*c == ',') fireMs = parseI(c + 1);
        }
        if (secs < 3) secs = 3;
        if (secs > 120) secs = 120;
        putAwayStop(p);
        vh::invoke<void>(N_SET_CUR_WEAPON, p, gun, TRUE, 0, FALSE, FALSE, 4);
        AimState* slot = nullptr;
        for (auto& a : g_aims) if (a.aimer == p) slot = &a;
        if (!slot) for (auto& a : g_aims) if (!a.aimer.valid()) { slot = &a; break; }
        if (!slot) return;
        uint64_t now = nowMs();
        *slot = AimState{p, tg, now + uint64_t(secs) * 1000, fireMs > 0 ? now + uint64_t(fireMs) : 0, 0, false};
        if (Companion* c = findComp(p)) c->busyUntil = now + uint64_t(secs) * 1000;
        if (nativeOk(N_SHOOT_RATE) && fireMs <= 0) vh::invoke<void>(N_SHOOT_RATE, p, 0);
        aimIssue(*slot);
        return;
    }
    if (sstarts(name, "aim_stop")) {
        for (auto& a : g_aims) if (a.aimer == p) aimEnd(a, true);
        return;
    }
    if (sstarts(name, "heal_full")) {
        // (2.1.47) a companion back with you after you were wasted or busted: back to full health (their own max)
        if (p.valid() && ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && findComp(p) && nativeOk(N_SET_HEALTH)) {
            int mx = ENTITY::GET_ENTITY_MAX_HEALTH(p, FALSE);
            if (mx > 0 && ENTITY::GET_ENTITY_HEALTH(p) < mx) vh::invoke<void>(N_SET_HEALTH, p, mx, Entity{}, FALSE, FALSE);
        }
        return;
    }
    if (sstarts(name, "tint")) {
        // (2.0.20) ACT tint - <vehicle> r,g,b: paints the vehicle (SET_VEHICLE_TINT_RGB): an NPC's own car in its colour
        if (target.valid() && ENTITY::DOES_ENTITY_EXIST(target) && nativeOk(N_VEH_TINT)) {
            Vector3 c = parseXYZ(arg);
            vh::invoke<void>(N_VEH_TINT, target, int(c.x), int(c.y), int(c.z));
        }
        return;
    }
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
    if (pedProtected(p)) return;  // story characters and mission peds: no tasks from ViceNet
    Entity t = target.valid() ? target : me;
    if (pairing(p)) {  // mid two-person animation: turning, waiting and emotes don't break it up, the rest ends it
        static const char* const kSoft[] = {"face", "approach", "wait", "stand", "scenario", "use_near", "sit", "come_along", "unblock"};
        static const char* const kBeside[] = {"keep", "busy", "unbusy", "add_money"};  // bookkeeping, no task
        for (const char* k : kSoft) if (sstarts(name, k)) return;
        bool beside = false;
        for (const char* k : kBeside) if (sstarts(name, k)) beside = true;
        if (!beside) pairStop();
    }
    if (sstarts(name, "follow")) {
        if (!addComp(p, false)) return;
        if (Companion* c = findComp(p)) c->freeUntil = 0;
        applyPlayerRel(p, me);  // (2.1.28 experimental)
        Entity group = PED::GET_PED_GROUP_INDEX(me);
        if (group.valid()) { joinGroup(p, group); }
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
        // staff and loiterers are in a scenario (behind the counter, leaning): end it, or they never move
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        followTask(p, me, 0);
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "bodyguard")) {
        if (!addComp(p, true)) return;
        makeGuard(p, me);
        applyPlayerRel(p, me);  // (2.1.28 experimental) yours, not your partner's
        // (2.0.38) someone at the wheel (picked you up, driving after you) stays seated: no clearing them out
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
            followTask(p, me, 0);
        }
    } else if (sstarts(name, "unguard")) {
        // (2.0.57) a companion switched from the bodyguard script to the plain follow script (Settings): still
        // yours and following, the bodyguard settings undone (their own relationship group back, events and
        // fleeing as normal, can be hurt by your side again)
        if (Companion* c = findComp(p)) {
            if (c->guard) {
                uint32_t side = partnerRelNow(me) ? partnerRelNow(me) : PED::GET_PED_RELATIONSHIP_GROUP_HASH(me);
                if (side) ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, TRUE, side);
                PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, FALSE);
                PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_NO_FLEE_FROM_COMBAT, FALSE);
                PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
                if (c->origGroup) PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, c->origGroup);
                if (c->origHome) PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, c->origHome);
                c->guard = false;
                c->relSet = false;
                applyPlayerRel(p, me);  // (2.1.28 experimental) still yours: your group again
            }
        }
    } else if (sstarts(name, "stop_following") || sstarts(name, "dismiss")) {
        bool was = findComp(p) != nullptr;
        releaseComp(p);
        pkgClear(p);  // (1.31) and no conversation package keeps them walking after you
        // (2.0.6) everything else that can keep someone on your tail is undone too, whether or not they were in
        // ViceNet's companion list: your ped group, a pending get-in-and-follow, a car escort behind you
        if (g_pendingFollow.ped == p) g_pendingFollow = PendingFollow{};
        PED::REMOVE_PED_FROM_GROUP(p);
        PED::SET_PED_KEEP_TASK(p, FALSE);
        Entity meV2 = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        bool seatedWithMe = meV2.valid() && PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(p, FALSE) == meV2;
        if (!was && !seatedWithMe) {  // (2.2.28) not out of your car while you're in it
            TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
            Entity v = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
            if (v.valid() && PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && nativeOk(N_DRIVE_WANDER) && vh::invoke<Entity>(N_SEAT_PED, v, -1) == p)
                TASK::TASK_VEHICLE_DRIVE_WANDER(p, v, 12.f, 786603u, FALSE);
            else
                TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
        }
    } else if (sstarts(name, "tag_along")) {
        // (1.31) an NPC-to-NPC meetup: this ped walks along with another ped (not the player)
        if (!target.valid() || target == me || !ENTITY::DOES_ENTITY_EXIST(target)) return;
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        followTask(p, target, 0);
    } else if (sstarts(name, "fight_alongside")) {
        // (2.0.76) not from a car, and a companion not while you're in one
        if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || (findComp(p) && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE))) return;
        if (target.valid() && (target == me || findComp(target))) return;  // (2.1.9) "alongside" you is never against you or yours
        if (target.valid()) TASK::TASK_COMBAT_PED(p, target, 0, 0, 0, 0);
        else if (nativeOk(N_HATED_TARGETS)) TASK::TASK_COMBAT_HATED_TARGETS(p, ENTITY::GET_ENTITY_COORDS(me, FALSE), 60.f, 0, 0, 0, 0, 0.f);
    } else if (sstarts(name, "walk_away") || sstarts(name, "wander")) {
        TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
    } else if (sstarts(name, "flee")) {
        TASK::TASK_FLEE_PED(p, t, 0, 0);
    } else if (sstarts(name, "brawl")) {
        if (noInfighting(p, t)) return;  // (2.1.9) a companion never fights you or another companion
        if (t == me && isFriendProt(p)) { logLine("ViceNet: a fist fight with the player for a friendly contact was refused"); return; }  // (2.2.39)
        // a fist fight: both put their weapons away, then fight (non-lethal unless someone draws)
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        WEAPON::SET_CURRENT_PED_WEAPON(p, W_UNARMED, TRUE, 0, FALSE, FALSE, 4);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
        if (findComp(p)) { if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE); }
        else evBlock(p, EVB_ATTACK, 300000);  // (2.2.39) until the fight's over
        TASK::TASK_COMBAT_PED(p, t, 0, 0, 0, 0);
        PED::SET_PED_KEEP_TASK(p, TRUE);
        if (t != me && t.valid() && ENTITY::DOES_ENTITY_EXIST(t) && !pedProtected(t) && !isOurs(t)) {
            WEAPON::SET_CURRENT_PED_WEAPON(t, W_UNARMED, TRUE, 0, FALSE, FALSE, 4);
            TASK::TASK_COMBAT_PED(t, p, 0, 0, 0, 0);
        }
    } else if (sstarts(name, "combat_style")) {
        // aggressive: always fight, never flee; cautious: flee when it gets bad; defensive: the game's default
        bool aggro = sstarts(arg, "aggressive"), careful = sstarts(arg, "cautious");
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, aggro);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_NO_FLEE_FROM_COMBAT, aggro);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FLEE, careful);
    } else if (sstarts(name, "attack")) {
        aimDrop(p);  // (2.1.59) the aim re-issued every 2 s would take the fight back off them
        if (noInfighting(p, t)) return;  // (2.1.9) a companion never fights you or another companion
        if (t == me && isFriendProt(p)) { logLine("ViceNet: an attack on the player for a friendly contact was refused"); return; }  // (2.2.39)
        // a fight the NPC chose: it sticks (no ambient reaction pulls them off it), they fight even unarmed and
        // even someone of their own group; a target NPC fights back. (2.2.39) the block has a lifetime: the game's
        // reactions come back once the fight is over
        if (findComp(p)) { if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE); }
        else {
            evBlock(p, EVB_ATTACK, 300000);
            // (2.2.39) their own best gun in hand at once (they don't wait for you to draw); none: fists
            if (!WEAPON::IS_PED_ARMED(p, 6)) {
                uint32_t best = WEAPON::GET_BEST_PED_WEAPON(p, FALSE, FALSE);
                if (best && best != W_UNARMED) WEAPON::SET_CURRENT_PED_WEAPON(p, best, TRUE, 0, FALSE, FALSE, 4);
            }
        }
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, TRUE);
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        TASK::TASK_COMBAT_PED(p, t, 0, 0, 0, 0);
        PED::SET_PED_KEEP_TASK(p, TRUE);
        if (Companion* c = findComp(p)) { c->foe = t; c->foeAt = nowMs(); c->fightAt = nowMs() + 4000; }  // (2.1.28) AttackTarget: kept on them
        if (t != me && t.valid() && ENTITY::DOES_ENTITY_EXIST(t) && !pedProtected(t) && !isOurs(t)) {
            PED::SET_PED_COMBAT_ATTRIBUTES(t, CF_FIGHT_ARMED_UNARMED, TRUE);
            TASK::TASK_COMBAT_PED(t, p, 0, 0, 0, 0);
        }
    } else if (sstarts(name, "driveby")) {
        // (2.1.28) AttackTarget from a car: shoot out of it at t (a companion never at you or another companion)
        if (noInfighting(p, t) || t == me) return;
        if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            if (Companion* c = findComp(p)) { c->dbUntil = nowMs() + 8000; c->dbAt = nowMs() + 8000; c->foe = t; c->foeAt = nowMs(); }
            driveBy(p, t);
        } else {
            TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
            TASK::TASK_COMBAT_PED(p, t, 0, 16, 0, 0);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "hands_up") || sstarts(name, "surrender")) {
        TASK::TASK_HANDS_UP(p, 10000, t, -1, 0);
    } else if (sstarts(name, "cower")) {
        TASK::TASK_COWER(p, 10000, t, 0);
    } else if (sstarts(name, "hold_here")) {
        // (1.19) a follower / bodyguard waits here until told to come along
        if (Companion* c = findComp(p)) { c->waiting = true; c->nextHold = 0; c->freeUntil = 0; }
        clearFeet(p);
        TASK::TASK_STAND_STILL(p, 20000);
    } else if (sstarts(name, "tail")) {
        // (1.23) follow another ped (a friend who came along): beside and a little behind them
        if (t.valid() && ENTITY::DOES_ENTITY_EXIST(t) && t != p) {
            ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
            clearFeet(p);
            Vector3 off; off.x = 1.1f; off.y = -0.8f; off.z = 0.f;
            TASK::TASK_FOLLOW_TO_OFFSET_OF_ENTITY(p, t, off, 1.6f, -1, 0.75f, TRUE, FALSE, FALSE, FALSE, FALSE);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "detour")) {
        // (1.22) a follower / bodyguard goes off to do something nearby for arg ms (default 2 min), then comes back
        if (Companion* c = findComp(p)) {
            if (arg && sstarts(arg, "end")) { if (c->freeUntil) c->freeUntil = 1; return; }  // (2.0.15) back now
            uint64_t ms = 120000;
            const char* q = arg;
            if (arg && *arg) { uint64_t v = 0; for (; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0'); if (v >= 5000) ms = v; }
            // (2.0.50) "ms,far m,stay": back once you're further than far (default 90 m); stay = your getting in a
            // car doesn't end it (GoOver), and up to 30 minutes
            float far = 90.f; bool stay = false;
            if (q && *q == ',') { float f = parseF(q + 1); if (f >= 10.f && f <= 1000.f) far = f; }
            if (arg) for (const char* r = arg; *r; ++r) if (r[0] == 's' && r[1] == 't' && r[2] == 'a' && r[3] == 'y') { stay = true; break; }
            if (ms > (stay ? 1800000ull : 600000ull)) ms = stay ? 1800000ull : 600000ull;
            c->freeUntil = nowMs() + ms; c->freeFar = far; c->freeStay = stay; c->freeArmed = false;
            leaveGroup(p);
        }
    } else if (sstarts(name, "come_along")) {
        if (Companion* c = findComp(p)) {
            c->freeUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(p, group); }
            c->waiting = false; followTask(p, me, 0);
        }
    } else if (sstarts(name, "wait") || sstarts(name, "stand_still")) {
        TASK::TASK_STAND_STILL(p, 15000);
    } else if (sstarts(name, "stand_face")) {
        // (2.0.80) StandUp: they get up (or drop what they're doing), turn to who they're talking to, and from
        // now on the conversation may turn them to face it
        if (!handHeld(p)) clearFeet(p);
        pkgEngage(p);
        if (nativeOk(N_TURN_TO_FACE)) turnToFace(p, t, 3000);
    } else if (sstarts(name, "face")) {
        // (2.0.80) only someone walking (or fighting, or one of yours) turns round to face who they talk to;
        // anyone standing still, sitting or busy turns their head and carries on (StandUp gets them up first)
        // (2.0.93) like someone you point a gun at: anyone on their feet turns round to you and looks at you;
        // sitting, lying, in a scenario or a car: the head turns and they keep what they're doing
        headLook(p, t);
        // (2.1.85) never someone in a car: the turn task replaced a companion's driving task for 3 s at every line
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && (PED::IS_PED_IN_COMBAT(p, Entity{}) || standingFree(p)) && nativeOk(N_TURN_TO_FACE)) turnToFace(p, t, 3000);
        // (2.2.35) seated, leaning or working (in a scenario) stays so whoever they are (a companion at the bar, someone
        // who stood up earlier and sat back down): a line never turns them out of it; only StandUp gets them up
    } else if (sstarts(name, "approach")) {
        // walk over; run only when asked (arg "run")
        // (2.0.75) the game's route planner (around obstacles) when there is one; the plain go-to otherwise
        // (2.0.84) the route planner doesn't stop short of a person: they walked right into them. Close by (6 m)
        // the plain go-to with its 2 m stop; further, the route planner, and apprTick stops them at 2 m
        float sp = sstarts(arg, "run") ? 2.0f : 1.0f;
        // (2.2.26) the game's route planner the whole way (round furniture, cars, walls, through doors); apprTick
        // stops them short of the person. The plain go-to used within 6 m steers straight at the person and walked
        // them into whatever was in between. And the same order again while they're already on their way (ViceNet
        // repeats it every 2 s for some walks) leaves the route they're on alone: a new order threw the route away
        // and made the game plan it again, over and over.
        // (2.2.26) through the locomotion controller: the route planner the whole way, kept while they're on their
        // way, stopped short of the person and turned to them (locoTick)
        if (!locoRequest(p, L_ENTITY, t, v3(0.f, 0.f, 0.f), sp, 1.6f, "approach", 50) && nativeOk(N_TURN_TO_FACE)) turnToFace(p, t, 2500);
        if (t == me) spaceAdd(p);  // (2.2.21)
        else talkHold(p, 45000);   // (2.2.26) a companion walking over to someone else: the follow waits
    } else if (sstarts(name, "talk_hold")) {
        // (2.2.26) talk_hold <companion> <whoever> <seconds>: renews (or with 0 ends) a companion's talk hold
        int secs = int(parseI(arg));
        talkHold(p, secs <= 0 ? 0 : uint64_t(secs > 120 ? 120 : secs) * 1000);
    } else if (sstarts(name, "calm_down")) {
        // Talked down: stop fighting, and ignore the fight around them for a while (the companion sends
        // "unblock" later) so they don't jump straight back in.
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        evRelease(p, EVB_ATTACK);
        if (findComp(p)) { if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE); }
        else evBlock(p, EVB_CALMDOWN, 60000);  // (2.2.39) a minute, then the game's reactions are back
        if (nativeOk(N_TURN_TO_FACE)) turnToFace(p, t, 4000);
    } else if (sstarts(name, "unblock")) {
        evRelease(p, EVB_ATTACK | EVB_CALMDOWN);
        if (!findComp(p) && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
    } else if (sstarts(name, "sit")) {
        // the nearest seat-like scenario point (chairs, benches, bar stools...) within 8 m
        Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
        if (nativeOk(N_NEAREST_SCENARIO)) TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, c, 8.f, -1, FALSE, TRUE, FALSE, FALSE);
    } else if (sstarts(name, "stand")) {
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    } else if (sstarts(name, "goto")) {
        Vector3 d = parseXYZ(arg);
        bool runIt = false;  // (1.16.2) "x,y,z,run": run there; walking otherwise
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        // (2.0.75) on foot: the game's route planner (around obstacles); the any-means go-to otherwise
        {  // (2.2.21) a walk to a spot near the player (walking over to talk): personal space on the way
            Vector3 mcp = ENTITY::GET_ENTITY_COORDS(me, FALSE);
            if ((d.x - mcp.x) * (d.x - mcp.x) + (d.y - mcp.y) * (d.y - mcp.y) < 6.f * 6.f) spaceAdd(p);
        }
        // (2.2.26) on foot: through the locomotion controller (the spot checked first, the route planner, kept while
        // they're on their way); in a vehicle: the any-means go-to as before
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && (nativeOk(N_NAV_TO_COORD) || nativeOk(N_GO_ANY_MEANS))) locoRequest(p, L_COORD, Entity{}, d, runIt ? 2.0f : 1.2f, 1.0f, "goto", 50);
        else if (nativeOk(N_GO_ANY_MEANS)) { TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, runIt ? 2.0f : 1.2f, Entity{}, FALSE, 786603u, -1.f); PED::SET_PED_KEEP_TASK(p, TRUE); }
    } else if (sstarts(name, "drive_us")) {
        // (1.15) the NPC riding with the player takes the wheel of the player's car and drives them there:
        // the player moves to the NPC's seat, the NPC to the driver's seat, then drives (car stopped first)
        Vector3 d = parseXYZ(arg);
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (!veh.valid() || PED::GET_VEHICLE_PED_IS_USING(p, FALSE) != veh || !nativeOk(N_SEAT_PED) || !nativeOk(N_INTO_VEH)) return;
        if (ENTITY::GET_ENTITY_SPEED(veh) > 4.f) return;  // only once the car has (nearly) stopped
        if (vh::invoke<Entity>(N_SEAT_PED, veh, -1) != p) {
            int npcSeat = -2;
            for (int seat = 0; seat < 8; ++seat) if (vh::invoke<Entity>(N_SEAT_PED, veh, seat) == p) { npcSeat = seat; break; }
            if (npcSeat < 0) return;
            vh::invoke<void>(N_INTO_VEH, p, veh, -1);
            vh::invoke<void>(N_INTO_VEH, me, veh, npcSeat);
        }
        if (nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, kCalmSpeed, veh, TRUE, kCalm, -1.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "bag_handover")) {
        bagStart(p, arg);
    } else if (sstarts(name, "drop_weapon")) {
        // (1.15) take the weapon in hand away from p (giving it to someone): by its GUID, the game's own remove.
        // Replies {"t":"weapon","from":p,"hash":...,"ok":...} so ViceNet knows what it was.
        uint32_t wh = 0; bool ok = false;
        Entity giver = sstarts(arg, "player") ? me : p;  // "player": the player hands theirs to p
        if (handingOver()) {  // the Companion menu's hand-over is moving a gun or a thing right now: never two at once
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("weapon"); o.key("from"); if (giver == me) o.str("player"); else o.id(giver);
            o.ki("hash", 0); o.kb("ok", false); o.kb("direct", giver != me); o.key("why"); o.str("another hand-over is under way"); o.ch('}');
            sendLine();
            return;
        }
        if (nativeOk(N_CUR_WEAPON)) {
            alignas(16) uint64_t hb[2] = {0, 0};
            vh::invoke<bool>(N_CUR_WEAPON, giver, reinterpret_cast<Any>(hb), 0, FALSE);
            wh = uint32_t(hb[0]);
        }
        const uint32_t inHand = wh;
        if (giver == me && sstarts(arg, "player:") && nativeOk(N_HAS_WEAPON)) {
            // player:<hash>,<hash>: the guns that were meant, the likeliest first, in hand or put away. None of
            // them in the player's inventory: hash 0, nothing is taken.
            wh = 0;
            for (const char* q = arg + 7; *q && !wh;) {
                uint32_t h = uint32_t(parseI(q));
                if (isGun(h) && (h == inHand || vh::invoke<bool>(N_HAS_WEAPON, me, h, 0, FALSE))) wh = h;
                while (*q && *q != ',') ++q;
                if (*q == ',') ++q;
            }
        }
        if (giver != me && !sstarts(arg, "drop") && ENTITY::DOES_ENTITY_EXIST(giver) && !PED::IS_PED_DEAD_OR_DYING(giver, TRUE) &&
            gunTake(giver, me, [&] {
                uint32_t named = uint32_t(parseI(arg));  // the one they said, if they have it
                if (isGun(named) && nativeOk(N_HAS_WEAPON) && vh::invoke<bool>(N_HAS_WEAPON, giver, named, 0, FALSE)) return named;
                return isGun(wh) ? wh : gunOf(giver);
            }())) return;  // straight into the player's inventory; the reply comes then
        GunId mine{};
        if (giver == me && isGun(wh)) mine = gunPartsRead(me, wh);  // the very gun in their hand, before it leaves it
        // (2.0.18) an NPC handing the player their gun: they drop it at the player's feet (the game's own drop,
        // DROP_PED_WEAPON), so the player can pick it up. The player can't arm an NPC that way (no native puts a
        // weapon into a ped's loadout here), so that direction stays ViceNet's ledger only.
        if (giver != me && wh && wh != W_UNARMED && nativeOk(N_DROP_WEAPON) && ENTITY::DOES_ENTITY_EXIST(giver)) {
            lentNote(giver, wh, false);  // dropped for him: theirs is gone
            vh::invoke<void>(N_DROP_WEAPON, giver, FALSE, FALSE);
            ok = true;
        } else if (giver != me && nativeOk(N_DROP_WEAPON) && nativeOk(N_BEST_WEAPON) && nativeOk(N_SET_CUR_WEAPON) &&
                   ENTITY::DOES_ENTITY_EXIST(giver) && !PED::IS_PED_DEAD_OR_DYING(giver, TRUE)) {
            // (2.1.3) their gun is holstered: they draw it (in hand at once) and drop it a moment later
            uint32_t best = gunOf(giver);
            if (best) {
                putAwayStop(giver);
                vh::invoke<void>(N_SET_CUR_WEAPON, giver, best, TRUE, 0, FALSE, FALSE, 4);
                g_pendDrop.ped = giver; g_pendDrop.at = nowMs() + 700;
                lentNote(giver, best, false);
                wh = best; ok = true;
            }
        }
        // (2.0.20) the player hands their gun over: it goes into the player's hands-empty state first, then out
        // of the player's inventory a moment later (REMOVE_WEAPON_FROM_PED, the game's own queued removal, never
        // the weapon object in hand)
        if (giver == me && wh && wh != W_UNARMED && nativeOk(N_REMOVE_WEAPON)) {
            if (wh == inHand) WEAPON::SET_CURRENT_PED_WEAPON(me, W_UNARMED, TRUE, 0, FALSE, FALSE, 4);
            g_pendRm.ped = me; g_pendRm.w = wh; g_pendRm.id = mine; g_pendRm.at = nowMs() + 800;
            ok = true;
        }
        // (2.0.10) NOT removed any more: taking the weapon object out of someone's hands while they hold it
        // crashed the game ~10 s later (the game still referenced it), and there's no native here that can put
        // it into the receiver's loadout anyway. The weapon is only read (which gun it is) for ViceNet's ledger.
        (void)ok;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("weapon"); o.key("from"); if (giver == me) o.str("player"); else o.id(giver); o.key("to"); o.id(p); o.ki("hash", int64_t(wh)); o.kb("ok", ok);
        if (giver == me && ok && (mine.a || mine.b)) gunPartsKey(o);  // what's fitted on it
        o.ch('}');
        sendLine();
    } else if (sstarts(name, "shoot_air")) {
        // (2.0.20) warning shots into the air above them (SET_PED_SHOOTS_AT_COORD, the game's default pattern)
        if (nativeOk(N_SHOOT_AT) && WEAPON::IS_PED_ARMED(p, 2)) {
            Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
            float h = ENTITY::GET_ENTITY_HEADING(p) * 0.0174533f;  // heading 0 = north (+y), counter-clockwise
            Vector3 at; at.x = c.x - fsin(h) * 4.f; at.y = c.y + fsin(h + 1.5707963f) * 4.f; at.z = c.z + 25.f;
            vh::invoke<void>(N_SHOOT_AT, p, at, 1800, 0u, TRUE);
        }
    } else if (sstarts(name, "drop_gun")) {
        // (2.0.20) drops the gun in their hands (surrendering, backing down): DROP_PED_WEAPON
        if (nativeOk(N_DROP_WEAPON)) vh::invoke<void>(N_DROP_WEAPON, p, FALSE, FALSE);
    } else if (false) {
    } else if (sstarts(name, "drive_to")) {
        // drive there in the car they're in, or get in the closest car first
        Vector3 d = parseXYZ(arg);
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (!veh.valid() && nativeOk(N_CLOSEST_VEH)) {
            veh = VEHICLE::GET_CLOSEST_VEHICLE(ENTITY::GET_ENTITY_COORDS(p, FALSE), 25.f, 0, 70);
            // (1.26) never the player's car (or one with someone at the wheel): that's the player's, not theirs
            Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
            Entity lastMine = nativeOk(0xF4F4E615D069188Dull) ? PLAYER::GET_PLAYERS_LAST_VEHICLE() : Entity{};
            if (veh.valid() && (veh == mine || veh == lastMine)) veh = Entity{};
            if (veh.valid() && nativeOk(N_SEAT_PED)) { Entity drv = vh::invoke<Entity>(N_SEAT_PED, veh, -1); if (drv.valid()) veh = Entity{}; }
        }
        if (veh.valid() && nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, kCalmSpeed, veh, TRUE, kCalm, -1.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        } else if (nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, 1.2f, Entity{}, FALSE, 786603u, -1.f);
        }
    } else if (sstarts(name, "car_follow")) {
        // get in a car (theirs, or the closest one) and follow the player's car
        Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        // (2.0.6) the companion can name the car (their own, just spawned)
        if (!veh.valid() && target.valid() && target != me && ENTITY::DOES_ENTITY_EXIST(target) && ENTITY::IS_ENTITY_A_VEHICLE(target)) veh = target;
        if (!veh.valid() && nativeOk(N_CLOSEST_VEH)) {
            veh = VEHICLE::GET_CLOSEST_VEHICLE(ENTITY::GET_ENTITY_COORDS(p, FALSE), 30.f, 0, 70);
            if (veh.valid() && veh == mine) veh = Entity{};
        }
        if (!veh.valid()) return;
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            if (nativeOk(N_ENTER_VEHICLE)) TASK::TASK_ENTER_VEHICLE(p, veh, -1, -1, 2.0f, 1);  // (2.0.34b) -1: a timeout warps them into the seat
            g_pendingFollow.ped = p; g_pendingFollow.veh = veh; g_pendingFollow.until = nowMs() + 25000;
        } else {
            driveAfter(p);  // (2.0.38) already in: after the player like FollowInCar
        }
    } else if (sstarts(name, "drive_after")) {
        driveAfter(p, arg);
    } else if (sstarts(name, "unstick")) {
        // (2.0.36) crashed / wedged: back up for a moment (temp action 3 = brake and reverse, as in GTA V's list;
        // the arg is how long, ms), then the next drive order takes them on
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        int ms = (arg && *arg >= '0' && *arg <= '9') ? int(parseI(arg)) : 1800;
        if (ms < 500 || ms > 5000) ms = 1800;
        if (veh.valid() && PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && nativeOk(N_TEMP_ACTION))
            vh::invoke<void>(N_TEMP_ACTION, p, veh, 3, ms);
        for (auto& c : g_chase) if (c.ped == p) { c.next = nowMs() + uint64_t(ms); c.mode = 0; }  // back up first, then a fresh drive task
    } else if (sstarts(name, "calm_down")) {
        // (2.1.32) "Relax, we're good": a companion stops fighting. Their fight is dropped, they don't react to
        // threats or join fights for 20 s (arg: seconds), and they follow you again
        Companion* c = findComp(p);
        if (!c || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
        uint64_t now = nowMs();
        int secs = 20;
        if (arg[0] >= '0' && arg[0] <= '9') { secs = 0; for (const char* q = arg; *q >= '0' && *q <= '9'; ++q) secs = secs * 10 + (*q - '0'); }
        if (secs < 5) secs = 5;
        if (secs > 120) secs = 120;
        c->foe = Entity{};
        c->breakUntil = now + (uint64_t)secs * 1000; c->fightAt = c->breakUntil; c->dbUntil = 0; c->dbAt = c->breakUntil;
        if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
            followTask(p, me, 0);
        } else {
            TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);  // in a car: they stop shooting and sit
        }
        logLine("ViceNet: Calm Down: a companion stops fighting");
    } else if (sstarts(name, "comp_fix")) {
        // (2.0.88) the companion menu's Fix Combat / Fix Follow: a companion stuck in a task (fighting nobody,
        // standing around, lost the group) gets a clean start. arg "combat": their fight state is reset and they
        // take on whoever is fighting you right now (or come back to you if nobody is). arg "follow": every
        // side job, wait and stuck/route state is dropped, they rejoin your group and follow again.
        Companion* c = findComp(p);
        if (!c || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
        bool inVeh = PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) != FALSE;
        uint64_t now = nowMs();
        if (handHeld(p) && !inVeh && !sstarts(arg, "combat")) {  // hand in hand: the hold gets the clean start, the hand isn't let go
            holdAgain(now);
            return;
        }
        c->breakUntil = 0; c->fightAt = 0; c->busyUntil = 0; c->freeUntil = 0; c->outUntil = 0;
        c->navFar = false; c->navUp = false; c->bestD = 0; c->stuckN = 0; c->unstuckUntil = 0; c->movedAt = now; c->warpAt = 0;
        Vector3 cp = ENTITY::GET_ENTITY_COORDS(p, FALSE); c->px = cp.x; c->py = cp.y;
        if (!inVeh) TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        if (!c->guard && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
        if (sstarts(arg, "combat")) {
            PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, TRUE);
            PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_NO_FLEE_FROM_COMBAT, TRUE);
            PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
            PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FLEE, FALSE);
            Entity foe = inVeh ? Entity{} : foeOfPlayer(me, ENTITY::GET_ENTITY_COORDS(me, FALSE), cp, p);
            if (foe.valid() && g_compFight) {
                c->fightAt = now + 6000; c->foe = foe; c->foeAt = now;
                combatSetup(*c);
                TASK::TASK_COMBAT_PED(p, foe, 0, 16, 0, 0);  // (2.1.8) threat response 16
                PED::SET_PED_KEEP_TASK(p, TRUE);
                logLine("ViceNet: Fix Combat: a companion takes on who's fighting you");
                return;
            }
            logLine("ViceNet: Fix Combat: nobody is fighting you; the companion comes back to you");
        }
        c->waiting = false; c->inGroup = false; c->groupAt = 0; c->lastForm = -1;
        Entity group = PED::GET_PED_GROUP_INDEX(me);
        if (c->guard) makeGuard(p, me); else if (group.valid()) joinGroup(p, group);
        if (!inVeh) { int slot = int(c - g_comp); followTask(p, me, slot); }
        logLine("ViceNet: Fix Follow: a companion's follow was restarted");
    } else if (sstarts(name, "comp_bring")) {
        // (2.0.89) My Group's Teleport All: a companion brought to you now. You in a vehicle: into a free seat
        // (none free: next to it). On foot: (2.1.40) 1 m from you, each in their own spot around you.
        Companion* c = findComp(p);
        if (!c || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE) || PED::IS_PED_DEAD_OR_DYING(me, TRUE)) return;
        Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
        Entity mv = PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE) ? PED::GET_VEHICLE_PED_IS_USING(me, FALSE) : Entity{};
        if (mv.valid() && PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(p, FALSE) == mv) return;  // already with you
        int slot = int(c - g_comp);
        int seat = mv.valid() ? freeSeatN(mv, boardRank(mv, slot)) : -1;
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        markWarped(p);
        if (seat >= 0 && nativeOk(N_INTO_VEH)) {
            vh::invoke<void>(N_INTO_VEH, p, mv, seat);
            joinGroupNow(p);
        } else if (nativeOk(N_SET_COORDS)) {
            Vector3 to;
            if (mv.valid()) {  // no free seat: next to your vehicle
                float h = ENTITY::GET_ENTITY_HEADING(me);
                float fx = -fsin(h), fy = fsin(h + 1.5707963f);
                to = mc; to.x -= fx * 4.f + fy * 0.8f * float(slot % 2 ? 1 : -1); to.y -= fy * 4.f - fx * 0.8f * float(slot % 2 ? 1 : -1);
            } else {
                // (2.1.40) on foot: 1 m from you, each in their own spot around you (behind, behind-left,
                // behind-right, left, right, ...), so nobody lands on you or on each other
                static const float kAng[8] = {180.f, 135.f, 225.f, 90.f, 270.f, 157.f, 202.f, 45.f};
                float a = ENTITY::GET_ENTITY_HEADING(me) + kAng[slot & 7] * 0.0174532925f;  // headings are radians in this build
                float fx = -fsin(a), fy = fsin(a + 1.5707963f);
                to = mc; to.x += fx * 1.f; to.y += fy * 1.f;
                if (!landSafe(mc, to)) to = v3(mc.x, mc.y, mc.z + 0.3f);  // (2.2.35) no ground there: right where you stand
            }
            ENTITY::SET_ENTITY_COORDS(p, to, FALSE, FALSE, FALSE, FALSE, 0.f);
            c->movedAt = nowMs(); c->px = to.x; c->py = to.y; c->navFar = false; c->bestD = 0; c->unstuckUntil = 0; c->navUp = false;
            if (!mv.valid()) followTask(p, me, slot);
        }
        c->waiting = false;
        logLine("ViceNet: Teleport All: a companion was brought to you");
    } else if (sstarts(name, "givewpn")) {
        // (2.1.3) givewpn <weapon hash>: into p's own game inventory (the give-item task, giveQueue above)
        giveWeaponCmd(p, uint32_t(parseI(arg)));
    } else if (sstarts(name, "gunparts")) {
        // gunparts <weapon hash>|<slot.hash,...>: these parts and colours on the gun they were given
        const char* bar = arg;
        while (bar && *bar && *bar != '|') ++bar;
        if (bar && *bar == '|') gunPartsCmd(p, uint32_t(parseI(arg)), bar + 1);
    } else if (sstarts(name, "wpnammo")) {
        // (2.1.3) wpnammo <weapon hash>: ammo for a gun they were just given (GET_PED_AMMO_TYPE_FROM_WEAPON,
        // SET_PED_AMMO_BY_TYPE: 120 rounds, as vise-menu's Weapons page gives)
        uint32_t w = uint32_t(parseI(arg));
        constexpr uint64_t N_AMMO_TYPE = 0xCD94608B80152C74ull, N_SET_AMMO_TYPE = 0xEE189281A02E1E0Full;
        if (w && ENTITY::DOES_ENTITY_EXIST(p) && nativeOk(N_AMMO_TYPE) && nativeOk(N_SET_AMMO_TYPE)) {
            uint32_t at = vh::invoke<uint32_t>(N_AMMO_TYPE, p, w);
            if (at) vh::invoke<void>(N_SET_AMMO_TYPE, p, at, 120, 0u);
        }
    } else if (sstarts(name, "despawn_car")) {
        // (2.2.11) a walk-in customer's car, once they've driven off out of sight: the car (the target) out of the
        // world, never one the player is in or drives. The driver is removed with "despawn" right after.
        constexpr uint64_t N_DELETE_DEFERRED_V = 0x18DF83E9A16B15F6ull;
        Entity v = target;
        if (v.valid() && ENTITY::DOES_ENTITY_EXIST(v) && ENTITY::IS_ENTITY_A_VEHICLE(v) && nativeOk(N_DELETE_DEFERRED_V)) {
            Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
            if (!(mine.valid() && mine == v)) {
                ENTITY::SET_ENTITY_AS_MISSION_ENTITY(v, TRUE, TRUE);
                vh::invoke<void>(N_DELETE_DEFERRED_V, v);
                purgeEnt(v);
                logLine("ViceNet: a customer's car was removed");
            }
        }
    } else if (sstarts(name, "despawn_hard")) {
        // (2.2.10) the old copy is still there after the deferred delete (Whitney White, 6 s later): out of any car
        // and out of every task at once, then DELETE_PED; and if the game still keeps it, it's hidden for good where
        // it stands: invisible, no collision, frozen, under the ground, and let go.
        if (p.valid() && !(p == me) && ENTITY::DOES_ENTITY_EXIST(p) && ENTITY::IS_ENTITY_A_PED(p)) {
            if (Companion* c = findComp(p)) { PED::REMOVE_PED_FROM_GROUP(p); *c = Companion{}; }
            for (auto& a : g_aims) if (a.aimer == p || a.target == p) a = AimState{};
            for (auto& hz : g_pendHolster) if (hz.ped == p) hz = PendHolster{};
            bagLeave(p);
            ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
            if (nativeOk(0x834CDF67555CB075ull)) TASK::CLEAR_PED_TASKS_IMMEDIATELY(p, FALSE, FALSE);
            Entity q = p;
            if (nativeOk(0x066C9A3A33F10EBFull)) PED::DELETE_PED(reinterpret_cast<Any>(&q));
            if (ENTITY::DOES_ENTITY_EXIST(p)) {
                ENTITY::SET_ENTITY_VISIBLE(p, FALSE);
                ENTITY::SET_ENTITY_COLLISION(p, FALSE, FALSE, FALSE);
                Vector3 at = ENTITY::GET_ENTITY_COORDS(p, TRUE);
                at.z -= 60.f;
                ENTITY::SET_ENTITY_COORDS(p, at, FALSE, FALSE, FALSE, FALSE, 0.f);
                ENTITY::FREEZE_ENTITY_POSITION(p, TRUE);
                Entity r = p; ENTITY::SET_PED_AS_NO_LONGER_NEEDED(reinterpret_cast<Any>(&r));
                logLine("ViceNet: despawn_hard: the game kept the ped; it's hidden (invisible, no collision, underground)");
            } else logLine("ViceNet: despawn_hard: the ped was removed");
            g_gone[g_goneN++ % 64] = p;
            purgeEnt(p);
        }
    } else if (sstarts(name, "despawn")) {
        // (2.1.8) despawn: this ped out of the world for good (ChangeOutfit swaps a person for a freshly dressed copy
        // of themselves). Out of the companions first, then the game's deferred delete (DELETE_ENTITY_DEFERRED,
        // the way VISE's vise-menu removes the peds and cars it spawned). Never the player.
        if (p.valid() && !(p == me) && ENTITY::DOES_ENTITY_EXIST(p) && ENTITY::IS_ENTITY_A_PED(p)) {
            if (Companion* c = findComp(p)) { PED::REMOVE_PED_FROM_GROUP(p); *c = Companion{}; }
            bagLeave(p);
            constexpr uint64_t N_DELETE_DEFERRED = 0x18DF83E9A16B15F6ull;
            if (nativeOk(N_DELETE_DEFERRED)) {
                TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
                ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
                for (auto& a : g_aims) if (a.aimer == p || a.target == p) a = AimState{};
                for (auto& hz : g_pendHolster) if (hz.ped == p) hz = PendHolster{};
                vh::invoke<void>(N_DELETE_DEFERRED, p);
                g_gone[g_goneN++ % 64] = p;  // (2.1.51) never asked about again
                purgeEnt(p);
                logLine("ViceNet: a ped was removed (despawn)");
            } else {
                Entity q = p; ENTITY::SET_PED_AS_NO_LONGER_NEEDED(reinterpret_cast<Any>(&q));
                logLine("ViceNet: despawn: DELETE_ENTITY_DEFERRED isn't available; the ped is left to the game");
            }
        }
    } else if (sstarts(name, "show_weapon")) {
        // (2.1.3) ShowWeapon: they draw their best gun (the normal draw), and put it away about 8 s later
        if (ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && nativeOk(N_BEST_WEAPON) && nativeOk(N_SET_CUR_WEAPON)) {
            uint32_t best = gunOf(p);
            if (best) {
                putAwayStop(p);
                vh::invoke<void>(N_SET_CUR_WEAPON, p, best, FALSE, 0, FALSE, FALSE, 4);
                PendHolster* slot = &g_pendHolster[0];
                for (auto& hz : g_pendHolster) { if (hz.ped == p) { slot = &hz; break; } if (!hz.at) slot = &hz; }
                slot->ped = p; slot->at = nowMs() + 8000;
            }
        }
    } else if (sstarts(name, "arm_if_unarmed")) {
        // (2.1.64) a Guard hired with no gun of their own: the police-officer loadout (as Give Gun); with one, nothing
        if (ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && !gunOf(p) && nativeOk(N_GIVE_WPN_COLL)) {
            vh::invoke<void>(N_GIVE_WPN_COLL, p, 0xADBC0C67u, 0x066532DDu);  // lo_police_officer, LoadOut
            logLine("ViceNet: arm_if_unarmed: they had no gun; given the police-officer loadout");
        }
    } else if (sstarts(name, "give_gun")) {
        // (2.0.88) the companion menu's Give Gun: arms them with the game's police-officer loadout (lo_police_officer,
        // through _GIVE_WEAPON_COLLECTION_TO_PED, which VISE 0.5 verified for 1.0.2.1; the only loadout name known so
        // far). Replies {"t":"gave_gun","id":p,"ok":...,"armed":...}
        bool ok = false, armed = false;
        if (ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && nativeOk(N_GIVE_WPN_COLL)) {
            vh::invoke<void>(N_GIVE_WPN_COLL, p, 0xADBC0C67u, 0x066532DDu);  // lo_police_officer, LoadOut
            ok = true;
            armed = WEAPON::IS_PED_ARMED(p, 7) != FALSE;
        }
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("gave_gun"); o.key("id"); o.id(p); o.kb("ok", ok); o.kb("armed", armed); o.ch('}');
        sendLine();
    } else if (sstarts(name, "board_last_car")) {
        // (2.0.32) WaitInCar: back into the last car they were in (theirs at the wheel; the player's as a
        // passenger) and wait there; out of the follow loop until ComeAlong
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, TRUE);  // true: the last vehicle
        if (!veh.valid() || !ENTITY::DOES_ENTITY_EXIST(veh) || !nativeOk(N_ENTER_VEHICLE)) return;
        if (Companion* c = findComp(p)) { c->busyUntil = nowMs() + 1800000; c->leash = 1000.f; leaveGroup(p); }
        bool already = PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(p, FALSE) == veh;
        if (!already) {
            Entity playersLast = PED::GET_VEHICLE_PED_IS_USING(me, TRUE);
            int seat = -2;
            if (playersLast != veh && nativeOk(N_SEAT_PED)) {
                Entity d = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
                if (!d.valid() || !ENTITY::DOES_ENTITY_EXIST(d)) seat = -1;
            }
            clearFeet(p);
            TASK::TASK_ENTER_VEHICLE(p, veh, -1, seat, 1.0f, 1);
        }
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "place")) {
        Vector3 d = parseXYZ(arg);
        markWarped(p);
        if (nativeOk(N_SET_COORDS)) ENTITY::SET_ENTITY_COORDS(p, d, FALSE, FALSE, FALSE, FALSE, 0.f);
        // (1.16.2) a moved ped can come out hidden: visible and opaque again for the next seconds
        ENTITY::SET_ENTITY_VISIBLE(p, TRUE);
        ENTITY::RESET_ENTITY_ALPHA(p);
        g_reshow = p; g_reshowUntil = nowMs() + 4000;
    } else if (sstarts(name, "end_combat")) {
        // (2.2.6) the game kept them in its combat task with nothing to fight (frozen on the spot): out of it. On
        // foot the task is cleared at once; in a car only the normal clear (an immediate one would pull them out).
        if (Companion* c = findComp(p)) c->foe = Entity{};
        bool inCar = PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) != FALSE;
        if (!inCar && nativeOk(0x834CDF67555CB075ull)) TASK::CLEAR_PED_TASKS_IMMEDIATELY(p, FALSE, FALSE);
        else TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    } else if (sstarts(name, "clear") || sstarts(name, "stop_emote")) {
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    } else if (sstarts(name, "switch_seat") || sstarts(name, "to_driver")) {
        // (2.0.6) move within the car they're in: another free passenger seat, or the driver's seat (when free)
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (!veh.valid() || !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || !nativeOk(N_SEAT_PED) || !nativeOk(N_INTO_VEH)) return;
        if (sstarts(name, "to_driver")) {
            Entity d = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
            if (d == p || (d.valid() && ENTITY::DOES_ENTITY_EXIST(d))) return;
            if (vh::invoke<Entity>(N_SEAT_PED, veh, 0) == p && nativeOk(N_SHUFFLE)) TASK::TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT(p, veh, 0);
            else vh::invoke<void>(N_INTO_VEH, p, veh, -1);
            return;
        }
        int cur = -3;
        for (int seat = -1; seat < 8; ++seat) if (vh::invoke<Entity>(N_SEAT_PED, veh, seat) == p) { cur = seat; break; }
        int want = (arg && *arg >= '0' && *arg <= '9') ? int(parseI(arg)) : -3;
        int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 3;
        if (maxp < 1 || maxp > 15) maxp = 3;
        auto freeSeat = [&](int i) { return !vh::invoke<Entity>(N_SEAT_PED, veh, i).valid(); };
        if (want < 0 || want >= maxp || !freeSeat(want)) {
            want = -3;
            for (int k = 1; k <= maxp && want == -3; ++k) { int i = (cur + k + maxp) % maxp; if (i != cur && freeSeat(i)) want = i; }
        }
        if (want == -3 || want == cur) return;
        if (cur == 0 && want == -1 && nativeOk(N_SHUFFLE)) TASK::TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT(p, veh, 0);
        else vh::invoke<void>(N_INTO_VEH, p, veh, want);
    } else if (sstarts(name, "leave_vehicle")) {
        TASK::TASK_LEAVE_ANY_VEHICLE(p, 0, 0);
    } else if (sstarts(name, "go_inside")) {
        uint64_t ms = 60000;
        if (arg && *arg) { uint64_t v = 0; for (const char* q = arg; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0'); if (v) ms = v; }
        goInside(p, ms);
    } else if (sstarts(name, "come_out")) {
        for (auto& x : g_inside) if (x.ped.valid() && x.ped == p) comeOutside(x);
    } else if (sstarts(name, "busy")) {
        // (1.26) "ms,leash": a follower/bodyguard is busy with another action for ms (free within leash metres)
        if (Companion* c = findComp(p)) {
            if (arg && sstarts(arg, "end")) { if (c->freeUntil) c->freeUntil = 1; return; }  // (2.0.15) back now
            uint64_t ms = 120000; float leash = 100.f;
            if (arg && *arg) {
                uint64_t v = 0; const char* q = arg; for (; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0');
                if (v >= 5000) ms = v;
                if (*q == ',') { int l = 0; for (++q; *q >= '0' && *q <= '9'; ++q) l = l * 10 + (*q - '0'); if (l >= 10 && l <= 5000) leash = float(l); }  // (2.0.58) up to 5 km (was 1 km: the 3 km of following in their car fell back to 100 m
            }
            if (ms > 1800000) ms = 1800000;
            c->busyUntil = nowMs() + ms; c->leash = leash;
            leaveGroup(p);
        }
    } else if (sstarts(name, "unbusy")) {
        if (Companion* c = findComp(p)) { c->busyUntil = nowMs(); c->ofCar = false; }  // ends on the next pass
    } else if (sstarts(name, "step_out")) {
        // (1.25) get out and wait beside the car; a follower stays yours (maintainComps keeps them out for arg ms)
        uint64_t ms = 300000;
        if (arg && *arg) { uint64_t v = 0; for (const char* q = arg; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0'); if (v >= 10000) ms = v; }
        if (ms > 600000) ms = 600000;
        if (Companion* c = findComp(p)) {
            c->outUntil = nowMs() + ms;
            c->nextHold = nowMs() + 4000; // let them climb out first
            leaveGroup(p);
        }
        TASK::TASK_LEAVE_ANY_VEHICLE(p, 0, 0);
    } else if (sstarts(name, "seat_in_car")) {
        // (2.1.28) someone far from you (out of sight) who twice couldn't walk to their own car: put in its driver's
        // seat so they can drive over (a seat placement, nothing near you)
        if (target.valid() && ENTITY::DOES_ENTITY_EXIST(target) && nativeOk(N_INTO_VEH) && !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) &&
            dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), ENTITY::GET_ENTITY_COORDS(me, FALSE)) > 100.f) {
            bool free = !nativeOk(N_SEAT_PED) || !vh::invoke<Entity>(N_SEAT_PED, target, -1).valid();
            if (free) {
                TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
                markWarped(p);
                vh::invoke<void>(N_INTO_VEH, p, target, -1);
            }
        }
    } else if (sstarts(name, "enter_vehicle")) {
        if (Companion* c = findComp(p)) { c->outUntil = 0; c->busyUntil = 0; Entity group = PED::GET_PED_GROUP_INDEX(me); if (group.valid()) joinGroup(p, group); }
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (veh.valid() && nativeOk(N_ENTER_VEHICLE)) TASK::TASK_ENTER_VEHICLE(p, veh, -1, 0, 2.0f, 1);
    } else if (sstarts(name, "call_police")) {
        int lvl = PLAYER::GET_PLAYER_WANTED_LEVEL(me);
        if (nativeOk(N_RAISE_WANTED)) PLAYER::VI_RAISE_PLAYER_WANTED_LEVEL(me, lvl < 1 ? 1 : lvl);
    } else if (sstarts(name, "knock_off_prop")) {
        if (nativeOk(N_KNOCK_OFF_PROP)) PED::KNOCK_OFF_PED_PROP(p, FALSE, FALSE, FALSE, FALSE);
    } else if (sstarts(name, "add_money")) {
        // 1.3.1: GET_PED_MONEY faults on some peds in this build (ViceHook.log, 2026-12-08), and a native that
        // faults half-way can leave the game stuck (black screen). Money is ViceNet's ledger only.
    } else if (sstarts(name, "keep")) {
        markOurs(p);
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
    } else if (sstarts(name, "release")) {
        if (!findComp(p)) { bagLeave(p); Entity q = p; ENTITY::SET_PED_AS_NO_LONGER_NEEDED(reinterpret_cast<Any>(&q)); }
    } else if (sstarts(name, "use_near")) {
        // (1.19) "x,y,z": the game's nearest free activity point there (the bench/wall/bar someone else is using)
        Vector3 c = parseXYZ(arg);
        if (nativeOk(N_NEAREST_SCENARIO)) { TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, c, 6.f, -1, FALSE, TRUE, FALSE, FALSE); PED::SET_PED_KEEP_TASK(p, TRUE); }
        // (2.0.54) ",<ms>" after the coordinates: an emote that needs a wall / seat - held like one played in place
        int commas = 0;
        for (const char* q = arg; *q; ++q) if (*q == ',' && ++commas == 3) { int ms = int(parseI(q + 1)); if (ms > 0) emoteHoldSet(p, uint64_t(ms)); break; }
    } else if (sstarts(name, "seat_near")) {
        // (1.17) FindSeat: the nearest seat-like scenario point within 30 m (the game picks the closest point it
        // has: a chair, a bench, a stool; where there's none, maybe a wall to lean on)
        Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
        if (nativeOk(N_NEAREST_SCENARIO)) { TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, c, 30.f, -1, FALSE, TRUE, FALSE, FALSE); PED::SET_PED_KEEP_TASK(p, TRUE); }
    } else if (sstarts(name, "park")) {
        // (2.0.9) pull over and stop: brake until stopped (temp action 6 = brake until the time runs out), so a
        // driver who's arrived stops on the street instead of rolling on into the place
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (veh.valid() && nativeOk(N_TEMP_ACTION)) {
            vh::invoke<void>(N_TEMP_ACTION, p, veh, 6, 6000);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "relocate_car")) {
        // (2.0.34) a companion's car that's been stuck far away out of sight: the car (with them at the wheel) is
        // moved to a road node out of view behind the player ("x,y,z"), turned toward the player
        Vector3 d = parseXYZ(arg);
        Vector3 pc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
        float hdg = fatan2(-(pc.x - d.x), pc.y - d.y);  // radians, 0 = north, counter-clockwise
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (!veh.valid() || !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || !nativeOk(N_SET_COORDS)) return;
        ENTITY::SET_ENTITY_COORDS(veh, d, FALSE, FALSE, FALSE, FALSE, 0.f);
        constexpr uint64_t kHeadingSet = 0xBA3B9AE430D463F9ull;  // SET_ENTITY_HEADING (radians in this build)
        if (nativeOk(kHeadingSet)) vh::invoke<void>(kHeadingSet, veh, hdg);
        for (auto& c : g_chase) if (c.ped == p) { c.mode = 0; c.next = nowMs() + 800; }  // (2.0.42) a fresh drive order once set down
    } else if (sstarts(name, "drive_car")) {
        // (1.21) "x,y,z[,stop m]": drive the car they're in there and stop at the wheel (no getting out to walk
        // the last bit, like the any-means task does); not in a car: walk there
        Vector3 d = parseXYZ(arg);
        float stop = 8.f;
        int commas = 0;
        bool fast = false;
        for (const char* q = arg; *q; ++q) if (*q == ',' && ++commas == 3) { stop = parseF(q + 1); break; }
        for (const char* q = arg; *q; ++q) if (q[0] == 'f' && q[1] == 'a' && q[2] == 's' && q[3] == 't') { fast = true; break; }
        // (2.1.85) "x,y,z,stop,fast,<m/s>": that speed instead of the 18 m/s of ",fast" (your companions' cars after
        // you; everything else about the task is the same)
        float speed = 0.f;
        { int cm = 0; for (const char* q = arg; *q; ++q) if (*q == ',' && ++cm == 5) { speed = parseF(q + 1); break; } }
        bool rush = false;
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 's' && q[3] == 'h') { rush = true; break; }
        if (speed < 5.f || speed > 60.f) speed = 0.f;
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (veh.valid() && nativeOk(N_DRIVE_TO_COORD)) {
            // (2.0.40) ",fast": on their way to you right now (a pick-up, a visit) - quicker, round traffic, through
            // lights, shortcuts, lane changes (no wrong way); else the calm everyday driving (with you aboard)
            // (2.0.60) ",fast" is only a little quicker now, in the same normal driving style
            if (nativeOk(N_DRIVER_ABILITY)) vh::invoke<void>(N_DRIVER_ABILITY, p, 1.0f);
            vh::invoke<void>(N_DRIVE_TO_COORD, p, veh, d, speed > 0.f ? speed : (fast ? 18.f : kCalmSpeed), 1, 0u, int(rush ? kRush : kCalm), stop < 2.f ? 2.f : stop, -1.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        } else if (nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, veh.valid() ? kCalmSpeed : 1.2f, veh, veh.valid(), kCalm, -1.f);
        }
    } else if (sstarts(name, "ride_in")) {
        // (1.21) get in a car as a passenger: the target is the vehicle; "run" hurries
        if (!target.valid() || !ENTITY::DOES_ENTITY_EXIST(target) || !nativeOk(N_ENTER_VEHICLE)) return;
        bool runIt = false;
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        TASK::TASK_ENTER_VEHICLE(p, target, -1, -2, runIt ? 2.0f : 1.0f, 1);  // -2: any free passenger seat
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "take_car") || sstarts(name, "jack_car")) {
        // (1.17) GoToNearestCar / HijackNearestCar: the target is the vehicle (the companion picked it). Taking a
        // car: walk (or run) over and get in the driver's seat. Jacking: run over and pull whoever drives out.
        if (!target.valid() || !ENTITY::DOES_ENTITY_EXIST(target) || !nativeOk(N_ENTER_VEHICLE)) return;
        bool jack = sstarts(name, "jack_car");
        bool runIt = jack;
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        clearFeet(p);
        TASK::TASK_ENTER_VEHICLE(p, target, -1, -1, runIt ? 2.0f : 1.0f, jack ? 9 : 1);  // 1 resume if interrupted, 8 jack anyone
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "scenario")) {
        // arg: "<hash>:<ms>"
        uint32_t h = uint32_t(parseI(arg));
        int ms = 10000;
        for (const char* q = arg; *q; ++q) if (*q == ':') { ms = int(parseI(q + 1)); break; }
        if (h) {
            TASK::TASK_START_SCENARIO_IN_PLACE_HASH(p, h, ms, TRUE, 0, -1.0f, FALSE);
            emoteHoldSet(p, uint64_t(ms < 3000 ? 3000 : ms));  // (2.0.54) nothing re-tasks them meanwhile
        }
    }
}

// ---------------------------------------------------------------- packages (SkyrimNet-style short-term behaviour)
// The companion owns the package list and its timers; the plugin carries out what a package means:
//   talk   - (2.0.93) on their feet: turn round to face the partner and look at them (as when a gun is pointed
//            at them), walk on when it's over; sitting/lying/busy: the head turns
//   hold   - stand still where you are
//   follow - follow the target (another NPC or the player)
// "PKG <ped> clear" ends it: the ped goes back to its own life. Companions keep following the player.
struct Pkg { Entity ped, target; char kind = 0; uint64_t nextTask = 0; bool scen = false; bool run = false; bool busy = false; uint64_t freshUntil = 0; bool walked = false;
             uint64_t faceUntil = 0; bool faced = false; uint64_t navAt = 0; };  // (2.1.74) one long facing task, not a 2 s one every 2.5 s; navAt (2.2.26)
Pkg g_pkg[16];

Pkg* findPkg(const Entity& p) {
    for (auto& k : g_pkg) if (k.ped.valid() && k.ped == p) return &k;
    return nullptr;
}

// standingFree (1.16.2): on their feet and not in the middle of something (a scenario like sitting on a lounger or
// a bench, lying down, a ragdoll, a vehicle). Only such people are interrupted to face or walk to who they talk to;
// everyone else keeps their animation and talks from where they are.
constexpr uint64_t N_ACTIVE_SCENARIO = 0x7D37D33C55ECA06Bull, N_LYING_DOWN = 0xDD4463DDB0170BA1ull, N_ON_FOOT = 0x4C80A64DFE011982ull;
bool standingFree(const Entity& p) {
    if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || PED::IS_PED_RAGDOLL(p)) return false;
    if (nativeOk(N_USING_SCENARIO) && PED::IS_PED_USING_ANY_SCENARIO(p, FALSE)) return false;
    if (nativeOk(N_ON_FOOT) && !vh::invoke<bool>(N_ON_FOOT, p)) return false;
    return true;
}

// Head look (1.16.3): whoever talks turns their head to who they talk to, without stopping what they do (a seated
// or lying ped keeps the animation). TASK_LOOK_AT_ENTITY is found by name (VI's hashes differ from V's); if this
// build doesn't have it, the head IK target is used. HEADLOOK 0|1 from the companion.
bool g_headLook = true, g_lookNamed = false;
uint64_t g_nLookAt;
constexpr uint64_t N_SET_IK_TARGET = 0x903113263CD8863Eull, N_HEAD_IK = 0xD3AACF233EE3E7F6ull, N_CLEAR_LOOK = 0x4E646976F07FB0E2ull;
void headLook(const Entity& p, const Entity& t) {
    if (!g_headLook || !p.valid() || !t.valid() || p == t) return;
    if (!g_lookNamed) {
        g_lookNamed = true;
        g_nLookAt = resolveName("TASK_LOOK_AT_ENTITY");
        if (!g_nLookAt) g_nLookAt = resolveName("TASK::TASK_LOOK_AT_ENTITY");
    }
    if (g_nLookAt && nativeOk(g_nLookAt)) { vh::invoke<void>(g_nLookAt, p, t, 3500, 0, 2); return; }
    if (nativeOk(N_SET_IK_TARGET)) {
        if (nativeOk(N_HEAD_IK)) PED::SET_PED_CAN_HEAD_IK(p, TRUE);
        PED::SET_IK_TARGET(p, 1 /* head */, t, -1, v3(0.f, 0.f, 0.65f), 0, 250, 250);
    }
}
void headLookClear(const Entity& p) {
    if (g_nLookAt && nativeOk(N_CLEAR_LOOK) && p.valid() && ENTITY::DOES_ENTITY_EXIST(p)) TASK::TASK_CLEAR_LOOK_AT(p);
}

void pkgApply(const Entity& p, const char* kind, const Entity& target, bool run) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
    if (pedProtected(p)) return;
    Pkg* k = findPkg(p);
    if (!k) for (auto& x : g_pkg) if (!x.ped.valid()) { k = &x; break; }
    if (!k) return;
    bool fresh = !k->ped.valid();
    k->ped = p; k->target = target; k->kind = kind[0]; k->nextTask = 0; k->run = run;
    if (!target.valid() || target == PLAYER::PLAYER_PED_ID()) spaceAdd(p);  // (2.2.21)
    if (fresh) k->freshUntil = nowMs() + 6000;
    if (fresh) {
        k->busy = !standingFree(p);
        k->walked = ENTITY::GET_ENTITY_SPEED(p) > 0.4f;  // (2.0.93) they set off again afterwards
        k->scen = k->busy;
        // A walking or standing ped stops; a seated, lying or busy one keeps doing what they do.
        // (1.27) someone already still (sitting on something the game doesn't call a scenario, standing around)
        // isn't touched either: only walkers are stopped
        // (2.0.93) like someone you point a gun at: anyone on their feet (walking or standing) turns round to
        // face who talks to them and looks at them, right away; sitting, lying, in a scenario or a car: only the
        // head turns (k->busy). When the talk is over (pkgClear) a walker sets off again.
        if (!findComp(p) && !k->busy) {
            headLook(p, target.valid() ? target : PLAYER::PLAYER_PED_ID());
            // (2.1.74) they stand and keep facing who talks to them for as long as the package lasts: a 30 s facing
            // task, given again before it ends or as soon as they move off. The 2-2.5 s task given every 2.5 s ran
            // out between two, the game's own AI turned them away for a moment, and they turned back: a hitch
            // every 1-2 s while they talked to you.
            if (nativeOk(N_TURN_TO_FACE)) { turnToFace(p, target.valid() ? target : PLAYER::PLAYER_PED_ID(), 30000); k->faceUntil = nowMs() + 20000; k->faced = true; }
            k->nextTask = nowMs() + 1200;
        }
    }
    if (!fresh && nowMs() < k->freshUntil && ENTITY::GET_ENTITY_SPEED(p) > 0.4f && !findComp(p)) k->walked = true;  // (2.1.53)
    if (pkgEngaged(p)) k->busy = k->scen = false;  // (2.0.80) StandUp got them up
}

// (2.0.80) StandUp got them up: the conversation may stop and face them now
Entity g_engaged[8]; int g_engagedN = 0;
void pkgEngage(const Entity& p) {
    if (Pkg* k = findPkg(p)) { k->busy = false; k->scen = false; }
    for (int i = 0; i < g_engagedN; ++i) if (g_engaged[i] == p) return;
    g_engaged[g_engagedN % 8] = p; if (g_engagedN < 8) ++g_engagedN; else g_engagedN = 8;
}
bool pkgEngaged(const Entity& p) {
    for (int i = 0; i < g_engagedN; ++i) if (g_engaged[i].valid() && g_engaged[i] == p) return true;
    return false;
}
void pkgClear(const Entity& p) {
    Pkg* k = findPkg(p);
    if (!k) return;
    headLookClear(p);
    if (ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && !findComp(p) &&
        !PED::IS_PED_IN_COMBAT(p, Entity{}) && !k->scen && !emoting(p) && !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
        // (2.0.93) a walker walks on; someone who was standing about just stays as they are (their turn task ends)
        // (2.1.53) StandUp took them out of what they were doing (a bench, a lean, a scenario): they go back to the
        // nearest one within 8 m; nothing there, they walk on. Before, they just stood where they'd talked.
        bool engaged = pkgEngaged(p);
        if (engaged && nativeOk(N_NEAREST_SCENARIO)) {
            clearFeet(p);
            TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, ENTITY::GET_ENTITY_COORDS(p, FALSE), 8.f, -1, FALSE, TRUE, FALSE, FALSE);
        } else if (k->walked || engaged) { clearFeet(p); TASK::TASK_WANDER_STANDARD(p, 10.f, 10); }
        else if (k->faced) clearFeet(p);  // (2.1.74) the long facing task ends with the talk: back to what the game had them do
    }
    for (auto& e : g_engaged) if (e.valid() && e == p) e = Entity{};  // (2.1.53) the next talk starts fresh
    *k = Pkg{};
}

void maintainPkgs(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    for (auto& k : g_pkg) {
        if (!k.ped.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(k.ped) || PED::IS_PED_DEAD_OR_DYING(k.ped, TRUE)) { k = Pkg{}; continue; }
        if (PED::IS_PED_IN_COMBAT(k.ped, Entity{})) continue;  // combat wins
        if (emoting(k.ped)) {  // (2.0.54) mid-emote: only the head turns
            if (k.target.valid() && ENTITY::DOES_ENTITY_EXIST(k.target) && now >= k.nextTask) { k.nextTask = now + 1500; headLook(k.ped, k.target); }
            continue;
        }
        if (findComp(k.ped) && (k.kind != 'h' || handHeld(k.ped))) {  // hand in hand: never told to stand still
            // (1.23) a follower talking to someone keeps following, but turns their head to them (and, standing
            // still next to you, turns to face them): before, followers never looked at the NPC they talked to
            if (k.kind == 't' && now >= k.nextTask && k.target.valid() && ENTITY::DOES_ENTITY_EXIST(k.target)) {
                k.nextTask = now + 1500;
                float dd = dist3(ENTITY::GET_ENTITY_COORDS(k.ped, FALSE), ENTITY::GET_ENTITY_COORDS(k.target, FALSE));
                if (dd < 25.f) headLook(k.ped, k.target);
                if (dd < 8.f && ENTITY::GET_ENTITY_SPEED(k.ped) < 0.3f && !PED::IS_PED_IN_ANY_VEHICLE(k.ped, FALSE, FALSE, FALSE) && nativeOk(N_TURN_TO_FACE))
                    turnToFace(k.ped, k.target, 1500);
            }
            continue;
        }
        if (now < k.nextTask || PED::IS_PED_IN_ANY_VEHICLE(k.ped, FALSE, FALSE, FALSE)) continue;
        // (2.1.74) gunshots near you, or they're running from something: the talk lets go of them at once (its
        // facing task cleared), so the game has them take cover or run like everyone else. Holding them facing
        // you is what kept people you'd talked to standing still through a shooting. ViceNet.exe drops the
        // package when it sees them fleeing.
        if ((g_shotsAt && now - g_shotsAt < 8000) || PED::IS_PED_FLEEING(k.ped)) {
            if (k.faced && !k.scen) clearFeet(k.ped);
            headLookClear(k.ped);
            k.faced = false; k.faceUntil = 0; k.nextTask = now + 8000;
            continue;
        }
        Entity t = (k.target.valid() && ENTITY::DOES_ENTITY_EXIST(k.target)) ? k.target : me;
        float d = dist3(ENTITY::GET_ENTITY_COORDS(k.ped, FALSE), ENTITY::GET_ENTITY_COORDS(t, FALSE));
        k.nextTask = now + 1500;
        // (1.27) sitting, lying or in a scenario (checked every pass, not just when the package started): they
        // stay as they are and only turn their head; nobody is made to stand up to talk
        if (!k.busy && !standingFree(k.ped)) { k.busy = true; k.scen = true; }
        if (k.kind == 'h') {
            if (d < 25.f) headLook(k.ped, t);
            if (k.busy) { k.nextTask = now + 3000; continue; }
            TASK::TASK_STAND_STILL(k.ped, 2500);
        } else if (k.kind == 'f') {
            // (2.0.84) close enough (2.5 m): they stand by them instead of walking into them; within 6 m the go-to
            // with its own stop, further the route planner
            if (d < 2.5f) { TASK::TASK_STAND_STILL(k.ped, 1600); if (nativeOk(N_TURN_TO_FACE)) turnToFace(k.ped, t, 1500); }
            // (2.2.26) the route planner at any distance (the plain go-to within 6 m steered straight into furniture);
            // given again only every 4.5 s while they're moving (a new order makes the game plan the route again),
            // and the stand-still above stops them short
            else if (nativeOk(N_NAV_TO_ENTITY)) locoRequest(k.ped, L_ENTITY, t, v3(0.f, 0.f, 0.f), d > 12.f || k.run ? 2.0f : 1.0f, 2.2f, "talk_follow", 40);
            else if (nativeOk(N_GO_TO_ENTITY)) TASK::TASK_GO_TO_ENTITY(k.ped, t, -1, 2.5f, d > 12.f || k.run ? 2.0f : 1.0f);
        } else if (k.kind == 't') {
            if (d < 25.f) headLook(k.ped, t);
            if (k.busy) { k.nextTask = now + 3000; continue; }  // sitting, lying, in a scenario: keep it
            // (2.0.93) within talking range they keep facing who they talk to (as when a gun is pointed at them)
            // (2.1.74) and keep standing: the facing task lasts 30 s and is only given again before it runs out or
            // when they've started to move off; the head look is renewed while it lasts
            if (d < 10.f) {
                bool away = false;  // turned more than ~37 degrees off them (the task ended early, something turned them)
                {
                    Vector3 a = ENTITY::GET_ENTITY_COORDS(k.ped, FALSE), b = ENTITY::GET_ENTITY_COORDS(t, FALSE);
                    float hh = ENTITY::GET_ENTITY_HEADING(k.ped), fx = -fsin(hh), fy = fsin(hh + 1.5707963f);
                    float dx = b.x - a.x, dy = b.y - a.y, l2 = dx * dx + dy * dy;
                    if (l2 > 0.25f) { float dot = (fx * dx + fy * dy) / __builtin_sqrtf(l2); away = dot < 0.8f; }
                }
                if (nativeOk(N_TURN_TO_FACE) && (now >= k.faceUntil || away || ENTITY::GET_ENTITY_SPEED(k.ped) > 0.4f)) {
                    turnToFace(k.ped, t, 30000); k.faceUntil = now + 20000; k.faced = true;
                }
                k.nextTask = now + 1200;
                continue;
            }
            if (d > 10.f) {
                // (1.31) far: they don't chase anyone (a dismissed follower kept "following" through this);
                // only when the conversation just started and the other one is still close enough to talk to
                if (now < k.freshUntil && d < 25.f && nativeOk(N_GO_TO_ENTITY)) TASK::TASK_GO_TO_ENTITY(k.ped, t, -1, 2.0f, k.run ? 2.0f : 1.0f);
            }
        }
    }
}

void vnLog(const char* s) { if (g_host) g_host->log(g_host->ctx, VISE_LOG_INFO, vise_str_view_t{s, slen(s)}); }

// ---------------------------------------------------------------- spawning (1.19)

// VISE gives plugins no spawner. This is ViceHook's spawner (github.com/0x000NULL/vicehook, src/spawn.cpp, MIT,
// (c) its authors; docs/SPAWNING.md), run on VISE's tick instead of a ViceHook fiber: GTA VI creates peds and
// vehicles through async natives that return a task; the call needs the token the *calling* script program uses
// for the game's create task type, and the task is pinned until it's done (a few frames), then the entity is read
// out of it. Addresses are for build 1.0.2.1 only. Every step is guarded: a failure answers "spawn failed: why",
// it never takes the game down on purpose. When ViceHook.dll itself is in the process, its own spawnPed is used
// through a ViceHook script fiber instead (vhsFiberMain).
constexpr uint32_t kVhsBuild = 1794606036u;
constexpr size_t kVhsPinRva = 0x381A110, kVhsUnpinRva = 0x205D410;
constexpr uint64_t kVhsVehTask = 0xB160382E3F59FF92ull, kVhsPedTask = 0x50C400F33D4A0D55ull;
constexpr uint64_t kVhsCreateVeh = 0xE964952958DEF7B3ull, kVhsCreatePed = 0x84FAC91ED5FE7B56ull;

uint8_t* g_vhsBase; bool g_vhsBaseLooked; int g_vhsSlot = -1;

struct VhsUStr { uint16_t len, max; uint32_t pad; const wchar_t* buf; };
bool vhsPrefix(const VhsUStr* u, const char* p) {
    if (!u || !u->buf) return false;
    size_t n = slen(p);
    if (u->len / 2 < n) return false;
    for (size_t i = 0; i < n; ++i) {
        wchar_t c = u->buf[i];
        if (c >= 'A' && c <= 'Z') c = wchar_t(c + 32);
        if (c != wchar_t(p[i])) return false;
    }
    return true;
}
// the game image: a loaded module of this build (PE timestamp) of at least 64 MB, or one named like the layers
// name it (larp-image-*, victory-image-*, darner-image-*). Walks the loader's list (no psapi).
uint8_t* vhsGameBase() {
    if (g_vhsBaseLooked) return g_vhsBase;
    g_vhsBaseLooked = true;
    uint64_t peb = __readgsqword(0x60);
    uint64_t ldr = 0;
    if (!readable(peb + 0x18, 8)) return nullptr;
    ldr = *reinterpret_cast<uint64_t*>(peb + 0x18);
    if (!readable(ldr + 0x10, 16)) return nullptr;
    uint64_t head = ldr + 0x10, e = *reinterpret_cast<uint64_t*>(head);
    uint32_t bestSize = 0;
    for (int guard = 0; e && e != head && guard < 4096; ++guard) {
        if (!readable(e, 0x70)) break;
        uint8_t* base = *reinterpret_cast<uint8_t**>(e + 0x30);
        uint32_t size = *reinterpret_cast<uint32_t*>(e + 0x40);
        const VhsUStr* name = reinterpret_cast<const VhsUStr*>(e + 0x58);
        bool named = vhsPrefix(name, "larp-image-") || vhsPrefix(name, "victory-image-") || vhsPrefix(name, "darner-image-") ||
                     vhsPrefix(name, "game_scarlett_master");
        bool stamp = false;
        if (base && readable(uint64_t(base), 0x40)) {
            uint32_t lfa = *reinterpret_cast<uint32_t*>(base + 0x3C);
            if (lfa < 0x1000 && readable(uint64_t(base) + lfa, 0x10)) stamp = *reinterpret_cast<uint32_t*>(base + lfa + 8) == kVhsBuild;
        }
        if ((named || stamp) && size >= (64u << 20) && size > bestSize) { g_vhsBase = base; bestSize = size; }
        e = *reinterpret_cast<uint64_t*>(e);
    }
    return g_vhsBase;
}
bool vhsInGame(uint64_t p) {
    uint8_t* b = vhsGameBase();
    if (!b || p < uint64_t(b)) return false;
    uint32_t lfa = *reinterpret_cast<uint32_t*>(b + 0x3C);
    uint32_t size = *reinterpret_cast<uint32_t*>(b + lfa + 0x50);  // OptionalHeader.SizeOfImage
    return p < uint64_t(b) + size;
}
uint8_t* vhsBlockAt(int slot) {
    uint64_t a = __readgsqword(0x58) + uint64_t(slot) * 8;
    if (!readable(a, 8)) return nullptr;
    return *reinterpret_cast<uint8_t**>(a);
}
typedef uint64_t (*VhsProgFn)(uint64_t);
uint64_t vhsProgramVia(int slot) {
    uint8_t* blk = vhsBlockAt(slot);
    if (!blk || !readable(uint64_t(blk) + 0x1478, 8)) return 0;
    uint64_t ctx = *reinterpret_cast<uint64_t*>(blk + 0x1478);
    if (!ctx || !readable(ctx, 8)) return 0;
    uint64_t vt = *reinterpret_cast<uint64_t*>(ctx);
    if (!vhsInGame(vt) || !readable(vt + 0x20, 8)) return 0;
    uint64_t f4 = *reinterpret_cast<uint64_t*>(vt + 0x20);
    if (!vhsInGame(f4)) return 0;
    uint64_t prog = 0;
    __try { prog = reinterpret_cast<VhsProgFn>(f4)(ctx); } __except (1) { return 0; }
    if (!prog || !readable(prog + 0x144, 12)) return 0;
    uint32_t count = *reinterpret_cast<uint32_t*>(prog + 0x144);
    uint64_t tab = *reinterpret_cast<uint64_t*>(prog + 0x148);
    if (!count || !readable(tab, 24)) return 0;
    return prog;
}
uint64_t vhsProgram() {
    if (g_vhsSlot >= 0) if (uint64_t p = vhsProgramVia(g_vhsSlot)) return p;
    for (int k = 0; k < 128; ++k) if (uint64_t p = vhsProgramVia(k)) { g_vhsSlot = k; return p; }
    return 0;
}
uint32_t vhsTokenFor(uint64_t typeHash) {
    uint64_t prog = vhsProgram();
    if (!prog) return 0;
    uint32_t count = *reinterpret_cast<uint32_t*>(prog + 0x144);
    uint64_t tab = *reinterpret_cast<uint64_t*>(prog + 0x148);
    for (uint32_t i = 0; i < count && i < 64; ++i) {
        uint64_t ent = tab + i * 24ull;
        if (!readable(ent, 24)) continue;
        uint64_t mod = *reinterpret_cast<uint64_t*>(ent);
        uint32_t base = *reinterpret_cast<uint32_t*>(ent + 16), end = *reinterpret_cast<uint32_t*>(ent + 20);
        if (!readable(mod + 0x30, 8) || end <= base || end - base > 200000) continue;
        uint64_t recs = *reinterpret_cast<uint64_t*>(mod + 0x30);
        for (uint32_t k = 0; k < end - base; ++k) {
            uint64_t r = recs + k * 136ull + 0x10;
            if ((k & 511) == 0 && !readable(recs + k * 136ull, 136ull * ((end - base - k) < 512 ? (end - base - k) : 512))) break;
            if (*reinterpret_cast<uint64_t*>(r) == typeHash) return base + k;
        }
    }
    return 0;
}
typedef void (*VhsEngineFn)(void*, void*);
uint32_t vhsEngine(size_t rva, void* a, void* b) {
    uint8_t* base = vhsGameBase();
    if (!base) return 1;
    __try { reinterpret_cast<VhsEngineFn>(base + rva)(a, b); return 0; } __except (1) { return 2; }
}
uint64_t vhsResolve(uint32_t handle) {
    if (g_vhsSlot < 0) vhsProgram();
    uint8_t* blk = g_vhsSlot >= 0 ? vhsBlockAt(g_vhsSlot) : nullptr;
    if (!blk || !readable(uint64_t(blk) + 0x1470, 8)) return 0;
    uint8_t* ctx = *reinterpret_cast<uint8_t**>(blk + 0x1470);
    if (!ctx || !readable(uint64_t(ctx) + 0x1610, 16)) return 0;
    uint64_t slots = *reinterpret_cast<uint64_t*>(ctx + 0x1610);
    uint32_t stride = *reinterpret_cast<uint32_t*>(ctx + 0x161C);
    uint64_t at = slots + ((handle >> 4) & 0xFFFFFF) * uint64_t(stride);
    if (!readable(at, 8)) return 0;
    return *reinterpret_cast<uint64_t*>(at) & 0x00FFFFFFFFFFFFFFull;
}

struct VhsJob { char req[40]; bool veh, active, pinned, viaVH; uint64_t holder[4]; int frames; uint64_t key; float x, y, z, h; char why[96];
    bool vise; int vstage; Entity before[8]; int nBefore; uint64_t vUntil;
    uint8_t outfit[12]; bool hasOutfit; };  // (2.0.67) the ped's own outfit key: the same person, not a random look  // vise: VISE::_CREATE_PED/_VEHICLE (2.0.28)
VhsJob g_vhsJobs[6];

void vhsReply(VhsJob& j, bool ok, const Entity& out, const char* why) {
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str(j.veh ? "spawnedveh" : "spawned"); o.key("req"); o.str(j.req); o.kb("ok", ok);
    o.key("id"); if (ok) o.id(out); else o.str("");
    o.key("why"); o.str(why); o.ch('}');
    sendLine();
    j.active = false;
}

// (2.0.28) VISE's own create natives, VISE::_CREATE_PED and VISE::_CREATE_VEHICLE (registered on 1.0.2.1 only;
// looked up by name). They queue the spawn and don't return the entity, so ViceNet uses them only when its own
// create path can't run (no script program on VISE's tick to make the task from, or no task given), then finds
// the new one at the point: a ped of that model near it that wasn't there before, a vehicle of that model.
uint64_t g_nVCreatePed, g_nVCreateVeh, g_nReqModel, g_nModelLoaded, g_nModelGone;
bool g_vCreateLooked;
uint64_t resolveName(const char* name);
void settleSpawned(const Entity& e, bool veh);
void viseCreateNames() {
    if (g_vCreateLooked) return;
    g_vCreateLooked = true;
    g_nVCreatePed = resolveName("VISE::_CREATE_PED");
    g_nVCreateVeh = resolveName("VISE::_CREATE_VEHICLE");
    g_nReqModel = resolveName("STREAMING::REQUEST_MODEL");
    g_nModelLoaded = resolveName("STREAMING::HAS_MODEL_LOADED");
    g_nModelGone = resolveName("STREAMING::SET_MODEL_AS_NO_LONGER_NEEDED");
    vnLog(g_nVCreatePed || g_nVCreateVeh ? "ViceNet: VISE::_CREATE_PED / _CREATE_VEHICLE are there (used when ViceNet's own spawn can't run)"
                                          : "ViceNet: no VISE::_CREATE_PED / _CREATE_VEHICLE in this VISE");
}
// peds of this model within r of the point, from the game's nearby-peds array around the player
int pedsOfModelAt(uint64_t key, const Vector3& at, float r, Entity* out, int max) {
    if (!nativeOk(N_NEARBY_PEDS) || !nativeOk(N_ENTITY_MODEL)) return 0;
    Entity self = PLAYER::PLAYER_PED_ID();
    alignas(16) uint64_t buf[8] = {};
    PED::GET_PED_NEARBY_PEDS(self, reinterpret_cast<Any>(buf), -1);
    uint64_t arr = buf[0];
    if (!readable(arr, 0x30)) return 0;
    const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
    uint64_t count = q[2];
    if (count > 512 || !readable(arr + 0x28, size_t(count) * 16)) return 0;
    int n = 0;
    for (uint64_t i = 0; i < count && n < max; ++i) {
        Entity e; e.a = q[5 + i * 2]; e.b = q[6 + i * 2];
        if (!e.valid() || e == self || !ENTITY::DOES_ENTITY_EXIST(e) || !ENTITY::IS_ENTITY_A_PED(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), at) > r) continue;
        if (modelKey(e) != key) continue;
        out[n++] = e;
    }
    return n;
}
// start a VISE create for this job instead; false: not available
bool viseSpawnBegin(VhsJob& j) {
    viseCreateNames();
    if (!(j.veh ? g_nVCreateVeh : g_nVCreatePed)) return false;
    j.vise = true; j.vstage = 0; j.pinned = true; j.frames = 0; j.nBefore = 0;
    j.vUntil = nowMs() + 10000;
    return true;
}
void viseSpawnStep(VhsJob& j) {
    uint64_t now = nowMs();
    Vector3 at = v3(j.x, j.y, j.z);
    if (j.vstage == 0) {
        if (j.veh) {
            if (g_nReqModel && g_nModelLoaded) {
                vh::invoke<void>(g_nReqModel, j.key);
                if (!vh::invoke<bool>(g_nModelLoaded, j.key)) {
                    if (now > j.vUntil) vhsReply(j, false, Entity{}, "spawn (VISE): the model didn't load");
                    return;
                }
            }
            int r = vh::invoke<int>(g_nVCreateVeh, j.key, at, j.h);
            if (r == 0) { if (now > j.vUntil) vhsReply(j, false, Entity{}, "spawn (VISE): the vehicle queue stayed busy"); return; }
            if (r < 0) { vhsReply(j, false, Entity{}, "spawn (VISE): the game refused it"); return; }
        } else {
            j.nBefore = pedsOfModelAt(j.key, at, 4.f, j.before, 8);
            int r = vh::invoke<int>(g_nVCreatePed, j.key, at, j.h);
            if (r != 1) { vhsReply(j, false, Entity{}, "spawn (VISE): VISE::_CREATE_PED didn't take it"); return; }
        }
        j.vstage = 1; j.vUntil = now + 8000;
        return;
    }
    Entity out;
    if (j.veh) {
        if (nativeOk(N_CLOSEST_VEH)) out = VEHICLE::GET_CLOSEST_VEHICLE(at, 6.f, j.key, 70);
        if (out.valid() && (!ENTITY::DOES_ENTITY_EXIST(out) || (nativeOk(N_ENTITY_MODEL) && modelKey(out) != j.key))) out = Entity{};
    } else {
        Entity got[8];
        int n = pedsOfModelAt(j.key, at, 4.f, got, 8);
        for (int i = 0; i < n && !out.valid(); ++i) {
            bool old = false;
            for (int k = 0; k < j.nBefore; ++k) if (j.before[k] == got[i]) old = true;
            if (!old) out = got[i];
        }
    }
    if (!out.valid()) {
        if (now > j.vUntil) {
            if (j.veh && g_nModelGone) vh::invoke<void>(g_nModelGone, j.key);
            vhsReply(j, false, Entity{}, "spawn (VISE): it didn't show up at the point");
        }
        return;
    }
    if (!j.veh) {
        markOurs(out); ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
        ENTITY::SET_ENTITY_VISIBLE(out, TRUE); ENTITY::RESET_ENTITY_ALPHA(out);
        g_reshow = out; g_reshowUntil = nowMs() + 3000;
    } else {
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
        if (g_nModelGone) vh::invoke<void>(g_nModelGone, j.key);
    }
    settleSpawned(out, j.veh);
    vhsReply(j, true, out, "");
}
void vhsFail(VhsJob& j, const char* why) {
    if (viseSpawnBegin(j)) { vnLog("ViceNet: own spawn path can't run here; using VISE's create native"); return; }
    vhsReply(j, false, Entity{}, why);
}

// start one spawn: the create native now, the task pinned; vhsStep finishes it frames later
void vhsStart(VhsJob& j) {
    if (!vhsGameBase()) { vhsFail(j, "spawn: the game image wasn't found"); return; }
    if (getGameVersion() != kVhsBuild) { vhsFail(j, "spawn: only build 1.0.2.1 is known"); return; }
    uint32_t token = vhsTokenFor(j.veh ? kVhsVehTask : kVhsPedTask);
    if (!token) { vhsFail(j, "spawn: no script program on VISE's tick to create it from"); return; }
    uint64_t cells[14] = {};
    float pos[4] = {j.x, j.y, j.z, 0};
    if (j.veh) {
        cells[0] = j.key; cells[3] = 0xFFFFFFFF00000000ull;
        __builtin_memcpy(&cells[4], pos, 12);
        __builtin_memcpy(&cells[6], &j.h, 4);
        cells[7] = 0x10100; cells[10] = 0xBF80000000000000ull; cells[13] = token;
    } else {
        cells[0] = j.key; __builtin_memcpy(&cells[1], pos, 16); __builtin_memcpy(&cells[3], &j.h, 4);
        cells[4] = 1; cells[6] = 1; cells[9] = uint32_t(-15793149); cells[10] = 1; cells[13] = token;
        if (j.hasOutfit) {  // (2.0.67) the outfit key: bytes 0-7 in cell 8, bytes 8-11 in cell 9 (empty = a random look)
            uint64_t lo = 0; uint32_t hi = 0;
            __builtin_memcpy(&lo, j.outfit, 8); __builtin_memcpy(&hi, j.outfit + 8, 4);
            cells[8] = lo; cells[9] = hi;
        }
    }
    nativeInit(j.veh ? kVhsCreateVeh : kVhsCreatePed);
    for (uint64_t c : cells) nativePush64(c);
    uint64_t task = nativeCall()[0];
    for (int i = 0; i < 4; ++i) j.holder[i] = 0;
    if (!task || !readable(task, 0x40) || vhsEngine(kVhsPinRva, j.holder, reinterpret_cast<void*>(task)) || !uint32_t(j.holder[0])) {
        vhsReply(j, false, Entity{}, "spawn: the create native gave no task to hold");  // no VISE retry: it may still come
        return;
    }
    j.pinned = true; j.frames = 0;
}

// (2.0.6) a spawn away from the player can hang in the air: the world's collision isn't loaded there yet, so it
// has nothing to land on. It's told to load collision around itself and to fall (not frozen, dynamic); a car
// is set on its wheels once the ground is there (settleTick).
constexpr uint64_t N_LOAD_COLL = 0x12B7F8D164611CE5ull, N_VEH_ON_GROUND = 0xFE1F80AD8D9CCCDAull, N_COLL_LOADED = 0xAD4630A3414E9FF6ull;
struct Settle { Entity e; bool veh; uint64_t until; };
Settle g_settle[8];
void settleSpawned(const Entity& e, bool veh) {
    if (!e.valid() || !ENTITY::DOES_ENTITY_EXIST(e)) return;
    if (nativeOk(N_LOAD_COLL)) ENTITY::SET_ENTITY_LOAD_COLLISION_FLAG(e, TRUE);
    ENTITY::FREEZE_ENTITY_POSITION(e, FALSE);
    ENTITY::SET_ENTITY_DYNAMIC(e, TRUE);
    for (auto& x : g_settle) if (!x.until) { x.e = e; x.veh = veh; x.until = nowMs() + 8000; return; }
}
void settleTick() {
    uint64_t now = nowMs();
    for (auto& x : g_settle) {
        if (!x.until) continue;
        if (now > x.until || !ENTITY::DOES_ENTITY_EXIST(x.e)) { x.until = 0; continue; }
        if (nativeOk(N_COLL_LOADED) && !ENTITY::HAS_COLLISION_LOADED_AROUND_ENTITY(x.e)) continue;
        if (x.veh && nativeOk(N_VEH_ON_GROUND)) VEHICLE::SET_VEHICLE_ON_GROUND_PROPERLY(x.e, FALSE, 0, FALSE);
        ENTITY::FREEZE_ENTITY_POSITION(x.e, FALSE);
        x.until = 0;
    }
}

void vhsStep() {
    for (auto& j : g_vhsJobs) {
        if (!j.active || j.viaVH) continue;  // ViceHook's own fiber does those
        if (j.vise) { viseSpawnStep(j); continue; }
        if (!j.pinned) { vhsStart(j); continue; }
        uint64_t at = vhsResolve(uint32_t(j.holder[0]));
        if (at && readable(at, 64)) {
            const uint64_t* q = reinterpret_cast<const uint64_t*>(at);
            if (((q[2] >> 16) & 0xFF) == 5) {
                vhsEngine(kVhsUnpinRva, j.holder, nullptr);  // released only once done (ViceHook: early release corrupts the heap)
                j.pinned = false;
                if (q[4]) { vhsReply(j, false, Entity{}, "spawn: the game refused it"); continue; }
                Entity out; out.a = q[5]; out.b = q[6];
                if (!out.valid()) { vhsReply(j, false, Entity{}, "spawn: no entity in the task"); continue; }
                if (!j.veh) {
                    markOurs(out); ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
                    ENTITY::SET_ENTITY_VISIBLE(out, TRUE); ENTITY::RESET_ENTITY_ALPHA(out);
                    g_reshow = out; g_reshowUntil = nowMs() + 3000;
                } else {
                    ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
                }
                settleSpawned(out, j.veh);
                vhsReply(j, true, out, "");
                continue;
            }
        }
        if (++j.frames > 300) { j.pinned = false; vhsReply(j, false, Entity{}, "spawn: not done after 300 frames"); }  // stays pinned (ViceHook does the same)
    }
}

// (2.1.3) Giving someone a real weapon. No plain native puts one gun into a ped's loadout in this build: it's
// the game's give-item task, VI_GIVE_ITEM_TO_PED_ASYNC (0xF6B90B9A3B4F8493, 10 cells), made with the calling
// script program's vehicle-task token, pinned until it's done - the same create-task machinery as spawning
// above. Cell layout and fit values as documented in VISE's vise-menu (plugins/vise-menu/src/scarlett_runtime,
// MIT; credited there to ACDevkit/Kerosene): {ped, 0, 0, item, count | 0xFFFFFFFF<<32, 0xE4DF46D5<<32, fit, 0,
// token}; fit 1 | 2<<32 = swap out (a weapon it replaces is removed, not dropped). The task is polled like a
// spawn (status byte 5 = done, above 5 = refused). Replies {"t":"givewpn","id":p,"hash":h,"ok":..,"why":..}.
constexpr uint64_t kGiveItemNative = 0xF6B90B9A3B4F8493ull;
struct GiveJob { Entity p; uint32_t hash; uint8_t store; bool active, pinned; uint64_t holder[4]; int frames, tries; uint64_t retryAt; };
GiveJob g_giveJobs[4];
void giveReply(GiveJob& j, bool ok, const char* why) {
    if (j.store) { j.active = false; gunTakeDone(ok ? "" : why); return; }  // for the player: gunTake watches their inventory
    if (ok) { rememberGun(j.p, j.hash); lentNote(j.p, j.hash, true); }
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("givewpn"); o.key("id"); o.id(j.p); o.ki("hash", int64_t(j.hash)); o.kb("ok", ok);
    o.key("why"); o.str(why); o.ch('}');
    sendLine();
    j.active = false;
}
// store: for the player, from an NPC (gunparts.h). 1: into the inventory, 2: carried in hand
void giveQueue(const Entity& p, uint32_t hash, uint8_t store = 0) {
    for (auto& j : g_giveJobs) if (j.active && j.p == p && j.hash == hash) return;  // already on its way
    for (auto& j : g_giveJobs) {
        if (j.active) continue;
        j = GiveJob{}; j.p = p; j.hash = hash; j.store = store; j.active = true;
        return;
    }
    GiveJob t{}; t.p = p; t.hash = hash; t.store = store; giveReply(t, false, "four hand-overs already under way");
}
// A vise-menu built with the vise_menu_local_give_item export (a local patch; not in upstream vise-menu) does the
// same give on its own script tick, and falls back to the inventory's weapon transaction when there's no task
// token. When it's loaded it's used first; otherwise ViceNet's own give task below.
typedef int32_t (*ViseMenuGiveFn)(uint64_t, uint64_t, uint32_t, int32_t);
ViseMenuGiveFn g_vmGive; bool g_vmGiveLooked;
ViseMenuGiveFn viseMenuGive() {
    if (!g_vmGiveLooked) {
        g_vmGiveLooked = true;
        if (HMODULE m = GetModuleHandleA("vise-menu.asi")) g_vmGive = reinterpret_cast<ViseMenuGiveFn>(GetProcAddress(m, "vise_menu_local_give_item"));
        logLine(g_vmGive ? "ViceNet: giving weapons through vise-menu's vise_menu_local_give_item" : "ViceNet: giving weapons with ViceNet's own give-item task (no vise-menu give export)");
    }
    return g_vmGive;
}
void giveStart(GiveJob& j, uint64_t now) {
    if (now < j.retryAt) return;
    if (!ENTITY::DOES_ENTITY_EXIST(j.p) || PED::IS_PED_DEAD_OR_DYING(j.p, TRUE)) { giveReply(j, false, "they're gone or dead"); return; }
    if (!j.store && nativeOk(N_HAS_WEAPON) && vh::invoke<bool>(N_HAS_WEAPON, j.p, j.hash, 0, FALSE)) { giveReply(j, true, "already had it"); return; }
    if (ViseMenuGiveFn vg = j.store ? nullptr : viseMenuGive()) {
        if (vg(j.p.a, j.p.b, j.hash, 1) == 1) { giveReply(j, true, "queued in vise-menu"); return; }
    }
    if (!vhsGameBase()) { giveReply(j, false, "the game image wasn't found"); return; }
    if (getGameVersion() != kVhsBuild) { giveReply(j, false, "only build 1.0.2.1 is known"); return; }
    uint32_t token = vhsTokenFor(kVhsVehTask);
    if (!token) {  // no script program on VISE's tick right now: tried again for ~4 s (vise-menu does the same)
        if (++j.tries > 16) { giveReply(j, false, "no script program on VISE's tick to make the give task from"); return; }
        j.retryAt = now + 250; return;
    }
    uint64_t cells[10] = {j.p.a, j.p.b, 0, 0, uint64_t(j.hash), 1ull | (0xFFFFFFFFull << 32), 0xE4DF46D5ull << 32,
                          j.store == 1 ? 2ull : j.store ? 0ull : 1ull | (2ull << 32), 0, uint64_t(token)};  // 2: stored; 0: carried, if there's room. Neither swaps a gun out
    nativeInit(kGiveItemNative);
    for (uint64_t c : cells) nativePush64(c);
    uint64_t task = nativeCall()[0];
    for (int i = 0; i < 4; ++i) j.holder[i] = 0;
    if (!task || !readable(task, 0x40)) { giveReply(j, false, "the give-item native gave no task"); return; }
    if (vhsEngine(kVhsPinRva, j.holder, reinterpret_cast<void*>(task))) { giveReply(j, false, "the give task couldn't be held"); return; }
    if (!uint32_t(j.holder[0])) { giveReply(j, true, "given (no task to wait on)"); return; }
    j.pinned = true; j.frames = 0;
}
void giveStep() {
    uint64_t now = nowMs();
    gunPartsStep();
    for (auto& j : g_giveJobs) {
        if (!j.active) continue;
        if (!j.pinned) { giveStart(j, now); continue; }
        uint64_t at = vhsResolve(uint32_t(j.holder[0]));
        if (at && readable(at, 64)) {
            uint32_t st = uint32_t((reinterpret_cast<const uint64_t*>(at)[2] >> 16) & 0xFF);
            if (st >= 5) {
                vhsEngine(kVhsUnpinRva, j.holder, nullptr);  // released only once done
                j.pinned = false;
                giveReply(j, st == 5, st == 5 ? "" : "the game refused it");
                continue;
            }
        }
        if (++j.frames > 300) { j.pinned = false; giveReply(j, false, "not done after 300 frames"); }  // stays pinned, like a spawn
    }
}

// (2.1.74) Clothes: what a ped wears, and dressing them, with the game's own outfit collections (VISE's
// outfits-and-peds-tasks-1.0.2.1.md, called in the game there; layouts only, no code copied):
//   - list: _COPY_PED_OUTFIT_TO_COLLECTION into a fresh collection, _GET_ELEMENTS_OF_OUTFIT(collection, out, 1)
//     (flag 1 keeps the managed kits: body, head, hands, hair, body shape). The out argument is a 24-byte value
//     (a 32-byte buffer here; a smaller one was overrun and crashed the game there); its first 8 bytes point at a
//     script array: count at +0x08, items from +0x28, 8 bytes each (kit in the low 32 bits, state in the high
//     32). Read in the same tick (the array is reclaimed at the next wait), then the collection is released.
//   - dress: the whole new list (the managed kits included: a clothes-only list replaced the whole ped, body and
//     all) inserted into a new collection, _FETCH_OUTFIT_COLLECTION_KITS_ASYNC, held until done, then
//     _ADD_INVENTORY_ITEM_TO_PED(ped, collection, 0, token), held until done, then the collection is released.
//     Both are async tasks made with the calling script program's OUTFIT task type token (0xAF22FD63D109E336;
//     the ped token there crashed the game) and pinned like a spawn.
// CLOTHLS <req> <ped>  -> {"t":"clothls","req","id","ok","items":["<16 hex>",...],"clothes":[...]} (clothes: 2.1.79,
//   the same list with flag 0: clothing only)
// CLOTHSET <req> <ped> <add: 16-hex items, comma-separated | -> <remove: 8-hex kits, comma-separated | -> [all]
//   -> {"t":"clothset","req","id","ok","why","n"}; "all" as the 5th field: every item that isn't a managed kit
//   goes too (ViceNet.exe can't tell those apart here, so it lists the ones to remove itself; "all" is unused).
constexpr uint64_t N_OC_REQ = 0xF3C87E2F9F2FF6B1ull, N_OC_REL = 0x8D7FC24751107432ull, N_OC_INS = 0x702229C7017811F7ull,
                   N_OC_LIST = 0x279EBA5C6B88DD2Full, N_OC_COPY = 0xB50C7619AE6B8700ull, N_OC_FETCH = 0x7CB2C44217AD78A0ull,
                   N_OC_ADD = 0xCB938A84ADA7AA53ull,
                   // (2.1.88) _COPY_PED_BASE_OUTFIT_TO_COLLECTION: the look the ped was made with. Called the way
                   // _COPY_PED_OUTFIT_TO_COLLECTION is (ped, collection -> bool): the two natives end in the same
                   // game function (VISE's native index); its arguments aren't documented anywhere else.
                   N_OC_BASE = 0x01905CE10F8F2159ull;
constexpr uint64_t kOutfitTask = 0xAF22FD63D109E336ull;
bool ocValid(uint32_t c) { return c != 0 && (c & 0xFFFF) != 0xFFFF; }
uint32_t ocReq() { if (!nativeOk(N_OC_REQ)) return 0xFFFF; nativeInit(N_OC_REQ); return uint32_t(nativeCall()[0]); }
void ocRel(uint32_t c) { if (!ocValid(c) || !nativeOk(N_OC_REL)) return; nativeInit(N_OC_REL); nativePush64(c); nativeCall(); }
bool ocIns(uint32_t c, uint64_t item) { nativeInit(N_OC_INS); nativePush64(c); nativePush64(item); return (nativeCall()[0] & 0xFF) != 0; }
int ocList(uint32_t c, uint64_t* out, int max, uint64_t flags = 1) {
    if (!nativeOk(N_OC_LIST)) return -1;
    alignas(16) uint64_t buf[4] = {};
    nativeInit(N_OC_LIST); nativePush64(c); nativePush64(uint64_t(buf)); nativePush64(flags);
    if ((nativeCall()[0] & 0xFF) == 0) return 0;
    uint64_t arr = buf[0];
    if (!arr || !readable(arr, 0x28)) return -1;
    uint32_t n = *reinterpret_cast<const uint32_t*>(arr + 0x08);
    if (n > 256 || (n && !readable(arr + 0x28, size_t(n) * 8))) return -1;
    int k = 0;
    for (uint32_t i = 0; i < n && k < max; ++i) {
        uint64_t it = *reinterpret_cast<const uint64_t*>(arr + 0x28 + i * 8ull);
        if (uint32_t(it)) out[k++] = it;
    }
    return k;
}
// everything the ped has on (managed kits included); -1: can't be read here. clothes/nClothes (2.1.79): the same
// collection listed again with flag 0, which leaves the managed kits (body, head, hands, hair, body shape) out:
// the game's own word on which items are clothing. Copied out before the next list call (each list gets its own
// array, reclaimed at the next wait).
int pedOutfitItems(const Entity& p, uint64_t* out, int max, uint64_t* clothes = nullptr, int* nClothes = nullptr, int maxClothes = 0) {
    if (nClothes) *nClothes = -1;
    if (!nativeOk(N_OC_COPY) || !ENTITY::DOES_ENTITY_EXIST(p)) return -1;
    uint32_t c = ocReq();
    if (!ocValid(c)) return -1;
    nativeInit(N_OC_COPY); nativePush64(p.a); nativePush64(p.b); nativePush64(c);
    bool ok = (nativeCall()[0] & 0xFF) != 0;
    int n = ok ? ocList(c, out, max) : -1;
    if (ok && n >= 0 && clothes && nClothes) *nClothes = ocList(c, clothes, maxClothes, 0);  // 0: no clothing on at all
    ocRel(c);
    return n;
}
struct ClothJob { char req[24]; Entity p; uint64_t add[48]; int nAdd; uint32_t rm[128]; int nRm; int stage; uint32_t coll; uint64_t holder[4]; int frames, n; bool active;
                 bool base, first; uint32_t bad[16]; int nBad, nBase; };  // (2.1.88) base: start from the look they were made with; bad: items the outfit wouldn't take
ClothJob g_cloth[3];
void clothReply(ClothJob& j, bool ok, const char* why) {
    ocRel(j.coll); j.coll = 0xFFFF;  // (callers set it to 0xFFFF first when a task may still be using it)
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("clothset"); o.key("req"); o.str(j.req); o.key("id"); o.id(j.p); o.kb("ok", ok); o.ki("n", j.n);
    o.ki("nbase", j.nBase);
    o.key("bad"); o.ch('[');
    for (int i = 0; i < j.nBad; ++i) { if (i) o.ch(','); o.ch('"'); o.hex(j.bad[i], 8); o.ch('"'); }
    o.ch(']');
    o.key("why"); o.str(why); o.ch('}');
    sendLine();
    j.active = false;
}
bool clothTask(ClothJob& j, uint64_t task) {
    for (int i = 0; i < 4; ++i) j.holder[i] = 0;
    if (!task || !readable(task, 0x40)) return false;
    if (vhsEngine(kVhsPinRva, j.holder, reinterpret_cast<void*>(task)) || !uint32_t(j.holder[0])) return false;
    j.frames = 0;
    return true;
}
// 0 not done yet, 1 done, -1 refused
int clothTaskState(ClothJob& j) {
    uint64_t at = vhsResolve(uint32_t(j.holder[0]));
    if (!at || !readable(at, 64)) return 0;
    const uint64_t* q = reinterpret_cast<const uint64_t*>(at);
    uint32_t st = uint32_t((q[2] >> 16) & 0xFF);
    if (st < 5) return 0;
    vhsEngine(kVhsUnpinRva, j.holder, nullptr);  // released only once done
    j.holder[0] = 0;
    return (st == 5 && q[4] == 0) ? 1 : -1;
}
void clothStep() {
    for (auto& j : g_cloth) {
        if (!j.active) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(j.p) || PED::IS_PED_DEAD_OR_DYING(j.p, TRUE)) { clothReply(j, false, "they're gone"); continue; }
        if (j.stage == 0) {
            if (!vhsGameBase() || getGameVersion() != kVhsBuild) { clothReply(j, false, "only game build 1.0.2.1 is known"); continue; }
            if (!nativeOk(N_OC_FETCH) || !nativeOk(N_OC_ADD) || !nativeOk(N_OC_INS)) { clothReply(j, false, "the game's outfit natives aren't there"); continue; }
            uint32_t token = vhsTokenFor(kOutfitTask);
            if (!token) { if (++j.frames > 240) clothReply(j, false, "no script program on VISE's tick to dress them from"); continue; }
            if (j.base) {
                // (2.1.88) the look they were made with (their own hair and face in it, put there by the game, not
                // item by item), with the clothes ViceNet.exe lists put in on top
                if (!nativeOk(N_OC_BASE)) { clothReply(j, false, "the game's base-look native isn't there"); continue; }
                j.coll = ocReq();
                if (!ocValid(j.coll)) { clothReply(j, false, "no outfit collection free"); continue; }
                nativeInit(N_OC_BASE); nativePush64(j.p.a); nativePush64(j.p.b); nativePush64(j.coll);
                if ((nativeCall()[0] & 0xFF) == 0) { clothReply(j, false, "the look they were made with couldn't be read"); continue; }
                uint64_t bl[160];
                int nb = ocList(j.coll, bl, 160);
                j.nBase = nb < 0 ? 0 : nb;
                if (j.nBase <= 0) { clothReply(j, false, "the look they were made with is empty"); continue; }
                int ins = j.nBase;
                for (int a = 0; a < j.nAdd; ++a) {
                    if (ocIns(j.coll, j.add[a])) ++ins;
                    else if (j.nBad < 16) j.bad[j.nBad++] = uint32_t(j.add[a]);
                }
                j.n = ins;
                nativeInit(N_OC_FETCH); nativePush64(j.coll); nativePush64(0); nativePush64(token);
                if (!clothTask(j, nativeCall()[0])) { clothReply(j, false, "the outfit couldn't be loaded (no task)"); continue; }
                j.stage = 1;
                continue;
            }
            uint64_t cur[160], curCloth[160]; int nCloth = -1;
            int n = pedOutfitItems(j.p, cur, 160, curCloth, &nCloth, 160);
            if (n <= 0) { clothReply(j, false, "what they wear couldn't be read"); continue; }
            int nOldCloth = 0;
            uint64_t keepBody[160]; int n2keep = 0;  // (2.2.27) their body as it goes into the rebuilt outfit
            auto isCloth = [&](uint64_t it) { for (int c = 0; c < nCloth; ++c) if (uint32_t(curCloth[c]) == uint32_t(it)) return true; return false; };
            // (2.2.27) the change made by the game's own copy of what they wear, so nothing of their body is lost.
            // Some of a person's own items (Kendra's hair) can't be put into an outfit item by item: the game refuses
            // them. Every change rebuilt the whole outfit item by item, so those were dropped: a fresh copy of her
            // came out with her hair and lost it 2-3 s later when her clothes went back on. Now: the new pieces go into
            // the outfit first, then the game copies everything they have on into it (a piece already taken by a new
            // one stays out). Used only when the result checks out: every new piece in, every piece of their body in,
            // nothing that was to come off. Otherwise the old way, with a guard (below).
            if (n > 0 && nCloth >= 0 && nativeOk(N_OC_COPY)) {
                uint32_t mcol = ocReq();
                if (ocValid(mcol)) {
                    bool insOk[48] = {}; int addIn = 0;
                    uint32_t mBad[16]; int nmBad = 0;
                    for (int a = 0; a < j.nAdd; ++a) { if (ocIns(mcol, j.add[a])) { insOk[a] = true; ++addIn; } else if (nmBad < 16) mBad[nmBad++] = uint32_t(j.add[a]); }
                    nativeInit(N_OC_COPY); nativePush64(j.p.a); nativePush64(j.p.b); nativePush64(mcol);
                    bool cop = (nativeCall()[0] & 0xFF) != 0;
                    uint64_t L[208]; int nL = cop ? ocList(mcol, L, 208) : -1;
                    auto inL = [&](uint32_t kit) { for (int i = 0; i < nL; ++i) if (uint32_t(L[i]) == kit) return true; return false; };
                    bool good = cop && nL > 0 && (addIn > 0 || j.nAdd == 0);
                    for (int a = 0; a < j.nAdd && good; ++a) if (insOk[a] && !inL(uint32_t(j.add[a]))) good = false;
                    for (int r = 0; r < j.nRm && good; ++r) if (inL(j.rm[r])) good = false;
                    for (int i = 0; i < n && good; ++i) {
                        bool cloth = isCloth(cur[i]), gone = false;
                        for (int r = 0; r < j.nRm && !gone; ++r) if (uint32_t(cur[i]) == j.rm[r]) gone = true;
                        if (!cloth && !gone && !inL(uint32_t(cur[i]))) good = false;  // a piece of their body would be lost
                    }
                    if (good) {
                        j.coll = mcol; j.n = nL;
                        for (int b = 0; b < nmBad && j.nBad < 16; ++b) j.bad[j.nBad++] = mBad[b];
                        nativeInit(N_OC_FETCH); nativePush64(j.coll); nativePush64(0); nativePush64(token);
                        if (!clothTask(j, nativeCall()[0])) { clothReply(j, false, "the outfit couldn't be loaded (no task)"); continue; }
                        j.stage = 1;
                        continue;
                    }
                    ocRel(mcol);
                }
            }
            uint64_t fin[208]; int nf = 0;
            // (2.2.26) a change (not "first"): their body (everything on them that isn't clothing: face, hair, skin,
            // in the game's own word) goes in first, then the new pieces, then the clothing they had on. The game
            // refuses an item when something already in the outfit takes its place: the new pieces went in after
            // the old clothing, so a new top lost to the old top ("the game's outfit wouldn't take 7 items") and
            // sometimes their hair lost to a new piece. Now an old piece in the way is the one left out (that's the
            // change), and a new piece that won't sit with their hair is left out instead of the hair.
            if (!j.first && nCloth >= 0) {
                uint64_t body[160], oldc[160]; int nb2 = 0, no2 = 0;
                for (int i = 0; i < n; ++i) {
                    bool drop = false;
                    for (int r = 0; r < j.nRm && !drop; ++r) if (uint32_t(cur[i]) == j.rm[r]) drop = true;
                    for (int a = 0; a < j.nAdd && !drop; ++a) if (uint32_t(cur[i]) == uint32_t(j.add[a])) drop = true;
                    if (drop) continue;
                    if (isCloth(cur[i])) oldc[no2++] = cur[i]; else body[nb2++] = cur[i];
                }
                for (int i = 0; i < nb2 && nf < 208; ++i) fin[nf++] = body[i];
                for (int i = 0; i < nb2 && n2keep < 160; ++i) keepBody[n2keep++] = body[i];
                for (int a = 0; a < j.nAdd && nf < 208; ++a) fin[nf++] = j.add[a];
                for (int i = 0; i < no2 && nf < 208; ++i) fin[nf++] = oldc[i];
                nOldCloth = no2;
                n = 0;  // the list is built: skip the old ordering below
            }
            // (2.2.4) first: their own body (the add list) goes in before anything they have on. The game refuses an
            // item when something already in the outfit takes its place, and their face went in last, so it lost to
            // whatever clothing sat in its slot every time ("the game's outfit wouldn't take" their own face kits).
            // Now a piece of clothing that clashes is the one left out (reported back as bad).
            if (j.first) for (int a = 0; a < j.nAdd && nf < 208; ++a) fin[nf++] = j.add[a];
            for (int i = 0; i < n; ++i) {  // (n is 0 when the list above was built)
                bool drop = false;
                for (int r = 0; r < j.nRm && !drop; ++r) if (uint32_t(cur[i]) == j.rm[r]) drop = true;
                for (int a = 0; a < j.nAdd && !drop; ++a) if (uint32_t(cur[i]) == uint32_t(j.add[a])) drop = true;  // put on again below
                if (!drop && nf < 208) fin[nf++] = cur[i];
            }
            if (!j.first && nOldCloth == 0 && nCloth < 0) for (int a = 0; a < j.nAdd && nf < 208; ++a) fin[nf++] = j.add[a];
            j.coll = ocReq();
            if (!ocValid(j.coll)) { clothReply(j, false, "no outfit collection free"); continue; }
            int ins = 0, ownIn = 0;
            for (int i = 0; i < nf; ++i) {
                if (ocIns(j.coll, fin[i])) { ++ins; if (j.first && i < j.nAdd) ++ownIn; }
                else if (i >= nf - nOldCloth) {}  // (2.2.26) an old piece the new one replaced: that's the change
                else if (j.nBad < 16) j.bad[j.nBad++] = uint32_t(fin[i]);  // (2.1.88) reported back
            }
            j.n = ins;
            if (!ins) { clothReply(j, false, "nothing could be put in the outfit"); continue; }
            // (2.2.27) never a piece of their body lost: one the game refuses to put back into an outfit (hair, part of
            // the face) means the change isn't made at all (they keep what they have on, hair and all)
            if (nCloth >= 0) {
                bool lose = false;
                for (int b = 0; b < j.nBad && !lose; ++b)
                    for (int i = 0; i < n2keep && !lose; ++i) if (uint32_t(keepBody[i]) == j.bad[b]) lose = true;
                if (lose) { ocRel(j.coll); j.coll = 0xFFFF; clothReply(j, false, "the game won't rebuild their hair or face in a new outfit: nothing was changed"); continue; }
            }
            // (2.2.4) never made worse: when hardly any of their own body would go in, nothing is changed
            if (j.first && ownIn * 2 < j.nAdd) { clothReply(j, false, "their own body wouldn't go in; nothing was changed"); continue; }
            nativeInit(N_OC_FETCH); nativePush64(j.coll); nativePush64(0); nativePush64(token);
            if (!clothTask(j, nativeCall()[0])) { clothReply(j, false, "the outfit couldn't be loaded (no task)"); continue; }
            j.stage = 1;
            continue;
        }
        if (j.stage == 1 || j.stage == 2) {
            int r = clothTaskState(j);
            if (r == 0) {
                if (++j.frames > 600) {  // the task stays pinned, and its collection is kept (it may still use it)
                    const char* why = j.stage == 1 ? "the outfit didn't load in time" : "dressing didn't finish in time";
                    j.coll = 0xFFFF; clothReply(j, false, why);
                }
                continue;
            }
            if (r < 0) { const char* why = j.stage == 1 ? "the game wouldn't load that outfit" : "the game refused to dress them"; ocRel(j.coll); j.coll = 0xFFFF; clothReply(j, false, why); continue; }
            if (j.stage == 2) { clothReply(j, true, ""); continue; }
            uint32_t token = vhsTokenFor(kOutfitTask);
            if (!token) { clothReply(j, false, "no script program on VISE's tick to dress them from"); continue; }
            nativeInit(N_OC_ADD); nativePush64(j.p.a); nativePush64(j.p.b); nativePush64(j.coll); nativePush64(0); nativePush64(token);
            if (!clothTask(j, nativeCall()[0])) { clothReply(j, false, "they couldn't be dressed (no task)"); continue; }
            j.stage = 2;
        }
    }
}
uint64_t parseHex64(const char* t, const char** end) {
    uint64_t v = 0; int d = 0;
    if (t[0] == '0' && (t[1] == 'x' || t[1] == 'X')) t += 2;
    for (; *t; ++t, ++d) {
        char c = *t; int x;
        if (c >= '0' && c <= '9') x = c - '0'; else if (c >= 'a' && c <= 'f') x = c - 'a' + 10; else if (c >= 'A' && c <= 'F') x = c - 'A' + 10; else break;
        if (d >= 16) break;
        v = (v << 4) | uint64_t(x);
    }
    if (end) *end = t;
    return v;
}
void clothListCmd(const char* req, const Entity& p) {
    uint64_t items[160], clothes[160];
    int nc = -1;
    int n = (p.valid() && ENTITY::IS_ENTITY_A_PED(p)) ? pedOutfitItems(p, items, 160, clothes, &nc, 160) : -1;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("clothls"); o.key("req"); o.str(req); o.key("id"); o.id(p); o.kb("ok", n >= 0);
    o.key("items"); o.ch('[');
    for (int i = 0; i < n; ++i) { if (i) o.ch(','); o.ch('"'); o.hex(items[i], 16); o.ch('"'); }
    o.ch(']');
    // (2.1.79) the clothing among them, by the game's own filter (absent when it couldn't be listed)
    if (nc >= 0) {
        o.key("clothes"); o.ch('[');
        for (int i = 0; i < nc; ++i) { if (i) o.ch(','); o.ch('"'); o.hex(clothes[i], 16); o.ch('"'); }
        o.ch(']');
    }
    o.ch('}');
    sendLine();
}
// (2.2.39) PED::IS_META_PED_USING_COMPONENT (0xB9548C32BD16DC09: in build 1.0.2.1's native table, a ped and a
// 32-bit hash, answers a bool). What the hash is (a slot, an item) isn't documented: the exe asks with both and
// keeps whichever matches what the ped is known to wear. -1: the call faulted.
static int metaUsing(Entity p, uint32_t h) {
    __try { return _UNNAMED::_0xB9548C32BD16DC09(p, (int)h) ? 1 : 0; } __except (1) { return -1; }
}
void metaUseCmd(const char* req, const Entity& p, const char* list) {
    Out& o = g_out; o.reset();
    bool ok = p.valid() && ENTITY::DOES_ENTITY_EXIST(p) && ENTITY::IS_ENTITY_A_PED(p);
    o.ch('{'); o.key("t"); o.str("metause"); o.key("req"); o.str(req); o.kb("ok", ok); o.key("r"); o.ch('[');
    int n = 0;
    for (const char* t = list; ok && t && *t && n < 64;) {
        uint32_t h = 0; int k = 0;
        while (*t && *t != ',' && k < 16) {
            char c = *t++; ++k;
            h = (h << 4) | (uint32_t)(c >= '0' && c <= '9' ? c - '0' : c >= 'a' && c <= 'f' ? c - 'a' + 10 : c >= 'A' && c <= 'F' ? c - 'A' + 10 : 0);
        }
        while (*t && *t != ',') ++t;
        if (*t == ',') ++t;
        if (n++) o.ch(',');
        o.i64(metaUsing(p, h));
    }
    o.ch(']'); o.ch('}');
    sendLine();
}
void clothSetCmd(const char* req, const Entity& p, const char* add, const char* rm) {
    ClothJob* j = nullptr;
    for (auto& x : g_cloth) if (!x.active) { j = &x; break; }
    ClothJob tmp{};
    if (!j) { j = &tmp; }
    *j = ClothJob{};
    for (int i = 0; req[i] && i < 23; ++i) j->req[i] = req[i];
    j->p = p; j->coll = 0xFFFF;
    if (j == &tmp) { clothReply(*j, false, "three outfit changes already under way"); return; }
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || !ENTITY::IS_ENTITY_A_PED(p)) { clothReply(*j, false, "no such person"); return; }
    if (add && add[0] == 'b' && add[1] == 'a' && add[2] == 's' && add[3] == 'e' && add[4] == ':') { j->base = true; add += 5; }
    else if (add && add[0] == 'f' && add[1] == 'i' && add[2] == 'r' && add[3] == 's' && add[4] == 't' && add[5] == ':') { j->first = true; add += 6; }
    for (const char* t = add; t && *t && *t != '-' && j->nAdd < 48;) {
        const char* e; uint64_t v = parseHex64(t, &e);
        if (uint32_t(v)) j->add[j->nAdd++] = (v >> 32) ? v : (v | (0x44E21C90ull << 32));  // the base state when none is given
        if (e == t) break;
        t = (*e == ',') ? e + 1 : e;
        if (!*e) break;
    }
    for (const char* t = rm; t && *t && *t != '-' && j->nRm < 128;) {
        const char* e; uint64_t v = parseHex64(t, &e);
        if (uint32_t(v)) j->rm[j->nRm++] = uint32_t(v);
        if (e == t) break;
        t = (*e == ',') ? e + 1 : e;
        if (!*e) break;
    }
    if (!j->nAdd && !j->nRm && !j->base) { clothReply(*j, false, "nothing to change"); return; }
    j->active = true;
}

void giveWeaponCmd(const Entity& p, uint32_t h) {
    if (!h || !ENTITY::DOES_ENTITY_EXIST(p) || !ENTITY::IS_ENTITY_A_PED(p)) { GiveJob t{}; t.p = p; t.hash = h; giveReply(t, false, "no weapon or no person"); return; }
    giveQueue(p, h);
}

// ViceHook itself in the process: its spawnPed runs inside a ViceHook script fiber
typedef void (*VhScriptMain)();
typedef void (*VhScriptRegister)(HMODULE, VhScriptMain);
typedef void (*VhScriptWait)(DWORD);
typedef BOOL (*VhSpawnVeh)(uint64_t, Vector3, float, Entity*);
VhScriptWait g_vhWait; VhSpawnVeh g_vhSpawnVeh; bool g_vhFiber;
volatile int g_vhJob = -1;  // index into g_vhsJobs for the fiber
void vhsFiberMain() {
    for (;;) {
        int k = g_vhJob;
        if (k >= 0 && k < 6) {
            VhsJob& j = g_vhsJobs[k];
            Entity out; Vector3 at = v3(j.x, j.y, j.z);
            BOOL ok = j.veh ? (g_vhSpawnVeh && g_vhSpawnVeh(j.key, at, j.h, &out)) : (g_spawnPed && g_spawnPed(j.key, at, j.h, &out));
            j.pinned = false;
            scpy(j.why, ok ? "" : "ViceHook's spawn failed (see ViceHook.log)", sizeof(j.why));
            j.holder[0] = ok ? out.a : 0; j.holder[1] = ok ? out.b : 0; j.frames = ok ? 1 : -1;
            g_vhJob = -2;  // done: VISE's tick reports it
        }
        if (g_vhWait) g_vhWait(0);
    }
}
bool vhsUseViceHook() {
    if (g_vhFiber) return true;
    HMODULE vh = GetModuleHandleA("ViceHook.dll");
    if (!vh) return false;
    auto reg = reinterpret_cast<VhScriptRegister>(GetProcAddress(vh, "scriptRegister"));
    g_vhWait = reinterpret_cast<VhScriptWait>(GetProcAddress(vh, "scriptWait"));
    g_spawnPed = reinterpret_cast<SpawnPedFn>(GetProcAddress(vh, "spawnPed"));
    g_vhSpawnVeh = reinterpret_cast<VhSpawnVeh>(GetProcAddress(vh, "spawnVehicle"));
    if (!reg || !g_vhWait || !g_spawnPed) return false;
    reg(g_module, vhsFiberMain);
    g_vhFiber = true;
    vnLog("ViceNet: ViceHook is loaded: spawning goes through ViceHook's own spawnPed/spawnVehicle");
    return true;
}

bool g_ownOutfitSaid;
void vhsQueue(const char* req, bool veh, uint64_t key, Vector3 at, float h, const uint8_t* outfit = nullptr) {
    for (auto& j : g_vhsJobs) {
        if (j.active) continue;
        j = VhsJob{};
        scpy(j.req, req, sizeof(j.req));
        j.veh = veh; j.key = key; j.x = at.x; j.y = at.y; j.z = at.z; j.h = h; j.active = true;
        if (outfit && !veh) { __builtin_memcpy(j.outfit, outfit, 12); j.hasOutfit = true; }
        // (2.1.5) a person with their own outfit key: ViceNet's own create path, which passes the key (cells 8-9).
        // ViceHook's spawnPed takes no outfit, so with ViceHook.dll loaded every respawned companion came back in
        // a random look. ViceHook only when ViceNet's own path can't run here (no script program on VISE's tick).
        // (2.1.11) everyone and every car, not only people with a saved look: ViceNet's own path hands back the
        // new entity from the game's create task. ViceHook's spawner often answered with no entity ("unknown"), so
        // a friend who was really made was never used (BringFriend did nothing) and a car was asked for again and
        // again (three cars). ViceHook only when the own path can't run here.
        bool own = vhsGameBase() && getGameVersion() == kVhsBuild && vhsTokenFor(veh ? kVhsVehTask : kVhsPedTask) != 0;
        if (own) { if (!g_ownOutfitSaid) { g_ownOutfitSaid = true; logLine("ViceNet: people and cars are spawned by ViceNet's own path (ViceHook's spawner only as a fallback)"); } return; }
        if (vhsUseViceHook()) {
            if (g_vhJob == -1) {
                // (2.0.92) the people of that model already standing there: so a new one can be told apart
                if (!veh) j.nBefore = pedsOfModelAt(key, at, 4.f, j.before, 8);
                j.viaVH = true; j.pinned = true; j.frames = 0; g_vhJob = int(&j - g_vhsJobs); return;
            }
            vhsReply(j, false, Entity{}, "spawn: ViceHook is busy with another one");
        }
        return;
    }
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str(veh ? "spawnedveh" : "spawned"); o.key("req"); o.str(req); o.kb("ok", false);
    o.key("id"); o.str(""); o.key("why"); o.str("spawn: too many at once"); o.ch('}');
    sendLine();
}
void vhsPollViceHook() {
    if (g_vhJob != -2) return;
    for (int k = 0; k < 6; ++k) {
        VhsJob& j = g_vhsJobs[k];
        if (!j.active || !j.viaVH || j.frames == 0) continue;
        Entity out; out.a = j.holder[0]; out.b = j.holder[1];
        // (2.0.91) ViceHook answered without the entity (or a failure without a reason) while the car was in fact
        // made: the car of that model standing at the point is the one. Without this ViceNet.exe tried again
        // and two cars stood in each other.
        if (j.veh && !out.valid() && nativeOk(N_CLOSEST_VEH)) {
            Entity c = VEHICLE::GET_CLOSEST_VEHICLE(v3(j.x, j.y, j.z), 6.f, j.key, 70);
            if (c.valid() && ENTITY::DOES_ENTITY_EXIST(c) && (!nativeOk(N_ENTITY_MODEL) || modelKey(c) == j.key)) { out = c; if (j.frames <= 0) j.frames = 1; }
        }
        // (2.0.92) the same for a person: ViceHook said yes but handed back no entity, and ViceNet.exe tried
        // again (and again: a visit retrying every 11 s), each time making one more - the lag spike. A new person
        // of that model at the point (not one who stood there before) is the one.
        if (!j.veh && !out.valid()) {
            Entity got[8];
            int n = pedsOfModelAt(j.key, v3(j.x, j.y, j.z), 8.f, got, 8);
            for (int i = 0; i < n && !out.valid(); ++i) {
                bool old = false;
                for (int b = 0; b < j.nBefore; ++b) if (j.before[b] == got[i]) old = true;
                if (!old) { out = got[i]; if (j.frames <= 0) j.frames = 1; }
            }
        }
        // (2.1) not there yet: the game makes it a few frames later (at startup it can take a while). Looked for
        // again every frame for up to 4 s before it counts as failed (it failed at every startup: no companions)
        if (!out.valid() && j.frames >= 0) {
            uint64_t now = nowMs();
            if (!j.vUntil) j.vUntil = now + 4000;
            if (now < j.vUntil) return;  // g_vhJob stays -2: polled again next frame
        }
        if (j.frames > 0 && out.valid()) {
            if (!j.veh) { markOurs(out); ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE); ENTITY::SET_ENTITY_VISIBLE(out, TRUE); ENTITY::RESET_ENTITY_ALPHA(out); g_reshow = out; g_reshowUntil = nowMs() + 3000; }
            settleSpawned(out, j.veh);
            vhsReply(j, true, out, "");
        } else {
            vhsReply(j, false, Entity{}, j.why);
        }
    }
    g_vhJob = -1;
}

// ---------------------------------------------------------------- native HUD (2.0.20)
// The game's own help text, titled messages and subtitles, called directly at their addresses in build 1.0.2.1
// (the layout VIper documents: github.com/viper-community/viper, viper-layout). The game image is found the
// same way as for spawning (larp / VIctory / Darner all load the same game executable), and every function's
// first bytes are compared with the expected ones before it's ever called: a different build or a patched copy
// turns the feature off (ViceNet then falls back to its overlay). Every call is guarded.
struct NhSite { const char* name; uint32_t rva; uint8_t b[24]; int n; };
const NhSite g_nhSites[] = {
    {"UI_MSG_QUEUE_READ", 0x001268F0u, {0x48, 0x8b, 0x05, 0x31, 0x86, 0x78, 0x07, 0xc3}, 8},
    {"UI_SHOW_TEXT_TIMED", 0x0225CAA0u, {0x41, 0x56, 0x56, 0x57, 0x53, 0x48, 0x81, 0xec, 0xa8, 0x00, 0x00, 0x00, 0xc5, 0xf8, 0x29, 0xb4, 0x24, 0x90, 0x00, 0x00, 0x00, 0x48, 0x8d, 0x5c}, 24},
    {"UI_CLEAR_KIND", 0x0225D2C0u, {0x48, 0x83, 0xec, 0x38, 0x48, 0x8d, 0x44, 0x24, 0x20, 0x48, 0x81, 0xc1, 0x18, 0x14, 0x00, 0x00, 0xc7, 0x00, 0x03, 0x00, 0x00, 0x00, 0x89, 0x50}, 24},
    {"UI_MSG_TITLED_CTOR", 0x0237E6E0u, {0x56, 0x48, 0x83, 0xec, 0x20, 0xba, 0x01, 0x00, 0x00, 0x00, 0x48, 0x89, 0xce, 0xe8, 0x4e, 0xcb, 0x4f, 0x03, 0x48, 0x8d, 0x05, 0xc7, 0xb4, 0xe4}, 24},
    {"UI_MSG_TITLED_PUSH", 0x0225C6F0u, {0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x20, 0x48, 0x89, 0xce, 0xb9, 0x70, 0x00, 0x00, 0x00, 0x48, 0x89, 0xd7, 0xe8, 0x29, 0xaa, 0xd3, 0x02, 0x48}, 24},
    {"UI_MSG_REQ_TEARDOWN", 0x02956FF2u, {0x48, 0x8d, 0x05, 0xa7, 0xe9, 0xcc, 0x03, 0x48, 0x8d, 0x0d, 0xf8, 0xe9, 0xcc, 0x03, 0x48, 0x89, 0x07, 0x48, 0x89, 0x4f, 0x10, 0x48, 0x8b}, 23},
    {"UI_MSG_REQ_TEARDOWN_END", 0x0295701Au, {0x48, 0x8d, 0x8c, 0x24, 0x98, 0x00, 0x00, 0x00, 0x48, 0x8d, 0x05, 0xef, 0x20, 0x8b, 0x03, 0x48, 0x89, 0x01, 0xe8, 0x3f, 0x88, 0x65, 0x02}, 23},
    {"UI_MSG_REQ_DTOR", 0x04FAF870u, {0x56, 0x57, 0x48, 0x81, 0xec, 0x98, 0x00, 0x00, 0x00, 0x48, 0x8b, 0x41, 0x08, 0x48, 0x85, 0xc0, 0x75, 0x0a, 0x48, 0x81, 0xc4, 0x98, 0x00, 0x00}, 24},
    {"SUBTITLE_MGR_READ", 0x0116F102u, {0x48, 0x8b, 0x0d, 0x97, 0xfb, 0xa0, 0x09, 0x8b, 0x50, 0x10, 0xe8}, 11},
    {"SUBTITLE_REC_INIT", 0x02A91B50u, {0x41, 0x57, 0x41, 0x56, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x28, 0x8b, 0xac, 0x24, 0x88, 0x00, 0x00, 0x00, 0x44, 0x8b, 0xbc, 0x24, 0x80}, 24},
    {"SUBTITLE_ADD", 0x01419460u, {0x56, 0x57, 0x48, 0x83, 0xec, 0x28, 0x48, 0x89, 0xd6, 0x45, 0x84, 0xc0, 0x74, 0x0e, 0x48, 0x89, 0xcf, 0x48, 0x89, 0xf1, 0xe8, 0x37, 0x00, 0x00}, 24},
    {"SUBTITLE_REMOVE", 0x0116F130u, {0x8b, 0x41, 0x6c, 0x44, 0x8b, 0x49, 0x68, 0x44, 0x39, 0xc8, 0x74, 0x1c, 0x44, 0x8d, 0x50, 0x01, 0xf0, 0x44, 0x0f, 0xb1, 0x51, 0x6c, 0x75, 0xef}, 24},
};
constexpr uint32_t NH_UI_MSG_QUEUE = 0x078AEF28u, NH_SUBTITLE_MGR = 0x0AB7ECA0u;
constexpr uint32_t NH_VT_A = 0x066259A0u, NH_VT_B = 0x066259F8u, NH_VT_BASE = 0x06209118u;
bool g_nhChecked, g_nhText, g_nhTitled, g_nhSubs;
uint8_t* g_nhBase;
bool nhSiteOk(int i) {
    const NhSite& st = g_nhSites[i];
    uint8_t* a = g_nhBase + st.rva;
    if (!readable(uint64_t(a), size_t(st.n))) return false;
    for (int k = 0; k < st.n; ++k) if (a[k] != st.b[k]) return false;
    return true;
}
void nhCheck() {
    if (g_nhChecked) return;
    g_nhChecked = true;
    g_nhBase = vhsGameBase();
    char why[160] = "";
    if (!g_nhBase) scpy(why, "game image not found", sizeof why);
    else if (getGameVersion() != kVhsBuild) scpy(why, "not game build 1.0.2.1", sizeof why);
    else {
        bool ok[12];
        for (int i = 0; i < 12; ++i) {
            ok[i] = nhSiteOk(i);
            if (!ok[i] && !why[0]) { scpy(why, g_nhSites[i].name, sizeof why); }
        }
        g_nhText = ok[0] && ok[1] && ok[2];
        g_nhTitled = ok[0] && ok[3] && ok[4] && ok[5] && ok[6] && ok[7];
        g_nhSubs = ok[8] && ok[9] && ok[10] && ok[11];
    }
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("nhud"); o.kb("text", g_nhText); o.kb("titled", g_nhTitled); o.kb("subs", g_nhSubs);
    o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
uint64_t nhQueue() {
    uint64_t a = uint64_t(g_nhBase) + NH_UI_MSG_QUEUE;
    if (!readable(a, 8)) return 0;
    return *reinterpret_cast<uint64_t*>(a);
}
// help text in the game's hint box for secs seconds
bool nhHelp(const char* text, float secs) {
    if (!g_nhText) return false;
    uint64_t q = nhQueue();
    if (!q) return false;
    char buf[252]; scpy(buf, text, sizeof buf);
    typedef void (*Fn)(uint64_t, float, const char*);
    __try { reinterpret_cast<Fn>(g_nhBase + 0x0225CAA0u)(q, secs, buf); return true; } __except (1) { g_nhText = false; return false; }
}
bool nhClearHelp() {
    if (!g_nhText) return false;
    uint64_t q = nhQueue();
    if (!q) return false;
    typedef void (*Fn)(uint64_t, uint32_t);
    __try { reinterpret_cast<Fn>(g_nhBase + 0x0225D2C0u)(q, 4u); return true; } __except (1) { return false; }
}
// a titled message (the game's own big notice), the way the game's own callers build and tear down the request
bool nhTitled(const char* title, const char* body, float secs) {
    if (!g_nhTitled) return false;
    uint64_t q = nhQueue();
    if (!q) return false;
    char t[122], b[252]; scpy(t, title, sizeof t); scpy(b, body, sizeof b);
    alignas(16) uint8_t req[256];
    for (auto& x : req) x = 0;
    uint64_t r = uint64_t(req);
    typedef uint64_t (*Ctor)(uint64_t);
    typedef uint32_t (*Push)(uint64_t, uint64_t);
    typedef void (*Dtor)(uint64_t);
    __try {
        reinterpret_cast<Ctor>(g_nhBase + 0x0237E6E0u)(r);
        *reinterpret_cast<float*>(r + 0x4C) = secs;
        *reinterpret_cast<uint64_t*>(r + 0x60) = uint64_t(t);
        *reinterpret_cast<uint64_t*>(r + 0x68) = uint64_t(b);
        reinterpret_cast<Push>(g_nhBase + 0x0225C6F0u)(q, r);
        *reinterpret_cast<uint64_t*>(r + 0x58) = 0;
        *reinterpret_cast<uint64_t*>(r + 0x60) = 0;
        *reinterpret_cast<uint64_t*>(r + 0x68) = 0;
        *reinterpret_cast<uint64_t*>(r) = uint64_t(g_nhBase) + NH_VT_A;
        *reinterpret_cast<uint64_t*>(r + 16) = uint64_t(g_nhBase) + NH_VT_B;
        uint64_t sub = *reinterpret_cast<uint64_t*>(r + 0x18);
        if (sub && readable(sub, 8)) {
            uint64_t vt = *reinterpret_cast<uint64_t*>(sub);
            if (vhsInGame(vt) && readable(vt, 8)) {
                typedef void (*Del)(uint64_t, uint8_t);
                reinterpret_cast<Del>(*reinterpret_cast<uint64_t*>(vt))(sub, 1);
            }
        }
        *reinterpret_cast<uint64_t*>(r) = uint64_t(g_nhBase) + NH_VT_BASE;
        reinterpret_cast<Dtor>(g_nhBase + 0x04FAF870u)(r);
        return true;
    } __except (1) { g_nhTitled = false; return false; }
}
// a subtitle line (no speaker, no position: drawn whatever the subtitle setting); returns its id or 0
uint32_t nhSubtitle(const char* text, int ms) {
    if (!g_nhSubs || !*text) return 0;
    uint64_t ma = uint64_t(g_nhBase) + NH_SUBTITLE_MGR;
    if (!readable(ma, 8)) return 0;
    uint64_t mgr = *reinterpret_cast<uint64_t*>(ma);
    if (!mgr || !readable(mgr, 0x80)) return 0;
    char buf[1001]; scpy(buf, text, sizeof buf);
    alignas(16) uint8_t rec[96];
    for (auto& x : rec) x = 0;
    typedef uint8_t* (*Init)(uint8_t*, int32_t, int32_t, const char*, uint32_t, uint32_t);
    typedef uint32_t (*Add)(uint64_t, uint8_t*, uint8_t);
    __try {
        reinterpret_cast<Init>(g_nhBase + 0x02A91B50u)(rec, 7, ms, buf, 0, 0xB5EE7624u);
        *reinterpret_cast<uint32_t*>(rec + 0x3C) = 1;            // shown without speakers
        *reinterpret_cast<uint32_t*>(rec + 0x4C) = 0x200 | 0x4000;  // no speaker, no position
        return reinterpret_cast<Add>(g_nhBase + 0x01419460u)(mgr, rec, 1);
    } __except (1) { g_nhSubs = false; return 0; }
}
bool nhRemoveSubtitle(uint32_t id) {
    if (!g_nhSubs || !id) return false;
    uint64_t ma = uint64_t(g_nhBase) + NH_SUBTITLE_MGR;
    if (!readable(ma, 8)) return false;
    uint64_t mgr = *reinterpret_cast<uint64_t*>(ma);
    if (!mgr) return false;
    typedef void (*Rm)(uint64_t, uint32_t, uint32_t);
    __try { reinterpret_cast<Rm>(g_nhBase + 0x0116F130u)(mgr, id, 0); return true; } __except (1) { return false; }
}



// ---------------------------------------------------------------- the player's money, changed
// The money is the inventory item CURRENCY_CASH, one or more per pathset, with its quantity at +0x18 (from VISE's
// cash.cpp and vise-menu, github.com/letilav0/VISE, MIT, (c) 2026 letilav0). Build 1.0.2.1 only; code checked byte for
// byte, every call guarded.
//   - The game's own bank getter (RVA 0xB7C940) adds up TWO pathsets, 0x545AA73A and 0x3CC9BCDC. Looking at the first
//     one only (as VISE does) sees a part of what the HUD calls the bank, so every item of both is used here, found the
//     way the game's own sum (0xB1EF00, callback 0x2ECB9F0) walks them.
//   - The HUD shows its script's own copy: two int32 cells (wallet, bank) right after a class pointer of type
//     0x8DEBFB98. It's only moved by the game's own payments, so the new totals are written there and each changed cell
//     is announced under the scripts' UI lock, as VISE does.
struct CashItem { uint8_t pad[0x18]; int64_t qty; };
struct CashList { CashItem* it[16]; int n; };
struct alignas(16) CashFindCtx { CashList* out; uint64_t pad0; uint8_t pad[0x40]; void* callback; uint64_t tail; };
static_assert(sizeof(CashFindCtx) == 0x60 && __builtin_offsetof(CashFindCtx, callback) == 0x50, "CashFindCtx");
constexpr uint32_t kCash = 0x7C407083u;  // CURRENCY_CASH
constexpr uint32_t kPsWallet = 0x96F2DE61u, kPsBank = 0x545AA73Au, kPsBank2 = 0x3CC9BCDCu;
uint8_t* g_cashBase;
int g_cashOk = -1;  // -1 unchecked, 0 no, 1 yes
bool cashCode() {
    if (g_cashOk >= 0) return g_cashOk == 1;
    g_cashOk = 0;
    g_cashBase = vhsGameBase();
    if (!g_cashBase || getGameVersion() != kVhsBuild) return false;
    static const NhSite sites[] = {
        {"local inventory", 0x02EDE700u, {0x48, 0x8B, 0x05, 0x31, 0x87, 0xC7, 0x07, 0x48}, 8},
        {"pathset definition", 0x03338D40u, {0x56, 0x48, 0x8B, 0x05, 0x58, 0xE8, 0x87, 0x07}, 8},
        {"for each", 0x02EB7360u, {0x41, 0x56, 0x56, 0x57, 0x53, 0x48, 0x81, 0xEC}, 8},
        {"item in slot", 0x02EB6CA0u, {0x56, 0x57, 0x66, 0x85, 0xD2, 0x74, 0x6D, 0x0F}, 8},
        {"script memory", 0x03E89870u, {0x48, 0x2B, 0x0D, 0x71, 0x49, 0xD4, 0x06}, 7},
        {"field changed", 0x01517F10u, {0x56, 0x57, 0x53, 0x48, 0x83, 0xEC, 0x30, 0x48, 0x89, 0xCE}, 10},
        {"ui lock", 0x00004B40u, {0x41, 0x57, 0x41, 0x56, 0x56, 0x57, 0x55, 0x53}, 8},
        {"ui unlock", 0x04D9DAB0u, {0x48, 0x8B, 0x01, 0xFF, 0x49, 0x10, 0x75, 0x2A}, 8},
    };
    for (const NhSite& st : sites) {
        const uint8_t* a = g_cashBase + st.rva;
        bool ok = readable(uint64_t(a), size_t(st.n));
        for (int k = 0; ok && k < st.n; ++k) if (a[k] != st.b[k]) ok = false;
        if (!ok) {
            char m[120]; scpy(m, "ViceNet: player_cash: off, the game's code is different at: ", sizeof m);
            appendS(m, sizeof m, st.name);
            logLine(m);
            return false;
        }
    }
    g_cashOk = 1;
    return true;
}
// the for-each's callback, the same walk as the game's sum: each slot's first CURRENCY_CASH item
int cashEach(CashFindCtx* c, const uint8_t* slot, uint32_t key) {
    auto inSlot = reinterpret_cast<CashItem* (*)(void*, uint16_t, uint32_t, uint32_t)>(g_cashBase + 0x02EB6CA0u);
    CashItem* it = inSlot(*reinterpret_cast<void* const*>(slot + 8), *reinterpret_cast<const uint16_t*>(slot + 0x10), kCash, key);
    CashList* l = c->out;
    if (it && l->n < 16) {
        for (int i = 0; i < l->n; ++i) if (l->it[i] == it) return 1;
        l->it[l->n++] = it;
    }
    return 1;
}
// the items of one pathset (n 0: none, or it couldn't be read)
void cashItems(uint32_t pathset, CashList& l) {
    l.n = 0;
    __try {
        void* inv = reinterpret_cast<void* (*)()>(g_cashBase + 0x02EDE700u)();
        const void* def = inv ? reinterpret_cast<const void* (*)(uint32_t)>(g_cashBase + 0x03338D40u)(pathset) : nullptr;
        if (!def) return;
        CashFindCtx ctx{};
        ctx.out = &l;
        ctx.callback = reinterpret_cast<void*>(&cashEach);
        reinterpret_cast<void (*)(void*, const void*, CashFindCtx*)>(g_cashBase + 0x02EB7360u)(inv, def, &ctx);
    } __except (1) { l.n = 0; }
}
int64_t cashSum(const CashList& l) {
    int64_t v = 0;
    __try { for (int i = 0; i < l.n; ++i) v += l.it[i]->qty; } __except (1) { return -1; }
    return v;
}
// takes up to `want` from these items; returns what was taken
int64_t cashTake(CashList& l, int64_t want) {
    int64_t got = 0;
    __try {
        for (int i = 0; i < l.n && got < want; ++i) {
            const int64_t q = l.it[i]->qty;
            if (q <= 0) continue;
            const int64_t t = q < want - got ? q : want - got;
            l.it[i]->qty = q - t;
            got += t;
        }
    } __except (1) {}
    return got;
}
bool cashHudType(const int32_t* wallet) {
    uint64_t klass = *reinterpret_cast<const uint64_t*>(reinterpret_cast<const uint8_t*>(wallet) - 8);
    return readable(klass + 0x18, 4) && *reinterpret_cast<const uint32_t*>(klass + 0x18) == 0x8DEBFB98u;
}
// The HUD's copy: every money object in script memory whose wallet is what the wallet held gets the new totals.
// Returns how many were changed; the first one's old bank number goes to `shown`.
int cashHud(int64_t w0, int64_t b0, int64_t w1, int64_t b1, int64_t& shown) {
    if (w0 < 0 || b0 < 0 || w1 < 0 || b1 < 0 || w0 > 999999999 || b0 > 999999999 || w1 > 999999999 || b1 > 999999999) return 0;
    auto lock = reinterpret_cast<void (*)(void*)>(g_cashBase + 0x00004B40u);
    auto unlock = reinterpret_cast<void (*)(void*)>(g_cashBase + 0x04D9DAB0u);
    auto changed = reinterpret_cast<void (*)(void*)>(g_cashBase + 0x01517F10u);
    void* const ui = g_cashBase + 0x0AAD44E0u;
    int done = 0, looked = 0;
    __try {
        const uint64_t start = *reinterpret_cast<const uint64_t*>(g_cashBase + 0x0ABCE1E8u);  // (the sub rcx,[rip+d] above)
        if (!start) return 0;
        const uint64_t stop = start + 0x1000000ull;
        for (uint64_t pg = start & ~0xFFFull; pg < stop && done < 4 && looked < 20000; pg += 0x1000) {
            if (!readable(pg, 0x1000)) continue;
            uint64_t q = pg < start ? start : pg;
            if (q < start + 8) q = start + 8;
            for (q = (q + 7) & ~7ull; q + 8 <= pg + 0x1000 && q + 8 <= stop; q += 8) {
                int32_t* c = reinterpret_cast<int32_t*>(q);
                if (c[0] != int32_t(w0) || (q == pg && !readable(q - 8, 8))) continue;
                if (*reinterpret_cast<const uint64_t*>(q - 8) < 0x10000) continue;
                if (++looked >= 20000) break;
                if (!cashHudType(c)) continue;
                if (!done) shown = c[1];
                const bool cw = c[0] != int32_t(w1), cb = c[1] != int32_t(b1);
                c[0] = int32_t(w1);
                c[1] = int32_t(b1);
                for (int k = 0; k < 2; ++k) {
                    if (!(k ? cb : cw)) continue;
                    lock(ui);
                    __try { changed(c + k); } __except (1) { logLine("ViceNet: player_cash: telling the HUD failed"); }
                    unlock(ui);
                }
                if (++done >= 4) break;
            }
        }
    } __except (1) {}
    return done;
}
// The player pays `amount`, for real: out of the bank first, then the wallet. All of it or nothing.
bool walletGet(int i, int64_t& v);  // the game's own getters (2.0.56 section): 0 cash, 1 bank
PayResult playerPay(int64_t amount) {
    if (amount <= 0 || !cashCode()) return PAY_OFF;
    int64_t w0 = -1, b0 = -1, w1 = -1, b1 = -1;
    if (!walletGet(0, w0) || !walletGet(1, b0)) { logLine("ViceNet: player_cash: the game's balance could not be read"); return PAY_FAIL; }
    if (w0 + b0 < amount) { logLine("ViceNet: player_cash: not enough money, nothing taken"); return PAY_SHORT; }
    CashList bank, bank2, wal;
    cashItems(kPsBank, bank); cashItems(kPsBank2, bank2); cashItems(kPsWallet, wal);
    if (cashSum(bank) + cashSum(bank2) + cashSum(wal) < amount) { logLine("ViceNet: player_cash: the items hold less than the game's balance, nothing taken"); return PAY_FAIL; }
    int64_t moved = cashTake(bank, amount);
    if (moved < amount) moved += cashTake(bank2, amount - moved);
    if (moved < amount) moved += cashTake(wal, amount - moved);
    const bool read = walletGet(0, w1) && walletGet(1, b1);
    int64_t shown = -1;
    const int huds = read && moved ? cashHud(w0, b0, w1, b1, shown) : 0;
    char m[400]; scpy(m, "ViceNet: player_cash: wallet ", sizeof m);
    auto num = [&](const char* t, int64_t v) { appendS(m, sizeof m, t); if (v < 0) { appendS(m, sizeof m, "-"); v = -v; } appendU(m, sizeof m, uint64_t(v)); };
    num("", w0); num(" -> ", w1); num(", bank ", b0); num(" -> ", b1);
    num("; asked ", amount); num(", taken ", moved);
    num("; items: bank ", bank.n); num(" + ", bank2.n); num(" (", cashSum(bank)); num(" + ", cashSum(bank2)); num(" now), wallet ", wal.n);
    num("; HUD copies refreshed: ", huds); num(" (its bank said ", shown); appendS(m, sizeof m, ")");
    logLine(m);
    return moved == amount ? PAY_OK : PAY_FAIL;
}

// (2.1.60) money INTO the player's bank (a business's earnings collected from its manager): the same items the
// payment above takes from, raised by the amount on the first bank item (or the wallet's when there's no bank item),
// then read back through the game's own getters: OK only when the balance went up by exactly that much.
PayResult playerReceive(int64_t amount) {
    if (amount <= 0 || !cashCode()) return PAY_OFF;
    int64_t w0 = -1, b0 = -1, w1 = -1, b1 = -1;
    if (!walletGet(0, w0) || !walletGet(1, b0)) { logLine("ViceNet: player_cash: the game's balance could not be read"); return PAY_FAIL; }
    CashList l;
    cashItems(kPsBank, l);
    if (l.n == 0) cashItems(kPsWallet, l);
    if (l.n == 0) { logLine("ViceNet: player_cash: no money item to add to"); return PAY_FAIL; }
    bool put = false;
    __try { l.it[0]->qty += amount; put = true; } __except (1) { put = false; }
    if (!put) return PAY_FAIL;
    const bool read = walletGet(0, w1) && walletGet(1, b1);
    if (read && w1 == w0 && b1 == b0) {  // the game didn't take it: undo, so it can't turn up later on top of a retry
        __try { l.it[0]->qty -= amount; } __except (1) {}
        logLine("ViceNet: player_cash: the balance didn't change, nothing added");
        return PAY_FAIL;
    }
    int64_t shown = -1;
    if (read) cashHud(w0, b0, w1, b1, shown);
    char m[200]; scpy(m, "ViceNet: player_cash: received ", sizeof m);
    appendU(m, sizeof m, uint64_t(amount)); appendS(m, sizeof m, !read ? " (the balance couldn't be read back)" : (w1 - w0) + (b1 - b0) == amount ? " (the balance shows it)" : " (the balance changed by a different amount)");
    logLine(m);
    return PAY_OK;  // the item holds it: reporting a failure here would leave it with the manager too (paid twice)
}

// ---------------------------------------------------------------- (2.0.56) the player's money
// The game's own wallet getters in build 1.0.2.1 (layout facts from VIper's viper-layout game.rs: Wallet_LocalCash,
// Wallet_LocalBank, Wallet_LocalStash, Wallet_LocalTotal; each takes no arguments, reads the local player's
// inventory and returns 0 without one). Every function's first bytes are compared with the expected ones before
// it's ever called; a different build or a patched copy switches it off. Read-only (nothing is ever written), at
// most every 5 s, every call guarded.
const NhSite g_wlSites[] = {
    {"WALLET_LOCAL_CASH", 0x00B7C9E0u, {0x48, 0x83, 0xec, 0x28, 0x48, 0x8b, 0x05, 0x4d, 0xa4, 0xfd, 0x09, 0x48}, 12},
    {"WALLET_LOCAL_BANK", 0x00B7C910u, {0x48, 0x83, 0xec, 0x28, 0x48, 0x8b, 0x05, 0x1d, 0xa5, 0xfd, 0x09, 0x48}, 12},
    {"WALLET_LOCAL_STASH", 0x00B7C990u, {0x48, 0x83, 0xec, 0x28, 0x48, 0x8b, 0x05, 0x9d, 0xa4, 0xfd, 0x09, 0x48}, 12},
    {"WALLET_LOCAL_TOTAL", 0x00B7CA30u, {0x48, 0x83, 0xec, 0x28, 0x48, 0x8b, 0x05, 0xfd, 0xa3, 0xfd, 0x09, 0x48}, 12},
};
bool g_wlChecked, g_wlOk[4];
uint8_t* g_wlBase;
int64_t g_wlVal[4];
bool g_wlHave;
uint64_t g_wlAt;
void walletCheck() {
    if (!g_wlChecked) {
        g_wlChecked = true;
        g_wlBase = vhsGameBase();
        if (g_wlBase && getGameVersion() == kVhsBuild) {
            for (int i = 0; i < 4; ++i) {
                const NhSite& st = g_wlSites[i];
                uint8_t* a = g_wlBase + st.rva;
                bool ok = readable(uint64_t(a), size_t(st.n));
                for (int k = 0; ok && k < st.n; ++k) if (a[k] != st.b[k]) ok = false;
                g_wlOk[i] = ok;
            }
        }
    }
}
void walletOut(Out& o) {
    walletCheck();
    uint64_t now = nowMs();
    if (now - g_wlAt >= 5000) {
        g_wlAt = now;
        bool any = false;
        for (int i = 0; i < 4; ++i) {
            if (!g_wlOk[i]) continue;
            __try { g_wlVal[i] = reinterpret_cast<int64_t (*)()>(g_wlBase + g_wlSites[i].rva)(); any = true; }
            __except (1) { g_wlOk[i] = false; }
        }
        g_wlHave = any;
    }
    if (!g_wlHave) return;
    static const char* keys[4] = {"cash", "bank", "stash", "wtot"};
    for (int i = 0; i < 4; ++i) if (g_wlOk[i] && g_wlVal[i] >= 0 && g_wlVal[i] < 100000000000ll) o.ki(keys[i], g_wlVal[i]);
}

// one getter read now (player_cash checks the item it would write against it)
bool walletGet(int i, int64_t& v) {
    walletCheck();
    if (i < 0 || i > 3 || !g_wlOk[i]) return false;
    __try { v = reinterpret_cast<int64_t (*)()>(g_wlBase + g_wlSites[i].rva)(); }
    __except (1) { return false; }
    return v >= 0;
}

// ---------------------------------------------------------------- (2.0.65) the map waypoint, the game's own way
// Waypoint_Set(WaypointMgr*, const float* xy (16-aligned), float z, 0): what picking a point on the map runs (it
// marks it and draws the GPS route). Layout facts from VIper's viper-layout game.rs (build 1.0.2.1): the function
// at WAYPOINT_SET and the manager pointer read by Waypoint_GetMgr (WAYPOINT_MGR_READ: mov rax,[rip+X]; ret).
// Both checked byte for byte first; the _SET_NEW_WAYPOINT_AT_COORD native is the fallback.
const NhSite g_wpSet = {"WAYPOINT_SET", 0x022E06E0u, {0x48, 0x83, 0xec, 0x38, 0xc5, 0xfb, 0x10, 0x02, 0x48, 0x8d, 0x54, 0x24}, 12};
const NhSite g_wpMgr = {"WAYPOINT_MGR_READ", 0x00D8A760u, {0x48, 0x8b, 0x05, 0x01, 0x1b, 0x77, 0x06, 0xc3}, 8};
int g_wpOk = -1;  // -1 unchecked, 0 no, 1 yes
bool gameWaypoint(float x, float y, float z) {
    uint8_t* base = vhsGameBase();
    if (g_wpOk < 0) {
        g_wpOk = 0;
        if (base && getGameVersion() == kVhsBuild) {
            bool ok = true;
            const NhSite* sites[2] = {&g_wpSet, &g_wpMgr};
            for (const NhSite* st : sites) {
                uint8_t* a = base + st->rva;
                if (!readable(uint64_t(a), size_t(st->n))) { ok = false; break; }
                for (int k = 0; k < st->n; ++k) if (a[k] != st->b[k]) ok = false;
            }
            g_wpOk = ok ? 1 : 0;
        }
        logLine(g_wpOk ? "ViceNet: map waypoint through the game's own Waypoint_Set" : "ViceNet: map waypoint through the native (Waypoint_Set not matched in this build)");
    }
    if (g_wpOk != 1) return false;
    // mov rax,[rip+disp32] at +0, 7 bytes long: the manager pointer lives at rip(+7) + disp
    uint8_t* rd = base + g_wpMgr.rva;
    int32_t disp = int32_t(uint32_t(rd[3]) | (uint32_t(rd[4]) << 8) | (uint32_t(rd[5]) << 16) | (uint32_t(rd[6]) << 24));
    uint8_t* slot = rd + 7 + disp;
    if (!readable(uint64_t(slot), 8)) return false;
    void* mgr = *reinterpret_cast<void**>(slot);
    if (!mgr || !readable(uint64_t(mgr), 0x40)) return false;
    alignas(16) float xy[4] = {x, y, z, 0.f};
    bool ok = false;
    __try {
        reinterpret_cast<void (*)(void*, const float*, float, uint64_t)>(base + g_wpSet.rva)(mgr, xy, z, 0);
        ok = true;
    } __except (1) { g_wpOk = 0; }
    return ok;
}

// ---------------------------------------------------------------- (2.0.67) a ped's outfit key, a car's parts
// Read only, every function checked byte for byte first (build 1.0.2.1), every pointer read under __try.
// - The entity behind a script handle: SCRIPT_HANDLE_TO_ENTITY (VIper's viper-layout game.rs); its ECS id at +0x9C
//   (bits 0..16 slot, 17..21 type; peds are type 3), its archetype at +0x20.
// - A ped's outfit key (12 bytes: outfit hash, outfit table = archetype +0x21C, 4 flag bytes), the one the game
//   creates the ped from: the ped ECS record (width +0x14, index table +0x20, storage +0x30), component 7, then
//   +0x158 instance array, instance[0] +0x3E0 (from the user's tests with another spawner). The record's address
//   is checked against the ped component getter that reads its width; the element sizes aren't known for sure,
//   so the few possible layouts are tried and a key is only taken when its bytes 4-7 equal the ped's own
//   archetype +0x21C (the game's sanity check). Otherwise: no key, and the ped spawns as before.
// - A car's appearance component: VEHICLE_APPEARANCE_COMPONENT(entity id): body paint r,g,b at +0x28, paint
//   scheme index (u8) at +0x61, the allowed items (count +772, list +776, item hash at def +32). The tint: the
//   car's shader parameters (ENTITY_SHADER_PARAMS on the drawable at entity +0x28), floats at +0x154.
void appendU(char* d, size_t cap, uint64_t v);
void appendS(char* d, size_t cap, const char* s);
const NhSite g_h2e = {"SCRIPT_HANDLE_TO_ENTITY", 0x00350170u, {0x56, 0x48, 0x83, 0xec, 0x20, 0xe8, 0x56, 0x71, 0x0e, 0x00, 0x48, 0x85, 0xc0, 0x74, 0x1e, 0x48, 0x89, 0xc6, 0x48, 0x8b, 0x00, 0xba, 0x14, 0x96}, 24};
const NhSite g_pedComp = {"PED_COMPONENT_32", 0x04EDA820u, {0x89, 0xc8, 0x25, 0x00, 0x00, 0x3e, 0x00, 0x3d, 0x00, 0x00, 0x06, 0x00, 0x75, 0x3a, 0x81, 0xe1, 0xff, 0xff, 0x01, 0x00, 0x0f, 0xaf, 0x0d, 0x91}, 24};
const NhSite g_vehApp = {"VEHICLE_APPEARANCE_COMPONENT", 0x04E68150u, {0x89, 0xc8, 0x25, 0x00, 0x00, 0x3e, 0x00, 0x3d, 0x00, 0x00, 0x04, 0x00, 0x75, 0x3a, 0x81, 0xe1, 0xff, 0xff, 0x01, 0x00, 0x0f, 0xaf, 0x0d, 0x79}, 24};
const NhSite g_shParams = {"ENTITY_SHADER_PARAMS", 0x04F56F90u, {0x48, 0x83, 0xc1, 0x18, 0xba, 0x15, 0x00, 0x00, 0x00, 0xe9, 0x32, 0x96, 0x11, 0x00}, 14};
constexpr uint32_t kPedEcsRec = 0x0ABBEEB8u;
int g_h2eOk = -1, g_pedRecOk = -1, g_vehAppOk = -1, g_shOk = -1, g_ofMode = -1;

bool siteMatch(const NhSite& st) {
    uint8_t* base = vhsGameBase();
    if (!base || getGameVersion() != kVhsBuild || !readable(uint64_t(base + st.rva), size_t(st.n))) return false;
    for (int k = 0; k < st.n; ++k) if (base[st.rva + k] != st.b[k]) return false;
    return true;
}
bool siteOnce(int& state, const NhSite& st) {
    if (state < 0) {
        state = siteMatch(st) ? 1 : 0;
        char m[160]; scpy(m, "ViceNet: ", sizeof m); appendS(m, sizeof m, st.name);
        appendS(m, sizeof m, state ? " matched" : " not matched in this build (not used)");
        logLine(m);
    }
    return state == 1;
}
// the CEntity behind a script handle (0: stale, or not readable here)
uint64_t entPtr(const Entity& e) {
    if (!e.valid() || !siteOnce(g_h2eOk, g_h2e)) return 0;
    uint64_t h[2] = {e.a, e.b}, out = 0;
    __try {
        out = reinterpret_cast<uint64_t (*)(const uint64_t*)>(vhsGameBase() + g_h2e.rva)(h);
    } __except (1) { out = 0; }
    return out && readable(out, 0xA8) ? out : 0;
}
void giveStore(const Entity& p, uint32_t gun, uint8_t how) { giveQueue(p, gun, how); }
constexpr uint64_t N_SET_WEAPON_GUID = 0xC2A86DC7ED046A01ull;  // SET_CURRENT_PED_WEAPON_BY_GUID
#include "gunparts.h"
gunparts::List g_handed;
GunId gunPartsRead(const Entity& ped, uint32_t gun) {
    gunparts::Guid g = gunparts::gunId(ped, gun);
    g_handed = gunparts::List{};
    if (g.ok()) gunparts::readList(ped, gun, g_handed, g);
    return GunId{g.a, g.b};
}
void gunPartsKey(Out& o) { o.key("parts"); gunparts::writeList(o, g_handed); }
bool gunTake(const Entity& from, const Entity& me, uint32_t gun) { bool on = gunparts::takeStart(from, me, gun); if (on) lentNote(from, gun, false); return on; }
void gunTakeDone(const char* why) { gunparts::takeDone(why); }
void gunRemove(const Entity& ped, const GunId& id) { gunparts::removeGun(ped, gunparts::Guid{id.a, id.b}); }
void gunPartsCmd(const Entity& p, uint32_t gun, const char* list) { if (gun && p.valid()) gunparts::queue(p, gun, list); }
void gunPartsStep() { gunparts::step(); gunparts::takeStep(); }
#include "backgun.h"
// the ped ECS record, its address checked against the getter's `imul ecx,[rip+X]` (X = record +0x14)
uint8_t* pedEcsRec() {
    if (g_pedRecOk < 0) {
        g_pedRecOk = 0;
        if (siteMatch(g_pedComp)) {
            uint8_t* a = vhsGameBase() + g_pedComp.rva;
            int32_t disp = int32_t(uint32_t(a[23]) | (uint32_t(a[24]) << 8) | (uint32_t(a[25]) << 16) | (uint32_t(a[26]) << 24));
            g_pedRecOk = (a + 27 + disp == vhsGameBase() + kPedEcsRec + 0x14) ? 1 : 0;
        }
        logLine(g_pedRecOk ? "ViceNet: ped component record matched (outfit keys can be read)" : "ViceNet: ped component record not matched in this build (no outfit keys)");
    }
    return g_pedRecOk == 1 ? vhsGameBase() + kPedEcsRec : nullptr;
}
bool pedOutfitKey(const Entity& e, uint8_t out[12]) {
    uint8_t* rec = pedEcsRec();
    if (!rec) return false;
    uint64_t ent = entPtr(e);
    if (!ent) return false;
    bool ok = false;
    __try {
        uint32_t id = *reinterpret_cast<uint32_t*>(ent + 0x9C);
        uint64_t arch = *reinterpret_cast<uint64_t*>(ent + 0x20);
        uint32_t width = *reinterpret_cast<uint32_t*>(rec + 0x14);
        uint64_t tab = *reinterpret_cast<uint64_t*>(rec + 0x20), stor = *reinterpret_cast<uint64_t*>(rec + 0x30);
        uint32_t tkey = readable(arch, 0x220) ? *reinterpret_cast<uint32_t*>(arch + 0x21C) : 0;
        if (((id >> 17) & 0x1F) == 3 && tkey && width && width < 4096 && tab && stor) {
            uint32_t slot = id & 0x1FFFF;
            for (int m = 0; m < 12 && !ok; ++m) {
                if (g_ofMode >= 0 && m != g_ofMode) continue;
                int es = (m & 1) ? 2 : 4, ss = 16 + 8 * ((m >> 1) % 3);
                bool inl = m >= 6;
                uint64_t ia = tab + (uint64_t(slot) * width + 7) * uint64_t(es);
                if (!readable(ia, size_t(es))) continue;
                uint32_t idx = es == 4 ? *reinterpret_cast<uint32_t*>(ia) : *reinterpret_cast<uint16_t*>(ia);
                if (idx == 0xFFFFFFFFu || (es == 2 && idx == 0xFFFFu)) continue;
                uint64_t sa = stor + 7ull * uint64_t(ss);
                if (!readable(sa, 16)) continue;
                uint64_t cbase = *reinterpret_cast<uint64_t*>(sa);
                uint32_t stride = *reinterpret_cast<uint32_t*>(sa + 8);
                if (!cbase || !stride || stride > 0x10000) continue;
                uint64_t comp = cbase + uint64_t(stride) * idx;
                if (!readable(comp + 0x158, 8)) continue;
                uint64_t i0 = *reinterpret_cast<uint64_t*>(comp + 0x158);
                if (!inl) { if (!readable(i0, 8)) continue; i0 = *reinterpret_cast<uint64_t*>(i0); }
                if (!readable(i0 + 0x3E0, 12)) continue;
                uint8_t k[12];
                __builtin_memcpy(k, reinterpret_cast<void*>(i0 + 0x3E0), 12);
                uint32_t k47 = uint32_t(k[4]) | (uint32_t(k[5]) << 8) | (uint32_t(k[6]) << 16) | (uint32_t(k[7]) << 24);
                if (k47 != tkey) continue;
                __builtin_memcpy(out, k, 12);
                ok = true;
                if (g_ofMode != m) {
                    g_ofMode = m;
                    char msg[120]; scpy(msg, "ViceNet: outfit keys read (layout ", sizeof msg); appendU(msg, sizeof msg, uint64_t(m)); appendS(msg, sizeof msg, ")");
                    logLine(msg);
                }
            }
        }
    } __except (1) { ok = false; }
    return ok;
}
// a car's appearance component (0: none, or not readable here)
uint64_t vehAppearance(const Entity& v) {
    if (!siteOnce(g_vehAppOk, g_vehApp)) return 0;
    uint64_t ent = entPtr(v), app = 0;
    if (!ent) return 0;
    __try {
        uint32_t id = *reinterpret_cast<uint32_t*>(ent + 0x9C);
        app = reinterpret_cast<uint64_t (*)(uint32_t)>(vhsGameBase() + g_vehApp.rva)(id);
    } __except (1) { app = 0; }
    return app && readable(app, 0x310) ? app : 0;
}
bool vehAllows(uint64_t app, uint32_t item) {
    bool yes = false;
    __try {
        uint32_t n = *reinterpret_cast<uint32_t*>(app + 772);
        uint64_t list = *reinterpret_cast<uint64_t*>(app + 776);
        if (n <= 512 && list && readable(list, size_t(n) * 8)) {
            for (uint32_t i = 0; i < n && !yes; ++i) {
                uint64_t d = reinterpret_cast<uint64_t*>(list)[i];
                if (d && readable(d + 32, 4) && *reinterpret_cast<uint32_t*>(d + 32) == item) yes = true;
            }
        }
    } __except (1) { yes = false; }
    return yes;
}
bool vehTint(const Entity& v, int rgb[3]) {
    if (!siteOnce(g_shOk, g_shParams)) return false;
    uint64_t ent = entPtr(v);
    if (!ent) return false;
    bool ok = false;
    __try {
        uint64_t drw = *reinterpret_cast<uint64_t*>(ent + 0x28);
        if (drw && readable(drw, 0x20)) {
            uint64_t prm = reinterpret_cast<uint64_t (*)(uint64_t)>(vhsGameBase() + g_shParams.rva)(drw);
            if (prm && readable(prm + 0x154, 12)) {
                float* f = reinterpret_cast<float*>(prm + 0x154);
                for (int i = 0; i < 3; ++i) { float c = f[i] * 255.f + 0.5f; rgb[i] = c < 0 ? 0 : c > 255 ? 255 : int(c); }
                ok = true;
            }
        }
    } __except (1) { ok = false; }
    return ok;
}

// the part slots (joaat of the slot names) found in the game's vehicle part groups: from the FurrVI handoff
const uint32_t kVehSlots[504] = {
    0x00137dc6, 0x00c20479, 0x0151fe4d, 0x03bc4fb4, 0x04266861, 0x050257b2, 0x05271c29, 0x053b12e3, 0x05b54c9b, 0x06601b00,
    0x06def7cd, 0x075ae741, 0x077964da, 0x0796d948, 0x080c1e2a, 0x086fab61, 0x08c08bc7, 0x0a36e558, 0x0ab3d718, 0x0b6be600,
    0x0c11ae5a, 0x0ce1f8f0, 0x0d18aab9, 0x0de015ea, 0x0ee0d415, 0x10d5fcf9, 0x113e14bb, 0x11480fe5, 0x115b320f, 0x11e06ead,
    0x129c95b7, 0x1324c9da, 0x138dff3f, 0x139a5752, 0x1466f110, 0x14be37bc, 0x15c4ca9b, 0x166ca9ca, 0x170c3d78, 0x1713bfaf,
    0x17937b6a, 0x18729f39, 0x18824e6b, 0x18ec47fb, 0x1966440b, 0x19b52ca7, 0x1a98695d, 0x1ace9851, 0x1b060a0c, 0x1b56e8b8,
    0x1b5879f1, 0x1b69fd33, 0x1c85a733, 0x1c9dd6fe, 0x1ca77d2d, 0x1e262ed5, 0x1e614435, 0x1ead7c99, 0x1fa08033, 0x1fd596cb,
    0x2012e970, 0x20df7f59, 0x216993ea, 0x22102152, 0x228a800e, 0x22bfc010, 0x22c10b34, 0x232d2b5f, 0x235e97c9, 0x24ca341c,
    0x253270ab, 0x257f3440, 0x2618a3d2, 0x2709d15c, 0x278dd8a3, 0x27c96086, 0x287b46b3, 0x28d99f5e, 0x290f4879, 0x293828e3,
    0x2964c66a, 0x29d37c44, 0x2a1b3fe0, 0x2a4e5201, 0x2a69584d, 0x2ae1e728, 0x2b768e01, 0x2ba6699f, 0x2c1f40ec, 0x2c29ea96,
    0x2c78798f, 0x2cea2fb7, 0x2d2757fb, 0x2d2f5cab, 0x2eb1f5c8, 0x2f888063, 0x30a142f2, 0x31168094, 0x3125cf57, 0x312aab15,
    0x3140aebb, 0x315ddfc7, 0x316ce5e1, 0x32418394, 0x32a87bf6, 0x32b9a4e1, 0x33dbdd21, 0x33e73700, 0x341c88ca, 0x349b3ab8,
    0x35c7e31d, 0x369585aa, 0x36b46b15, 0x36cedde9, 0x3850b474, 0x3932473b, 0x3957be3f, 0x3997fad5, 0x39cb466b, 0x39d5e253,
    0x3a6b40db, 0x3b15e7e2, 0x3b8f9da8, 0x3ba81545, 0x3bcfd17b, 0x3be4d2cc, 0x3c1ec8ff, 0x3c4fc2da, 0x3cd412b5, 0x3dafd9ee,
    0x3db98196, 0x3ddd5275, 0x3df45510, 0x3e34681f, 0x3e67c803, 0x3edd8f5c, 0x3f347673, 0x3f7f3587, 0x3ff7d4b1, 0x4033cb99,
    0x40957c60, 0x40c38113, 0x40f88895, 0x4149e54f, 0x41842dc9, 0x41d16c7e, 0x4240f27e, 0x428c78d4, 0x433cc704, 0x439fddac,
    0x44bbca78, 0x45080836, 0x45331854, 0x45497c0d, 0x46268fee, 0x46772250, 0x473253ea, 0x473ddc0c, 0x47f5fa25, 0x487b1907,
    0x4acff0eb, 0x4b149ea1, 0x4b252ffc, 0x4b9516fd, 0x4ba8c802, 0x4d2e23ea, 0x4db8d124, 0x4ded7338, 0x4e618bce, 0x4f76bd87,
    0x4fdcec19, 0x50396159, 0x511b683b, 0x52572aad, 0x526bdf44, 0x52db7bf0, 0x5405652c, 0x542b6530, 0x54376a3c, 0x544db513,
    0x557df5f6, 0x55b394d5, 0x55d7632d, 0x562e47cd, 0x573f2ff0, 0x574ac2cd, 0x576a6977, 0x578de5e6, 0x57b0400e, 0x57f3c1f7,
    0x58236da8, 0x582e3d32, 0x58ebcb76, 0x59635323, 0x59682587, 0x5a3d8325, 0x5a4394ab, 0x5a6d7716, 0x5b2d3e8a, 0x5b3d6626,
    0x5bf3aa11, 0x5c667635, 0x5c752a1d, 0x5cfa68c9, 0x5d24f2b3, 0x5d32dcec, 0x5d7b0c1c, 0x5dabd1fe, 0x5dcf79c3, 0x5ea03f6e,
    0x5f0df297, 0x5fbd8e4d, 0x610a5726, 0x6111a819, 0x6132676b, 0x613dc7f2, 0x62193769, 0x624e5db0, 0x626a2997, 0x63c2f84c,
    0x63e56ddf, 0x656609aa, 0x659da09b, 0x661831ad, 0x673756c7, 0x6791dbb5, 0x67e6ff13, 0x69916bd7, 0x6a3db192, 0x6aa21b5a,
    0x6ad8e078, 0x6ae72f96, 0x6b7cd98d, 0x6bb95519, 0x6c83dbdb, 0x6d5bc0dc, 0x6da00764, 0x6ddf749b, 0x6de8311a, 0x6e24e5b7,
    0x6e5e9918, 0x6f176fac, 0x7029e21b, 0x7057084c, 0x707a6c65, 0x70cc453c, 0x70e9b2a7, 0x71101f81, 0x7280f71f, 0x731d1927,
    0x73ceb82f, 0x74ad8e42, 0x74d5e091, 0x75139cd6, 0x752c1a7b, 0x75705483, 0x7570e9f7, 0x75939b79, 0x77246eea, 0x77aa845a,
    0x77eb1976, 0x7845c833, 0x785eda9f, 0x79259ac6, 0x794fffd3, 0x795a553b, 0x7a890c87, 0x7bd41e6f, 0x7c20a488, 0x7d431096,
    0x7d910c88, 0x7e462aec, 0x7eb78bc5, 0x7fb0f9cc, 0x80116e55, 0x805d8f10, 0x8073fb41, 0x8148c386, 0x814a6407, 0x82c20def,
    0x84fc20a8, 0x85bcbeed, 0x85be39be, 0x866be5da, 0x86795afc, 0x874c9bc2, 0x87c4912b, 0x892f1b11, 0x8a28644c, 0x8ac08784,
    0x8be1dc83, 0x8c570222, 0x8cb81681, 0x8cbb1281, 0x8d0cf489, 0x8d48fd33, 0x8d608ff1, 0x8de64860, 0x8deec911, 0x8eca95b0,
    0x8fa5bfc6, 0x90bb6343, 0x90c4ff07, 0x9233ba5e, 0x924525b6, 0x9377c44b, 0x95143768, 0x95786aeb, 0x960a3bb8, 0x964deabd,
    0x96853611, 0x96c92330, 0x981b6345, 0x983ba8fd, 0x98b9b49a, 0x9a7ec23c, 0x9a9019bc, 0x9b0df510, 0x9bbfb64c, 0x9c0e774c,
    0x9dc13f7c, 0x9e0b14c2, 0x9e5f49f1, 0x9e63d3eb, 0xa008b82c, 0xa00e9bb6, 0xa065f82a, 0xa0e3ab7f, 0xa111027a, 0xa16c65a6,
    0xa239ac32, 0xa3f3538a, 0xa4148d12, 0xa44b452a, 0xa49e0f7d, 0xa4a1d57e, 0xa4ad2aca, 0xa6c3459d, 0xa8c0c98e, 0xa90bda68,
    0xa9c5ba9e, 0xa9f7760a, 0xaa949876, 0xab67274f, 0xac58bf7e, 0xac70878e, 0xac89920d, 0xace68306, 0xad04b881, 0xae14c0c5,
    0xae6293fd, 0xaf0295ea, 0xaf7c31ec, 0xaf7c4358, 0xaff34718, 0xb05e2751, 0xb19d1d1c, 0xb2b56355, 0xb32aea33, 0xb341236f,
    0xb3749b39, 0xb3d79042, 0xb4333607, 0xb4db8520, 0xb4e0aa5f, 0xb55e9119, 0xb5dbd926, 0xb8ed7590, 0xb93c5532, 0xb99a4692,
    0xb9c3d96f, 0xba5dedee, 0xba841972, 0xbb36e0ee, 0xbc96a7e5, 0xbd3f844b, 0xbe7e6e4d, 0xbe7ef588, 0xbe906223, 0xbf7dcc43,
    0xc057654a, 0xc120c701, 0xc183fde2, 0xc22b0bd3, 0xc2dc6608, 0xc3d5de34, 0xc56221ac, 0xc603838c, 0xc62a212a, 0xc6a2c4f2,
    0xc6df8239, 0xc8027e7e, 0xc84b7b84, 0xc933e605, 0xc98dbea6, 0xcb17b540, 0xcc3ae982, 0xcd3c05e8, 0xcd9de464, 0xcdad26d9,
    0xcf237743, 0xcff57158, 0xd0a80a29, 0xd0fabda3, 0xd1181c95, 0xd24d2e65, 0xd2ba6a19, 0xd2d6addc, 0xd318b641, 0xd3933991,
    0xd3e033b7, 0xd3e631b2, 0xd3eb6f9d, 0xd418625e, 0xd450d996, 0xd489479d, 0xd4c4e6b3, 0xd4e4a45b, 0xd50a60df, 0xd57f5359,
    0xd628c6ad, 0xd71712c2, 0xd73595a6, 0xd76a707f, 0xd9e0e552, 0xda2aa669, 0xda607094, 0xdaf5042e, 0xdb343ca9, 0xdb53d7ff,
    0xdba01671, 0xdcca0177, 0xdd2c2b3b, 0xdd9e4400, 0xddb76582, 0xde13880b, 0xde43a4a7, 0xdebe4c3c, 0xdf2c750a, 0xe03dfe17,
    0xe07d65e0, 0xe11320f9, 0xe114e59a, 0xe176c1c8, 0xe2f7859b, 0xe3285a0d, 0xe3a0bac9, 0xe3bfb1ac, 0xe6190438, 0xe646752c,
    0xe68e11f7, 0xe6b80c40, 0xe6c55472, 0xe6de018f, 0xe72614a0, 0xe7a4b1f5, 0xe8752627, 0xe8ea14fc, 0xe91087d1, 0xe91d4563,
    0xe9e16d84, 0xeb2e04f0, 0xed820980, 0xee4632b2, 0xee557cc2, 0xee6777a4, 0xee7d5d51, 0xeebef1a2, 0xef0e2fa3, 0xef9f3dc2,
    0xefb569f5, 0xf1ea1f74, 0xf225a922, 0xf28477ce, 0xf301bb67, 0xf3a7176c, 0xf3b1d1ab, 0xf49f3c7d, 0xf55a8915, 0xf58f0e57,
    0xf634926d, 0xf665aa7a, 0xf6a0ea1c, 0xf6d94904, 0xf7474015, 0xf75a745a, 0xf77d2a3e, 0xf7ba2819, 0xf7df3bd4, 0xf8b27977,
    0xf9391309, 0xf977af0d, 0xf9c8d7fc, 0xf9cd9857, 0xfa7d6115, 0xfad87ee4, 0xfb653f49, 0xfc3062ec, 0xfcc27e2b, 0xfd12dc55,
    0xfd5446d9, 0xfdb508cb, 0xfde34ad2, 0xff4fb4a6
};

constexpr uint64_t N_ITEM_IN_SLOT = 0x5F92584040AFFA8Bull;  // (vehicle, u32 slot) -> u32 item (0 = empty)
constexpr uint64_t N_FIT_ITEM = 0xF8D9720AB9633C40ull;      // (vehicle, u32 item): fits a missing item in its slot
constexpr uint64_t N_ADD_ITEM = 0xBAF45734DD937C4Eull;       // ADD_VEHICLE_CUSTOM_ITEM (vehicle, u32): needs an appearance component
constexpr uint64_t N_FACTORY_PRESET = 0x6641A3E95C5A9BCFull;  // APPLY_FACTORY_PRESET (vehicle, u32 preset)
constexpr uint64_t N_HAS_PHYSICS = 0x4D5F4AE35AED4C0Eull;   // DOES_ENTITY_HAVE_PHYSICS (entity) -> bool

// A car being fitted: a copy of someone's car (its parts, then the tint) or a police build (the factory preset,
// then its police parts). Passes once it has streamed: >= 3 s after it was made and physics on, then +1.5 s,
// +2 s, +3 s, because the game rebuilds the car between passes. A part is only fitted where the slot holds
// something else or nothing (never on one that's already there: that takes it off).
struct VFit {
    bool active; Entity veh; uint64_t made, next; int pass;
    uint32_t slot[160], item[160]; int nParts;
    uint32_t preset; uint32_t add[24]; int nAdd;
    int tint[3]; bool hasTint;
};
VFit g_vfit[6];
void vfitPass(VFit& f) {
    int miss = 0;
    bool fitOk = nativeOk(N_ITEM_IN_SLOT) && nativeOk(N_FIT_ITEM);
    if (f.pass == 1 && f.preset && nativeOk(N_FACTORY_PRESET)) vh::invoke<void>(N_FACTORY_PRESET, f.veh, f.preset);
    if (f.pass == 2 && f.nAdd && nativeOk(N_ADD_ITEM)) {
        uint64_t app = vehAppearance(f.veh);  // ADD crashes without one
        int added = 0;
        for (int i = 0; app && i < f.nAdd; ++i)
            if (vehAllows(app, f.add[i])) { vh::invoke<void>(N_ADD_ITEM, f.veh, f.add[i]); ++added; }
        char m[120]; scpy(m, "ViceNet: police build: ", sizeof m); appendU(m, sizeof m, uint64_t(added)); appendS(m, sizeof m, " of ");
        appendU(m, sizeof m, uint64_t(f.nAdd)); appendS(m, sizeof m, app ? " police parts added" : " police parts added (no appearance component)");
        logLine(m);
    }
    for (int i = 0; fitOk && i < f.nParts; ++i) {
        uint32_t cur = vh::invoke<uint32_t>(N_ITEM_IN_SLOT, f.veh, f.slot[i]);
        if (cur != f.item[i]) { ++miss; vh::invoke<void>(N_FIT_ITEM, f.veh, f.item[i]); }
    }
    if (f.hasTint && (f.pass == 1 || f.pass == 3) && nativeOk(N_VEH_TINT)) vh::invoke<void>(N_VEH_TINT, f.veh, f.tint[0], f.tint[1], f.tint[2]);
    if (f.nParts) {
        char m[140]; scpy(m, "ViceNet: car copy pass ", sizeof m); appendU(m, sizeof m, uint64_t(f.pass)); appendS(m, sizeof m, ": ");
        appendU(m, sizeof m, uint64_t(miss)); appendS(m, sizeof m, " of "); appendU(m, sizeof m, uint64_t(f.nParts)); appendS(m, sizeof m, " parts differed, fitted");
        logLine(m);
    }
}
void vfitTick() {
    uint64_t now = nowMs();
    for (auto& f : g_vfit) {
        if (!f.active || now < f.next) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(f.veh) || now - f.made > 60000) { f.active = false; continue; }
        if (f.pass == 0) {
            if (now - f.made < 3000 || (nativeOk(N_HAS_PHYSICS) && !vh::invoke<bool>(N_HAS_PHYSICS, f.veh))) { f.next = now + 250; continue; }
        }
        ++f.pass;
        vfitPass(f);
        static const int gap[5] = {0, 1500, 2000, 3000, 0};
        if (f.pass >= 4) f.active = false;
        else f.next = now + uint64_t(gap[f.pass]);
    }
}

// ---------------------------------------------------------------- (2.0.21) blip names and lip sync on the face rig
// Layout facts from VIper's verified layout for this build (viper-layout game.rs): functions at RVAs, each checked
// byte for byte before ViceNet ever calls it; anything that doesn't match switches the feature off for the session.
const NhSite g_mmSites[] = {
    {"BLIP_MGR_READ", 0x00C1A840u, {0x48, 0x8b, 0x05, 0x89, 0x03, 0xd8, 0x08, 0xc3}, 8},
    {"BLIP_FROM_ID", 0x00C1A850u, {0x56, 0x48, 0x83, 0xec, 0x30, 0x48, 0x8d, 0x74, 0x24, 0x28, 0x49, 0x89, 0xf0, 0xe8, 0x0e, 0x00, 0x00, 0x00, 0x48, 0x8b, 0x06, 0x48, 0x83, 0xc4}, 24},
    {"BLIP_SET_NAME", 0x00C1B770u, {0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x20, 0x8a, 0x81, 0x4b, 0x01, 0x00, 0x00, 0x48, 0x89, 0xd7, 0x48, 0x89, 0xce, 0x3c, 0x01, 0x74, 0x4b, 0xb9}, 24},
    {"BLIP_NAME_FROM_TEXT", 0x0375E010u, {0x41, 0x56, 0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x28, 0x48, 0x89, 0xd6, 0x48, 0x89, 0xcf, 0x31, 0xc9, 0xba, 0xff, 0xff, 0xff, 0xff, 0x44, 0x89}, 24},
    {"BLIP_NAME_FREE", 0x00C1B950u, {0x56, 0x48, 0x83, 0xec, 0x20, 0x31, 0xd2, 0x48, 0x89, 0xce, 0xe8, 0x11, 0x00, 0x00, 0x00, 0x48, 0x8b, 0x0e, 0x48, 0x83, 0xc4, 0x20, 0x5e, 0xe9}, 24},
    {"SCRIPT_HANDLE_TO_ENTITY", 0x00350170u, {0x56, 0x48, 0x83, 0xec, 0x20, 0xe8, 0x56, 0x71, 0x0e, 0x00, 0x48, 0x85, 0xc0, 0x74, 0x1e, 0x48, 0x89, 0xc6, 0x48, 0x8b, 0x00, 0xba, 0x14, 0x96}, 24},
    {"CPED_GET_SKELETON", 0x04E258A0u, {0x56, 0x48, 0x83, 0xec, 0x20, 0x48, 0x89, 0xce, 0xe8, 0x43, 0x00, 0x00, 0x00, 0x48, 0x85, 0xc0}, 16},
    {"SKEL_CONVERT_BONE_ID_TO_IDX", 0x000746E0u, {0x41, 0x57, 0x41, 0x56, 0x41, 0x55, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x38}, 16},
};
constexpr uint32_t MM_BLIP_MGR = 0x0999ABD0u;
bool g_mmChecked, g_mmBlipName, g_mmFace, g_faceBroken;
uint8_t* g_mmBase;
void mmCheck() {
    if (g_mmChecked) return;
    g_mmChecked = true;
    g_mmBase = vhsGameBase();
    bool ok[8] = {};
    char why[64] = "";
    if (g_mmBase && getGameVersion() == kVhsBuild) {
        for (int i = 0; i < 8; ++i) {
            const NhSite& st = g_mmSites[i];
            uint8_t* a = g_mmBase + st.rva;
            ok[i] = readable(uint64_t(a), size_t(st.n));
            for (int k = 0; ok[i] && k < st.n; ++k) if (a[k] != st.b[k]) ok[i] = false;
            if (!ok[i] && !why[0]) scpy(why, st.name, sizeof why);
        }
    } else scpy(why, g_mmBase ? "not game build 1.0.2.1" : "game image not found", sizeof why);
    g_mmBlipName = ok[0] && ok[1] && ok[2] && ok[3] && ok[4];
    g_mmFace = ok[5] && ok[6] && ok[7];
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"mmem\""); o.kb("blipnames", g_mmBlipName); o.kb("face", g_mmFace); o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
bool blipName(int id, const char* text) {
    mmCheck();
    if (!g_mmBlipName || id == 0 || !text || !*text) return false;
    bool done = false;
    __try {
        uint64_t mgr = *reinterpret_cast<const uint64_t*>(g_mmBase + MM_BLIP_MGR);
        if (!readable(mgr, 16)) return false;
        auto fromId = reinterpret_cast<uint64_t (*)(uint64_t, uint32_t)>(g_mmBase + 0x00C1A850u);
        uint64_t b = fromId(mgr, uint32_t(id));
        if (!readable(b, 336) || *reinterpret_cast<const uint32_t*>(b + 320) != uint32_t(id)) return false;  // blip+320: its id
        alignas(16) uint8_t name[32] = {};
        char t[124]; scpy(t, text, sizeof t);
        reinterpret_cast<void* (*)(void*, const char*, uint8_t)>(g_mmBase + 0x0375E010u)(name, t, 1);
        reinterpret_cast<void (*)(uint64_t, void*)>(g_mmBase + 0x00C1B770u)(b, name);
        reinterpret_cast<void (*)(void*)>(g_mmBase + 0x00C1B950u)(name);
        done = true;
    } __except (1) { g_mmBlipName = false; }
    return done;
}

uint64_t blipPtr(int id) {  // the live blip with this id (0: none / not available)
    mmCheck();
    if (!g_mmBlipName || id == 0) return 0;
    uint64_t mgr = *reinterpret_cast<const uint64_t*>(g_mmBase + MM_BLIP_MGR);
    if (!readable(mgr, 16)) return 0;
    uint64_t b = reinterpret_cast<uint64_t (*)(uint64_t, uint32_t)>(g_mmBase + 0x00C1A850u)(mgr, uint32_t(id));
    if (!readable(b, 336) || *reinterpret_cast<const uint32_t*>(b + 320) != uint32_t(id)) return 0;
    if (*reinterpret_cast<const uint8_t*>(b + 330)) return 0;  // marked for removal
    return b;
}
bool blipLive(int id) {
    if (id == 0) return false;
    bool live = true;
    __try {
        mmCheck();
        if (g_mmBlipName) live = blipPtr(id) != 0;
        else if (nativeOk(N_BLIP_EXISTS)) live = vh::invoke<bool>(N_BLIP_EXISTS, id);
    } __except (1) { g_mmBlipName = false; }
    return live;
}
bool blipMove(int id, const Vector3& p) {
    bool ok = false;
    __try {
        uint64_t b = blipPtr(id);
        if (b) {
            uint64_t prov = *reinterpret_cast<const uint64_t*>(b + 176);
            if (readable(prov, 32) && *reinterpret_cast<const uint16_t*>(prov + 8) == 0x168) {
                float* f = reinterpret_cast<float*>(prov + 16);
                f[0] = p.x; f[1] = p.y; f[2] = p.z; f[3] = 0.f;
                ok = true;
            }
        }
    } __except (1) { g_mmBlipName = false; }
    return ok;
}

// Lip sync on the face rig (VIper facial.rs facts: crSkeleton buffer = local[active] | root | object[active] |
// bone-to-slot i16[total], 48-byte transforms {quat, translation, scale}; sub-skeleton data (bones +0x28, parent
// i16s +0x40, bone count +0x6C) at skeleton +0x18 (count at +0x14); active bones +0x1D8, total +0x1D4, primary +0x1D0;
// the jaw is FB_Jaw (or FB_Retargeting_Jaw), opened by a pitch turn of up to ~0.4 rad).
// The companion sends the loudness of the line it plays (JAW <ped> <ms per step> <levels 0-f>); every frame the jaw
// turns by that much on top of what the animation put there, and the jaw's children (lips, chin, tongue) follow.
struct Xf { float r[4]; float t[4]; float s[4]; };
void qmul(const float* a, const float* b, float* o) {
    float x = a[3] * b[0] + a[0] * b[3] + a[1] * b[2] - a[2] * b[1];
    float y = a[3] * b[1] - a[0] * b[2] + a[1] * b[3] + a[2] * b[0];
    float z = a[3] * b[2] + a[0] * b[1] - a[1] * b[0] + a[2] * b[3];
    float w = a[3] * b[3] - a[0] * b[0] - a[1] * b[1] - a[2] * b[2];
    float l = __builtin_sqrtf(x * x + y * y + z * z + w * w); if (l < 1e-6f) l = 1;
    o[0] = x / l; o[1] = y / l; o[2] = z / l; o[3] = w / l;
}
void qrot(const float* q, const float* v, float* o) {  // v' = v + 2w(q x v) + 2 q x (q x v)
    float cx = q[1] * v[2] - q[2] * v[1], cy = q[2] * v[0] - q[0] * v[2], cz = q[0] * v[1] - q[1] * v[0];
    float dx = q[1] * cz - q[2] * cy, dy = q[2] * cx - q[0] * cz, dz = q[0] * cy - q[1] * cx;
    o[0] = v[0] + 2 * (q[3] * cx + dx); o[1] = v[1] + 2 * (q[3] * cy + dy); o[2] = v[2] + 2 * (q[3] * cz + dz);
}
void compose(const Xf& p, const Xf& l, Xf& o) {
    qmul(p.r, l.r, o.r);
    float lt[3] = {l.t[0] * p.s[0], l.t[1] * p.s[1], l.t[2] * p.s[2]}, rt[3];
    qrot(p.r, lt, rt);
    o.t[0] = p.t[0] + rt[0]; o.t[1] = p.t[1] + rt[1]; o.t[2] = p.t[2] + rt[2]; o.t[3] = l.t[3];
    o.s[0] = p.s[0] * l.s[0]; o.s[1] = p.s[1] * l.s[1]; o.s[2] = p.s[2] * l.s[2]; o.s[3] = l.s[3];
}
bool xfOk(const Xf& x) {
    float l = x.r[0] * x.r[0] + x.r[1] * x.r[1] + x.r[2] * x.r[2] + x.r[3] * x.r[3];
    for (int i = 0; i < 3; ++i) if (!(x.t[i] == x.t[i]) || x.t[i] > 1e4f || x.t[i] < -1e4f) return false;
    return l > 0.5f && l < 1.5f;
}
struct JawRig {
    Entity p; uint8_t lv[1600]; int n, step; uint64_t start, until; float cur; bool on, restore;
    uint64_t skel; int jaw; int kids[24]; int nk; Xf base, wrote; bool haveWrote;
    uint8_t sh[1600]; int nsh; float mood[6]; float strength; float gw[9]; float face; uint64_t armed;  // (2.1.71)
    uint64_t lastT; float jawK;  // (2.2.4) time-based easing; the jaw's share for the shape, eased too
};
JawRig g_jaw[4];

// ---- (2.1.71) lip sync through the game's FaceEngine (issue #38's findings, after VISF's method; facts only)
// Writing bones doesn't move GTA VI lips: the skeleton is posed again after animation. FaceEngine reads its face
// controls from each ped's animation frame in crExpressions::ProcessAll (RVA 0x0011B580, args exprs, frame_proxy,
// ...; [frame_proxy+8] = the ped's skeleton, [frame_proxy+0x20] = crFrame {values, desc}; desc: DOF entries at
// [desc], count u32 at desc+0x30; entry = {u32 id, u32 track, u8 format, u8 pad, u16 dword offset}, sorted by
// (track, id)). The hook (through VISE, ABI 1.6) writes the speaking ped's controls into that frame right before
// the game evaluates it, so the game itself moves jaw, lips, teeth and tongue. Values come from the main thread
// (jawTick) through a seqlock per slot; the hook only reads them. Peds whose frame has no FaceEngine jaw control
// keep the old bone jaw.
enum { FG_UPPER, FG_LOWER, FG_FUNNEL, FG_PUSH, FG_PUCKER, FG_SMILE, FG_STRETCH, FG_BITE, FG_SEAL,  // mouth (9)
       FG_LID, FG_SQUINT, FG_BROW, FG_FURROW, FG_CHEEK, FG_NOSE, FG_N };                          // mood (6)
struct FaceCtl { uint32_t id; uint8_t g; float k; };
const FaceCtl kFaceCtl[] = {
    {0x69C86D97u, FG_UPPER, 1}, {0x9E7C5DA4u, FG_UPPER, 1}, {0x3F1E068Au, FG_LOWER, 1}, {0x56833078u, FG_LOWER, 1},
    {0xEC2033EFu, FG_FUNNEL, 1}, {0x8004659Du, FG_FUNNEL, 1}, {0xC560CD5Au, FG_FUNNEL, 1}, {0x3CCC960Bu, FG_FUNNEL, 1},
    {0x2D4DB96Cu, FG_PUSH, 1}, {0x7B67F060u, FG_PUSH, 1}, {0xFAD2D740u, FG_PUSH, 1}, {0xFE27E5DDu, FG_PUSH, 1},
    {0xEA1ACBAFu, FG_PUCKER, 1}, {0xC20A6996u, FG_PUCKER, 1}, {0xBC11FCBEu, FG_PUCKER, 1}, {0x19D649D2u, FG_PUCKER, 1},
    {0x922D157Au, FG_SMILE, 1}, {0xDAA5FD3Fu, FG_SMILE, 1}, {0xD7BEE4C8u, FG_STRETCH, 1}, {0xDC5215F2u, FG_STRETCH, 1},
    {0x993E9DFDu, FG_BITE, 1}, {0xA5B32220u, FG_BITE, 1}, {0x960E1EE5u, FG_BITE, -0.78f},
    {0x2B0AAF63u, FG_SEAL, 1}, {0x5919A1A2u, FG_SEAL, 1}, {0x7C41602Eu, FG_SEAL, 1}, {0x9443172Bu, FG_SEAL, 1},
    {0x3CAA0E93u, FG_LID, 1}, {0xA2DB6D0Au, FG_LID, 1}, {0x91D29CB2u, FG_SQUINT, 1}, {0x9DEFBF9Bu, FG_SQUINT, 1},
    {0x0F6B4EC1u, FG_BROW, 1}, {0x5992383Au, FG_BROW, 1}, {0x1EE05830u, FG_FURROW, 1}, {0x1F12B8C4u, FG_FURROW, 1},
    {0xD280E051u, FG_CHEEK, 1}, {0xD94D3CADu, FG_CHEEK, 1}, {0xD5FD2521u, FG_NOSE, 1}, {0xDDC94A1Cu, FG_NOSE, 1},
};
constexpr uint32_t FT_FACIAL = 0x364D3BDBu, FT_GENERIC = 0x2DEEFADDu, FD_JAW = 0xFFA72C3Eu;
const uint32_t kFaceOn[2] = {0xFA019324u, 0x37FA9CFDu};
// mouth shapes (codes the companion sends per step): weights of the 9 mouth groups, and how far the jaw may open
struct MouthShape { char c; float w[9]; float jaw; };
const MouthShape kShapes[] = {
    //      upper lower funnel push pucker smile stretch bite seal   jaw
    {'0', {0, 0, 0, 0, 0, 0, 0, 0, 0}, 1.0f},                                     // rest: the jaw alone
    {'a', {0.30f, 0.40f, 0, 0, 0, 0, 0.10f, 0, 0}, 1.0f},                         // aei: open
    {'o', {0.20f, 0.30f, 0.60f, 0, 0.20f, 0, 0, 0, 0}, 0.8f},                     // o: rounded
    {'e', {0.25f, 0.30f, 0, 0, 0, 0.45f, 0.35f, 0, 0}, 0.55f},                    // ee: wide
    {'m', {0, 0, 0, 0, 0, 0, 0, 0, 0.90f}, 0.0f},                                 // b m p: lips shut
    {'f', {0.35f, 0, 0, 0, 0, 0, 0, 0.70f, 0}, 0.25f},                            // f v: lower lip to the teeth
    {'w', {0, 0, 0.30f, 0.40f, 0.70f, 0, 0, 0, 0}, 0.35f},                        // w q u: puckered
    {'c', {0.30f, 0.30f, 0.40f, 0.50f, 0, 0, 0, 0, 0}, 0.40f},                    // ch j sh: pushed out
    {'s', {0.20f, 0.25f, 0, 0, 0, 0, 0.15f, 0, 0}, 0.45f},                        // other consonants, r, l, th
};
const MouthShape& shapeOf(uint8_t c) { for (auto& m : kShapes) if (m.c == char(c)) return m; return kShapes[0]; }
struct FaceShare { volatile uint64_t skel; volatile uint32_t seq; float jaw, face, g[FG_N]; volatile uint32_t hits; };
FaceShare g_fs[4];
volatile bool g_faceAny;        // any slot live (the hook does nothing else when not)
bool g_faceHooked; vise_handle_t g_faceHook;
extern "C" void* g_faceOrig;
void* g_faceOrig;
struct DofE { uint32_t id, track; uint8_t fmt, pad; uint16_t off; };
float* faceDof(uint8_t* vals, const DofE* e, uint32_t n, uint32_t track, uint32_t id, uint8_t* fmt) {
    uint64_t key = (uint64_t(track) << 32) | id;
    uint32_t lo = 0, hi = n;
    while (lo < hi) {
        uint32_t mid = lo + (hi - lo) / 2;
        uint64_t k = (uint64_t(e[mid].track) << 32) | e[mid].id;
        if (k < key) lo = mid + 1; else if (k > key) hi = mid;
        else { *fmt = e[mid].fmt; return (e[mid].fmt == 3 || e[mid].fmt == 4) ? reinterpret_cast<float*>(vals + uint32_t(e[mid].off) * 4) : nullptr; }
    }
    return nullptr;
}
extern "C" void vnFacePre(uint64_t, uint64_t fp) {
    if (!g_faceAny || !fp) return;
    __try {
        uint64_t sk = *reinterpret_cast<const uint64_t*>(fp + 8);
        if (!sk) return;
        for (int i = 0; i < 4; ++i) {
            FaceShare& f = g_fs[i];
            if (f.skel != sk) continue;
            uint32_t s1 = __atomic_load_n(&f.seq, __ATOMIC_ACQUIRE);
            if (s1 & 1) return;
            float jaw = f.jaw, face = f.face, g[FG_N];
            for (int k = 0; k < FG_N; ++k) g[k] = f.g[k];
            __atomic_thread_fence(__ATOMIC_ACQUIRE);
            if (__atomic_load_n(&f.seq, __ATOMIC_ACQUIRE) != s1 || face <= 0.001f) return;
            uint64_t fr = *reinterpret_cast<const uint64_t*>(fp + 0x20);
            if (!fr) return;
            uint8_t* vals = *reinterpret_cast<uint8_t* const*>(fr);
            uint64_t desc = *reinterpret_cast<const uint64_t*>(fr + 8);
            if (!vals || !desc) return;
            const DofE* e = *reinterpret_cast<const DofE* const*>(desc);
            uint32_t n = *reinterpret_cast<const uint32_t*>(desc + 0x30);
            if (!e || n == 0 || n > 16384) return;
            uint8_t fmt = 0;
            float* jv = faceDof(vals, e, n, FT_FACIAL, FD_JAW, &fmt);
            if (!jv) return;  // no FaceEngine jaw on this ped: the bone jaw does it
            for (uint32_t id : kFaceOn) if (float* v = faceDof(vals, e, n, FT_GENERIC, id, &fmt)) *v += (1.f - *v) * face;
            float* y = fmt == 3 ? jv + 1 : jv;
            *y += (jaw - *y) * face;
            for (const FaceCtl& c : kFaceCtl) {
                float* v = faceDof(vals, e, n, FT_FACIAL, c.id, &fmt);
                if (!v) continue;
                float t = g[c.g] * c.k;
                if (c.g >= FG_LID) { float m = t * face; if (t >= 0 ? m > *v : m < *v) *v = m; }  // mood: the game's blinks stay
                else *v += (t - *v) * face;
            }
            __atomic_fetch_add(&f.hits, 1u, __ATOMIC_RELAXED);
            return;
        }
    } __except (1) {}
}
__asm__(
    ".text\n"
    ".globl vnFaceDetour\n"
    "vnFaceDetour:\n"
    ".intel_syntax noprefix\n"
    "  push rcx\n  push rdx\n  push r8\n  push r9\n"
    "  sub rsp, 0x68\n"
    "  movdqu [rsp+0x20], xmm0\n  movdqu [rsp+0x30], xmm1\n  movdqu [rsp+0x40], xmm2\n  movdqu [rsp+0x50], xmm3\n"
    "  call vnFacePre\n"
    "  movdqu xmm0, [rsp+0x20]\n  movdqu xmm1, [rsp+0x30]\n  movdqu xmm2, [rsp+0x40]\n  movdqu xmm3, [rsp+0x50]\n"
    "  add rsp, 0x68\n"
    "  pop r9\n  pop r8\n  pop rdx\n  pop rcx\n"
    "  jmp qword ptr [rip+g_faceOrig]\n"
    ".att_syntax prefix\n");
extern "C" void vnFaceDetour();
void facePublish(int i, uint64_t sk, float jaw, float face, const float* g) {
    FaceShare& f = g_fs[i];
    __atomic_fetch_add(&f.seq, 1u, __ATOMIC_ACQ_REL);
    f.skel = sk; f.jaw = jaw; f.face = face;
    for (int k = 0; k < FG_N; ++k) f.g[k] = g[k];
    __atomic_fetch_add(&f.seq, 1u, __ATOMIC_ACQ_REL);
}
void faceOff(int i) { FaceShare& f = g_fs[i]; __atomic_fetch_add(&f.seq, 1u, __ATOMIC_ACQ_REL); f.skel = 0; f.face = 0; __atomic_fetch_add(&f.seq, 1u, __ATOMIC_ACQ_REL); }
constexpr uint32_t BONE_FB_JAW = 0x067C5ECAu, BONE_RT_JAW = 0x1BF67716u;
struct SkelView { uint8_t* buf; int active, total, primary; int nsub; uint64_t base[8]; int cnt[8]; const int16_t* par[8]; };
bool skelView(uint64_t sk, SkelView& v) {
    if (!readable(sk, 0x1E0)) return false;
    v.buf = *reinterpret_cast<uint8_t* const*>(sk);
    v.active = *reinterpret_cast<const int32_t*>(sk + 0x1D8); v.total = int(*reinterpret_cast<const uint32_t*>(sk + 0x1D4));
    v.primary = *reinterpret_cast<const int32_t*>(sk + 0x1D0);
    if (v.active <= 0 || v.active > 4096 || v.total <= 0 || v.total > 4096) return false;
    if (v.primary <= 0 || v.primary > v.total) v.primary = v.total;
    if (!readable(uint64_t(v.buf), size_t(48 * (2 * v.active + 1) + 2 * v.total))) return false;
    int ns = *reinterpret_cast<const int32_t*>(sk + 0x14); if (ns < 0) ns = 0; if (ns > 8) ns = 8;
    v.nsub = 0; int b = 0;
    for (int i = 0; i < ns; ++i) {
        uint64_t sd = *reinterpret_cast<const uint64_t*>(sk + 0x18 + i * 8);
        if (!readable(sd, 0x70)) continue;
        int c = *reinterpret_cast<const uint16_t*>(sd + 0x6C);
        uint64_t pp = *reinterpret_cast<const uint64_t*>(sd + 0x40);
        if (c <= 0 || c > 4096) continue;
        v.base[v.nsub] = uint64_t(b); v.cnt[v.nsub] = c; v.par[v.nsub] = readable(pp, size_t(c) * 2) ? reinterpret_cast<const int16_t*>(pp) : nullptr;
        ++v.nsub; b += c;
    }
    return true;
}
int skParent(const SkelView& v, int bone) {
    for (int i = 0; i < v.nsub; ++i) if (bone >= int(v.base[i]) && bone < int(v.base[i]) + v.cnt[i]) {
        if (!v.par[i]) return -1;
        int p = v.par[i][bone - int(v.base[i])];
        if (p < 0) return -1;
        p += int(v.base[i]);
        return (p < v.total && p != bone) ? p : -1;
    }
    return -1;
}
int skSlot(const SkelView& v, int bone) {
    if (bone < 0 || bone >= v.total) return -1;
    int16_t sl; memcpy(&sl, v.buf + 48 * (2 * v.active + 1) + bone * 2, 2);
    return (sl >= 0 && sl < v.active) ? sl : -1;
}
Xf* skLocal(const SkelView& v, int slot) { return reinterpret_cast<Xf*>(v.buf + 48 * slot); }
Xf* skObject(const SkelView& v, int slot) { return reinterpret_cast<Xf*>(v.buf + 48 * (v.active + 1 + slot)); }
bool skRecompute(const SkelView& v, int bone) {  // object[bone] = object[parent] . local[bone]
    int sl = skSlot(v, bone), pb = skParent(v, bone);
    if (sl < 0 || pb < 0) return false;
    int ps = skSlot(v, pb); if (ps < 0) return false;
    Xf po, lo, o; memcpy(&po, skObject(v, ps), 48); memcpy(&lo, skLocal(v, sl), 48);
    if (!xfOk(po) || !xfOk(lo)) return false;
    compose(po, lo, o); memcpy(skObject(v, sl), &o, 48);
    return true;
}
void jawResolve(JawRig& j, uint64_t sk, const SkelView& v) {
    j.skel = sk; j.jaw = -1; j.nk = 0; j.haveWrote = false;
    auto conv = reinterpret_cast<uint8_t (*)(uint64_t, uint32_t, int32_t*)>(g_mmBase + 0x000746E0u);
    int32_t idx = -1;
    if (!conv(sk, BONE_FB_JAW, &idx) || idx < 0) { idx = -1; if (!conv(sk, BONE_RT_JAW, &idx) || idx < 0) idx = -1; }
    if (idx < 0 || skSlot(v, idx) < 0) return;
    j.jaw = idx;
    // the jaw's descendants (lower lip, chin, tongue...), parents before children
    int depth[24];
    for (int b = 0; b < v.total && j.nk < 24; ++b) {
        if (b == idx) continue;
        int d = 0, x = b; bool under = false;
        while (d < 12) { x = skParent(v, x); if (x < 0) break; ++d; if (x == idx) { under = true; break; } }
        if (!under || skSlot(v, b) < 0) continue;
        int k = j.nk++; j.kids[k] = b; depth[k] = d;
        while (k > 0 && depth[k - 1] > depth[k]) { int t = j.kids[k]; j.kids[k] = j.kids[k - 1]; j.kids[k - 1] = t; t = depth[k]; depth[k] = depth[k - 1]; depth[k - 1] = t; --k; }
    }
}
bool pairMouth(const Entity& p);  // kissing right now: the kiss has the mouth, not the lip sync
void jawTick(uint64_t now) {
    if (g_faceBroken) return;
    bool any = false; for (auto& j : g_jaw) if (j.on) any = true;
    if (!any) { g_faceAny = false; return; }
    mmCheck();
    if (!g_mmFace) { for (auto& j : g_jaw) j.on = false; for (int i = 0; i < 4; ++i) faceOff(i); g_faceAny = false; return; }
    __try {
        bool faceLive = false;
        for (int ji = 0; ji < 4; ++ji) {
            JawRig& j = g_jaw[ji];
            if (!j.on) { if (g_fs[ji].skel) faceOff(ji); continue; }
            uint64_t ent = reinterpret_cast<uint64_t (*)(const Entity*)>(g_mmBase + 0x00350170u)(&j.p);
            if (!ent) { j.on = false; faceOff(ji); continue; }
            uint64_t sk = reinterpret_cast<uint64_t (*)(uint64_t)>(g_mmBase + 0x04E258A0u)(ent);
            // (2.1.71) FaceEngine: while the hook writes this ped's frame (or for the first 0.5 s, to find out)
            if (g_faceHooked && sk && (g_fs[ji].hits > 0 || now < j.armed + 500)) {
                // (2.2.4) smoother: each 40 ms step blends into the next (no jump from one mouth shape to the next at
                // the step boundary), and the easing goes by time, not by frame (at a high frame rate 0.45 a frame
                // was a snap: the "robotic" look). The lip corners (smile, stretch) ease slowest and widen a little
                // as the mouth opens, the way lips move in speech.
                float dt = j.lastT ? float(now - j.lastT) : 16.f;
                dt = dt < 1.f ? 1.f : (dt > 100.f ? 100.f : dt);
                j.lastT = now;
                auto ease = [dt](float tau) { return dt / (tau + dt); };
                float target = 0, f = 0;
                int k = -1;
                bool ended = now >= j.until;
                if (!ended && j.step > 0 && now >= j.start && !pairMouth(j.p)) {
                    float pos = float(now - j.start) / float(j.step);
                    k = int(pos); f = pos - float(k);
                    if (k >= 0 && k < j.n) {
                        float a = float(j.lv[k]) / 15.f, b = k + 1 < j.n ? float(j.lv[k + 1]) / 15.f : 0.f;
                        float sm = f * f * (3.f - 2.f * f);
                        target = a + (b - a) * sm;
                        f = sm;
                    } else k = -1;
                }
                j.cur += (target - j.cur) * ease(target > j.cur ? 28.f : 60.f);
                const MouthShape& ms = shapeOf(k >= 0 && k < j.nsh ? j.sh[k] : '0');
                const MouthShape& mn = shapeOf(k >= 0 && k + 1 < j.nsh ? j.sh[k + 1] : '0');
                auto gate = [](const MouthShape& m, float lvl) { return 0.35f + 0.65f * (lvl > 0.08f || m.c == 'm' || m.c == 'f' ? 1.f : 0.f); };
                float lvA = k >= 0 ? float(j.lv[k]) / 15.f : 0.f, lvB = k >= 0 && k + 1 < j.n ? float(j.lv[k + 1]) / 15.f : 0.f;
                for (int g = 0; g < 9; ++g) {
                    float t = k >= 0 ? ms.w[g] * gate(ms, lvA) * (1.f - f) + mn.w[g] * gate(mn, lvB) * f : 0.f;
                    if (g == FG_STRETCH) t += 0.10f * j.cur;  // corners widen a touch with the open mouth
                    if (g == FG_SMILE) t += 0.04f * j.cur;
                    float tau = (g == FG_SMILE || g == FG_STRETCH) ? 110.f : (g == FG_SEAL ? 35.f : 55.f);  // lips shut quickly on m b p
                    j.gw[g] += (t - j.gw[g]) * ease(tau);
                }
                float jk = k >= 0 ? ms.jaw * (1.f - f) + mn.jaw * f : 1.f;
                j.jawK += (jk - j.jawK) * ease(45.f);
                bool live = !ended || j.cur > 0.02f;
                j.face += ((live ? 1.f : 0.f) - j.face) * ease(live ? 50.f : 90.f);
                float g[FG_N];
                for (int q = 0; q < 9; ++q) g[q] = j.gw[q] * j.strength;
                for (int q = 0; q < 6; ++q) g[9 + q] = j.mood[q];
                float jawOpen = -(j.cur * j.jawK * 0.7f * j.strength);
                if (jawOpen < -1.f) jawOpen = -1.f;
                if (ended && j.face < 0.02f) { j.on = false; faceOff(ji); continue; }
                facePublish(ji, sk, jawOpen, j.face, g);
                faceLive = true;
                continue;
            }
            if (g_fs[ji].skel) faceOff(ji);
            SkelView v;
            if (!sk || !skelView(sk, v)) { j.on = false; continue; }
            if (sk != j.skel) jawResolve(j, sk, v);
            if (j.jaw < 0) { j.on = false; continue; }
            int sl = skSlot(v, j.jaw);
            if (sl < 0) { j.on = false; continue; }
            // loudness now (attack fast, release slower)
            float target = 0;
            bool ended = now >= j.until;
            if (!ended && j.step > 0 && now >= j.start && !pairMouth(j.p)) { int k = int((now - j.start) / uint64_t(j.step)); if (k >= 0 && k < j.n) target = float(j.lv[k]) / 15.f; }
            j.cur += (target - j.cur) * (target > j.cur ? 0.6f : 0.35f);
            Xf* L = skLocal(v, sl);
            Xf curL; memcpy(&curL, L, 48);
            if (!xfOk(curL)) { j.on = false; continue; }
            // the animation rewrote the jaw this frame unless it still holds what ViceNet wrote last frame
            bool same = j.haveWrote; for (int b = 0; same && b < 12; ++b) if (reinterpret_cast<const uint32_t*>(&curL)[b] != reinterpret_cast<const uint32_t*>(&j.wrote)[b]) same = false;
            if (!same) j.base = curL;
            if (ended && j.cur < 0.02f) {  // done: the jaw back as it was
                memcpy(L, &j.base, 48);
                skRecompute(v, j.jaw); for (int k = 0; k < j.nk; ++k) skRecompute(v, j.kids[k]);
                j.on = false; j.haveWrote = false;
                continue;
            }
            float a = j.cur * 0.36f;  // radians
            float q[4] = {fsin(a * 0.5f), 0.f, 0.f, fsin(a * 0.5f + 1.5707963f)};
            Xf nl = j.base;
            qmul(j.base.r, q, nl.r);
            nl.t[2] = j.base.t[2] - 0.006f * j.cur;
            memcpy(L, &nl, 48);
            j.wrote = nl; j.haveWrote = true;
            skRecompute(v, j.jaw);
            for (int k = 0; k < j.nk; ++k) skRecompute(v, j.kids[k]);
        }
        g_faceAny = faceLive;
    } __except (1) {
        g_faceBroken = true; g_faceAny = false;
        for (int i = 0; i < 4; ++i) faceOff(i);
        for (auto& j : g_jaw) j.on = false;
        Out& o = g_out; o.reset(); o.raw("{\"t\":\"mmem\",\"face_fault\":true}"); sendLine();
    }
}
void jawSet(const Entity& p, int step, const char* lv, const char* sh, const char* mood, int delay, int strength) {
    JawRig* slot = nullptr;
    for (auto& j : g_jaw) if (j.on && j.p == p) slot = &j;
    if (step <= 0 || !*lv) {  // stop: let it ease shut
        if (slot) slot->until = nowMs();
        return;
    }
    if (!slot) for (auto& j : g_jaw) if (!j.on) { slot = &j; break; }
    if (!slot) return;
    bool fresh = !(slot->on && slot->p == p);
    if (fresh) { slot->skel = 0; slot->cur = 0; slot->haveWrote = false; slot->face = 0; for (float& w : slot->gw) w = 0; slot->lastT = 0; slot->jawK = 1.f; }
    slot->p = p; slot->step = step; slot->n = 0;
    for (; lv[slot->n] && slot->n < int(sizeof(slot->lv)); ++slot->n) {
        char c = lv[slot->n];
        slot->lv[slot->n] = uint8_t(c >= '0' && c <= '9' ? c - '0' : (c >= 'a' && c <= 'f' ? c - 'a' + 10 : 0));
    }
    // (2.1.71) mouth shapes per step, the mood face (6 hex digits) and the start delay (VISE starts the WAV a
    // little after it's asked to)
    slot->nsh = 0;
    if (sh && sh[0] != '-') for (; sh[slot->nsh] && slot->nsh < int(sizeof(slot->sh)); ++slot->nsh) slot->sh[slot->nsh] = uint8_t(sh[slot->nsh]);
    for (int q = 0; q < 6; ++q) {
        char c = mood && mood[0] != '-' ? mood[q] : 0; if (!c) { for (; q < 6; ++q) slot->mood[q] = 0; break; }
        slot->mood[q] = float(c >= '0' && c <= '9' ? c - '0' : (c >= 'a' && c <= 'f' ? c - 'a' + 10 : 0)) / 15.f;
    }
    if (delay < 0) delay = 0; if (delay > 1000) delay = 1000;
    slot->strength = strength > 0 && strength <= 200 ? float(strength) / 100.f : 1.f;
    uint64_t now = nowMs();
    slot->start = now + uint64_t(delay); slot->until = slot->start + uint64_t(slot->n) * uint64_t(step) + 100;
    if (fresh) { slot->armed = now; int ix = int(slot - g_jaw); g_fs[ix].hits = 0; }
    slot->on = true;
}

// ---------------------------------------------------------------- (2.0.21) VIper mods, paired anims, car takeover
// The VIper bus (docs/architecture.md "The bus between mods", viper-rt bus.rs layout version 1): one 256 KiB block
// every VIper mod in the process shares, at the first free one of four fixed addresses, header magic "VIPRBUS1".
// ViceNet only READS it (under the block's own SRW lock, shared, never waiting): which mods run (their slot and
// heartbeat) and the events they post. It never takes a slot, posts or calls an export.
constexpr uint64_t kBusAddr[4] = {0x0000564950000000ull, 0x0000564960000000ull, 0x0000564970000000ull, 0x0000564980000000ull};
uint64_t g_bus; uint64_t g_busSeq; uint64_t g_busNext; bool g_busSeqInit;
uint64_t busMagic() { const char* m = "VIPRBUS1"; uint64_t v = 0; for (int i = 7; i >= 0; --i) v = (v << 8) | uint8_t(m[i]); return v; }
bool busFind() {
    if (g_bus) return true;
    for (uint64_t a : kBusAddr) {
        if (!readable(a, 64)) continue;
        const uint8_t* h = reinterpret_cast<const uint8_t*>(a);
        uint64_t magic = *reinterpret_cast<const uint64_t*>(h);
        uint32_t ver = *reinterpret_cast<const uint32_t*>(h + 8), size = *reinterpret_cast<const uint32_t*>(h + 12);
        uint32_t ready = *reinterpret_cast<const uint32_t*>(h + 24);
        if (magic != busMagic() || ver != 1 || size < 160000 || !ready) continue;
        if (!readable(a, 160000)) continue;
        g_bus = a; return true;
    }
    return false;
}
void busName(Out& o, const uint8_t* f, int cap) {
    char t[64]; int i = 0; for (; i < cap && i < 63 && f[i]; ++i) t[i] = (f[i] >= 0x20 && f[i] != '"' && f[i] != '\\') ? char(f[i]) : '?'; t[i] = 0; o.str(t);
}
void busArgs(Out& o, const uint8_t* b, int n) {  // bus Args: tag 1 i64, 2 f64, 3 bool, 4 str (u16 len), 5 vec3 (3 f32)
    o.ch('[');
    int i = 0, k = 0;
    while (i < n && k < 16) {
        uint8_t t = b[i++];
        if (k++) o.ch(',');
        if (t == 1 && i + 8 <= n) { int64_t v; memcpy(&v, b + i, 8); i += 8; o.i64(v); }
        else if (t == 2 && i + 8 <= n) { double v; memcpy(&v, b + i, 8); i += 8; o.f2(float(v)); }
        else if (t == 3 && i + 1 <= n) { o.raw(b[i++] ? "true" : "false"); }
        else if (t == 4 && i + 2 <= n) {
            int len = b[i] | (b[i + 1] << 8); i += 2; if (i + len > n) { o.raw("null"); break; }
            char tx[200]; int j = 0; for (; j < len && j < 199; ++j) { uint8_t c = b[i + j]; tx[j] = (c >= 0x20 || c >= 0x80) ? char(c) : ' '; } tx[j] = 0; o.str(tx); i += len;
        } else if (t == 5 && i + 12 <= n) { float v[3]; memcpy(v, b + i, 12); i += 12; o.ch('['); o.f2(v[0]); o.ch(','); o.f2(v[1]); o.ch(','); o.f2(v[2]); o.ch(']'); }
        else { o.raw("null"); break; }
    }
    o.ch(']');
}
void busPoll(uint64_t now) {
    if (now < g_busNext) return;
    g_busNext = now + 1000;
    if (!busFind()) {
        static int misses = 0;
        if (++misses > 60) g_busNext = now + 15000;  // (2.0.25) no VIper mods after a minute: look 4x a minute only
        if ((now / 1000) % 10 == 0) { Out& o = g_out; o.reset(); o.raw("{\"t\":\"vmods\",\"bus\":false,\"mods\":[]}"); sendLine(); }
        return;
    }
    void* lock = reinterpret_cast<void*>(g_bus + 16);
    if (!TryAcquireSRWLockShared(lock)) return;
    __try {
        const uint8_t* B = reinterpret_cast<const uint8_t*>(g_bus);
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"vmods\",\"bus\":true,\"mods\":[");
        int n = 0;
        for (int i = 0; i < 64; ++i) {
            const uint8_t* m = B + 64 + i * 88;
            if (!*reinterpret_cast<const uint32_t*>(m + 48) || !m[0]) continue;
            if (n++) o.ch(',');
            o.ch('{'); o.key("n"); busName(o, m, 48); o.key("v"); busName(o, m + 72, 16);
            o.key("hb"); o.u64(*reinterpret_cast<const uint64_t*>(m + 56)); o.ch('}');
        }
        o.raw("]}");
        sendLine();
        uint64_t next = *reinterpret_cast<const uint64_t*>(B + 32);
        if (!g_busSeqInit) { g_busSeq = next; g_busSeqInit = true; }  // only events from now on
        if (next > g_busSeq + 256) g_busSeq = next - 256;
        for (; g_busSeq < next; ++g_busSeq) {
            const uint8_t* e = B + 95808 + (g_busSeq % 256) * 512;
            if (*reinterpret_cast<const uint64_t*>(e) != g_busSeq) continue;
            uint16_t sender = *reinterpret_cast<const uint16_t*>(e + 8), len = *reinterpret_cast<const uint16_t*>(e + 10);
            if (len > 448) len = 448;
            Out& q = g_out; q.reset();
            q.raw("{\"t\":\"vev\",\"from\":");
            if (sender >= 1 && sender <= 64) busName(q, B + 64 + (sender - 1) * 88, 48); else q.str("");
            q.key("name"); busName(q, e + 16, 48);
            q.key("args"); busArgs(q, e + 64, len);
            q.ch('}');
            sendLine();
        }
    } __except (1) { g_bus = 0; }
    ReleaseSRWLockShared(lock);
}

// VKEY <vk> <mods> <holdms>: presses a key the way a player would (SendInput), for another mod's hotkey (the Crime
// Syndicate's backup / send home / scan keys read GetAsyncKeyState). Only while ViceNet's own text box is closed.
struct VKeyJob { uint16_t vk, mods; uint64_t at, up; bool down; } g_vkeys[8];
void vkSend(uint16_t vk, bool up) {
    INPUT_ in; memset(&in, 0, sizeof(in));
    in.type = 1; in.ki.wVk = vk; in.ki.wScan = uint16_t(MapVirtualKeyA(vk, 0)); in.ki.dwFlags = up ? 2 : 0;
    SendInput(1, &in, sizeof(in));
}
void vkTick(uint64_t now) {
    for (auto& j : g_vkeys) {
        if (!j.vk) continue;
        if (!j.down && now >= j.at) {
            // only into the game itself: never typed into another window the player switched to
            DWORD fpid = 0; void* fw = GetForegroundWindow(); if (fw) GetWindowThreadProcessId(fw, &fpid);
            if (g_capture || fpid != GetCurrentProcessId()) { j.vk = 0; continue; }
            if (j.mods & 1) vkSend(0x11, false);
            if (j.mods & 2) vkSend(0x10, false);
            if (j.mods & 4) vkSend(0x12, false);
            vkSend(j.vk, false); j.down = true;
        } else if (j.down && now >= j.up) {
            vkSend(j.vk, true);
            if (j.mods & 4) vkSend(0x12, true);
            if (j.mods & 2) vkSend(0x10, true);
            if (j.mods & 1) vkSend(0x11, true);
            j.vk = 0; j.down = false;
        }
    }
}
void vkQueue(uint16_t vk, uint16_t mods, uint64_t delay, uint64_t hold) {
    for (auto& j : g_vkeys) if (!j.vk) { j.vk = vk; j.mods = mods; j.at = nowMs() + delay; j.up = j.at + hold; j.down = false; return; }
}

// Paired animations (after the Paired Anim Player mod).
constexpr uint64_t N_SCRIPTED_ANIM = 0xB818030E885E113Aull, N_DICT_EXISTS = 0xF280EAF2AC80BB34ull,
                   N_STOP_ANIM = 0x2BF15FF56800C95Eull, N_FREEZE_POS = 0x294E68AB82610485ull,
                   N_VEH_FWD_SPEED = 0x60ED09180606D50Bull, N_ON_SCREEN = 0x272487E09EC3EA2Aull,
                   N_ENT_VISIBLE = 0x37B27ED0E86B4B03ull, N_ENT_HEADING_SET = 0xBA3B9AE430D463F9ull,
                   N_IS_PLAYER_PED = 0x73934974EDACB3CBull, N_MISSION_ENT = 0xB24B442EEC7E6F09ull;
struct alignas(16) AnimBlock { uint8_t b[0x200]; };
// PLAY_ENTITY_SCRIPTED_ANIM hands block+8 to its task's constructor (build 1.0.2.1, 0x4A4E870). What that
// reads, as offsets in the block: +0x08 dict, +0x0C clip, +0x10 start phase, +0x14 rate, +0x18 weight, +0x20/+0x24/+0x50
// blend times in SECONDS, +0x28 duration in ms (-1: the clip's own), +0x38 flags (1 loop, 2 hold the last frame, 0x200 no
// collision; with neither 1 nor 2 the task ends at once), +0x58 position, +0x68 rotation (degrees). The layout used
// until 2026-12-13 (vise-menu's) put the duration at +0x1C: the game read a duration of 0, phase 8 and rate -8, so
// the clip ended as it began. Hot CofVIe plays its pairs with this one.
void animBlock(AnimBlock& a, uint32_t dict, uint32_t clip, bool loop, const Vector3& at, float headingDeg, float phase) {
    memset(a.b, 0, sizeof(a.b));
    auto u32 = [&](int off, uint32_t v) { memcpy(a.b + off, &v, 4); };
    auto f32 = [&](int off, float v) { memcpy(a.b + off, &v, 4); };
    u32(0x08, dict); u32(0x0C, clip); f32(0x10, phase); f32(0x14, 1.f); f32(0x18, 1.f);
    f32(0x20, 0.25f); f32(0x24, 0.25f); f32(0x50, 0.25f);
    u32(0x28, 0xFFFFFFFFu);
    uint64_t fl = (loop ? 1u : 2u) | 0x200u; memcpy(a.b + 0x38, &fl, 8);
    f32(0x58, at.x); f32(0x5C, at.y); f32(0x60, at.z);
    f32(0x70, headingDeg);
}

// ADULTS ONLY for the two-person animations. Fixed in code, not a setting, and it fails closed: whatever can't be read
// is a no. Not a child model, nothing of a child's wardrobe worn, an adult head worn (or a known adult model), and
// standing with at least 1.20 m from head bone to foot bone. The tables are Modmee's (KLVS and Z-ROX, GPL-3.0-or-later:
// third_party/modmee/).
constexpr uint64_t N_LOOK_NEW = 0xF3C87E2F9F2FF6B1ull, N_LOOK_FREE = 0x8D7FC24751107432ull, N_LOOK_COPY = 0xB50C7619AE6B8700ull,
                   N_BONE_BY_NAME = 0x3893EDB145357016ull, N_BONE_POS = 0xCB97E35A7D305AF1ull;
constexpr uint32_t kLookTableRva = 0x78A34D0u;  // u32, u32 count; 0x80-byte entries from +8
bool inTable(const uint32_t* t, int n, uint32_t v) {  // the tables are sorted
    int lo = 0, hi = n - 1;
    while (lo <= hi) { int m = (lo + hi) / 2; if (t[m] == v) return true; if (t[m] < v) lo = m + 1; else hi = m - 1; }
    return false;
}
#define IN_TABLE(t, v) inTable(adult_tables::t, int(sizeof(adult_tables::t) / 4), v)
// what a ped wears: item hashes (0: couldn't be read)
int wornItems(const Entity& p, uint32_t* out, int cap) {
    uint8_t* base = vhsGameBase();
    if (!base || getGameVersion() != kVhsBuild || !nativeOk(N_LOOK_NEW) || !nativeOk(N_LOOK_FREE) || !nativeOk(N_LOOK_COPY)) return 0;
    uint32_t h = vh::invoke<uint32_t>(N_LOOK_NEW);
    if (!h) return 0;
    vh::invoke<bool>(N_LOOK_COPY, p, h);
    int n = 0;
    uint64_t tab = uint64_t(base) + kLookTableRva;
    __try {
        uint32_t idx = h & 0xFFFFu;
        if (readable(tab, 8)) {
            uint32_t slots = *reinterpret_cast<uint32_t*>(tab + 4);
            uint64_t e = tab + 8 + uint64_t(idx) * 0x80;
            if (slots && slots <= 65536 && idx < slots && readable(e, 0x80) && *reinterpret_cast<uint16_t*>(e + 0x78) == (h >> 16)) {
                uint32_t c = *reinterpret_cast<uint32_t*>(e + 0x4C);
                uint64_t q = *reinterpret_cast<uint64_t*>(e + 0x50);
                if (c && c <= uint32_t(cap) && readable(q, size_t(c) * 8))
                    for (uint32_t i = 0; i < c; ++i) out[n++] = reinterpret_cast<uint32_t*>(q)[i * 2];
            }
        }
    } __except (1) { n = 0; }
    vh::invoke<void>(N_LOOK_FREE, h);
    return n;
}
bool bonePos(const Entity& p, const char* name, Vector3& out) {
    int i = vh::invoke<int>(N_BONE_BY_NAME, p, joaat(name));
    if (i <= 0) return false;
    out = vh::invoke<Vector3>(N_BONE_POS, p, i);
    return out.x == out.x && out.y == out.y && out.z == out.z && (out.x != 0.f || out.y != 0.f || out.z != 0.f);
}
// nullptr: shown to be an adult now; else why not
const char* notAdult(const Entity& p) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return "not in the world";
    uint32_t model = nativeOk(N_ENTITY_MODEL) ? uint32_t(modelKey(p)) : 0;
    if (!model) return "the model can't be read";
    if (IN_TABLE(kChildModels, model)) return "a child";
    static uint32_t worn[512];
    int n = wornItems(p, worn, 512);
    if (!n) return "what they wear can't be read";
    // Lucia's and Jason's player models (player_story000_00 / _01); the tables list the story scenes' models only
    bool head = IN_TABLE(kAdultModels, model) || model == 0x3F959856u || model == 0x1545B75Du;
    for (int i = 0; i < n; ++i) {
        if (IN_TABLE(kChildItems, worn[i])) return "wears something from a child's wardrobe";
        if (!head && IN_TABLE(kAdultHeads, worn[i])) head = true;
    }
    if (!head) return "no adult head";
    Vector3 hd, lf, rf;
    if (!nativeOk(N_BONE_BY_NAME) || !nativeOk(N_BONE_POS) || !bonePos(p, "skel_head", hd) || !bonePos(p, "skel_l_foot", lf) || !bonePos(p, "skel_r_foot", rf))
        return "body length can't be read";
    const Vector3& ft = lf.z < rf.z ? lf : rf;
    float len = dist3(hd, ft), dz = hd.z - ft.z;
    if (!(len > 0.01f) || !(dz >= 0.90f * len)) return "not standing: body length can't be measured";
    if (!(len >= 1.20f)) return "body length under the adult minimum";
    return nullptr;
}

constexpr uint64_t N_NO_COLLIDE = 0x7DDC3C721FC840F9ull, N_SCEN_EXIT_NOW = 0xADDBC5CF0E3FC5ACull, N_ANIM_TIME = 0x61D7758C9D8ADFC7ull;
// until: the dictionaries and the adult check by then; checkAt: the next look at whether both still play;
// retries: how often someone was put back on their clip; sure: both were seen playing (the reply went out)
// la / lha, lb / lhb: where each of them was while both still played (someone pulled off goes on from there)
// The game's own pair clips are made round one spot, but PLAY_ENTITY_SCRIPTED_ANIM moves a ped by how the clip's mover
// changes from the frame it starts at: the mover's own starting offset isn't used (measured 2026-12-13, 21:18: from
// one shared spot the second one stood 8 cm away at 8% of the kiss, what the mover had moved by then). So each plays
// from their own spot, B's being where the clip has them at frame 0 (the list's forward / side / heading), phase 0.
// seen: how far into the clip they were last seen (0-1).
// ca2 / cb2: the clips that go on once the first ones are through (a kiss that lasts): a loop of the same dictionaries
// that starts in the pose the first ones end in, until the player moves (two others: 12 s). holding: that part is on.
// face: 1 a soft kiss, 2 a deep one (0: no kissing faces). mouth: 0 not yet, 1 kissing, 2 over.
struct PairJob {
    Entity a, b; uint32_t da, ca, db, cb; float fwd, side, hdg; bool loop; int ms;
    uint64_t until, startAt, stopAt, checkAt, keyAt; bool active, started, sure, midLogged, holding; int retries; uint32_t ca2, cb2; float fwd2, side2, hdg2, seen;
    int face, mouth; float near; int fit, gapMm, sideMm;  // fit: a kiss that makes up for their heights (kissfit.h)
    uint64_t headAt, mouthAt[2]; int mouthStep[2], mouthN; float jawLo[2], jawHi[2];
    Vector3 pa, pb, la, lb; float ha, hb, lha, lhb, minGap, minAt; char req[24];
} g_pair;
bool pairing(const Entity& p) { return g_pair.started && (g_pair.a == p || g_pair.b == p); }
void pairReply(bool ok, const char* why) {
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"paired\",\"req\":"); o.str(g_pair.req); o.kb("ok", ok); o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
int pairStatus(const Entity& p) { return nativeOk(N_TASK_STATUS) ? vh::invoke<int>(N_TASK_STATUS, p, 0x97u, FALSE) : 1; }  // 0 starting, 1 playing, 7 none
float pairPhase(const Entity& p, uint32_t d, uint32_t c) {
    if (!nativeOk(N_ANIM_TIME)) return 0.f;
    float f = vh::invoke<float>(N_ANIM_TIME, p, d, c);
    return f >= 0.f && f <= 1.f ? f : 0.f;
}
void pairLog(const char* what, const char* why) {
    char m[260]; scpy(m, "ViceNet: paired animation: ", sizeof m); appendS(m, sizeof m, what);
    if (why && *why) { appendS(m, sizeof m, ": "); appendS(m, sizeof m, why); }
    if (g_pair.started) {
        appendS(m, sizeof m, " (task status "); appendU(m, sizeof m, uint64_t(uint32_t(pairStatus(g_pair.a)))); appendS(m, sizeof m, " / "); appendU(m, sizeof m, uint64_t(uint32_t(pairStatus(g_pair.b))));
        appendS(m, sizeof m, ", after "); appendU(m, sizeof m, nowMs() - g_pair.startAt); appendS(m, sizeof m, " ms, put back "); appendU(m, sizeof m, uint64_t(g_pair.retries)); appendS(m, sizeof m, "x)");
    }
    logLine(m);
}
// how far apart they stand now (cm, on the flat) and how much B is turned from A (degrees)
float pairGap() {
    Vector3 a = ENTITY::GET_ENTITY_COORDS(g_pair.a, FALSE), b = ENTITY::GET_ENTITY_COORDS(g_pair.b, FALSE);
    b.z = a.z;
    return dist3(a, b) * 100.f;
}
void pairLogGap(const char* when) {
    float t = (ENTITY::GET_ENTITY_HEADING(g_pair.b) - ENTITY::GET_ENTITY_HEADING(g_pair.a)) * RAD2DEG;
    while (t < 0.f) t += 360.f;
    while (t >= 360.f) t -= 360.f;
    char m[200]; scpy(m, "ViceNet: paired animation: ", sizeof m); appendS(m, sizeof m, when); appendS(m, sizeof m, ": ");
    appendU(m, sizeof m, uint64_t(pairGap())); appendS(m, sizeof m, " cm apart, turned "); appendU(m, sizeof m, uint64_t(t));
    appendS(m, sizeof m, " degrees, the clip at ");
    appendU(m, sizeof m, uint64_t(pairPhase(g_pair.a, g_pair.da, g_pair.ca) * 100.f)); appendS(m, sizeof m, "%");
    logLine(m);
}
// the player is never cleared or held; anyone else stands free for the clip
void pairHold(const Entity& p) {
    if (p == PLAYER::PLAYER_PED_ID()) return;
    if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
    if (nativeOk(N_USING_SCENARIO) && PED::IS_PED_USING_ANY_SCENARIO(p, FALSE) && nativeOk(N_SCEN_EXIT_NOW)) vh::invoke<void>(N_SCEN_EXIT_NOW, p);
    TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    if (Loco* l = locoFind(p)) *l = Loco{};  // no walking over to anyone meanwhile
}
void pairLetGo(const Entity& p, uint32_t d, uint32_t c) {
    emoteHoldClear(p);
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p)) return;
    if (nativeOk(N_STOP_ANIM)) vh::invoke<void>(N_STOP_ANIM, p, d, c, 0.25f);  // blend-out in seconds
    if (p == PLAYER::PLAYER_PED_ID() || !nativeOk(N_BLOCK_EVENTS)) return;
    if (Companion* k = findComp(p)) if (k->guard || k->breakUntil) return;
    for (auto& e : g_calmed) if (e == p) return;  // calmNear lets them go
    PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
}
// again: from where they were last seen playing it, not from the first frame's spot
void pairPlay(bool second, float phase, bool again = false) {
    static AnimBlock blk[2];
    PairJob& g = g_pair;
    AnimBlock& k = blk[second ? 1 : 0];
    if (second) animBlock(k, g.db, g.cb, g.loop, again ? g.lb : g.pb, again ? g.lhb : g.hb, phase);
    else animBlock(k, g.da, g.ca, g.loop, again ? g.la : g.pa, again ? g.lha : g.ha, phase);
    vh::invoke<void>(N_SCRIPTED_ANIM, second ? g.b : g.a, reinterpret_cast<Any>(&k));
}
// ---- the faces of a kiss. The kiss clips move the body only; the game's own kissing faces are apart, in
// face@face_human@jason / @lucia@faceposes. They are made of face controls (eyes shut, lips puckered, lips together or
// open), the same ones on every grown-up's face, so they fit anyone. As the heads come together the eyes shut and the
// lips pucker; while they touch (a deep kiss) the lips open and close, never at the same beat for both; then back.
struct KissFace { const char* clip; uint16_t ms; };  // ms: when the next one follows
enum { KF_IN, KF_OPEN, KF_WIDE, KF_HELD, KF_CLOSE, KF_OUT };
const char* const kKissDict[2] = {"face@face_human@jason@faceposes", "face@face_human@lucia@faceposes"};
const KissFace kKissFace[2][6] = {
    {{"ja_kiss_enter_01", 620}, {"ja_open_kiss_enter", 780}, {"ja_big_open_kiss_enter", 1000}, {"ja_open_kiss_loop", 0}, {"ja_open_kiss_exit", 840}, {"ja_kiss_exit_01", 1450}},
    {{"lu_kiss_enter_01", 580}, {"lu_open_kiss_enter_01", 660}, {"lu_big_open_kiss_enter_01", 1000}, {"lu_open_kiss_loop_01", 0}, {"lu_open_kiss_exit_01", 760}, {"lu_kiss_exit_01", 1450}},
};
bool pairMouth(const Entity& p) { return g_pair.started && g_pair.mouth == 1 && (g_pair.a == p || g_pair.b == p); }
void kissFace(int who, int what) {
    const Entity& p = who ? g_pair.b : g_pair.a;
    int f = PED::IS_PED_MALE(p) ? 0 : 1;
    vh::invoke<void>(N_PLAY_FACIAL, p, joaat(kKissFace[f][what].clip), joaat(kKissDict[f]));
    g_pair.mouthAt[who] = nowMs() + kKissFace[f][what].ms;
    g_pair.mouthStep[who] = what; ++g_pair.mouthN;
}
void kissSealed(int who, uint32_t ms) {  // lips together, eyes shut (the man's clip: the woman's opens the eyes)
    const Entity& p = who ? g_pair.b : g_pair.a;
    vh::invoke<void>(N_PLAY_FACIAL, p, joaat("ja_kiss_loop__01"), joaat(kKissDict[0]));
    g_pair.mouthAt[who] = nowMs() + ms; g_pair.mouthStep[who] = KF_IN;  // rested: may open next
}
uint32_t kissRand(uint32_t n) { static uint32_t s = 0x2F6E2B1u; s = s * 1664525u + 1013904223u + uint32_t(nowMs()); return (s >> 12) % n; }
void pairFaceEnd() {
    PairJob& g = g_pair;
    if (g.mouth != 1) return;
    if (ENTITY::DOES_ENTITY_EXIST(g.a)) kissFace(0, KF_OUT);
    if (ENTITY::DOES_ENTITY_EXIST(g.b)) kissFace(1, KF_OUT);
    g.mouth = 2;
    char m[220]; scpy(m, "ViceNet: paired animation: ", sizeof m); appendU(m, sizeof m, uint64_t(g.mouthN)); appendS(m, sizeof m, " kissing faces; the jaws moved ");
    for (int i = 0; i < 2; ++i) { appendU(m, sizeof m, g.jawHi[i] > g.jawLo[i] ? uint64_t((g.jawHi[i] - g.jawLo[i]) * 1000.f) : 0); appendS(m, sizeof m, i ? " mm; heads as close as " : " / "); }
    appendU(m, sizeof m, uint64_t(g.near * 100.f)); appendS(m, sizeof m, " cm"); logLine(m);
}
void pairFaceTick(uint64_t now) {
    PairJob& g = g_pair;
    if (!g.face || g.mouth == 2 || !nativeOk(N_PLAY_FACIAL)) return;
    static float d = 9.f;
    if (now >= g.headAt) {
        g.headAt = now + 50;
        Vector3 ha, hb;
        if (!bonePos(g.a, "skel_head", ha) || !bonePos(g.b, "skel_head", hb)) return;
        d = dist3(ha, hb);
        if (d < g.near) g.near = d;
        if (g.mouth == 1) for (int i = 0; i < 2; ++i) {  // did the face really move: how far the jaw gets from the head bone
            Vector3 j; if (!bonePos(i ? g.b : g.a, "fb_jaw", j)) continue;
            float x = dist3(j, i ? hb : ha);
            if (x < g.jawLo[i]) g.jawLo[i] = x;
            if (x > g.jawHi[i]) g.jawHi[i] = x;
        }
    }
    if (g.near > 8.f) return;  // not measured in this pair yet
    if (g.mouth == 0) {
        if (d > 0.42f) return;
        for (auto* dict : kKissDict) if (!vh::invoke<bool>(N_DICT_LOADED, joaat(dict))) { vh::invoke<void>(N_REQ_DICT, joaat(dict)); return; }
        g.mouth = 1;
        kissFace(0, KF_IN); kissFace(1, KF_IN);
        g.mouthAt[1] += 350;  // not in step
        return;
    }
    if (g.near < 0.30f && d > 0.36f) { pairFaceEnd(); return; }  // apart again
    for (int i = 0; i < 2; ++i) {
        if (now < g.mouthAt[i]) continue;
        bool deep = g.face == 2 && d < 0.28f;
        switch (g.mouthStep[i]) {
        case KF_OPEN: case KF_WIDE:
            // slow: some 4 s from one opening to the next (1.5 s looked far too fast, 2026-12-13)
            kissFace(i, KF_HELD); g.mouthAt[i] = now + 500 + kissRand(600); break;
        case KF_HELD: kissFace(i, KF_CLOSE); break;
        default:  // the lips are together
            if (!deep) kissSealed(i, g.face == 2 ? 300 : 2300);
            else if (g.mouthStep[i] == KF_CLOSE) kissSealed(i, 900 + kissRand(1100));
            else kissFace(i, kissRand(5) ? KF_OPEN : KF_WIDE);
        }
    }
}
void kissEnd();  // kissfit.h
bool kissGoOn();
void pairStop() {
    if (g_pair.started) pairFaceEnd();
    kissEnd();
    if (g_pair.started) {
        if (g_pair.sure) {
            pairLog("over", "");
            char m[140]; scpy(m, "ViceNet: paired animation: closest ", sizeof m); appendU(m, sizeof m, uint64_t(g_pair.minGap));
            appendS(m, sizeof m, " cm, after "); appendU(m, sizeof m, uint64_t(g_pair.minAt)); appendS(m, sizeof m, " ms"); logLine(m);
        }
        pairLetGo(g_pair.a, g_pair.da, g_pair.ca);
        pairLetGo(g_pair.b, g_pair.db, g_pair.cb);
    }
    if (g_pair.active && !g_pair.sure) pairReply(false, "stopped before it began");
    g_pair.active = false; g_pair.started = false; g_pair.sure = false;
}
void pairFail(const char* why) {
    pairLog("didn't play", why);
    pairReply(false, why);
    if (g_pair.started) pairFaceEnd();
    kissEnd();
    g_pair.sure = true;  // answered
    if (g_pair.started) { pairLetGo(g_pair.a, g_pair.da, g_pair.ca); pairLetGo(g_pair.b, g_pair.db, g_pair.cb); }
    g_pair.active = false; g_pair.started = false; g_pair.sure = false;
}
// B's spot seen from A's (g.pa, g.ha): fwd ahead, side to the right, turned by hdg
void pairPlaceB(float fwd, float side, float hdg) {
    PairJob& g = g_pair;
    float h = g.ha / RAD2DEG, fx = -fsin(h), fy = fsin(h + 1.5707963f);
    g.pb = v3(g.pa.x + fx * fwd + fy * side, g.pa.y + fy * fwd - fx * side, g.pa.z);
    g.hb = g.ha + hdg;  // the block takes degrees
    while (g.hb >= 360.f) g.hb -= 360.f;
    while (g.hb < 0.f) g.hb += 360.f;
}
// the first clips are through: the loop, A from where they stand, B from where the clip has them (lips on lips)
void pairGoOn(uint64_t now) {
    PairJob& g = g_pair;
    g.la = g.pa = ENTITY::GET_ENTITY_COORDS(g.a, FALSE); g.lha = g.ha = ENTITY::GET_ENTITY_HEADING(g.a) * RAD2DEG;
    pairPlaceB(g.fwd2, g.side2, g.hdg2); g.lb = g.pb; g.lhb = g.hb;
    pairLogGap("goes on until the player moves");
    g.ca = g.ca2; g.cb = g.cb2; g.ca2 = g.cb2 = 0;
    g.loop = true; g.holding = true; g.retries = 0;
    Entity me = PLAYER::PLAYER_PED_ID();
    uint64_t len = g.a == me || g.b == me ? 300000 : 12000;  // 5 min at most, should the keys not be seen
    emoteHoldSet(g.a, len + 500); emoteHoldSet(g.b, len + 500);
    if (!kissGoOn()) { pairPlay(false, 0.f); pairPlay(true, 0.f); }  // a fitted kiss goes on from its own origin, at its heights
    g.stopAt = now + len; g.checkAt = now + 400;
}
struct Pad { DWORD n; unsigned short btn; unsigned char lt, rt; short lx, ly, rx, ry; };
bool padRead(Pad& p) {
    using Get = DWORD (*)(DWORD, Pad*);
    static Get get = nullptr; static uint64_t next = 0;
    uint64_t now = nowMs();
    if (!get && now >= next) {
        next = now + 5000;
        static const char* const dlls[] = {"xinput1_4.dll", "xinput1_3.dll", "xinput9_1_0.dll"};
        for (const char* d : dlls)
            if (HMODULE m = GetModuleHandleA(d)) if ((get = reinterpret_cast<Get>(GetProcAddress(m, "XInputGetState")))) break;
    }
    return get && get(0, &p) == 0;
}
// the controller while ViceNet is on the phone's display (opened from its icon): up, down, A, B go to
// ViceNet.exe. What was held when it opened (the A that chose the icon) counts only once it was let go.
volatile bool g_phTile = false;  // the page ViceNet.exe shows was opened from the icon
void phonePadTick(uint64_t now) {
    static bool on = false; static int was = 0; static uint64_t rep = 0;
    if (!g_phTile || !g_capture || g_pipe == INVALID_HANDLE_VALUE) { on = false; return; }
    Pad p{};
    int b = 0;
    if (padRead(p)) b = ((p.btn & 1) || p.ly > 16000 ? 1 : 0) | ((p.btn & 2) || p.ly < -16000 ? 2 : 0) | (p.btn & 0x1000 ? 4 : 0) | (p.btn & 0x2000 ? 8 : 0);
    if (!on) { on = true; was = b; rep = ~0ull; return; }
    int hit = b & ~was;
    if (hit & 3) rep = now + 420;
    else if ((b & 3) && (b & 3) == (was & 3) && now >= rep) { hit |= b & 3; rep = now + 110; }
    was = b;
    static const char* const names[] = {"up", "down", "ok", "back"};
    for (int i = 0; i < 4; ++i) if (hit & (1 << i)) {
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("phone_pad"); o.raw(",\"k\":"); o.str(names[i]); o.ch('}');
        sendLine();
    }
}
// the left stick pushed, when the game has XInput loaded
bool padMoves() {
    Pad p{};
    if (!padRead(p)) return false;
    return p.lx > 12000 || p.lx < -12000 || p.ly > 12000 || p.ly < -12000;
}
#include "kissfit.h"
// Is this person really in a fight? The game marks the player "in combat" for moments because of someone who only stands
// near; that mark would hide the Companion menu's pages, let go of hands and cut paired animations. For the player: only
// blows being exchanged, or someone who is fighting them. For anyone else: the game's mark.
bool reallyFights(const Entity& e) {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!(e == me)) return PED::IS_PED_IN_COMBAT(e, Entity{}) != FALSE;
    static uint64_t next = 0; static bool fights = false;
    uint64_t now = nowMs();
    if (now < next) return fights;
    next = now + 200;
    static uint64_t melee = resolveName("PED::IS_PED_IN_MELEE_COMBAT");
    fights = melee && vh::invoke<bool>(melee, me);
    for (int i = 0; i < g_pedCount && !fights; ++i) {
        const Entity& p = g_peds[i];
        if (!p.valid() || p == me || findComp(p) || !ENTITY::DOES_ENTITY_EXIST(p) || !PED::IS_PED_IN_COMBAT(p, me) || foeDown(p)) continue;
        // someone beaten stays "in combat" with you where they lie; so does an unarmed one who only stands somewhere near
        float d = dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), ENTITY::GET_ENTITY_COORDS(me, FALSE));
        fights = d < 10.f || (d < 60.f && WEAPON::IS_PED_ARMED(p, 7));
    }
    return fights;
}
void pairTick(uint64_t now) {
    if (!g_pair.active) return;
    PairJob& g = g_pair;
    bool gone = !ENTITY::DOES_ENTITY_EXIST(g.a) || !ENTITY::DOES_ENTITY_EXIST(g.b) || PED::IS_PED_DEAD_OR_DYING(g.a, TRUE) || PED::IS_PED_DEAD_OR_DYING(g.b, TRUE);
    if (gone) { if (g.sure) pairStop(); else pairFail("someone left"); return; }
    if (!g.started) {
        if (now < g.checkAt) return;
        g.checkAt = now + 100;
        if (g.face && nativeOk(N_PLAY_FACIAL)) for (auto* dict : kKissDict) vh::invoke<void>(N_REQ_DICT, joaat(dict));  // not waited for
        vh::invoke<void>(N_REQ_DICT, g.da); if (g.db != g.da) vh::invoke<void>(N_REQ_DICT, g.db);
        if (!vh::invoke<bool>(N_DICT_LOADED, g.da) || !vh::invoke<bool>(N_DICT_LOADED, g.db)) { if (now > g.until) pairFail("the animation didn't load"); return; }
        // adults only, both of them, checked right before it plays
        const char* no = notAdult(g.a); if (!no) no = notAdult(g.b);
        if (no) {
            if (now > g.until) { char m[160]; scpy(m, "refused, adults only: ", sizeof m); appendS(m, sizeof m, no); pairFail(m); }
            return;
        }
        // B lines up in front of A, facing it (the mod's alignment: forward/side offsets, a heading turn)
        g.pa = ENTITY::GET_ENTITY_COORDS(g.a, FALSE);
        float h = ENTITY::GET_ENTITY_HEADING(g.a);  // radians
        g.ha = h * RAD2DEG;
        pairPlaceB(g.fwd, g.side, g.hdg);
        pairHold(g.a); pairHold(g.b);
        const bool fit = g.fit && kissFitReady();  // then the clip itself brings B to A
        if (!fit && nativeOk(N_SET_COORDS)) ENTITY::SET_ENTITY_COORDS(g.b, g.pb, FALSE, FALSE, FALSE, FALSE, 0.f);
        if (!fit && nativeOk(N_ENT_HEADING_SET)) vh::invoke<void>(N_ENT_HEADING_SET, g.b, g.hb / RAD2DEG);
        if (nativeOk(N_NO_COLLIDE)) {  // the two bodies overlap: the game would push them half a metre apart
            vh::invoke<void>(N_NO_COLLIDE, g.a, g.b, FALSE);
            vh::invoke<void>(N_NO_COLLIDE, g.b, g.a, FALSE);
        }
        // how long: the list's ms; else a loop 12 s, a clip played once until its end (20 s at most)
        uint64_t len = g.ms > 0 ? uint64_t(g.ms) : g.loop ? 12000 : 20000;
        emoteHoldSet(g.a, len + 500); emoteHoldSet(g.b, len + 500);  // following and turning to face wait until it's over
        if (fit) { g_kiss = KissFit{}; g_kiss.gap = float(g.gapMm) / 1000.f; g_kiss.side = float(g.sideMm) / 1000.f; kissStart(); }
        else { pairPlay(false, 0.f); pairPlay(true, 0.f); }
        g.started = true; g.startAt = now; g.stopAt = now + len; g.checkAt = now + 400; g.retries = 0; g.keyAt = 0;
        g.la = g.pa; g.lha = g.ha; g.lb = g.pb; g.lhb = g.hb; g.minGap = 1e9f; g.minAt = 0.f;
        g.mouth = 0; g.near = 9.f; g.headAt = now + 300; g.mouthN = 0; g.jawLo[0] = g.jawLo[1] = 9.f; g.jawHi[0] = g.jawHi[1] = 0.f;
        return;
    }
    if (now >= g.stopAt) { if (g.sure) pairStop(); else pairFail("the game ended it at once"); return; }
    if (reallyFights(g.a) || reallyFights(g.b)) { if (g.sure) pairStop(); else pairFail("a fight"); return; }
    // the player walks off (W A S D held for half a second): it's over
    if (g.sure && (g.a == PLAYER::PLAYER_PED_ID() || g.b == PLAYER::PLAYER_PED_ID())) {
        DWORD fpid = 0; void* fw = GetForegroundWindow(); if (fw) GetWindowThreadProcessId(fw, &fpid);
        bool move = !g_capture && fpid == GetCurrentProcessId() &&
                    (((GetAsyncKeyState('W') | GetAsyncKeyState('A') | GetAsyncKeyState('S') | GetAsyncKeyState('D')) & 0x8000) != 0 || padMoves());
        if (!move) g.keyAt = 0;
        else if (!g.keyAt) g.keyAt = now;
        else if (now - g.keyAt > (g.holding ? 150u : 500u)) { if (g.holding) pairLog("the player moves", ""); pairStop(); return; }
    }
    { float d = pairGap(); if (d < g.minGap) { g.minGap = d; g.minAt = float(now - g.startAt); } }
    pairFaceTick(now);
    if (kissTick(now)) { g.startAt = now; g.checkAt = now + 400; g.seen = 0.f; }  // from the first frame again
    if (now < g.checkAt) return;
    g.checkAt = now + 400;
    int sa = pairStatus(g.a), sb = pairStatus(g.b);
    float fa = pairPhase(g.a, g.da, g.ca), fb = pairPhase(g.b, g.db, g.cb);
    if (g.sure && g.ca2 && g.cb2) {
        if (fa > 0.97f || fb > 0.97f) { pairGoOn(now); return; }
        if (fa > 0.8f) g.checkAt = now + 30;  // not to miss the end
    } else if (g.sure && !g.loop && g.ms <= 0 && (fa > 0.96f || fb > 0.96f)) { pairStop(); return; }
    bool onA = sa == 0 || sa == 1, onB = sb == 0 || sb == 1;
    if (fa > g.seen) g.seen = fa;
    if (fb > g.seen) g.seen = fb;
    // The game may end someone's half before the clip's last frame (the hug: the player's at about 80%, 2026-12-13
    // 21:49). That is its end, not someone pulled off it: putting them back ran the last part over and over, each time
    // from the frame with the arms wide open.
    if ((!onA || !onB) && g.sure && !g.loop && g.seen > 0.6f) {
        char m[80]; scpy(m, "the game ended it at ", sizeof m); appendU(m, sizeof m, uint64_t(g.seen * 100.f)); appendS(m, sizeof m, "% of the clip");
        pairLog(m, "");
        if (g.ca2 && g.cb2) pairGoOn(now); else pairStop();
        return;
    }
    if (onA && onB) {
        g.la = ENTITY::GET_ENTITY_COORDS(g.a, FALSE); g.lha = ENTITY::GET_ENTITY_HEADING(g.a) * RAD2DEG;
        g.lb = ENTITY::GET_ENTITY_COORDS(g.b, FALSE); g.lhb = ENTITY::GET_ENTITY_HEADING(g.b) * RAD2DEG;
        if (!g.sure) {
            pairLog("both are playing it", ""); pairLogGap("at the start");
            g.sure = true; pairReply(true, "");
        } else if (!g.midLogged && now - g.startAt > 1400) { g.midLogged = true; pairLogGap("under way"); }
        return;
    }
    // a kiss that lasts isn't forced on a player the game has doing something else (getting in a car, falling, aiming)
    if (g.holding && ((!onA && g.a == PLAYER::PLAYER_PED_ID()) || (!onB && g.b == PLAYER::PLAYER_PED_ID()))) { pairStop(); return; }
    // a fitted kiss can't go on from the middle (B would stand too far away): both again from the start, early on; in its
    // loop, the same loop again from the same origin
    if (g_kiss.stage) {
        if (g.retries == 0 || !g.holding) pairLog("someone was pulled off", !onA && !onB ? "both" : !onA ? "the first" : "the second");
        ++g.retries;
        if (g.holding ? g.retries > 6 : g.retries > 2 || g.seen > 0.35f) { if (g.sure) pairStop(); else pairFail("the game ended it at once"); return; }
        if (!onB) pairHold(g.b);
        if (!onA) pairHold(g.a);
        if (g.holding) { kissGoOn(); return; }
        kissStart(); g.startAt = now; g.seen = 0.f;
        return;
    }
    // the game gave one of them something else to do: back on the clip, where the other one is in it
    if (g.retries == 0) pairLog("someone was pulled off", !onA && !onB ? "both" : !onA ? "the first" : "the second");
    if (++g.retries > 6) { if (g.sure) pairStop(); else pairFail("the game ended it at once"); return; }
    if (!onB) { pairHold(g.b); pairPlay(true, onA ? fa : g.loop ? fb : g.seen, true); }
    if (!onA) { pairHold(g.a); pairPlay(false, onB ? fb : g.loop ? fa : g.seen, true); }
}

#include "handover.h"
#include "baghandover.h"
#include "handeditems.h"
#include "companionmenu.h"
#include "backside.h"
#include "stow.h"

// TAKECAR <req> <min m> <max m> <count>: up to <count> ordinary traffic cars (an ambient driver at the wheel, not the
// player's, not police, nobody's mission car) between min and max metres away and off screen; each is taken out of
// the world (frozen, hidden, below the street, left for the game to clean up) and where it was (position, heading,
// speed) goes back, so the visitor's own car takes its exact place in the traffic.
void takeCars(const char* req, float minD, float maxD, int count) {
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"takecar\",\"req\":"); o.str(req); o.key("cars"); o.ch('[');
    Entity me = PLAYER::PLAYER_PED_ID();
    Vector3 pc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    int got = 0;
    if (count > 4) count = 4;
    if (nativeOk(N_NEARBY_VEHS) && nativeOk(N_SEAT_PED) && nativeOk(N_ON_SCREEN) && nativeOk(N_SET_COORDS)) {
        alignas(16) uint64_t vb[8] = {};
        vh::invoke<void>(N_NEARBY_VEHS, me, reinterpret_cast<Any>(vb));
        uint64_t arr = vb[0];
        Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (readable(arr, 0x30)) {
            const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
            uint64_t cnt = q[2];
            if (cnt <= 256 && readable(arr + 0x28, size_t(cnt) * 16)) {
                for (uint64_t k = 0; k < cnt && got < count; ++k) {
                    Entity v; v.a = q[5 + k * 2]; v.b = q[6 + k * 2];
                    if (!v.valid() || !ENTITY::DOES_ENTITY_EXIST(v) || v == mine) continue;
                    Vector3 vc = ENTITY::GET_ENTITY_COORDS(v, FALSE);
                    float d = dist3(vc, pc);
                    if (d < minD || d > maxD) continue;
                    if (vh::invoke<bool>(N_ON_SCREEN, v)) continue;
                    if (nativeOk(N_MISSION_ENT) && vh::invoke<bool>(N_MISSION_ENT, v)) continue;
                    if (nativeOk(N_VEH_CLASS)) { int c = vh::invoke<int>(N_VEH_CLASS, v); if (c == 8 || c == 13 || c == 14 || c == 15 || c == 16 || c == 18 || c == 21) continue; }  // bikes, boats, aircraft, emergency, trains
                    Entity drv = vh::invoke<Entity>(N_SEAT_PED, v, -1);
                    if (!drv.valid() || !ENTITY::DOES_ENTITY_EXIST(drv)) continue;
                    if (nativeOk(N_IS_PLAYER_PED) && vh::invoke<bool>(N_IS_PLAYER_PED, drv)) continue;
                    if (findComp(drv) || pedProtected(drv)) continue;
                    if (nativeOk(N_POP_TYPE)) { uint32_t pt = vh::invoke<uint32_t>(N_POP_TYPE, drv); if (pt == 6 || pt == 7) continue; }  // mission / permanent
                    float hd = ENTITY::GET_ENTITY_HEADING(v) * RAD2DEG, sp = ENTITY::GET_ENTITY_SPEED(v);
                    // out of the world: everyone inside, then the car
                    for (int seat = -1; seat < 6; ++seat) {
                        Entity x = vh::invoke<Entity>(N_SEAT_PED, v, seat);
                        if (x.valid() && ENTITY::DOES_ENTITY_EXIST(x) && nativeOk(N_ENT_VISIBLE)) vh::invoke<void>(N_ENT_VISIBLE, x, FALSE);
                    }
                    if (nativeOk(N_ENT_VISIBLE)) vh::invoke<void>(N_ENT_VISIBLE, v, FALSE);
                    ENTITY::SET_ENTITY_COORDS(v, v3(vc.x, vc.y, vc.z - 180.f), FALSE, FALSE, FALSE, FALSE, 0.f);
                    if (nativeOk(N_FREEZE_POS)) vh::invoke<void>(N_FREEZE_POS, v, TRUE);
                    if (got++) o.ch(',');
                    o.ch('{'); o.kf("x", vc.x); o.kf("y", vc.y); o.kf("z", vc.z); o.kf("h", hd); o.kf("sp", sp); o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(v) : 0, 16); o.ch('"'); o.ch('}');
                }
            }
        }
    }
    o.raw("]}");
    sendLine();
}

// ---------------------------------------------------------------- commands from the companion
char* nextField(char*& s) {  // tab-separated
    char* f = s;
    while (*s && *s != '\t') ++s;
    if (*s) *s++ = 0;
    return f;
}

// ---------------------------------------------------------------- the game's own UI (1.22)
// Hint box: VISE::_SHOW_HINT, a VISE native, called straight from here. Notices (tip, toast, banner, big, card,
// choice) and raw HUD messages: VISE hands its native Game UI table (vise_gameui_api_v1) only to the Luau plugin,
// so ViceNet writes a small Luau script (scripts\vicenet_ui.luau) at start. It reads this mailbox (its address
// is written into the script) with vise.memory.read each tick, calls vise.gameui, and writes acks and choice
// answers to its storage file (scripts\.data\vicenet_ui.json), which this plugin polls and passes on.
// Without the Luau bridge every notice falls back to the hint box.
constexpr uint64_t kShowHint = 0x56495345484E5431ull;  // "VISEHNT1": VISE::_SHOW_HINT
alignas(16) char g_hintT[256];
alignas(16) char g_hintB[256];
bool g_hintOk = true;
vise_native_ctx_v1 g_hintCtx;

bool showHint(const char* title, const char* body, float secs) {
    if (!g_host || !g_hintOk || !body || !*body) return false;
    scpy(g_hintT, title ? title : "", sizeof(g_hintT));
    scpy(g_hintB, body, sizeof(g_hintB));
    if (secs < 0.f || secs > 60.f) secs = 6.f;
    vise_native_ctx_v1& c = g_hintCtx;
    c.size = sizeof(c); c.arg_count = 7; c.return_count = 0; c.flags = 0;
    for (int i = 0; i < VISE_NATIVE_MAX_ARGS; ++i) c.args[i] = 0;
    c.args[0] = uint64_t(uintptr_t(g_hintT));
    c.args[1] = uint64_t(uintptr_t(g_hintB));
    uint32_t fb; memcpy(&fb, &secs, 4); c.args[2] = fb;
    vise_status_t st = g_host->invoke_native(g_host->ctx, kShowHint, &c);
    if (st == VISE_ERR_NOT_FOUND || st == VISE_ERR_NOT_SUPPORTED || st == VISE_ERR_INTERNAL) g_hintOk = false;
    return st == VISE_OK;
}

struct UiMail {
    char magic[8];
    volatile uint32_t seq;  // +8: the newest entry's number
    uint32_t pad;
    char text[4080];        // +16: entries "n\x1F kind\x1F title\x1F body\x1F secs\x1F answers(\x1E)\x1F pic\x1F req\n"
};
alignas(16) UiMail g_mail = {{'V', 'N', 'U', 'I', 'M', 'B', '1', 0}, 0, 0, {0}};
struct UiEntry { uint32_t n; char line[700]; };
UiEntry g_uiRing[8];
uint32_t g_uiSeq = 0;
bool g_uiReady = false;     // the Luau bridge answered for this session with vise.gameui available
char g_scriptsDir[520];     // ...\bin\scripts\ (empty: no Luau scripts folder)
char g_uiSession[32];

void uiRebuildMail() {
    // newest entries that fit, oldest first
    size_t total = 0; int first = 0;
    // collect in order n = seq-7 .. seq
    const UiEntry* order[8]; int k = 0;
    for (uint32_t n = (g_uiSeq > 7 ? g_uiSeq - 7 : 1); n <= g_uiSeq && n; ++n) {
        const UiEntry& e = g_uiRing[n % 8];
        if (e.n == n) order[k++] = &e;
    }
    first = k;
    for (int i = k - 1; i >= 0; --i) {
        size_t l = slen(order[i]->line);
        if (total + l + 1 >= sizeof(g_mail.text)) break;
        total += l; first = i;
    }
    size_t at = 0;
    for (int i = first; i < k; ++i) {
        size_t l = slen(order[i]->line);
        memcpy(g_mail.text + at, order[i]->line, l); at += l;
    }
    g_mail.text[at] = 0;
    g_mail.seq = g_uiSeq;
}

void appendU(char* d, size_t cap, uint64_t v) {
    char t[24]; int i = 0; do { t[i++] = char('0' + v % 10); v /= 10; } while (v);
    size_t n = slen(d); while (i && n + 1 < cap) d[n++] = t[--i]; d[n] = 0;
}
void appendS(char* d, size_t cap, const char* s) { size_t n = slen(d); scpy(d + n, s, cap - n); }

// UI kind title body secs answers pic req  (tabs; answers separated by '|')
void uiCommand(char* s) {
    char* kind = nextField(s);
    char* title = nextField(s);
    char* body = nextField(s);
    char* secs = nextField(s);
    char* answers = nextField(s);
    char* pic = nextField(s);
    char* req = nextField(s);
    float sec = parseF(secs);
    bool hint = sstarts(kind, "hint");
    if (sstarts(kind, "cancel") && !g_uiReady) return;
    if (!hint && !g_uiReady) {
        // (1.23) no Luau bridge: ViceNet.exe draws it itself (never the hint box: it covers half the screen)
        if (*req) { Out& o = g_out; o.reset(); o.raw("{\"t\":\"ui_answer\",\"req\":"); o.str(req); o.raw(",\"a\":-1}"); sendLine(); }
        return;
    }
    if (hint) { showHint(title, body, sec > 0 ? sec : 6.f); return; }
    UiEntry& e = g_uiRing[(g_uiSeq + 1) % 8];
    e.n = g_uiSeq + 1;
    e.line[0] = 0;
    char* L = e.line; size_t cap = sizeof(e.line);
    appendU(L, cap, e.n); appendS(L, cap, "\x1F"); appendS(L, cap, kind); appendS(L, cap, "\x1F");
    appendS(L, cap, title); appendS(L, cap, "\x1F"); appendS(L, cap, body); appendS(L, cap, "\x1F");
    appendS(L, cap, secs); appendS(L, cap, "\x1F");
    for (char* a = answers; *a; ++a) if (*a == '|') *a = '\x1E';
    appendS(L, cap, answers); appendS(L, cap, "\x1F"); appendS(L, cap, pic); appendS(L, cap, "\x1F");
    appendS(L, cap, req); appendS(L, cap, "\n");
    ++g_uiSeq;
    uiRebuildMail();
}

void uiWriteScript() {
    // ...\bin\plugins\ -> ...\bin\scripts\ ; only if the Luau scripts folder is there
    scpy(g_scriptsDir, g_dir, sizeof(g_scriptsDir));
    size_t n = slen(g_scriptsDir);
    if (n) --n;  // drop the trailing backslash
    while (n && g_scriptsDir[n - 1] != '\\') --n;
    g_scriptsDir[n] = 0;
    appendS(g_scriptsDir, sizeof(g_scriptsDir), "scripts\\");
    DWORD at = GetFileAttributesA(g_scriptsDir);
    if (at == INVALID_FILE_ATTRIBUTES || !(at & 0x10)) { g_scriptsDir[0] = 0; logLine("ViceNet: no scripts folder next to plugins: game notices use the hint box"); return; }
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), "vicenet_ui.luau");
    static char src[20000]; src[0] = 0;
    appendS(src, sizeof(src), "-- ViceNet " VN_VERSION ": written by ViceNet.asi at every game start (don't edit).\n"
        "-- Shows ViceNet's notices with the game's own UI (vise.gameui). Needs VISE 0.3.2+.\n"
        "local MAIL = ");
    appendU(src, sizeof(src), uint64_t(uintptr_t(&g_mail)));
    g_uiSession[0] = 0;
    appendU(g_uiSession, sizeof(g_uiSession), (uint64_t(uintptr_t(&g_mail)) ^ GetTickCount64()) & 0xFFFFFFFFFFull);
    appendS(src, sizeof(src), "\nlocal SESSION = \"");
    appendS(src, sizeof(src), g_uiSession);
    appendS(src, sizeof(src), "\"\n");
    appendS(src, sizeof(src), R"LUA(
local NOW = 0  -- ms since the script started, from the ticks' dt (VISE has no vise.uptime_ms; 2.0.28 stopped on it)
local last = -1
local done = -1  -- (2.1.3) the newest entry shown: an entry never shows twice, even if the mailbox changed mid-read
local ack = 0
local answers = {}
local pending = {}
local pics = {}
local picOrder = {}
local function avail()
  local ok, a = pcall(function() return vise.gameui ~= nil and vise.gameui.available() end)
  return ok and a == true
end
local function clean(s)
  s = string.gsub(s or "", "[|;\"\\%c]", " ")
  return s
end
local function save()
  local st = ""
  pcall(function() st = vise.gameui.status() end)
  vise.storage.set("out", SESSION .. "|" .. (avail() and "1" or "0") .. "|" .. tostring(ack) .. "|" .. table.concat(answers, ";") .. "|" .. string.sub(clean(st), 1, 300))
end
local function answer(req, a)
  if req == nil or req == "" then return end
  table.insert(answers, req .. ":" .. tostring(a))
  while #answers > 8 do table.remove(answers, 1) end
end
local function picture(path)
  if path == nil or path == "" then return nil end
  if pics[path] then return pics[path] end
  local ok, key = pcall(vise.gameui.picture_load, path)
  if not ok or not key then return nil end
  pics[path] = key
  table.insert(picOrder, path)
  if #picOrder > 12 then
    local old = table.remove(picOrder, 1)
    pcall(vise.gameui.picture_release, pics[old])
    pics[old] = nil
  end
  return key
end
-- (2.0.86) temporary map blips with words (VISE 0.5: free-text blip labels): a meet's place, until it's over.
-- Through VISE's game_ui facade (scripts\lib\game_ui.luau), loaded the first time a blip is asked for.
local GUI, guiTried = nil, false
local function gui()
  if not guiTried then
    guiTried = true
    local ok, m = pcall(require, "game_ui")
    if ok and type(m) == "table" and m.blip ~= nil then
      GUI = m
      if vise.on_unload ~= nil then pcall(vise.on_unload, function() if GUI ~= nil then pcall(GUI.close_all) end end) end
    else
      vise.log("ViceNet: no game_ui.luau for map blips (" .. tostring(m) .. ")")
    end
  end
  return GUI
end
local blipIds = {}
-- (2.2.11) custom markers (VISE map styles + sprites): "mission" (a gold ! pin) and "work:<0xRRGGBB>" (a briefcase in
-- that colour). A sprite the game can't make falls back to a coloured stock style, then to a plain coloured blip.
local styles = {}
local function markerStyle(G, spec)
  if spec == nil or spec == "" or G == nil or G.map == nil then return nil end
  if styles[spec] ~= nil then return styles[spec] or nil end
  local mp, st = G.map, nil
  local rgb = 0xFFC414
  local img, shape, size = "vicenet_pics/blip_mission.png", "pin", 1.25
  if string.sub(spec, 1, 5) == "work:" then
    rgb = tonumber(string.sub(spec, 6)) or 0x2ECC71
    img, shape, size = "vicenet_pics/blip_work.png", "circle", 1.05
  end
  local nm = "vn_" .. string.gsub(spec, "[^%w]", "_")
  if mp.sprite ~= nil then
    local okS, sp = pcall(mp.sprite, nm, { image = img, shape = shape, fit = "inside", rim = 8, rim_color = 0xFFFFFF, ground = rgb })
    if okS and sp then
      local okT, s2 = pcall(mp.style, nm, { sprite = sp, size = size })
      if okT and s2 then st = s2 end
    end
  end
  if st == nil and mp.style ~= nil then
    local okT, s2 = pcall(mp.style, nm .. "_c", { sprite_color = rgb, frame_color = 0x202020 })
    if okT and s2 then st = s2 end
  end
  if st == nil then vise.log("ViceNet: custom marker " .. spec .. " not available: plain blip") end
  styles[spec] = st or false
  return st
end
local function blipCmd(kind, title, body, req)
  local G = gui()
  local key, x, y, z, col, spec = body, nil, nil, nil, 0x96085F9C, nil
  local bar = string.find(body, "|", 1, true)
  if bar then
    key = string.sub(body, 1, bar - 1)
    local parts = string.split(string.sub(body, bar + 1), "|")
    local c = string.split(parts[1] or "", ",")
    x, y, z = tonumber(c[1]), tonumber(c[2]), tonumber(c[3])
    if parts[2] ~= nil and parts[2] ~= "" then col = tonumber(parts[2]) or col end  -- (2.2.6) its colour (COLOR_* hash)
    if parts[3] ~= nil and parts[3] ~= "" then spec = parts[3] end  -- (2.2.11) a custom marker
  end
  if kind == "unblip" then key = title end
  if G ~= nil and blipIds[key] ~= nil then pcall(G.remove_blip, blipIds[key]); blipIds[key] = nil end
  if kind == "unblip" then return end
  if G == nil or x == nil or y == nil or z == nil then answer(req, -1); return end
  local st = markerStyle(G, spec)
  local okb, id, err = false, nil, nil
  if st ~= nil then okb, id, err = pcall(G.blip, { coords = { x = x, y = y, z = z }, style = st, text = title }) end
  if not okb or id == nil then okb, id, err = pcall(G.blip, { coords = { x = x, y = y, z = z }, color = col, text = title }) end
  if not okb or id == nil then
    vise.log("ViceNet: a blip with words was refused (" .. tostring(okb and err or id) .. "): placing it without them")
    okb, id, err = pcall(G.blip, { coords = { x = x, y = y, z = z }, color = col })
  end
  if okb and id ~= nil then blipIds[key] = id; answer(req, 1)
  else vise.log("ViceNet: blip refused: " .. tostring(okb and err or id)); answer(req, -1) end
end
local tags = {}
local tagGroup = {}
local smsSaid = false
local function run(e)
  local kind, title, body, secs, ans, pic, req = e[2], e[3], e[4], tonumber(e[5]) or 0, e[6], e[7], e[8] or ""
  local tag = nil
  if string.sub(req, 1, 4) == "tag:" then
    tag = req; req = ""
    local slash = string.find(tag, "/", 1, true)  -- "tag:name/req": replaces the tagged one and answers too
    if slash then req = string.sub(tag, slash + 1); tag = string.sub(tag, 1, slash - 1) end
  end
  if tag ~= nil and tags[tag] ~= nil then
    local old = tags[tag]
    if tagGroup[tag] then pcall(vise.gameui.group_close, old) else pcall(vise.gameui.cancel, old) end
    tags[tag] = nil; tagGroup[tag] = nil
    for i = #pending, 1, -1 do if pending[i].id == old then table.remove(pending, i) end end
  end
  if kind == "cancel" then return end
  if kind == "blip" or kind == "unblip" then blipCmd(kind, title, body, req); return end  -- (2.0.86)
  local list = nil
  if ans ~= nil and ans ~= "" then list = string.split(ans, "\30") end
  local key = picture(pic)
  local ok, id
  if kind == "sms" or kind == "call" then
    -- (2.2.6) a text (or a call): GTA VI's own bottom-right phone pill (VISE 0.9.7's VISE::_PHONE_NOTIFY, the
    -- timed form: picture and duration), with the SMS badge and the phone's notification sound. An older VISE
    -- without it: the card, as before.
    local function cstr(s, cap)
      s = string.sub(tostring(s or ""), 1, cap)
      s = string.gsub(s, "[\192-\255][\128-\191]*$", function(c) local b = string.byte(c, 1); local need = b >= 240 and 4 or (b >= 224 and 3 or 2); return #c == need and c or "" end)
      local b = buffer.create(#s + 1); buffer.writestring(b, 0, s); return b
    end
    local ms = math.floor(math.max(secs, 4) * 1000)
    local flags = kind == "call" and 2 or 1
    local pk = tonumber(key) or 0
    local okc, res = pcall(vise.native.call, "VISE::_PHONE_NOTIFY", "u32,buf,buf,buf,u32,u64,u32->u32", 0, cstr(title, 47), cstr(title, 47), cstr(body, 239), flags, pk, ms)
    if (not okc or type(res) ~= "number" or res <= 0) and pk ~= 0 then
      okc, res = pcall(vise.native.call, "VISE::_PHONE_NOTIFY", "u32,buf,buf,buf,u32,u64,u32->u32", 0, cstr(title, 47), cstr(title, 47), cstr(body, 239), flags, 0, ms)
    end
    if okc and type(res) == "number" and res > 0 then
      if req ~= "" then answer(req, 0) end
      return
    end
    if not smsSaid then smsSaid = true; vise.log("ViceNet: the game's phone pill isn't there (VISE 0.9.7+ needed): texts show as cards") end
    kind = "card"
  end
  local raw = string.match(kind, "^hud(%d+)$")
  if kind == "group" then
    -- (2.0.26) the game's interaction group: one prompt per choice (1-4); the pick comes back like a choice's
    local why
    ok, id, why = pcall(vise.gameui.group, title, list or {})
    if not ok or not id then
      vise.log("ViceNet: vise.gameui.group refused (" .. tostring(title) .. "): " .. tostring(ok and (why or id) or id))
      answer(req, -1); return
    end
    if tag ~= nil then tags[tag] = id; tagGroup[tag] = true end
    pending[#pending + 1] = { id = id, req = req, group = true, till = NOW + math.max(secs, 8) * 1000 }
    return
  end
  if raw then
    ok, id = pcall(vise.gameui.hud, tonumber(raw), title, body, key, secs, list)
  else
    ok, id = pcall(vise.gameui.notice, kind, title, body, key, secs, list)
    if (not ok or not id) and key ~= nil then
      ok, id = pcall(vise.gameui.notice, kind, title, body, nil, secs, list)
    end
  end
  if not ok or not id then
    answer(req, -1)
    return
  end
  if tag ~= nil then tags[tag] = id end
  if list ~= nil and req ~= "" then
    pending[#pending + 1] = { id = id, req = req, till = NOW + math.max(secs, 8) * 1000 + 2000 }
  elseif req ~= "" then
    answer(req, 0)
  end
end
local saidReady = false
vise.on_tick(function(dt)
  NOW += (tonumber(dt) or 0) * 1000
  if not vise.native.available() then return end
  if GUI ~= nil and next(blipIds) ~= nil then pcall(GUI.update) end  -- (2.0.86) the facade retries blip removals
  if not saidReady then saidReady = true; save() end
  local changed = false
  local b = vise.memory.read(MAIL + 8, 4)
  if b ~= nil then
    local seq = buffer.readu32(b, 0)
    if last < 0 then last = seq; done = seq end
    if seq ~= last then
      local text = vise.memory.read_string(MAIL + 16) or ""
      for line in string.gmatch(text, "[^\n]+") do
        local e = string.split(line, "\31")
        local n = tonumber(e[1]) or 0
        if n > done then run(e); done = n; ack = n; changed = true end
      end
      last = seq
    end
  end
  for i = #pending, 1, -1 do
    local p = pending[i]
    local ok, a
    if p.group then ok, a = pcall(vise.gameui.group_poll, p.id) else ok, a = pcall(vise.gameui.hud_poll, p.id) end
    if ok and type(a) == "number" and a > 0 then
      if p.group then pcall(vise.gameui.group_close, p.id) end
      answer(p.req, a); table.remove(pending, i); changed = true
    elseif NOW > p.till then
      if p.group then pcall(vise.gameui.group_close, p.id) else pcall(vise.gameui.cancel, p.id) end
      answer(p.req, 0); table.remove(pending, i); changed = true
    end
  end
  if changed then save() end
end)
)LUA");
    HANDLE f = CreateFileA(path, GENERIC_WRITE, 1, nullptr, 2 /* CREATE_ALWAYS */, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) { g_scriptsDir[0] = 0; return; }
    DWORD w = 0; WriteFile(f, src, DWORD(slen(src)), &w, nullptr); CloseHandle(f);
    logLine("ViceNet: wrote scripts\\vicenet_ui.luau (game notices through vise.gameui)");
}

// Every ~0.5 s: the Luau bridge's storage file: ready flag, acks and choice answers, passed on to ViceNet.exe.
uint64_t g_uiNextPoll = 0;
char g_uiSent[8][48];
int g_uiSentN = 0;
void uiPoll() {
    if (!g_scriptsDir[0]) return;
    uint64_t now = nowMs();
    if (now < g_uiNextPoll) return;
    g_uiNextPoll = now + 500;
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), ".data\\vicenet_ui.json");
    HANDLE f = CreateFileA(path, GENERIC_READ, 7, nullptr, OPEN_EXISTING, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    char buf[2048]; DWORD rd = 0; ReadFile(f, buf, sizeof(buf) - 1, &rd, nullptr); CloseHandle(f);
    buf[rd] = 0;
    // {"out":"SESSION|ready|ack|req:a;req:a|status"}
    const char* p = buf;
    while (*p && !(p[0] == '"' && sstarts(p + 1, "out\""))) ++p;
    if (!*p) return;
    p += 5;
    while (*p && *p != '"') ++p;
    if (!*p) return;
    ++p;
    char v[1600]; size_t n = 0;
    while (*p && *p != '"' && n + 1 < sizeof(v)) v[n++] = *p++;
    v[n] = 0;
    char* s = v;
    char* fld[5] = {}; int k = 0;
    fld[k++] = s;
    for (; *s && k < 5; ++s) if (*s == '|') { *s = 0; fld[k++] = s + 1; }
    if (k < 4 || !sstarts(fld[0], g_uiSession) || slen(fld[0]) != slen(g_uiSession)) return;  // an old session's file
    bool ready = fld[1][0] == '1';
    static uint64_t nextState = 0;
    if (ready != g_uiReady || now >= nextState) {  // (2.0.29) and every 10 s: a line sent before ViceNet.exe was connected was lost
        g_uiReady = ready; nextState = now + 10000;
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"ui_bridge\",\"ready\":"); o.raw(ready ? "true" : "false");
        o.raw(",\"hint\":"); o.raw(g_hintOk ? "true" : "false");
        o.raw(",\"status\":"); o.str(k > 4 ? fld[4] : ""); o.ch('}');
        sendLine();
    }
    // answers "req:a;req:a"
    char* a = fld[3];
    while (*a) {
        char* e = a; while (*a && *a != ';') ++a;
        if (*a) *a++ = 0;
        char* c = e; while (*c && *c != ':') ++c;
        if (!*c) continue;
        *c = 0;
        bool seen = false;
        for (int i = 0; i < g_uiSentN; ++i) if (sstarts(g_uiSent[i], e) && slen(g_uiSent[i]) == slen(e)) seen = true;
        if (seen) continue;
        scpy(g_uiSent[g_uiSentN % 8], e, sizeof(g_uiSent[0]));
        if (g_uiSentN < 8) ++g_uiSentN; else { for (int i = 0; i < 7; ++i) scpy(g_uiSent[i], g_uiSent[i + 1], sizeof(g_uiSent[0])); scpy(g_uiSent[7], e, sizeof(g_uiSent[0])); }
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"ui_answer\",\"req\":"); o.str(e); o.raw(",\"a\":"); o.raw(c + 1); o.ch('}');
        sendLine();
    }
}


// ---------------------------------------------------------------- in-game apps (2.0.28)
// VISE 0.4's UI kit and phone app shell are Luau libraries (scripts\lib\ui_kit.luau, phone_app.luau), so a second
// small script (scripts\vicenet_apps.luau) puts ViceNet's settings page on the kit's shared Mods page and draws
// the ViceNet phone inside the game phone's screen. ViceNet.exe sends the page rows (APPSET) and the phone's
// current screen (APPPHONE); they wait here for the script, which reads them with vise.memory.read. What the
// player changes comes back through the script's storage file (scripts\.data\vicenet_apps.json). A VISE without
// those libraries: the script says so and nothing else changes (the F2 phone stays ViceNet's own overlay).
char g_appSession[32];
bool g_appOn = false;  // the script was written
int g_appKit = -1, g_appPhone = -1;
char g_appInst[24];
uint32_t g_appLastEv = 0;
uint64_t g_appNextPoll = 0, g_appNextState = 0;

// (2.0.77) the HUD draw list for the script: one line per command, tab-separated:
//   R x y w h RRGGBBAA | T x y size RRGGBBAA align text | I x y w h AA path | A anchor dy size RRGGBBAA text
// (x, y, w, h, size: fractions of the game window). VISE's UI only reads files under scripts\, so a picture
// is copied there once (scripts\vicenet_img\) and named relative to it.
void hudF(char* b, size_t cap, float v) {
    if (v < 0) { appendS(b, cap, "-"); v = -v; }
    uint64_t q = uint64_t(v * 10000.f + 0.5f);
    appendU(b, cap, q / 10000);
    appendS(b, cap, ".");
    uint64_t fr = q % 10000;
    char d[5] = {char('0' + fr / 1000), char('0' + fr / 100 % 10), char('0' + fr / 10 % 10), char('0' + fr % 10), 0};
    appendS(b, cap, d);
}
void hudHex(char* b, size_t cap, uint32_t v, int digits) {
    char d[9]; for (int i = 0; i < digits; ++i) { int nb = (v >> ((digits - 1 - i) * 4)) & 15; d[i] = char(nb < 10 ? '0' + nb : 'A' + nb - 10); } d[digits] = 0;
    appendS(b, cap, d);
}
char g_hudImgDone[24][80]; int g_hudImgN = 0;
bool hudImage(const char* path, char* rel, size_t cap) {
    const char* base = path; for (const char* q = path; *q; ++q) if (*q == '\\' || *q == '/') base = q + 1;
    if (!*base || slen(base) > 70 || !g_scriptsDir[0]) return false;
    scpy(rel, "vicenet_img/", cap); appendS(rel, cap, base);
    for (int i = 0; i < g_hudImgN; ++i) if (sstarts(g_hudImgDone[i], base) && slen(g_hudImgDone[i]) == slen(base)) return true;
    char dir[600]; scpy(dir, g_scriptsDir, sizeof(dir)); appendS(dir, sizeof(dir), "vicenet_img");
    CreateDirectoryA(dir, nullptr);
    char dst[700]; scpy(dst, dir, sizeof(dst)); appendS(dst, sizeof(dst), "\\"); appendS(dst, sizeof(dst), base);
    CopyFileA(path, dst, FALSE);
    if (GetFileAttributesA(dst) == INVALID_FILE_ATTRIBUTES) return false;
    if (g_hudImgN < 24) scpy(g_hudImgDone[g_hudImgN++], base, 80);
    else { g_hudImgN = 0; }
    return true;
}
// (2.0.86) where each voice slot's speaker is now (their mouth: 0.6 m above the middle), for the script to move
// the sound with them
void vsTick() {
    for (int i = 0; i < 4; ++i) {
        if (!g_vsPed[i].valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(g_vsPed[i])) { g_vsPed[i] = Entity{}; continue; }
        Vector3 p = ENTITY::GET_ENTITY_COORDS(g_vsPed[i], FALSE);
        g_app.vs[i].x = p.x; g_app.vs[i].y = p.y; g_app.vs[i].z = p.z + 0.6f;
    }
}
void hudPublish() {
    const DrawList& d = g_lists[g_front];
    static char b[sizeof(g_app.hud)];
    b[0] = 0;
    size_t cap = sizeof(b);
    for (int i = 0; i < d.n; ++i) {
        const DrawCmd& c = d.cmd[i];
        if (slen(b) + 600 > cap) break;
        char t[2] = {char(c.type), 0};
        const char* txt = (c.type == 'R') ? "" : d.text + c.text;
        if (c.type == 'R') {
            appendS(b, cap, "R\t"); hudF(b, cap, c.x); appendS(b, cap, "\t"); hudF(b, cap, c.y); appendS(b, cap, "\t");
            hudF(b, cap, c.w); appendS(b, cap, "\t"); hudF(b, cap, c.h); appendS(b, cap, "\t"); hudHex(b, cap, c.rgba, 8);
        } else if (c.type == 'T') {
            appendS(b, cap, "T\t"); hudF(b, cap, c.x); appendS(b, cap, "\t"); hudF(b, cap, c.y); appendS(b, cap, "\t");
            hudF(b, cap, c.h); appendS(b, cap, "\t"); hudHex(b, cap, c.rgba, 8); appendS(b, cap, "\t"); appendU(b, cap, c.align);
            appendS(b, cap, "\t"); appendS(b, cap, txt);
        } else if (c.type == 'I') {
            char rel[100];
            scpy(rel, "-", sizeof(rel));  // (2.0.79) the script draws a placeholder (VISE's draw_image broke its fonts)
            (void)hudImage;
            appendS(b, cap, "I\t"); hudF(b, cap, c.x); appendS(b, cap, "\t"); hudF(b, cap, c.y); appendS(b, cap, "\t");
            hudF(b, cap, c.w); appendS(b, cap, "\t"); hudF(b, cap, c.h); appendS(b, cap, "\t"); hudHex(b, cap, c.rgba & 0xFF, 2);
            appendS(b, cap, "\t"); appendS(b, cap, rel);
        } else if (c.type == 'A') {
            appendS(b, cap, "A\t"); appendU(b, cap, uint64_t(c.w)); appendS(b, cap, "\t"); hudF(b, cap, c.y); appendS(b, cap, "\t");
            hudF(b, cap, c.h); appendS(b, cap, "\t"); hudHex(b, cap, c.rgba, 8); appendS(b, cap, "\t"); appendS(b, cap, txt);
        } else continue;
        (void)t;
        appendS(b, cap, "\n");
    }
    size_t n = slen(b);
    memcpy(g_app.hud, b, n + 1);
    g_app.hudLen = uint32_t(n);
    ++g_app.hudSeq;
}
void appStore(bool phone, const char* s) {
    char* d = phone ? g_app.ph : g_app.set;
    size_t cap = phone ? sizeof(g_app.ph) : sizeof(g_app.set);
    size_t n = slen(s);
    if (n + 1 > cap) n = cap - 1;
    memcpy(d, s, n); d[n] = 0;
    if (phone) {  // the head's last field: opened from the icon on the game's phone
        const char* e = d; while (*e && *e != 0x1D) ++e;
        g_phTile = e - d > 2 && e[-1] == '1' && e[-2] == 0x1F;
    }
    if (phone) { g_app.phLen = uint32_t(n); ++g_app.phSeq; }
    else { g_app.setLen = uint32_t(n); ++g_app.setSeq; }
}

void appWriteScript() {
    if (!g_scriptsDir[0]) return;
    // (2.0.65) a real font for the phone screen (VISE's load_font only reads fonts under scripts\): Windows' own
    // Segoe UI Semibold (else Segoe UI), copied from this PC's Fonts folder once - nothing shipped with ViceNet
    {
        char dir[600]; scpy(dir, g_scriptsDir, sizeof(dir)); appendS(dir, sizeof(dir), "vicenet_fonts");
        CreateDirectoryA(dir, nullptr);
        char dst[700]; scpy(dst, dir, sizeof(dst)); appendS(dst, sizeof(dst), "\\vicenet.ttf");
        if (GetFileAttributesA(dst) == INVALID_FILE_ATTRIBUTES) {
            char win[300] = {0};
            if (GetWindowsDirectoryA(win, sizeof(win))) {
                char src1[400]; scpy(src1, win, sizeof(src1)); appendS(src1, sizeof(src1), "\\Fonts\\seguisb.ttf");
                char src2[400]; scpy(src2, win, sizeof(src2)); appendS(src2, sizeof(src2), "\\Fonts\\segoeui.ttf");
                if (!CopyFileA(src1, dst, TRUE)) CopyFileA(src2, dst, TRUE);
            }
        }
    }
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), "vicenet_apps.luau");
    static char src[48000]; src[0] = 0;
    appendS(src, sizeof(src), "-- ViceNet " VN_VERSION ": written by ViceNet.asi at every game start (don't edit).\n"
        "-- ViceNet's settings page (its own key, and on the UI kit's Mods page) and the ViceNet phone in the game phone. Needs VISE 0.4+.\n"
        "local APP = ");
    appendU(src, sizeof(src), uint64_t(uintptr_t(&g_app)));
    g_appSession[0] = 0;
    appendU(g_appSession, sizeof(g_appSession), (uint64_t(uintptr_t(&g_app)) ^ (GetTickCount64() * 7919)) & 0xFFFFFFFFFFull);
    // (2.0.77) where the HUD draw list and the overhead anchors are in g_app
    appendS(src, sizeof(src), "\nlocal HUD_SEQ, HUD_DATA, ANCH_SEQ, ANCH_DATA, HUD_CAP = ");
    appendU(src, sizeof(src), __builtin_offsetof(AppMail, hudSeq)); appendS(src, sizeof(src), ", ");
    appendU(src, sizeof(src), __builtin_offsetof(AppMail, hud)); appendS(src, sizeof(src), ", ");
    appendU(src, sizeof(src), __builtin_offsetof(AppMail, anchSeq)); appendS(src, sizeof(src), ", ");
    appendU(src, sizeof(src), __builtin_offsetof(AppMail, anch)); appendS(src, sizeof(src), ", ");
    appendU(src, sizeof(src), sizeof(g_app.hud));
    appendS(src, sizeof(src), "\nlocal VS_BASE, VS_SIZE = ");
    appendU(src, sizeof(src), __builtin_offsetof(AppMail, vs)); appendS(src, sizeof(src), ", ");
    appendU(src, sizeof(src), sizeof(AppMail::VSlot));
    appendS(src, sizeof(src), "\nlocal SESSION = \"");
    appendS(src, sizeof(src), g_appSession);
    appendS(src, sizeof(src), "\"\n");
    appendS(src, sizeof(src), R"LUA(
local okKit, UI = pcall(require, "ui_kit")
if not okKit or type(UI) ~= "table" then UI = nil end
local okPh, PhoneApp = pcall(require, "phone_app")
if not okPh or type(PhoneApp) ~= "table" then PhoneApp = nil end
local okSc, PhoneScreen = pcall(require, "vicenet_phone_screen")  -- ViceNet on the phone's own display
local SCREEN = nil
if okSc and type(PhoneScreen) == "table" then SCREEN = PhoneScreen.new(function(s) vise.log("ViceNet phone: " .. s) end)
else vise.log("ViceNet phone: no scripts\\lib\\vicenet_phone_screen.luau: the panel as before") end
local onScreen, tileSeen, goneFor = false, false, 0
local INST = tostring(math.random(1, 999999999))
local NOW = 0  -- ms, from the ticks' dt
local evs, evn = {}, 0
local registered = false
local hudFrames, hudSeen, hudAt = 0, -1, -100000
local lastSave = 0
local function clean(s) return (string.gsub(tostring(s or ""), "[|;\"\\%c]", " ")) end
-- (2.0.65) the game's own phone open (VISE can't open it for us): only then is ViceNet drawn inside it
local phoneOpenNow = false
local function gamePhoneOpen()
  if type(vise.gameui) ~= "table" or type(vise.gameui.phone) ~= "table" or vise.gameui.phone.is_open == nil then return false end
  local ok, r = pcall(vise.gameui.phone.is_open)
  return ok and r == true
end
-- (2.1.52) ViceNet tells ViceNet.exe its phone app is drawn only when it really is (drawn in the last 1.5 s, or a
-- screen just asked for): otherwise ViceNet.exe draws its own panel. A phone app open but not drawn held the
-- phone's keys (Up, Down, Enter) for nothing, and no app on the phone opened.
-- (2.1.53) 2.1.52 waited for a drawn frame before saying so, but ViceNet.exe only sends the screen once it's said:
-- nothing was ever drawn. Now: the phone up and the HUD alive is "yes"; only a screen that came and wasn't drawn
-- within 1.5 s turns it to "no", until the phone is put away (and the reason is logged once).
local phoneDrewAt, viewAt, phoneFailed, failSaid = -100000, -100000, false, false
local hudWhy = "?"
local function phoneOk()
  if not (NOW - hudAt < 3000 and phoneOpenNow) then return false end
  return not phoneFailed
end
local function hudOk() return NOW - hudAt < 3000 end  -- (2.0.77) the HUD callback is being drawn
-- (2.0.86) VISE 0.5's sounds in the world (vise.audio.play_at): NPC voices come from the speaker
local function audOk() return vise.audio ~= nil and vise.audio.play_at ~= nil and vise.audio.listener ~= nil end
local function save()
  lastSave = NOW
  vise.storage.set("out", SESSION .. "|" .. INST .. "|" .. (registered and "1" or "0") .. "|" .. (phoneOk() and "1" or "0") .. "|" .. (hudOk() and "1" or "0") .. (audOk() and "a" or "") .. "|" .. table.concat(evs, ";"))
end
local function event(s)
  vise.log("ViceNet page: " .. tostring(s))  -- (2.1.29) every change, so a lost one shows where it stopped
  evn += 1
  table.insert(evs, tostring(evn) .. ":" .. clean(s))
  while #evs > 12 do table.remove(evs, 1) end
  save()
end
local function readText(at, len)
  local parts, off = {}, 0
  while off < len do
    local n = math.min(4096, len - off)
    local b = vise.memory.read(at + off, n)
    if b == nil then return nil end
    table.insert(parts, buffer.readstring(b, 0, n))
    off += n
  end
  return table.concat(parts)
end
-- block: seq at +seqOff, length after it, text at +dataOff
local seen = {}
local function readBlock(seqOff, dataOff, cap)
  local h = vise.memory.read(APP + seqOff, 8)
  if h == nil then return nil end
  local seq, len = buffer.readu32(h, 0), math.min(buffer.readu32(h, 4), cap)
  if seen[seqOff] == seq then return nil end
  local t = readText(APP + dataOff, len)
  local h2 = vise.memory.read(APP + seqOff, 4)
  if t == nil or h2 == nil or buffer.readu32(h2, 0) ~= seq then return nil end
  seen[seqOff] = seq
  return t
end

-- Settings: a purple page, built fresh from the newest rows each time it's opened from the Mods page
local setModel = ""
local function fmt(v) return string.format("%g", tonumber(v) or 0) end
local function buildPage()
  local tabs, byTab = {}, {}
  for _, line in ipairs(string.split(setModel, "\29")) do
    local f = string.split(line, "\31")
    if #f >= 11 then
      local key, tab, kind, label, val, desc = f[1], f[2], f[3], f[4], f[5], f[11]
      local t = byTab[tab]
      if t == nil then t = { name = tab, rows = {} }; byTab[tab] = t; table.insert(tabs, t) end
      local row = nil
      if kind == "toggle" then
        row = UI.toggle(label, val == "1", function(on) event("s=" .. key .. "=" .. (on and "1" or "0")) end, { id = key, desc = desc })
      elseif kind == "slider" then
        local mn, mx, st = tonumber(f[8]) or 0, tonumber(f[9]) or 1, tonumber(f[10]) or 1
        row = UI.slider(label, { min = mn, max = mx, step = st, value = math.clamp(tonumber(val) or mn, mn, mx), id = key, desc = desc },
          function(v) event("s=" .. key .. "=" .. fmt(v)) end)
      elseif kind == "choice" then
        local opts, labels = string.split(f[6], "\30"), string.split(f[7], "\30")
        local idx = 1
        for i, o in ipairs(opts) do if o == val then idx = i end end
        row = UI.choice(label, labels, idx, function(_text, i) if opts[i] ~= nil then event("s=" .. key .. "=" .. opts[i]) end end, { id = key, desc = desc })
      end
      if row ~= nil then table.insert(t.rows, row) end
    end
  end
  if #tabs == 0 then
    tabs = { { name = "ViceNet", rows = { UI.info("ViceNet.exe", "not connected yet", { desc = "Start the game with ViceNet.exe running." }) } } }
  end
  return UI.page({ title = "ViceNet", tabs = tabs })
end
local curPage = nil
local function openPage()
  local p = buildPage()
  if p == nil then return end
  curPage = p
  if p.open ~= nil then p:open() else UI.focus(p) end
end
-- (2.0.87) ViceNet's own key: opens the page, or closes it when it's already open
local function togglePage()
  if curPage ~= nil and UI.is_open ~= nil and UI.is_open(curPage) then
    if curPage.close ~= nil then curPage:close() else UI.toggle_open(curPage) end
    curPage = nil
    return
  end
  openPage()
end
-- (2.0.89) not on VISE's shared Mods page any more (F10 / LB+RB opened it there): the page opens only with
-- ViceNet's own key (and Up in the text box). The UI kit still runs it (UI.tick below).
registered = UI ~= nil

-- Phone: ViceNet.exe works the phone (same keys as the F2 phone); this draws its screen inside the game phone
local view = nil
local app = nil
if PhoneApp ~= nil then
  local ok, a = pcall(PhoneApp.create_app, { id = "vicenet", title = "Messages", subtitle = "", rows = {} })
  if ok then app = a else PhoneApp = nil end
end
local function parseView(text)
  if text == nil or text == "" then return nil end
  local items = string.split(text, "\29")
  local head = string.split(items[1], "\31")
  local v = { title = head[1] or "", sub = head[2] or "", hint = head[3] or "", status = head[4] or "", clock = head[5] or "", role = head[6] or "", mgr = head[7] == "1", tile = head[8] == "1", items = {}, thread = false }
  for i = 2, #items do
    local f = string.split(items[i], "\31")
    local it = { k = f[1] or "", a = f[2] or "", b = f[3] or "", c = f[4] or "", role = f[5] or "", mgr = f[6] == "1" }
    if it.k == "i" then v.thread = true end
    if it.k == "g" then v.glass = it else table.insert(v.items, it) end
  end
  return v
end
local WHITE, DIM, ACC, SEL, GOOD, WARN = { 0.95, 0.96, 0.99, 1 }, { 0.6, 0.64, 0.72, 1 }, { 0.98, 0.28, 0.56, 1 }, { 0.22, 0.18, 0.30, 0.98 }, { 0.55, 0.94, 0.66, 1 }, { 1, 0.72, 0.3, 1 }
-- (2.0.65) a real font at the screen's own pixel size (crisp; the overlay's default font was scaled up), and
-- measured text cached: re-measuring every word of every message every frame was the lag
local FONT, FONTPX = nil, 0
local wcache, wcount = {}, 0
local function useFont()
  if vise.ui.load_font == nil or vise.ui.push_font == nil then return false end
  local _, vh = vise.ui.viewport_size()
  local px = math.clamp(math.floor((tonumber(vh) or 1080) * 0.0175 + 0.5), 13, 36)
  if px ~= FONTPX then FONTPX = px; FONT = nil; wcache = {}; wcount = 0 end
  if FONT == nil then FONT = vise.ui.load_font("vicenet_fonts/vicenet.ttf", px) end
  if FONT == nil then return false end
  return vise.ui.push_font(FONT)
end
local function text(x, y, s, c) vise.ui.draw_text(x, y, s, c[1], c[2], c[3], c[4]) end
local twc = {}
local function tw(s)
  local v = twc[s]
  if v ~= nil then return v end
  local w = vise.ui.measure_text(s); v = tonumber(w) or (#s * 7)
  wcount += 1
  if wcount > 4000 then twc = {}; wcache = {}; wcount = 0 end
  twc[s] = v
  return v
end
local LH = 0
local lastPushed = nil
local function lineH() if LH == 0 then local _, h = vise.ui.measure_text("Ag"); LH = math.max(12, (tonumber(h) or 14)) + 2 end return LH end
local function wrap0(s, maxw)
  local out, line = {}, ""
  for word in string.gmatch(s, "%S+") do
    local t = (line == "") and word or (line .. " " .. word)
    if line ~= "" and tw(t) > maxw then table.insert(out, line); line = word else line = t end
  end
  if line ~= "" then table.insert(out, line) end
  if #out == 0 then out[1] = "" end
  return out
end
local function wrap(s, maxw)
  local k = tostring(math.floor(maxw)) .. "\1" .. s
  local v = wcache[k]
  if v == nil then v = wrap0(s, maxw); wcache[k] = v; wcount += 1 end
  return v
end
local function fit(s, maxw)
  if tw(s) <= maxw then return s end
  while #s > 1 and tw(s .. "...") > maxw do s = string.sub(s, 1, #s - 1) end
  return s .. "..."
end
local function tail(s, maxw)
  while #s > 1 and tw(s) > maxw do s = string.sub(s, 2) end
  return s
end
-- (2.1.61) an employee's role, bold (drawn twice a pixel apart), and a green M for a manager, after x; returns the width
local function roleTag(x, y, role, mgr, maxw)
  if role == "" then return 0 end
  local s = fit(role, maxw - (mgr and 18 or 0))
  text(x, y, s, WHITE); text(x + 1, y, s, WHITE)
  local w = tw(s) + 1
  if mgr then text(x + w + 6, y, "M", GOOD); text(x + w + 7, y, "M", GOOD); w = w + 6 + tw("M") + 1 end
  return w
end
local function noteCol(c) if c == "good" then return GOOD elseif c == "warn" then return WARN end return DIM end
local function drawList(x, y, w, h, items)
  local lh = lineH()
  local hs, sel = {}, 0
  for i, it in ipairs(items) do
    if it.k == "C" or it.k == "R" or it.k == "B" then sel = i end
    if it.k == "C" or it.k == "c" then hs[i] = lh * 2 + 12
    elseif it.k == "n" then hs[i] = #wrap(it.a, w - 16) * lh + 6
    elseif it.k == "f" then hs[i] = lh + 18
    else hs[i] = lh + 10 end
  end
  local first = 1
  if sel > 0 then
    local total = 0
    for i = sel, 1, -1 do
      total += hs[i]
      if total > h then first = i + 1; break end
    end
  end
  local cy = y
  for i = first, #items do
    local it, rh = items[i], hs[i]
    if cy + rh > y + h then break end
    local on = it.k == "C" or it.k == "R" or it.k == "B"
    if on then
      vise.ui.draw_rect(x, cy, w, rh - 2, SEL[1], SEL[2], SEL[3], SEL[4], 7)
      vise.ui.draw_rect(x, cy + 4, 3, rh - 10, ACC[1], ACC[2], ACC[3], ACC[4], 2)
    end
    if it.k == "C" or it.k == "c" then
      local badge = tonumber(it.c) or 0
      local right = 10
      if badge > 0 then
        local s = tostring(badge)
        local bw = tw(s) + 12
        vise.ui.draw_rect(x + w - bw - 6, cy + 6, bw, lh, ACC[1], ACC[2], ACC[3], 1, 8)
        text(x + w - bw, cy + 7, s, WHITE)
        right = bw + 14
      end
      local nm = fit(it.a, w - 20 - right - (it.role ~= "" and 60 or 0))
      text(x + 10, cy + 5, nm, WHITE)
      if it.role ~= "" then roleTag(x + 10 + tw(nm) + 8, cy + 5, it.role, it.mgr, w - 28 - right - tw(nm)) end
      text(x + 10, cy + 5 + lh, fit(it.b, w - 20), badge > 0 and WHITE or (it.b == "typing..." and GOOD or DIM))
    elseif it.k == "R" or it.k == "r" then
      local rw = 0
      if it.b ~= "" then rw = tw(it.b) + 10; text(x + w - rw, cy + 5, it.b, ACC) end
      text(x + 10, cy + 5, fit(it.a, w - 20 - rw), WHITE)
    elseif it.k == "B" or it.k == "b" then
      text(x + (w - tw(it.a)) / 2, cy + 5, it.a, GOOD)
    elseif it.k == "n" then
      for k, l in ipairs(wrap(it.a, w - 16)) do text(x + 8, cy + 2 + (k - 1) * lh, l, noteCol(it.b)) end
    elseif it.k == "f" then
      vise.ui.draw_rect(x + 4, cy + 2, w - 8, lh + 12, 0.15, 0.16, 0.2, 1, 8)
      local caret = (math.floor(hudFrames / 30) % 2 == 0) and "|" or " "
      if it.a == "" then text(x + 12, cy + 8, it.b .. caret, DIM) else text(x + 12, cy + 8, tail(it.a, w - 30) .. caret, WHITE) end
    end
    cy += rh
  end
end
local function drawThread(x, y, w, h, items)
  local lh = lineH()
  local inp, ments, msgs, top = nil, {}, {}, nil
  for _, it in ipairs(items) do
    if it.k == "i" then inp = it
    elseif it.k == "@" or it.k == "@!" then table.insert(ments, it)
    elseif it.k == "n" then top = it
    else table.insert(msgs, it) end
  end
  local ih = lh + 12
  local iy = y + h - ih
  vise.ui.draw_rect(x + 2, iy, w - 4, ih, 0.15, 0.16, 0.2, 1, 9)
  local caret = (math.floor(hudFrames / 30) % 2 == 0) and "|" or " "
  if inp == nil or inp.a == "" then text(x + 10, iy + 6, ((inp and inp.b) or "Text message") .. caret, DIM)
  else text(x + 10, iy + 6, tail(inp.a, w - 28) .. caret, WHITE) end
  local miny = y + (top and lh + 4 or 0)
  if top then text(x + (w - tw(top.a)) / 2, y, top.a, DIM) end
  local cy = iy - 6
  local maxw = math.floor(w * 0.86)
  for i = #msgs, 1, -1 do
    local m = msgs[i]
    if m.k == "t" then
      if cy - lh - 8 < miny then break end
      cy -= lh + 8
      vise.ui.draw_rect(x + 4, cy, tw("...") + 18, lh + 6, 0.17, 0.18, 0.22, 1, 9)
      text(x + 13, cy + 2, "...", WHITE)
      cy -= 6
    elseif m.k == "e" then
      local ls = wrap(m.a, w - 20)
      local bh = #ls * lh
      if cy - bh < miny then break end
      cy -= bh
      for k, l in ipairs(ls) do text(x + (w - tw(l)) / 2, cy + (k - 1) * lh, l, DIM) end
      cy -= 6
    elseif m.k == "q" then
      -- (2.2.5) the quest a text offers; (2.2.9) Accept / Deny / Deny (Silent) side by side as words on one line,
      -- the selected one in < > (Accept until you move)
      -- (2.2.11) up to 7 lines, fewer when there's less room: the choices always show (two rows if one won't fit)
      local ls = wrap(m.a, w - 24)
      local live = m.b == "1"
      local rows = {}
      if live then
        local labels, parts = {"Accept", "Deny", "Deny (Silent)"}, {}
        local sel = tonumber(m.c) or 0
        if sel < 0 or sel > 2 then sel = 0 end
        for i, l in ipairs(labels) do parts[i] = (i - 1 == sel) and ("< " .. l .. " >") or l end
        local one = table.concat(parts, "  ")
        if fit(one, w - 20) == one then rows = {one} else rows = {parts[1] .. "  " .. parts[2], parts[3]} end
      end
      local maxL = 7
      while maxL > 1 and (maxL * lh + #rows * (lh + 2) + 12) > (cy - miny) do maxL -= 1 end
      if #ls > maxL then local c = {} for k = 1, maxL do c[k] = ls[k] end c[maxL] = c[maxL] .. " ..." ls = c end
      local bh = #ls * lh + #rows * (lh + 2) + 10
      if cy - bh < miny then break end
      cy -= bh
      vise.ui.draw_rect(x + 4, cy, w - 8, bh, 0.20, 0.17, 0.10, 1, 8)
      for k, l in ipairs(ls) do text(x + 10, cy + 3 + (k - 1) * lh, l, WARN) end
      for k, r in ipairs(rows) do text(x + 10, cy + 6 + #ls * lh + (k - 1) * (lh + 2), fit(r, w - 20), WHITE) end
      cy -= 6
    else
      local mine = m.k == "m>"
      local ls = wrap(m.a, maxw - 12)
      local bw = 0
      for _, l in ipairs(ls) do bw = math.max(bw, tw(l)) end
      local acts = m.c ~= "" and wrap(m.c, maxw - 12) or {}
      for _, al in ipairs(acts) do bw = math.max(bw, tw(al)) end
      bw += 12
      local bh = #ls * lh + 6 + #acts * lh
      local sh = m.b ~= "" and lh or 0
      if cy - bh - sh < miny then break end
      cy -= bh
      local bx = mine and (x + w - 4 - bw) or (x + 4)
      if mine then vise.ui.draw_rect(bx, cy, bw, bh, 0.17, 0.48, 0.94, 1, 10)
      else vise.ui.draw_rect(bx, cy, bw, bh, 0.17, 0.18, 0.22, 1, 10) end
      for k, l in ipairs(ls) do text(bx + 6, cy + 3 + (k - 1) * lh, l, WHITE) end
      for k, al in ipairs(acts) do text(bx + 6, cy + 3 + (#ls + k - 1) * lh, al, GOOD) end
      if sh > 0 then
        cy -= sh
        if mine then text(x + w - 6 - tw(m.b), cy, m.b, DIM) else text(x + 6, cy, m.b, DIM) end
      end
      cy -= 3
    end
  end
  if #ments > 0 then
    local mh = #ments * (lh + 4) + 8
    local my = iy - mh - 4
    vise.ui.draw_rect(x + 4, my, w - 8, mh, 0.12, 0.14, 0.18, 0.98, 8)
    for k, it in ipairs(ments) do
      local ry = my + 4 + (k - 1) * (lh + 4)
      if it.k == "@!" then vise.ui.draw_rect(x + 6, ry, w - 12, lh + 4, SEL[1], SEL[2], SEL[3], SEL[4], 6) end
      text(x + 12, ry + 2, fit("@" .. it.a, w - 24), WHITE)
    end
  end
end
local function drawBody(x, y, w, h)
  local v = view
  if v == nil then return end
  local lh = lineH()
  local foot = 0
  local hls = v.hint ~= "" and wrap(v.hint, w - 8) or {}
  if #hls > 3 then hls = { hls[1], hls[2], hls[3] } end
  foot += #hls * lh + (#hls > 0 and 4 or 0)
  if v.status ~= "" then foot += lh * 2 + 4 end
  local bh = h - foot
  if v.thread then drawThread(x, y, w, bh, v.items) else drawList(x, y, w, bh, v.items) end
  local fy = y + bh + 2
  if v.status ~= "" then
    for k, l in ipairs(wrap(v.status, w - 12)) do
      if k > 2 then break end
      text(x + (w - tw(l)) / 2, fy, l, WARN); fy += lh
    end
  end
  for k, l in ipairs(hls) do text(x + (w - tw(l)) / 2, fy + 2 + (k - 1) * lh, l, DIM) end  -- (2.0.65) all of it, wrapped
end
-- (2.1.51) Where the phone's glass is on the window, 0..1 (x, y, w, h): the upright part of the handset's screen,
-- from the glass's corners measured at 16:9 (on foot, at a car's wheel; Jason and Lucia hold it differently), so
-- ViceNet's app is drawn ON the phone. VISE's own phone rectangle (0.775, 0.445: beside the handset) was where it
-- drew before. Settings (Notices & phone) can set each by hand; first person uses its own when set.
local GLASS = {
  foot = { 0.4125, 0.1900, 0.1325, 0.5875 },
  car = { 0.5790, 0.2190, 0.2025, 0.6265 },
  lucia = { 0.4950, 0.1290, 0.1580, 0.6440 },
  luciacar = { 0.5640, 0.2290, 0.2040, 0.6370 },
}
local function nat(name, sig, ...)
  if vise.native == nil or vise.native.call == nil then return nil end
  local ok, r = pcall(vise.native.call, name, sig, ...)
  if ok then return r end
  return nil
end
local function parseRect(s)
  if type(s) ~= "string" then return nil end
  local x, y, w, h = string.match(s, "^%s*([%d.]+)[%s,]+([%d.]+)[%s,]+([%d.]+)[%s,]+([%d.]+)%s*$")
  x, y, w, h = tonumber(x), tonumber(y), tonumber(w), tonumber(h)
  if x and y and w and h and w > 0.02 and h > 0.02 and x + w <= 1.001 and y + h <= 1.001 then return { x, y, w, h } end
  return nil
end
-- (2.1.52) the game is read only from the script tick (glassTick, every 0.5 s while the phone is open), never from
-- the HUD callback: 2.1.51 called natives from the drawing callback, and with it no app on the phone opened
-- (the game's own, Hot CofVIe's, PandaMart's, ViceNet's)
local glassKey, glassAt = "foot", -100000
local upAt, upNow = -100000, true
local function glassTick()
  if not phoneOpenNow or NOW - glassAt < 500 then return end
  glassAt = NOW
  local me = nat("PLAYER::PLAYER_PED_ID", "->h")
  local inCar = me ~= nil and nat("PED::IS_PED_IN_ANY_VEHICLE", "h,b->b", me, false) == true
  local fp = nat("CAMERA::IS_FIRST_PERSON_CAMERA_ACTIVE", "->b") == true
  local lucia = nat("PLAYER::_GET_PLAYER_CHARACTER_HASH", "i32->u32", 0) == 0xD058819F
  glassKey = (fp and "fp" or "") .. (lucia and "lucia" or "") .. (inCar and "car" or "")
  -- the handset really held up (the home object exists without it): the game's phone state 9, when readable
  local st = me ~= nil and nat("MOBILE::_GET_MOBILE_PHONE_STATE_FOR_PED", "h->i32", me) or nil
  upNow = st == nil or st == 9
end
local function glassRect()
  local g = view and view.glass
  local fpOn = string.sub(glassKey, 1, 2) == "fp"
  local car = string.find(glassKey, "car", 1, true) ~= nil
  local lucia = string.find(glassKey, "lucia", 1, true) ~= nil
  local r = nil
  if fpOn and g then r = parseRect(g.c) end
  if r == nil and g then r = parseRect(car and g.b or g.a) end
  if r == nil then
    if lucia then r = car and GLASS.luciacar or GLASS.lucia else r = car and GLASS.car or GLASS.foot end
  end
  local vw, vh = vise.ui.viewport_size()
  vw, vh = tonumber(vw) or 1920, tonumber(vh) or 1080
  -- another shape than 16:9: the x places scaled about the middle (the handset is held before the camera)
  local k = (16 / 9) / (vw / vh)
  local x = 0.5 + (r[1] - 0.5) * k
  return { x = x * vw, y = r[2] * vh, w = r[3] * k * vw, h = r[4] * vh }
end
hudWhy = "the drawing callback never ran"
if vise.ui ~= nil and vise.ui.on_hud ~= nil then
  vise.ui.on_hud(function()
    if view == nil or not phoneOpenNow or onScreen then return end
    if not upNow then hudWhy = "the handset isn't held up (phone state)"; return end
    -- (2.0.65) drawn by ViceNet itself on the game phone's screen: no "VISE OS" bar, no second footer
    local okR, r = pcall(glassRect)
    if not okR or r == nil or (r.w or 0) < 60 then hudWhy = "no place for it: " .. tostring(r); return end
    local pushed = useFont()
    if pushed ~= lastPushed then lastPushed = pushed; twc = {}; wcache = {}; wcount = 0 end
    LH = 0
    local x, y, w, h = r.x, r.y, r.w, r.h
    vise.ui.push_clip_rect(x, y, w, h)
    vise.ui.draw_rect(x, y, w, h, 0.05, 0.06, 0.08, 0.98, 12)
    local lh = lineH()
    local hh = (view.sub ~= "" and lh * 2 or lh) + 10
    vise.ui.draw_rect(x, y, w, hh, 0.10, 0.11, 0.15, 1, 12)
    vise.ui.draw_rect(x, y + hh - 2, w, 2, 0.97, 0.70, 0.82, 1, 0)  -- (2.1.53) the app's accent under its title bar
    local clock = view.clock or ""
    local cw = clock ~= "" and tw(clock) + 10 or 0
    text(x + 10, y + 5, fit(view.title, w - 20 - cw), WHITE)
    if clock ~= "" then text(x + w - 10 - tw(clock), y + 5, clock, DIM) end
    if view.sub ~= "" then
      local sb = fit(view.sub, w - 20 - (view.role ~= "" and 70 or 0))
      text(x + 10, y + 5 + lh, sb, DIM)
      if view.role ~= "" then roleTag(x + 10 + tw(sb) + 8, y + 5 + lh, view.role, view.mgr, w - 28 - tw(sb)) end
    end
    local okB, errB = pcall(drawBody, x + 5, y + hh + 4, w - 10, h - hh - 8)
    vise.ui.pop_clip_rect()
    if okB then phoneDrewAt = NOW else hudWhy = "drawing failed: " .. tostring(errB) end
    if pushed then vise.ui.pop_font() end
    LH = 0
  end)
end

-- (2.0.77) ViceNet's whole HUD (subtitles, overhead lines, text box, phone, notices) drawn here, in the game's
-- own frame, so screenshots and streams have it. ViceNet.asi passes the draw list ViceNet.exe makes.
local HUD = {}
local ANCH = {}
local HFONT = {}
local hwc, hwn = {}, 0
local RPC = { 0xF7 / 255, 0xB2 / 255, 0xD2 / 255 }
local function hcol(h)
  local v = tonumber(h, 16) or 0
  return { bit32.rshift(v, 24) / 255, bit32.band(bit32.rshift(v, 16), 255) / 255, bit32.band(bit32.rshift(v, 8), 255) / 255, bit32.band(v, 255) / 255 }
end
-- (2.0.79) VISE's font atlas has Latin-1 only: other punctuation drew as "?" (the "…" of a cut-off line)
local HSUB = { ["\u{2026}"] = "...", ["\u{2019}"] = "'", ["\u{2018}"] = "'", ["\u{201C}"] = '"', ["\u{201D}"] = '"',
  ["\u{2013}"] = "-", ["\u{2014}"] = "-", ["\u{2192}"] = "->", ["\u{2190}"] = "<-", ["\u{2022}"] = "\u{00B7}" }
local function hclean(s)
  if not string.find(s, "[\128-\255]") then return s end
  for k, v in pairs(HSUB) do s = string.gsub(s, k, v) end
  return s
end
local function hsegs(s)
  s = hclean(s)
  if string.byte(s, 1) == 2 then return { { string.sub(s, 2), false } } end
  if not string.find(s, "*", 1, true) then return { { s, false } } end
  local out, rp, i, n = {}, false, 1, #s
  while i <= n do
    local j = string.find(s, "*", i, true)
    if j == nil then table.insert(out, { string.sub(s, i), rp }); break end
    table.insert(out, { string.sub(s, i, j - 1), rp })
    if rp or string.find(s, "*", j + 1, true) then rp = not rp end
    i = j + 1
  end
  return out
end
local function hparse(t)
  local list = {}
  for _, l in ipairs(string.split(t, "\n")) do
    local f = string.split(l, "\t")
    local k = f[1]
    if k == "R" and #f >= 6 then
      table.insert(list, { k = "R", x = tonumber(f[2]) or 0, y = tonumber(f[3]) or 0, w = tonumber(f[4]) or 0, h = tonumber(f[5]) or 0, c = hcol(f[6]) })
    elseif k == "T" and #f >= 7 then
      local c = { k = "T", x = tonumber(f[2]) or 0, y = tonumber(f[3]) or 0, s = tonumber(f[4]) or 0.02, h = f[5], a = tonumber(f[6]) or 0, t = table.concat(f, " ", 7) }
      -- (2.0.78) the overlay's "bold" is the same text drawn twice a hair apart: one crisp copy here
      local p = list[#list]
      if not (p ~= nil and p.k == "T" and p.t == c.t and p.h == c.h and p.y == c.y and math.abs(p.x - c.x) < 0.001) then
        c.c = hcol(c.h); c.g = hsegs(c.t)
        table.insert(list, c)
      end
    elseif k == "I" and #f >= 7 then
      table.insert(list, { k = "I", x = tonumber(f[2]) or 0, y = tonumber(f[3]) or 0, w = tonumber(f[4]) or 0, h = tonumber(f[5]) or 0, al = (tonumber(f[6], 16) or 255) / 255, p = f[7] })
    elseif k == "A" and #f >= 6 then
      table.insert(list, { k = "A", i = tonumber(f[2]) or 0, dy = tonumber(f[3]) or 0, s = tonumber(f[4]) or 0.02, c = hcol(f[5]), g = hsegs(table.concat(f, " ", 6)) })
    end
  end
  return list
end
-- (2.0.79) the font handle goes straight to draw_text / measure_text (no push: a push is refused for the
-- frames until VISE has rebuilt its atlas)
-- (2.0.79) a few sizes only: every new size rebuilds VISE's font texture
local HSIZES = { 12, 14, 16, 18, 20, 22, 24, 27, 30, 34, 38, 44, 52, 60 }
local function hfont(px)
  local best = HSIZES[1]
  for _, v in ipairs(HSIZES) do if math.abs(v - px) < math.abs(best - px) then best = v end end
  px = best
  if vise.ui.load_font == nil then return nil, px end
  local fnt = HFONT[px]
  if fnt == nil then fnt = vise.ui.load_font("vicenet_fonts/vicenet.ttf", px) or false; HFONT[px] = fnt end
  if fnt == false then return nil, px end
  return fnt, px
end
local function hw(fnt, px, s)
  local key = px .. "|" .. s
  local v = hwc[key]
  if v == nil then
    local w = tonumber((vise.ui.measure_text(s, fnt)))
    if w == nil or w <= 0 then return #s * px * 0.5 end  -- not ready yet: not cached
    if hwn > 3000 then hwc = {}; hwn = 0 end
    v = w; hwc[key] = v; hwn += 1
  end
  return v
end
local function htext(x, y, px, col, align, segs, alphaMul)
  -- (2.0.78) the overlay's sizes are Windows font heights (the letters); this font's size is the whole line,
  -- about a third more: without that, text came out a quarter smaller
  local fnt, fpx = hfont(math.floor(px * 1.25 + 0.5))
  local total = 0
  local ws = {}
  for i, g in ipairs(segs) do ws[i] = hw(fnt, fpx, g[1]); total += ws[i] end
  if align == 1 then x -= total / 2 elseif align == 2 then x -= total end
  local dark = col[1] + col[2] + col[3] < 0.375
  local a = col[4] * (alphaMul or 1)
  for i, g in ipairs(segs) do
    if g[1] ~= "" then
      local c = (g[2] and not dark) and RPC or col
      vise.ui.draw_text(math.floor(x + 0.5), math.floor(y + 0.5), g[1], c[1], c[2], c[3], a, fnt)  -- whole pixels: crisp
    end
    x += ws[i]
  end
end
local function anchRead()  -- (2.1.12) every frame, right before drawing: the heads' screen positions
  local ah = vise.memory.read(APP + ANCH_SEQ, 8)
  if ah == nil then return end
  local n = math.min(buffer.readu32(ah, 4), 32)
  local ab = n > 0 and vise.memory.read(APP + ANCH_DATA, n * 16) or nil
  if ab == nil then ANCH = {} return end
  for k = 0, n - 1 do
    local e = ANCH[k]
    if e == nil then e = {} ANCH[k] = e end
    e[1], e[2], e[3], e[4] = buffer.readf32(ab, k * 16), buffer.readf32(ab, k * 16 + 4), buffer.readf32(ab, k * 16 + 8), buffer.readf32(ab, k * 16 + 12)
  end
  for k = n, 31 do ANCH[k] = nil end
end
local function hudDraw()
  if #HUD == 0 then return end
  anchRead()
  local vw, vh = vise.ui.viewport_size()
  vw, vh = tonumber(vw) or 1920, tonumber(vh) or 1080
  for _, c in ipairs(HUD) do
    if c.k == "R" then
      if c.c[4] > 0 then vise.ui.draw_rect(math.floor(c.x * vw + 0.5), math.floor(c.y * vh + 0.5), math.floor(c.w * vw + 0.5), math.floor(c.h * vh + 0.5), c.c[1], c.c[2], c.c[3], c.c[4], 0) end
    elseif c.k == "T" then
      if c.c[4] > 0 then htext(c.x * vw, c.y * vh, math.floor(c.s * vh + 0.5), c.c, c.a, c.g, 1) end
    elseif c.k == "I" then
      -- (2.0.79) no vise.ui.draw_image: loading a picture broke the font texture in this VISE build (every
      -- letter and box drew bits of the picture once a contact's portrait came up). A round placeholder instead;
      -- height 0 means as tall as wide
      local iw = math.floor(c.w * vw + 0.5)
      local ih = c.h > 0 and math.floor(c.h * vh + 0.5) or iw
      local x0, y0 = math.floor(c.x * vw + 0.5), math.floor(c.y * vh + 0.5)
      vise.ui.draw_rect(x0, y0, iw, ih, 0.30, 0.33, 0.40, c.al, iw / 2)
      vise.ui.draw_rect(x0 + iw * 0.34, y0 + ih * 0.18, iw * 0.32, ih * 0.32, 0.62, 0.66, 0.74, c.al, iw * 0.16)
      vise.ui.draw_rect(x0 + iw * 0.2, y0 + ih * 0.56, iw * 0.6, ih * 0.3, 0.62, 0.66, 0.74, c.al, iw * 0.15)
    elseif c.k == "A" then
      local an = ANCH[c.i]
      if an ~= nil and an[1] > 0.5 then
        local px = math.floor(c.s * vh + 0.5)
        htext(an[2] * vw + vw * 0.0011, (an[3] + c.dy) * vh + vh * 0.0016, px, { 0, 0, 0, 0.69 }, 1, c.g, an[4])
        htext(an[2] * vw, (an[3] + c.dy) * vh, px, c.c, 1, c.g, an[4])
      end
    end
  end
end
if vise.ui ~= nil and vise.ui.on_hud ~= nil then
  vise.ui.on_hud(function()
    hudFrames += 1
    local ok, err = pcall(hudDraw)
    if not ok and hudFrames % 600 == 1 then vise.log("ViceNet HUD: " .. tostring(err)) end
  end)
end

-- (2.0.86) NPC voices in the world (VISE 0.5 vise.audio.play_at): ViceNet.exe writes each line as a WAV under
-- scripts\vicenet_voice\, ViceNet.asi says which slot, file and speaker; the sound starts at the speaker's mouth,
-- moves with them, and the ears are the camera
local VSL = { { seq = 0, stop = 0, id = nil }, { seq = 0, stop = 0, id = nil }, { seq = 0, stop = 0, id = nil }, { seq = 0, stop = 0, id = nil } }
local vsInit = false
local function vaudTick()
  local okc, cx, cy, cz = pcall(vise.native.call, "CAMERA::GET_FINAL_RENDERED_CAM_COORD", "->v3")
  local okr, _, _, rz = pcall(vise.native.call, "CAMERA::GET_FINAL_RENDERED_CAM_ROT", "i32->v3", 2)
  if okc and okr and cx ~= nil and rz ~= nil then pcall(vise.audio.listener, cx, cy, cz, rz) end
  for k = 1, 4 do
    local b = vise.memory.read(APP + VS_BASE + (k - 1) * VS_SIZE, VS_SIZE)
    if b ~= nil then
      local sl = VSL[k]
      local seq, stop = buffer.readu32(b, 0), buffer.readu32(b, 4)
      local x, y, z = buffer.readf32(b, 8), buffer.readf32(b, 12), buffer.readf32(b, 16)
      if not vsInit then sl.seq = seq; sl.stop = stop end  -- nothing old replayed when the script (re)starts
      if stop ~= sl.stop then
        sl.stop = stop
        if sl.id ~= nil then pcall(vise.audio.stop, sl.id); sl.id = nil end
      end
      if seq ~= sl.seq then
        sl.seq = seq
        if sl.id ~= nil then pcall(vise.audio.stop, sl.id); sl.id = nil end
        local path = buffer.readstring(b, 32, 192)
        local z0 = string.find(path, "\0", 1, true)
        if z0 then path = string.sub(path, 1, z0 - 1) end
        local ok, id = pcall(vise.audio.play_at, path, x, y, z, { near = buffer.readf32(b, 20), far = buffer.readf32(b, 24), volume = buffer.readf32(b, 28) })
        if ok and id ~= nil then sl.id = id else vise.log("ViceNet: a voice line didn't play (" .. tostring(id) .. ")") end
      elseif sl.id ~= nil then
        local okp, playing = pcall(vise.audio.playing, sl.id)
        if okp and playing then pcall(vise.audio.move, sl.id, x, y, z) else sl.id = nil end
      end
    end
  end
  vsInit = true
end

-- (2.1.50) ViceNet's tile on the game phone's home grid (VISE's phone app tiles, GameUI.phone.app): opening it
-- brings up ViceNet's phone (your texts and contacts), drawn inside the game phone. Its icon is drawn here
-- (picture_rgba): a dark disc with a green ring and a chat bubble. Tried every 5 s until VISE takes it.
local okG, GameUI = pcall(require, "game_ui")
if not okG or type(GameUI) ~= "table" or type(GameUI.phone) ~= "table" then GameUI = nil end
local tileId, tileTry, tileSaid = nil, 0, false
-- The press that opens or closes ViceNet is not for the phone below it: the phone's buttons stay off until the page had
-- time to come (ViceNet.exe sends it), and until Enter, Backspace, Esc, A and B are let go.
local heldKeys, quietUntil = false, -100000
local function menuKeyDown()
  for _, k in ipairs({ 0x0D, 0x08, 0x1B }) do
    local ok, d = pcall(vise.input.is_key_down, k)
    if ok and d == true then return true end
  end
  for _, b in ipairs({ "A", "B" }) do
    local ok, d = pcall(vise.input.pad_is_down, b)
    if ok and d == true then return true end
  end
  return false
end
local function tileIcon()
  if type(vise.gameui) ~= "table" or vise.gameui.picture_rgba == nil then return nil end
  local W = 64  -- a callback's budget is 20,000 loop steps
  local b = buffer.create(W * W * 4)
  for y = 0, W - 1 do
    for x = 0, W - 1 do
      local dx, dy = (x - 31.5) * 2, (y - 31.5) * 2
      local d = math.sqrt(dx * dx + dy * dy)
      local r, g, bl, a = 0, 0, 0, 0
      if d <= 62 then
        r, g, bl, a = 18, 22, 30, 255
        if d >= 54 then r, g, bl = 40, 210, 120 end
        -- the bubble: a rounded box in the middle and its tail
        local bx, by = math.abs(dx), dy + 6
        if (bx <= 30 and by >= -20 and by <= 16) or (dx >= -22 and dx <= -8 and dy >= 22 and dy <= 34 and dx + 22 >= (dy - 22)) then
          r, g, bl = 245, 245, 245
          if by >= -6 and by <= 2 and (math.abs(dx + 14) <= 4 or math.abs(dx) <= 4 or math.abs(dx - 14) <= 4) then r, g, bl = 40, 210, 120 end
        end
      end
      local o = (y * W + x) * 4
      buffer.writeu8(b, o, r); buffer.writeu8(b, o + 1, g); buffer.writeu8(b, o + 2, bl); buffer.writeu8(b, o + 3, a)
    end
  end
  local ok, key = pcall(vise.gameui.picture_rgba, "vicenet_tile", W, W, b)
  if ok and key then return key end
  return nil
end
local tileKey = nil
local function tileTick()
  if GameUI == nil or tileId ~= nil or NOW < tileTry then return end
  tileTry = NOW + 5000
  if tileKey == nil then tileKey = tileIcon() end
  local opts = { id = "vicenet", label = "ViceNet", on_open = function()
      heldKeys, quietUntil = true, NOW + 1200
      event("phone_open")
    end }
  if tileKey ~= nil then opts.icon = tileKey else opts.icon_key = "0x59F80CD85776D231" end
  local ok, id, err = pcall(GameUI.phone.app, opts)
  if ok and type(id) == "number" then
    tileId = id
    vise.log("ViceNet: the phone tile asked for (" .. id .. ")")
  elseif not tileSaid then
    tileSaid = true
    vise.log("ViceNet: no phone tile yet (" .. tostring(if ok then err else id) .. "); trying again")
  end
end

local wasPhone = false
local openSeen = nil
local PHONE_CTLS = {}
for _, n in ipairs({ "INPUT_CELLPHONE_UP", "INPUT_CELLPHONE_DOWN", "INPUT_CELLPHONE_LEFT", "INPUT_CELLPHONE_RIGHT",
    "INPUT_CELLPHONE_SELECT", "INPUT_CELLPHONE_CANCEL", "INPUT_FRONTEND_UP", "INPUT_FRONTEND_DOWN", "INPUT_FRONTEND_LEFT",
    "INPUT_FRONTEND_RIGHT", "INPUT_FRONTEND_ACCEPT", "INPUT_FRONTEND_CANCEL", "INPUT_FRONTEND_RDOWN", "INPUT_FRONTEND_RRIGHT",
    "INPUT_FRONTEND_NAV_UP", "INPUT_FRONTEND_NAV_DOWN", "INPUT_FRONTEND_NAV_LEFT", "INPUT_FRONTEND_NAV_RIGHT" }) do
  table.insert(PHONE_CTLS, vise.joaat(n))
end
-- the controls GTA VI's phone hears (measured on vodka's bindings; names not known)
for _, h in ipairs({ 0x6BE9C207, 0x8F87BFD6, 0x911CB09E, 0x4403F97F, 0x8A7B8833, 0xAD7FCC5B, 0x65F9EC5B, 0x43DBF61F, 0x308588E6 }) do
  table.insert(PHONE_CTLS, h)
end
vise.on_tick(function(dt)
  NOW += (tonumber(dt) or 0) * 1000
  if UI ~= nil then pcall(UI.tick, dt) end
  if GameUI ~= nil then
    pcall(tileTick)
    if GameUI.update ~= nil then pcall(GameUI.update) end  -- the tile's launches (app_poll)
  end
  local now = NOW
  if hudFrames ~= hudSeen then hudSeen = hudFrames; hudAt = now end
  local t = readBlock(8, 32, 16384)
  if t ~= nil then setModel = t end
  t = readBlock(16, 32 + 16384, 16384)
  if t ~= nil then
    local was = view
    view = parseView(t)
    if was == nil and view ~= nil then viewAt = NOW end
  end
  t = readBlock(HUD_SEQ, HUD_DATA, HUD_CAP)  -- (2.0.77)
  if t ~= nil then HUD = hparse(t) end
  if audOk() then
    local okv, errv = pcall(vaudTick)
    if not okv and (NOW // 1000) % 30 == 0 then vise.log("ViceNet voices: " .. tostring(errv)) end
  end
  local ob = vise.memory.read(APP + 24, 4)
  if ob ~= nil then
    local oseq = buffer.readu32(ob, 0)
    if openSeen == nil then openSeen = oseq
    elseif oseq ~= openSeen then
      openSeen = oseq
      if UI ~= nil then
        local ok, err = pcall(togglePage)
        if not ok then vise.log("ViceNet: settings page didn't open: " .. tostring(err)) end
      end
    end
  end
  phoneOpenNow = gamePhoneOpen()
  pcall(glassTick)  -- (2.1.52) the game read here, on the script tick
  -- opened from its icon: on the phone's own display, and closed when the phone is put away
  if view ~= nil and view.tile then
    local was = onScreen
    onScreen = false
    if phoneOpenNow and SCREEN ~= nil then
      local okS, r = pcall(SCREEN.tick, tonumber(dt) or 0, view)
      onScreen = okS and r == true
      if not okS then vise.log("ViceNet phone: " .. tostring(r)); pcall(SCREEN.close); SCREEN = nil end
    elseif was then pcall(SCREEN.close) end
    if onScreen then phoneDrewAt = NOW end
    if phoneOpenNow then tileSeen = true; goneFor = 0
    elseif tileSeen then
      goneFor += (tonumber(dt) or 0)
      if goneFor > 0.6 then tileSeen = false; goneFor = 0; event("phone_gone") end
    end
  else
    tileSeen, goneFor = false, 0
    if onScreen then onScreen = false; pcall(SCREEN.close) end
  end
  if not phoneOpenNow then phoneFailed = false
  elseif view ~= nil and not phoneFailed and NOW - viewAt > 1500 and NOW - phoneDrewAt > 1500 then
    phoneFailed = true
    if not failSaid then
      failSaid = true
      vise.log("ViceNet: the phone app wasn't drawn on the phone (" .. tostring(hudWhy) .. "): ViceNet.exe draws its panel instead")
    end
  end
  -- (2.1.59) while ViceNet's app shows on the phone, the phone's own controls are off (as Hot CofVIe does for its
  -- pages): otherwise Enter / Backspace / the arrows also worked the phone's home screen under the app
  local inPhone = phoneOpenNow and view ~= nil and not phoneFailed
  if inPhone then heldKeys, quietUntil = true, math.max(quietUntil, NOW + 600)
  elseif not phoneOpenNow then heldKeys, quietUntil = false, -100000
  elseif heldKeys and NOW >= quietUntil and not menuKeyDown() then heldKeys = false end
  if (inPhone or heldKeys) and vise.native ~= nil and vise.native.call ~= nil then
    for _, c in ipairs(PHONE_CTLS) do
      pcall(vise.native.call, "PAD::DISABLE_CONTROL_ACTION", "i32,u32,b->", 0, c, true)
      pcall(vise.native.call, "PAD::DISABLE_CONTROL_ACTION", "i32,u32,b->", 2, c, true)
    end
  end
  local p = phoneOk() and 2 or 0
  if hudOk() then p += 1 end
  if p ~= wasPhone or now - lastSave > 5000 then wasPhone = p; save() end
end)
)LUA");
    HANDLE f = CreateFileA(path, GENERIC_WRITE, 1, nullptr, 2 /* CREATE_ALWAYS */, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    DWORD w = 0; WriteFile(f, src, DWORD(slen(src)), &w, nullptr); CloseHandle(f);
    g_appOn = slen(src) + 1 < sizeof(src);
    logLine(g_appOn ? "ViceNet: wrote scripts\\vicenet_apps.luau (settings page and phone app on VISE 0.4's UI kit)" : "ViceNet: vicenet_apps.luau didn't fit");
}

// Every ~0.5 s: what the apps script says: kit/phone there, and settings the player changed.
void appPoll() {
    if (!g_appOn) return;
    uint64_t now = nowMs();
    if (now < g_appNextPoll) return;
    g_appNextPoll = now + 500;
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), ".data\\vicenet_apps.json");
    HANDLE f = CreateFileA(path, GENERIC_READ, 7, nullptr, OPEN_EXISTING, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    static char buf[32768]; DWORD rd = 0; ReadFile(f, buf, sizeof(buf) - 1, &rd, nullptr); CloseHandle(f);  // (2.1.29) was 4 KB: a bigger storage file cut "out" off
    buf[rd] = 0;
    // {"out":"SESSION|INST|kit|phone|hud|n:ev;n:ev"} (2.0.77: hud)
    const char* p = buf;
    while (*p && !(p[0] == '"' && sstarts(p + 1, "out\""))) ++p;
    if (!*p) return;
    p += 5;
    while (*p && *p != '"') ++p;
    if (!*p) return;
    ++p;
    char v[3000]; size_t n = 0;
    while (*p && *p != '"' && n + 1 < sizeof(v)) v[n++] = *p++;
    v[n] = 0;
    char* s = v;
    char* fld[6] = {}; int k = 0;
    fld[k++] = s;
    for (; *s && k < 6; ++s) if (*s == '|') { *s = 0; fld[k++] = s + 1; }
    if (k < 6 || !sstarts(fld[0], g_appSession) || slen(fld[0]) != slen(g_appSession)) return;
    if (!(sstarts(fld[1], g_appInst) && slen(fld[1]) == slen(g_appInst))) {  // the script (re)loaded: its events count from 1 again
        scpy(g_appInst, fld[1], sizeof(g_appInst));
        g_appLastEv = 0;
    }
    int kit = fld[2][0] == '1', ph = fld[3][0] == '1';
    bool hud = fld[4][0] == '1';
    bool aud = fld[4][0] && fld[4][1] == 'a';  // (2.0.86) "1a": spatial audio too
    if (kit != g_appKit || ph != g_appPhone || hud != g_hudLive || aud != g_visAudio || now >= g_appNextState) {
        g_appKit = kit; g_appPhone = ph; g_hudLive = hud; g_visAudio = aud; g_appNextState = now + 10000;
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"app_bridge\",\"kit\":"); o.raw(kit ? "true" : "false");
        o.raw(",\"phone\":"); o.raw(ph ? "true" : "false");
        o.raw(",\"hud\":"); o.raw(hud ? "true" : "false");
        o.raw(",\"aud\":"); o.raw(aud ? "true" : "false"); o.ch('}');
        sendLine();
    }
    char* a = fld[5];
    uint32_t top = g_appLastEv;
    while (*a) {
        char* e = a; while (*a && *a != ';') ++a;
        if (*a) *a++ = 0;
        char* c = e; while (*c && *c != ':') ++c;
        if (!*c) continue;
        *c = 0;
        uint32_t num = uint32_t(parseF(e));
        if (num <= g_appLastEv) continue;
        if (num > top) top = num;
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"app_ev\",\"e\":"); o.str(c + 1); o.ch('}');
        sendLine();
    }
    g_appLastEv = top;
}

void handleLine(char* line) {
    char* s = line;
    char* cmd = nextField(s);
    if (cmd[0] == 'R' && cmd[1] == 0) {
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        DrawCmd& c = d.cmd[d.n++];
        c.type = 'R';
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.w = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 8));
    } else if (cmd[0] == 'T' && cmd[1] == 0) {
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        DrawCmd c;
        c.type = 'T';
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 8));
        c.align = uint8_t(parseI(nextField(s)));
        const char* txt = s;
        size_t n = slen(txt);
        if (d.tn + int(n) + 1 > int(sizeof(d.text))) return;
        c.text = uint16_t(d.tn);
        memcpy(d.text + d.tn, txt, n + 1);
        d.tn += int(n) + 1;
        d.cmd[d.n++] = c;
    } else if (cmd[0] == 'I' && cmd[1] == 0) {
        // I x y w h alpha(hex 2) path
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        DrawCmd c;
        c.type = 'I'; c.align = 0;
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.w = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 2));
        const char* txt = s;
        size_t n = slen(txt);
        if (n == 0 || n >= 200 || d.tn + int(n) + 1 > int(sizeof(d.text))) return;
        c.text = uint16_t(d.tn);
        memcpy(d.text + d.tn, txt, n + 1);
        d.tn += int(n) + 1;
        d.cmd[d.n++] = c;
    } else if (cmd[0] == 'A' && cmd[1] == 0) {
        // A id up dy size rgba text: overhead text above a ped's head
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        Entity e = parseId(nextField(s));
        DrawCmd c;
        c.type = 'A'; c.align = 1;
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 8));
        int k = 0;
        while (k < d.an && d.anchor[k] != e) ++k;
        if (k == d.an) { if (d.an >= 32) return; d.anchor[d.an++] = e; }
        c.w = float(k);
        const char* txt = s;
        size_t n = slen(txt);
        if (d.tn + int(n) + 1 > int(sizeof(d.text))) return;
        c.text = uint16_t(d.tn);
        memcpy(d.text + d.tn, txt, n + 1);
        d.tn += int(n) + 1;
        d.cmd[d.n++] = c;
    } else if (sstarts(cmd, "FRAME")) {
        DrawList& d = g_lists[g_front ^ 1];
        d.n = 0; d.tn = 0; d.an = 0; g_building = true;
    } else if (sstarts(cmd, "END")) {
        if (g_building) { g_front ^= 1; g_building = false; hudPublish(); }
    } else if (sstarts(cmd, "CAPTURE")) {
        bool on = parseI(nextField(s)) != 0;
        // a CAPTURE 0 that was sent before the text box key was pressed doesn't undo the early capture
        if (on || !g_capturePendingUntil || nowMs() > g_capturePendingUntil) g_capture = on;
        if (on) g_capturePendingUntil = 0;
    } else if (sstarts(cmd, "PREL")) {  // (2.1.39) a partner group learned before: PREL <model> <rel>
        uint64_t m = uint64_t(parseI(nextField(s)));
        uint32_t r = uint32_t(parseI(nextField(s)));
        if (m && r) {
            int slot = -1;
            for (int i = 0; i < 4; ++i) if (g_prelStore[i].model == m) slot = i;
            if (slot < 0) for (int i = 0; i < 4; ++i) if (!g_prelStore[i].model) { slot = i; break; }
            if (slot >= 0 && g_prelStore[slot].rel != r) { g_prelStore[slot].model = m; g_prelStore[slot].rel = r; guardsToPartnerRel(); }
        }
    } else if (sstarts(cmd, "NPCKEY")) {  // (2.1.36)
        int v = int(parseI(nextField(s))) & 0xFF;
        uint16_t nk = uint16_t(v > 0 ? v : 0x46);
        if (nk != g_npcTalkKey) { g_npcTalkKey = nk; promptClear(); }
    } else if (sstarts(cmd, "KEYS")) {
        int n = 0, idx = 0;
        while (*s && n < 16) {
            char* f = s;
            while (*s && *s != ',') ++s;
            if (*s) *s++ = 0;
            int v = int(parseI(f)) & 0xFF;  // (1.23) combos: the modifiers are checked by ViceNet.exe
            if (idx == 0 && v > 0) g_menuKey = uint16_t(v);
            if (idx == 1) g_talkKey = uint16_t(v > 0 ? v : 0);
            ++idx;
            if (v > 0) g_watch[n++] = uint16_t(v);
        }
        g_watchCount = n;
    } else if (sstarts(cmd, "MUTEIDS")) {
        int n = 0;
        char* f = nextField(s);
        while (*f && *f != '-' && n < 64) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            g_muteIds[n++] = parseId(q);
        }
        g_muteN = n;
    } else if (sstarts(cmd, "MUTE")) {
        bool sp = parseI(nextField(s)) != 0, pain = parseI(nextField(s)) != 0;
        char* mode = nextField(s);
        g_muteList = mode[0] == 'l';  // "list": only the peds in MUTEIDS
        if (g_muteSpeech && !sp) applyMute(false);
        if (g_mutePain && !pain && nativeOk(N_DISABLE_PAIN))
            for (int i = 0; i < g_pedCount; ++i) AUDIO::DISABLE_PED_PAIN_AUDIO(g_peds[i], FALSE);
        g_muteSpeech = sp; g_mutePain = pain;
    } else if (sstarts(cmd, "RADIUS")) {
        float r = parseF(nextField(s));
        if (r >= 5.f && r <= 150.f) g_radius = r;
    } else if (sstarts(cmd, "SPEAK")) {
        Entity e = parseId(nextField(s));
        bool on = parseI(nextField(s)) != 0;
        for (auto& sp : g_speaking) if (sp == e) sp = Entity{};
        if (on) for (auto& sp : g_speaking) if (!sp.valid()) { sp = e; break; }
        // (1.30) whoever talks is seen: a ped the game left hidden (a spawn, a respawn at a meeting point) is made
        // visible again, unless ViceNet itself has them "inside" a building
        if (on && e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && !pedProtected(e)) {
            bool inside = false;
            for (auto& x : g_inside) if (x.ped.valid() && x.ped == e) inside = true;
            if (!inside) { ENTITY::SET_ENTITY_VISIBLE(e, TRUE); ENTITY::RESET_ENTITY_ALPHA(e); g_reshow = e; g_reshowUntil = nowMs() + 4000; }
        }
        if (!on && e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && !pedProtected(e)) {
            if (nativeOk(N_STOP_AMBIENT_SPEECH)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(e, 0);  // the silent line ends with ours
            if (g_lipsync && nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(e, 1.0f);       // muting (if any) is reapplied
        }
    } else if (sstarts(cmd, "CALMNEAR")) {
        g_calmNear = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "OVERHEAD")) {
        g_ohNear = parseF(nextField(s)); g_ohFar = parseF(nextField(s)); g_ohMinA = parseF(nextField(s));
    } else if (sstarts(cmd, "THREATEV")) {
        g_threatEv = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "VOICELOS")) {
        g_voiceLos = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "HEADLOOK")) {
        g_headLook = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "LIPSYNC")) {
        g_lipsync = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "VPLAY")) {
        // (2.0.86) VPLAY <slot> <ped id> <path under scripts\> <near m> <far m> <volume>: the script plays it at
        // the speaker with VISE's spatial audio and moves it with them
        int k = int(parseI(nextField(s))) & 3;
        Entity p = parseId(nextField(s));
        char* path = nextField(s);
        float nr = parseF(nextField(s)), fr = parseF(nextField(s)), vol = parseF(nextField(s));
        g_vsPed[k] = p;
        AppMail::VSlot& v = g_app.vs[k];
        if (p.valid() && ENTITY::DOES_ENTITY_EXIST(p)) { Vector3 q = ENTITY::GET_ENTITY_COORDS(p, FALSE); v.x = q.x; v.y = q.y; v.z = q.z + 0.6f; }
        v.nearM = nr > 0 ? nr : 2.f; v.farM = fr > v.nearM ? fr : 40.f; v.vol = vol > 0 ? vol : 1.f;
        scpy(v.path, path, sizeof(v.path));
        ++v.seq;
    } else if (sstarts(cmd, "VSTOP")) {
        int k = int(parseI(nextField(s))) & 3;
        ++g_app.vs[k].stop;
        g_vsPed[k] = Entity{};
    } else if (sstarts(cmd, "ACT")) {
        char* name = nextField(s);
        char* pid = nextField(s);
        Entity p = parseId(pid);
        // (2.2.25) despawn_hard is sent for a ped the deferred delete didn't remove (it's still in the game 4-6 s
        // later). That delete had put it on the "gone" list, so its id came back invalid here and despawn_hard did
        // nothing: the old copy of someone whose look was fixed stayed standing next to the new one. Their id is
        // taken as it is when the game still lists that ped among the people near you this moment (the game's own
        // list, so it's a live ped, not freed memory).
        if (!p.valid() && sstarts(name, "despawn_hard") && slen(pid) >= 32) {
            Entity raw; raw.a = parseHex(pid, 16); raw.b = parseHex(pid + 16, 16);
            for (int i = 0; i < g_pedCount; ++i) if (g_peds[i] == raw) { p = raw; break; }
        }
        Entity t = parseId(nextField(s));
        runAction(name, p, t, nextField(s));
    } else if (sstarts(cmd, "FACE")) {
        // FACE <id> <anim hash> <dict hash>: a facial clip on a ped ViceNet voices. GTA VI's anim natives take
        // name HASHES (REQUEST_ANIM_DICT / HAS_ANIM_DICT_LOADED / PLAY_FACIAL_ANIM: Hash slots in openrage's native DB).
        Entity p = parseId(nextField(s));
        uint32_t anim = uint32_t(parseI(nextField(s))), dict = uint32_t(parseI(nextField(s)));
        bool ifQuiet = parseI(nextField(s)) != 0;  // (1.31) only when the game's own lip sync isn't moving the mouth
        if (anim && dict && p.valid() && ENTITY::DOES_ENTITY_EXIST(p) && !pedProtected(p) && nativeOk(N_PLAY_FACIAL) && nativeOk(N_REQ_DICT) && nativeOk(N_DICT_LOADED)) {
            if (pairMouth(p)) {
                // mid-kiss
            } else if (ifQuiet && nativeOk(N_SPEECH_PLAYING) && AUDIO::IS_AMBIENT_SPEECH_PLAYING(p)) {
                // the silent vanilla line has the mouth already
            } else {
                vh::invoke<void>(N_REQ_DICT, dict);
                if (vh::invoke<bool>(N_DICT_LOADED, dict)) vh::invoke<void>(N_PLAY_FACIAL, p, anim, dict);
                else { g_facePend.p = p; g_facePend.anim = anim; g_facePend.dict = dict; g_facePend.until = nowMs() + 1500; }  // (1.31) loads async: retried
            }
        }
    } else if (sstarts(cmd, "NHUD")) {
        // (2.0.20) NHUD help secs text | title secs title body | sub ms text | subrm id | clear | check
        nhCheck();
        char* what = nextField(s);
        if (sstarts(what, "help")) { float secs = float(parseI(nextField(s))); char* t = nextField(s); nhHelp(t, secs > 0 ? secs : 5.f); }
        else if (sstarts(what, "title")) { float secs = float(parseI(nextField(s))); char* t = nextField(s); char* b = nextField(s); nhTitled(t, b, secs > 0 ? secs : 4.f); }
        else if (sstarts(what, "subrm")) nhRemoveSubtitle(uint32_t(parseI(nextField(s))));
        else if (sstarts(what, "sub")) { int ms = int(parseI(nextField(s))); char* t = nextField(s); nhSubtitle(t, ms > 0 ? ms : 3000); }
        else if (sstarts(what, "clear")) nhClearHelp();
        else if (sstarts(what, "check")) { g_nhChecked = false; nhCheck(); }
    } else if (sstarts(cmd, "FORM")) {
        // FORM kind spacing gait (2.0.19)
        int k = int(parseI(nextField(s))); float sp = float(parseI(nextField(s))) / 10.f; int gt = int(parseI(nextField(s)));
        g_formKind = (k >= 0 && k <= 4) ? k : 0;
        g_formSpacing = (sp >= 0.5f && sp <= 10.f) ? sp : 2.0f;
        g_formGait = (gt >= 0 && gt <= 3) ? gt : 0;
        char* fg = nextField(s);
        if (*fg) g_compFight = fg[0] == '1';  // (2.0.72) companions join your fights
        char* ks = nextField(s);
        if (*ks) g_keepSeat = ks[0] == '1';  // (2.0.72) keep you in the passenger seat
        char* wd = nextField(s);
        if (*wd) { int m = int(parseI(wd)); g_warpDist = m <= 0 ? 0.f : (m < 30 ? 30.f : float(m)); }  // (2.0.75)
        char* dw = nextField(s);
        if (*dw) g_drawWithMe = dw[0] == '1';  // (2.1)
        char* cs = nextField(s);
        if (*cs) g_carShoot = cs[0] == '1';  // (2.1.28)
        char* er = nextField(s);
        if (*er) g_expRel = er[0] == '1';  // (2.1.28 experimental)
        char* cn = nextField(s);
        if (*cn) g_combatNav = cn[0] == '1';  // (2.1.38) combat positioning
        char* ca = nextField(s);
        if (*ca) { int m = int(parseI(ca)); g_cnAdv = m < 5 ? 5.f : (m > 40 ? 40.f : float(m)); }
        char* cst = nextField(s);
        if (*cst) { int m = int(parseI(cst)); g_cnStop = m < 2 ? 2.f : (m > 20 ? 20.f : float(m)); }
        if (g_cnStop > g_cnAdv - 2.f) g_cnStop = g_cnAdv - 2.f;
        char* ct = nextField(s);
        if (*ct) g_copsTargetComps = ct[0] == '1';  // (2.1.38) the police fight your companions too
    } else if (sstarts(cmd, "PHONEANIM")) {
        // PHONEANIM 1|0: the player holds a phone (stand-cellphone scenario) while the ViceNet phone is open
        Entity me = PLAYER::PLAYER_PED_ID();
        bool on = parseI(nextField(s)) != 0;
        if (me.valid() && !PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) {
            if (on) {
                uint32_t h = uint32_t(parseI(nextField(s)));  // the companion's phone scenario (one the game was seen using)
                TASK::TASK_START_SCENARIO_IN_PLACE_HASH(me, h ? h : 0xA98783F1u, -1, TRUE, 0, -1.0f, FALSE);  // (2.0.86) stand_cellphone (0x924F0761 is a pull-up bar here)
            }
            else TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
        }
    } else if (sstarts(cmd, "NEEDPEDS")) {
        // NEEDPEDS <id,id,...>: NPCs with no voice recording yet ("-" = none): left unmuted so they can be recorded
        int n = 0;
        char* f = nextField(s);
        while (*f && *f != '-' && n < 32) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            g_needPeds[n++] = parseId(q);
        }
        g_needPedCount = n;
    } else if (sstarts(cmd, "WPGET")) {
        // WPGET <req>: is there a map waypoint, and where (1.21: an NPC driving the player goes there)
        char* req = nextField(s);
        bool active = nativeOk(N_WAYPOINT_ACTIVE) && vh::invoke<bool>(N_WAYPOINT_ACTIVE);
        Vector3 at = v3(0, 0, 0);
        if (active && nativeOk(N_WAYPOINT_COORDS)) at = vh::invoke<Vector3>(N_WAYPOINT_COORDS);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("wpget"); o.key("req"); o.str(req); o.kb("active", active && (at.x != 0 || at.y != 0));
        o.kf("x", at.x); o.kf("y", at.y); o.kf("z", at.z); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "WAYPOINT")) {
        // WAYPOINT <req> <x,y,z> | WAYPOINT <req> off: the map waypoint (GPS route) the player follows
        char* req = nextField(s);
        char* a = nextField(s);
        bool ok = false;
        if (sstarts(a, "off")) { if (nativeOk(N_WAYPOINT_OFF)) { vh::invoke<void>(N_WAYPOINT_OFF); ok = true; } }
        else {
            Vector3 at = parseXYZ(a);
            if (at.z == 0.f) at.z = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE).z;
            if (gameWaypoint(at.x, at.y, at.z)) ok = true;  // (2.0.65) the game's own map waypoint (and GPS route)
            else if (nativeOk(N_WAYPOINT_AT)) {
                if (nativeOk(N_WAYPOINT_OFF)) vh::invoke<void>(N_WAYPOINT_OFF);  // one waypoint at a time
                vh::invoke<void>(N_WAYPOINT_AT, at.x, at.y, at.z, 0);
                ok = true;
            }
        }
        bool active = nativeOk(N_WAYPOINT_ACTIVE) && vh::invoke<bool>(N_WAYPOINT_ACTIVE);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("waypoint"); o.key("req"); o.str(req); o.kb("ok", ok); o.kb("active", active); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "MHASH")) {
        // MHASH <req> <name,name,...>: the game's own 64-bit keys for names (model names -> model keys)
        char* req = nextField(s);
        char* f = nextField(s);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("mhash"); o.key("req"); o.str(req); o.key("k"); o.ch('[');
        bool first = true;
        while (*f) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            uint64_t k = nativeOk(N_HASH64) ? vh::invoke<uint64_t>(N_HASH64, reinterpret_cast<Any>(q)) : 0;
            if (!first) o.ch(',');
            first = false;
            o.ch('"'); o.hex(k, 16); o.ch('"');
        }
        o.ch(']'); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "STAFF")) {
        // STAFF <ped> <mode 0 off | 1 at work | 2 on their own time> <armed 0|1> <x,y,z> <radius>: (2.1.60) an employee
        Entity e = parseId(nextField(s));
        int mode = int(parseI(nextField(s)));
        bool armed = parseI(nextField(s)) != 0;
        Vector3 w = parseXYZ(nextField(s));
        float r = float(parseI(nextField(s)));
        Entity me = PLAYER::PLAYER_PED_ID();
        if (e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && ENTITY::IS_ENTITY_A_PED(e) && e != me) {
            Staff* f = findStaff(e);
            if (mode == 0) {
                if (f) { if (!findComp(e)) staffSide(e, me, false, f->origGroup); *f = Staff{}; }
            } else {
                if (!f) for (auto& x : g_staff) if (!x.ped.valid()) { f = &x; *f = Staff{}; f->ped = e; f->origGroup = nativeOk(N_GROUP_HASH) ? uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(e)) : 0; break; }
                if (f) {
                    bool wasWork = f->mode == 1;
                    f->mode = mode; f->armed = armed; f->work = w; f->radius = r < 3.f ? 3.f : (r > 60.f ? 60.f : r);
                    if (!wasWork && mode == 1) f->wanderAt = 0;
                    markOurs(e);
                    ENTITY::SET_ENTITY_AS_MISSION_ENTITY(e, TRUE, TRUE);
                    if (!findComp(e)) staffSide(e, me, true, 0);
                }
            }
        }
    } else if (sstarts(cmd, "FACEMOOD")) {
        // FACEMOOD <ped> <mood hash32 hex | 0 = clear>: (2.2.1) their face shows the mood they're in
        Entity p = parseId(nextField(s));
        char* h = nextField(s);
        if (p.valid() && ENTITY::DOES_ENTITY_EXIST(p) && h) {
            uint32_t mh = (uint32_t)parseHex(h, 8);
            if (mh == 0) {
                if (nativeOk(N_FACE_MOOD_CLR)) vh::invoke<void>(N_FACE_MOOD_CLR, p);
            } else if (nativeOk(N_FACE_MOOD)) {
                vh::invoke<void>(N_FACE_MOOD, p, (int)mh, 3);
            }
        }
    } else if (sstarts(cmd, "CARFOL")) {
        // CARFOL <driver> <veh|off> <max m/s> <rush 0|1> <slot> <task 0 coord|1 follow|2 escort> <gen>  (2.2.31)
        Entity p = parseId(nextField(s));
        char* vs = nextField(s);
        if (sstarts(vs, "off")) {
            int gen = int(parseI(nextField(s)));
            if (CarFol* f = carfolFind(p)) if (gen == 0 || gen == f->gen) *f = CarFol{};
        } else {
            Entity v = parseId(vs);
            float mx = parseF(nextField(s)); bool rush = parseI(nextField(s)) != 0; int slot = int(parseI(nextField(s))); int task = int(parseI(nextField(s))); int gen = int(parseI(nextField(s)));
            if (p.valid() && v.valid()) {
                CarFol* f = carfolFind(p);
                if (!f) for (auto& x : g_carfol) if (!x.p.valid()) { f = &x; break; }
                if (f) {
                    bool same = f->p == p && f->veh == v && f->task == task;
                    if (!same) { *f = CarFol{}; f->p = p; f->veh = v; }
                    f->maxS = mx < 5.f ? 5.f : (mx > 60.f ? 60.f : mx); f->rush = rush; f->slot = slot < 0 ? 0 : (slot > 6 ? 6 : slot); f->task = task; f->gen = gen;
                }
            }
        }
    } else if (sstarts(cmd, "OFCAR")) {
        // OFCAR <ped> <0|1>: (2.1.85) in the other car after you (1) or back to the companion loop (0)
        Entity p = parseId(nextField(s));
        char* v = nextField(s);
        if (Companion* c = findComp(p)) {
            bool on = v && *v == '1';
            if (on && !c->ofCar) { c->busyUntil = 0; leaveGroup(p); }
            c->ofCar = on;
        }
    } else if (sstarts(cmd, "BACKGUN")) {
        // BACKGUN <0|1>: companions' put-away long guns on their backs (backgun.h)
        char* v = nextField(s);
        backgun::g_on = v && *v == '1';
    } else if (sstarts(cmd, "SEATS")) {
        // SEATS <0|1>: (2.1.81) companions may use a car's outside seats
        char* v = nextField(s);
        g_outsideSeats = v && *v == '1';
    } else if (sstarts(cmd, "PAUSEPAGE")) {
        // PAUSEPAGE 0: (2.1.81) ViceNet's menu closed: the pause menu gets its focus back on our row
        char* v = nextField(s);
        if (v && *v == '0') g_pauseClose = 1;
    } else if (sstarts(cmd, "CLOTHLS")) {
        // CLOTHLS <req> <ped>: (2.1.74) what they have on (clothStep's notes)
        char* req = nextField(s);
        clothListCmd(req, parseId(nextField(s)));
    } else if (sstarts(cmd, "PROTECT")) {
        // PROTECT <ped> <1|0>: (2.2.39) a friendly contact (or companion) who must never fight the player
        Entity e = parseId(nextField(s));
        setProtected(e, parseI(nextField(s)) != 0);
    } else if (sstarts(cmd, "METAUSE")) {
        // METAUSE <req> <ped> <hash,hash,...>: (2.2.39) IS_META_PED_USING_COMPONENT for each (1, 0, -1 = faulted)
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        metaUseCmd(req, e, nextField(s));
    } else if (sstarts(cmd, "CLOTHSET")) {
        // CLOTHSET <req> <ped> <add|-> <remove|->: (2.1.74) dress them (clothStep)
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        char* add = nextField(s); char* rm = nextField(s);
        clothSetCmd(req, e, add, rm);
    } else if (sstarts(cmd, "OUTFIT")) {
        // OUTFIT <req> <ped>: (2.0.67) the ped's 12-byte outfit key (hex), ok=false when it can't be read here
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        uint8_t k[12];
        bool ok = e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && ENTITY::IS_ENTITY_A_PED(e) && pedOutfitKey(e, k);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("outfit"); o.key("req"); o.str(req); o.kb("ok", ok); o.key("k"); o.ch('"');
        for (int i = 0; ok && i < 12; ++i) o.hex(k[i], 2);
        o.ch('"'); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "XPRHOOK")) {
        // XPRHOOK: (2.1.71) lip sync through FaceEngine (the crExpressions::ProcessAll hook); answers {"t":"facehook",...}
        faceHookOn();
    } else if (sstarts(cmd, "VBANK")) {
        // VBANK <1|0>: (2.1.65) learn which voice bank each ped speaks with (the speech line hook)
        vbankHook(parseI(nextField(s)) != 0);
    } else if (sstarts(cmd, "PAYIN")) {
        // PAYIN <req> <dollars>: (2.1.60) money into the player's bank. ok 1: there; -1: can't be done on this build; -2: failed
        char* req = nextField(s);
        const PayResult r = playerReceive(parseI(nextField(s)));
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("pay"); o.key("req"); o.str(req); o.ki("ok", int(r)); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "PAY")) {
        // PAY <req> <dollars>: the player pays that much on BuckMe. ok 1: taken; 0: they have less than that, nothing
        // taken; -1: it can't be done on this build; -2: it failed, nothing taken
        char* req = nextField(s);
        const PayResult r = playerPay(parseI(nextField(s)));
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("pay"); o.key("req"); o.str(req); o.ki("ok", int(r)); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "VLOOK")) {
        // VLOOK <req> <vehicle>: (2.0.67) what makes this car look like it does: the part in each slot, the body paint
        // and paint scheme (read), the tint
        char* req = nextField(s);
        Entity v = parseId(nextField(s));
        bool ok = v.valid() && ENTITY::DOES_ENTITY_EXIST(v) && ENTITY::IS_ENTITY_A_VEHICLE(v);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("vlook"); o.key("req"); o.str(req); o.kb("ok", ok);
        if (ok) {
            o.key("mk"); o.ch('"'); o.hex(modelKey(v), 16); o.ch('"');
            o.key("parts"); o.ch('"');
            int n = 0;
            if (nativeOk(N_ITEM_IN_SLOT)) {
                for (uint32_t sl : kVehSlots) {
                    uint32_t it = vh::invoke<uint32_t>(N_ITEM_IN_SLOT, v, sl);
                    if (it == 0 || it == 0xFFFFFFFFu || n >= 160) continue;
                    if (n++) o.ch(',');
                    o.hex(sl, 8); o.ch(':'); o.hex(it, 8);
                }
            }
            o.ch('"');
            uint64_t app = vehAppearance(v);
            if (app) {
                uint8_t c[4] = {}; int var = -1;
                __try { __builtin_memcpy(c, reinterpret_cast<void*>(app + 0x28), 4); var = *reinterpret_cast<uint8_t*>(app + 0x61); } __except (1) { var = -2; }
                if (var >= -1) { o.key("rgb"); o.ch('['); o.u64(c[0]); o.ch(','); o.u64(c[1]); o.ch(','); o.u64(c[2]); o.ch(']'); o.ki("var", var); }
            }
            int t[3];
            if (vehTint(v, t)) { o.key("tint"); o.ch('['); o.u64(uint64_t(t[0])); o.ch(','); o.u64(uint64_t(t[1])); o.ch(','); o.u64(uint64_t(t[2])); o.ch(']'); }
        }
        o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "VFIT")) {
        // VFIT <vehicle> <slot:item,...|-> <r,g,b|-> <preset hex|0> <item,item,...|->: (2.0.67) make a spawned car
        // look like someone's car (their parts and tint), or a police build (the factory preset and police parts)
        Entity v = parseId(nextField(s));
        char* parts = nextField(s);
        char* tint = nextField(s);
        uint32_t preset = uint32_t(parseHex(nextField(s), 8));
        char* adds = nextField(s);
        VFit* f = nullptr;
        for (auto& x : g_vfit) if (!x.active || x.veh == v) { f = &x; break; }
        if (f && v.valid()) {
            __builtin_memset(f, 0, sizeof(VFit));
            f->veh = v; f->made = nowMs(); f->next = f->made; f->preset = preset;
            for (char* p = parts; *p && *p != '-' && f->nParts < 160;) {
                char* q = p; while (*p && *p != ',') ++p; if (*p) *p++ = 0;
                char* c = q; while (*c && *c != ':') ++c;
                if (*c != ':') continue;
                *c = 0;
                uint32_t sl = uint32_t(parseHex(q, 8)), it = uint32_t(parseHex(c + 1, 8));
                if (sl && it) { f->slot[f->nParts] = sl; f->item[f->nParts] = it; ++f->nParts; }
            }
            for (char* p = adds; *p && *p != '-' && f->nAdd < 24;) {
                char* q = p; while (*p && *p != ',') ++p; if (*p) *p++ = 0;
                uint32_t it = uint32_t(parseHex(q, 8));
                if (it) f->add[f->nAdd++] = it;
            }
            if (*tint && *tint != '-') { Vector3 c = parseXYZ(tint); f->tint[0] = int(c.x); f->tint[1] = int(c.y); f->tint[2] = int(c.z); f->hasTint = true; }
            f->active = f->nParts || f->preset || f->nAdd || f->hasTint;
        }
    } else if (sstarts(cmd, "NEEDVOICE")) {
        // NEEDVOICE <h,h,...>: game voices (unsigned decimal) with no recording yet; "-" = none
        int n = 0;
        char* f = nextField(s);
        while (*f && *f != '-' && n < 32) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            g_needVoice[n++] = uint32_t(parseI(q));
        }
        g_needCount = n;
    } else if (sstarts(cmd, "SAMPLE")) {
        Entity p = parseId(nextField(s));
        char* name = nextField(s);
        startSample(p, name, PLAYER::PLAYER_PED_ID());
    } else if (sstarts(cmd, "BARK")) {
        // 1.16: a short real game line (laugh, huh, curse) while the AI reply is being made
        Entity p = parseId(nextField(s));
        char* name = nextField(s);
        if (p.valid() && ENTITY::DOES_ENTITY_EXIST(p) && !pedProtected(p) && nativeOk(N_PLAY_AMBIENT_SPEECH) && !isSampling(p)) {
            static char barkName[64];
            scpy(barkName, name, sizeof(barkName));
            alignas(16) SpeechParams sp{};
            sp.speechName = barkName;
            sp.voiceName = nullptr;
            sp.variation = 0;
            sp.paramsHash = joaat("SPEECH_PARAMS_FORCE_NORMAL");
            AUDIO::PLAY_PED_AMBIENT_SPEECH_NATIVE(p, reinterpret_cast<Any>(&sp));
        }
    } else if (sstarts(cmd, "PROMPT2")) {
        // PROMPT2 <ped id> <text>: the second interaction (PERSIST / MANAGE) on that ped ("" : none)
        Entity p = parseId(nextField(s));
        prompt2Set(p, s);
    } else if (sstarts(cmd, "PROMPT")) {
        // PROMPT <ped id> <text>: the game's world prompt on that ped ("" or no id: none)
        Entity p = parseId(nextField(s));
        if (!fmTalkLater(p, s)) promptSet(p, s);  // companionmenu.h: a page of the Companion menu is open
    } else if (sstarts(cmd, "PMENU")) {
        // PMENU <id,id,...>: who has "Companion" in the game's focus menu (companionmenu.h)
        fmPeople(nextField(s));
    } else if (sstarts(cmd, "PMPAGE")) {
        // PMPAGE <id> <page> <a|b|...>: what the choice opens; empty: nothing, the menu closes
        Entity p = parseId(nextField(s)); char* page = nextField(s);
        fmPage(p, page, nextField(s));
    } else if (sstarts(cmd, "HHOLD")) {
        // HHOLD <npc> <on|off>: holding hands
        Entity p = parseId(nextField(s));
        holdCmd(p, sstarts(nextField(s), "on"));
    } else if (sstarts(cmd, "LMENU_CLOSE")) {
        lmenuClose();
    } else if (sstarts(cmd, "LMENU")) {
        // LMENU <highlight> <rows separated by 0x1F>
        int hi = int(parseI(nextField(s)));
        lmenuShow(s, hi);
    } else if (sstarts(cmd, "VBLIP")) {
        // (2.0.59) VBLIP <slot 0-3> <ped> <name> | VBLIP <slot> off: a visitor's moving map icon
        int slot = int(parseI(nextField(s)));
        char* who = nextField(s);
        char* name = nextField(s);
        if (slot >= 0 && slot < 4) {
            if (sstarts(who, "off")) { visBlipOff(slot); g_visEnt[slot] = Entity{}; g_visName[slot][0] = 0; }
            else {
                Entity e = parseId(who);
                if (!(e == g_visEnt[slot])) { visBlipOff(slot); g_visEnt[slot] = e; }
                if (!seq(name, g_visName[slot])) { scpy(g_visName[slot], name, sizeof g_visName[slot]); g_visNamed[slot] = false; }
            }
        }
    } else if (sstarts(cmd, "BLIP")) {
        // BLIP <slot> <x,y,z[,style hex]> | BLIP <slot> off
        int slot = int(parseI(nextField(s)));
        char* coords = nextField(s);
        char* name = nextField(s);
        blipSet(slot, coords, name);
    } else if (sstarts(cmd, "NATOFF")) {
        char* f = nextField(s);
        if (f[0] == '0' && (f[1] == 'x' || f[1] == 'X')) f += 2;
        nativeOff(parseHex(f, 16));
    } else if (sstarts(cmd, "LOADVH")) {
        // LOADVH <path>: load ViceHook.dll next to VISE (opt-in). ViceHook then runs its own script fibers, and
        // ViceNet spawns through ViceHook's spawnPed/spawnVehicle.
        char* path = nextField(s);
        if (!GetModuleHandleA("ViceHook.dll") && *path) {
            HMODULE m = LoadLibraryA(path);
            vnLog(m ? "ViceNet: loaded ViceHook.dll next to VISE" : "ViceNet: ViceHook.dll could not be loaded");
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"vicehook\",\"loaded\":"); o.raw(m ? "true" : "false"); o.raw("}");
            sendLine();
        }
    } else if (sstarts(cmd, "INTERIOR")) {
        // (1.28) INTERIOR <req> <x,y,z>: the game interior at that spot (0 = none: a facade you can't walk into)
        char* req = nextField(s);
        Vector3 c = parseXYZ(nextField(s));
        int id = nativeOk(0xA3B96F8F322C9361ull) ? vh::invoke<int>(0xA3B96F8F322C9361ull, v3(c.x, c.y, c.z)) : -1;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("interior"); o.key("req"); o.str(req); o.ki("id", int64_t(id)); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "NODE")) {
        // NODE <req> <x,y,z>: the closest road node there and its heading (where a car can appear)
        char* req = nextField(s);
        Vector3 c = parseXYZ(nextField(s));
        alignas(16) float np[4] = {0, 0, 0, 0}, hd[4] = {0, 0, 0, 0};
        bool ok = nativeOk(N_CLOSEST_NODE) && vh::invoke<bool>(N_CLOSEST_NODE, v3(c.x, c.y, c.z), reinterpret_cast<Any>(np), reinterpret_cast<Any>(hd), 1);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("node"); o.key("req"); o.str(req); o.kb("ok", ok && (np[0] != 0 || np[1] != 0));
        o.kf("x", np[0]); o.kf("y", np[1]); o.kf("z", np[2]); o.kf("h", hd[0]); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "PEDSAFE")) {
        // (2.2.9) PEDSAFE <req> <x,y,z> <flags>: the game's own safe spot for a person near there: on its ped
        // navmesh (pavement, a floor inside a real interior), never inside a solid building with no interior.
        // Also says which interior the spot is in (0: outside).
        char* req = nextField(s);
        Vector3 c = parseXYZ(nextField(s));
        int fl = int(parseI(nextField(s)));
        alignas(16) float sp[4] = {0, 0, 0, 0};
        bool ok = nativeOk(0x75BE663549E37178ull) && vh::invoke<bool>(0x75BE663549E37178ull, v3(c.x, c.y, c.z), TRUE, reinterpret_cast<Any>(sp), fl);
        int inter = 0;
        if (ok && nativeOk(0xA3B96F8F322C9361ull)) inter = INTERIOR::GET_INTERIOR_AT_COORDS(v3(sp[0], sp[1], sp[2]));
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("pedsafe"); o.key("req"); o.str(req); o.kb("ok", ok && (sp[0] != 0 || sp[1] != 0));
        o.kf("x", sp[0]); o.kf("y", sp[1]); o.kf("z", sp[2]); o.kf("int", (float)inter); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "SPAWNVEH")) {
        // SPAWNVEH <req> <model key hex> <x,y,z> <heading>: a vehicle (an NPC's own car)
        char* req = nextField(s);
        uint64_t key = parseHex(nextField(s), 16);
        Vector3 at = parseXYZ(nextField(s));
        float h = parseF(nextField(s));
        vhsQueue(req, true, key, at, h);
    } else if (sstarts(cmd, "JAW")) {
        // JAW <ped> <ms per step> <levels 0-f> (step 0: stop)
        // (2.1.71) ... [<mouth shapes>|-] [<mood 6 hex>|-] [<delay ms>] [<strength %>]
        Entity p = parseId(nextField(s)); int step = int(parseI(nextField(s))); char* lv = nextField(s);
        char* sh = nextField(s); char* md = nextField(s); int dl = int(parseI(nextField(s))); int st = int(parseI(nextField(s)));
        if (p.valid() && !g_faceBroken) jawSet(p, step, lv, sh, md, dl, st);
    } else if (sstarts(cmd, "COMPBLIP")) {
        // COMPBLIP <type hex> <style hex>: the icon companions get on the map
        g_compBlipType = uint32_t(parseHex(nextField(s), 8)); g_compBlipStyle = uint32_t(parseHex(nextField(s), 8));
        if (!g_compBlipType) g_compBlipType = 0x9A7FB0BFu;
        for (int i = 0; i < 8; ++i) { if (g_compBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_compBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); } g_compBlip[i] = 0; g_compBlipOn[i] = Entity{}; }
    } else if (sstarts(cmd, "VKEY")) {
        // VKEY <vk> <mods 1 ctrl 2 shift 4 alt> <delay ms> <hold ms>
        uint16_t vk = uint16_t(parseI(nextField(s))), md = uint16_t(parseI(nextField(s)));
        uint64_t dl = uint64_t(parseI(nextField(s))), hold = uint64_t(parseI(nextField(s)));
        if (vk > 0 && vk < 256) vkQueue(vk, md, dl, hold < 60 ? 160 : hold);
    } else if (sstarts(cmd, "TAKECAR")) {
        char* req = nextField(s);
        float mn = parseF(nextField(s)), mx = parseF(nextField(s));
        int n = int(parseI(nextField(s)));
        takeCars(req, mn, mx, n < 1 ? 1 : n);
    } else if (sstarts(cmd, "FWDSPEED")) {
        Entity v = parseId(nextField(s)); float sp = parseF(nextField(s));
        if (v.valid() && ENTITY::DOES_ENTITY_EXIST(v) && nativeOk(N_VEH_FWD_SPEED)) vh::invoke<void>(N_VEH_FWD_SPEED, v, sp, FALSE);
    } else if (sstarts(cmd, "ANIMDICTS")) {
        // ANIMDICTS <hash,hash,...>: which animation dictionaries this game has
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"animdicts\",\"have\":[");
        char* list = nextField(s); int n = 0;
        while (*list) {
            char* c = list; while (*c && *c != ',') ++c; char sv = *c; *c = 0;
            uint32_t h = uint32_t(parseI(list));
            if (h && nativeOk(N_DICT_EXISTS) && vh::invoke<bool>(N_DICT_EXISTS, h)) { if (n++) o.ch(','); o.u64(h); }
            if (!sv) break; list = c + 1;
        }
        o.raw("]}"); sendLine();
    } else if (sstarts(cmd, "PHAND")) {
        // PHAND <req> <npc> <give|take> <gun|item|look> [<gun>,<gun>]: the game's own hand-over (handover.h)
        char* req = nextField(s); Entity p = parseId(nextField(s));
        bool give = sstarts(nextField(s), "give");
        const char* what = nextField(s);
        if (sstarts(what, "look")) handLook(req, p, give);
        else { bool gun = sstarts(what, "gun"); handStart(req, p, give, gun, nextField(s)); }
    } else if (sstarts(cmd, "PBAGOF")) {
        Entity p = parseId(nextField(s));  // PBAGOF <npc> <id>: they hold the player's bag (baghandover.h)
        bagHolder(p, nextField(s));
    } else if (sstarts(cmd, "PHEAT")) {
        eatStart(parseId(nextField(s)));  // PHEAT <npc>: what was just handed to them is food or a drink (handeditems.h)
    } else if (sstarts(cmd, "PGUNS")) {
        // PGUNS <req> <npc|player>: the guns they have (handover.h)
        char* req = nextField(s);
        const char* who = nextField(s);
        handGunList(req, sstarts(who, "player") ? PLAYER::PLAYER_PED_ID() : parseId(who));
    } else if (sstarts(cmd, "PAIR")) {
        // PAIR <req> <a|player> <b|player> <dictA> <clipA> <dictB> <clipB> <fwd*100> <side*100> <heading deg> <loop> <ms> [<then clipA> <then clipB> <fwd*100> <side*100> <heading> <kissing faces 0-2> <fit the heights 0|1> <gap mm> <side mm>] | PAIR stop
        char* req = nextField(s);
        if (sstarts(req, "stop")) { pairStop(); }
        else if (!nativeOk(N_SCRIPTED_ANIM) || !nativeOk(N_REQ_DICT) || !nativeOk(N_DICT_LOADED)) { scpy(g_pair.req, req, sizeof(g_pair.req)); pairReply(false, "this game build has no scripted-animation command"); }
        else {
            if (g_pair.active) pairStop();
            Entity me = PLAYER::PLAYER_PED_ID();
            char* fa = nextField(s); Entity a = sstarts(fa, "player") ? me : parseId(fa);
            char* fb = nextField(s); Entity b = sstarts(fb, "player") ? me : parseId(fb);
            g_pair = PairJob{};
            scpy(g_pair.req, req, sizeof(g_pair.req));
            g_pair.a = a; g_pair.b = b;
            g_pair.da = uint32_t(parseI(nextField(s))); g_pair.ca = uint32_t(parseI(nextField(s)));
            g_pair.db = uint32_t(parseI(nextField(s))); g_pair.cb = uint32_t(parseI(nextField(s)));
            g_pair.fwd = float(parseI(nextField(s))) / 100.f; g_pair.side = float(parseI(nextField(s))) / 100.f;
            g_pair.hdg = float(parseI(nextField(s))); g_pair.loop = parseI(nextField(s)) != 0; g_pair.ms = int(parseI(nextField(s)));
            g_pair.ca2 = uint32_t(parseI(nextField(s))); g_pair.cb2 = uint32_t(parseI(nextField(s)));
            g_pair.fwd2 = float(parseI(nextField(s))) / 100.f; g_pair.side2 = float(parseI(nextField(s))) / 100.f; g_pair.hdg2 = float(parseI(nextField(s))); g_pair.face = int(parseI(nextField(s)));
            g_pair.fit = int(parseI(nextField(s))); g_pair.gapMm = int(parseI(nextField(s))); g_pair.sideMm = int(parseI(nextField(s)));
            bool okA = a.valid() && ENTITY::DOES_ENTITY_EXIST(a) && (a == me || !pedProtected(a));
            bool okB = b.valid() && ENTITY::DOES_ENTITY_EXIST(b) && (b == me || !pedProtected(b));
            if (!okA || !okB || a == b || !g_pair.da || !g_pair.ca) pairReply(false, "bad partners or animation");
            else if (bagMoving() || (handingOver() && (g_hand.giver == a || g_hand.giver == b || g_hand.recv == a || g_hand.recv == b))) pairReply(false, "busy: a hand-over is under way");
            else { g_pair.active = true; g_pair.until = nowMs() + 3000; }
        }
    } else if (sstarts(cmd, "VEHCTL")) {
        // (2.0.6) VEHCTL <what>: the car the player sits in (any seat): windows_down / windows_up / lights_on /
        // lights_off. ViceNet's text box commands, so a passenger can work them too.
        char* what = nextField(s);
        Entity me = PLAYER::PLAYER_PED_ID();
        Entity v = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (v.valid() && ENTITY::DOES_ENTITY_EXIST(v) && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) {
            if (sstarts(what, "windows_down") && nativeOk(N_ROLL_DOWN_ALL)) VEHICLE::ROLL_DOWN_WINDOWS(v);
            else if (sstarts(what, "windows_up") && nativeOk(N_ROLL_UP)) for (int i = 0; i < 4; ++i) VEHICLE::ROLL_UP_WINDOW(v, i);
            else if (sstarts(what, "lights_on") && nativeOk(N_VEH_LIGHTS)) VEHICLE::SET_VEHICLE_LIGHTS(v, 2);
            else if (sstarts(what, "lights_off") && nativeOk(N_VEH_LIGHTS)) VEHICLE::SET_VEHICLE_LIGHTS(v, 1);
            // (2.0.6) no native to jump straight to a named/numbered station - only to skip forward one
            else if (sstarts(what, "radio_next") && nativeOk(N_SKIP_RADIO)) vh::invoke<void>(N_SKIP_RADIO);
            // (2.0.8) VEHCTL radio_set <n>: the car-control menu picked a station; skip forward <n> times to
            // land on it (that's still the only way there is to reach a chosen one - see above).
            else if (sstarts(what, "radio_set") && nativeOk(N_SKIP_RADIO)) {
                int n = int(parseI(nextField(s)));
                if (n > 0 && n <= 64) for (int i = 0; i < n; ++i) vh::invoke<void>(N_SKIP_RADIO);
            }
        }
    } else if (sstarts(cmd, "INTOVEH")) {
        // INTOVEH <ped> <vehicle> <seat>: put a (just spawned) ped in a vehicle
        Entity p = parseId(nextField(s)); Entity v = parseId(nextField(s)); int seat = int(parseI(nextField(s)));
        if (p.valid() && v.valid() && ENTITY::DOES_ENTITY_EXIST(p) && ENTITY::DOES_ENTITY_EXIST(v) && nativeOk(N_INTO_VEH)) {
            markWarped(p);
            vh::invoke<void>(N_INTO_VEH, p, v, seat);
        }
    } else if (sstarts(cmd, "SPAWN")) {
        // SPAWN <req> <model key hex> <x,y,z> <heading> [outfit key, 24 hex]: a persistent NPC back in the world (1.19:
        // ViceHook's spawner); (2.0.67) with their outfit key, the same look as before
        char* req = nextField(s);
        uint64_t key = parseHex(nextField(s), 16);
        Vector3 at = parseXYZ(nextField(s));
        float h = parseF(nextField(s));
        char* of = nextField(s);
        uint8_t outfit[12]; bool hasOf = false;
        if (slen(of) == 24) {
            hasOf = true;
            for (int i = 0; i < 12; ++i) outfit[i] = uint8_t(parseHex(of + 2 * i, 2));
            uint32_t tk = uint32_t(outfit[4]) | (uint32_t(outfit[5]) << 8) | (uint32_t(outfit[6]) << 16) | (uint32_t(outfit[7]) << 24);
            if (!tk) hasOf = false;
        }
        if (!key) {
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"spawned\",\"req\":\""); o.raw(req); o.raw("\",\"ok\":false,\"id\":\"\",\"why\":\"no model key\"}");
            sendLine();
        } else {
            vhsQueue(req, false, key, at, h, hasOf ? outfit : nullptr);
        }
    } else if (sstarts(cmd, "HASWPN")) {
        // (2.0.53) HASWPN <req> <ped> <hash,hash,...>: which of these weapons the ped really has in their game
        // inventory (HAS_PED_GOT_WEAPON, read only). ok=false when the native isn't there in this build.
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        char* list = nextField(s);
        bool can = nativeOk(N_HAS_WEAPON) && e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && ENTITY::IS_ENTITY_A_PED(e) && !PED::IS_PED_DEAD_OR_DYING(e, TRUE);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("haswpn"); o.key("req"); o.str(req); o.kb("ok", can); o.raw(",\"have\":[");
        int n = 0;
        while (can && *list) {
            char* c = list; while (*c && *c != ',') ++c; char sv = *c; *c = 0;
            uint32_t h = uint32_t(parseI(list));
            if (h && vh::invoke<bool>(N_HAS_WEAPON, e, h, 0, FALSE)) { if (n++) o.ch(','); o.u64(h); }
            if (!sv) break; list = c + 1;
        }
        o.raw("]}"); sendLine();
    } else if (sstarts(cmd, "EXISTS")) {
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        bool ex = e.valid() && ENTITY::DOES_ENTITY_EXIST(e);
        bool isPed = ex && ENTITY::IS_ENTITY_A_PED(e);  // (2.0.31) a car too: no ped natives on it
        if (isPed && PED::IS_PED_DEAD_OR_DYING(e, TRUE)) ex = false;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("exists"); o.key("req"); o.str(req); o.kb("exists", ex);
        if (ex) {
            Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE); o.kf("x", c.x); o.kf("y", c.y); o.kf("z", c.z);
            // the model too: a handle can be reused by another ped after the first one despawned
            o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(e) : 0, 16); o.ch('"');
            if (isPed) o.kb("veh", PED::IS_PED_IN_ANY_VEHICLE(e, FALSE, FALSE, FALSE) != FALSE);  // (2.0.34)
            if (!isPed && nativeOk(N_SEAT_PED)) {
                Entity d = vh::invoke<Entity>(N_SEAT_PED, e, -1);
                if (d.valid() && ENTITY::DOES_ENTITY_EXIST(d)) { o.key("drv"); o.id(d); }
            }
        }
        o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "PKG")) {
        Entity p = parseId(nextField(s));
        char* kind = nextField(s);
        Entity t = parseId(nextField(s));
        bool run = sstarts(nextField(s), "run");
        if (sstarts(kind, "clear")) pkgClear(p);
        else pkgApply(p, kind, t, run);
    } else if (sstarts(cmd, "COMPNAME")) {
        Entity p = parseId(nextField(s));
        compName(p, s);
    } else if (sstarts(cmd, "APPSET")) {
        appStore(false, s);
    } else if (sstarts(cmd, "APPPHONE")) {
        appStore(true, s);
    } else if (sstarts(cmd, "APPOPEN")) {
        ++g_app.openSeq;
    } else if (sstarts(cmd, "UI")) {
        uiCommand(s);
    } else if (sstarts(cmd, "NOTIFY")) {
        showNotification(s);
    } else if (sstarts(cmd, "LOG")) {
        logLine(s);
    }
}

void readPipe() {
    if (g_pipe == INVALID_HANDLE_VALUE) return;
    flushPipe();
    for (int loops = 0; loops < 2; ++loops) {  // at most ~512 KB a frame: a backlog is worked off over frames
        DWORD avail = 0;
        if (!PeekNamedPipe(g_pipe, nullptr, 0, nullptr, &avail, nullptr)) { closePipe("peek failed"); return; }
        if (!avail) return;
        size_t space = sizeof(g_inbuf) - 1 - g_inlen;
        if (space == 0) { g_inlen = 0; space = sizeof(g_inbuf) - 1; }  // a runaway line: drop it
        DWORD want = avail < space ? avail : DWORD(space), got = 0;
        if (!ReadFile(g_pipe, g_inbuf + g_inlen, want, &got, nullptr)) {
            if (GetLastError() == 109) closePipe("read: broken pipe");  // broken pipe (232 = nothing to read right now)
            return;
        }
        g_inlen += got;
        size_t start = 0;
        for (size_t i = 0; i < g_inlen; ++i) {
            if (g_inbuf[i] == '\n') {
                g_inbuf[i] = 0;
                if (i > start && g_inbuf[i - 1] == '\r') g_inbuf[i - 1] = 0;
                handleLine(g_inbuf + start);
                start = i + 1;
            }
        }
        if (start) { for (size_t i = start; i < g_inlen; ++i) g_inbuf[i - start] = g_inbuf[i]; g_inlen -= start; }
    }
}

void forwardKeys() {
    uint32_t t = __atomic_load_n(&g_keyTail, __ATOMIC_RELAXED);
    uint32_t h = __atomic_load_n(&g_keyHead, __ATOMIC_ACQUIRE);
    for (; t != h; ++t) {
        KeyEv k = g_keys[t & 255];
        if (g_pipe == INVALID_HANDLE_VALUE) continue;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("key"); o.ki("vk", k.vk); o.kb("down", k.down);
        o.kb("shift", (GetAsyncKeyState(VK_SHIFT) & 0x8000) != 0); o.ki("ch", k.ch);
        o.kb("ctrl", (GetAsyncKeyState(0x11) & 0x8000) != 0); o.kb("alt", (GetAsyncKeyState(0x12) & 0x8000) != 0); o.ch('}');
        sendLine();
    }
    __atomic_store_n(&g_keyTail, t, __ATOMIC_RELEASE);
}


uint64_t g_lastWaitNote, g_startedAt;

// The world is ready when the player exists, no loading screen is up and the screen has been faded in for a
// few seconds. Until then ViceNet calls no ped natives at all: natives called while the game is still loading
// can fault (Kerosene saw GET_CLOSEST_VEHICLE do it), and a fault there can leave the game stuck on black.
uint64_t g_readySince;
bool g_wasReady;
bool worldReady(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    bool ok = me.valid() && ENTITY::DOES_ENTITY_EXIST(me);
    if (ok && nativeOk(N_LOADING_SCREEN) && DLC::GET_IS_LOADING_SCREEN_ACTIVE()) ok = false;
    if (ok && nativeOk(N_FADED_IN) && !CAM::IS_SCREEN_FADED_IN()) ok = false;
    if (!ok) { g_readySince = 0; return false; }
    if (!g_readySince) g_readySince = now;
    uint64_t warm = g_wasReady ? 1500 : 8000;
    if (now - g_readySince < warm) return false;
    g_wasReady = true;
    return true;
}

// One game frame of ViceNet (VISE calls it on the script thread every tick).
uint64_t nextSnap = 0, nextScripts = 0, nextComps = 0, nextFoot = 0, nextSpos = 0, lastSlowLog = 0, g_nextBlipMove = 0;
bool ready = false;
// (2.0.14) The pause menu / map and the game's own phone: ViceNet steps back so the game's UI transitions get the
// frame time. Paused = the game timer hasn't moved for 3 ticks (it stops in the pause menu). While paused or the
// phone is out: a slow snapshot only (ViceNet.exe still sees the state), no head positions, no speaker positions,
// no TALK prompt, no menu polling, no lip-sync lines.
int32_t g_lastGT = -1; int g_gtSame; bool g_quiet, g_phoneOut; uint64_t g_phoneCheckAt;
void quietSense(uint64_t now) {
    if (nativeOk(N_GAME_TIMER)) {
        int32_t gt = int32_t(MISC::GET_GAME_TIMER());
        if (gt == g_lastGT) { if (g_gtSame < 100) ++g_gtSame; } else g_gtSame = 0;
        g_lastGT = gt;
    }
    if (now >= g_phoneCheckAt) {
        g_phoneCheckAt = now + 200;
        Entity me = PLAYER::PLAYER_PED_ID();
        g_phoneOut = nativeOk(N_PHONE_TASK) && me.valid() && PED::IS_PED_RUNNING_MOBILE_PHONE_TASK(me, FALSE);
    }
    bool q = g_gtSame >= 3 || g_phoneOut;
    if (q && !g_quiet) promptClear();
    g_quiet = q;
}
// (1.31) Hop in, don't jack: when the player goes for the driver's door of a car that one of ViceNet's people is
// driving (a follower, a ride, a visitor), the game would pull them out. Instead the player is sent to a free
// passenger seat (or stopped when there's none). Checked every frame while the player is getting into a car.
Entity g_guardVeh, g_guardDriver; uint64_t g_guardUntil;  // (2.0.41)
Entity g_hopVeh; int g_hopSeat = -3; uint64_t g_hopUntil, g_hopScanAt, g_lastInVeh; bool g_hopKeyWas, g_hopFixed;
// (2.0.52) you're getting into this companion's car right now (E pressed, or the game's own get-in)
Entity g_boardDriver; uint64_t g_boardUntil;  // (2.0.59) the driver whose car you pressed E at, for 12 s
bool boardingCarOf(const Entity& p) {
    uint64_t now = nowMs();
    if (g_boardUntil && now < g_boardUntil && g_boardDriver == p) return true;
    if (g_guardUntil && now < g_guardUntil && g_guardDriver == p) return true;
    if (g_hopUntil && now < g_hopUntil && g_hopVeh.valid() && vh::invoke<Entity>(N_SEAT_PED, g_hopVeh, -1) == p) return true;
    return false;
}
volatile bool g_nearOurCar;  // (2.0.6) on foot next to a car ViceNet's people drive: E/F are kept from the game
volatile uint64_t g_eBlockUntil;
volatile uint64_t g_exitKeyAt;  // (2.0.72) when F (get out) was last pressed
volatile uint64_t g_wheelKeyAt; // (2.0.72) when E (take the wheel) was last pressed as a passenger of theirs
volatile bool g_paxOurs;        // (2.0.72) you're a passenger in a car one of ViceNet's people drives
Entity g_paxVeh, g_paxDriver; int g_paxSeat = -3; uint64_t g_paxSeen, g_paxFixAt, g_paxFixWin; int g_paxFixes;
// keepPassengerSeat (2.0.72): you lost the game's struggle for the wheel (the quick-time prompt after E as a
// passenger) and it threw you out: you're put straight back in the seat you had. Not when you got out yourself
// (F), the driver left the wheel, someone took your seat, the car is gone or 10 m off, or it already happened
// 3 times in 10 s.
void keepPassengerSeat() {
    if (!nativeOk(N_SEAT_PED) || !nativeOk(N_INTO_VEH)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    uint64_t now = nowMs();
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    int seat = -3;
    if (veh.valid()) for (int s2 = -1; s2 < 4 && seat == -3; ++s2) if (vh::invoke<Entity>(N_SEAT_PED, veh, s2) == me) seat = s2;
    if (seat >= 0) {
        Entity drv = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
        bool ours = drv.valid() && drv != me && (isOurs(drv) || findComp(drv) != nullptr);
        g_paxOurs = ours;
        if (ours) { g_paxVeh = veh; g_paxDriver = drv; g_paxSeat = seat; g_paxSeen = now; }
        return;
    }
    g_paxOurs = false;
    if (seat == -1) { g_paxVeh = Entity{}; return; }  // you won: you're driving
    // only after E as their passenger (the struggle) in the last 20 s: any other way out (F, a crash) is left alone
    if (!g_keepSeat || !g_paxVeh.valid() || now - g_paxSeen > 3000 || GetTickCount64() - g_wheelKeyAt > 20000) return;
    if (GetTickCount64() - g_exitKeyAt < 2500 || !ENTITY::DOES_ENTITY_EXIST(g_paxVeh) ||
        vh::invoke<Entity>(N_SEAT_PED, g_paxVeh, -1) != g_paxDriver || PED::IS_PED_DEAD_OR_DYING(me, TRUE) ||
        dist3(ENTITY::GET_ENTITY_COORDS(me, FALSE), ENTITY::GET_ENTITY_COORDS(g_paxVeh, FALSE)) > 10.f ||
        vh::invoke<Entity>(N_SEAT_PED, g_paxVeh, g_paxSeat).valid()) {
        g_paxVeh = Entity{};
        return;
    }
    if (now - g_paxFixWin > 10000) { g_paxFixWin = now; g_paxFixes = 0; }
    if (g_paxFixes >= 3 || now < g_paxFixAt) return;
    g_paxFixAt = now + 400; ++g_paxFixes;
    vh::invoke<void>(N_INTO_VEH, me, g_paxVeh, g_paxSeat);
    g_paxSeen = now;
    g_eBlockUntil = GetTickCount64() + 2000;
    logLine("ViceNet: you lost the struggle for the wheel: kept in your seat");
}
// ourDriverCar: the car this ped drives if the driver is one of ViceNet's people (else none)
bool ourDriven(const Entity& veh) {
    if (!veh.valid() || !ENTITY::DOES_ENTITY_EXIST(veh) || !nativeOk(N_SEAT_PED)) return false;
    Entity drv = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!drv.valid() || drv == me || !ENTITY::DOES_ENTITY_EXIST(drv) || PED::IS_PED_DEAD_OR_DYING(drv, TRUE)) return false;
    return findComp(drv) || isOurs(drv);
}
// nearestOurCar (2.0.6): the closest car (within 7 m of the player) that one of ViceNet's people is driving,
// found from those people themselves: GET_CLOSEST_VEHICLE can skip cars that have someone in them.
Entity nearestOurCar(const Entity& me) {
    Vector3 m = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    Entity best; float bd = 7.f;
    auto consider = [&](const Entity& ped) {
        if (!ped.valid() || !ENTITY::DOES_ENTITY_EXIST(ped) || !PED::IS_PED_IN_ANY_VEHICLE(ped, FALSE, FALSE, FALSE)) return;
        Entity v = PED::GET_VEHICLE_PED_IS_USING(ped, FALSE);
        if (!v.valid() || vh::invoke<Entity>(N_SEAT_PED, v, -1) != ped) return;
        float d = dist3(ENTITY::GET_ENTITY_COORDS(v, FALSE), m);
        if (d < bd) { bd = d; best = v; }
    };
    for (auto& c : g_comp) consider(c.ped);
    for (auto& o : g_ours) consider(o);
    // (2.0.42) another car closer to you than theirs (your own car parked beside your companion's): that's the
    // one you're going for - hands off, E/F go to the game. It was "near their car" anyway, so F was swallowed and
    // you were sent to their passenger seat every time.
    if (best.valid() && nativeOk(N_CLOSEST_VEH)) {
        Entity other = VEHICLE::GET_CLOSEST_VEHICLE(m, bd + 0.5f, 0, 70);
        if (other.valid() && other != best && ENTITY::DOES_ENTITY_EXIST(other) &&
            dist3(ENTITY::GET_ENTITY_COORDS(other, FALSE), m) < bd - 2.0f) return Entity{};  // (2.0.44) clearly closer only
    }
    return best;
}

// passengerRadioTick (2.0.7, menu added 2.0.8): the game only answers vehicle controls (radio, windows,
// lights...) for the driver. When the player is sitting in any other seat:
//   - the dedicated next-station control is read directly and the station skipped on their behalf (tap:
//     quick skip, same as it would do for the driver);
//   - the control that normally opens the game's own radio wheel instead tells ViceNet.exe to open ITS OWN
//     car-control menu (companion/carmenu.go draws it; this plugin only reports what's needed to build it -
//     how many stations are unlocked and which one is playing now - and later carries out whatever the menu
//     settles on). The real scaleform wheel can't be opened for a non-driver by any native available here
//     (it's wired into the game's own driver-only input handling), so this is ViceNet's own replacement for
//     it, covering the same ground (radio, windows, lights) a passenger can actually use.
void passengerRadioTick() {
    if (!nativeOk(N_IS_CTRL_JP) || !nativeOk(N_SEAT_PED)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) return;
    Entity v = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    if (!v.valid() || !ENTITY::DOES_ENTITY_EXIST(v) || vh::invoke<Entity>(N_SEAT_PED, v, -1) == me) return;  // driving: the game already handles it
    if (nativeOk(N_SKIP_RADIO) && vh::invoke<bool>(N_IS_CTRL_JP, 0, C_VEH_NEXT_RADIO)) {
        vh::invoke<void>(N_SKIP_RADIO);
    }
    if (vh::invoke<bool>(N_IS_CTRL_JP, 0, C_VEH_RADIO_WHEEL)) {
        int n = nativeOk(N_NUM_STATIONS) ? vh::invoke<int>(N_NUM_STATIONS) : 0;
        int idx = nativeOk(N_STATION_IDX) ? vh::invoke<int>(N_STATION_IDX) : -1;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("radiomenu"); o.ki("n", int64_t(n)); o.ki("i", int64_t(idx)); o.ch('}');
        sendLine();
    }
}
int freePassengerSeat(const Entity& veh) {
    int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 1;
    if (maxp < 1 || maxp > 15) maxp = 1;
    for (int i = 0; i < maxp; ++i)
        if (nativeOk(N_SEAT_FREE) ? vh::invoke<bool>(N_SEAT_FREE, veh, i) : !vh::invoke<Entity>(N_SEAT_PED, veh, i).valid()) return i;
    return -3;
}
// freeSeatN (2.0.15): the n-th free passenger seat (each companion its own), else the last free one, else -3
// (2.1.41) a ride the game runs (a RydeMe, a taxi): driven by someone who isn't you or one of your companions, in
// a vehicle a game script owns. Your companions don't get in: the first RydeMe of your last session stopped as
// soon as they boarded, and the game crashed seconds after you got into the second while they were being seated.
// They stay behind and catch up when you get out.
bool scriptRide(const Entity& veh) {
    if (!veh.valid() || !nativeOk(N_SEAT_PED)) return false;
    Entity drv = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!drv.valid() || drv == me || findComp(drv)) return false;
    return nativeOk(N_IS_MISSION_ENTITY) && ENTITY::IS_ENTITY_A_MISSION_ENTITY(veh);
}
int freeSeatN(const Entity& veh, int n) {
    if (scriptRide(veh)) return -1;
    int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 1;
    if (maxp < 1 || maxp > 15) maxp = 1;
    // (2.1.81) a car's cabin is the driver and passenger seats 0-2; some cars have seats on the outside after those
    // (the hood, the back), where companions ended up riding. Off (the default): a car is full at its cabin, 4 in a
    // four-seater, 2 in a two-seater. Boats, helicopters and planes keep every seat.
    int cls = nativeOk(N_VEH_CLASS_E) ? vh::invoke<int>(N_VEH_CLASS_E, veh) : -1;
    if (!g_outsideSeats && cls != 14 && cls != 15 && cls != 16 && maxp > 3) maxp = 3;
    int last = -3, k = 0;
    for (int i = 0; i < maxp; ++i) {
        bool fr = nativeOk(N_SEAT_FREE) ? vh::invoke<bool>(N_SEAT_FREE, veh, i) : !vh::invoke<Entity>(N_SEAT_PED, veh, i).valid();
        if (!fr) continue;
        if (k++ == n) return i;
        last = i;
    }
    return last;
}
// freeSeatCount (2.1.85): how many passenger seats freeSeatN can still give out (the same seats it counts)
int freeSeatCount(const Entity& veh) {
    if (scriptRide(veh)) return 0;
    int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 1;
    if (maxp < 1 || maxp > 15) maxp = 1;
    int cls = nativeOk(N_VEH_CLASS_E) ? vh::invoke<int>(N_VEH_CLASS_E, veh) : -1;
    if (!g_outsideSeats && cls != 14 && cls != 15 && cls != 16 && maxp > 3) maxp = 3;
    int k = 0;
    for (int i = 0; i < maxp; ++i)
        if (nativeOk(N_SEAT_FREE) ? vh::invoke<bool>(N_SEAT_FREE, veh, i) : !vh::invoke<Entity>(N_SEAT_PED, veh, i).valid()) ++k;
    return k;
}
// (2.0.40) resume if interrupted + don't jack anyone (GTA V's enter flag 1<<19): with the passenger door blocked
// the game took you in through the driver's door and pulled your companion out from behind the wheel
constexpr int kHopFlags = 1;  // (2.0.41) back to plain "resume": 2.0.40's GTA V "don't jack" bit didn't stop it
void hopSend(const Entity& veh) {
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"hop_in\",\"driver\":"); o.id(vh::invoke<Entity>(N_SEAT_PED, veh, -1)); o.raw("}");
    sendLine();
}
// (2.0.6, E only since 2.0.49) E (pressed or held) next to a car one of ViceNet's people drives: the player is sent to a free
// passenger seat at once, before the game's own enter-vehicle (which would jack the driver) gets going, and it's
// enforced for as long as the key is held and 1.5 s after. Also catches the game's own attempt on the driver's door.
// (2.2.4) the jack itself caught as it starts: the game's own IS_PED_BEING_JACKED on your companions and employees
// at the wheel, every frame. When it's the player pulling them out (IS_PED_JACKING on you), your
// get-in is cancelled before the door opens and you're seated as their passenger; they never leave the wheel.
// The E-key path and the 8 s check below missed it when the game took a controller button, a run at the door, or a
// get-in started before E was read.
constexpr uint64_t N_IS_JACKING = 0xE2049E25B51B006Eull;  // N_BEING_JACKED is above
uint64_t g_jackStopAt;
bool stopJackOfOurs(const Entity& me, uint64_t now) {
    if (!nativeOk(N_BEING_JACKED) || !nativeOk(N_IS_JACKING) || !nativeOk(N_INTO_VEH) || !nativeOk(N_SEAT_PED)) return false;
    if (now - g_jackStopAt < 1500) return false;
    if (!vh::invoke<bool>(N_IS_JACKING, me)) return false;
    auto check = [&](const Entity& ped) -> bool {
        if (!ped.valid() || ped == me || !ENTITY::DOES_ENTITY_EXIST(ped) || PED::IS_PED_DEAD_OR_DYING(ped, TRUE)) return false;
        if (!vh::invoke<bool>(N_BEING_JACKED, ped)) return false;
        if (!PED::IS_PED_IN_ANY_VEHICLE(ped, FALSE, FALSE, FALSE)) return false;
        Entity v = PED::GET_VEHICLE_PED_IS_USING(ped, FALSE);
        if (!v.valid() || vh::invoke<Entity>(N_SEAT_PED, v, -1) != ped) return false;
        int ps = freePassengerSeat(v);
        TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
        joinGroupNow(ped);
        if (ps != -3) vh::invoke<void>(N_INTO_VEH, me, v, ps);
        else showNotification("No free seat in there");
        if (!vh::invoke<Entity>(N_SEAT_PED, v, -1).valid()) { TASK::CLEAR_PED_TASKS(ped, TRUE, FALSE); vh::invoke<void>(N_INTO_VEH, ped, v, -1); }
        g_jackStopAt = now;
        logLine("hop-in: the game started a carjack of one of ViceNet's drivers: stopped; you're in as the passenger");
        if (ps != -3) hopSend(v);
        return true;
    };
    for (auto& c : g_comp) if (check(c.ped)) return true;
    for (auto& f : g_staff) if (check(f.ped)) return true;  // your employees too; anyone else can still be jacked
    return false;
}
void hopInNotJack() {
    if (!nativeOk(N_ENTER_VEHICLE) || !nativeOk(N_SEAT_PED)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    uint64_t now = nowMs();
    if (me.valid() && stopJackOfOurs(me, now)) return;
    // (2.0.44) an E or F typed into the text box (or the Enter/E right after it closes) is a letter, not "get in"
    bool typing = g_capture || nowMs() - g_captureOffAt < 900;
    // (2.0.49) E only: F is left alone next to their car (F is the game's talk key, it only opens the text box)
    bool key = !typing && g_keyDown[0x45];
    // (2.0.6) in a car, or just got out (the exit key is still down, or 2.5 s haven't passed): hands off, so the
    // key that gets you OUT is never turned into getting back in. Also while the game is moving you out.
    bool inVeh = me.valid() && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE);
    // (2.0.41) the jack still happened (a controller's button, a blocked door, the game's own path through the
    // driver's door): whenever you're getting into a car one of ViceNet's people is driving, that car and driver
    // are remembered for 8 s. If you end up behind the wheel, or they end up out of it, it's put right at once:
    // you into a free passenger seat, them back behind the wheel (SET_PED_INTO_VEHICLE, no animation).
    if (me.valid() && !inVeh && nativeOk(N_GETTING_IN) && vh::invoke<bool>(N_GETTING_IN, me)) {
        Entity v = nativeOk(N_VEH_ENTERING) ? vh::invoke<Entity>(N_VEH_ENTERING, me, FALSE) : Entity{};
        if (!v.valid()) v = g_hopVeh;
        if (v.valid() && ourDriven(v)) { g_guardVeh = v; g_guardDriver = vh::invoke<Entity>(N_SEAT_PED, v, -1); g_guardUntil = now + 8000; joinGroupNow(g_guardDriver); }
    }
    if (g_guardUntil && now < g_guardUntil && g_guardVeh.valid() && g_guardDriver.valid() && nativeOk(N_INTO_VEH) &&
        ENTITY::DOES_ENTITY_EXIST(g_guardVeh) && ENTITY::DOES_ENTITY_EXIST(g_guardDriver) && !PED::IS_PED_DEAD_OR_DYING(g_guardDriver, TRUE)) {
        bool meIn = inVeh && PED::GET_VEHICLE_PED_IS_USING(me, FALSE) == g_guardVeh;
        Entity atWheel = vh::invoke<Entity>(N_SEAT_PED, g_guardVeh, -1);
        bool drvIn = PED::IS_PED_IN_ANY_VEHICLE(g_guardDriver, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(g_guardDriver, FALSE) == g_guardVeh;
        bool near = dist3(ENTITY::GET_ENTITY_COORDS(g_guardDriver, FALSE), ENTITY::GET_ENTITY_COORDS(g_guardVeh, FALSE)) < 15.f;
        if (meIn && near && (atWheel == me || !drvIn)) {
            if (atWheel == me) {
                int ps = freePassengerSeat(g_guardVeh);
                if (ps != -3) vh::invoke<void>(N_INTO_VEH, me, g_guardVeh, ps);
            }
            if (!vh::invoke<Entity>(N_SEAT_PED, g_guardVeh, -1).valid()) {
                TASK::CLEAR_PED_TASKS(g_guardDriver, TRUE, FALSE);
                vh::invoke<void>(N_INTO_VEH, g_guardDriver, g_guardVeh, -1);
            }
            logLine("hop-in: you were taken in through the driver's door; put back as the passenger, the driver back at the wheel");
            hopSend(g_guardVeh);
            g_guardUntil = 0;
        }  // (2.0.62) in as the passenger with them at the wheel: still watched for the whole 8 s (a shuffle across)
    }
    if (!me.valid() || inVeh) {
        g_lastInVeh = now; g_hopUntil = 0; g_nearOurCar = false; g_hopKeyWas = key; g_hopFixed = false;
        return;
    }
    if (now - g_lastInVeh < 2500 || (key && g_hopKeyWas && !g_hopUntil)) {
        g_nearOurCar = false; g_hopKeyWas = key;
        return;
    }
    if (g_hopUntil && now >= g_hopUntil) { g_hopUntil = 0; g_hopFixed = false; }
    if (now >= g_hopScanAt) {
        g_hopScanAt = now + 100;
        Entity oc = nearestOurCar(me);
        g_nearOurCar = oc.valid();  // (2.0.52) no group join for just standing by their car: only E or getting in does it
    }
    if (key && !g_hopKeyWas) {
        Entity veh = nearestOurCar(me);
        if (ourDriven(veh)) {
            g_hopVeh = veh; g_hopSeat = freePassengerSeat(veh); g_hopUntil = now + 1500; g_hopFixed = false;
            joinGroupNow(vh::invoke<Entity>(N_SEAT_PED, veh, -1));  // (2.0.48) riding with them, not jacking them
            // (2.0.59) and they stay in your group the whole way to the door: 2.0.55 took companions out of your group
            // again 1.5 s after E (the hop window), before you'd even reached the car - getting into the car of
            // someone outside your group is a carjack to the game, so you went for the driver's seat
            g_boardDriver = vh::invoke<Entity>(N_SEAT_PED, veh, -1); g_boardUntil = now + 12000;
            TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
            if (g_hopSeat == -3) { showNotification("No free seat in there"); g_hopUntil = 0; }
            else if (nativeOk(N_INTO_VEH)) {
                // (2.0.62) straight into the passenger seat, no walk to the door: nothing between E and sitting
                // down for the game to turn into a carjack (the game's own get-in went for the driver's door
                // whenever it got the chance). The seat check below keeps you there for 8 s.
                vh::invoke<void>(N_INTO_VEH, me, veh, g_hopSeat);
                g_guardVeh = veh; g_guardDriver = g_boardDriver; g_guardUntil = now + 8000;
                g_eBlockUntil = GetTickCount64() + 2000;  // (2.0.64) this E (and E held) stays away from the game
                hopSend(veh);
            } else { TASK::TASK_ENTER_VEHICLE(me, veh, -1, g_hopSeat, 1.0f, kHopFlags); hopSend(veh); }
        }
    }
    g_hopKeyWas = key;
    if (key && g_hopUntil) g_hopUntil = now + 1500;
    // the game went for the driver's door anyway (this frame or a later one): back to the passenger seat
    if (nativeOk(N_GETTING_IN) && vh::invoke<bool>(N_GETTING_IN, me)) {
        int seat = nativeOk(N_SEAT_TRYING) ? vh::invoke<int>(N_SEAT_TRYING, me) : -1;
        Entity veh = nativeOk(N_VEH_ENTERING) ? vh::invoke<Entity>(N_VEH_ENTERING, me, FALSE) : Entity{};
        if (!veh.valid()) veh = g_hopVeh;
        bool ours = (g_hopUntil && now < g_hopUntil && veh == g_hopVeh) || ourDriven(veh);
        // (2.0.38) only when the game really reports the driver's seat (the seat query answering), and only once
        // per attempt (1.5 s): correcting every frame restarted the player's get-in over and over - the
        // "keeps pulling them out, again and again" - and a correction to the seat we already sent them to is none
        bool seatKnown = nativeOk(N_SEAT_TRYING);
        bool fresh = !(veh == g_hopVeh && g_hopUntil && now < g_hopUntil && g_hopFixed);
        if (ours && seatKnown && seat == -1 && fresh) {
            int ps = (veh == g_hopVeh && g_hopSeat != -3) ? g_hopSeat : freePassengerSeat(veh);
            TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
            if (ps == -3) { if (now > g_hopUntil) showNotification("No free seat in there"); g_hopUntil = now + 1500; g_hopVeh = veh; g_hopSeat = -3; return; }
            // (2.0.62) straight into the passenger seat instead of another walk round to its door
            if (nativeOk(N_INTO_VEH)) {
                vh::invoke<void>(N_INTO_VEH, me, veh, ps);
                g_eBlockUntil = GetTickCount64() + 2000;  // (2.0.64)
                g_guardVeh = veh; g_guardDriver = vh::invoke<Entity>(N_SEAT_PED, veh, -1); g_guardUntil = now + 8000;
            } else TASK::TASK_ENTER_VEHICLE(me, veh, -1, ps, 1.0f, kHopFlags);
            if (now > g_hopUntil) hopSend(veh);
            g_hopVeh = veh; g_hopSeat = ps; g_hopUntil = now + 1500; g_hopFixed = true;
        }
    }
}

extern "C" void pausePageTick();  // (2.1.81) the ViceNet Settings row in the pause menu (below)
// the new ViceNet.exe starts from nothing: no TALK prompt, nobody with the Companion menu, until it says so
void tellAgain() {
    g_tellAgain = false;
    promptClear();
    g_fmForN = 0;
    if (g_namesLooked) uiTell();
}
void frameTick() {
    if (g_wasReady) { vhsStep(); giveStep(); clothStep(); vhsPollViceHook(); vfitTick(); keepPassengerSeat(); }
    pausePageTick();  // (2.1.81)
    if (!g_running) {
        g_running = true;
        g_startedAt = nowMs();
        logLine("ViceNet " VN_VERSION " loaded (VISE)");
    }
    {
        uint64_t now = nowMs();
        uint64_t tRead = 0, tSnap = 0;
        if (g_pipe == INVALID_HANDLE_VALUE) tryConnect();
        readPipe();
        tRead = nowMs() - now;

        // The menu key while the companion isn't connected (yet): one short corner message, nothing drawn over
        // the text box.
        if (g_pipe == INVALID_HANDLE_VALUE && g_discSince && now - g_discSince < 8000) {
            // a short reconnect: keep the keys, they go out once it's back
        } else if (g_pipe == INVALID_HANDLE_VALUE) {
            uint32_t t = __atomic_load_n(&g_keyTail, __ATOMIC_RELAXED), h = __atomic_load_n(&g_keyHead, __ATOMIC_ACQUIRE);
            for (; t != h; ++t)
                if (g_keys[t & 255].vk == g_menuKey && g_keys[t & 255].down && now - g_lastWaitNote > 4000 && now > 15000 + g_startedAt) {
                    g_lastWaitNote = now;
                    showNotification(g_launches ? "ViceNet is still connecting... try again in a moment" : "ViceNet is starting...");
                }
            __atomic_store_n(&g_keyTail, t, __ATOMIC_RELEASE);
        } else {
            forwardKeys();
            phonePadTick(now);
            ready = worldReady(now);
            if (g_facePend.until) {
                if (pairMouth(g_facePend.p) || now > g_facePend.until || !g_facePend.p.valid() || !ENTITY::DOES_ENTITY_EXIST(g_facePend.p)) g_facePend.until = 0;
                else if (vh::invoke<bool>(N_DICT_LOADED, g_facePend.dict)) { vh::invoke<void>(N_PLAY_FACIAL, g_facePend.p, g_facePend.anim, g_facePend.dict); g_facePend.until = 0; }
            }
            if (ready && !g_nhChecked) nhCheck();
            if (ready && !g_mmChecked) mmCheck();
            if (ready) { busPoll(now); vkTick(now); pairTick(now); jawTick(now); handTick(now); bagTick(now); bagStashTick(now); bagMakeTick(now); bagItemMakeTick(now); lentTick(now); eatTick(now); smokeIndoorsTick(now); holdTick(now); focusMenuTick(now); }
            if (ready && g_pendDrop.at && now >= g_pendDrop.at) {  // (2.1.3) the drawn gun goes down at the player's feet
                if (g_pendDrop.ped.valid() && ENTITY::DOES_ENTITY_EXIST(g_pendDrop.ped) && !PED::IS_PED_DEAD_OR_DYING(g_pendDrop.ped, TRUE))
                    vh::invoke<void>(N_DROP_WEAPON, g_pendDrop.ped, FALSE, FALSE);
                g_pendDrop.at = 0;
            }
            for (auto& hz : g_pendHolster) {  // (2.1.3) ShowWeapon: put away again (not mid-fight)
                if (!ready || !hz.at || now < hz.at) continue;
                if (hz.ped.valid() && ENTITY::DOES_ENTITY_EXIST(hz.ped) && !PED::IS_PED_DEAD_OR_DYING(hz.ped, TRUE) &&
                    !PED::IS_PED_IN_COMBAT(hz.ped, Entity{}) && nativeOk(N_SET_CUR_WEAPON))
                    putAway(hz.ped);
                hz.at = 0;
            }
            if (ready && g_pendRm.at && now >= g_pendRm.at) {  // (2.0.20) the handed-over gun leaves the inventory
                if (g_pendRm.ped.valid() && ENTITY::DOES_ENTITY_EXIST(g_pendRm.ped)) {
                    if ((g_pendRm.id.a || g_pendRm.id.b) && nativeOk(N_REMOVE_WEAPON_GUID)) gunRemove(g_pendRm.ped, g_pendRm.id);  // that very gun, not another of its kind
                    else vh::invoke<void>(N_REMOVE_WEAPON, g_pendRm.ped, g_pendRm.w);
                }
                g_pendRm.at = 0;
            }  // (2.0.20) native HUD available on this build?
            if (ready) quietSense(now);
            if (ready && g_gtSame < 3) carhit::tick();  // every frame, also with the phone out; not while paused
            if (ready && g_quiet) {
                // (2.0.14) pause menu / map / phone: a slow snapshot only
                if (now >= nextSnap) { nextSnap = now + (g_gtSame >= 3 ? 2500 : 500); uint64_t t0 = nowMs(); sendSnapshot(); tSnap = nowMs() - t0; }
                // phone out (not paused): vanilla lines stay muted, every 4th tick
                if (g_gtSame < 3 && (g_frame & 3) == 0 && g_muteSpeech && nativeOk(N_STOP_AMBIENT_SPEECH))
                    for (int i = 0; i < g_pedCount; ++i) if (!isSampling(g_peds[i]) && !g_pedProt[i] && !voiceNeeded(i) && shouldMute(i)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(g_peds[i], 0);
                ++g_frame;
                return;
            }
            if (ready && now >= nextSnap) { nextSnap = now + 250; uint64_t t0 = nowMs(); sendSnapshot(); tSnap = nowMs() - t0; }
            else if (ready && now >= nextSpos) { nextSpos = now + 40; sendSpeakerPos(); }
            if (ready) { hopInNotJack(); settleTick(); passengerRadioTick(); vsTick(); warpTick(); drawWithMeTick(); putAwayTick(nowMs()); stowTick(nowMs()); backgun::tick(); backside::tick(nowMs()); }
            if (ready && now >= nextScripts) { nextScripts = now + 1000; sendScripts(); }
            if (ready && g_reshow.valid() && now < g_reshowUntil && (g_frame & 15) == 0 && ENTITY::DOES_ENTITY_EXIST(g_reshow)) {
                ENTITY::SET_ENTITY_VISIBLE(g_reshow, TRUE);  // the game can hide a ped it just made for a moment
                ENTITY::RESET_ENTITY_ALPHA(g_reshow);
            }
            drawFront();
        }
        if (g_capturePendingUntil && now > g_capturePendingUntil) { g_capturePendingUntil = 0; g_capture = false; }  // never confirmed
        if (g_capture) blockGameInput(VH_BLOCK_KEYBOARD | VH_BLOCK_PAD_NAV);
        ++g_frame;
        if (!ready) { g_pedCount = 0; return; }
        if (g_pipe != INVALID_HANDLE_VALUE && nativeOk(N_SPEECH_PLAYING)) {
            trackSpeech(PLAYER::PLAYER_PED_ID(), true);
            for (int i = 0; i < g_pedCount; ++i) {
                bool ours = false;
                if (g_lipsync) for (auto& sp : g_speaking) if (sp.valid() && sp == g_peds[i]) ours = true;
                if (!ours) trackSpeech(g_peds[i], false);  // the silent lip-sync lines aren't vanilla lines
            }
        }
        if (g_pipe != INVALID_HANDLE_VALUE) { if (g_tellAgain) tellAgain(); lookNames(); promptPoll(); prompt2Poll(); lmenuPoll(); }  // decorTest(): off (1.16.1, too risky for what it gives)
        vbankMatch();              // (2.1.65)
        if (ready) infightTick();  // (2.1.20) every frame
        if (ready) aimTick();      // (2.1.50) AimAt
        {
            // (2.1.85) you get in (or sit down in) a car: the companion pass runs now, not up to 2 s later, so they
            // head for the car the moment you do; and while you sit in one, the 0.4 s seat check (boardTick)
            static bool s_vUsing, s_vIn;
            static uint64_t s_nextBoard;
            Entity meP = PLAYER::PLAYER_PED_ID();
            bool vUsing = meP.valid() && PED::GET_VEHICLE_PED_IS_USING(meP, FALSE).valid();
            bool vIn = meP.valid() && PED::IS_PED_IN_ANY_VEHICLE(meP, FALSE, FALSE, FALSE) != FALSE;
            if ((vUsing && !s_vUsing) || (vIn && !s_vIn)) nextComps = now;
            s_vUsing = vUsing; s_vIn = vIn;
            if (vIn && now >= s_nextBoard) { s_nextBoard = now + 400; boardTick(); }
            // (2.1.88) hostiles who see a companion: checked every 1 s from here (it ran with the 2 s companion pass)
            offMeTick(now);  // (2.1.88) every frame
            static uint64_t s_nextFoe;
            if (now >= s_nextFoe) { s_nextFoe = now + 500; compFoeTick(now); }  // (2.1.88)
            static uint64_t s_nextSee;
            if (now >= s_nextSee) {
                s_nextSee = now + 1000;
                ofCarShootTick(now);  // (2.1.88) riders in the other car shoot out of it
                if (g_copsTargetComps && meP.valid() && !PED::IS_PED_DEAD_OR_DYING(meP, TRUE)) hostileSeesCompTick(meP, now);
            }
        }
        if (now >= nextComps) { nextComps = now + 2000; maintainComps(); compBlips(); }
        if (now >= nextFoot) { nextFoot = now + 400; maintainFootFollow(now); apprTick(); }  // (2.0.59); (2.0.84) apprTick
        carfolTick(now);  // (2.2.31) every 200 ms per driver (its own timer)
        if (now >= g_nextBlipMove) { g_nextBlipMove = now + 250; compBlipMove(); }
        maintainInside(now);
        if (g_pipe != INVALID_HANDLE_VALUE) { maintainPkgs(now); maintainPendingFollow(now); maintainChasers(now); }
        // Vanilla lines off: every frame for nearby peds (cheap), always for peds ViceNet is voicing.
        if (nativeOk(N_STOP_AMBIENT_SPEECH)) {
            if (g_muteSpeech) for (int i = 0; i < g_pedCount; ++i) if (!isSampling(g_peds[i]) && !g_pedProt[i] && !voiceNeeded(i) && shouldMute(i)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(g_peds[i], 0);
            if (!g_lipsync) for (auto& sp : g_speaking) if (sp.valid() && !pedProtected(sp)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(sp, 0);
        }
        // Lip sync from the game itself: while ViceNet voices a ped, the ped "says" its own chatter lines with its
        // voice at volume 0. The game plays those lines' recorded visemes and facial animation, so the mouth, jaw
        // and face move like a real line (the AI audio plays over it). A new silent line starts when one ends.
        if (g_lipsync && nativeOk(N_PLAY_AMBIENT_SPEECH) && nativeOk(N_VOICE_VOLUME)) {
            for (auto& sp : g_speaking) {
                if (!sp.valid() || pedProtected(sp) || !ENTITY::DOES_ENTITY_EXIST(sp)) continue;
                PED::_SET_PED_VOICE_VOLUME(sp, 0.0f);
                if (pairMouth(sp)) {  // no silent line over a kiss
                    if (nativeOk(N_STOP_AMBIENT_SPEECH) && AUDIO::IS_AMBIENT_SPEECH_PLAYING(sp)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(sp, 0);
                    continue;
                }
                if (!AUDIO::IS_AMBIENT_SPEECH_PLAYING(sp) && now >= g_lipNext) {
                    static const char* ctx[] = {"CHAT_STATE", "CHAT_RESP", "GENERIC_HOWS_IT_GOING", "CHAT_STATE", "GENERIC_WHATEVER"};
                    static char nm[40];
                    scpy(nm, ctx[(g_lipN++) % 5], sizeof nm);
                    alignas(16) SpeechParams lp{};
                    lp.speechName = nm; lp.voiceName = nullptr; lp.variation = 0;
                    lp.paramsHash = joaat("SPEECH_PARAMS_FORCE_NORMAL");
                    AUDIO::PLAY_PED_AMBIENT_SPEECH_NATIVE(sp, reinterpret_cast<Any>(&lp));
                    g_lipNext = now + 150;
                }
            }
        }
        // A slow ViceNet frame is logged (ViceHook.log), so a hitch can be traced to what caused it.
        uint64_t took = nowMs() - now;
        if (took > 40 && nowMs() - lastSlowLog > 5000) {  // (2.0.25) 40 ms: a hitch you can feel
            lastSlowLog = nowMs();
            char m[160]; Out& o = g_out; o.reset();
            o.raw("ViceNet: slow frame "); o.u64(took); o.raw(" ms (pipe "); o.u64(tRead); o.raw(", snapshot "); o.u64(tSnap);
            o.raw(", peds "); o.u64(uint64_t(g_pedCount)); o.raw(")"); o.ch(0);
            scpy(m, o.buf, sizeof(m)); logLine(m);
        }
    }
}

// (2.1.51) a ped ViceNet just deleted is taken out of every list ViceNet keeps, so no tick asks the game about
// its (freed) handle again
void purgeEnt(const Entity& p) {
    for (auto& f : g_staff) if (f.ped.valid() && f.ped == p) f = Staff{};  // (2.1.60)
    auto same = [&](const Entity& e) { return e.valid() && e.a == p.a && e.b == p.b; };
    for (auto& e : g_vsPed) if (same(e)) e = Entity{};
    for (int i = 0; i < g_needPedCount && i < 32; ++i) if (same(g_needPeds[i])) g_needPeds[i] = Entity{};
    for (auto& e : g_ours) if (same(e)) e = Entity{};
    for (auto& e : g_muteIds) if (same(e)) e = Entity{};
    for (auto& e : g_speaking) if (same(e)) e = Entity{};
    for (auto& e : g_calmed) if (same(e)) e = Entity{};
    for (auto& e : g_compBlipOn) if (same(e)) e = Entity{};
    for (auto& e : g_compNameFor) if (same(e)) e = Entity{};
    for (auto& e : g_visEnt) if (same(e)) e = Entity{};
    for (auto& e : g_engaged) if (same(e)) e = Entity{};
    for (int i = 0; i < MAXPEDS; ++i) if (same(g_peds[i])) g_peds[i] = Entity{};
    for (auto& x : g_warped) if (same(x.p)) x = Warped{};
    for (auto& x : g_emoteHold) if (same(x.ped)) x = EmoteHold{};
    for (auto& x : g_eoc) if (same(x.e) || same(x.comp)) x = EnemyOnComp{};
    for (auto& x : g_track) if (same(x.ped)) x = SpeechTrack{};
    for (auto& x : g_chase) if (same(x.ped)) x = Chaser{};
    for (auto& x : g_inside) if (same(x.ped)) x = Inside{};
    for (auto& x : g_loco) if (same(x.p) || same(x.t)) x = Loco{};
    for (auto& x : g_locoArr) if (same(x.p) || same(x.t)) x = LocoArrived{};  // (2.2.40)
    for (auto& x : g_pkg) if (same(x.ped) || same(x.target)) x = Pkg{};
    for (auto& x : g_settle) if (same(x.e)) x = Settle{};
}

}  // namespace

// ================================================================ VISE host (1.15)
// ViceNet.asi is a VISE plugin (github.com/letilav0/VISE, MIT): VISE loads it from its plugins\ folder, calls
// vise_plugin_init, then frameTick() every game tick on the script thread. The ViceHook-style functions the
// rest of this file uses (natives, log, key handling) are implemented here on top of VISE's C ABI 1.1.
// (g_host is defined in the namespace above, with the native UI code that uses it.)
vise_handle_t g_tickHandle;

// natives: nativeInit / nativePush64 / nativeCall -> host->invoke_native with a vise_native_ctx_v1
vise_native_ctx_v1 g_nc;
uint64_t g_faults[8]; int g_faultN;  // natives that faulted, reported to ViceNet.exe at the next tick
uint64_t g_ncHash;
uint64_t g_ncZero[4];
bool g_nativesLive;

void hostLog(const char* s) { if (g_host) g_host->log(g_host->ctx, VISE_LOG_INFO, vise_str_view_t{s, slen(s)}); }

// The keyboard (VISE has no key callback for C plugins, and no way to keep keys from the game): a low-level
// keyboard hook on its own thread. Every key goes into the ring OnKeyboard fills (with ViceHook's semantics);
// while ViceNet's text box or menu has the keyboard (g_capture), the keys are swallowed so the game doesn't
// see them. Only while the game window is in front.
void* g_hook;
volatile DWORD g_hookThread;
bool gameInFront() {
    void* w = GetForegroundWindow();
    DWORD pid = 0;
    if (w) GetWindowThreadProcessId(w, &pid);
    return pid == GetCurrentProcessId();
}
intptr_t WINAPI llKeyProc(int code, uintptr_t wp, intptr_t lp) {
    if (code == 0 && lp) {
        const KBDLLHOOKSTRUCT* k = reinterpret_cast<const KBDLLHOOKSTRUCT*>(lp);
        bool down = wp == 0x0100 || wp == 0x0104;  // WM_KEYDOWN, WM_SYSKEYDOWN
        DWORD vk = k->vkCode & 0xFF;
        if (gameInFront() && !(k->flags & 0x10)) {  // not injected
            bool was = g_keyDown[vk];
            g_keyDown[vk] = down;
            OnKeyboard(vk, 1, BYTE(k->scanCode), (k->flags & 1) != 0, (k->flags & 0x20) != 0, was, !down);
            // typing: the game must not see the keys (Alt-Tab, the Windows key and Ctrl-Alt-Del still work)
            bool sys = vk == 0x5B || vk == 0x5C || vk == 0x12 || vk == 0xA4 || vk == 0xA5 || (k->flags & 0x20);
            if (g_capture && !sys) return 1;
            // (2.0.6) E / F next to a car one of ViceNet's people drives: ViceNet seats the player as a passenger,
            // so the game doesn't get the key (it would pull the driver out)
            // (2.0.49) E only: F goes to the game as always (talking to someone next to the car)
            // (2.0.64) and for 2 s after E put you in the passenger seat (longer while E is still held): the same
            // E press, or E held, reached the game once you were sitting there, and in a car E is "take the
            // wheel" - the carjack from the passenger seat
            if (vk == 0x46 && down) g_exitKeyAt = GetTickCount64();  // (2.0.72) F: you getting out yourself
            if (vk == 0x45 && down && g_paxOurs) g_wheelKeyAt = GetTickCount64();  // (2.0.72) E: the struggle starts
            if (vk == 0x45 && !g_capture && (g_nearOurCar || GetTickCount64() < g_eBlockUntil)) {
                if (GetTickCount64() < g_eBlockUntil) g_eBlockUntil = GetTickCount64() + 600;  // held: still kept
                return 1;
            }
        } else if (!down) {
            g_keyDown[vk] = false;
        }
    }
    return CallNextHookEx(nullptr, code, wp, lp);
}
DWORD WINAPI hookThread(LPVOID) {
    g_hookThread = GetCurrentThreadId();
    g_hook = SetWindowsHookExW(13 /* WH_KEYBOARD_LL */, llKeyProc, g_module, 0);
    MSG m;
    while (GetMessageW(&m, nullptr, 0, 0) > 0) {}
    if (g_hook) UnhookWindowsHookEx(g_hook);
    g_hook = nullptr;
    return 0;
}

void pauseEntryRegister(const vise_host_api_v1* host);
bool g_pauseTried;
void VISE_CALL onTick(void*, double) {
    // (2.1.46) the pause menu row is added on the first tick, as VISE's own Custom Radio Settings does ("deferring
    // VISE pause entry until first script tick"), not while the plugin is still loading
    if (!g_pauseTried) { g_pauseTried = true; pauseEntryRegister(g_host); }
    if (!g_nativesLive) {
        int32_t present = 0;
        const char cap[] = "natives";
        g_host->query_capability(g_host->ctx, vise_str_view_t{cap, sizeof(cap) - 1}, &present);
        if (!present) return;
        g_nativesLive = true;
    }
    if (g_faultN && g_pipe != INVALID_HANDLE_VALUE) {
        for (int i = 0; i < g_faultN; ++i) {
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"natfault\",\"h\":\""); o.hex(g_faults[i], 16); o.raw("\"}");
            sendLine();
        }
        g_faultN = 0;
    }
    frameTick();
    uiPoll();
    appPoll();
}

// ---- the ViceHook-style API the code above was written against, on VISE
// Crash breadcrumb (1.16.1): VISE can't always catch a native that crashes under larp. The hash of the native
// running right now sits in a file-backed mapping (plugins\ViceNet\lastnative.bin); the OS keeps it if the game
// dies. At the next start a non-zero value is the native that took the game down: off for good.
uint64_t g_crumbDummy[32];
volatile uint64_t* g_crumb = g_crumbDummy;  // [0] the native running now, [1..31] natives that faulted before
void crumbRemember(uint64_t id) {
    for (int i = 1; i < 32; ++i) {
        if (g_crumb[i] == id) return;
        if (g_crumb[i] == 0) { g_crumb[i] = id; return; }
    }
}
void crumbInit() {
    char p[600];
    scpy(p, g_dir, sizeof(p));
    size_t n = slen(p);
    scpy(p + n, "ViceNet\\lastnative.bin", sizeof(p) - n);
    HANDLE f = CreateFileA(p, 0xC0000000u /* read, write */, 3, nullptr, 4 /* OPEN_ALWAYS */, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    uint64_t old[32] = {}; DWORD rd = 0;
    ReadFile(f, old, sizeof(old), &rd, nullptr);
    for (int i = 0; i < 32 && i * 8 + 8 <= int(rd); ++i) {
        if (!old[i]) continue;
        if (essentialNative(old[i])) {  // (2.1.37) never: it was only running when the game closed
            if (i == 0) {
                Out& o = g_out; o.reset();
                o.raw("ViceNet: the game closed while native 0x"); o.hex(old[0], 16); o.raw(" was running; it's essential, so it stays on"); o.ch(0);
                hostLog(o.buf);
            }
            old[i] = 0;
            continue;
        }
        nativeOff(old[i]);
        if (i == 0) {
            if (g_faultN < 8) g_faults[g_faultN++] = old[0];
            Out& o = g_out; o.reset();
            o.raw("ViceNet: the game closed while native 0x"); o.hex(old[0], 16); o.raw(" was running; switched off for good"); o.ch(0);
            hostLog(o.buf);
        }
    }
    HANDLE m = CreateFileMappingA(f, nullptr, 4 /* PAGE_READWRITE */, 0, sizeof(old), nullptr);
    if (!m) return;
    void* v = MapViewOfFile(m, 2 /* FILE_MAP_WRITE */, 0, 0, sizeof(old));
    if (!v) return;
    g_crumb = reinterpret_cast<volatile uint64_t*>(v);
    // keep every native that ever faulted (the one running at the crash joins them)
    int k = 1;
    uint64_t keep[32] = {};
    for (int i = 0; i < 32 && i * 8 + 8 <= int(rd); ++i) {
        if (!old[i]) continue;
        bool dup = false;
        for (int j = 1; j < k; ++j) if (keep[j] == old[i]) dup = true;
        if (!dup && k < 32) keep[k++] = old[i];
    }
    for (int i = 0; i < 32; ++i) g_crumb[i] = keep[i];
}

extern "C" void nativeInit(uint64_t id) {
    g_ncHash = id;
    g_nc.size = sizeof(g_nc);
    g_nc.arg_count = 0;
    g_nc.return_count = 0;
    g_nc.flags = 0;
    g_nc.returns[0] = g_nc.returns[1] = g_nc.returns[2] = g_nc.returns[3] = 0;
}
extern "C" void nativePush64(uint64_t cell) {
    if (g_nc.arg_count < VISE_NATIVE_MAX_ARGS) g_nc.args[g_nc.arg_count++] = cell;
}
// Natives that took the game down under larp + VISE on some install. Never called, whatever config.json says.
// A fault VISE catches still leaves the game broken (it froze and died 20 s later), so these can't be "tried".
constexpr uint64_t kNeverCall[] = {
    0xAB0564C417F0A05Full,  // GET_AMBIENT_VOICE_NAME_HASH
    0x0B475DEBACF6BB09ull,  // IS_PED_STOPPED
    0xA8DDB87144F9D4D4ull,  // IS_PED_GETTING_INTO_A_VEHICLE
    0xDFBB49C9BCC22001ull,  // IS_PED_JUMPING_OUT_OF_VEHICLE
    0xD37EFD1FF61FC00Aull,  // _GET_SCRIPT_HASH_KEY_64
    0x7D37D33C55ECA06Bull,  // IS_PED_ACTIVE_IN_SCENARIO (same family; not risked)
    0xDD4463DDB0170BA1ull,  // _IS_PED_LYING_DOWN (same family; not risked)
};
void crumbRemember(uint64_t id);
extern "C" uint64_t* nativeCall() {
    if (!g_host || !g_ncHash) return g_ncZero;
    for (uint64_t b : kNeverCall) if (b == g_ncHash) { g_ncZero[0] = g_ncZero[1] = 0; return g_ncZero; }
    if (nativeIsOff(g_ncHash)) { g_ncZero[0] = g_ncZero[1] = 0; return g_ncZero; }
    *g_crumb = g_ncHash;
    vise_status_t st = g_host->invoke_native(g_host->ctx, g_ncHash, &g_nc);
    *g_crumb = 0;
    if (st == VISE_ERR_NOT_FOUND || st == VISE_ERR_NOT_SUPPORTED) nativeOff(g_ncHash);
    if (st == VISE_ERR_INTERNAL) {  // VISE caught a fault inside the native: never again, and ViceNet.exe remembers
        nativeOff(g_ncHash);
        if (g_faultN < 8) g_faults[g_faultN++] = g_ncHash;
        crumbRemember(g_ncHash);  // on disk too: the game may still die from it
    }
    if (st != VISE_OK) { g_ncZero[0] = g_ncZero[1] = 0; return g_ncZero; }
    return g_nc.returns;
}
extern "C" BOOL nativeExists(uint64_t) { return TRUE; }  // VISE answers NOT_FOUND on the first call instead
extern "C" void logLine(const char* utf8) { hostLog(utf8); }
extern "C" void showNotification(const char* utf8) { hostLog(utf8); }  // ViceNet.exe shows notifications
extern "C" uint32_t getGameVersion() { return 1794606036u; }           // Xbox Series 1.0.2.1 (VISE's build)
extern "C" uint32_t getHookVersion() { return (VISE_ABI_MAJOR << 16) | (VISE_ABI_MINOR << 8); }
extern "C" void blockGameInput(uint32_t) {}                            // the keyboard hook swallows the keys

// (2.1.45) "ViceNet Settings" in the game's pause menu (next to Settings and Custom Radio Settings), through VISE's
// pause menu API (ABI 1.5, "pause_menu" capability). Our vise.h is ABI 1.1, so the functions appended to the host
// table after resolve_native_name are laid out here exactly as VISE's own header (MIT) has them, and only used
// when the host says it's 1.5 or newer, its table is big enough, and the capability is there.
struct vn_pause_command_v1 { uint32_t size; uint32_t kind; uint64_t event_rva; void* router; void* event; };
typedef int32_t (VISE_CALL* vn_pause_select_fn)(void* user, vise_handle_t entry);
typedef int32_t (VISE_CALL* vn_pause_command_fn)(void* user, vise_handle_t entry, const vn_pause_command_v1* cmd);
struct vn_pause_entry_desc_v1 { uint32_t size; uint32_t flags; vise_str_view_t label; vn_pause_select_fn on_select; vn_pause_command_fn on_command; void* user; };
typedef vise_status_t (VISE_CALL* vn_any_fn)();
struct vn_host_api_v15 {
    vise_host_api_v1 v1;
    vn_any_fn is_menu_open, target_image;                                 // 1.2
    vn_any_fn subscribe_event, unsubscribe_event, emit_event;              // 1.3
    vn_any_fn register_script, unregister_script, script_wait, register_hud, unregister_hud, register_key, unregister_key;  // 1.4
    vise_status_t (VISE_CALL* register_pause_entry)(void* ctx, const vn_pause_entry_desc_v1* desc, vise_handle_t* out);    // 1.5
    vise_status_t (VISE_CALL* unregister_pause_entry)(void* ctx, vise_handle_t h);
    vise_status_t (VISE_CALL* set_pause_page_active)(void* ctx, vise_handle_t h, int32_t active);
    vise_status_t (VISE_CALL* return_to_pause_entry)(void* ctx, vise_handle_t h);
};
struct vn_hook_desc_v1 { uint32_t size, flags; uint64_t target_rva; void* detour; void** original; const uint8_t* expected; uint32_t expected_len, reserved; };
struct vn_host_api_v16 {
    vn_host_api_v15 v15;
    vise_status_t (VISE_CALL* register_hook)(void* ctx, const vn_hook_desc_v1* desc, vise_handle_t* out);  // 1.6
    vise_status_t (VISE_CALL* unregister_hook)(void* ctx, vise_handle_t h);
};
// (2.1.71) crExpressions::ProcessAll hooked once (it stays: with nobody speaking it only checks one flag)
extern "C" void faceHookOn() {
    const char* why = "";
    if (!g_faceHooked) {
        int32_t present = 0;
        static const char cap[] = "hooks";
        static const uint8_t pro[16] = {0x55, 0x41, 0x57, 0x41, 0x56, 0x41, 0x55, 0x41, 0x54, 0x56, 0x57, 0x53, 0x48, 0x83, 0xEC, 0x78};
        if (getGameVersion() != kVhsBuild) why = "not game build 1.0.2.1";
        else if (!g_host || g_host->abi_minor < 6 || g_host->size < sizeof(vn_host_api_v16)) why = "VISE is older than ABI 1.6 (no game function hooks)";
        else if (g_host->query_capability(g_host->ctx, vise_str_view_t{cap, sizeof(cap) - 1}, &present) != VISE_OK || !present) why = "VISE reports no hooks capability";
        else {
            const vn_host_api_v16* h = (const vn_host_api_v16*)g_host;
            vn_hook_desc_v1 d{sizeof(vn_hook_desc_v1), 0, 0x0011B580ull, (void*)&vnFaceDetour, &g_faceOrig, pro, sizeof(pro), 0};
            vise_status_t st = h->register_hook(g_host->ctx, &d, &g_faceHook);
            if (st == VISE_OK && g_faceOrig) g_faceHooked = true;
            else why = st == VISE_ERR_NOT_FOUND ? "the function doesn't start with the expected bytes (another game build?)" : st == VISE_ERR_NOT_SUPPORTED ? "the function can't be hooked (VISE refused it)" : st == VISE_ERR_ALREADY_REGISTERED ? "another mod (VISF?) already hooks it" : "VISE couldn't place the hook";
        }
    }
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("facehook"); o.kb("on", g_faceHooked); o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
// (2.1.65) the speech line function hooked (VBANK 1) or let go (VBANK 0); answers {"t":"vbankhook",...}
extern "C" void vbankHook(bool on) {
    const char* why = "";
    if (on && !g_spkHooked) {
        int32_t present = 0;
        static const char cap[] = "hooks";
        if (!g_host || g_host->abi_minor < 6 || g_host->size < sizeof(vn_host_api_v16)) why = "VISE is older than ABI 1.6 (no game function hooks)";
        else if (g_host->query_capability(g_host->ctx, vise_str_view_t{cap, sizeof(cap) - 1}, &present) != VISE_OK || !present) why = "VISE reports no hooks capability";
        else {
            const vn_host_api_v16* h = (const vn_host_api_v16*)g_host;
            vn_hook_desc_v1 d{sizeof(vn_hook_desc_v1), 0, 0x02A91C10ull, (void*)&vnSpkDetour, &g_spkOrig, nullptr, 0, 0};
            vise_status_t st = h->register_hook(g_host->ctx, &d, &g_spkHook);
            if (st == VISE_OK && g_spkOrig) g_spkHooked = true;
            else why = st == VISE_ERR_NOT_SUPPORTED ? "the function can't be hooked (VISE refused it)" : st == VISE_ERR_ALREADY_REGISTERED ? "another plugin hooks it" : "VISE couldn't place the hook";
        }
    }
    g_spkOn = on && g_spkHooked;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("vbankhook"); o.kb("on", g_spkOn); o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
vise_handle_t g_pauseEntry;
bool g_pauseOn;
// (2.1.81) Selected in the pause menu: ViceNet's settings open right there, over the paused game. It used to only
// count up openSeq, which nothing reads, while telling the pause menu it was handled: nothing opened and the
// pause menu was left waiting. Now the entry takes the page (VISE's set_pause_page_active, so the pause menu
// doesn't act on the keys meant for ViceNet's menu), ViceNet.exe is told to open its settings, and when that
// menu closes (PAUSEPAGE 0) the focus goes back to this row, the game still paused. ViceNet.exe not running:
// passed through untouched (nothing could open).
volatile long g_pauseWant;   // set in the select callback, acted on in the next frame tick
bool g_pausePage;            // the page is ours: ViceNet's menu is open over the pause menu
uint64_t g_pausePageAt;
int32_t VISE_CALL vnPauseSelect(void*, vise_handle_t) {
    if (g_pipe == INVALID_HANDLE_VALUE) return 0;
    g_pauseWant = 1;
    return 1;
}
int32_t VISE_CALL vnPauseCommand(void*, vise_handle_t, const vn_pause_command_v1*) {
    return g_pausePage ? 1 : 0;  // while ViceNet's menu is open the pause menu doesn't act on the keys
}
void pausePageSet(bool on) {
    if (!g_pauseOn || !g_host || g_host->abi_minor < 5 || g_host->size < sizeof(vn_host_api_v15)) return;
    const vn_host_api_v15* h = reinterpret_cast<const vn_host_api_v15*>(g_host);
    if (on) {
        if (h->set_pause_page_active) h->set_pause_page_active(g_host->ctx, g_pauseEntry, 1);
        g_pausePage = true; g_pausePageAt = nowMs();
    } else if (g_pausePage) {
        g_pausePage = false;
        if (h->return_to_pause_entry) h->return_to_pause_entry(g_host->ctx, g_pauseEntry);
        if (h->set_pause_page_active) h->set_pause_page_active(g_host->ctx, g_pauseEntry, 0);
    }
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("pausepage"); o.kb("on", g_pausePage); o.ch('}');
    sendLine();
}
extern "C" void pausePageTick() {
    if (g_pauseWant) {
        g_pauseWant = 0;
        pausePageSet(true);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("open_settings"); o.ch('}');
        sendLine();
    }
    if (g_pauseClose) { g_pauseClose = 0; pausePageSet(false); }
    if (g_pausePage && g_pipe == INVALID_HANDLE_VALUE) pausePageSet(false);  // ViceNet.exe gone: the pause menu is yours again
}
void pauseEntryRegister(const vise_host_api_v1* host) {
    if (!host || host->abi_minor < 5 || host->size < sizeof(vn_host_api_v15)) return;
    int32_t present = 0;
    static const char cap[] = "pause_menu";
    if (host->query_capability(host->ctx, vise_str_view_t{cap, sizeof(cap) - 1}, &present) != VISE_OK || !present) {
        hostLog("ViceNet: no pause_menu capability in this VISE: no ViceNet Settings row in the pause menu");
        return;
    }
    const vn_host_api_v15* h = reinterpret_cast<const vn_host_api_v15*>(host);
    if (!h->register_pause_entry) return;
    static const char label[] = "ViceNet Settings";
    vn_pause_entry_desc_v1 d{};
    d.size = sizeof(d); d.flags = 0; d.label = vise_str_view_t{label, sizeof(label) - 1};
    d.on_select = vnPauseSelect; d.on_command = vnPauseCommand; d.user = nullptr;
    vise_status_t st = h->register_pause_entry(host->ctx, &d, &g_pauseEntry);
    g_pauseOn = st == VISE_OK;
    hostLog(g_pauseOn ? "ViceNet: ViceNet Settings registered in the pause menu (VISE pause_menu API)" : "ViceNet: the pause menu row couldn't be registered");
}
void pauseEntryUnregister(const vise_host_api_v1* host) {
    if (!g_pauseOn || !host || host->abi_minor < 5 || host->size < sizeof(vn_host_api_v15)) return;
    const vn_host_api_v15* h = reinterpret_cast<const vn_host_api_v15*>(host);
    if (h->unregister_pause_entry) h->unregister_pause_entry(host->ctx, g_pauseEntry);
    g_pauseOn = false;
}

extern "C" __declspec(dllexport) vise_status_t VISE_CALL vise_plugin_init(const vise_host_api_v1* host, vise_plugin_info_v1* info) {
    if (!vise_host_compatible(host)) return VISE_ERR_ABI_MISMATCH;
    g_host = host;
    if (info) {
        info->size = sizeof(*info);
        info->abi_major = VISE_ABI_MAJOR;
        info->abi_minor = VISE_ABI_MINOR;
        static const char nm[] = "ViceNet", ver[] = VN_VERSION, au[] = "ViceNet";
        info->name = vise_str_view_t{nm, sizeof(nm) - 1};
        info->version = vise_str_view_t{ver, sizeof(ver) - 1};
        info->author = vise_str_view_t{au, sizeof(au) - 1};
    }
    crumbInit();
    uiWriteScript();
    appWriteScript();
    vise_status_t st = host->register_tick(host->ctx, onTick, nullptr, &g_tickHandle);
    if (st != VISE_OK) return st;
    CreateThread(nullptr, 0, hookThread, nullptr, 0, nullptr);
    hostLog("ViceNet " VN_VERSION ": loaded; starting ViceNet.exe from plugins\\ViceNet");
    return VISE_OK;
}

extern "C" __declspec(dllexport) void VISE_CALL vise_plugin_shutdown(const vise_host_api_v1* host) {
    g_running = false;
    g_crumb[0] = 0;  // (2.1.37) a clean exit: whatever native was last isn't the culprit of anything
    if (host && vise_handle_valid(g_tickHandle)) host->unregister_tick(host->ctx, g_tickHandle);
    pauseEntryUnregister(host);
    if (g_hookThread) PostThreadMessageW(g_hookThread, 0x0012 /* WM_QUIT */, 0, 0);
    closePipe();
}

extern "C" BOOL WINAPI DllMain(HMODULE module, DWORD reason, LPVOID) {
    if (reason == DLL_PROCESS_ATTACH) {
        g_module = module;
        DisableThreadLibraryCalls(module);
        DWORD n = GetModuleFileNameA(module, g_dir, sizeof(g_dir));
        while (n && g_dir[n - 1] != '\\') --n;
        g_dir[n] = 0;
    } else if (reason == DLL_PROCESS_DETACH) {
        g_crumb[0] = 0;  // (2.1.37) the game is closing normally (a crash never gets here)
    }
    return TRUE;
}

// Every SDK native call asks this first (nativecaller.h): natives switched off with NATOFF are skipped.
bool vnNativeOff(uint64_t id) { return nativeIsOff(id); }
