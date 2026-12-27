#!/usr/bin/env bash
# Build Go programs for all systems and make one archive for each system.
#
# Usage: package.sh OUTPUT NAME PACKAGE...
#
# Parameters:
#   OUTPUT:  the directory for the archives.
#   NAME:    the start of the archive names. For example, "ffmpeg-go" gives ffmpeg-go-linux-amd64.tar.gz.
#   PACKAGE: the packages of the programs. All programs go into the same archive.
#
# Environment:
#   PLATFORMS: the systems, with a space between them. The default is all systems.
#   DOCUMENTS: files of the repository to add to each archive, with a space between them.
#
# Run it in the main directory of a git repository.
set -euo pipefail

mkdir -p "$1"
output=$(cd "$1" && pwd)
name=$2
shift 2
packages=("$@")
read -ra platforms <<< "${PLATFORMS:-linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64}"
read -ra documents <<< "${DOCUMENTS:-}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Copy the licence files of all code in the programs for the current GOOS and GOARCH.
# A licence file can be in the directory of a package, or in a directory above it in the same module.
#
# Parameters:
#   $1: the destination directory. Each file keeps its path in its module.
copy_licences() {
  local destination=$1 directory module path file target
  mkdir -p "$destination/go"
  cp "$(go env GOROOT)/LICENSE" "$destination/go/"
  while IFS=$'\t' read -r directory module path; do
    while :; do
      for file in "$directory"/{LICENSE,LICENCE,COPYING,NOTICE,PATENTS}*; do
        test -f "$file" || continue
        target=$destination/$path${directory#"$module"}
        mkdir -p "$target"
        cp -f "$file" "$target/"
      done
      test "$directory" != "$module" || break
      directory=$(dirname "$directory")
    done
  done < <(go list -deps -f '{{with .Module}}{{$.Dir}}{{"\t"}}{{.Dir}}{{"\t"}}{{.Path}}{{end}}' "${packages[@]}")
  # The files in the module cache are read-only.
  chmod -R u+w "$destination"
}

# Write where the source code is, and how the programs were built.
#
# Parameters:
#   $1: the directory with the programs.
write_build_information() {
  local commit
  commit=$(git rev-parse HEAD)
  echo "Source code: ${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-}/tree/$commit"
  echo "The lines that start with \"dep\" are the other Go modules in the program. Get their source code with \"go mod download MODULE@VERSION\"."
  echo
  (cd "$1" && go version -m -- *)
}

for platform in "${platforms[@]}"; do
  export GOOS=${platform%/*} GOARCH=${platform#*/}
  archive=$name-$GOOS-$GOARCH
  directory=$work/$archive
  echo "Build $archive"
  mkdir -p "$directory"
  go build -trimpath -ldflags='-s -w' -o "$directory/" "${packages[@]}"
  write_build_information "$directory" > "$work/BUILD.txt"
  mv "$work/BUILD.txt" "$directory/"
  copy_licences "$directory/licences"
  test "${#documents[@]}" = 0 || cp "${documents[@]}" "$directory/"
  if test "$GOOS" = windows; then
    (cd "$work" && zip -qr "$output/$archive.zip" "$archive")
  else
    tar -C "$work" --owner=0 --group=0 -czf "$output/$archive.tar.gz" "$archive"
  fi
  rm -rf "$directory"
done
