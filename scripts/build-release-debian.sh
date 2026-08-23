#!/bin/sh
set -eu

print_plan() {
  printf '%s\n' \
    '01 validate version, architecture, and source date' \
    '02 build release-mode codock and codock-host-helper binaries' \
    '03 assemble /usr/bin/codock and /usr/libexec/codock-host-helper' \
    '04 assemble systemd, tmpfiles, and license metadata' \
    '05 add package lifecycle scripts without starting an unenrolled helper' \
    '06 normalize package timestamps' \
    '07 build a root-owned Debian package' \
    '08 inspect package metadata and contents' \
    '09 write a SHA-256 checksum'
}

fail() {
  printf 'codock Debian package builder: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'Usage: build-release-debian.sh --version <X.Y.Z> --arch <amd64|arm64>\n' >&2
}

if [ "${1-}" = "--print-plan" ]; then
  [ "$#" -eq 1 ] || fail 'usage: build-release-debian.sh --print-plan'
  print_plan
  exit 0
fi

VERSION=
ARCH=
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
  amd64|arm64) ;;
  *) fail 'architecture must be amd64 or arm64' ;;
esac
[ "$(uname -s)" = "Linux" ] || fail 'Linux is required'

for tool in git go install mktemp rm mkdir chmod touch date find du cut grep dpkg-deb sha256sum; do
  command -v "$tool" >/dev/null 2>&1 || fail "required tool is unavailable: $tool"
done

RELEASE_AUTHORITY=${CODOCK_APT_SIGNING_KEY_FINGERPRINT-}
printf '%s' "$RELEASE_AUTHORITY" | grep -Eq '^[A-F0-9]{40}$' || fail 'CODOCK_APT_SIGNING_KEY_FINGERPRINT must be a 40-character uppercase fingerprint'

SCRIPT_DIRECTORY=$(CDPATH= cd "$(dirname "$0")" && pwd -P) || fail 'cannot resolve script directory'
REPOSITORY=$(git -C "$SCRIPT_DIRECTORY" rev-parse --show-toplevel 2>/dev/null) || fail 'script is not inside a Git repository'
[ -f "$REPOSITORY/go.mod" ] || fail 'repository does not contain go.mod'
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git -C "$REPOSITORY" show -s --format=%ct HEAD)}
case "$SOURCE_DATE_EPOCH" in
  ''|*[!0-9]*) fail 'SOURCE_DATE_EPOCH must be a positive integer' ;;
esac
[ "$SOURCE_DATE_EPOCH" -gt 0 ] || fail 'SOURCE_DATE_EPOCH must be a positive integer'
COMMIT=$(git -C "$REPOSITORY" rev-parse --verify HEAD) || fail 'cannot resolve HEAD commit'
BUILD_DATE=$(date -u -d "@$SOURCE_DATE_EPOCH" '+%Y-%m-%dT%H:%M:%SZ') || fail 'cannot format SOURCE_DATE_EPOCH'
DIST_DIRECTORY=$REPOSITORY/dist
[ -d "$REPOSITORY" ] || fail 'repository root is unavailable'
mkdir -p "$DIST_DIRECTORY"

