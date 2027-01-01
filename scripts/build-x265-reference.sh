#!/usr/bin/env bash
# Build the C version of FFmpeg with the C version of x265, which the x265 module is compared with.
#
# Usage: scripts/build-x265-reference.sh OUTPUT_DIR
#
# OUTPUT_DIR receives bin/ffmpeg.
# The script does nothing if OUTPUT_DIR already holds the program.
# CI uses the hash of this file as the cache key, so each change here causes a new build.
#
# The usual reference program does not contain x265, because the build needs much more time with it.
set -euo pipefail

readonly X265_COMMIT=e444744c03978c1fb4e037168967020cf2648427
readonly X265_VERSION=4.2
readonly X265_URL="https://bitbucket.org/multicoreware/x265_git.git"
readonly VERSION=9.1
# This is the same archive as in build-reference.sh.
readonly SHA256=1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433
readonly URL="https://ffmpeg.org/releases/ffmpeg-${VERSION}.tar.xz"
# Without -ffp-contract=off, the compiler joins multiplications and additions on ARM, and the results are different.
readonly FLAGS="-ffp-contract=off"

output=${1:?usage: build-x265-reference.sh OUTPUT_DIR}
mkdir -p "$output"
output=$(cd "$output" && pwd)

if [[ -x "$output/bin/ffmpeg" ]]; then
    echo "The reference build of x265 is already in $output"
    exit 0
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The commit identifies the contents, thus a checksum is not necessary.
git init --quiet "$work/x265"
cd "$work/x265"
for attempt in 1 2 3; do
    git fetch --quiet --depth 1 "$X265_URL" "$X265_COMMIT" && break
    sleep $((5 * attempt))
done
git checkout --quiet "$X265_COMMIT"
git tag --force "$X265_VERSION"
# With -ffast-math, the compiler changes the order of operations in a different way for each processor. Without this option, all
# processors give the same stream.
sed -i "s/add_definitions(-ffast-math)/add_definitions($FLAGS)/" source/CMakeLists.txt

# build_x265 compiles x265 for one number of bits. The assembly code rounds some values differently.
#
# Parameters:
#   $1: the name of the directory
#   the others: options for cmake
build_x265() {
    local directory="$work/$1"
    shift
    cmake -S "$work/x265/source" -B "$directory" -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$work/libraries" \
        -DCMAKE_POLICY_VERSION_MINIMUM=3.5 -DENABLE_ASSEMBLY=OFF -DENABLE_LIBNUMA=OFF -DENABLE_SHARED=OFF -DENABLE_CLI=OFF \
        -DCMAKE_POSITION_INDEPENDENT_CODE=ON "$@"
    cmake --build "$directory" --parallel "$(nproc)"
}

# One library contains the three numbers of bits. The library for 8 bits calls the other two.
build_x265 10bit -DHIGH_BIT_DEPTH=ON -DEXPORT_C_API=OFF
build_x265 12bit -DHIGH_BIT_DEPTH=ON -DMAIN12=ON -DEXPORT_C_API=OFF
build_x265 8bit "-DEXTRA_LIB=$work/10bit/libx265.a;$work/12bit/libx265.a" -DLINKED_10BIT=ON -DLINKED_12BIT=ON
cmake --install "$work/8bit"
ar -M <<EOF
CREATE $work/libraries/lib/libx265.a
ADDLIB $work/8bit/libx265.a
ADDLIB $work/10bit/libx265.a
ADDLIB $work/12bit/libx265.a
SAVE
END
EOF

curl --fail --silent --show-error --location --retry 3 --output "$work/ffmpeg.tar.xz" "$URL"
echo "$SHA256  $work/ffmpeg.tar.xz" | sha256sum --check
tar --extract --file "$work/ffmpeg.tar.xz" --directory "$work"
cd "$work/ffmpeg-$VERSION"

# The tests need only these components. Without the other components, the build is much faster.
PKG_CONFIG_PATH="$work/libraries/lib/pkgconfig" ./configure --prefix="$output" --enable-gpl --enable-libx265 --pkg-config-flags=--static \
    --disable-autodetect --disable-asm --disable-doc --disable-debug --disable-ffplay --disable-everything \
    --extra-cflags="$FLAGS" --enable-protocol=file,pipe --enable-indev=lavfi \
    --enable-encoder=libx265,rawvideo,wrapped_avframe --enable-decoder=hevc,rawvideo,wrapped_avframe \
    --enable-parser=hevc --enable-demuxer=hevc,mov,matroska,rawvideo \
    --enable-bsf=hevc_mp4toannexb,extract_extradata,vp9_superframe,aac_adtstoasc,av1_metadata \
    --enable-muxer=mp4,mov,matroska,mpegts,flv,hevc,nut,framemd5,rawvideo,null \
    --enable-filter=testsrc,testsrc2,noise,format,scale,null,setfield,setsar,setparams,tinterlace,select,fps,sidedata,settb,setpts,addroi
make -j"$(nproc)"
make install-progs
