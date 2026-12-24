#!/bin/sh
# usage: trunkgun_test.sh [handover.h] ; builds in a temporary folder and runs
set -e
here=$(cd "$(dirname "$0")" && pwd); src=${1:-$here/../src/handover.h}; t=$(mktemp -d)
tr -d '\r' < "$src" | sed -n '/^constexpr uint64_t LENT_MS/,/^\/\/ PHAND /p' > "$t/trunkgun_cut.h"
grep -q lentTick "$t/trunkgun_cut.h"
cp "$here/trunkgun_test.cpp" "$t/"
cd "$t"
"${CXX:-clang++}" -std=c++17 -Wno-unused-value -D_CRT_SECURE_NO_WARNINGS -o trunkgun_test.exe trunkgun_test.cpp
./trunkgun_test.exe
