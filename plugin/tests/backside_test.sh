#!/bin/sh
# usage: backside_test.sh ; cuts the showing rule out of backgun.h, builds in a temporary folder and runs
set -e
here=$(cd "$(dirname "$0")" && pwd); t=$(mktemp -d)
tr -d '\r' < "$here/../src/backgun.h" | sed -n '/^struct Showing/,/^void strapTick/p' | sed '$d' > "$t/backshow_cut.h"
grep -q whatShows "$t/backshow_cut.h"
"${CXX:-clang++}" -std=c++17 -Wno-unused-value -D_CRT_SECURE_NO_WARNINGS -I"$t" -o "$t/backside_test.exe" "$here/backside_test.cpp"
"$t/backside_test.exe"
