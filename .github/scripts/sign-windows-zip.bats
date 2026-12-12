#!/usr/bin/env bats

# Tests for .github/scripts/sign-windows-zip.sh.
# They sign with a throwaway self-signed certificate. No signing service
# and no timestamp server are used. Needs: go, java, keytool, openssl, zip.

setup() {
  SCRIPT="$(cd "$(dirname "$BATS_TEST_FILENAME")" && pwd)/sign-windows-zip.sh"
  WORK="$BATS_TEST_TMPDIR/work"
  mkdir -p "$WORK/src" "$WORK/stage"

  # A minimal, valid Windows executable.
  cat > "$WORK/src/main.go" <<'GO'
package main

func main() { println("hello") }
GO
  (cd "$WORK/src" && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOFLAGS=-mod=mod \
    go build -o "$WORK/stage/cronitor.exe" main.go)

  ZIP="$WORK/windows_amd64.zip"
  (cd "$WORK/stage" && zip -q "$ZIP" cronitor.exe)
  sha256sum "$ZIP" | cut -d ' ' -f 1 > "$ZIP.sha256"
  md5sum "$ZIP" | cut -d ' ' -f 1 > "$ZIP.md5"

  keytool -genkeypair -alias test -keyalg RSA -keysize 2048 -validity 2 \
    -dname "CN=Cronitor Signing Test" -ext EKU=codeSigning \
    -storetype PKCS12 -keystore "$WORK/test.p12" -storepass test-password >/dev/null 2>&1

  export SIGN_STORETYPE=PKCS12
  export SIGN_KEYSTORE="$WORK/test.p12"
  export SIGN_STOREPASS=test-password
  export SIGN_ALIAS=test
  unset SIGN_TSAURL
}

# Prints the subject of each certificate in the Authenticode signature of a
# PE32+ file. Prints nothing when the file has no signature.
signer_subjects() {
  local exe="$1" pe dir offset size
  pe=$(od -An -t u4 -j 60 -N 4 "$exe" | tr -d ' ')
  dir=$((pe + 24 + 112 + 4 * 8))
  offset=$(od -An -t u4 -j "$dir" -N 4 "$exe" | tr -d ' ')
  size=$(od -An -t u4 -j $((dir + 4)) -N 4 "$exe" | tr -d ' ')
  [ "$size" -gt 8 ] || return 0
  # Skip the 8-byte WIN_CERTIFICATE header in front of the PKCS#7 data.
  tail -c +$((offset + 9)) "$exe" | head -c $((size - 8)) \
    | openssl pkcs7 -inform DER -print_certs -noout 2>/dev/null
}

@test "fixture executable is unsigned before the script runs" {
  run signer_subjects "$WORK/stage/cronitor.exe"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "signs cronitor.exe inside the zip" {
  run "$SCRIPT" "$ZIP"
  echo "$output"
  [ "$status" -eq 0 ]

  mkdir "$WORK/out"
  unzip -q "$ZIP" -d "$WORK/out"
  [ "$(ls "$WORK/out")" = "cronitor.exe" ]

  run signer_subjects "$WORK/out/cronitor.exe"
  echo "$output"
  [[ "$output" == *"Cronitor Signing Test"* ]]
}

@test "rewrites the checksum files for the signed zip" {
  before="$(cat "$ZIP.sha256")"
  run "$SCRIPT" "$ZIP"
  [ "$status" -eq 0 ]

  [ "$(cat "$ZIP.sha256")" != "$before" ]
  [ "$(cat "$ZIP.sha256")" = "$(sha256sum "$ZIP" | cut -d ' ' -f 1)" ]
  [ "$(cat "$ZIP.md5")" = "$(md5sum "$ZIP" | cut -d ' ' -f 1)" ]
}

@test "does not pass the keystore password on the command line" {
  # Wrap java to record its arguments.
  mkdir "$WORK/bin"
  cat > "$WORK/bin/java" <<EOF
#!/usr/bin/env bash
printf '%s\n' "\$@" >> "$WORK/java-args.log"
exec "$(command -v java)" "\$@"
EOF
  chmod +x "$WORK/bin/java"

  PATH="$WORK/bin:$PATH" run "$SCRIPT" "$ZIP"
  [ "$status" -eq 0 ]
  ! grep -q "test-password" "$WORK/java-args.log"
}

@test "fails and keeps the zip unchanged when the signer rejects the request" {
  before="$(sha256sum "$ZIP" | cut -d ' ' -f 1)"
  SIGN_STOREPASS=wrong-password run "$SCRIPT" "$ZIP"
  [ "$status" -ne 0 ]

  [ "$(sha256sum "$ZIP" | cut -d ' ' -f 1)" = "$before" ]
  [ "$(cat "$ZIP.sha256")" = "$before" ]
}

@test "fails when a required setting is missing" {
  unset SIGN_ALIAS
  run "$SCRIPT" "$ZIP"
  [ "$status" -ne 0 ]
  [[ "$output" == *"SIGN_ALIAS"* ]]
}

@test "fails when the zip does not contain cronitor.exe" {
  echo "not an executable" > "$WORK/readme.txt"
  (cd "$WORK" && zip -q "$WORK/other.zip" readme.txt)
  run "$SCRIPT" "$WORK/other.zip"
  [ "$status" -ne 0 ]
  [[ "$output" == *"cronitor.exe"* ]]
}
