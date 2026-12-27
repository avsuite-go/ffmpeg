#!/usr/bin/env bash
# Shows the packages that CI tests in a browser: the packages for browsers, and the packages with vector code. The other packages
# have the same code on all systems.
#
# Usage: browser-packages.sh PACKAGE...
set -euo pipefail
test $# -gt 0 || exit 0
GOOS=js GOARCH=wasm go list -f '{{.ImportPath}} {{join .Imports " "}}' "$@" |
  awk '/^[^ ]*\/(gpu\/browser|internal\/vec)[\/ ]/ || / [^ ]*\/internal\/vec( |$)/ { printf "%s ", $1 }'
