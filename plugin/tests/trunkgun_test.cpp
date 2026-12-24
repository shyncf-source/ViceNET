// A gun he gave them, taken out of his trunk: they get their own copy. Runs the real code between "constexpr uint64_t LENT_MS"
// and "// PHAND" of handover.h, cut out by trunkgun_test.sh, on a stand-in for the game.
#include <cstdint>
#include <cstdio>
#include <cstring>
struct Entity { int v = 0; bool valid() const { return v != 0; } bool operator==(const Entity& o) const { return v == o.v; } };
constexpr int TRUE = 1;
constexpr int NPC = 7, HIM = 1;
constexpr uint32_t GUN = 0xE685E32F;
// the game, as seen: his trunk is part of his inventory
bool theirs, onHim, inTrunk, alive = true;
int spare, copies;
uint64_t clk;
uint64_t nowMs() { return clk; }
void logLine(const char*) {}
template <size_t N> void scpy(char (&d)[N], const char* s, size_t) { strncpy(d, s, N - 1); d[N - 1] = 0; }
void appendHex(char*, size_t, uint32_t) {}
namespace PLAYER { Entity PLAYER_PED_ID() { return Entity{HIM}; } }
namespace ENTITY { bool DOES_ENTITY_EXIST(Entity) { return true; } }
namespace PED { bool IS_PED_DEAD_OR_DYING(Entity, int) { return !alive; } }
namespace gunparts {
bool g_off = false;
struct { int phase = 0; } g_take;
struct Guns { int n = 0; };
uint64_t inventoryOf(Entity) { return 1; }
void allGuns(uint64_t, uint32_t, Guns& g) { g.n = (onHim || inTrunk ? 1 : 0) + spare; }
}
struct { int phase = 0; } g_hand;
bool handOwns(const Entity& p, uint32_t) { return p.v == NPC ? theirs : onHim; }
void giveWeaponCmd(Entity, uint32_t) { ++copies; theirs = true; }
#include "trunkgun_cut.h"
int bad = 0;
void run(int ms) { for (int t = 0; t < ms; t += 50) { clk += 50; lentTick(clk); } }
void handed() { for (auto& l : g_lent) l = LentGun{}; copies = 0; spare = 0; alive = true; theirs = true; onHim = false; inTrunk = true; lentNote(Entity{NPC}, GUN, true); }
void check(const char* what, int want) { bool ok = copies == want; if (!ok) ++bad; printf("%s %s: %d copies, wanted %d\n", ok ? "ok  " : "FAIL", what, copies, want); }
int main() {
    clk = 100000;
    handed(); run(20000); onHim = true; inTrunk = false; theirs = false; run(8000); check("taken out of the trunk 20 s later", 1);
    handed(); run(20000); onHim = true; inTrunk = false; run(1000); theirs = false; run(8000); check("on him a second before theirs goes", 1);
    handed(); run(20000); theirs = false; run(1000); onHim = true; inTrunk = false; run(8000); check("theirs goes a second before it is on him", 1);
    handed(); run(20000); ++spare; theirs = false; run(8000); check("one more counted, none on him", 1);
    handed(); run(20000); theirs = false; run(20000); check("they dropped it", 0);
    handed(); run(20000); theirs = false; run(10000); onHim = true; inTrunk = false; run(8000); check("dropped, his own taken out 10 s later", 0);
    handed(); run(20000); lentNote(Entity{NPC}, GUN, false); theirs = false; onHim = true; inTrunk = false; run(8000); check("given back by hand", 0);
    handed(); run(20000); alive = false; theirs = false; onHim = true; inTrunk = false; run(8000); check("they died", 0);
    handed(); run(20000); onHim = true; run(20000); check("he has one on him, they keep theirs", 0);
    printf(bad ? "%d failed\n" : "all passed\n", bad);
    return bad;
}
