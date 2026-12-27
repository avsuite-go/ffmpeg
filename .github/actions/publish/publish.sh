#!/usr/bin/env bash
# Replace the release "nightly" with new files.
#
# Usage: publish.sh DIRECTORY COMMIT NOTES
#
# Parameters:
#   DIRECTORY: the directory with the files.
#   COMMIT:    the commit that the files come from.
#   NOTES:     the first part of the release notes, in Markdown.
#
# Environment:
#   GH_TOKEN, GITHUB_REPOSITORY and GITHUB_SERVER_URL, as in GitHub Actions. The token needs the permission "contents: write".
set -euo pipefail

directory=$1
commit=$2
notes=$3
export GH_REPO=$GITHUB_REPOSITORY
url=$GITHUB_SERVER_URL/$GITHUB_REPOSITORY
draft=nightly-draft

(cd "$directory" && sha256sum -- * > "$RUNNER_TEMP/SHA256SUMS")
mv "$RUNNER_TEMP/SHA256SUMS" "$directory/"

previous=$(gh api "repos/$GITHUB_REPOSITORY/git/matching-refs/tags/nightly" \
  --jq '.[] | select(.ref == "refs/tags/nightly") | .object.sha')
{
  echo "$notes"
  echo
  echo "Built from [\`${commit:0:7}\`]($url/commit/$commit)."
  if test -n "$previous" && test "$previous" != "$commit"; then
    echo "[Changes since the last nightly release]($url/compare/$previous...$commit)."
  fi
} > "$RUNNER_TEMP/notes.md"

# Upload all files to a draft first. Thus a failed upload does not change the current release.
# A draft from a failed run can be there.
gh release delete "$draft" --yes 2> /dev/null || true
gh release create "$draft" "$directory"/* --draft --prerelease --target "$commit" \
  --title "Nightly $(date -u +%Y-%m-%d)" --notes-file "$RUNNER_TEMP/notes.md"

# The tag of a release cannot move, so remove the old release and its tag.
if gh release view nightly > /dev/null 2>&1; then
  gh release delete nightly --yes
fi
if test -n "$previous"; then
  gh api -X DELETE "repos/$GITHUB_REPOSITORY/git/refs/tags/nightly"
fi
gh release edit "$draft" --tag nightly --target "$commit" --draft=false --prerelease
echo "Published [the nightly release]($url/releases/tag/nightly)." >> "$GITHUB_STEP_SUMMARY"
