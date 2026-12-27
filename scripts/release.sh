#!/bin/sh
# swarmr release helper.
#
# Usage: scripts/release.sh <version> [--dry-run]
#
# What it does: verify the repository state, run the checks, tag vX.Y.Z,
# push the tag, hash the tag tarball, render the Homebrew formula, commit
# it to the tap, and create the GitHub release. --dry-run prints the
# remaining steps and changes nothing.
set -eu

cd "$(dirname "$0")/.."

TAP_REPO="https://github.com/radsadowski/homebrew-swarmr.git"
FORMULA_TEMPLATE="packaging/homebrew/swarmr.rb"

usage() {
	echo "usage: scripts/release.sh <version> [--dry-run]" >&2
	echo "  version    X.Y.Z, without a leading v (example: 0.2.0)" >&2
	echo "  --dry-run  print the steps without changing anything" >&2
}

CURRENT_STEP="startup"

step() {
	CURRENT_STEP="$1"
	echo "==> $1"
}

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
	usage
	exit 2
fi

VERSION="$1"
DRY_RUN=0
if [ "$#" -eq 2 ]; then
	if [ "$2" != "--dry-run" ]; then
		usage
		exit 2
	fi
	DRY_RUN=1
fi

case "$VERSION" in
v*)
	echo "error: write the version without the leading v: $VERSION" >&2
	exit 2
	;;
esac

if ! printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
	echo "error: version must look like X.Y.Z (example: 0.2.0), got: $VERSION" >&2
	exit 2
fi

TAG="v$VERSION"

TMP=""
on_exit() {
	status=$?
	[ -n "$TMP" ] && rm -rf "$TMP"
	if [ "$status" -ne 0 ]; then
		echo "error: release failed during: $CURRENT_STEP" >&2
	fi
	exit "$status"
}
trap on_exit EXIT

step "checking repository state"
git fetch --quiet origin
if [ -n "$(git status --porcelain)" ]; then
	echo "error: working tree is not clean" >&2
	exit 1
fi
BRANCH="$(git rev-parse --abbrev-ref HEAD)"
if [ "$BRANCH" != "main" ]; then
	echo "error: run this from main, not $BRANCH" >&2
	exit 1
fi
if [ "$(git rev-parse main)" != "$(git rev-parse origin/main)" ]; then
	echo "error: main and origin/main differ; pull or push first" >&2
	exit 1
fi
if git ls-remote --tags origin "refs/tags/$TAG" | grep -q .; then
	echo "error: tag $TAG already exists on origin" >&2
	exit 1
fi

step "running make check"
make check

if [ "$DRY_RUN" -eq 1 ]; then
	echo ""
	echo "dry run: nothing was changed. Would continue with:"
	echo "  1. git tag -a $TAG -m 'swarmr $TAG' && git push origin $TAG"
	echo "  2. download https://github.com/radsadowski/swarmr/archive/refs/tags/$TAG.tar.gz"
	echo "     and compute its sha256"
	echo "  3. render $FORMULA_TEMPLATE with $TAG and the sha256"
	echo "  4. commit Formula/swarmr.rb to $TAP_REPO and push"
	echo "  5. gh release create $TAG --generate-notes"
	exit 0
fi

step "tagging $TAG"
git tag -a "$TAG" -m "swarmr $TAG"
git push origin "$TAG"

step "hashing the $TAG tarball"
TMP="$(mktemp -d)"
TARBALL="$TMP/swarmr-$VERSION.tar.gz"
TARBALL_URL="https://github.com/radsadowski/swarmr/archive/refs/tags/$TAG.tar.gz"
attempts=0
until curl -fsSL -o "$TARBALL" "$TARBALL_URL"; do
	attempts=$((attempts + 1))
	if [ "$attempts" -ge 5 ]; then
		echo "error: could not download $TARBALL_URL" >&2
		exit 1
	fi
	echo "warning: download failed, retrying in 5s (attempt $attempts of 5)" >&2
	sleep 5
done
if command -v shasum >/dev/null 2>&1; then
	SHA256="$(shasum -a 256 "$TARBALL" | cut -d ' ' -f1)"
else
	SHA256="$(sha256sum "$TARBALL" | cut -d ' ' -f1)"
fi
echo "sha256: $SHA256"

step "updating the tap"
TAP="$TMP/homebrew-swarmr"
git clone --quiet "$TAP_REPO" "$TAP"
mkdir -p "$TAP/Formula"
sed -e "s/@VERSION@/$VERSION/g" -e "s/@SHA256@/$SHA256/g" "$FORMULA_TEMPLATE" \
	> "$TAP/Formula/swarmr.rb.tmp"
mv "$TAP/Formula/swarmr.rb.tmp" "$TAP/Formula/swarmr.rb"
git -C "$TAP" symbolic-ref HEAD refs/heads/main
git -C "$TAP" add Formula/swarmr.rb
git -C "$TAP" commit --quiet -m "swarmr $VERSION"
git -C "$TAP" push origin main

step "creating the GitHub release"
gh release create "$TAG" --generate-notes

echo ""
echo "released swarmr $VERSION"
