#!/bin/sh
# Usage: scripts/release_help.sh <binary-or-.tar.gz>...
# A release binary's help must list the send, inbox and thread commands. A command counts as listed
# only on a line that starts with two spaces, the command and a space, so a mention in prose does
# not count. An archive is unpacked first. Exit: 0 all listed, 1 a command is missing, 2 help,
# grep or the unpacking failed, 64 no argument.
set -eu

test "$#" -gt 0 || { echo "usage: scripts/release_help.sh <binary-or-.tar.gz>..." >&2; exit 64; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

failed=0

# listed WORD FILE: succeeds when FILE has a line starting with two spaces, WORD and a space. No such
# line (grep exit 1) is a plain failure; grep failing (exit 2) stops the script with exit 2, so a
# failure never passes as not found.
listed() {
	rc=0
	grep -qE "^  $1 " "$2" || rc=$?
	if [ "$rc" -gt 1 ]; then
		echo "release_help: grep failed on $2" >&2
		exit 2
	fi
	return "$rc"
}

check() {
	rc=0
	"$1" help >"$tmp/help" || rc=$?
	if [ "$rc" -ne 0 ]; then
		echo "release_help: $2: help exited $rc" >&2
		exit 2
	fi
	missing=
	for cmd in send inbox thread; do
		if ! listed "$cmd" "$tmp/help"; then
			missing="$missing${missing:+, }$cmd"
		fi
	done
	if [ -n "$missing" ]; then
		echo "release_help: $2: help does not list: $missing" >&2
		failed=1
		return 0
	fi
	echo "release_help: $2 lists send, inbox and thread"
}

n=0
for f in "$@"; do
	case "$f" in
	*.tar.gz)
		n=$((n + 1))
		mkdir "$tmp/$n"
		tar -xzf "$f" -C "$tmp/$n" yo-human || { echo "release_help: $f: cannot unpack yo-human" >&2; exit 2; }
		check "$tmp/$n/yo-human" "$f"
		;;
	*)
		check "$f" "$f"
		;;
	esac
done
exit "$failed"
