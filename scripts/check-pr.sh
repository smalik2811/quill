#!/usr/bin/env bash
# Checks a pull request's TITLE, BODY and LABELS (one per line).
set -euo pipefail

types='feat|fix|docs|test|refactor|perf|build|ci|chore'
releases='patch|minor|major|no-release'
failed=0
problem() { echo "::error::$1"; failed=1; }

if ! [[ $TITLE =~ ^($types)(\([a-z0-9-]+\))?!?:\ .{8,}$ ]]; then
  problem "Title: start with one of ${types//|/, }, then a colon and a short summary, such as 'fix: scroll in the right direction'."
fi

# Only what the author wrote counts, not the template's headings and comments.
written="$(perl -0pe 's/<!--.*?-->//gs; s/^#.*$//gm; s/\s+/ /g; s/^ | $//g' <<< "$BODY")"
if ((${#written} < 30)); then
  problem "Description: say what this changes and why, in at least 30 characters."
fi

count="$(grep -cxE "$releases" <<< "$LABELS" || true)"
if ((count != 1)); then
  problem "Label: add exactly one of ${releases//|/, }, for the release that merging creates. It has $count."
fi

exit "$failed"
