#!/bin/sh
set -eu

print_plan() {
  printf '%s\n' \
    '01 validate version, architecture, source date, and signing mode' \
    '02 build release-mode codock and codock-host-helper binaries' \
    '03 assemble /Applications/Codock.app, its license, and /usr/local/bin/codock' \
    '04 assemble /Library/PrivilegedHelperTools/com.codock.host-helper' \
    '05 assemble /Library/LaunchDaemons/com.codock.host-helper.plist' \
    '06 prepare /Library/Application Support/Codock for enrollment receipts' \
    '07 include package lifecycle and payload removal scripts' \
    '08 sign the app, helper, and installer or require explicit --unsigned' \
    '09 build the architecture-specific macOS product package' \
    '10 notarize and staple signed installers' \
    '11 verify package metadata and signatures' \
    '12 write a SHA-256 checksum'
}

fail() {
  printf 'codock macOS package builder: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'Usage: build-release-macos.sh --version <X.Y.Z> --arch <amd64|arm64> [--unsigned]\n' >&2
}

if [ "${1-}" = "--print-plan" ]; then
  [ "$#" -eq 1 ] || fail 'usage: build-release-macos.sh --print-plan'
  print_plan
  exit 0
fi

VERSION=
ARCH=
UNSIGNED=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      VERSION=$2
      shift 2
      ;;
    --arch)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      ARCH=$2
      shift 2
      ;;
    --unsigned)
      UNSIGNED=1
      shift
      ;;
    *)
      usage
      exit 2
      ;;
  esac
done

case "$VERSION" in
  ''|*[!0-9.]*) fail 'version must use X.Y.Z numeric form' ;;
esac
OLD_IFS=$IFS
IFS=.
set -- $VERSION
IFS=$OLD_IFS
[ "$#" -eq 3 ] || fail 'version must use X.Y.Z numeric form'
for part in "$@"; do
  [ -n "$part" ] || fail 'version must use X.Y.Z numeric form'
done
case "$ARCH" in
  amd64) HOST_ARCH=x86_64 ;;
  arm64) HOST_ARCH=arm64 ;;
  *) fail 'architecture must be amd64 or arm64' ;;
esac
[ "$(uname -s)" = "Darwin" ] || fail 'macOS is required'

for tool in git go install mktemp rm mkdir sed ln chmod touch date find grep xattr pkgbuild productbuild pkgutil plutil shasum; do
  command -v "$tool" >/dev/null 2>&1 || fail "required tool is unavailable: $tool"
done
if [ "$UNSIGNED" -eq 0 ]; then
  for tool in codesign xcrun spctl; do
    command -v "$tool" >/dev/null 2>&1 || fail "required signing tool is unavailable: $tool"
  done
  [ -n "${CODOCK_APPLICATION_SIGN_IDENTITY-}" ] || fail 'CODOCK_APPLICATION_SIGN_IDENTITY is required unless --unsigned is set'
  [ -n "${CODOCK_INSTALLER_SIGN_IDENTITY-}" ] || fail 'CODOCK_INSTALLER_SIGN_IDENTITY is required unless --unsigned is set'
  case "${CODOCK_DEVELOPER_TEAM_ID-}" in
    ??????????) case "$CODOCK_DEVELOPER_TEAM_ID" in *[!A-Z0-9]*) fail 'CODOCK_DEVELOPER_TEAM_ID must be a 10-character uppercase identifier' ;; esac ;;
    *) fail 'CODOCK_DEVELOPER_TEAM_ID must be a 10-character uppercase identifier' ;;
  esac
  if [ -z "${CODOCK_NOTARY_KEYCHAIN_PROFILE-}" ]; then
    [ -n "${CODOCK_NOTARY_KEY_FILE-}" ] && [ -n "${CODOCK_NOTARY_KEY_ID-}" ] && [ -n "${CODOCK_NOTARY_ISSUER-}" ] || fail 'notary credentials are required unless --unsigned is set'
  fi
fi

RELEASE_AUTHORITY=${CODOCK_DEVELOPER_TEAM_ID:-UNSIGNED00}

SCRIPT_DIRECTORY=$(CDPATH= cd "$(dirname "$0")" && pwd -P) || fail 'cannot resolve script directory'
REPOSITORY=$(git -C "$SCRIPT_DIRECTORY" rev-parse --show-toplevel 2>/dev/null) || fail 'script is not inside a Git repository'
[ -f "$REPOSITORY/go.mod" ] || fail 'repository does not contain go.mod'
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git -C "$REPOSITORY" show -s --format=%ct HEAD)}
case "$SOURCE_DATE_EPOCH" in
  ''|*[!0-9]*) fail 'SOURCE_DATE_EPOCH must be a positive integer' ;;
