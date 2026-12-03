#!/usr/bin/env bash
# Print "release=<tag>" for the latest tldr-pages release, for $GITHUB_OUTPUT.
# GitHub redirects .../releases/latest/download/<asset> to
# .../releases/download/<tag>/<asset>; the tag is validated before use.
set -euo pipefail

location="$(curl -fsSI https://github.com/tldr-pages/tldr/releases/latest/download/tldr.sha256sums \
  | tr -d '\r' | awk 'tolower($1) == "location:" { print $2; exit }')"
tag="$(sed -nE 's#^https://github\.com/tldr-pages/tldr/releases/download/([^/]+)/tldr\.sha256sums$#\1#p' <<<"$location")"
if [[ ! "$tag" =~ ^v[0-9]+(\.[0-9]+){0,2}$ ]]; then
  echo "unexpected tldr-pages release redirect: '$location'" >&2
  exit 1
fi
echo "release=$tag"
