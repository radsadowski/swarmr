#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

TAP_REPO=https://github.com/radsadowski/homebrew-swarmr.git
ARCHIVE_BASE=https://github.com/radsadowski/swarmr/archive/refs/tags
FORMULA=Formula/swarmr.rb
TEMPLATE=packaging/homebrew/swarmr.rb

fail() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

usage() {
	printf '%s\n' 'usage: scripts/release.sh X.Y.Z [--dry-run]' \
		'       scripts/release.sh --publish-tag vX.Y.Z' >&2
	exit 2
}

valid_version() {
	case "$1" in
		''|*[!0123456789.]*) return 1 ;;
	esac
	printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
}

check_version() {
	valid_version "$1" || { printf 'error: expected a stable version, got %s\n' "$1" >&2; usage; }
}

start_release() {
	case "$#" in
		1) ;;
		2) [ "$2" = --dry-run ] || usage ;;
		*) usage ;;
	esac
	check_version "$1"
	tag=v$1
	[ -z "$(git status --porcelain)" ] || fail 'working tree is not clean'
	[ "$(git symbolic-ref --quiet --short HEAD)" = main ] || fail 'run this from main'
	git fetch --quiet origin
	[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || fail 'main and origin/main differ'
	remote_tag=$(git ls-remote --refs origin "refs/tags/$tag")
	if git show-ref --verify --quiet "refs/tags/$tag" || [ -n "$remote_tag" ]; then
		fail "tag $tag already exists"
	fi

	make check
	if [ "$#" -eq 2 ]; then
		printf 'Dry run: would push %s to origin to start the GitHub Actions release.\n' "$tag"
		return
	fi
	git tag -a "$tag" -m "swarmr $tag"
	git push origin "refs/tags/$tag"
}

is_newer() {
	# Compare decimal components without converting them to floating point.
	LC_ALL=C awk -v current="$1" -v requested="$2" 'BEGIN {
		split(current, a, "."); split(requested, b, ".")
		for (i = 1; i <= 3; i++) {
			if (length(a[i]) != length(b[i])) exit !(length(a[i]) > length(b[i]))
			if (("x" a[i]) != ("x" b[i])) exit !(("x" a[i]) > ("x" b[i]))
		}
		exit 1
	}'
}

tap_push() {
	# Git expands the token inside its credential helper, not on the command line.
	# shellcheck disable=SC2016
	HOMEBREW_TAP_TOKEN=$tap_token git -C "$tap" \
		-c credential.helper= \
		-c 'credential.helper=!f() { if [ "$1" = get ]; then printf "username=x-access-token\npassword=%s\n" "$HOMEBREW_TAP_TOKEN"; fi; }; f' \
		push origin HEAD:refs/heads/main
}

publish_tag() {
	[ "$#" -eq 2 ] || usage
	tag=$2
	version=${tag#v}
	[ "$tag" = "v$version" ] || usage
	check_version "$version"

	tag_commit=$(git rev-parse --verify "refs/tags/$tag^{commit}")
	[ "$tag_commit" = "$(git rev-parse HEAD)" ] || fail "$tag does not point to the checked-out commit"
	git merge-base --is-ancestor "$tag_commit" origin/main || fail "$tag is not on origin/main"
	remote_tag=$(git ls-remote --refs origin "refs/tags/$tag")
	[ "$remote_tag" = "$(printf '%s\trefs/tags/%s' "$(git rev-parse "refs/tags/$tag")" "$tag")" ] ||
		fail "$tag no longer matches origin"

	tap_token=${HOMEBREW_TAP_TOKEN:?Set HOMEBREW_TAP_TOKEN to a write token for the Homebrew tap}
	unset HOMEBREW_TAP_TOKEN
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	tap=$tmp/homebrew-swarmr
	git clone --quiet --branch main --single-branch "$TAP_REPO" "$tap"
	if [ -f "$tap/$FORMULA" ]; then
		current=$(sed -n 's|^  url "https://github\.com/radsadowski/swarmr/archive/refs/tags/v\([0-9.]*\)\.tar\.gz"$|\1|p' "$tap/$FORMULA")
		valid_version "$current" || fail 'cannot read the existing tap version'
		if is_newer "$current" "$version"; then
			fail "refusing to replace Homebrew $current with $version"
		fi
	fi

	archive=$tmp/swarmr.tar.gz
	curl -fsSL --retry 4 --retry-all-errors --max-time 60 -o "$archive" "$ARCHIVE_BASE/$tag.tar.gz"
	if command -v shasum >/dev/null 2>&1; then
		checksum=$(shasum -a 256 "$archive")
	else
		checksum=$(sha256sum "$archive")
	fi
	sha256=${checksum%% *}
	mkdir -p "$tap/Formula"
	sed -e "s/@VERSION@/$version/g" -e "s/@SHA256@/$sha256/g" "$TEMPLATE" > "$tap/$FORMULA"
	git -C "$tap" add -- "$FORMULA"
	if ! git -C "$tap" diff --cached --quiet; then
		git -C "$tap" -c user.name='github-actions[bot]' \
			-c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
			commit --quiet -m "chore: release swarmr $tag"
		tap_push
	fi

	if ! gh release view "$tag" --repo radsadowski/swarmr >/dev/null 2>&1; then
		gh release create "$tag" --repo radsadowski/swarmr --verify-tag --generate-notes
	fi
	printf 'Published swarmr %s to GitHub and Homebrew.\n' "$version"
}

case "${1:-}" in
	--publish-tag) publish_tag "$@" ;;
	'') usage ;;
	*) start_release "$@" ;;
esac
