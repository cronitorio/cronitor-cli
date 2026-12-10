#!/usr/bin/env bash
#
# Sign cronitor.exe inside a staged Windows release zip, in place, and
# rewrite the .sha256 and .md5 files next to the zip.
#
# Usage: sign-windows-zip.sh <path/to/windows_amd64.zip>
#
# Signing is done by Jsign, so the signing service is a configuration
# choice (Azure Trusted Signing, DigiCert ONE, SSL.com eSigner, a PKCS#12
# file, ...). Run `java -jar jsign.jar --help` for the supported values.
#
# Required environment:
#   SIGN_STORETYPE  Jsign --storetype, for example TRUSTEDSIGNING or PKCS12
#   SIGN_KEYSTORE   Jsign --keystore, for example eus.codesigning.azure.net
#   SIGN_STOREPASS  Keystore password or service access token
#   SIGN_ALIAS      Jsign --alias, for example <account>/<certificate profile>
# Optional environment:
#   SIGN_TSAURL     RFC 3161 timestamp server. Always set it for a release:
#                   without a timestamp the signature expires with the
#                   certificate.
#   JSIGN_JAR       Path to a Jsign jar. When unset, the pinned version is
#                   downloaded, verified and kept in the temp directory.

set -euo pipefail

JSIGN_VERSION=7.6
JSIGN_SHA256=6cf58aa080e7ff82656f320cff8d4a3bff30408df8766806dcba3740dd839fa5
JSIGN_URL="https://repo1.maven.org/maven2/net/jsign/jsign/$JSIGN_VERSION/jsign-$JSIGN_VERSION.jar"
EXE=cronitor.exe

fail() {
  echo "sign-windows-zip: $*" >&2
  exit 1
}

# Prints the size of the Authenticode signature of a PE file, 0 if unsigned.
signature_size() {
  local exe="$1" pe magic dirs
  pe=$(od -An -t u4 -j 60 -N 4 "$exe" | tr -d ' ')
  magic=$(od -An -t u2 -j $((pe + 24)) -N 2 "$exe" | tr -d ' ')
  case "$magic" in
    523) dirs=$((pe + 24 + 112)) ;; # PE32+
    267) dirs=$((pe + 24 + 96)) ;;  # PE32
    *) fail "$exe is not a Windows executable" ;;
  esac
  # Data directory 4 is the certificate table: 4-byte offset, 4-byte size.
  od -An -t u4 -j $((dirs + 4 * 8 + 4)) -N 4 "$exe" | tr -d ' '
}

[ "$#" -eq 1 ] || fail "usage: $0 <path/to/windows_amd64.zip>"
zip_path="$1"
[ -s "$zip_path" ] || fail "$zip_path does not exist or is empty"

for name in SIGN_STORETYPE SIGN_KEYSTORE SIGN_STOREPASS SIGN_ALIAS; do
  [ -n "${!name:-}" ] || fail "$name is not set"
done
export SIGN_STOREPASS

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

mkdir "$work/content"
unzip -q "$zip_path" -d "$work/content"
[ -f "$work/content/$EXE" ] || fail "$zip_path does not contain $EXE"
[ "$(signature_size "$work/content/$EXE")" -eq 0 ] || fail "$EXE is already signed"

jar="${JSIGN_JAR:-}"
if [ -z "$jar" ]; then
  # Keep one verified copy per machine. The checksum is tested on each run.
  jar="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/jsign-$JSIGN_VERSION.jar"
  if ! echo "$JSIGN_SHA256  $jar" | sha256sum --check --strict --status 2>/dev/null; then
    curl -fsSL --retry 3 -o "$work/jsign.jar" "$JSIGN_URL"
    echo "$JSIGN_SHA256  $work/jsign.jar" | sha256sum --check --strict --status \
      || fail "Jsign download does not match the pinned checksum"
    mv -f "$work/jsign.jar" "$jar"
  fi
fi

args=(
  --storetype "$SIGN_STORETYPE"
  --keystore "$SIGN_KEYSTORE"
  # Jsign reads the value from the environment. It never appears in argv.
  --storepass env:SIGN_STOREPASS
  --alias "$SIGN_ALIAS"
  --alg SHA-256
  --name "CronitorCLI"
  --url "https://cronitor.io"
)
if [ -n "${SIGN_TSAURL:-}" ]; then
  args+=(--tsaurl "$SIGN_TSAURL" --tsmode RFC3161 --tsretries 3)
else
  echo "sign-windows-zip: SIGN_TSAURL is not set, the signature has no timestamp" >&2
fi

java -jar "$jar" sign "${args[@]}" "$work/content/$EXE"

[ "$(signature_size "$work/content/$EXE")" -gt 0 ] || fail "$EXE has no signature after signing"

# Build the new zip beside the old one, then replace it in one step.
signed_zip="$work/signed.zip"
(cd "$work/content" && zip -q -X -r "$signed_zip" .)
mv -f "$signed_zip" "$zip_path"

sha256sum "$zip_path" | cut -d ' ' -f 1 > "$zip_path.sha256"
md5sum "$zip_path" | cut -d ' ' -f 1 > "$zip_path.md5"

echo "Signed $EXE in $zip_path (sha256 $(cat "$zip_path.sha256"))"
