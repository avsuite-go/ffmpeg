# Formats

These tables show the most important formats. The commands `ffmpeg -formats`, `ffmpeg -decoders` and `ffmpeg -encoders` show all of them.

## Video

| Group | Formats | Read | Write |
| --- | --- | --- | --- |
| Current | H.264 | Yes | With [x264](x264/README.md), [NVIDIA](gpu/nvidia/README.md), [Vulkan](gpu/vulkan/README.md) or a [browser](gpu/browser/README.md) |
| | HEVC (H.265) | Yes | With [x265](x265/README.md), NVIDIA, Vulkan or a browser |
| | AV1 | Yes | With NVIDIA, Vulkan or a browser |
| | VP9 | Yes | With a browser |
| | VVC | Yes | No |
| Common | MPEG-1, MPEG-2, MPEG-4 (DivX and Xvid), H.263, H.261, Motion JPEG | Yes | Yes |
| | WMV 7 and 8, Flash, RealVideo 1 and 2 | Yes | Yes |
| | WMV 9 (VC-1), RealVideo 3, 4 and 6, VP8, VP6, VP3, Theora | Yes | No |
| Editing | ProRes, DNxHD, DNxHR, CineForm, DV | Yes | Yes |
| | Canopus HQ, Apple Intermediate Codec | Yes | No |
| | SpeedHQ, VC-2 | Yes | Yes |
| Open | Snow | Yes | Yes |
| | Dirac | Yes | No |
| Television in China | AVS | Yes | No |
| Lossless | FFV1, HuffYUV, Ut Video, MagicYUV, and uncompressed video | Yes | Yes |
| | Lagarith | Yes | No |
| Old | QuickTime Animation | Yes | Yes |
| | Cinepak, Sorenson Video 1, Microsoft Video 1, ZMBV, Flash Screen Video | Yes | Yes |
| | Indeo, Sorenson Video 3, and many screen recorders | Yes | No |
| Games | Bink, Smacker, and the videos of many old computer games and game consoles | Yes | No |

## Sound

| Group | Formats | Read | Write |
| --- | --- | --- | --- |
| Common | MP3, MP2, AAC, Opus, Vorbis, WAV and other PCM, ADPCM | Yes | Yes |
| | Windows Media Audio | Yes | Versions 1 and 2 |
| | HE-AAC, xHE-AAC | Yes | No |
| Lossless | FLAC, ALAC, WavPack, TTA, Dolby TrueHD, MLP | Yes | Yes |
| | Monkey's Audio, TAK, DSD | Yes | No |
| Film and television | AC-3, E-AC-3 (Dolby Digital), DTS | Yes | Yes |
| | Dolby AC-4 | [With a separate command](EXAMPLES.md#read-dolby-ac-4-sound) | No |
| | Dolby Atmos objects in Dolby TrueHD and E-AC-3 | With [Dolby Atmos](atmos/README.md) | No |
| | Dolby Atmos master files | No | With Dolby Atmos |
| Speech and devices | aptX, SBC, G.723.1, Nellymoser, RealAudio 14.4 | Yes | Yes |
| | AMR, Speex, G.729, GSM, ATRAC, other RealAudio, Musepack | Yes | No |
| Music | MIDI, with a SoundFont file, and the music of Doom | Yes | No |
| | Commodore 64 music (SID) | With the GPL parts | No |

The program also reads the sound of many games, telephones, dictation machines and audio books.

## Pictures

The program reads JPEG, JPEG 2000, PNG, GIF, BMP, TIFF, WebP, JPEG XL, OpenEXR, DPX, HDR, DDS, FITS, Photoshop (PSD), Amiga (IFF) and DNG pictures. It reads one picture or a numbered sequence. It writes JPEG, JPEG 2000, PNG, GIF, BMP, TIFF, WebP, JPEG XL, OpenEXR, DPX, HDR, FITS, Targa and QOI pictures, and animations in PNG, GIF, WebP and JPEG XL files.

To change pictures, use [PictureMagic](https://github.com/avsuite-go/picturemagic).

## Subtitles and captions

| Group | Formats | Read | Write |
| --- | --- | --- | --- |
| Text | SRT, WebVTT, ASS, TTML, MP4 text | Yes | Yes |
| | EBU STL, SAMI, MicroDVD, Kate, USF, Blu-ray text and other older formats | Yes | No |
| Pictures | DVD, digital television (DVB), DivX | Yes | Yes |
| | Blu-ray (PGS) | Yes | No |
| Television | Closed captions (NTSC line 21 and digital), teletext | Yes | No |

## Files

| Group | Formats | Read | Write |
| --- | --- | --- | --- |
| Common | MP4, MOV, 3GP, Matroska, WebM, AVI, Ogg, FLV | Yes | Yes |
| Television and film | MPEG transport and program streams (TS, MPG, VOB), MXF, DV | Yes | Yes |
| Windows Media and Real | ASF, WMV, WMA, RealMedia | Yes | Yes |
| Sound | WAV, FLAC, MP3, AAC, AIFF, AU, CAF, WavPack, TTA | Yes | Yes |
| Other | NUT, IVF, IAMF (immersive audio) | Yes | Yes |

The program can copy streams from one file to a different file without a change. Thus it can also move video that it cannot write itself.

## Live streams

| Protocol | Receive | Send | Usual purpose |
| --- | --- | --- | --- |
| RTMP | Yes | Yes | Large video sites |
| HLS, also with low latency | Yes | Yes | Video on web pages |
| MPEG-DASH | Yes | Yes | Video on web pages |
| Smooth Streaming, HDS | No | Yes | Older web players |
| RTSP, RTP | Yes | Yes | Network cameras and media servers |
| SRT, RIST | Yes | Yes | Connections that lose data |
| WebRTC (WHIP and WHEP) | Yes | Yes | A delay of less than one second |
| Media over QUIC, draft 23 | Yes | Yes | A short delay for very large audiences |
| TCP, UDP, TLS, HTTP | Yes | Yes | General connections |
