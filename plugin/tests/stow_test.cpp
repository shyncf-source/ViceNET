// A long gun is put away with a gesture, the gun leaving the hands part of the way through, and the gesture is always let go.
// stow.h as it is, on a stand-in for the game.
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <type_traits>
struct Entity { int v = 0; bool valid() const { return v != 0; } bool operator==(const Entity& o) const { return v == o.v; } };
struct Vector3 { float x = 0, y = 0, z = 0; };
typedef uint64_t Any;
constexpr int TRUE = 1, FALSE = 0;
constexpr uint32_t W_UNARMED = 1, kVhsBuild = 1, LONG_GUN = 0xA, PISTOL = 0x99;
constexpr uint64_t N_SET_CUR_WEAPON = 1, N_SCRIPTED_ANIM = 2, N_STOP_ANIM = 3, N_REQ_DICT = 4, N_DICT_LOADED = 5, N_SHORT_GUN = 6, N_DUCKING = 7;
uint32_t joaat(const char* s) { uint32_t h = 0; for (; *s; ++s) { h += uint8_t(*s); h += h << 10; h ^= h >> 6; } h += h << 3; h ^= h >> 11; return h + (h << 15); }
uint64_t clk; uint64_t nowMs() { return clk; }
int getGameVersion() { return 1; }
bool noAnim; bool nativeOk(uint64_t n) { return !(noAnim && n == N_SCRIPTED_ANIM); }
void logLine(const char*) {}
struct Npc { uint32_t hand; float speed; bool fight, car, dead, ragdoll, duck, swim, item, me, loaded, playing; uint32_t mask; uint64_t gunAt, startAt, stopAt; int starts; bool stubborn; } npc;
struct AnimBlock { uint8_t b[0x200]; };
void animBlock(AnimBlock& a, uint32_t d, uint32_t c, bool, const Vector3&, float, float) { memset(a.b, 0, sizeof a.b); memcpy(a.b + 8, &d, 4); memcpy(a.b + 12, &c, 4); }
namespace vh {
template <class R, class... T> R invoke(uint64_t n, T... t) {
    Any a[8] = {}; int i = 0; auto put = [&](auto v) { if constexpr (std::is_arithmetic_v<decltype(v)>) a[i] = Any(v); ++i; }; (put(t), ...);
    if constexpr (std::is_same_v<R, bool>) return n == N_DICT_LOADED ? npc.loaded : n == N_DUCKING ? npc.duck : false;
    else {
        if (n == N_SET_CUR_WEAPON) { uint32_t h = uint32_t(a[1]) == W_UNARMED || uint32_t(a[1]) == joaat("weapon_unarmed") ? 0 : uint32_t(a[1]); if (!(npc.stubborn && !h)) { if (!h && npc.hand) npc.gunAt = clk; npc.hand = h; } }
        if (n == N_SCRIPTED_ANIM) { auto* k = reinterpret_cast<AnimBlock*>(a[1]); memcpy(&npc.mask, k->b + 0x1C, 4); npc.playing = true; npc.startAt = clk; ++npc.starts; }
        if (n == N_STOP_ANIM) { npc.playing = false; npc.stopAt = clk; }
        if (n == N_REQ_DICT) npc.loaded = true;
    }
}
}
namespace ENTITY { bool DOES_ENTITY_EXIST(Entity e) { return e.v; } float GET_ENTITY_SPEED(Entity) { return npc.speed; } }
namespace PED { bool IS_PED_DEAD_OR_DYING(Entity, int) { return npc.dead; } bool IS_PED_IN_ANY_VEHICLE(Entity, int, int, int) { return npc.car; } bool IS_PED_IN_COMBAT(Entity, Entity) { return npc.fight; }
bool IS_PED_RAGDOLL(Entity) { return npc.ragdoll; } bool IS_PED_SWIMMING(Entity) { return npc.swim; } bool IS_PED_CLIMBING(Entity) { return false; } }
namespace WEAPON { int IS_PED_ARMED(Entity, int) { return npc.hand ? 1 : 0; } }
bool isGun(uint32_t h) { return h && h != W_UNARMED; }
bool handShort(uint32_t h) { return h == PISTOL; }
uint32_t handGun(const Entity&) { return npc.hand; }
bool givenHeld(const Entity&) { return npc.item; }
bool pairing(const Entity&) { return npc.me; }
struct { int phase = 0; Entity giver, recv; } g_hand; struct { bool active = false; Entity giver, recv; } g_bag;
bool backHoldHolster(const Entity&, uint64_t) { return false; }
struct PutAway { Entity ped; uint64_t at; bool asked; } g_putAway[8];
#include "../src/stow.h"
const Entity P{1};
int bad;
void fresh(uint32_t hand = LONG_GUN) { clk += 60000; npc = Npc{}; npc.loaded = true; npc.hand = hand; noAnim = false; for (auto& j : g_putAway) j = PutAway{}; g_hand.phase = 0; g_bag.active = false; for (auto& s : g_stow) s = Stow{}; }
void run(uint64_t ms) { for (uint64_t e = clk + ms; clk < e; clk += 16) { putAwayTick(clk); stowTick(clk); } }
void check(const char* what, bool ok) { if (!ok) ++bad; printf("%s %s\n", ok ? "ok  " : "FAIL", what); }
bool near(uint64_t a, uint64_t b) { return a >= b && a <= b + 40; }
int main() {
    fresh(); putAway(P); uint64_t t = clk; run(5000);
    check("standing: the gun is away at 1.1 s, the gesture let go at 1.2 s", !npc.hand && near(npc.gunAt, t + 1100) && near(npc.stopAt, t + 1200) && !npc.playing && npc.starts == 1);
    check("  with the whole upper body", npc.mask == joaat("bonemask_upperonly"));
    fresh(); npc.speed = 2; putAway(P); run(5000); check("walking: the right arm only", !npc.hand && npc.mask == joaat("bonemask_armonly_r") && !npc.playing);
    fresh(PISTOL); putAway(P); t = clk; run(100); check("a pistol: at once, no gesture", !npc.hand && !npc.starts && near(npc.gunAt, t));
    auto atOnce = [&](const char* what) { putAway(P); uint64_t s = clk; run(100); check(what, !npc.hand && !npc.starts && near(npc.gunAt, s)); };
    fresh(); npc.duck = true; atOnce("crouched: at once");
    fresh(); npc.swim = true; atOnce("swimming: at once");
    fresh(); npc.item = true; atOnce("something else in the hands: at once");
    fresh(); npc.me = true; atOnce("in a two-person animation: at once");
    fresh(); g_hand.phase = 1; g_hand.recv = P; atOnce("in a hand-over: at once");
    fresh(); g_bag.active = true; g_bag.giver = P; atOnce("with the bag changing hands: at once");
    fresh(); putAway(P); run(500); g_hand.phase = 1; g_hand.recv = P; run(100); check("a hand-over begins: the gesture ends", !npc.playing);
    fresh(); noAnim = true; atOnce("not in this game version: at once");
    fresh(); npc.loaded = false; atOnce("the clip isn't loaded: at once"); check("  and it is asked for", npc.loaded);
    fresh(); putAway(P); run(500); npc.fight = true; run(3000); check("a fight begins: the gesture ends, the gun stays out", npc.hand && !npc.playing && npc.starts == 1);
    fresh(); putAway(P); run(500); npc.car = true; run(3000); check("into a car: the gesture ends", !npc.playing);
    fresh(); putAway(P); run(500); putAwayStop(P); check("out again: the gesture ends at once", !npc.playing); run(5000); check("  and the gun stays out", npc.hand == LONG_GUN && npc.starts == 1);
    fresh(); putAway(P); run(500); npc.dead = true; run(200); check("dead: the gesture ends", !npc.playing);
    printf(bad ? "%d failed\n" : "all passed\n", bad);
    return bad ? 1 : 0;
}
