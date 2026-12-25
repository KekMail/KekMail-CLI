#!/bin/sh
# Builds every release file into dist/. Usage: ./build.sh 1.2.3
set -eu
version="${1:?Usage: ./build.sh 1.2.3}"
rm -rf dist
mkdir dist
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
    os=${target%/*}
    arch=${target#*/}
    work="dist/work_${os}_${arch}"
    mkdir "$work"
    binary=kekmail
    [ "$os" = windows ] && binary=kekmail.exe
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$work/$binary" ./cmd/kekmail
    cp LICENSE README.md "$work/"
    if [ "$os" = windows ]; then
        (cd "$work" && zip -q "../kekmail_${os}_${arch}.zip" "$binary" LICENSE README.md)
    else
        tar -czf "dist/kekmail_${os}_${arch}.tar.gz" -C "$work" "$binary" LICENSE README.md
    fi
    rm -rf "$work"
done
cd dist
sha256sum kekmail_* > checksums.txt
