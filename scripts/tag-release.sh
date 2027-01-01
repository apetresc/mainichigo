#!/bin/sh
# Tags the current commit if releases/ has notes for a version that has no tag
# yet. Usage: scripts/tag-release.sh KEY_FILE
#
# The SSH key must be allowed to push tags. It also signs the tag.
set -eu
key=${1:?usage: scripts/tag-release.sh KEY_FILE}
cd "$(dirname "$0")/.."
tags=$(git ls-remote --tags --refs origin)
new=
for notes in releases/v*.md; do
	version=$(basename "$notes" .md)
	# Stay below v2. See .github/workflows/release.yml.
	if ! printf '%s\n' "$version" | grep -qE '^v1\.[0-9]+\.[0-9]+$'; then
		echo "$notes is not named after a version like v1.2.0."
		exit 1
	fi
	if printf '%s\n' "$tags" | cut -f 2 | grep -qxF "refs/tags/$version"; then
		continue
	fi
	new="$new $version"
done
# shellcheck disable=SC2086 # versions have no spaces
set -- $new
case $# in
0) echo "Every version in releases/ has its tag already." ;;
1)
	git -c gpg.format=ssh -c user.signingkey="$key" tag -s "$1" -m "Release $1"
	git push origin "refs/tags/$1"
	;;
*)
	echo "More than one version has no tag:$new"
	exit 1
	;;
esac
