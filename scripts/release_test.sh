#!/bin/sh
# Exercise the release flow with local Git remotes and no GitHub credentials.
set -eu
cd "$(dirname "$0")/.."

fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
export RELEASE_TEST_STATE="$fixture"
export GIT_CONFIG_GLOBAL="$fixture/gitconfig"
export GIT_CONFIG_NOSYSTEM=1
export GIT_TERMINAL_PROMPT=0
export HOMEBREW_TAP_TOKEN=test-token

# Use real Git operations, but route the tap URL to a local bare repository.
git config --global user.name 'Release test'
git config --global user.email release-test@example.com
git config --global "url.file://$fixture/tap.git.insteadOf" https://github.com/radsadowski/homebrew-swarmr.git
git init --quiet --bare -b main "$fixture/tap.git"
git init --quiet --bare -b main "$fixture/source.git"

mkdir -p "$fixture/bin"
printf '%s\n' '#!/bin/sh' 'test "$*" = check' > "$fixture/bin/make"
cat > "$fixture/bin/curl" <<'EOF'
#!/bin/sh
set -eu
while [ "$1" != -o ]; do shift; done
case "$3" in
	https://github.com/radsadowski/swarmr/archive/refs/tags/v*.tar.gz) printf abc > "$2" ;;
	*) exit 2 ;;
esac
EOF
cat > "$fixture/bin/gh" <<'EOF'
#!/bin/sh
set -eu
[ "$1" = release ] && [ "$4" = --repo ] && [ "$5" = radsadowski/swarmr ] || exit 2
case "$2" in
	view) test -f "$RELEASE_TEST_STATE/release-$3" ;;
	create)
		test "$6" = --verify-tag && test "$7" = --generate-notes || exit 2
		if [ "${FAIL_CREATE:-0}" = 1 ]; then
			printf 'Simulated GitHub release failure\n' >&2
			exit 1
		fi
		set -C
		printf '%s\n' "$3" > "$RELEASE_TEST_STATE/release-$3"
		;;
	*) exit 2 ;;
esac
EOF
chmod +x "$fixture/bin/make" "$fixture/bin/curl" "$fixture/bin/gh"
export PATH="$fixture/bin:$PATH"

expect_failure() {
	message=$1
	shift
	if "$@" > "$fixture/output" 2>&1; then
		printf 'Expected failure from: %s\n' "$*" >&2
		exit 1
	fi
	grep -F "$message" "$fixture/output"
}

git clone --quiet "$fixture/source.git" "$fixture/source"
mkdir -p "$fixture/source/scripts" "$fixture/source/packaging/homebrew"
cp scripts/release.sh "$fixture/source/scripts/"
cp packaging/homebrew/swarmr.rb "$fixture/source/packaging/homebrew/"
cd "$fixture/source"
git add -- scripts/release.sh packaging/homebrew/swarmr.rb
git commit --quiet -m 'test: seed source repository'
git push --quiet origin main

git clone --quiet "$fixture/tap.git" "$fixture/tap"
git -C "$fixture/tap" commit --quiet --allow-empty -m 'test: seed tap repository'
git -C "$fixture/tap" push --quiet origin main

expect_failure 'expected a stable version' scripts/release.sh 1.02.3
expect_failure 'expected a stable version' scripts/release.sh '1.2.3
bad'
expect_failure 'usage:' scripts/release.sh 1.2.3 ''
expect_failure 'usage:' scripts/release.sh --publish-tag 1.2.3
scripts/release.sh 1.10.0 --dry-run
test -z "$(git ls-remote --tags origin)"
test -z "$(git tag --list)"

scripts/release.sh 1.10.0
expect_failure 'already exists' scripts/release.sh 1.10.0
test "$(git ls-remote --refs origin refs/tags/v1.10.0 | cut -f1)" = "$(git rev-parse refs/tags/v1.10.0)"
test ! -f "$fixture/release-v1.10.0"

# GitHub Actions checks out a tag with a detached HEAD.
git switch --quiet --detach v1.10.0
# Verify a rerun can finish a release after the tap push has already succeeded.
expect_failure 'Simulated GitHub release failure' env FAIL_CREATE=1 scripts/release.sh --publish-tag v1.10.0
tap_head=$(git --git-dir="$fixture/tap.git" rev-parse main)
git --git-dir="$fixture/tap.git" show main:Formula/swarmr.rb > "$fixture/formula"
grep -F 'https://github.com/radsadowski/swarmr/archive/refs/tags/v1.10.0.tar.gz' "$fixture/formula"
grep -F 'sha256 "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"' "$fixture/formula"
ruby -c "$fixture/formula"
test ! -f "$fixture/release-v1.10.0"
scripts/release.sh --publish-tag v1.10.0
scripts/release.sh --publish-tag v1.10.0
test "$tap_head" = "$(git --git-dir="$fixture/tap.git" rev-parse main)"
test -f "$fixture/release-v1.10.0"

git tag v1.9.99
expect_failure 'no longer matches origin' scripts/release.sh --publish-tag v1.9.99
git push --quiet origin refs/tags/v1.9.99
expect_failure 'refusing to replace Homebrew 1.10.0 with 1.9.99' scripts/release.sh --publish-tag v1.9.99

git switch --quiet -c not-main
git commit --quiet --allow-empty -m 'test: seed branch outside main'
expect_failure 'does not point to the checked-out commit' scripts/release.sh --publish-tag v1.10.0
git tag v2.0.0
git push --quiet origin refs/tags/v2.0.0
expect_failure 'is not on origin/main' scripts/release.sh --publish-tag v2.0.0
test "$tap_head" = "$(git --git-dir="$fixture/tap.git" rev-parse main)"
printf 'Release script tests passed.\n'
