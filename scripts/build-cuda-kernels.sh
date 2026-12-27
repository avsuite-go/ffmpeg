#!/usr/bin/env bash
# Compile the programs for NVIDIA graphics cards.
#
# Usage: scripts/build-cuda-kernels.sh
#
# The script needs clang with the target nvptx64. It does not need the CUDA toolkit. The output is the text for the driver,
# which the Go package contains. Do the script again after a change of the sources, and commit the result.
set -euo pipefail

cd "$(dirname "$0")/../gpu/nvidia/cudafilter/kernels"
for source in *.cu; do
	clang -S -nocudalib -nocudainc --cuda-device-only -std=c++14 -Wno-c++11-narrowing -include cuda/cuda_runtime.h \
		--cuda-gpu-arch=sm_30 -O2 -o - "$source" | sed -E 's,[ \t]*//.*$,,; /^[ \t]*$/d' | gzip -9n > "${source%.cu}.ptx.gz"
done
