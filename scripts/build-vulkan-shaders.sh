#!/usr/bin/env bash
# Compile the programs for graphics cards with Vulkan.
#
# Usage: scripts/build-vulkan-shaders.sh
#
# The script needs the compiler glslc. The output is in the format SPIR-V, and the Go package contains
# it. Do the script again after a change of the sources, and commit the result.
set -euo pipefail

cd "$(dirname "$0")/../gpu/vulkan/vulkanfilter/shaders"
for source in *.comp.glsl; do
	glslc --target-env=vulkan1.3 --target-spv=spv1.6 -std=460 -O -o "${source%.comp.glsl}.spv" "$source"
done
