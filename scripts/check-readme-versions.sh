#!/bin/sh
# Fail if README.md's version claims have drifted from what this repo ships.
#
# Source of truth: openapi.json's info.version. Two checks:
#   1. The marker bullet under Versioning must name exactly the spec version.
#   2. Outside the `### History` section (where old version numbers are the
#      point), no busbar-shaped `1.x.y` token may disagree with the spec
#      version. Put `version-check: ignore` on a line to exempt it.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

if ! spec_version=$(jq -ers '
	select(length == 1) | .[0].info.version | strings | select(length > 0)
' "$root/openapi.json" 2>/dev/null); then
	echo "::error::cannot read info.version from openapi.json" >&2
	exit 1
fi

status=0
marker="- **Generated from:** busbar OpenAPI \`info.version\` \`$spec_version\`"
if ! awk -v marker="$marker" '
	function is_setext_paragraph(line) {
		return line !~ /^[[:space:]]*$/ &&
			line !~ /^    / &&
			line !~ /^\t/ &&
			line !~ /^ ? ? ?>/ &&
			line !~ /^ ? ? ?([-*+][[:space:]]|[0-9]+[.)][[:space:]])/ &&
			line !~ /^ ? ? ?(#{1,6}([[:space:]]|$))/ &&
			line !~ /^ ? ? ?(\*[[:space:]]*\*([[:space:]]*\*)+|_[[:space:]]*_([[:space:]]*_)+|-[[:space:]]*-([[:space:]]*-)+)[[:space:]]*$/
	}
	!comment && /^ ? ? ?(```+|~~~+)/ {
		match($0, /```+|~~~+/)
		char = substr($0, RSTART, 1)
		length_of_run = RLENGTH
		rest = substr($0, RSTART + RLENGTH)
		if (fence != "") {
			if (char == fence && length_of_run >= fence_length && rest ~ /^[ \t]*$/)
				fence = ""
			next
		}
		if (char == "~" || index(rest, "`") == 0) {
			fence = char
			fence_length = length_of_run
			prev_text = ""
			next
		}
	}
	fence != "" { next }
	{
		rest = $0
		visible = ""
		while (1) {
			if (comment) {
				end = index(rest, "-->")
				if (!end)
					break
				rest = substr(rest, end + 3)
				comment = 0
			}
			start = index(rest, "<!--")
			if (!start) {
				visible = visible rest
				break
			}
			visible = visible substr(rest, 1, start - 1)
			rest = substr(rest, start + 4)
			comment = 1
		}
		$0 = visible
		heading = $0
		sub(/^ ? ? ?/, "", heading)
		sub(/[[:space:]]+$/, "", heading)
		sub(/[[:space:]]+#+$/, "", heading)
		sub(/[[:space:]]+$/, "", heading)
		if (heading == "## Versioning") { versioning = 1; prev_text = ""; next }
		if (heading ~ /^(#|##)([[:space:]]|$)/ || heading == "### History") { versioning = 0; prev_text = ""; next }
		if (prev_text != "" && $0 ~ /^ ? ? ?(=+|-+)[[:space:]]*$/) {
			if (prev_text == "Versioning" && $0 ~ /^ ? ? ?-+[[:space:]]*$/) versioning = 1
			else versioning = 0
			prev_text = ""
			next
		}
		prev_text = is_setext_paragraph($0) ? heading : ""
	}
	versioning && index($0, marker) == 1 && substr($0, length(marker) + 1) ~ /^([[:space:],.;:()-]|—|$)/ { found = 1 }
	END { exit !found }
' "$root/README.md"; then
	echo "::error::spec version: README.md is missing the marker under Versioning before History: $marker" >&2
	status=1
fi

# Everything from `### History` to the next heading of level 1-3 may name older
# versions: that is what a history section is for.
awk -v spec="$spec_version" '
	function is_setext_paragraph(line) {
		return line !~ /^[[:space:]]*$/ &&
			line !~ /^    / &&
			line !~ /^\t/ &&
			line !~ /^ ? ? ?>/ &&
			line !~ /^ ? ? ?([-*+][[:space:]]|[0-9]+[.)][[:space:]])/ &&
			line !~ /^ ? ? ?(#{1,6}([[:space:]]|$))/ &&
			line !~ /^ ? ? ?(\*[[:space:]]*\*([[:space:]]*\*)+|_[[:space:]]*_([[:space:]]*_)+|-[[:space:]]*-([[:space:]]*-)+)[[:space:]]*$/
	}
	!comment && /^ ? ? ?(```+|~~~+)/ {
		match($0, /```+|~~~+/)
		char = substr($0, RSTART, 1)
		length_of_run = RLENGTH
		rest = substr($0, RSTART + RLENGTH)
		if (fence != "") {
			if (char == fence && length_of_run >= fence_length && rest ~ /^[ \t]*$/)
				fence = ""
			next
		}
		if (char == "~" || index(rest, "`") == 0) {
			fence = char
			fence_length = length_of_run
			prev_text = ""
			next
		}
	}
	fence == "" {
		rest = $0
		visible = ""
		while (1) {
			if (comment) {
				end = index(rest, "-->")
				if (!end)
					break
				rest = substr(rest, end + 3)
				comment = 0
			}
			start = index(rest, "<!--")
			if (!start) {
				visible = visible rest
				break
			}
			visible = visible substr(rest, 1, start - 1)
			rest = substr(rest, start + 4)
			comment = 1
		}
	}
	fence == "" {
		heading = visible
		sub(/^ ? ? ?/, "", heading)
		sub(/[[:space:]]+$/, "", heading)
		sub(/[[:space:]]+#+$/, "", heading)
		sub(/[[:space:]]+$/, "", heading)
		if (heading == "### History") { history = 1; prev_text = ""; next }
		if (heading ~ /^(#|##|###)([[:space:]]|$)/) { history = 0; prev_text = "" }
		else if (prev_text != "" && visible ~ /^ ? ? ?(=+|-+)[[:space:]]*$/) { history = 0; prev_text = ""; next }
		else { prev_text = is_setext_paragraph(visible) ? heading : "" }
	}
	history || index($0, "version-check: ignore") { next }
	{
		line = $0
		while (match(line, /(^|[^0-9A-Za-z_.])[vV]?1\.[0-9]+\.[0-9]+([^0-9A-Za-z_]|$)/)) {
			tok = substr(line, RSTART, RLENGTH)
			sub(/^[^0-9]*/, "", tok)
			sub(/[^0-9]*$/, "", tok)
			if (tok != spec) {
				printf "::error::README.md names busbar %s outside the History section, but this repo is generated from %s: %s\n", tok, spec, $0
				bad = 1
			}
			line = substr(line, RSTART + RLENGTH - 1)
		}
	}
	END { exit bad }
' "$root/README.md" >&2 || status=1

if [ "$status" -ne 0 ]; then
	exit 1
fi
echo "README version claims OK: busbar spec $spec_version"
