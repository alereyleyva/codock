#!/bin/sh
set -eu

print_plan() {
  printf '%s\n' \
    '01 validate a non-root macOS user session' \
    '02 locate the repository from the installer path' \
    '03 derive dev version, commit, and date metadata from HEAD' \
    '04 build source-development codock and codock-host-helper binaries' \
    '05 install codock into $HOME/Library/Application Support/Codock Source/bin/codock' \
    '06 boot out com.codock.host-helper.source when loaded' \
    '07 install the root-owned 0755 source host helper at its fixed path' \
    '08 install the root-owned 0644 source LaunchDaemon plist at its fixed path' \
    '09 prepare the root-owned source host-helper state directory' \
    '10 bootstrap com.codock.host-helper.source' \
    '11 install and start the current-user Codock LaunchAgent' \
    '12 wait boundedly for the current-user daemon socket' \
    '13 run codock setup as the current user for narrow sudo enrollment'
}

fail() {
  printf 'codock source installer: %s\n' "$*" >&2
  exit 1
}

if [ "${1-}" = "--print-plan" ]; then
  [ "$#" -eq 1 ] || fail 'usage: install-development-macos.sh [--print-plan]'
  print_plan
  exit 0
fi

[ "$#" -eq 0 ] || fail 'usage: install-development-macos.sh [--print-plan]'
[ "$(uname -s)" = "Darwin" ] || fail 'macOS is required'
[ "$(id -u)" -ne 0 ] || fail 'refusing to run as root'

for tool in git go sudo install launchctl mktemp readlink dirname uname id; do
  command -v "$tool" >/dev/null 2>&1 || fail "required tool is unavailable: $tool"
done

