#!/usr/bin/env bash
# Build the original programs for the speed dashboard, with all of their assembly code and threads.
#
# Usage: scripts/build-speed-originals.sh OUTPUT_DIR
#
# OUTPUT_DIR receives bin/ffmpeg and bin/magick. The script does not build a program that is already there.
#
# Do not measure the speed with the other reference builds. They have a different purpose: to give the same results on each
# processor. Thus the builds of x264 and x265 have no assembly code, and the build of ImageMagick has no assembly code and no OpenMP.
#
# ImageMagick uses the usual libraries of the system. On Ubuntu 24.04, install these packages: nasm cmake meson ninja-build
# libjpeg-turbo8-dev libpng-dev libwebp-dev libopenjp2-7-dev liblcms2-dev libfreetype-dev libtiff-dev
set -euo pipefail

# These are the same versions as in the scripts for the other reference builds.
readonly FFMPEG_VERSION=9.1
readonly FFMPEG_SHA256=1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433
readonly X264_COMMIT=b35605ace3ddf7c1a5d67a2eb553f034aef41d55
readonly X265_COMMIT=e444744c03978c1fb4e037168967020cf2648427        # 4.2
readonly DAV1D_COMMIT=fea5342874fecce9020b0580073962b1e4999b15        # 1.6.0
readonly IMAGEMAGICK_COMMIT=78c281cbc555634425fc09879061b6529f5201c7 # 7.1.2-39

output=${1:?usage: build-speed-originals.sh OUTPUT_DIR}
mkdir -p "$output/bin"
output=$(cd "$output" && pwd)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Get one commit of a Git repository. The hash of the commit identifies the contents.
#
# Parameters: DIRECTORY URL COMMIT
get_commit() {
    git init --quiet "$1"
    git -C "$1" fetch --quiet --depth 1 "$2" "$3"
    git -C "$1" checkout --quiet FETCH_HEAD
}

# Build FFmpeg with dav1d for AV1, x264 for H.264 and x265 for H.265, as the usual packages do.
build_ffmpeg() {
    get_commit "$work/x264" https://code.videolan.org/videolan/x264.git "$X264_COMMIT"
    get_commit "$work/dav1d" https://code.videolan.org/videolan/dav1d.git "$DAV1D_COMMIT"
    (cd "$work/x264" && ./configure --prefix="$work/libraries" --enable-static --enable-pic --disable-cli --disable-opencl &&
        make -j"$(nproc)" install-lib-static)
    # The measurements need only pictures with 8 bits.
    get_commit "$work/x265" https://bitbucket.org/multicoreware/x265_git.git "$X265_COMMIT"
    git -C "$work/x265" tag 4.2 # Without a version, x265 does not install the file for pkg-config.
    cmake -S "$work/x265/source" -B "$work/x265/build" -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$work/libraries" \
        -DCMAKE_POLICY_VERSION_MINIMUM=3.5 -DENABLE_LIBNUMA=OFF -DENABLE_SHARED=OFF -DENABLE_CLI=OFF
    cmake --build "$work/x265/build" --parallel "$(nproc)"
    cmake --install "$work/x265/build"
    meson setup "$work/dav1d/build" "$work/dav1d" --buildtype release --default-library static --prefix "$work/libraries" \
        --libdir lib -Denable_tools=false -Denable_tests=false
    ninja -C "$work/dav1d/build" install

    curl --fail --silent --show-error --location --retry 3 --output "$work/ffmpeg.tar.xz" \
        "https://ffmpeg.org/releases/ffmpeg-$FFMPEG_VERSION.tar.xz"
    echo "$FFMPEG_SHA256  $work/ffmpeg.tar.xz" | sha256sum --check
    tar --extract --file "$work/ffmpeg.tar.xz" --directory "$work"
    cd "$work/ffmpeg-$FFMPEG_VERSION"
    PKG_CONFIG_PATH="$work/libraries/lib/pkgconfig" ./configure --prefix="$output" --enable-gpl --enable-libx264 --enable-libx265 --enable-libdav1d \
        --pkg-config-flags=--static --disable-autodetect --enable-zlib --enable-bzlib --disable-doc --disable-ffplay --disable-debug
    make -j"$(nproc)"
    make install-progs
}

# Build ImageMagick with OpenMP and with the libraries of the system.
build_imagemagick() {
    get_commit "$work/imagemagick" https://github.com/ImageMagick/ImageMagick.git "$IMAGEMAGICK_COMMIT"
    cd "$work/imagemagick"
    ./configure --prefix="$output" --quiet --with-quantum-depth=16 --enable-hdri --enable-openmp \
        --disable-shared --enable-static --disable-docs --disable-opencl --without-modules --without-perl --without-magick-plus-plus --without-x
    make --silent -j"$(nproc)"
    make --silent install
}

[[ -x "$output/bin/ffmpeg" ]] || (build_ffmpeg)
[[ -x "$output/bin/magick" ]] || (build_imagemagick)
"$output/bin/ffmpeg" -hide_banner -version
"$output/bin/magick" -version
