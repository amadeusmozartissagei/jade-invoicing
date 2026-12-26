#!/bin/sh
# Checks the sample PDFs with the real validators. Run from apps/api, after
# scripts/fetch-validators.sh and after the tests wrote the samples. ADR 0021.
#
#   mkdir -p .bin/samples
#   PDF_SAMPLE_DIR="$PWD/.bin/samples" go test ./internal/invoicepdf ./internal/worker -run TestWrite -count=1
#   sh scripts/validate-pdfs.sh .bin/samples
#
# DIR/*.pdf           plain PDFs: veraPDF must accept them as PDF/A-3b
# DIR/zugferd/*.pdf   veraPDF, Mustang, and KoSIT must accept them
# DIR/invalid/*.pdf   one per validator that it must reject
set -eu
SAMPLES=$1
BIN=.bin/validators
java=java
for j in "$BIN"/jre/*/bin/java.exe; do [ ! -x "$j" ] || java=$j; done
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT

fail() {
	echo "validate-pdfs: $1" >&2
	[ $# -lt 2 ] || cat "$2" >&2
	exit 1
}

# veraPDF prints one line per file. It exits 1 as soon as one file fails, and
# one must, so the lines decide.
verapdf() {
	"$java" -jar "$BIN/verapdf/bin/cli-1.30.4.jar" --flavour 3b --format text \
		"$SAMPLES"/*.pdf "$SAMPLES"/zugferd/*.pdf "$SAMPLES/invalid/no-extension-schema.pdf" >"$OUT/verapdf" 2>&1 || true
	want=$(ls "$SAMPLES"/*.pdf "$SAMPLES"/zugferd/*.pdf | wc -l)
	# Seven plain samples and seven ZUGFeRD files: fewer means a test did not write.
	[ "$want" -ge 14 ] || fail "only $want sample PDFs"
	[ "$(grep -c '^PASS' "$OUT/verapdf")" -eq "$want" ] || fail "veraPDF did not accept all $want PDFs" "$OUT/verapdf"
	grep -q '^FAIL .*no-extension-schema.pdf' "$OUT/verapdf" || fail "veraPDF accepted no-extension-schema.pdf" "$OUT/verapdf"
	echo "veraPDF: $want accepted, no-extension-schema.pdf rejected"
}

# Mustang 2.27.0 exits 0 and ends with "valid" even when only the PDF part is
# invalid. Its report has three summaries (PDF, XML, both), and all count.
mustang() {
	"$java" -jar "$BIN/dl/Mustang-CLI-2.27.0.jar" --disable-file-logging --no-notices --action validate --source "$1" >"$2" 2>"$2.log" || true
	[ "$(grep -c '<summary status="valid"/>' "$2")" -eq 3 ] && ! grep -q '<summary status="invalid"/>' "$2"
}

# KoSIT gets the XML as Mustang extracts it from the PDF.
kosit() {
	"$java" -jar "$BIN/dl/Mustang-CLI-2.27.0.jar" --disable-file-logging --action extract --source "$1" --out "$2.xml" >"$2" 2>&1
	"$java" -jar "$BIN/dl/validator-1.6.3-standalone.jar" -s "$BIN/kosit/scenarios.xml" -r "$BIN/kosit" -o "$OUT" "$2.xml" >"$2" 2>&1
}

zugferd() {
	name=$(basename "$1" .pdf)
	mustang "$1" "$OUT/mustang-$name" || fail "Mustang rejected $1" "$OUT/mustang-$name"
	kosit "$1" "$OUT/kosit-$name" || fail "KoSIT rejected the XML in $1" "$OUT/kosit-$name"
	echo "Mustang and KoSIT: $name.pdf accepted"
}

rejects() {
	bad="$SAMPLES/invalid/no-zugferd-metadata.pdf"
	! mustang "$bad" "$OUT/mustang-bad" || fail "Mustang accepted $bad"
	grep -q 'ConformanceLevel not found' "$OUT/mustang-bad" || fail "Mustang rejected $bad for another reason" "$OUT/mustang-bad"
	bad="$SAMPLES/invalid/wrong-total.pdf"
	! kosit "$bad" "$OUT/kosit-bad" || fail "KoSIT accepted the XML in $bad"
	grep -q 'BR-CO-15' "$OUT/kosit-bad" || fail "KoSIT rejected $bad for another reason" "$OUT/kosit-bad"
	echo "Mustang: no-zugferd-metadata.pdf rejected; KoSIT: wrong-total.pdf rejected"
}

# Each check starts Java several times, so they run side by side.
verapdf &
jobs=$!
rejects &
jobs="$jobs $!"
for f in "$SAMPLES"/zugferd/*.pdf; do
	zugferd "$f" &
	jobs="$jobs $!"
done
status=0
for j in $jobs; do wait "$j" || status=1; done
[ $status -eq 0 ] && echo "validate-pdfs: ok"
exit $status
