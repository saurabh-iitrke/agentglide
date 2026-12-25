#!/bin/sh
# Builds all that is published, into dist/: the program for each system, one npm
# package with all of them, and a Python package for each.
set -eu
cd "$(dirname "$0")/.."
version=$(sed -n 's/^const version = "\(.*\)"$/\1/p' main.go)
raw=https://raw.githubusercontent.com/saurabh-iitrke/agentglide/v$version

rm -rf dist
mkdir -p dist/npm/bin
echo "$version" > dist/version
# npm and PyPI show the README too, but not the pictures next to it.
sed "s|src=\"docs/|src=\"$raw/docs/|g" README.md > dist/README.md

for target in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
	os=${target%-*} arch=${target#*-}
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/$target/agentglide" .
	cp LICENSE README.md "dist/$target/"
	# Without what macOS notes about files, which tar on Linux warns about.
	tar -C "dist/$target" --no-xattrs --no-mac-metadata --uid 0 --gid 0 --uname root --gname root \
		-czf "dist/agentglide-$target.tar.gz" agentglide LICENSE README.md
	cp "dist/$target/agentglide" "dist/npm/bin/agentglide-$os-$(echo "$arch" | sed s/amd64/x64/)"
done

cp release/agentglide.js dist/npm/bin/
cp LICENSE dist/README.md dist/npm/
sed "s/\"version\": \".*\"/\"version\": \"$version\"/" release/package.json > dist/npm/package.json
(cd dist && npm pack --silent ./npm > /dev/null)
python3 release/wheels.py "$version"
(cd dist && shasum -a 256 *.tar.gz > checksums.txt)
