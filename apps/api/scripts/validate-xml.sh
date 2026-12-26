#!/bin/sh
# Checks the sample XML files with the KoSIT validator. Run from apps/api, after
# scripts/fetch-validators.sh and after the test wrote the samples. ADR 0020.
#
#   XML_SAMPLE_DIR="$PWD/.bin/xml-samples" go test ./internal/cii ./internal/worker -run TestWrite -count=1
#   sh scripts/validate-xml.sh .bin/xml-samples
#
# DIR/valid/*.xml          the validator must accept them: XRechnungen, files in
#                          the plain EN 16931 profile, and documents as the
#                          drain writes them
# DIR/invalid/RULE.*.xml   the validator must reject them, naming that rule
set -eu
SAMPLES=$1
BIN=.bin/validators
java=java
for j in "$BIN"/jre/*/bin/java.exe; do [ ! -x "$j" ] || java=$j; done
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT

# One start for all files. The exit code only counts the rejected ones, and
# some must be, so the report of each file decides.
"$java" -jar "$BIN/dl/validator-1.6.3-standalone.jar" -s "$BIN/kosit/scenarios.xml" -r "$BIN/kosit" \
	-o "$OUT" "$SAMPLES"/valid/*.xml "$SAMPLES"/invalid/*.xml >"$OUT/log" 2>&1 || true

status=0
fail() {
	echo "validate-xml: $1" >&2
	status=1
}
# report NAME: the validator's report, without which nothing was checked.
report() {
	[ -f "$OUT/$1-report.xml" ] || { cat "$OUT/log" >&2; echo "validate-xml: no report for $1" >&2; exit 1; }
	echo "$OUT/$1-report.xml"
}

good=0
for f in "$SAMPLES"/valid/*.xml; do
	name=$(basename "$f" .xml)
	r=$(report "$name")
	if grep -q '<rep:accept' "$r" && ! grep -q '<rep:reject' "$r"; then
		good=$((good + 1))
	else
		fail "$name.xml was rejected"
		grep -o '<rep:message[^>]*level="error"[^>]*>[^<]*' "$r" >&2 || true
	fi
done
bad=0
for f in "$SAMPLES"/invalid/*.xml; do
	name=$(basename "$f" .xml)
	rule=${name%%.*}
	r=$(report "$name")
	if ! grep -q '<rep:reject' "$r"; then
		fail "$name.xml was accepted"
	elif ! grep '<rep:message' "$r" | grep 'level="error"' | grep -q "\[$rule\]"; then
		fail "$name.xml was rejected for another reason"
		grep -o '<rep:message[^>]*level="error"[^>]*>[^<]*' "$r" >&2 || true
	else
		bad=$((bad + 1))
	fi
done
# Fewer means a test did not write them.
[ "$good" -ge 30 ] && [ "$bad" -ge 33 ] || fail "only $good accepted and $bad rejected as expected"
[ $status -eq 0 ] && echo "validate-xml: $good accepted, $bad rejected by the expected rule"
exit $status
