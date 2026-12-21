#!/usr/bin/env bash
# Writes the published manifest of the $RELEASE_TAG release to current.json.
# Only a release that doesn't exist yet (or has no manifest yet) counts as an
# empty catalog: any other failure stops the job, since publishing on top of an
# empty catalog would drop every PHP build this run didn't rebuild.
set -euo pipefail

if assets=$(gh release view "$RELEASE_TAG" -R "$GITHUB_REPOSITORY" --json assets -q '.assets[].name' 2>gh-error.txt); then
  if grep -qxF manifest.json <<<"$assets"; then
    gh release download "$RELEASE_TAG" -R "$GITHUB_REPOSITORY" -p manifest.json -O current.json --clobber ||
      { echo "::error::could not download manifest.json from the $RELEASE_TAG release"; exit 1; }
    jq -e '.php | type == "array"' current.json >/dev/null ||
      { echo "::error::manifest.json of the $RELEASE_TAG release is not a valid catalog"; exit 1; }
  else
    echo '{"php":[]}' > current.json
  fi
elif grep -q "release not found" gh-error.txt; then
  echo '{"php":[]}' > current.json
else
  cat gh-error.txt >&2
  echo "::error::could not read the $RELEASE_TAG release"
  exit 1
fi
rm -f gh-error.txt
