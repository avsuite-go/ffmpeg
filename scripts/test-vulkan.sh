#!/bin/sh
# Test packages for Vulkan on Linux with a device that operates on the processor.
#
# Usage: scripts/test-vulkan.sh PACKAGE...
#
# The module gets Vulkan from Windows. Thus this script builds the tests for Windows and runs them with Wine, which gives
# the calls to the Vulkan library of Linux. The validation layer examines each call, and an incorrect call is an error.
#
# Necessary Debian packages: wine64 xvfb mesa-vulkan-drivers vulkan-validationlayers
set -eu

if [ "${1:-}" = -exec-test ]; then
	shift
	messages=$(mktemp)
	trap 'rm -f "$messages"' EXIT
	wine=$(command -v wine64 || echo /usr/lib/wine/wine64)
	status=0
	# The variables of the Go command are not in the environment, because some versions of Wine stop if it is large.
	env -i PATH=/usr/bin:/bin HOME="$HOME" DISPLAY="$DISPLAY" XAUTHORITY="${XAUTHORITY:-}" WINEDEBUG=-all VK_LOADER_DRIVERS_SELECT='*lvp*' \
		VK_INSTANCE_LAYERS=VK_LAYER_KHRONOS_validation VULKAN_TEST_DEVICE=0 "$wine" "$@" >"$messages" 2>&1 || status=$?
	cat "$messages"
	if grep -q 'Validation Error' "$messages"; then
		echo 'The validation layer found an error.' >&2
		status=1
	fi
	exit $status
fi

script=$(realpath "$0")
GOOS=windows GOARCH=amd64 xvfb-run -a go test -exec "$script -exec-test" "$@"
