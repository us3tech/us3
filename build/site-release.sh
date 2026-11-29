#!/usr/bin/env bash
# Fetches release.json of the release the website shows (design §9): the
# newest stable release, else the newest pre-release. Without any release
# nothing is written and the site shows "coming soon".
set -euo pipefail

repo=${1:?usage: site-release.sh <owner/repo> <outdir>}
outdir=${2:?usage: site-release.sh <owner/repo> <outdir>}

newest() {
  gh release list -R "$repo" --exclude-drafts --limit 1 --json tagName --jq '.[0].tagName // empty' "$@"
}

tag=$(newest --exclude-pre-releases)
[ -n "$tag" ] || tag=$(newest)
if [ -z "$tag" ]; then
  echo "site-release: no release yet" >&2
  exit 0
fi
mkdir -p "$outdir"
gh release download "$tag" -R "$repo" -p release.json -D "$outdir" --clobber ||
  echo "site-release: no release.json in $tag" >&2
