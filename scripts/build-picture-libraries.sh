#!/usr/bin/env bash
# Build the C libraries that FFmpeg uses for pictures and colors: libwebp, OpenJPEG and Little CMS.
#
# Usage: scripts/build-picture-libraries.sh OUTPUT_DIR
#
# OUTPUT_DIR receives static libraries and their pkg-config files.
# The libraries have the same versions and options as the references of the modules webp, openjpeg and lcms in avsuite-go/imagelibs.
# There is no libjxl, because the files of the Go module jxl are not equal to those of libjxl.
set -euo pipefail

output=${1:?usage: build-picture-libraries.sh OUTPUT_DIR}
mkdir -p "$output/lib/pkgconfig" "$output/include"
output=$(cd "$output" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# -ffp-contract=off prevents fused operations, which give different results on ARM.
readonly FLAGS=(-O2 -DNDEBUG -ffp-contract=off -fsigned-char)

# fetch downloads one commit of a Git repository, and enters its directory. The commit identifies the contents, thus a checksum is
# not necessary.
#
# Parameters: NAME URL COMMIT
fetch() {
    git init --quiet "$work/$1"
    cd "$work/$1"
    for attempt in 1 2 3; do
        git fetch --quiet --depth 1 "$2" "$3" && break
        sleep $((5 * attempt))
    done
    git checkout --quiet "$3"
}

# package writes a pkg-config file.
#
# Parameters: NAME VERSION LIBRARIES [INCLUDE_DIR]
package() {
    cat > "$output/lib/pkgconfig/$1.pc" <<END
Name: $1
Description: $1
Version: $2
Libs: -L$output/lib $3
Cflags: -I${4:-$output/include}
END
}

# archive compiles source files, and puts them into a static library.
#
# Parameters: LIBRARY SOURCE... -- OPTION...
archive() {
    local library=$1 sources=()
    shift
    while [[ $1 != -- ]]; do
        sources+=("$1")
        shift
    done
    shift
    mkdir -p "$work/objects/$library"
    (cd "$work/objects/$library" && printf '%s\n' "${sources[@]}" | xargs -P "$(nproc)" -n 8 cc "${FLAGS[@]}" "$@" -c)
    ar rcs "$output/lib/lib$library.a" "$work/objects/$library"/*.o
}

# HAVE_CONFIG_H with an empty config.h selects the plain C code, because the vector code is different on each processor.
build_webp() {
    fetch webp https://github.com/webmproject/libwebp 4fa21912338357f89e4fd51cf2368325b59e9bd9 # Version 1.6.0
    : > src/webp/config.h
    archive webp "$PWD"/src/{dec,demux,dsp,enc,mux,utils}/*.c "$PWD"/sharpyuv/*.c -- -DHAVE_CONFIG_H -I"$PWD" -I"$PWD/src"
    mkdir -p "$output/include/webp"
    cp src/webp/*.h "$output/include/webp"
    package libwebp 1.6.0 "-lwebp -lm"
    package libwebpmux 1.6.0 "-lwebp -lm"
}

build_openjpeg() {
    fetch openjpeg https://github.com/uclouvain/openjpeg bbbe3a092256511ec9056a7ad204f9db42a87264 # Version 2.5.4
    cmake -S . -B build -DCMAKE_BUILD_TYPE=None -DBUILD_SHARED_LIBS=OFF -DBUILD_CODEC=OFF -DCMAKE_C_FLAGS="${FLAGS[*]}" \
        -DCMAKE_INSTALL_PREFIX="$output" -DCMAKE_INSTALL_LIBDIR=lib > build.log
    cmake --build build --parallel "$(nproc)" --target install >> build.log || { tail -50 build.log >&2; exit 1; }
}

# The mathematical functions of the C library are not the same on all computers. Thus Little CMS uses those of ARM, as its Go version
# does. They get other names here, because FFmpeg must continue to use the usual functions.
build_lcms() {
    fetch routines https://github.com/ARM-software/optimized-routines 864fb5e16e6fea44e74fd0f05bcd334e5d38c7ed # Version 24.01
    local math=$PWD/math name sources=() names=()
    for name in pow exp log pow_log_data exp_data log_data math_err; do
        sources+=("$math/$name.c")
    done
    fetch lcms https://github.com/mm2/Little-CMS 7717fce0d85447ef3b2df0cca2e99207c15eeecd # Version 2.20
    archive lcms2 "${sources[@]}" "$PWD"/src/*.c -- -DHAVE_FAST_FMA=0 -DHAVE_FAST_ROUND=0 -DUSE_GLIBC_ABI=0 \
        -fno-builtin-pow -fno-builtin-exp -fno-builtin-log -I"$math/include" -I"$PWD/include"
    for name in pow exp log; do
        names+=(--redefine-sym "$name=lcms_$name")
    done
    objcopy "${names[@]}" "$output/lib/liblcms2.a"
    cp include/*.h "$output/include"
    package lcms2 2.20 "-llcms2 -lm"
}

# The libraries do not depend on each other, thus their builds run at the same time.
pids=()
for library in webp openjpeg lcms; do
    (set -e; "build_$library") & pids+=($!)
done
for pid in "${pids[@]}"; do
    wait "$pid"
done
