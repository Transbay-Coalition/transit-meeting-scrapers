#!/bin/sh
# Fail when one change touches scrapers/ or sources/ together with anything else.
#
# usage: scripts/check-segments.sh BASE_REF    compare HEAD with its merge base on BASE_REF
#        scripts/check-segments.sh -           read changed paths from stdin, one per line
#
# Exit status: 0 one segment only, 1 mixed, 2 usage or git error.
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
	echo "usage: $0 BASE_REF | -" >&2
	exit 2
fi

if [ "$1" = "-" ]; then
	paths=$(cat)
else
	# --no-renames lists both ends of a move, so moving a file across the
	# boundary counts as touching both sides.
	paths=$(git -c core.quotePath=false diff --name-only --no-renames "$1...HEAD" --) || exit 2
fi

contributed=""
core=""
unusual=""
newline='
'
old_ifs=$IFS
IFS=$newline
set -f # a path may hold * or ?; do not expand it
for path in $paths; do
	case $path in
	'"'*) unusual="$unusual  $path$newline" ;;
	scrapers/* | sources/*) contributed="$contributed  $path$newline" ;;
	*) core="$core  $path$newline" ;;
	esac
done
set +f
IFS=$old_ifs

# Git quotes a path that holds a control character, a quote or a backslash.
# Such a path cannot be assigned to a segment reliably.
if [ -n "$unusual" ]; then
	echo "Rename these paths to plain characters:" >&2
	printf '%s' "$unusual" >&2
	exit 1
fi

if [ -n "$contributed" ] && [ -n "$core" ]; then
	echo "This change mixes scrapers/ or sources/ with other paths. Split it into two pull requests." >&2
	echo "Under scrapers/ or sources/:" >&2
	printf '%s' "$contributed" >&2
	echo "Elsewhere:" >&2
	printf '%s' "$core" >&2
	exit 1
fi

echo "Segments OK."
