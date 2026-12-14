#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(sed -n 's/^const cliVersion = "\([^"]*\)"/\1/p' author.go)
[[ -n "$version" && "${1:-v$version}" == "v$version" ]] || { echo "Tag/version mismatch" >&2; exit 1; }
root="dcl-$version"
mkdir -p dist
out="$PWD/dist"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
git archive --prefix="$root/" HEAD | tar -xf - -C "$stage"
cd "$stage/$root"
export CGO_ENABLED=0 GOPROXY=off
for os in darwin linux windows; do
  exe=dcl
  if [[ $os == windows ]]; then exe=dcl.exe; fi
  for arch in amd64 arm64; do
    echo "$os-$arch"
    GOOS=$os GOARCH=$arch go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o "$stage/$root/bin/$os-$arch/$exe" .
  done
done
cd "$stage/$root"
./dcl version
./dcl check --offline examples/after.txt >/dev/null
find . -type f ! -name SHA256SUMS | LC_ALL=C sort | python3 -c 'import hashlib, sys
for line in sys.stdin:
    path = line.rstrip("\n")
    print(hashlib.sha256(open(path, "rb").read()).hexdigest(), "", path)' > SHA256SUMS
cd ..
zip -qr "$root.zip" "$root"
shasum -a 256 "$root.zip" > "$root.zip.sha256"
mv "$root.zip" "$root.zip.sha256" "$out/"
