#!/bin/sh
# Fail if README.md's version claims have drifted from what this repo ships.
#
# Source of truth: openapi.json's info.version. Two checks:
#   1. The marker bullet in README.md must name exactly the spec version.
#   2. Outside the `### History` section (where old version numbers are the
#      point), no busbar-shaped `1.x.y` token may disagree with the spec
#      version. Put `version-check: ignore` on a line to exempt it.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

spec_version=$(awk '
	/^  "info": \{/ { in_info = 1; next }
	in_info && /^    "version": "/ {
		v = $0
		sub(/^    "version": "/, "", v)
		sub(/".*/, "", v)
		print v
		exit
	}
' "$root/openapi.json")
if [ -z "$spec_version" ]; then
	echo "::error::cannot read info.version from openapi.json" >&2
	exit 1
fi

status=0
marker="- **Generated from:** busbar OpenAPI \`info.version\` \`$spec_version\`"
if ! grep -qF -- "$marker" "$root/README.md"; then
	echo "::error::spec version: README.md is missing the exact line: $marker" >&2
	status=1
fi

# Everything from `### History` to the next heading of level 1-3 may name older
# versions: that is what a history section is for.
awk -v spec="$spec_version" '
	/^### History/ { history = 1; next }
	/^#{1,3} / { history = 0 }
	history || index($0, "version-check: ignore") { next }
	{
		line = $0
		while (match(line, /(^|[^0-9A-Za-z_.])1\.[0-9]+\.[0-9]+([^0-9A-Za-z_]|$)/)) {
			tok = substr(line, RSTART, RLENGTH)
			sub(/^[^0-9]*/, "", tok)
			sub(/[^0-9]*$/, "", tok)
			if (tok != spec) {
				printf "::error::README.md names busbar %s outside the History section, but this repo is generated from %s: %s\n", tok, spec, $0 > "/dev/stderr"
				bad = 1
			}
			line = substr(line, RSTART + RLENGTH - 1)
		}
	}
	END { exit bad }
' "$root/README.md" || status=1

if [ "$status" -ne 0 ]; then
	exit 1
fi
echo "README version claims OK: busbar spec $spec_version"
