#!/usr/bin/env bash
# Build the C libraries that FFmpeg uses for text: FreeType, HarfBuzz, FriBidi, libunibreak and libass.
#
# Usage: scripts/build-text-libraries.sh OUTPUT_DIR
#
# OUTPUT_DIR receives static libraries and their pkg-config files.
# FreeType has the same version and options as the reference of the module freetype in avsuite-go/imagelibs.
# There is no Fontconfig. Thus the result does not depend on the fonts of the computer.
set -euo pipefail

output=${1:?usage: build-text-libraries.sh OUTPUT_DIR}
mkdir -p "$output/lib/pkgconfig" "$output/include"
output=$(cd "$output" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# -ffp-contract=off prevents fused operations, which give different results on ARM.
export CFLAGS="-O2 -DNDEBUG -ffp-contract=off -fsigned-char"
export PKG_CONFIG_LIBDIR="$output/lib/pkgconfig"

# fetch downloads an archive, checks it, and enters the directory with its source files.
#
# Parameters: NAME SHA256 URL...
fetch() {
    local name=$1 checksum=$2 url
    shift 2
    for url in "$@"; do
        if curl --fail --silent --show-error --location --retry 5 --output "$work/$name.tar" "$url" &&
            echo "$checksum  $work/$name.tar" | sha256sum --check --quiet; then
            mkdir "$work/$name"
            tar --extract --file "$work/$name.tar" --directory "$work/$name" --strip-components 1
            cd "$work/$name"
            return
        fi
    done
    return 1
}

# install configures, compiles and installs the library in the current directory, and shows the messages only after an error.
#
# Parameters: OPTION...
install() {
    local log=$PWD/build.log
    {
        ./configure --prefix="$output" --libdir="$output/lib" --enable-static --disable-shared "$@"
        make -j"$(nproc)"
        make install
    } > "$log" 2>&1 || { tail -50 "$log" >&2; exit 1; }
}

build_freetype() {
    fetch freetype 36bc4f1cc413335368ee656c42afca65c5a3987e8768cc28cf11ba775e785a5f \
        https://download.savannah.gnu.org/releases/freetype/freetype-2.14.3.tar.xz \
        https://downloads.sourceforge.net/project/freetype/freetype2/2.14.3/freetype-2.14.3.tar.xz
    install --with-zlib=yes --with-bzip2=no --with-png=no --with-harfbuzz=no --with-brotli=no
}

build_fribidi() {
    fetch fribidi 1b1cde5b235d40479e91be2f0e88a309e3214c8ab470ec8a2744d82a5a9ea05c \
        https://github.com/fribidi/fribidi/releases/download/v1.0.16/fribidi-1.0.16.tar.xz \
        https://deb.debian.org/debian/pool/main/f/fribidi/fribidi_1.0.16.orig.tar.xz
    install
}

build_unibreak() {
    fetch unibreak cc4de0099cf7ff05005ceabff4afed4c582a736abc38033e70fdac86335ce93f \
        https://github.com/adah1972/libunibreak/releases/download/libunibreak_6_1/libunibreak-6.1.tar.gz
    install
}

# HarfBuzz supplies one source file that includes all others.
build_harfbuzz() {
    fetch harfbuzz 6f6db164359a2da5a84ef826615b448b33e6306067ad829d85d5b0bf936f1bb8 \
        https://github.com/harfbuzz/harfbuzz/releases/download/12.3.2/harfbuzz-12.3.2.tar.xz \
        https://deb.debian.org/debian/pool/main/h/harfbuzz/harfbuzz_12.3.2.orig.tar.xz
    c++ $CFLAGS -DHAVE_FREETYPE -fno-exceptions -fno-rtti $(pkg-config --cflags freetype2) -c src/harfbuzz.cc -o harfbuzz.o
    ar rcs "$output/lib/libharfbuzz.a" harfbuzz.o
    mkdir -p "$output/include/harfbuzz"
    cp src/hb.h src/hb-*.h "$output/include/harfbuzz"
    cat > "$output/lib/pkgconfig/harfbuzz.pc" <<END
Name: harfbuzz
Description: HarfBuzz
Version: 12.3.2
Requires: freetype2
Libs: -L$output/lib -lharfbuzz -lstdc++ -lm
Cflags: -I$output/include/harfbuzz
END
}

build_libass() {
    fetch libass 2dca25c0e0c837ddf00b52011b3f82cac1e4ddd3ad018227806b0c2288864acc \
        https://github.com/libass/libass/releases/download/0.17.5/libass-0.17.5.tar.xz
    install --disable-fontconfig --disable-require-system-font-provider --enable-libunibreak --disable-asm
}

# FriBidi and libunibreak do not depend on other libraries, thus their builds run at the same time as the others.
pids=()
(set -e; build_freetype; build_harfbuzz) & pids+=($!)
(set -e; build_fribidi) & pids+=($!)
(set -e; build_unibreak) & pids+=($!)
for pid in "${pids[@]}"; do
    wait "$pid"
done
build_libass
