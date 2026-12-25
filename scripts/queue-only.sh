#!/bin/sh
# Decides whether a pull request may be merged without the owner. Usage:
#
#	queue-only.sh OWNER AUTHOR PUSHER < names of the changed files
#
# The owner may change anything. Anyone else may only fill days of the queue
# that have not begun, so that nobody but the owner can change the program or
# take away a game that people are watching.
set -eu
if [ "$2" = "$1" ] && [ "$3" = "$1" ]; then
	echo "The owner may change anything."
	exit
fi
today=$(date -u +%F)
bad=0
some=0
while IFS= read -r name || [ -n "$name" ]; do
	some=1
	day=$(printf '%s\n' "$name" | sed -nE 's,^games/queue/([0-9]{4}-[0-9]{2}-[0-9]{2})\.(sgf|toml)$,\1,p')
	if [ -z "$day" ]; then
		echo "$name is not a game in the queue. Only $1 can change it."
		bad=1
	elif [ "$(printf '%s\n%s\n' "$day" "$today" | sort | tail -n 1)" = "$today" ]; then
		echo "$name: that day has already begun."
		bad=1
	fi
done
[ $some = 1 ] || { echo "No files have changed."; bad=1; }
[ $bad = 0 ] && echo "Only days to come have changed."
exit $bad
