#!/usr/bin/env bash
# Writes Casks/turbine.rb and Casks/pmpwrk.rb for the release the website
# shows: the newest stable release, else the newest pre-release. Without any
# release nothing changes. Runs in the tap repository; needs gh and jq.
set -euo pipefail

dir=${1:?usage: bump.sh <tap-dir>}
repo=us3tech/us3
here=$(cd "$(dirname "$0")" && pwd)

newest() {
  gh release list -R "$repo" --exclude-drafts --limit 1 --json tagName --jq '.[0].tagName // empty' "$@"
}

tag=$(newest --exclude-pre-releases)
[ -n "$tag" ] || tag=$(newest)
if [ -z "$tag" ]; then
  echo "bump: no release yet" >&2
  exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
gh release download "$tag" -R "$repo" -p release.json -D "$tmp" --clobber

version=$(jq -er '.version' "$tmp/release.json")
# Compute everything first so a failure leaves the tree untouched.
for tool in turbine pmpwrk; do
  sum=$(jq -er --arg t "$tool" \
    '.files[] | select(.product==$t and .platform=="macos" and .arch=="arm64" and .kind=="dmg") | .sha256' \
    "$tmp/release.json")
  sed -e "s/@VERSION@/$version/" -e "s/@SHA256@/$sum/" "$here/$tool.rb.tmpl" >"$tmp/$tool.rb"
done
mkdir -p "$dir/Casks"
cp "$tmp/turbine.rb" "$tmp/pmpwrk.rb" "$dir/Casks/"
