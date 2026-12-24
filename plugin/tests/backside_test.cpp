// The long gun drawn last ends up in the strap's place, with 1, 2 or 3 of them, and nobody loses a gun or its parts.
// backside.h as it is, on a stand-in for the game with the rules seen in it: a gun put away takes place 9 when
// that is free, else 10, else none. A gun without a place: run once with it taking a place that comes free, and once staying
// without (both were seen).
#include <cstdint>
#include <cstdio>
#include <set>
#include <map>
struct Entity { int v = 0; bool valid() const { return v != 0; } bool operator==(const Entity& o) const { return v == o.v; } };
constexpr int TRUE = 1, FALSE = 0;
constexpr uint32_t W_UNARMED = 1, kVhsBuild = 1;
constexpr uint64_t N_SET_CUR_WEAPON = 1, N_REMOVE_WEAPON_GUID = 2, N_SHORT_GUN = 3;
constexpr uint32_t A = 0xA, B = 0xB, C = 0xC, D = 0xD, PISTOL = 0x99;
const uint32_t kGameGuns[] = {A, B, C, D, PISTOL};
bool takesFree = true;
uint64_t clk; uint64_t nowMs() { return clk; }
int getGameVersion() { return 1; }
bool nativeOk(uint64_t) { return true; }
void logLine(const char*) {}
struct Npc { std::set<uint32_t> own; uint32_t hand = 0, p9 = 0, p10 = 0; std::map<uint32_t, int> parts; bool fight = false, car = false, no9 = false; } npc;  // no9: the game won't put a gun in the strap's place
struct Later { uint64_t at; bool give; uint32_t h; }; std::multimap<uint64_t, Later> later;
int draws, removed; bool refuseGive;
void place() { if (takesFree) for (uint32_t h : npc.own) if (h != PISTOL && h != npc.hand && h != npc.p9 && h != npc.p10) { if (!npc.p9 && !npc.no9) npc.p9 = h; else if (!npc.p10) npc.p10 = h; } }
void toHand(uint32_t h) {
    uint32_t was = npc.hand; if (h == W_UNARMED) h = 0; if (h && !npc.own.count(h)) return;
    if (npc.p9 == h) npc.p9 = 0; if (npc.p10 == h) npc.p10 = 0;
    npc.hand = h; if (h) ++draws;
    if (was && was != PISTOL) { if (!npc.p9 && !npc.no9) npc.p9 = was; else if (!npc.p10) npc.p10 = was; }
    place();
}
namespace PED {
bool IS_PED_IN_ANY_VEHICLE(Entity, int, int, int) { return npc.car; }
bool IS_PED_IN_COMBAT(Entity, Entity) { return npc.fight; }
bool IS_PED_DEAD_OR_DYING(Entity, int) { return false; }
}
namespace ENTITY { bool DOES_ENTITY_EXIST(Entity) { return true; } }
namespace WEAPON { bool IS_PED_ARMED(Entity, int) { return npc.hand != 0; } }
namespace vh { template <class T> T invoke(uint64_t, Entity, uint32_t h, int, int, int, int, int) { toHand(h); } }
struct { int phase = 0; } g_hand; struct { bool active = false; } g_bag; bool g_meDrawn = false;
bool pairing(Entity) { return false; }
bool isGun(uint32_t h) { return h > 1; }
bool handShort(uint32_t h) { return h == PISTOL; }
bool handOwns(Entity, uint32_t h) { return npc.own.count(h) != 0; }
uint32_t handGun(Entity) { return npc.hand; }
struct GivenGun { Entity ped; uint32_t hash = 0; } g_givenGun[16];
void rememberGun(Entity p, uint32_t h) { g_givenGun[0] = GivenGun{p, h}; }
struct PutAway { Entity ped; uint64_t at = 0; } g_putAway[8]; struct GiveJob { Entity p; bool active = false; } g_giveJobs[4];
void giveWeaponCmd(Entity, uint32_t h) { if (!refuseGive) later.insert({clk + 900, {clk + 900, true, h}}); }
namespace gunparts {
bool g_off = false; struct { int phase = 0; } g_take;
struct Guid { uint32_t h = 0; bool ok() const { return h != 0; } };
struct List { int v = 0; };
struct Job { Entity p; bool active = false; } g_jobs[6];
Guid gunId(Entity, uint32_t h) { return Guid{npc.own.count(h) ? h : 0}; }
bool readList(Entity, uint32_t h, List& l, Guid) { l.v = npc.parts[h]; return true; }
void removeGun(Entity, Guid g) { ++removed; later.insert({clk + 200, {clk + 200, false, g.h}}); }
void queueList(Entity, uint32_t h, List l) { npc.parts[h] = l.v; }
}
namespace backgun {
bool g_on = true, g_off = false;
struct Person { Entity ped; uint64_t leftAt = 0; uint32_t last = 0, worn = 0, recent[4] = {}, guns[4] = {}, back[2] = {}, atStrap = 0; } g_people[8];
#include "backshow_cut.h"
}
#include "../src/backside.h"
const Entity P{7};
int bad;
bool holster;
uint32_t seen; int left; uint64_t backSince;  // the gun people see on the back; times one was seen on the left, off the strap; since when it shows
void run(int ms) {
    for (int t = 0; t < ms; t += 20) {
        clk += 20;
        while (!later.empty() && later.begin()->first <= clk) {
            Later l = later.begin()->second; later.erase(later.begin());
            if (l.give) { npc.own.insert(l.h); npc.parts[l.h] = 0; }
            else { npc.own.erase(l.h); npc.parts.erase(l.h); if (npc.p9 == l.h) npc.p9 = 0; if (npc.p10 == l.h) npc.p10 = 0; }
            place();
        }
        if (holster && !backHoldHolster(P, clk)) { toHand(W_UNARMED); holster = false; }  // putAwayTick
        auto& s = backgun::g_people[0]; s.ped = P; s.back[0] = npc.p9; s.back[1] = npc.p10; s.atStrap = npc.p9;
        for (uint32_t h : s.back) if (h && h != s.guns[0] && h != s.guns[1] && h != s.guns[2] && h != s.guns[3]) { for (int i = 3; i > 0; --i) s.guns[i] = s.guns[i - 1]; s.guns[0] = h; }  // as pickGun
        backside::tick(clk);
        // as backgun::tick does
        bool longInHand = npc.hand && npc.hand != PISTOL;
        uint32_t pick = s.last && (s.last == npc.p9 || s.last == npc.p10) ? s.last : npc.p9 ? npc.p9 : npc.p10;
        backgun::Showing w = backgun::whatShows(s, !npc.car, longInHand, npc.hand, pick, clk);
        uint32_t was = seen;
        seen = w.show && w.only && (w.only == npc.p9 || w.only == npc.p10) ? w.only : 0;
        if (seen && seen == npc.p9 && !longInHand) s.worn = seen;
        if (seen && seen != npc.p9) ++left;
        if (seen && !was) backSince = clk;
    }
}
void fresh(std::initializer_list<uint32_t> guns) {
    npc = Npc{}; later.clear(); refuseGive = false; holster = false; g_meDrawn = false; g_givenGun[0] = GivenGun{}; backgun::g_people[0] = backgun::Person{};
    for (auto& w : backside::g_swaps) w = backside::Swap{};
    for (auto& w : backside::g_wrong) w = backside::Wrong{};
    for (uint32_t g : guns) { npc.own.insert(g); npc.parts[g] = int(g) * 100; if (g != PISTOL) { if (!npc.p9) npc.p9 = g; else if (!npc.p10) npc.p10 = g; } }
    draws = removed = 0;
}
void check(const char* what, uint32_t strap, size_t guns, int maxDraws = 99) {
    bool parts = true; for (uint32_t h : npc.own) parts &= npc.parts[h] == int(h) * 100;
    bool ok = npc.p9 == strap && npc.own.size() == guns && parts && draws <= maxDraws;
    if (!ok) ++bad;
    printf("%s %s: strap %x (wanted %x), %d guns of %d, parts %s, draws %d\n", ok ? "ok  " : "FAIL", what, npc.p9, strap, int(npc.own.size()), int(guns), parts ? "kept" : "LOST", draws);
}
void drawAndHolster(uint32_t h, bool byViceNet) { g_meDrawn = true; toHand(h); run(3000); g_meDrawn = false; if (byViceNet) holster = true; else toHand(W_UNARMED); run(15000); }
void sees(const char* what, uint32_t want) { bool ok = seen == want; if (!ok) ++bad; printf("%s %s: sees %X, wanted %X\n", ok ? "ok  " : "FAIL", what, seen, want); }
void newest(uint32_t g) { g_givenGun[0] = GivenGun{P, g}; }
// taken back by the player: drawn first, then it is his, and in his hands
void takeBack(uint32_t h) { g_hand.phase = 1; toHand(h); run(700); npc.own.erase(h); npc.parts.erase(h); npc.hand = 0; place(); g_meDrawn = true; g_hand.phase = 0; run(6000); }
void putAway() { holster = true; run(9000); }
int main() {
    clk = 100000;
  for (bool free : {true, false}) {
    takesFree = free; printf(free ? "-- a gun without a place takes a free one\n" : "-- a gun without a place stays without\n");
    fresh({A}); run(9000); check("one gun, left alone", A, 1, 0);
    fresh({A}); npc.p9 = 0; npc.p10 = A; run(9000); check("one gun on the wrong side", A, 1);
    fresh({A, B}); newest(B); run(15000); check("after loading: the newest given", B, 2);
    for (bool own : {true, false}) {
        const char* n = own ? "ViceNet puts it away" : "the game puts it away";
        fresh({A, B}); drawAndHolster(B, own); check(n, B, 2, own ? 1 : 2);
        drawAndHolster(A, own); check("  then the other one", A, 2);
        int r = removed; drawAndHolster(A, own); check("  the same one again", A, 2); if (removed != r) { ++bad; printf("FAIL   it moved guns for nothing\n"); }
        fresh({A, B, C}); drawAndHolster(C, own); check("  three guns, the third", C, 3);
        drawAndHolster(B, own); check("  then the second", B, 3);
        drawAndHolster(A, own); check("  then the first", A, 3);
        drawAndHolster(A, own); check("  the same one again (the third had taken the free place)", A, 3);
    }
    fresh({A, B, PISTOL}); drawAndHolster(B, true); drawAndHolster(PISTOL, true); check("a pistol in between changes nothing", B, 3);
    fresh({A, B}); g_meDrawn = true; toHand(B); run(2000); g_meDrawn = false; holster = true; run(300); npc.fight = true; run(8000); npc.fight = false; holster = false; toHand(W_UNARMED); run(20000); check("a fight starts in the middle", B, 2);
    fresh({A, B}); refuseGive = true; g_meDrawn = true; toHand(B); run(2000); g_meDrawn = false; holster = true; run(7000); refuseGive = false; run(9000); check("the game is slow to give it back: asked again", B, 2);
    fresh({A, B}); g_meDrawn = true; toHand(B); run(2000); if (removed) { ++bad; printf("FAIL guns moved while the player has one drawn\n"); }
    fresh({A, B}); npc.car = true; newest(B); run(9000); if (removed) { ++bad; printf("FAIL guns moved in a car\n"); }
    // guns taken back one after another, the player's hands full each time
    fresh({A, B, C, D}); newest(D); run(15000); drawAndHolster(B, true); drawAndHolster(C, true); drawAndHolster(D, true); check("four guns, the fourth", D, 4);
    takeBack(D); if (!free) { check("  taken back: the one before it, though the player has a gun out", C, 3); sees("  and it is seen", C); }  // free: another gun is on the strap, so it waits
    g_meDrawn = false; run(9000); check("  still so once the player's is away", C, 3);
    takeBack(C); check("  the next one taken back", B, 2); sees("  and it is seen", B);
    g_meDrawn = false; run(9000); check("  still so", B, 2);
    takeBack(B); check("  and the last but one", A, 1); sees("  and it is seen", A);
    fresh({A}); npc.p9 = npc.p10 = 0; newest(A); run(9000); check("theirs, but on neither place", A, 1);
    fresh({A}); npc.p9 = npc.p10 = 0; newest(A); npc.car = true; run(9000); if (draws) { ++bad; printf("FAIL drawn in a car\n"); }
    fresh({A, B}); newest(B); g_meDrawn = true; run(9000); if (removed || draws) { ++bad; printf("FAIL guns moved out of the inventory while the player has one drawn\n"); }
    fresh({A, B}); npc.p9 = 0; npc.p10 = B; newest(B); run(1700); g_meDrawn = true; toHand(B); run(6000); if (npc.hand != B) { ++bad; printf("FAIL the player drew, and theirs was put away\n"); }
    // the strap's gun taken back, the other one on the left: not seen until it is on the strap
    fresh({A, B}); newest(B); run(15000); drawAndHolster(B, true); check("two guns, the new one on the strap", B, 2);
    { left = 0; uint64_t t = clk + 700; takeBack(B); check("  taken back", A, 1); sees("  and it is seen", A);
      bool ok = !left && backSince - t <= 1800; if (!ok) ++bad; printf("%s   never on the left first, and seen after %d ms\n", ok ? "ok  " : "FAIL", int(backSince - t)); }
    left = 0; fresh({A}); npc.p9 = 0; npc.p10 = A; npc.no9 = true; run(5000); if (left) { ++bad; printf("FAIL   shown on the left at once\n"); }
    run(15000); sees("the game won't have it on the strap: shown where it is", A); left = 0;
    // what is seen on the back
    fresh({A}); run(2000); sees("one gun", A);
    npc.own.insert(B); npc.parts[B] = 1; toHand(B); run(3000); sees("handed a second one: the old one stays while the new is in the hands", A);
    putAway(); sees("  put away: the new one takes its place", B);
    toHand(B); run(3000); sees("  the strap's own gun drawn: nothing", 0);
    putAway(); sees("  and back", B);
    toHand(A); run(3000); sees("  the other one drawn: the strap's stays", B);
    putAway(); sees("  put away: they trade", A);
    toHand(PISTOL); run(500); npc.own.insert(PISTOL); toHand(PISTOL); run(3000); sees("  a pistol: the last long gun", A);
    toHand(W_UNARMED); npc.car = true; run(1000); sees("  in a car: nothing", 0);
    fresh({A, B, C}); run(3000); drawAndHolster(B, true); run(9000); sees("three guns", B);
    toHand(B); run(3000); sees("  drawn, and another moves into the free place: nothing", 0);
    putAway(); sees("  put away", B);
    toHand(C); run(3000); sees("  the third drawn: the strap's stays", B);
    putAway(); sees("  put away", C);
    if (left) { ++bad; printf("FAIL   seen on the left\n"); }
  }
    printf(bad ? "%d failed\n" : "all passed\n", bad);
    return bad;
}