esac
[ "$SOURCE_DATE_EPOCH" -gt 0 ] || fail 'SOURCE_DATE_EPOCH must be a positive integer'
COMMIT=$(git -C "$REPOSITORY" rev-parse --verify HEAD) || fail 'cannot resolve HEAD commit'
BUILD_DATE=$(date -u -r "$SOURCE_DATE_EPOCH" '+%Y-%m-%dT%H:%M:%SZ') || fail 'cannot format SOURCE_DATE_EPOCH'
TOUCH_DATE=$(date -u -r "$SOURCE_DATE_EPOCH" '+%Y%m%d%H%M.%S') || fail 'cannot format SOURCE_DATE_EPOCH for file timestamps'
DIST_DIRECTORY=$REPOSITORY/dist
[ -d "$REPOSITORY" ] || fail 'repository root is unavailable'
mkdir -p "$DIST_DIRECTORY"

BUILD_DIRECTORY=$(mktemp -d "${TMPDIR:-/tmp}/codock-macos-package.XXXXXX") || fail 'cannot create build directory'
cleanup() {
  rm -rf "$BUILD_DIRECTORY"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
umask 022
export COPYFILE_DISABLE=1

ROOT=$BUILD_DIRECTORY/root
APP=$ROOT/Applications/Codock.app
APP_BINARY=$APP/Contents/MacOS/codock
APP_LICENSE=$APP/Contents/Resources/LICENSE.txt
HELPER=$ROOT/Library/PrivilegedHelperTools/com.codock.host-helper
SERVICE=$ROOT/Library/LaunchDaemons/com.codock.host-helper.plist
STATE_ROOT="$ROOT/Library/Application Support/Codock"
UNINSTALLER=$ROOT/usr/local/libexec/codock-uninstall-package
COMPONENT_DIRECTORY=$BUILD_DIRECTORY/components
COMPONENT_PACKAGE=$COMPONENT_DIRECTORY/codock-host-helper.pkg
DISTRIBUTION=$BUILD_DIRECTORY/distribution.xml
install -d -m 0755 "$APP/Contents/MacOS" "$APP/Contents/Resources" "$ROOT/usr/local/bin" "$ROOT/usr/local/libexec" "$ROOT/Library/PrivilegedHelperTools" "$ROOT/Library/LaunchDaemons" "$COMPONENT_DIRECTORY"
install -d -m 0700 "$STATE_ROOT"

APP_PACKAGE=github.com/alereyleyva/codock/internal/app
HELPER_PACKAGE=main
APP_LDFLAGS="-X $APP_PACKAGE.installMode=release -X $APP_PACKAGE.version=$VERSION -X $APP_PACKAGE.commit=$COMMIT -X $APP_PACKAGE.buildDate=$BUILD_DATE -X $APP_PACKAGE.releaseAuthority=$RELEASE_AUTHORITY"
HELPER_LDFLAGS="-X $HELPER_PACKAGE.installMode=release -X $HELPER_PACKAGE.version=$VERSION -X $HELPER_PACKAGE.commit=$COMMIT -X $HELPER_PACKAGE.buildDate=$BUILD_DATE"
(
  cd "$REPOSITORY"
  CGO_ENABLED=0 GOOS=darwin GOARCH=$ARCH go build -trimpath -buildvcs=false -ldflags "$APP_LDFLAGS" -o "$APP_BINARY" ./cmd/codock
  CGO_ENABLED=0 GOOS=darwin GOARCH=$ARCH go build -trimpath -buildvcs=false -ldflags "$HELPER_LDFLAGS" -o "$HELPER" ./cmd/codock-host-helper
)
chmod 0755 "$APP_BINARY" "$HELPER"
install -m 0644 "$REPOSITORY/LICENSE" "$APP_LICENSE"
sed -e "s/__SHORT_VERSION__/$VERSION/g" -e "s/__BUILD_VERSION__/$SOURCE_DATE_EPOCH/g" "$REPOSITORY/packaging/macos/Info.plist" > "$APP/Contents/Info.plist"
chmod 0644 "$APP/Contents/Info.plist"
install -m 0644 "$REPOSITORY/packaging/macos/codock-host-helper.plist" "$SERVICE"
install -m 0755 "$REPOSITORY/packaging/macos/uninstall-package" "$UNINSTALLER"
xattr -cr "$ROOT"
ln -s /Applications/Codock.app/Contents/MacOS/codock "$ROOT/usr/local/bin/codock"
plutil -lint "$APP/Contents/Info.plist" "$SERVICE" >/dev/null

if [ "$UNSIGNED" -eq 0 ]; then
  codesign --force --timestamp --options runtime --identifier com.codock.host-helper --sign "$CODOCK_APPLICATION_SIGN_IDENTITY" "$HELPER"
  codesign --force --timestamp --options runtime --sign "$CODOCK_APPLICATION_SIGN_IDENTITY" "$APP"
  codesign --verify --strict --verbose=2 "$HELPER"
  codesign --verify --strict --verbose=2 "$APP"
fi

find "$ROOT" -name '._*' -delete
find "$ROOT" -exec touch -h -t "$TOUCH_DATE" {} +
sed "s/__HOST_ARCHITECTURE__/$HOST_ARCH/g" "$REPOSITORY/packaging/macos/distribution.xml" > "$DISTRIBUTION"
pkgbuild --root "$ROOT" --identifier com.codock.host-helper.pkg --version "$VERSION" --install-location / --ownership recommended --scripts "$REPOSITORY/packaging/macos/scripts" "$COMPONENT_PACKAGE"

if [ "$UNSIGNED" -eq 1 ]; then
  OUTPUT=$DIST_DIRECTORY/codock-$VERSION-darwin-$ARCH-unsigned.pkg
  rm -f "$OUTPUT" "$OUTPUT.sha256"
  productbuild --distribution "$DISTRIBUTION" --package-path "$COMPONENT_DIRECTORY" "$OUTPUT"
else
  OUTPUT=$DIST_DIRECTORY/codock-$VERSION-darwin-$ARCH.pkg
  rm -f "$OUTPUT" "$OUTPUT.sha256"
  productbuild --distribution "$DISTRIBUTION" --package-path "$COMPONENT_DIRECTORY" --sign "$CODOCK_INSTALLER_SIGN_IDENTITY" "$OUTPUT"
  if [ -n "${CODOCK_NOTARY_KEYCHAIN_PROFILE-}" ]; then
    xcrun notarytool submit "$OUTPUT" --keychain-profile "$CODOCK_NOTARY_KEYCHAIN_PROFILE" --wait
  else
    xcrun notarytool submit "$OUTPUT" --key "$CODOCK_NOTARY_KEY_FILE" --key-id "$CODOCK_NOTARY_KEY_ID" --issuer "$CODOCK_NOTARY_ISSUER" --wait
  fi
  xcrun stapler staple "$OUTPUT"
  pkgutil --check-signature "$OUTPUT"
  spctl --assess --type install --verbose=2 "$OUTPUT"
fi

pkgutil --expand-full "$OUTPUT" "$BUILD_DIRECTORY/expanded"
EXPANDED_PAYLOAD=$BUILD_DIRECTORY/expanded/codock-host-helper.pkg/Payload
[ -x "$EXPANDED_PAYLOAD/Applications/Codock.app/Contents/MacOS/codock" ] || fail 'package payload omitted the Codock app binary'
[ -f "$EXPANDED_PAYLOAD/Applications/Codock.app/Contents/Resources/LICENSE.txt" ] || fail 'package payload omitted the license'
[ -x "$EXPANDED_PAYLOAD/Library/PrivilegedHelperTools/com.codock.host-helper" ] || fail 'package payload omitted the host helper'
[ -f "$EXPANDED_PAYLOAD/Library/LaunchDaemons/com.codock.host-helper.plist" ] || fail 'package payload omitted the LaunchDaemon'
[ -d "$EXPANDED_PAYLOAD/Library/Application Support/Codock" ] || fail 'package payload omitted the enrollment state directory'
[ -L "$EXPANDED_PAYLOAD/usr/local/bin/codock" ] || fail 'package payload omitted the codock command link'
[ -x "$EXPANDED_PAYLOAD/usr/local/libexec/codock-uninstall-package" ] || fail 'package payload omitted the removal command'
if find "$EXPANDED_PAYLOAD" -name '._*' -print | grep . >/dev/null 2>&1; then
  fail 'expanded package payload contains AppleDouble sidecar files'
fi
CHECKSUM=$(shasum -a 256 "$OUTPUT")
printf '%s  %s\n' "${CHECKSUM%% *}" "$(basename "$OUTPUT")" > "$OUTPUT.sha256"
printf 'Built macOS package: %s\n' "$OUTPUT"
