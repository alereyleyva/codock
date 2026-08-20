#!/bin/sh
set -eu

print_plan() {
  printf '%s\n' \
    '01 validate a non-root Linux user session' \
    '02 locate the repository from the installer path' \
    '03 require a systemd user manager, Docker Engine, and Docker Compose' \
    '04 derive dev version, commit, and date metadata from HEAD' \
    '05 build native source-development codock and codock-host-helper binaries' \
    '06 install codock at $HOME/.local/lib/codock-source/codock without symbolic-link traversal' \
    '07 stop codock-host-helper-source.service when it is loaded' \
    '08 install the root-owned 0755 source host helper at its fixed path' \
    '09 install the root-owned 0644 source systemd service at its fixed path' \
    '10 prepare the root-owned 0700 source host-helper state directory' \
    '11 reload the system systemd manager without starting the host helper' \
    '12 install and start the current-user Codock systemd service' \
    '13 wait boundedly for the platform-resolved current-user daemon socket' \
    '14 run codock setup as the current user for fixed-helper enrollment'
}

fail() {
  printf 'codock source installer: %s\n' "$*" >&2
  exit 1
}

if [ "${1-}" = "--print-plan" ]; then
  [ "$#" -eq 1 ] || fail 'usage: install-development-linux.sh [--print-plan]'
  print_plan
  exit 0
fi

[ "$#" -eq 0 ] || fail 'usage: install-development-linux.sh [--print-plan]'
[ "$(uname -s)" = "Linux" ] || fail 'Linux is required'
[ "$(id -u)" -ne 0 ] || fail 'refusing to run as root'

for tool in git go sudo install systemctl docker mktemp readlink dirname uname id realpath sleep rm mkdir; do
  command -v "$tool" >/dev/null 2>&1 || fail "required tool is unavailable: $tool"
done

systemctl --user show-environment >/dev/null 2>&1 || fail 'a systemd user manager is required; verify systemctl --user show-environment works in this login session'
docker info >/dev/null 2>&1 || fail 'Docker Engine is unavailable to the current user'
docker compose version >/dev/null 2>&1 || fail 'docker compose is unavailable'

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
SOURCE_SERVICE=$REPOSITORY/packaging/linux/codock-host-helper-source.service
[ -f "$SOURCE_SERVICE" ] || fail "source helper service is missing: $SOURCE_SERVICE"

case "${HOME-}" in
  /*) ;;
  *) fail 'HOME must be a non-empty absolute path' ;;
esac
CANONICAL_HOME=$(realpath -e "$HOME") || fail 'cannot resolve HOME'
[ "$CANONICAL_HOME" = "$HOME" ] || fail 'HOME must not contain symbolic links or non-canonical components'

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

if ! (cd "$REPOSITORY" && CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "$APP_LDFLAGS" -o "$BUILD_DIRECTORY/codock" ./cmd/codock); then
  fail 'failed to build codock'
fi
if ! (cd "$REPOSITORY" && CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "$HELPER_LDFLAGS" -o "$BUILD_DIRECTORY/codock-host-helper" ./cmd/codock-host-helper); then
  fail 'failed to build codock-host-helper'
fi

USER_LOCAL=$HOME/.local
USER_LIB=$USER_LOCAL/lib
USER_INSTALL_ROOT=$USER_LIB/codock-source
INSTALLED_CODOCK=$USER_INSTALL_ROOT/codock
for path in "$USER_LOCAL" "$USER_LIB" "$USER_INSTALL_ROOT" "$INSTALLED_CODOCK"; do
  [ ! -L "$path" ] || fail "refusing symbolic-link install path: $path"
done
mkdir -p "$USER_LIB" || fail 'cannot create the user library directory'
install -d -m 0700 "$USER_INSTALL_ROOT" || fail 'cannot create the source-development install directory'
for path in "$USER_LOCAL" "$USER_LIB" "$USER_INSTALL_ROOT"; do
  [ "$(realpath -e "$path")" = "$path" ] || fail "refusing symbolic-link install path: $path"
done
install -m 0755 "$BUILD_DIRECTORY/codock" "$INSTALLED_CODOCK" || fail 'cannot install the source-development codock binary'
[ ! -L "$INSTALLED_CODOCK" ] && [ "$(realpath -e "$INSTALLED_CODOCK")" = "$INSTALLED_CODOCK" ] || fail "refusing symbolic-link binary path: $INSTALLED_CODOCK"

HELPER_SERVICE=codock-host-helper-source.service
HELPER_PATH=/usr/local/libexec/codock-host-helper
SERVICE_PATH=/etc/systemd/system/$HELPER_SERVICE
STATE_DIRECTORY=/var/lib/codock-source
[ ! -L "$HELPER_PATH" ] || fail "refusing symbolic-link helper path: $HELPER_PATH"
[ ! -L "$SERVICE_PATH" ] || fail "refusing symbolic-link service path: $SERVICE_PATH"
[ ! -L "$STATE_DIRECTORY" ] || fail "refusing symbolic-link state directory: $STATE_DIRECTORY"
if ! sudo -n true 2>/dev/null; then
  sudo -v || fail 'administrator authorization is required to install the source host helper'
fi
LOAD_STATE=$(sudo systemctl show --property=LoadState --value "$HELPER_SERVICE") || fail 'cannot inspect the existing source host-helper service'
case "$LOAD_STATE" in
  ''|not-found) ;;
  *) sudo systemctl stop "$HELPER_SERVICE" || fail 'cannot stop the existing source host-helper service' ;;
esac
sudo install -d -o root -g root -m 0755 /usr/local/libexec || fail 'cannot prepare the source host-helper directory'
sudo install -o root -g root -m 0755 "$BUILD_DIRECTORY/codock-host-helper" "$HELPER_PATH" || fail 'cannot install the source host helper'
sudo install -o root -g root -m 0644 "$SOURCE_SERVICE" "$SERVICE_PATH" || fail 'cannot install the source host-helper service'
sudo install -d -o root -g root -m 0700 "$STATE_DIRECTORY" || fail 'cannot prepare the source host-helper state directory'
sudo systemctl daemon-reload || fail 'cannot reload the system systemd manager'

"$INSTALLED_CODOCK" daemon install || fail 'cannot install the current-user daemon systemd service'
case "${XDG_RUNTIME_DIR-}" in
  /*) DAEMON_SOCKET=$(realpath -ms "$XDG_RUNTIME_DIR")/codock/codock.sock ;;
  *)
    case "${XDG_STATE_HOME-}" in
      /*) STATE_HOME=$(realpath -ms "$XDG_STATE_HOME") ;;
      *) STATE_HOME=$HOME/.local/state ;;
    esac
    DAEMON_SOCKET=$STATE_HOME/codock/runtime/codock.sock
    ;;
esac
ATTEMPT=0
while [ ! -S "$DAEMON_SOCKET" ] && [ "$ATTEMPT" -lt 150 ]; do
  sleep 0.1
  ATTEMPT=$((ATTEMPT + 1))
done
[ -S "$DAEMON_SOCKET" ] || fail "daemon socket did not appear within 15 seconds: $DAEMON_SOCKET"

"$INSTALLED_CODOCK" setup || fail 'codock setup failed'
printf 'Codock source development installation is ready: %s\n' "$INSTALLED_CODOCK"
