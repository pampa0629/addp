#!/bin/sh
# Prime the Linux converter's vcpkg download cache before the long Cargo build.
set -eu
cd "${VCPKG_ROOT:?}/downloads"
file=freetype-freetype-VER-2-13-3.tar.gz
# microsoft/vcpkg@84bab45d4 ports/freetype/portfile.cmake
sha=fccfaa15eb79a105981bf634df34ac9ddf1c53550ec0b334903a1b21f9f8bf5eb2b3f9476e554afa112a0fca58ec85ab212d674dfd853670efec876bacbe8a53
verify() {
    printf '%s  %s\n' "$sha" "$1" | sha512sum -c -
}
if [ -f "$file" ]; then
    verify "$file"
    exit 0
fi

tmp=$(mktemp "$file.XXXXXX")
trap 'rm -f "$tmp"' EXIT
fetch() {
    curl -sSL --proto '=https' --proto-redir '=https' --max-time 90 -o "$tmp" -w '%{http_code}' "$1"
}
base=https://gitlab.freedesktop.org
status=$(fetch "$base/freetype/freetype/-/archive/VER-2-13-3/freetype-VER-2-13-3.tar.gz")
case "$status" in
    403|404)
        echo "FreeType archive HTTP $status, checking the same tag via the project API" >&2
        status=$(fetch "$base/api/v4/projects/freetype%2Ffreetype/repository/archive.tar.gz?sha=VER-2-13-3")
        ;;
esac
if [ "$status" != 200 ]; then
    echo "FreeType archive HTTP $status" >&2
    exit 1
fi
verify "$tmp"
mv "$tmp" "$file"
