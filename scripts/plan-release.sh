#!/usr/bin/env bash
# Prints version=<next version> if merging commit GITHUB_SHA should publish a
# release, going by the label of its pull request. Prints nothing if not.
set -euo pipefail
here="$(dirname "$0")"

tags="$(git ls-remote --tags --refs origin 'refs/tags/v*')"
if grep -q "^$GITHUB_SHA" <<< "$tags"; then
  echo "::notice::this commit is already released" >&2
  exit 0
fi

# GitHub can take a moment to link a new commit to its pull request.
for wait in 0 5 15 30; do
  sleep "$wait"
  labels="$(gh api "repos/$GITHUB_REPOSITORY/commits/$GITHUB_SHA/pulls" \
    --jq ".[] | select(.merge_commit_sha == \"$GITHUB_SHA\") | .labels[].name")"
  [ -n "$labels" ] && break
done

bump="$(grep -xE 'patch|minor|major|no-release' <<< "$labels" || true)"
case "$bump" in
  patch | minor | major) ;;
  no-release) echo "::notice::labelled no-release" >&2; exit 0 ;;
  *) echo "::error::the pull request needs exactly one of patch, minor, major, no-release" >&2; exit 1 ;;
esac

latest="$(sed -nE 's|.*refs/tags/v([0-9]+\.[0-9]+\.[0-9]+)$|\1|p' <<< "$tags" | sort -V | tail -1)"
version="$("$here/next-version.sh" "${latest:-$(cat "$here/../internal/version/version.txt")}" "$bump")"
echo "version=$version"
