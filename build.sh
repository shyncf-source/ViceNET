#!/bin/sh
# Builds ViceNet: the plugin (clang + lld-link, no Windows SDK), the companion (Go, cross-compiled),
# runs the tests and makes ViceNet-<version>-vise.zip.
set -e
cd "$(dirname "$0")"
VER=2.2.38
sh plugin/build.sh
cp companion/web/API.md docs/API.md   # docs/ACTIONS.md and docs/TRIGGERS.md are written by the Go tests (VN_DOCS)
(cd companion && VN_DOCS=../docs go test ./... && GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H=windowsgui -s -w" -o ../build/ViceNet.exe .)
(cd companion && go build -o ../build/vicenet-linux .)
python3 tests/integration.py build/vicenet-linux
D=build/ViceNet-$VER-vise
P="$D/bin/plugins"
rm -rf "$D" && mkdir -p "$P/ViceNet/gamedata" "$D/licenses"
cp plugin/build/ViceNet.asi "$P/"
cp build/ViceNet.exe package/locations.txt "$P/ViceNet/"
mkdir -p "$D/bin/scripts/lib" && cp plugin/scripts/vicenet_phone_screen.luau "$D/bin/scripts/lib/"
cp -r gamedata/runtime "$P/ViceNet/gamedata/"
mkdir -p "$P/ViceNet/voices" && cp -r package/voices/bundled "$P/ViceNet/voices/"
cp package/install.bat package/uninstall.bat package/INSTALL.txt package/install-whisper.bat package/install-whisper.ps1 companion/web/API.md "$D/"
cp package/licenses/* "$D/licenses/" && cp LICENSE "$D/licenses/ViceNet-LICENSE.txt"
sed -i "s/\r*$/\r/" "$D/install.bat" "$D/INSTALL.txt" "$D/install-whisper.bat" "$D/install-whisper.ps1"
(cd build && rm -f ViceNet-$VER-vise.zip && python3 -c "
import zipfile,os
with zipfile.ZipFile('ViceNet-$VER-vise.zip','w',zipfile.ZIP_DEFLATED) as z:
    for r,_,fs in os.walk('ViceNet-$VER-vise'):
        for f in fs: z.write(os.path.join(r,f))
")
echo "Built build/ViceNet-$VER-vise.zip"
