#!/usr/bin/env bash
# Compares the speed of the port with FFmpeg on this machine, with one thread, and shows the hot functions of the port.
#
# Usage: run.sh REFERENCE MEDIA_DIR. The program p is the port.
set -uo pipefail
root=$(cd "$(dirname "$0")/.." && pwd); ref=$1; m=$2; w=$(mktemp -d)
mkdir -p "$m"; cd "$m"
get() { # URL-name, bytes, output
  [[ -s $3 ]] || curl -sSL --retry 3 "https://media.xiph.org/video/derf/y4m/$1.y4m" | head -c "$2" > "$3" || true; }
if [[ ! -f done ]]; then
  sudo apt-get update -qq; sudo apt-get install -y -qq ffmpeg x265 svt-av1 aom-tools >/dev/null
  get pedestrian_area_1080p25 189734967 ped.y4m & get old_town_cross_420_720p50 138240000 town.y4m & wait
  E="/usr/bin/ffmpeg -v error -y"; ls -la
  $E -i ped.y4m -frames:v 60 -c:v libx264 -crf 23 ped.h264
  $E -i town.y4m -frames:v 100 -c:v libx264 -b:v 5M town.h264
  $E -i ped.y4m -frames:v 60 -c:v libvpx-vp9 -b:v 4M -deadline realtime -cpu-used 5 -row-mt 1 -threads 4 ped.webm
  $E -i town.y4m -frames:v 60 -c:v libvpx-vp9 -b:v 3M -deadline realtime -cpu-used 5 -row-mt 1 -threads 4 town.webm
  $E -i ped.y4m -frames:v 60 -c:v libx265 -b:v 2500k ped.265
  $E -i town.y4m -frames:v 40 -pix_fmt yuv420p10le -c:v libx265 -b:v 3M town10.265
  $E -i ped.y4m -frames:v 60 -c:v libsvtav1 -preset 6 -crf 32 ped.ivf
  $E -i town.y4m -frames:v 40 -pix_fmt yuv420p10le -c:v libsvtav1 -preset 6 -crf 30 town10.ivf
  $E -i ped.y4m -frames:v 60 -c:v mpeg2video -b:v 20M ped.m2v
  $E -i town.y4m -frames:v 50 -c:v rawvideo -pix_fmt yuv420p town50.yuv
  $E -f lavfi -i "anoisesrc=a=0.3:d=60:c=pink,aformat=channel_layouts=stereo" -c:a aac -b:a 160k a.m4a
  $E -i a.m4a -c:a libopus -b:a 128k a.opus
  rm -f ped.y4m town.y4m; touch done
fi
ls -la
sudo apt-get install -y -qq dav1d >/dev/null 2>&1
lscpu | head -30
cd "$root"
printf '{"Replace":{"%s":"%s"}}' "$root/internal/ffmpeg/main.go" "$w/main.go" > "$w/overlay.json"; cp .armbench/main_prof.txt "$w/main.go"
go build -overlay "$w/overlay.json" -o "$w/v" ./cmd/ffmpeg || exit 1
go build -tags ffasm -overlay "$w/overlay.json" -o "$w/p" ./cmd/ffmpeg || exit 1
GOEXPERIMENT=nosimd go build -overlay "$w/overlay.json" -o "$w/plain" ./cmd/ffmpeg || exit 1
cd "$m"; export GOMAXPROCS=1
t() { # The shortest user and system time of 5 runs, in ms
  local TIMEFORMAT="%U %S"; for _ in 1 2 3 4 5 6 7; do { time taskset -c 2 "$@" </dev/null >/dev/null 2>"$w/err"; } 2>&1; done | awk '{x=($1+$2)*1000; if(NR==1||x<b)b=x} END{printf "%d",b}'; }
R="-f rawvideo -s 1280x720 -r 25 -pix_fmt yuv420p -i town50.yuv"
while IFS='|' read -r name args; do
  case $name in
    av1*) i=${args#-i }; d="dav1d --threads 1 -q -i $i --muxer null -o -"; c=$(t $d --cpumask 0); a=$(t $d) ;;
    *) c=$(t $ref -cpuflags 0 -v error -threads 1 $args -threads 1 -f null -); a=$(t $ref -v error -threads 1 $args -threads 1 -f null -) ;;
  esac
  v=$(t "$w/v" -v error -threads 1 $args -threads 1 -f null -); s=$(t "$w/p" -v error -threads 1 $args -threads 1 -f null -); err=$(head -c 200 "$w/err")
  n=$(t "$w/plain" -v error -threads 1 $args -threads 1 -f null -)
  echo "RESULT $name C $c Casm $a vector $v asm $s plain $n $err"
  CPUPROF=$w/$name.prof "$w/p" -v error -threads 1 $args -threads 1 -f null - </dev/null 2>/dev/null
  go tool pprof -top -nodecount=45 "$w/p" "$w/$name.prof" 2>/dev/null | sed "s/^/PROF $name /"
done <<L
h264_ped|-i ped.h264
h264_town|-i town.h264
vp9_ped|-i ped.webm
vp9_town|-i town.webm
hevc_ped|-i ped.265
hevc_town10|-i town10.265
av1_ped|-i ped.ivf
av1_town10|-i town10.ivf
mpeg2dec|-i ped.m2v
mpeg1enc|$R -c:v mpeg1video -b:v 5M
mpeg2enc|$R -c:v mpeg2video -b:v 5M
mpeg4enc|$R -c:v mpeg4 -bf 2 -b:v 5M
mpeg4qpel|$R -c:v mpeg4 -bf 2 -flags +qpel -b:v 5M
scale|$R -vf scale=1920:1080
aac|-i a.m4a
opus|-i a.opus
aacenc|-i a.m4a -c:a aac -b:a 128k
L