case "$0" in
  /*) SCRIPT_PATH=$0 ;;
  *) SCRIPT_PATH=$PWD/$0 ;;
esac
while [ -L "$SCRIPT_PATH" ]; do
  SCRIPT_DIRECTORY=$(CDPATH= cd "$(dirname "$SCRIPT_PATH")" && pwd -P) || fail 'cannot resolve installer directory'
  LINK_TARGET=$(readlink "$SCRIPT_PATH") || fail 'cannot resolve installer symlink'
  case "$LINK_TARGET" in
    /*) SCRIPT_PATH=$LINK_TARGET ;;
    *) SCRIPT_PATH=$SCRIPT_DIRECTORY/$LINK_TARGET ;;
  esac
done
SCRIPT_DIRECTORY=$(CDPATH= cd "$(dirname "$SCRIPT_PATH")" && pwd -P) || fail 'cannot resolve installer directory'
REPOSITORY=$(git -C "$SCRIPT_DIRECTORY" rev-parse --show-toplevel 2>/dev/null) || fail 'installer is not inside a Git repository'
[ -f "$REPOSITORY/go.mod" ] || fail "repository does not contain go.mod: $REPOSITORY"
SOURCE_PLIST=$REPOSITORY/packaging/macos/codock-host-helper-source.plist
[ -f "$SOURCE_PLIST" ] || fail "source helper plist is missing: $SOURCE_PLIST"

case "${HOME-}" in
  /*) ;;
  *) fail 'HOME must be a non-empty absolute path' ;;
esac

VERSION=dev
COMMIT=$(git -C "$REPOSITORY" rev-parse --verify HEAD) || fail 'cannot resolve HEAD commit'
BUILD_DATE=$(git -C "$REPOSITORY" show -s --format=%cI HEAD) || fail 'cannot resolve HEAD commit date'
BUILD_DIRECTORY=$(mktemp -d "${TMPDIR:-/tmp}/codock-source.XXXXXX") || fail 'cannot create temporary build directory'
cleanup() {
  rm -rf "$BUILD_DIRECTORY"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
umask 077

APP_PACKAGE=github.com/alereyleyva/codock/internal/app
HELPER_PACKAGE=github.com/alereyleyva/codock/cmd/codock-host-helper
APP_LDFLAGS="-X $APP_PACKAGE.installMode=source-development -X $APP_PACKAGE.version=$VERSION -X $APP_PACKAGE.commit=$COMMIT -X $APP_PACKAGE.buildDate=$BUILD_DATE"
HELPER_LDFLAGS="-X $HELPER_PACKAGE.installMode=source-development -X $HELPER_PACKAGE.version=$VERSION -X $HELPER_PACKAGE.commit=$COMMIT -X $HELPER_PACKAGE.buildDate=$BUILD_DATE"

if ! (cd "$REPOSITORY" && CGO_ENABLED=0 GOOS=darwin go build -trimpath -buildvcs=false -ldflags "$APP_LDFLAGS" -o "$BUILD_DIRECTORY/codock" ./cmd/codock); then
  fail 'failed to build codock'
fi
if ! (cd "$REPOSITORY" && CGO_ENABLED=0 GOOS=darwin go build -trimpath -buildvcs=false -ldflags "$HELPER_LDFLAGS" -o "$BUILD_DIRECTORY/codock-host-helper" ./cmd/codock-host-helper); then
  fail 'failed to build codock-host-helper'
fi

USER_INSTALL_ROOT="$HOME/Library/Application Support/Codock Source"
USER_BIN_DIRECTORY=$USER_INSTALL_ROOT/bin
INSTALLED_CODOCK=$USER_BIN_DIRECTORY/codock
[ ! -L "$USER_INSTALL_ROOT" ] || fail "refusing symbolic-link install root: $USER_INSTALL_ROOT"
[ ! -L "$USER_BIN_DIRECTORY" ] || fail "refusing symbolic-link bin directory: $USER_BIN_DIRECTORY"
[ ! -L "$INSTALLED_CODOCK" ] || fail "refusing symbolic-link binary path: $INSTALLED_CODOCK"
/usr/bin/install -d -m 0700 "$USER_INSTALL_ROOT" "$USER_BIN_DIRECTORY" || fail 'cannot create the source-development bin directory'
/usr/bin/install -m 0755 "$BUILD_DIRECTORY/codock" "$INSTALLED_CODOCK" || fail 'cannot install the source-development codock binary'

HELPER_LABEL=com.codock.host-helper.source
HELPER_PATH=/Library/PrivilegedHelperTools/com.codock.host-helper.source
PLIST_PATH=/Library/LaunchDaemons/com.codock.host-helper.source.plist
STATE_PARENT="/Library/Application Support/Codock Source"
[ ! -L "$HELPER_PATH" ] || fail "refusing symbolic-link helper path: $HELPER_PATH"
[ ! -L "$PLIST_PATH" ] || fail "refusing symbolic-link plist path: $PLIST_PATH"
[ ! -L "$STATE_PARENT" ] || fail "refusing symbolic-link state directory: $STATE_PARENT"
sudo -v || fail 'administrator authorization is required to install the source host helper'
if sudo /bin/launchctl print "system/$HELPER_LABEL" >/dev/null 2>&1; then
  sudo /bin/launchctl bootout "system/$HELPER_LABEL" || fail 'cannot boot out the existing source host helper'
fi
sudo /usr/bin/install -o root -g wheel -m 0755 "$BUILD_DIRECTORY/codock-host-helper" "$HELPER_PATH" || fail 'cannot install the source host helper'
sudo /usr/bin/install -o root -g wheel -m 0644 "$SOURCE_PLIST" "$PLIST_PATH" || fail 'cannot install the source LaunchDaemon plist'
sudo /usr/bin/install -d -o root -g wheel -m 0700 "$STATE_PARENT" || fail 'cannot prepare the source host-helper state directory'
sudo /bin/launchctl bootstrap system "$PLIST_PATH" || fail 'cannot bootstrap the source host helper'

"$INSTALLED_CODOCK" daemon install || fail 'cannot install the current-user daemon LaunchAgent'
USER_ID=$(id -u)
DAEMON_SOCKET=/tmp/codock-$USER_ID/codock.sock
ATTEMPT=0
while [ ! -S "$DAEMON_SOCKET" ] && [ "$ATTEMPT" -lt 150 ]; do
  sleep 0.1
  ATTEMPT=$((ATTEMPT + 1))
done
[ -S "$DAEMON_SOCKET" ] || fail "daemon socket did not appear within 15 seconds: $DAEMON_SOCKET"

"$INSTALLED_CODOCK" setup || fail 'codock setup failed'
printf 'Codock source development installation is ready: %s\n' "$INSTALLED_CODOCK"
