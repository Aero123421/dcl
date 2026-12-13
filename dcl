#!/bin/sh
# POSIX launcher for the binaries in this release.
set -eu
case $(uname -s) in
  Darwin) platform=darwin ;;
  Linux) platform=linux ;;
  *) echo 'dcl requires macOS or Linux on this shell. On Windows run bin\windows-<arch>\dcl.exe directly.' >&2; exit 2 ;;
esac
case $(uname -m) in
  aarch64|arm64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *) echo 'dcl requires arm64 or x86_64.' >&2; exit 2 ;;
esac
root=$(CDPATH='' cd -P "$(dirname "$0")" && pwd)
exe=$root/bin/$platform-$arch/dcl
if [ ! -x "$exe" ]; then
  echo "Missing or non-executable binary: $exe" >&2
  exit 2
fi
exec "$exe" "$@"