BUILD_DIRECTORY=$(mktemp -d "${TMPDIR:-/tmp}/codock-debian-package.XXXXXX") || fail 'cannot create build directory'
cleanup() {
  rm -rf "$BUILD_DIRECTORY"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
umask 022

ROOT=$BUILD_DIRECTORY/root
CONTROL=$ROOT/DEBIAN
install -d -m 0755 "$ROOT/usr/bin" "$ROOT/usr/libexec" "$ROOT/usr/lib/systemd/system" "$ROOT/usr/lib/tmpfiles.d" "$ROOT/usr/share/doc/codock" "$CONTROL"

APP_PACKAGE=github.com/alereyleyva/codock/internal/app
HELPER_PACKAGE=main
APP_LDFLAGS="-X $APP_PACKAGE.installMode=release -X $APP_PACKAGE.version=$VERSION -X $APP_PACKAGE.commit=$COMMIT -X $APP_PACKAGE.buildDate=$BUILD_DATE -X $APP_PACKAGE.releaseAuthority=$RELEASE_AUTHORITY"
HELPER_LDFLAGS="-X $HELPER_PACKAGE.installMode=release -X $HELPER_PACKAGE.version=$VERSION -X $HELPER_PACKAGE.commit=$COMMIT -X $HELPER_PACKAGE.buildDate=$BUILD_DATE"
(
  cd "$REPOSITORY"
  CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH go build -trimpath -buildvcs=false -ldflags "$APP_LDFLAGS" -o "$ROOT/usr/bin/codock" ./cmd/codock
  CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH go build -trimpath -buildvcs=false -ldflags "$HELPER_LDFLAGS" -o "$ROOT/usr/libexec/codock-host-helper" ./cmd/codock-host-helper
)
chmod 0755 "$ROOT/usr/bin/codock" "$ROOT/usr/libexec/codock-host-helper"
install -m 0644 "$REPOSITORY/packaging/linux/codock-host-helper.service" "$ROOT/usr/lib/systemd/system/codock-host-helper.service"
install -m 0644 "$REPOSITORY/packaging/linux/tmpfiles.conf" "$ROOT/usr/lib/tmpfiles.d/codock.conf"
install -m 0644 "$REPOSITORY/LICENSE" "$ROOT/usr/share/doc/codock/copyright"

INSTALLED_SIZE=$(du -sk "$ROOT/usr" | cut -f1)
cat > "$CONTROL/control" <<EOF
Package: codock
Version: $VERSION
Section: devel
Priority: optional
Architecture: $ARCH
Maintainer: Codock Maintainers <maintainers@codock.dev>
Installed-Size: $INSTALLED_SIZE
Depends: iproute2, systemd
Suggests: docker.io (>= 28), docker-compose-v2 (>= 2.24.4)
Description: Local orchestration with stable project endpoints
 Codock runs Compose projects through stable local HTTP and TCP endpoints
 without modifying project source files or exposing services to the LAN.
EOF
cat > "$CONTROL/postinst" <<'EOF'
#!/bin/sh
set -e
install -d -o root -g root -m 0700 /var/lib/codock
if command -v systemd-tmpfiles >/dev/null 2>&1; then
  systemd-tmpfiles --create codock.conf
fi
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload
  if [ -f /var/lib/codock/enrollment.json ]; then
    systemctl enable codock-host-helper.service
    systemctl restart codock-host-helper.service
  fi
fi
EOF
cat > "$CONTROL/prerm" <<'EOF'
#!/bin/sh
set -e
if [ "${1-}" = remove ]; then
  if [ -e /var/lib/codock/enrollment.json ] || [ -e /var/lib/codock/receipts.json ]; then
    printf '%s\n' 'Codock is still configured. Run codock uninstall as the enrolled user before removing the package.' >&2
    exit 1
  fi
  if [ -d /run/systemd/system ]; then
    systemctl disable --now codock-host-helper.service
  fi
fi
EOF
cat > "$CONTROL/postrm" <<'EOF'
#!/bin/sh
set -e
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload
fi
if [ "${1-}" = purge ]; then
  rmdir /run/codock >/dev/null 2>&1 || true
  rmdir /var/lib/codock >/dev/null 2>&1 || true
fi
EOF
chmod 0644 "$CONTROL/control"
chmod 0755 "$CONTROL/postinst" "$CONTROL/prerm" "$CONTROL/postrm"
find "$ROOT" -exec touch --no-dereference --date="@$SOURCE_DATE_EPOCH" {} +

OUTPUT=$DIST_DIRECTORY/codock_${VERSION}_${ARCH}.deb
rm -f "$OUTPUT" "$OUTPUT.sha256"
SOURCE_DATE_EPOCH=$SOURCE_DATE_EPOCH dpkg-deb --root-owner-group -Zxz -z9 --build "$ROOT" "$OUTPUT"
dpkg-deb --info "$OUTPUT" >/dev/null
dpkg-deb --contents "$OUTPUT" >/dev/null
CHECKSUM=$(sha256sum "$OUTPUT")
printf '%s  %s\n' "${CHECKSUM%% *}" "$(basename "$OUTPUT")" > "$OUTPUT.sha256"
printf 'Built Debian package: %s\n' "$OUTPUT"
