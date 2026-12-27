#!/usr/bin/env bash
# Make the files that the speed dashboard uses as input.
#
# Usage: scripts/make-speed-clips.sh OUTPUT_DIR
#
# The video is "Pedestrian area" from the test collection of Xiph.org: 240 frames of 1920x1080 pixels from a camera.
# The script needs an ffmpeg program with the encoders libx264, libx265, libsvtav1, libvpx-vp9 and libmp3lame. The packages of
# most Linux systems have them. FFMPEG gives a different program. The script does not make a file that is already there.
set -euo pipefail

readonly SOURCE=https://media.xiph.org/video/derf/y4m/pedestrian_area_1080p25.y4m
readonly FRAMES=240
readonly HEADER=60 FRAME=$((1920 * 1080 * 3 / 2 + 6)) # The bytes of the file header, and of a frame with its own header.
readonly VVC=https://fate-suite.ffmpeg.org/vvc-conformance/APSLMCS_D_1.bit # 32 frames of 1920x1080 pixels, 10 bits

output=${1:?usage: make-speed-clips.sh OUTPUT_DIR}
mkdir -p "$output"
cd "$output"

# Run ffmpeg and give the file its name only when it is complete.
#
# Parameters: FILE ARGUMENTS...
make_file() {
    local file=$1
    shift
    [[ -f "$file" ]] && return
    "${FFMPEG:-ffmpeg}" -v error -y -nostdin "$@" "part-$file"
    mv "part-$file" "$file"
}

if [[ ! -f source.y4m ]]; then
    curl --fail --silent --show-error --retry 3 --range "0-$((HEADER + FRAMES * FRAME - 1))" --output part-source.y4m "$SOURCE"
    mv part-source.y4m source.y4m
fi
if [[ ! -f vvc.bit ]]; then
    curl --fail --silent --show-error --retry 3 --output part-vvc.bit "$VVC"
    mv part-vvc.bit vvc.bit
fi

readonly RATE=(-b:v 8M)
make_file h264.mp4 -i source.y4m -c:v libx264 "${RATE[@]}" &
make_file hevc.mp4 -i source.y4m -c:v libx265 -x265-params log-level=error "${RATE[@]}" &
make_file av1.mp4 -i source.y4m -c:v libsvtav1 -preset 8 "${RATE[@]}" &
make_file vp9.webm -i source.y4m -c:v libvpx-vp9 -deadline realtime -cpu-used 5 -row-mt 1 -tile-columns 2 "${RATE[@]}" &
make_file mpeg2.ts -i source.y4m -c:v mpeg2video -bf 2 -b:v 20M &
# Ten minutes of sound with music-like and noise-like parts.
sound="aevalsrc='0.3*sin(2*PI*220*t*(1+0.2*sin(t)))+0.2*sin(2*PI*1760*t)*sin(3*t)+0.05*(random(0)-0.5)|0.3*sin(2*PI*330*t)+0.05*(random(1)-0.5)':s=48000:d=600"
make_file sound.wav -f lavfi -i "$sound" -c:a pcm_s16le
make_file sound.m4a -i sound.wav -c:a aac -b:a 192k &
make_file sound.mp3 -i sound.wav -c:a libmp3lame -b:a 192k &
make_file sound.flac -i sound.wav -c:a flac &
make_file photo.ppm -i source.y4m -frames:v 1 -pix_fmt rgb24 &
wait
make_file photo.jpg -i photo.ppm -q:v 2 &
make_file photo.png -i photo.ppm &
wait
