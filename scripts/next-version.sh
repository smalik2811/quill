#!/usr/bin/env bash
# Prints the version after CURRENT: next-version.sh 0.1.0 minor
set -euo pipefail

if ! [[ ${1:-} =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "invalid version: ${1:-}" >&2
  exit 1
fi
major=${BASH_REMATCH[1]} minor=${BASH_REMATCH[2]} patch=${BASH_REMATCH[3]}

case "${2:-}" in
  major) echo "$((major + 1)).0.0" ;;
  minor) echo "$major.$((minor + 1)).0" ;;
  patch) echo "$major.$minor.$((patch + 1))" ;;
  *) echo "usage: $0 <version> patch|minor|major" >&2; exit 2 ;;
esac
