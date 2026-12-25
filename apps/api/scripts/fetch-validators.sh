#!/bin/sh
# Downloads the pinned e-invoice validators, checks each against its SHA-256,
# and puts them in .bin/validators. Run from apps/api. ADR 0021.
#
#   sh scripts/fetch-validators.sh
#
# They run in CI and by hand; nothing of them ships with the server. They need
# Java 11 or newer. On Windows, where the owner's machine has only Java 8, a
# portable Java comes along.
#
# The digests of Mustang, KoSIT, and Temurin are GitHub's per-asset SHA-256.
# veraPDF publishes a GPG signature; it was checked on 2026-12-26 against the
# key 13DD 102B 4DD6 9354 D12D E5A8 3184 8632 78B1 7FE7 before pinning.
set -eu
DIR=.bin/validators
mkdir -p "$DIR/dl"

# get SHA256 URL: downloads to $DIR/dl unless a file with that digest is there.
get() {
	file="$DIR/dl/${2##*/}"
	if ! echo "$1  $file" | sha256sum -c - >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$file" "$2"
		echo "$1  $file" | sha256sum -c -
	fi
}

GH=https://github.com
get 731ec37f62048202ca28b0d05c4e66ec96363acd547ae0c39fec1d979a83bb70 \
	$GH/ZUGFeRD/mustangproject/releases/download/core-2.27.0/Mustang-CLI-2.27.0.jar
get 799e64befca97d4080e03608c80b85dd5a5ecc5f4ae4f35d1116ec2855b9a7c9 \
	$GH/itplr-kosit/validator/releases/download/v1.6.3/validator-1.6.3-standalone.jar
get 2530cd107c414511c5d0462ec10f886910395abfca820db82e83d70bf01221a8 \
	$GH/itplr-kosit/validator-configuration-xrechnung/releases/download/v2026-08-31/xrechnung-3.0.2-validator-configuration-2026-08-31.zip
get 04415ef3f149526a3048b9889723e81320ddf013bd891bcc7f0f297f3eadcc23 \
	https://software.verapdf.org/rel/1.30/verapdf-greenfield-1.30.4-installer.zip

java=java
case "$(uname -s)" in
MINGW* | MSYS* | CYGWIN*)
	get 3260a1b9899f30ac80d737daafc053042c525249f52d066101fbf81d78d73f25 \
		$GH/adoptium/temurin25-binaries/releases/download/jdk-25.0.5.1%2B2/OpenJDK25U-jre_x64_windows_hotspot_25.0.5.1_2.zip
	java="$DIR/jre/jdk-25.0.5.1+2-jre/bin/java"
	[ -x "$java" ] || unzip -q "$DIR"/dl/OpenJDK25U-jre_*.zip -d "$DIR/jre"
	;;
esac

[ -f "$DIR/kosit/scenarios.xml" ] || unzip -q "$DIR"/dl/xrechnung-*.zip -d "$DIR/kosit"

# veraPDF comes only as an installer, which runs unattended with this file.
if [ ! -f "$DIR/verapdf/bin/cli-1.30.4.jar" ]; then
	unzip -q -o "$DIR"/dl/verapdf-*.zip -d "$DIR/verapdf-installer"
	target="$PWD/$DIR/verapdf"
	if command -v cygpath >/dev/null; then target=$(cygpath -w "$target"); fi
	cat >"$DIR/verapdf-installer/auto.xml" <<EOF
<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<AutomatedInstallation langpack="eng">
<com.izforge.izpack.panels.htmlhello.HTMLHelloPanel id="welcome"/>
<com.izforge.izpack.panels.target.TargetPanel id="install_dir"><installpath>$target</installpath></com.izforge.izpack.panels.target.TargetPanel>
<com.izforge.izpack.panels.packs.PacksPanel id="sdk_pack_select">
<pack index="0" name="veraPDF GUI" selected="true"/>
<pack index="1" name="veraPDF Batch files" selected="true"/>
</com.izforge.izpack.panels.packs.PacksPanel>
<com.izforge.izpack.panels.install.InstallPanel id="install"/>
<com.izforge.izpack.panels.finish.FinishPanel id="finish"/>
</AutomatedInstallation>
EOF
	"$java" -jar "$DIR/verapdf-installer/verapdf-greenfield-1.30.4/verapdf-izpack-installer-1.30.4.jar" "$DIR/verapdf-installer/auto.xml" >/dev/null
	rm -rf "$DIR/verapdf-installer"
fi
echo "fetch-validators: ready in $DIR"
