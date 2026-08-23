#!/bin/sh
set -eu

fail() {
  printf 'Codock APT repository builder: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'Usage: build-apt-repository.sh --version <X.Y.Z> [--input <directory>] [--output <directory>]\n' >&2
}

if [ "${1-}" = "--print-plan" ]; then
  [ "$#" -eq 1 ] || fail 'usage: build-apt-repository.sh --print-plan'
  printf '%s\n' \
    '01 validate both Debian package architectures' \
    '02 assemble stable/main package indexes' \
    '03 generate deterministic compressed and by-hash indexes' \
    '04 generate and sign the APT Release metadata' \
    '05 export the repository keyring' \
    '06 verify both repository signatures'
  exit 0
fi

VERSION=
INPUT=dist
OUTPUT=dist/apt
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      VERSION=$2
      shift 2
      ;;
    --input)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      INPUT=$2
      shift 2
      ;;
    --output)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      OUTPUT=$2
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
case "${CODOCK_APT_SIGNING_KEY_FINGERPRINT-}" in
  *[!A-F0-9]*|'') fail 'CODOCK_APT_SIGNING_KEY_FINGERPRINT must contain uppercase hexadecimal characters' ;;
esac
[ "${#CODOCK_APT_SIGNING_KEY_FINGERPRINT}" -eq 40 ] || fail 'CODOCK_APT_SIGNING_KEY_FINGERPRINT must be 40 characters'

for tool in dpkg-deb dpkg-scanpackages apt-ftparchive gzip gpg gpgv install mktemp rm cp mkdir dirname basename mv date sha256sum; do
  command -v "$tool" >/dev/null 2>&1 || fail "required tool is unavailable: $tool"
done

INPUT=$(CDPATH= cd "$INPUT" && pwd -P) || fail 'input directory is unavailable'
OUTPUT_PARENT=$(dirname "$OUTPUT")
OUTPUT_NAME=$(basename "$OUTPUT")
[ "$OUTPUT_NAME" != . ] && [ "$OUTPUT_NAME" != / ] || fail 'output must name a repository directory'
mkdir -p "$OUTPUT_PARENT"
OUTPUT_PARENT=$(CDPATH= cd "$OUTPUT_PARENT" && pwd -P) || fail 'output parent is unavailable'
OUTPUT=$OUTPUT_PARENT/$OUTPUT_NAME
[ ! -e "$OUTPUT" ] || fail "output already exists: $OUTPUT"
BUILD=$(mktemp -d "${TMPDIR:-/tmp}/codock-apt-repository.XXXXXX") || fail 'cannot create build directory'
cleanup() {
  rm -rf "$BUILD"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

REPOSITORY=$BUILD/repository
POOL=$REPOSITORY/pool/main/c/codock
install -d -m 0755 "$POOL"
for arch in amd64 arm64; do
  package=$INPUT/codock_${VERSION}_${arch}.deb
  [ -f "$package" ] || fail "package is unavailable: $package"
  [ "$(dpkg-deb --field "$package" Package)" = codock ] || fail "unexpected package name in $package"
  [ "$(dpkg-deb --field "$package" Version)" = "$VERSION" ] || fail "unexpected package version in $package"
  [ "$(dpkg-deb --field "$package" Architecture)" = "$arch" ] || fail "unexpected package architecture in $package"
  cp "$package" "$POOL/"
done

for arch in amd64 arm64; do
  index=$REPOSITORY/dists/stable/main/binary-$arch
  install -d -m 0755 "$index"
  (
    cd "$REPOSITORY"
    dpkg-scanpackages --arch "$arch" pool /dev/null > "dists/stable/main/binary-$arch/Packages"
  )
  gzip -n -9 -c "$index/Packages" > "$index/Packages.gz"
  install -d -m 0755 "$index/by-hash/SHA256"
  for indexed_file in "$index/Packages" "$index/Packages.gz"; do
    checksum=$(sha256sum "$indexed_file")
    cp "$indexed_file" "$index/by-hash/SHA256/${checksum%% *}"
  done
done

release=$REPOSITORY/dists/stable/Release
RELEASE_EPOCH=$(date -u +%s)
RELEASE_DATE=$(date -u -d "@$RELEASE_EPOCH" -R)
VALID_UNTIL=$(date -u -d "@$((RELEASE_EPOCH + 1209600))" -R)
(
  cd "$REPOSITORY"
  apt-ftparchive \
    -o APT::FTPArchive::Release::Origin=Codock \
    -o APT::FTPArchive::Release::Label=Codock \
    -o APT::FTPArchive::Release::Suite=stable \
    -o APT::FTPArchive::Release::Codename=stable \
    -o APT::FTPArchive::Release::Date="$RELEASE_DATE" \
    -o APT::FTPArchive::Release::Valid-Until="$VALID_UNTIL" \
    -o APT::FTPArchive::Release::Architectures="amd64 arm64" \
    -o APT::FTPArchive::Release::Acquire-By-Hash=yes \
    -o APT::FTPArchive::Release::Components=main \
    -o APT::FTPArchive::Release::Description="Codock stable packages" \
    release dists/stable > "$release"
)

fingerprint=$CODOCK_APT_SIGNING_KEY_FINGERPRINT
gpg --batch --yes --local-user "$fingerprint" --digest-algo SHA256 --clearsign --output "$REPOSITORY/dists/stable/InRelease" "$release"
gpg --batch --yes --local-user "$fingerprint" --digest-algo SHA256 --detach-sign --armor --output "$REPOSITORY/dists/stable/Release.gpg" "$release"
gpg --batch --yes --export "$fingerprint" > "$REPOSITORY/codock-archive-keyring.gpg"
gpgv --keyring "$REPOSITORY/codock-archive-keyring.gpg" "$REPOSITORY/dists/stable/InRelease"
gpgv --keyring "$REPOSITORY/codock-archive-keyring.gpg" "$REPOSITORY/dists/stable/Release.gpg" "$release"

mv "$REPOSITORY" "$OUTPUT"
printf 'Built signed APT repository: %s\n' "$OUTPUT"
