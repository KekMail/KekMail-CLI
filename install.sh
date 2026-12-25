#!/bin/sh
# Installs the latest kekmail for Linux or macOS. https://github.com/KekMail/KekMail-CLI
# KEKMAIL_INSTALL_DIR: where to put it (default ~/.local/bin).
set -eu

fail() {
    echo "kekmail: $1" >&2
    exit 1
}

# Everything is in a function, so a download of this script that breaks off runs nothing.
main() {
    url="${KEKMAIL_DOWNLOAD_URL:-https://github.com/KekMail/KekMail-CLI/releases/latest/download}"
    dir="${KEKMAIL_INSTALL_DIR:-$HOME/.local/bin}"

    case "$(uname -s)" in
        Linux) os=linux ;;
        Darwin) os=darwin ;;
        *) fail "this script is for Linux and macOS. Other downloads: https://github.com/KekMail/KekMail-CLI/releases" ;;
    esac
    case "$(uname -m)" in
        x86_64 | amd64) arch=amd64 ;;
        aarch64 | arm64) arch=arm64 ;;
        *) fail "there is no download for $(uname -m). Use: go install github.com/KekMail/KekMail-CLI/cmd/kekmail@latest" ;;
    esac
    file="kekmail_${os}_${arch}.tar.gz"

    temp=$(mktemp -d)
    trap 'rm -rf "$temp"' EXIT
    curl -fsSL -o "$temp/$file" "$url/$file" || fail "can't download $file"
    curl -fsSL -o "$temp/checksums.txt" "$url/checksums.txt" || fail "can't download the checksums"

    want=$(awk -v file="$file" '$2 == file { print $1 }' "$temp/checksums.txt")
    if command -v sha256sum >/dev/null 2>&1; then
        have=$(sha256sum "$temp/$file" | cut -d ' ' -f 1)
    else
        have=$(shasum -a 256 "$temp/$file" | cut -d ' ' -f 1)
    fi
    [ -n "$want" ] && [ "$want" = "$have" ] || fail "the checksum is wrong, so nothing was installed"

    tar -xzf "$temp/$file" -C "$temp" kekmail
    mkdir -p "$dir"
    # Copy next to it, then rename: this also works while an older kekmail is running.
    cp "$temp/kekmail" "$dir/.kekmail.new"
    chmod 755 "$dir/.kekmail.new"
    mv "$dir/.kekmail.new" "$dir/kekmail"
    echo "Installed $("$dir/kekmail" version) in $dir"
    case ":$PATH:" in
        *":$dir:"*) ;;
        *) echo "$dir is not in your PATH. Add it: export PATH=\"$dir:\$PATH\"" ;;
    esac
}

main
