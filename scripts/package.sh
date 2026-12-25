#!/bin/sh
# Builds every download into dist/. Usage: scripts/package.sh v1.1.0
set -eu
version=${1:?usage: scripts/package.sh VERSION}
cd "$(dirname "$0")/.."
rm -rf dist
mkdir dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

build() { # OS ARCH OUTPUT [extra linker flags]
	CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath \
		-ldflags "-s -w -X main.version=$version ${4-}" -o "$3" ./cmd/mainichigo
}

# The names match what "uname -m" says on each system, so that the install
# commands on the web site can use it.
pack() { # OS ARCH NAME
	dir=$work/$3
	mkdir "$dir"
	cp LICENSE NOTICE README.md "$dir"
	if [ "$1" = windows ]; then
		build "$1" "$2" "$dir/mainichigo.exe"
		build "$1" "$2" "$dir/mainichigow.exe" "-H windowsgui" # no console window
		if command -v zip > /dev/null; then
			(cd "$dir" && zip -q "$work/$3.zip" ./*)
		else
			bsdtar -a -cf "$work/$3.zip" -C "$dir" .
		fi
		mv "$work/$3.zip" dist/
	else
		build "$1" "$2" "$dir/mainichigo"
		tar czf "dist/$3.tar.gz" -C "$dir" mainichigo LICENSE NOTICE README.md
	fi
}

pack linux amd64 mainichigo-linux-x86_64
pack linux arm64 mainichigo-linux-aarch64
pack darwin arm64 mainichigo-macos-arm64
pack darwin amd64 mainichigo-macos-x86_64
pack windows amd64 mainichigo-windows-x86_64
pack windows arm64 mainichigo-windows-arm64
(cd dist && sha256sum ./* > "$work/SHA256SUMS" && mv "$work/SHA256SUMS" .)
ls -l dist
