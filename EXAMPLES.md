# Examples

The [README](README.md#try-it) tells you how to install the commands. `ffmpeg -h` and `ffprobe -h` show all options.

## Sound

Compress a sound without a loss, or keep 10 seconds of it:

```
ffmpeg -i in.wav out.flac
ffmpeg -ss 0:30 -t 10 -i in.wav out.wav
```

Make a sound louder and change its sample rate:

```
ffmpeg -i in.wav -af volume=2 -ar 48000 out.wav
```

Join two sounds:

```
ffmpeg -i a.wav -i b.wav -filter_complex concat=v=0:a=1 out.wav
```

Get the sound of a video:

```
ffmpeg -i in.mp4 -vn out.mp3
```

Change a MIDI file to a sound. A SoundFont file gives the sounds of the instruments:

```
ffmpeg -soundfont piano.sf2 -i song.mid song.flac
```

## Video

Make a video smaller:

```
ffmpeg -i in.mov -vf scale=1280:720 out.mp4
```

Copy a video to a different type of file, without a change of the quality:

```
ffmpeg -i in.mkv -c copy out.mp4
```

Make an animation from a part of a video:

```
ffmpeg -ss 10 -t 3 -i in.mp4 -lavfi "fps=10,scale=480:-1,split[a][b];[a]palettegen[p];[b][p]paletteuse" out.gif
```

Make a file for a video editor, with ProRes 422 HQ or with DNxHR HQ:

```
ffmpeg -i in.mp4 -c:v prores_ks -profile:v hq -c:a pcm_s16le out.mov
ffmpeg -i in.mp4 -c:v dnxhd -profile:v dnxhr_hq -pix_fmt yuv422p -c:a pcm_s16le out.mov
```

Keep a video in an archive, without a change of the pictures and the sound:

```
ffmpeg -i in.mov -c:v ffv1 -coder range_tab -g 1 -c:a flac out.mkv
```

Write a title and the time on a video:

```
ffmpeg -i in.mp4 -vf "drawtext=text='My holiday %{pts\:hms}':font=Arial:fontsize=40:fontcolor=white:borderw=2:x=(w-text_w)/2:y=h-80" out.mp4
```

Show the subtitles in the picture, for players that cannot show them:

```
ffmpeg -i in.mkv -vf "subtitles=in.mkv:force_style='FontSize=20,Outline=2'" -c:a copy out.mp4
```

Save one picture for each second of a video:

```
ffmpeg -i in.mp4 -r 1 picture-%03d.png
```

## Live streams

Publish a video as a live stream:

```
ffmpeg -re -i in.mp4 -c copy -f flv rtmp://example.com/live/key
```

Record a network camera, or a stream from a website:

```
ffmpeg -i rtsp://user:password@192.168.1.30/stream -c copy out.mkv
ffmpeg -i https://example.com/live.m3u8 -c copy out.mkv
```

Make an HLS stream for a web page. Copy the files to your web server:

```
ffmpeg -i in.mp4 -c copy -hls_time 6 -hls_playlist_type vod stream.m3u8
```

Send a video over the network, and receive it on a different computer:

```
ffmpeg -re -i in.mp4 -c copy -f mpegts udp://192.168.1.20:5000
ffmpeg -i udp://:5000 -c copy out.mkv
```

## Subtitles

Convert subtitles to a different format:

```
ffmpeg -i in.srt out.vtt
```

Get the closed captions from an H.264 video:

```
ffmpeg -f lavfi -i "movie=in.ts[out0+subcc]" -map 0:1 captions.srt
```

Put the subtitle pictures of a Blu-ray disc, a DVD or a TV recording on the video:

```
ffmpeg -i in.mkv -filter_complex "[0:v][0:s]overlay" out.mp4
```

## Information

Show information about a file, as text or as JSON:

```
ffprobe -show_format -show_streams in.mp4
ffprobe -show_streams -of json in.mp4
```

## Commands that need the GPL parts

Get the source code, and build the command that includes the GPL parts:

```
git clone https://github.com/avsuite-go/ffmpeg
cd ffmpeg
GOEXPERIMENT=simd go build -o ffmpeg-gpl ./gpl/cmd/ffmpeg
```

Write H.264 video, which almost all devices can play:

```
./ffmpeg-gpl -i in.mov -crf 20 out.mp4
```

Write H.265 video, which makes smaller files. Apple devices need the part `-tag:v hvc1`:

```
./ffmpeg-gpl -i in.mov -c:v libx265 -crf 24 -tag:v hvc1 out.mp4
```

Convert a Dolby Vision video to a video that shows the correct colors on usual screens:

```
./ffmpeg-gpl -i in.mp4 -vf dolbyvision,scale=out_primaries=bt709:out_transfer=bt709:out_color_matrix=bt709,format=yuv420p out.mp4
```

Change the music of a Commodore 64 game to a sound:

```
./ffmpeg-gpl -song_duration 60 -i game.sid game.flac
```

## Commands that need the Dolby Atmos part

Get the source code, and build the command that includes the [Dolby Atmos part](atmos/README.md):

```
git clone https://github.com/avsuite-go/ffmpeg
cd ffmpeg
GOEXPERIMENT=simd go build -o ffmpeg-atmos ./atmos/cmd/ffmpeg
```

Convert the Dolby Atmos sound of a film for a 5.1.4 set of loudspeakers. Use `truehd_atmos` for a Blu-ray disc, and `eac3_atmos` for Dolby Digital Plus:

```
./ffmpeg-atmos -c:a truehd_atmos -i film.mkv -map 0:a:0 -af atmosrender=5.1.4 film.wav
```

## Read Dolby AC-4 sound

Some recordings of television and streaming services have this sound. It needs a different command, because its licence is version 3 of the GPL. Get the source code, and build the command:

```
git clone https://github.com/avsuite-go/ffmpeg
cd ffmpeg
GOEXPERIMENT=simd go build -o ffmpeg-gpl3 ./gpl3/cmd/ffmpeg
```

Change the sound to AAC, and keep the video:

```
./ffmpeg-gpl3 -i tv.mp4 -c:v copy -c:a aac out.mp4
```
