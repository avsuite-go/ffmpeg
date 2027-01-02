# Technical details

The port follows FFmpeg 9.1. The C version of that release decides if the port is correct.

## Modules

One repository contains several Go modules. The file `go.work` connects them.

| Directory | Contents | Licence |
| --- | --- | --- |
| `.` | Core: all LGPL components | LGPL 2.1 or later |
| `gpl` | Components that need `--enable-gpl` in FFmpeg | GPL 2 or later |
| `gpl3` | Components that need version 3 of the GPL: the decoder for Dolby AC-4 | GPL 3 or later |
| `sox` | Go port of SoX. Refer to [sox/DETAILS.md](sox/DETAILS.md) | GPL 2 or later |
| `sox/dolby` | The SoX effects for Dolby noise reduction | GPL 2 only |
| `x264` | Go port of x264, which registers as `libx264`. Refer to [x264/DETAILS.md](x264/DETAILS.md) | GPL 2 or later |
| `x265` | Go port of x265, which registers as `libx265`. Refer to [x265/DETAILS.md](x265/DETAILS.md) | GPL 2 or later |
| `atmos` | The objects of Dolby Atmos. Refer to [atmos/DETAILS.md](atmos/DETAILS.md) | Apache 2.0 |
| `wrappers/*` | Connections to external libraries. One module for each library | Depends on the library |
| `gpu/*` | Hardware acceleration. One module for each GPU interface. Refer to [gpu/nvidia/DETAILS.md](gpu/nvidia/DETAILS.md) for NVIDIA graphics cards, and to [gpu/vulkan/DETAILS.md](gpu/vulkan/DETAILS.md) for Vulkan | LGPL 2.1 or later |
| `tools` | Programs for development and CI | LGPL 2.1 or later |

Obey these rules:

- The core module must not import another module in this repository, and must not use cgo.
- To add a module, make its `go.mod` file and add its directory to `go.work`. CI then finds it automatically.
- Core packages use the FFmpeg library names without `lib`. For example, `avutil/adler32` is the port of `libavutil/adler32.c`.

## Build and test

The library supports only 64-bit processors. Install the Go version that `go.work` gives. Then use these commands:

| Command | Function |
| --- | --- |
| `make build` | Build all modules |
| `make test` | Examine and test all modules |
| `make test-reference` | Test all modules and compare them with the C version |
| `make test-sox` | Compare the SoX effects with the C version of SoX |
| `make test-plugins` | Compare the SoX effects that use plugins with the C version. This needs a C compiler |
| `make test-x264` | Compare the H.264 encoder with the C version of x264 |
| `make test-x265` | Compare the H.265 encoder with the C version of x265 |
| `make bench` | Run the benchmarks |
| `make parity` | Check the parity ledger and show the report |
| `make speed` | Write the [speed dashboard](speed/README.md) again from its results. [speed/DETAILS.md](speed/DETAILS.md) tells you how to measure |

`make test-reference` builds the C version on the first run. This took 4 minutes on 4 processor cores. It needs a C compiler, `nasm`, `cmake`, `git`, `objcopy`, and the zlib and bzip2 development files. The script makes three small corrections in the C source. They make the results on ARM the same as those on x86 for incorrect or very small video. The comments in `scripts/build-reference.sh` explain them.

## Packages

| Package | Contents |
| --- | --- |
| `avutil` | Buffers, frames, sample formats, pixel formats, channel layouts, times and metadata |
| `avcodec` | The interfaces for decoders, encoders, parsers and bitstream filters, and their registries |
| `avcodec/bsf` | The bitstream filters that operate on all codecs, the filters for subtitles and PCM samples, and the filters that change H.264, HEVC and VVC packets to units with start codes or find their headers |
| `avcodec/pcm`, `avcodec/flac`, `avcodec/mpegaudio`, `avcodec/rawvideo` | The codecs. `mpegaudio` has the decoders for MP1, MP2, MP3 and MP3 in MPEG-4 (up to 8 channels), and the MP2 encoders |
| `avcodec/lame` | The MP3 encoder `libmp3lame`. It is a port of LAME 3.100, and does not need the C library |
| `avcodec/ac3` | The decoders and the encoders for AC-3 and E-AC-3, with floating-point and fixed-point numbers, the parser, and the bitstream filter `eac3_core` |
| `avcodec/dca` | The decoder for DTS, DTS-HD and DTS Express, the encoder for DTS, the parser, and the bitstream filter `dca_core`. Each part of a stream has its own files: the core (`core*.go`), the lossless extension (`lossless*.go`) and DTS Express (`express*.go`) |
| `avcodec/aac` | The decoders for AAC, HE-AAC and USAC (xHE-AAC) with floating-point numbers, the decoders for AAC and HE-AAC with fixed-point numbers, the decoder for LATM, the encoder for AAC, the parsers, and the bitstream filter `aac_adtstoasc` |
| `avcodec/adpcm` | The ADPCM decoders and encoders, for WAV and QuickTime files and for many games. `internal/adpcm` has the parts that all of them use. A codec is an entry in a table, and it gives only the functions that are different |
| `avcodec/adx`, `avcodec/g722`, `avcodec/g726` | The decoders and the encoders for ADX, G.722 and G.726, and the parser for ADX |
| `avcodec/g723`, `avcodec/g728`, `avcodec/g729`, `avcodec/gsm`, `avcodec/ilbc` | The decoders for the speech codecs of telephone networks: G.723.1, G.728 (also RealAudio 28.8), G.729 (also the ACELP codec of Sipro Lab), GSM and iLBC, the parsers for G.723.1, G.729 and GSM, and the encoder for G.723.1 |
| `avcodec/amr`, `avcodec/evrc`, `avcodec/qcelp` | The decoders for the speech codecs of mobile phones: AMR-NB, AMR-WB, EVRC and QCELP, and the parser for AMR |
| `avcodec/speex`, `avcodec/sipr`, `avcodec/ra144`, `avcodec/truespeech`, `avcodec/wmavoice`, `avcodec/dss` | The decoders for more speech codecs: Speex, RealAudio SIPR and 14.4, TrueSpeech, Windows Media Voice and the Digital Speech Standard. `ra144` also has the encoder for RealAudio 14.4 |
| `avcodec/siren`, `avcodec/comfortnoise` | The decoders for Siren and MSN Siren, and the decoder and the encoder for the noise in the pauses of a call (RFC 3389) |
| `avcodec/alac`, `avcodec/tta`, `avcodec/ape`, `avcodec/wavpack` | The decoders for the lossless formats ALAC, True Audio, Monkey's Audio and WavPack, and the encoders for ALAC, True Audio and WavPack. `ape` reads all versions of its format. `wavpack` also reads hybrid files, floating-point samples and DSD |
| `avcodec/mlp` | The decoders and the encoders for MLP and Dolby TrueHD, the parser, and the bitstream filter `truehd_core`. The files of the encoder have the steps in their names: the analysis of the samples (`encoderanalysis.go`), the selection of the codes (`encodercoding.go`) and the syntax (`encoderwriter.go`) |
| `avcodec/tak`, `avcodec/als`, `avcodec/ralf` | The decoders for the lossless formats TAK, MPEG-4 ALS and RealAudio Lossless, and the parser for TAK. `tak.ParseInfo` reads the properties of a stream for a demuxer |
| `avcodec/lossless` | The decoders for rare lossless formats: A-pac, Bonk, OSQ, RKA, Shorten and WavArc |
| `avcodec/dsd` | The decoders for DSD, the format of the Super Audio CD, and for its lossless compression, DST. The encoder `dsd_msbf` writes the bits of DSD audio again |
| `avcodec/wma` | The decoders for Windows Media Audio 1 and 2, WMA Pro and WMA Lossless, the decoders for the Xbox formats XMA 1 and XMA 2, the parser for XMA, and the encoders for Windows Media Audio 1 and 2. WMA Pro, WMA Lossless and XMA have the same types for packets (`packets`) and for the division of a frame into tiles (`tiling`) |
| `avcodec/atrac`, `avcodec/atrac9` | The decoders for ATRAC1, ATRAC3, ATRAC3+ and ATRAC9, the codecs of the MiniDisc and of the PlayStation |
| `avcodec/cook`, `avcodec/musepack`, `avcodec/qdesign`, `avcodec/twinvq`, `avcodec/on2avc`, `avcodec/imc`, `avcodec/nellymoser` | The decoders for music codecs with transforms: Cook (RealAudio), Musepack 7 and 8, QDesign Music 1 and 2, TwinVQ and MetaSound, On2 AVC, the Intel codecs IMC and IAC, and Nellymoser. `nellymoser` also has the encoder. `musepack` and `qdesign` use the synthesis filter of `mpegaudio` |
| `avcodec/sbc`, `avcodec/aptx` | The decoders and the encoders for the Bluetooth codecs SBC, aptX and aptX HD, and the parser for SBC |
| `avcodec/dolbye`, `avcodec/discpcm` | The decoder and the parser for Dolby E, and the decoders for the PCM samples of Blu-ray, DVD-Video, DVD-Audio, SMPTE 302M and LXF. `discpcm` also has the encoders for Blu-ray, DVD-Video and SMPTE 302M |
| `avcodec/binkaudio`, `avcodec/hca`, `avcodec/dpcm`, `avcodec/simpleaudio` | The decoders for the sound of games and of old computers. `dpcm` has the codecs that keep the difference between two samples. `simpleaudio` has the codecs without parts in common, such as Interplay ACM, MACE, QOA and DFPWM. The packages also have the encoders for id RoQ and DFPWM |
| `avcodec/null` | The decoders and the encoders `anull` and `vnull`, which discard all data |
| `avcodec/ftr` | The decoder and the parser for FTR Voice. Each channel is an AAC stream |
| `avcodec/wavesynth` | The decoder `ffwavesynth`, which makes sounds from a description. FFmpeg uses it for its tests |
| `avcodec/midi` | The decoder `midi`, which plays MIDI messages with the sounds of a SoundFont file. [Music](#music) describes it |
| `avcodec/vorbis` | The encoder, the decoder and the parser for Vorbis |
| `avcodec/opus` | The encoder, the decoder and the parser for Opus, and the filter that changes the gain. The encoder uses only CELT. The files with `silk` contain the method for voices, and the files with `celt` the method for music. The type `celtFrame` contains the parts of CELT that a decoder and an encoder have in common |
| `avcodec/vpx` | The parsers and the headers of VP8 and VP9, which the containers need. It also has the arithmetic decoder of VP5 to VP9, the syntax of all headers for `avcodec/cbs`, and the bitstream filters for VP9 |
| `avcodec/cbs` | The reader and the writer for coded headers, and the bitstream filters `trace_headers` and `filter_units`, which use them |
| `avcodec/av1` | The syntax of all AV1 headers for `avcodec/cbs`, the parser, and the bitstream filters `av1_metadata`, `av1_frame_merge` and `av1_frame_split` |
| `avcodec/reorder` | The bitstream filter `dts2pts`, which calculates the presentation times from the order of the pictures. `avcodec/h264` and `avcodec/hevc` find this order |
| `avcodec/dovi` | The metadata of Dolby Vision: a reader and a writer for the RPUs, the configuration of a stream, and the conversion of the pixels to HDR10 colors. The bitstream filters `dovi_rpu` and `dovi_split` in `avcodec/bsf`, the decoders for HEVC and AV1, and the filter `dolbyvision` use it |
| `avcodec/h2645` | The parts of the syntax that H.264, HEVC and VVC have in common: the units of a packet, the messages, and the usability information |
| `avcodec/nal`, `avcodec/mpeg4audio` | The parts of these streams that the containers need: units with start codes (H.264, HEVC, VVC), and the configuration of AAC |
| `avcodec/h264` | The decoder for H.264 also has the profiles with 10 bits, 4:2:2 and 4:4:4, and fields. [The H.264 decoder](#the-h264-decoder) describes its parts. The parser, the syntax of the headers and the filters are in the same package |
| `avcodec/hevc` | The decoder for HEVC with 8, 10 and 12 bits, and the formats 4:0:0, 4:2:0, 4:2:2 and 4:4:4. [The HEVC decoder](#the-hevc-decoder) describes its parts. The parser, the syntax of the headers and the filters are in the same package |
| `avcodec/vvc` | The decoder for VVC with 8, 10 and 12 bits, and the formats 4:0:0, 4:2:0, 4:2:2 and 4:4:4. [The VVC decoder](#the-vvc-decoder) describes its parts. The parser, the syntax of the headers and the filters are in the same package |
| `avcodec/cabac` | The arithmetic decoder of H.264 and HEVC. On amd64 and arm64, it has assembly for the positions, the flags and the levels of the coefficients. On amd64, it also has assembly for one symbol |
| `avcodec/vp3` | The decoders for VP3, VP4 and Theora, and the parser for these codecs and VP6 |
| `avcodec/vp6` | The decoders for VP5 and VP6, also with an alpha channel. The interface `version` contains the steps that are different for each format |
| `avcodec/vp8` | The decoders for VP7 and VP8. The interface `version` contains the steps that are different for each format |
| `avcodec/vp9` | The decoder for VP9 with all profiles: 8, 10 and 12 bits, and the formats 4:2:0, 4:2:2, 4:4:0, 4:4:4 and RGB. [The VP9 decoder](#the-vp9-decoder) describes its parts |
| `avcodec/mpegvideo` | The decoders for MPEG-1, MPEG-2 and IPU video, and the parsers for these codecs. It also has the syntax of all headers for `avcodec/cbs`, and the bitstream filters `mpeg2_metadata` and `imxdump`. [The MPEG-1 and MPEG-2 decoder](#the-mpeg-1-and-mpeg-2-decoder) describes its parts |
| `avcodec/dav1d` | The decoder `libdav1d` for AV1 with all profiles: 8, 10 and 12 bits, and the formats 4:0:0, 4:2:0, 4:2:2, 4:4:4 and RGB. It is a port of dav1d, the library that FFmpeg uses for AV1. [The AV1 decoder](#the-av1-decoder) describes its parts |
| `avcodec/mpegenc` | The encoders for MPEG-1, MPEG-2 and MPEG-4 video, and for the formats with the same structure: H.261, H.263, Flash video, RealVideo 1 and 2, the MPEG-4 versions of Microsoft, WMV 1 and 2, motion JPEG, AMV and SpeedHQ. [The MPEG video encoders](#the-mpeg-video-encoders) describes their parts |
| `avcodec/mpegdec` | The decoders for MPEG-4 part 2 and for the formats with the same structure: H.261, H.263, Flash video, RealVideo 1 and 2, the MPEG-4 versions of Microsoft, and WMV 7 and 8. The interface `format` has the steps that are different for each format |
| `avcodec/rv34`, `avcodec/rv60` | The decoders for RealVideo 3 and 4, and for RealVideo 6. The package `avcodec/realvideo` has the codes that they have in common. The tests make random streams and compare them with FFmpeg |
| `avcodec/cavs` | The decoder and the parser for Chinese AVS video (AVS1-P2, Jizhun profile). One filter with a vector version calculates the pixels between two rows and two columns. As in FFmpeg, there is no weighted prediction, and pictures with separate fields use the rules for frames. |
| `avcodec/dirac` | The decoder and the parser for Dirac and VC-2 (SMPTE ST 2042), and the encoder for VC-2. It reads the core syntax, the low-delay syntax and the high-quality syntax with 8, 10 or 12 bits. The planes are independent, and the decoder calculates them at the same time. The filters and the wavelet transforms have vector versions. As in FFmpeg, the weights of a reference apply two times to most columns of a block. Pictures with references must have 8 bits |
| `avcodec/snow` | The decoder and the encoder for Snow, the wavelet codec of FFmpeg. The decoder reads all chroma formats, lossless pictures, and motion with up to 8 references. The decoder calculates the planes at the same time. The filters and the wavelet transforms have vector versions |
| `avcodec/intrax8` | The decoder for the J-pictures of WMV 8 and 9. These are intra pictures with a prediction from the adjacent pixels |
| `avcodec/vc1` | The decoders for VC-1 and WMV 9, and for the two versions of Windows Media Image, which move and mix pictures. It also has the parser for VC-1. The type `header` has the properties of a picture, and the type `decoder` embeds it. If a picture is damaged, `avcodec/conceal` makes the macroblocks that are absent |
| `avcodec/mpegtables` | The tables that the encoders and the decoders of the MPEG video family have in common: the variable-length codes, the matrices and the orders of the coefficients |
| `avcodec/conceal` | The repair of pictures that have damaged or lost macroblocks. A decoder gives its data through the interface `conceal.Codec` |
| `avcodec/sei` | The messages in a video stream that become side data of frames, such as captions, HDR data and stereo 3D |
| `avcodec/h264`, `avcodec/hevc`, `avcodec/vvc`, `avcodec/mpeg4video`, `avcodec/h263`, `avcodec/h261`, `avcodec/mjpeg` | The parsers of these video codecs. If the port has no decoder for a codec, the parser also finds the properties of a stream (size, pixel format, colors, frame rate). `avcodec/h264`, `avcodec/hevc` and `avcodec/vvc` also have the syntax of all headers for `avcodec/cbs`, and the bitstream filters `h264_metadata`, `hevc_metadata` and `vvc_metadata`. Other bitstream filters in these packages are `h264_redundant_pps`, `mpeg4_unpack_bframes`, `mjpeg2jpeg`, `mjpegadump`, `jpegapp` and `media100_to_mjpegb` |
| `avcodec/mjpeg` | Also has the decoders for JPEG, JPEG-LS, Motion JPEG B, Media 100, AMV, SP5X, THP, SMV and MxPEG. They have one decoder in common, and each format only adds the parts that are different. The encoder for lossless JPEG, and the headers and the Huffman codes that all JPEG encoders use, are also here |
| `avcodec/apv`, `avcodec/lcevc` | The syntax of all headers of APV and of the LCEVC enhancement for `avcodec/cbs`, the parsers, and the bitstream filters `apv_metadata` and `lcevc_metadata`. `avcodec/lcevc` also has the merger that adds the LCEVC data to the packets of the base stream |
| `avcodec/evc` | The headers of EVC, the parser, and the bitstream filter `evc_frame_merge` |
| `avcodec/prores`, `avcodec/hap`, `avcodec/dv` | The bitstream filters `prores_metadata`, `hapqa_extract` and `dv_error_marker`. The package `avcodec/dv` also has the properties of all DV formats, the decoder and the encoder for DV and DVCPRO video, and the decoder and the parser for the sound. The package `avcodec/prores` also has the decoders for ProRes and ProRes RAW, and the ProRes encoders. The package `avcodec/hap` also has the decoder for Hap |
| `avcodec/dnxhd` | The decoder and the encoder for DNxHD and DNxHR |
| `avcodec/cineform` | GoPro CineForm HD. The decoder also reads groups of two pictures and pictures of camera sensors. [The picture encoders](#the-picture-encoders) describes the encoder |
| `avcodec/ffv1` | The decoder and the encoder for FFV1. They process the slices of a frame at the same time |
| `avcodec/huffyuv`, `avcodec/utvideo`, `avcodec/magicyuv` | The decoders and the encoders for these lossless codecs. `avcodec/huffyuv` also has the FFmpeg variant, and the decoder for HuffYUV MT. [The picture encoders](#the-picture-encoders) describes the encoders |
| `avcodec/losslessvideo` | The parts that these three packages have in common: the predictions of a row, tables that find some Huffman codes with one access to memory, and the calculation of the best codes for an encoder |
| `avcodec/rangecoder` | The range coder of FFV1 and Snow. An encoder can make a copy with `Fork` to examine a decision, and keep the copy with `Join` |
| `avcodec/lagarith` | The decoder for Lagarith: the range decoder, the predictions and the types of frames |
| `avcodec/smpte436` | Ancillary data in the form of SMPTE 436M, and the bitstream filters `eia608_to_smpte436m` and `smpte436m_to_eia608` for closed captions |
| `avcodec/dvbsub` | The parser for DVB subtitles |
| `avcodec/captions` | The decoders for closed captions (CEA-608 and CEA-708), teletext and emergency alerts (SCTE 18) |
| `avcodec/bitmapsub` | The codecs for subtitles that are images: DVD, DVB and XSUB (DivX). It also has the decoders for Blu-ray (PGS), Video CD (CVD and SVCD) and cable television (SCTE 27). The interfaces `packetReader` and `packetWriter` contain the steps that are different for each codec |
| `avcodec/dvd` | The parsers for the subtitles and the navigation data of DVDs |
| `avcodec/ass` | The scripts and the events of ASS and SSA. All decoders for text subtitles give such events, and all encoders read them |
| `avcodec/textsub` | The codecs SubRip, WebVTT, `mov_text` (MP4) and plain text, the encoder for TTML, and the decoders for JACOsub, MicroDVD, MPL2, PJS, RealText, SAMI, SubViewer, SubViewer 1, VPlayer and Spruce STL |
| `avcodec/timedtext` | The decoders for text subtitles with a layout: EBU STL, Blu-ray text (HDMV TextST), Kate, TTML and USF |
| `internal/ttml`, `internal/xmltree` | The times in a TTML document, and XML documents in memory |
| `avcodec/picture` | The parts that decoders and encoders of pictures and of simple video codecs have in common. A decoder gives one function that reads a packet and returns a frame. An encoder implements the interface `Coder`, which makes a packet from a frame |
| `avcodec/still` | The decoders and encoders for BMP, FITS, HDR, PCX, PIX, QOI, SGI, Sun Raster, Targa, VBN, WBMP, XBM, X-Face and XWD pictures. It also has the decoders for DDS, MSP, PGX, Photo CD, PIC, PICT, PSD, PTX and TXD. The tests make random files and compare them with FFmpeg |
| `avcodec/dpx` | The decoder and the encoder for DPX pictures from film scanners, with all formats that FFmpeg supports |
| `avcodec/texture` | The decompression of graphics card textures (DXT and RGTC), and the compression of DXT textures. The codecs for DDS, DXV, TXD and VBN use it |
| `avcodec/dxv` | The decoder and the encoder for Resolume DXV, which has a second compression for textures: LZF, words with codes, or a finite state entropy decoder with commands for blocks |
| `avcodec/iff` | The decoder for the IFF files of the Amiga: the pictures ACBM, DEEP, ILBM, PBM, RGB8 and RGBN, and the animations ANIM with the change types 3, 5, 7, 8, D, E, J and L |
| `avcodec/gamevideo` | The decoders for the videos of old computer games: 4X Movie, Bethesda VID, BFI, Discworld II BMV, C93, Chronomaster DFA, Delphine CIN, DXA, Electronic Arts CMV and TGV, Gremlin GDV, HNM 4, Interplay MVE, Quake II CIN, id RoQ, JV, KMVC, American Laser Games MM, Motion Pixels, PAF, RL2, Tiertex SEQ, 8088flex TMV, IBM UltiMotion, Sierra VMD, Westwood VQA, Wing Commander III and IV, and Psygnosis YOP. Most decoders have one common screen with a palette. It also has the encoder for RoQ |
| `avcodec/gamempeg` | The decoders for the game videos that use a part of MPEG-1: Electronic Arts MAD (`eamad`), TGQ (`eatgq`) and TQI (`eatqi`), and Sony PlayStation MDEC (`mdec`) |
| `avcodec/radvideo` | The video decoders of the RAD Game Tools formats Smacker (`smackvid`) and Bink (`binkvideo`, versions b, f, g, h, i and k) |
| `avcodec/animation` | The decoders for old animation programs and special devices: Autodesk FLIC, Deluxe Paint Animation, Commodore CDXL, CD+G karaoke discs and the Playdate console. It also has the encoder for the Playdate console |
| `avcodec/cga` | The colors of the first graphics cards for personal computers |
| `avcodec/pnm` | The decoders and encoders for PBM, PGM, PGMYUV, PPM, PAM, PFM and PHM pictures |
| `avcodec/png`, `avcodec/gif` | The decoders and the encoders for PNG and APNG, and for GIF. [The picture encoders](#the-picture-encoders) describes the encoders |
| `avcodec/tiff` | TIFF pictures with all types of compression that FFmpeg supports without LZMA, and DNG pictures from camera sensors. As in FFmpeg, usual TIFF files with tiles or with JPEG data give an empty picture. Unlike FFmpeg, the decoder keeps no tags from the file before, and it decodes Deflate data with 12 bits. The tests make random files and compare them with FFmpeg. [The picture encoders](#the-picture-encoders) describes the encoder |
| `avcodec/exr` | OpenEXR pictures with all types of compression, with tiles, layers and more than one part. A cosine transform (DWA) has the colors of FFmpeg on x86. Unlike FFmpeg, the decoder accepts PIZ blocks that need very large tables. The tests make random files and compare them with FFmpeg. |
| `internal/fax` | Decompresses the formats of facsimile machines (ITU-T T.4 and T.6), which TIFF files contain |
| `avcodec/webp` | The decoders for WebP pictures and animations, and the encoders `libwebp` and `libwebp_anim`. The pictures with loss are frames of VP8, which `avcodec/vp8` decodes. The tests make random pictures without loss and random animations, and compare them with FFmpeg |
| `avcodec/jpeg2000` | JPEG 2000 pictures, also with the fast code blocks of part 15 of the standard (HTJ2K). All goroutines decode the code blocks of a picture at the same time. The tests make pictures with random data in the code blocks and compare them with FFmpeg. [The picture encoders](#the-picture-encoders) describes the encoders |
| `avcodec/jpegls` | The prediction and the codes of JPEG-LS, and the encoder. `avcodec/mjpeg` reads the pictures |
| `avcodec/jpegxl` | The decoders and the encoders for JPEG XL pictures and animations: `libjxl` and `libjxl_anim` |
| `avcodec/pixeldiff` | Comparisons of pixels, with which an encoder selects a prediction or a transform |
| `avcodec/msrle` | The decoders for Microsoft RLE and Autodesk RLE, and the encoder for Microsoft RLE. BMP pictures also use it |
| `avcodec/cinepak`, `avcodec/msvideo1` | The decoders and the encoders for Cinepak and Microsoft Video 1 |
| `avcodec/asv` | The decoders and the encoders for ASUS V1 and V2, the codecs of old ASUS graphics cards |
| `avcodec/a64` | The encoders for the pictures of the Commodore 64 |
| `avcodec/quicktime` | The decoders for the simple QuickTime codecs: Animation, Graphics, Video (RPZA) and Planar RGB (8BPS). It also has the encoders for Animation, Graphics and Video |
| `avcodec/screen` | The decoders for the simple codecs of programs that record a screen: DOSBox (ZMBV), Camtasia (TSCC), CamStudio, Flash Screen Video 1 and 2, Rsupport, Screenpresso, Mandsoft, Screen Recorder Gold, VMware and WinCAM. It also has the encoders for ZMBV and Flash Screen Video 1 and 2 |
| `avcodec/speedhq` | The decoder for NewTek SpeedHQ, also with an alpha plane. It decodes the slices at the same time |
| `avcodec/aic` | The decoder for the Apple Intermediate Codec |
| `avcodec/capture` | The decoders for simple lossless codecs of programs that record games or edit video: Fraps, Dxtory, LCL (MSZH and ZLIB), ZeroCodec, VBLE, LOCO, YLC, MidiVid Archive and SheerVideo. It also has the encoder for ZLIB |
| `avcodec/capturecard` | The decoders for the simple video codecs of old capture cards (Cirrus Logic AccuPak, Auravision, Creative YUV, Miro VideoXL and ATI VCR1) and of Silicon Graphics workstations (RLE and Motion Video Compressor 1 and 2). It also has the encoder for AccuPak |
| `avcodec/packed` | The decoders for raw video with an unusual order of the samples: v210, v210x, r210, r10k, avrp, y41p, yuv4, 012v, bitpacked, AVUI, AVRn, FRWU and Targa Y216. The v210 decoder uses more than one thread. The package also has the encoders for v210, r210, r10k, avrp, y41p, yuv4, bitpacked and AVUI |
| `avcodec/canopus` | The codecs of Canopus and Grass Valley: HQ and HQA (8 bits), HQX (12 bits, with parallel slices), and the lossless codec. The lists of codes are short texts, and the decoder calculates the quantizers. |
| `avcodec/indeo` | The codecs of Intel: Indeo 2, 3, 4 and 5. Indeo 4 and 5 have the same structure, and thus one part decodes the bands, tiles and macroblocks of the two. Each codec adds its headers and the sequence of its buffers. |
| `avcodec/svq1` | The decoder and the encoder for Sorenson Video 1, the codec of early QuickTime films. The decoder reads vectors from the codebooks of the codec and adds them to the prediction |
| `avcodec/svq3` | The decoder for Sorenson Video 3, the codec of later QuickTime films. It is almost the same as an early draft of H.264, and thus it uses the predictions of `avcodec/intra` |
| `avcodec/exif` | The EXIF metadata of pictures: it reads and writes the directories, and finds the rotation of a picture |
| `avcodec/pictureparse` | The parsers that find the pictures in a stream of BMP, DPX, CRI, GIF, HDR, JPEG 2000, JPEG XL, PNG, PNM, QOI, RW2, WebP, XBM or XWD files, one after the other |
| `avcodec/xiph` | The headers of Vorbis, Theora and Kate in the global header of a stream |
| `avcodec/wrapped` | A codec that sends a frame through the packet functions without a copy |
| `avformat` | The interfaces for demuxers, muxers and protocols, the work that all formats have in common, and buffered input and output |
| `avformat/wav`, `avformat/flac`, `avformat/mp3`, `avformat/ac3`, `avformat/dts`, `avformat/aac`, `avformat/pcm`, `avformat/rawvideo` | The file formats |
| `avformat/textsub` | The demuxers and the muxers for ASS, SRT, WebVTT, TTML, JACOsub, LRC and MicroDVD files, and for files with closed captions (MCC and RCWT). It also has the demuxers for AQTitle, EBU STL, MPL2, MPSub, PJS, RealText, SAMI, Spruce STL, SubViewer, SubViewer 1, TED Talks, USF, VobSub and VPlayer files |
| `avformat/rawaudio` | Files that contain only the packets of one codec: AC-4, ADX, aptX, aptX HD, Codec 2, DFPWM, G.722, G.723.1, G.726, G.728, G.729 (also BIT files), GSM, iLBC, LC3, MLP, SBC or TrueHD |
| `avformat/gameaudio` | The audio files of game consoles and computer games: the PlayStation (ADS, MSF, MTAF, SVAG, SVS, VAG, VPK, XVAG), the GameCube, the Wii, the Dreamcast and other consoles (3DO STR, ADP, AFC, AST, DCSTR, FSB, GENH, MCA, RedSpark, RSD, SDNS), computers (ALP, APC, APM, Argonaut ASF, BRP and CVG, BOA, DERF, FWSE, KVAG, WADY, Westwood AUD, XA), and libraries that many games use (ACE, AIX, Bink Audio, HCA, MUSX). There are muxers for ALP, APM, Argonaut ASF and CVG, AST, KVAG and Westwood AUD |
| `avformat/oma` | The demuxer and the muxer for the files of portable players and MiniDisc recorders of Sony (OMA, AA3). The demuxer also decrypts files if it knows the key |
| `avformat/recorder` | The files of recorders, telephones, samplers and studio programs: ACT, D-Cinema audio, Ensoniq PARIS, Macintosh HCOM, NIST SPHERE, PVF, Psion WVE, QCP, Lego RSO, MIDI sample dumps (SDS, SDX), SoX and Yamaha SMAF ring tones. There are muxers for D-Cinema audio, RSO, SMAF and SoX |
| `avformat/rareaudio` | Rare audio formats. Lossless audio: OSQ, Shorten, RK Audio, Bonk, Waveform Archiver and APAC. Lossy audio: TwinVQ (VQF), QOA and Audible audio books. Games: Microsoft xWMA, Interplay ACM, CRI AAX, Nintendo BRSTM, BFSTM and BCSTM, Konami XMD, Square Enix SCD, Funcom ISS and Pro Pinball. Speech and studio: dictation machines (DSS), NSP, AVR, WSD, Limitless Audio Format and SMPTE 337M |
| `avformat/oldvideo` | Old and rare video formats. Computer games: Bink, Smacker, id RoQ and CIN, Interplay C93, Wing Commander III, Sierra VMD and SOL, Electronic Arts, 4X, Delphine, Westwood VQA, LucasArts SMUSH, Bethesda VID, DXA and others. Consoles: PlayStation STR, Sega FILM and SGA, Xbox XMV, GameCube THP, Playdate and Nintendo MOFLEX. Computers and programs: Autodesk FLIC, Amiga IFF, ANIM and CDXL, Deluxe Paint ANM, Microsoft Paint, Adobe Filmstrip, Silicon Graphics movies, RPL and SMJPEG. Internet, television and cameras: NSV, Vivo, Vividas, NuppelVideo, DHAV, MxPEG, Magic Lantern MLV, REDCODE R3D, SER and Phantom CINE. Television receivers and studios: TiVo, TechnoTrend PVA and Leitch LXF. Security cameras: HXVS, IFV, MVR, NC and SDR2. Discs: CD+G graphics and CRI USM. The package also reads DSDIFF audio, which has the structure of IFF. There are muxers for RoQ, FILM, SMJPEG, Filmstrip and Playdate |
| `avformat/aiff`, `avformat/au`, `avformat/voc`, `avformat/ircam` | Files with PCM and simple compressed audio. The package `avformat/wav` also has the Wave64 format |
| `avformat/amr`, `avformat/aea` | Speech from mobile telephones, and ATRAC1 audio from MiniDisc |
| `avformat/ape`, `avformat/wavpack`, `avformat/tta`, `avformat/tak`, `avformat/dsf` | Files of the lossless formats Monkey's Audio, WavPack, True Audio and TAK, and DSD audio |
| `avformat/musepack` | Musepack files of the versions 7 and 8 |
| `avformat/apetag` | The APE tags at the end of audio files |
| `avformat/ogg` | Ogg files with Vorbis, Opus, FLAC, Speex, Theora, VP8, Dirac, OGM, Kate and OggSpots streams |
| `avformat/matroska` | Matroska and WebM files, WebM files in chunks, and the manifests of WebM DASH. There is also a muxer for lists of times (`mkvtimestamp_v2`) |
| `avformat/mov` | The demuxer and the muxers for MP4 and QuickTime files: the atoms, the tables of samples, fragments, edit lists, chapters, timecodes, and encryption. The muxers also write 3GP, PSP, iPod, F4V, Smooth Streaming and AVIF files. The demuxer also reads HEIF pictures. The names of the files for the muxers start with `mux` |
| `avformat/iamf`, `avutil/iamf` | Immersive audio (IAMF): the demuxer and the muxer, and the description of the audio elements and the mixes. The MP4 demuxer and muxer use the same reader and writer |
| `avformat/mpegps` | The demuxer for MPEG program streams: MPG files, DVDs, HD DVDs, DVD-Audio, and files of games and cameras. The muxers for MPG, VOB, VCD, SVCD and DVD files |
| `avformat/mpegts` | MPEG transport streams (`.ts`, `.m2ts`) with their programs and tables |
| `avformat/elementary` | Files that contain only one video stream, such as `.h264`, `.hevc`, `.m4v`, `.mjpeg`, `.ipu`, `.obu`, `.evc` and `.apv`, and files with DVB subtitles or teletext. The demuxer and the muxer for the subtitles of Blu-ray discs (SUP) are also here. It also reads VC-1, Dirac, DNxHD, AVS and JPEG 2000 video, but a packet is a complete picture only if the parser of the codec is in the port. The files `headers.go` and `tests.go` have the formats with a header, such as VC-1 test files |
| `avformat/textscreen` | The demuxers for the text screens of old computers: ANSI art (TTY), Artworx (ADF), BIN, iCEDraw (IDF) and XBIN, with their fonts, palettes and SAUCE data. The muxer `iterm2` shows pictures in a terminal |
| `avformat/sbg` | The demuxer for the scripts of SBaGen, a program that makes binaural beats. The demuxer changes a script into a list of sine waves and noise for the decoder `wavesynth` |
| `avformat/midi` | The demuxers for MIDI files and for the music of Doom (MUS). Each packet contains one MIDI message |
| `avformat/fits`, `avcodec/fits` | The demuxer and the muxer for FITS files, the pictures of telescopes, and the reader for the header of a picture |
| `avformat/astc` | The demuxers and the muxers for pictures with ASTC compression: ASTC files and KTX files |
| `avformat/mpf` | The demuxer and the muxer for JPEG files with several pictures (MPF), such as MPO files with a view for each eye, and pictures with a gain map (Ultra HDR) |
| `avformat/yuv4mpeg` | YUV4MPEG files (`.y4m`), which contain raw video with a short text header |
| `avformat/spdif` | IEC 61937 streams for S/PDIF and HDMI cables, with AC-3, E-AC-3, DTS, AAC, MPEG audio or TrueHD. The demuxer for WAV files uses it for files whose samples are such a stream |
| `avformat/ivf` | IVF files with VP8, VP9 or AV1 video |
| `avformat/caf` | Core Audio Format (CAF) files with PCM, ALAC, FLAC, AMR and other audio |
| `avformat/avi` | The demuxer for AVI and AMV files: both types of index, OpenDML files, files that are not interleaved, palettes, DV frames and subtitles in the file. The muxer for AVI files, also with the OpenDML index for large files, and the muxer for AMV files |
| `avformat/wtv` | The demuxer and the muxer for WTV files, the television recordings of Windows Media Center. The file contains a small file system with the packets, the index, the metadata and a picture |
| `avformat/gxf` | The demuxer and the muxer for GXF files, the format of the video servers of television studios. The demuxer uses the index of the file for fast seek operations |
| `avformat/swf` | The demuxer and the 2 muxers for SWF files of the Flash Player, with video, sound, JPEG pictures and bitmaps. The demuxer also reads compressed files |
| `avformat/mxf` | The demuxer and the 3 muxers for MXF files, the format of professional cameras, television stations and digital cinema: the metadata and the partitions, index tables, OPAtom files, reels and timecodes, HDR metadata, AES3 audio, closed captions (`-eia608_extract 1`), and data with a key that you give with `-cryptokey`. The muxers write usual files (`mxf`), files for one stream (`mxf_opatom`) and D-10 files (`mxf_d10`), with MPEG-2, H.264, AVC-Intra, DV, DNxHD, ProRes, JPEG 2000 or FFV1 video, audio, captions, a timecode and an index |
| `avformat/asf` | The demuxer and the muxers for ASF files, which are the files of Windows Media (WMV and WMA): metadata, pictures, languages, chapters, the index, and data with a key that you give with `-cryptokey` |
| `avformat/rm` | The demuxers for RealMedia, RealAudio and IVR files, and the muxer for RealMedia files: slices of video frames, groups of audio frames, streams with several bit rates, metadata and the index |
| `avformat/dv` | The demuxer and the muxer for raw DV files, and the separation of DV frames into video and audio for the AVI and MOV demuxers |
| `avformat/image2` | Pictures: a sequence of files with a number in their names, the files that agree with a pattern, and many pictures in one file or pipe. The file `formats.go` finds the format of a picture from its first bytes |
| `avformat/concat` | A script with a list of files, which the program reads as one file: parts of files, durations, options, metadata, and one chapter for each file (`-chapter_per_file 1`) |
| `avformat/ffmetadata` | Text files with the metadata and the chapters of a media file |
| `avformat/gif`, `avformat/apng`, `avformat/webp`, `avformat/jpegxl` | Animated pictures. The package `avformat/jpegxl` has only a demuxer |
| `avformat/ico`, `avformat/mpjpeg` | Icons of Windows, and JPEG pictures in the parts of an HTTP answer, as cameras in a network send them |
| `avformat/flv` | The demuxer and the muxer for FLV files, and the demuxers for live FLV streams and KUX files, with the additions of enhanced RTMP: more codecs, several tracks and HDR colors |
| `avformat/nut` | NUT files, with their index, synchronization points and chapters. The versions that are not final can also contain side data |
| `avformat/isom` | The parts that MP4 and Matroska have in common: the codes of the codecs, the configuration records of H.264, HEVC, VVC, EVC, LCEVC, AV1, VP9, APV and Dolby Vision, the palettes of QuickTime, the channels, the languages, and the descriptors of MPEG-4 |
| `avformat/raw` | A demuxer for files that contain only the packets of one codec. The parser of the codec finds the packets |
| `avformat/vorbiscomment` | The metadata of FLAC and Ogg files |
| `avformat/id3`, `avformat/flacpicture`, `avformat/replaygain`, `avformat/language` | ID3 tags, the pictures of FLAC and Ogg files, the replay gain, and the codes of languages |
| `avformat/cover` | The part that muxers for audio files with pictures have in common |
| `avformat/checksum`, `avformat/null` | Muxers for tests: they write checksums, or discard the packets. The muxer `uncodedframecrc` gets frames from the function `Output.WriteFrame`, not packets |
| `avdevice/lavfi` | An input that gets its streams from a filter graph, with the closed captions of the pictures |
| `avformat/riff` | The codec numbers and the headers that WAV, Matroska, AVI and other formats have in common |
| `avformat/hls` | HTTP Live Streaming (`.m3u8`), input and output: live and recorded streams, with several qualities, languages and subtitles, encrypted segments, and parts for a low delay |
| `avformat/dash` | MPEG-DASH (`.mpd`), input and output: live and recorded streams in MP4 or WebM segments. The output can also have playlists for HLS players |
| `avformat/segment` | The muxers `segment` and `stream_segment`, which divide an output into files of one format, with a list of the files |
| `avformat/hds`, `avformat/smoothstreaming` | The muxers for HTTP Dynamic Streaming (Flash Player) and Smooth Streaming (Microsoft). They write one file for each fragment, and a manifest |
| `avformat/tee`, `avformat/fifo` | The muxer `tee`, which sends the packets to some outputs, and the muxer `fifo`, which writes in the background and can start an output again after an error |
| `avformat/file` | The protocols `file`, `pipe`, `fd`, `md5` and `data` |
| `avformat/crypto` | The protocol `crypto`, which encrypts or decrypts a different file with AES |
| `avformat/network` | The protocols `tcp`, `udp`, `unix`, `tls`, `dtls`, `httpproxy` and `rtp`, and the error correction `prompeg` |
| `avformat/http` | The protocols `http`, `https` and `icecast`: files on web servers, uploads, internet radio, and a server for one client |
| `avformat/rtmp` | The protocols `rtmp`, `rtmps`, `rtmpt`, `rtmpts`, `rtmpe` and `rtmpte`: live streams to and from media servers, and a server for one client |
| `avformat/srt` | The protocol `srt` (secure reliable transport): live streams and files over connections that lose packets, with encryption |
| `avformat/rist` | The protocol `rist` (reliable internet stream transport): live streams with RTP over connections that lose packets, with encryption |
| `avformat/rtp` | RTP: the muxers `rtp` and `rtp_mpegts`, the conversion of media packets to RTP packets and back, the reports about the quality of the connection, the text that describes a session (SDP), and the protocol `srtp` with encryption |
| `avformat/rtsp` | The demuxers `rtsp`, `sdp`, `rtp` and `sap`, and the muxers `rtsp` and `sap`: network cameras, media servers, and the announcements of streams in a network |
| `avformat/webrtc` | WebRTC: the muxer `whip`, which publishes a stream on a server, and the demuxer `whep`, which plays a stream from a server |
| `avformat/moq` | Media over QUIC: the muxer and the demuxer `moq`, which publish and play live streams with the protocol `moqt` |
| `swresample` | Conversion of the sample format, the sample rate and the channels, with dither |
| `swscale` | Conversion of the size, the pixel format and the colors of pictures |
| `avfilter` | The filter graph: its description, the selection of formats, and the links between the filters |
| `avfilter/flow`, `avfilter/picture`, `avfilter/sound`, `avfilter/source` | The filters for times and formats, for pictures and for audio, and the sources |
| `avfilter/movie` | The filters that open a media file and decode its streams |
| `avfilter/visual` | The filters that show sound, measurements or the condition of the graph as pictures, such as `showwaves` and `drawgraph` |
| `avfilter/draw` | Rectangles, lines, masks and text in all pixel formats |
| `avfilter/text` | The filter that draws text with a font: `drawtext`. [Text on pictures](#text-on-pictures) describes it |
| `avfilter/icc` | The filters for ICC color profiles: `iccgen` makes a profile from the colors of a video, and `iccdetect` finds the colors from a profile |
| `avfilter/subtitles` | The filters that draw subtitles on a video: `subtitles` and `ass`. [Subtitles on pictures](#subtitles-on-pictures) describes them |
| `internal/subtitle` | The connection between the subtitle renderer [`ass`](https://github.com/avsuite-go/imagelibs/tree/main/ass), the fonts and the shaper |
| `internal/typeface` | An open font: the glyphs from [`freetype`](https://github.com/avsuite-go/imagelibs/tree/main/freetype), and their positions from [`harfbuzz`](https://github.com/avsuite-go/imagelibs/tree/main/harfbuzz) |
| `internal/systemfont` | A list of the fonts of the computer, and a search by name |
| `gpl/picture` | The filters for pictures that need the GPL, such as `eq` |
| `gpl/ahx` | The decoder, the parser and the bitstream filter `ahx_to_mp2` for CRI AHX, the sound of some games. It uses the decoder of `avcodec/mpegaudio` |
| `gpl/lagarith` | The encoder for Lagarith, which the original project publishes with the GPL |
| `gpl/sid` | The demuxer for Commodore 64 music (SID). [Commodore 64 music](#commodore-64-music) describes it |
| `gpl/sid/c64` | The Commodore 64 for `gpl/sid`: the processor, the interface chips, the video chip and the memory |
| `gpl/sid/residfp` | The sound chip SID, with the versions MOS6581 and CSG8580 |
| `gpl/all` | Imports all components of the command `gpl/cmd/ffmpeg` that are not in the core module |
| `gpl3/ac4` | The decoder for Dolby AC-4. [Dolby AC-4](#dolby-ac-4) describes it |
| `avutil/tx` | The transforms: FFT, MDCT, and the transforms for real numbers |
| `avutil/hash` | The hash functions, by their FFmpeg names |
| `avutil/eval` | The expressions in the options of the filters |
| `avutil/crc` | The cyclic redundancy checks |
| [`kernels`](https://github.com/avsuite-go/kernels) | A separate repository with the vector and assembly functions that are not for only one decoder: [Shared kernels](#shared-kernels) |
| `internal/pixels` | The parts that picture filters have in common: rows, fields, tables of values, and lists of formats |
| `internal/scaling` | The options for the size and the colors that the filters for scaling have in common, in the core module and in the modules for devices |
| `internal/stillimage` | The first picture of a file, for filter options that name an image file |
| `internal/prefetch` | Requests to load reference samples into the cache of the processor before a video decoder uses them |
| `internal/bitio` | Readers and writers for single bits, tables for variable-length codes, and Golomb codes |
| `internal/deflate` | A port of the compressor of zlib 1.3. Its output is identical to that of zlib. Thus, the PNG files are the same as those of FFmpeg |
| `internal/inflate`, `internal/lzw`, `internal/snappy` | Decoders for data that is compressed with Deflate, LZW or Snappy. They write directly to a picture, and they keep the correct part of damaged data as FFmpeg does. `internal/lzw` also has the encoder for GIF and TIFF files |
| `internal/half` | Changes 16-bit floating-point numbers to 32-bit numbers |
| `internal/adpcm` | The ADPCM decoder without the details of the formats, the steps of a sample, and the trellis search of the encoders |
| `internal/celp` | The parts that the speech codecs have in common: filters, pulses, pitch and line spectral frequencies |
| `internal/g7221` | The parts of G.722.1 that Siren and Cook have in common: the regions, their categories and the codes |
| `internal/audiodec` | The base of the audio decoders: it makes the frames, divides the packets and registers the codecs |
| `internal/audioenc` | The base of the audio encoders: it has the parameters of the stream and makes the packets |
| `internal/dsd` | Conversion of DSD to PCM |
| `internal/audiowindow` | The windows and the critical bands that several audio codecs use |
| `internal/midisynth` | A synthesizer that has the sound of FluidSynth: voices, envelopes, filters, reverberation and chorus |
| `internal/soundfont` | The reader of SoundFont files of the versions 2 and 3 |
| `internal/audiofile` | The base of the demuxers and the muxers for audio files with one stream. A demuxer gives a function that reads the header, and the base makes the stream, the packets and the times. A muxer gives functions that write the header and the end |
| `internal/lfg` | The random numbers of FFmpeg, which the decoders use as noise |
| `internal/elbg` | The search for the best small set of vectors, for a list of colors or for the codebook of an encoder |
| `internal/lpc` | Linear prediction: the search for the coefficients that predict the next sample |
| `internal/avsort` | The sort function of FFmpeg, for lists where the order of equal elements has an effect on the output |
| `internal/window` | The window functions for transforms and filters |
| `internal/libm` | Sine, cosine, exponential and Bessel functions that give the same result on all processors |
| `internal/hevcdct` | The inverse transforms of HEVC, which the decoder and the encoder in the module `x265` use |
| `internal/cscan` | Reads numbers and words from text by the rules of the C function `sscanf`. Subtitle files with errors thus give the same result as in FFmpeg |
| `internal/jpegxl` | The headers of JPEG XL pictures and of their frames, with the entropy decoder that the ICC profile and the table of contents need. The demuxer and the parser use them |
| `internal/charset` | Conversion of the text in broadcast tables and in subtitles to UTF-8. It uses the package `golang.org/x/text`, because the standard library does not have these tables of characters |
| `internal/textformat` | The output formats of `ffprobe`: default, compact, CSV, flat, INI, JSON and XML |
| `internal/amf` | The format AMF0, which has the metadata of FLV files and the commands of RTMP |
| `internal/httpauth` | The passwords for HTTP and RTSP servers, with the methods Basic and Digest |
| `internal/nettest` | The parts that the tests of the network protocols have in common |
| `internal/rtsptest` | An RTSP server for tests. It sends the media over UDP, TCP, multicast or HTTP, and can have a password |
| `internal/cmdutil` | The parts that the commands have in common, such as stream specifiers and messages |
| `internal/components` | Imports all components, so that a command has them |
| `internal/ffmpeg` | The code of the `ffmpeg` command. [The command](#the-command) describes its parts |
| `transcode` | Does the work of the `ffmpeg` command inside a different program. The files can be in memory. Refer to [The command](#the-command) |
| `cmd/ffmpeg`, `cmd/ffprobe` | The commands, with the core module only |
| `gpl/cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of the modules `gpl`, `x264`, `x265`, `gpu/nvidia` and `gpu/vulkan` |
| `gpl3/cmd/ffmpeg` | The same command with the module `gpl3` |
| `atmos/cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of the module `atmos` |
| `gpu/nvidia/cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of the module `gpu/nvidia` |
| `gpu/vulkan/cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of the module `gpu/vulkan` |
| `internal/codectest` | Functions that encode and decode in the tests of the audio codecs, and comparisons with lists of results from FFmpeg |
| `internal/colorprofile` | Makes ICC color profiles, and finds the color primaries and the transfer function of a profile. The filters and the JPEG XL codecs use it |
| `internal/picturetest` | Functions that compare the decoders of pictures with FFmpeg. The pictures are in a ZIP archive |
| `internal/filtertest` | Functions that compare a filter graph with FFmpeg |
| `internal/testmedia` | Sounds and files for tests |
| `internal/formattest` | Tests that all containers have in common: write and read again, archives with many small files, damaged files, random files and benchmarks |
| `internal/subtest` | Small subtitle files for tests |
| `internal/fate` | The programs that FFmpeg's test suite runs in addition to the commands |
| `internal/mpegtest` | MPEG audio for tests |
| `internal/soundfonttest` | SoundFont files and MIDI messages with random contents for tests |
| `internal/hardwaretest` | A device in the memory of the program, for the tests of frames in a device |
| `tools/cmd/browserexec` | Runs a WebAssembly program or test in a browser without a window |

### Add a component

A component registers itself in an `init` function. A program gets the component when it imports the package. To add a component:

1. Make a package below `avcodec` or `avformat`, and write its `Descriptor`.
2. Use the common types where possible. A raw audio format embeds `avformat.PCMDemuxer`. A format without a header embeds `avformat.RawMuxer`. A new PCM codec is one more row in the `formats` table.
3. Import the package in `internal/components/components.go`.
4. Add comparisons to `internal/ffmpeg/reference_test.go`, and a fuzz test for each demuxer and decoder.
5. Change the row in the parity ledger.
6. If users can read, write or stream a new format, change its row in `FORMATS.md`. Put new commands in `EXAMPLES.md`. Do not add formats to `README.md`, which stays short.

### Add a file format

A demuxer gives the packets as they are in the file. The type `avformat.Input` then does the work that all formats have in common, as in FFmpeg:

| File | Function |
| --- | --- |
| `streaminfo.go` | Reads packets until the properties of all streams are known, and calculates the frame rates |
| `demux.go` | Finds unknown codecs, divides the packets into frames, and calculates missing times |
| `timing.go` | Finds the start and the duration of the file |
| `index.go`, `seek.go` | Go to a time, with an index or with a binary search |

To add a demuxer:

1. Write a type with the method `ReadPacket`. It returns `ErrAgain` if it read data but found no packet.
2. In the function `Open`, call `Input.AddStream` for each stream. If streams can start later, set `Input.NoHeader`.
3. Set `Stream.Parsing` if a packet can contain a part of a frame, or if the file does not have all times. The program then uses the parser of the codec.
4. Add the method `Seek` if the format has its own index. For a binary search, add the method `ReadTime`. If neither method is possible, set `GenericIndex`, and the program makes an index while it reads.
5. Set the other fields of the `DemuxerDescriptor` to the same values as the flags of the C version. These fields control the times.

The type `avformat.Output` has the work that all muxers have in common. It puts the packets of the streams in the order of their times. It also adds a value to the times if the format cannot have negative times. To add a muxer:

1. Put the codes of the codecs in the field `Tags`.
2. Select the time bases of the streams in the function `New`. The program then converts the times.
3. Add the method `CheckStream` if the format needs a bitstream filter for some streams, and call `Output.AddFilter` in it.

### Add an audio codec

1. List the options in the field `Options` of the descriptor. The command gives a codec only these options. The option `-q` has the name `q`, and `-b` has the name `b`. If a codec does not use a value as the user wants, add a text to `Warnings` in the options. The command shows it.
2. If an encoder accepts all numbers of samples in a frame, set `AnyFrameSize`. If not, set `FrameSize` in its parameters. `avcodec.OpenEncoder` then divides and joins the frames, and the times of the frames are numbers of samples. It also fills the last frame with silence, unless `SmallLastFrame` is true.
3. If an encoder has a delay, set `InitialPadding` and use `avcodec.FrameTimes` for the times of the packets.
4. A decoder does not remove samples. `avcodec.OpenDecoder` does this, from the fields `SkipStart` and `SkipEnd` of the packets.
5. If a decoder writes samples with fewer bits than their format, set `BitsPerRawSample` and `Frame.RawBits`.
6. If more than one decoder can decode a codec, set `Preferred` for the decoder that FFmpeg uses by default.

Most decoders do not need all of these steps. They embed `audiodec.Base` from `internal/audiodec` and register with `audiodec.Register`. The decoder gives `Base.Run` a function that decodes the start of a packet and returns the number of bytes that it used. If a packet is always one frame, use `audiodec.Whole`. The function gets its memory from `Base.NewFrame`. `audiodec.Planes` returns the samples of each channel. If a frame can start in one packet and end in a different one, use `audiodec.Reservoir`.

Lossless codecs calculate many sums of products. The package `audiodsp` of [the shared kernels](#shared-kernels) has these sums with vector code: `Product16` for 16-bit samples, `Product` for 32-bit samples with a 32-bit sum, and `WideProduct` with a 64-bit sum. For unary codes, use the methods `Unary` and `Ones` of `bitio.Reader`.

A demuxer for a format with ID3v2 tags uses `id3.WithTags`. A muxer that writes pictures before the audio embeds `cover.Queue`, which keeps the audio until all pictures are there.

### Add a subtitle codec

A decoder for subtitles gives frames with the field `Subtitle`. The field contains regions, and each region is an image or an ASS event. The times of these frames are always in microseconds.

1. For text, call `ass.NewDecoder` with a function that converts one packet to an ASS text. It supplies the header with the styles, the numbers of the events and the frames. Use `ass.Escape` for the characters that have a special function in ASS.
2. For images, put the pixels and the colors in the region. Set `Start` and `End` in milliseconds. In `avcodec/bitmapsub`, a decoder needs only the method `read` of `packetReader`, and an encoder needs only the method `write` of `packetWriter`.
3. If the time of a frame is not the time of its packet, set `PTS`. If not, use `avutil.NoTimestamp`. `avcodec.OpenDecoder` then sets the time, and also the duration if `End` is zero. It also converts the character set.
4. An encoder for text gets the styles from the field `SubtitleHeader`. Give the text of the event and an `ass.Receiver` to `ass.Read`. The receiver gets the text and the commands. Embed `ass.Ignorer` to ignore the commands that the format does not have.
5. Embed `ass.Format` for the method `Parameters`.

A demuxer for a text file reads the full file into the type `queue` in `avformat/textsub`. This type puts the subtitles in the order of time and supplies the seek functions. If each line has one subtitle, add only a `lineFormat`.

### Add a parser or a bitstream filter

A parser finds the frames in a stream and reads their headers. It does not decode them. A bitstream filter changes packets without a decoder.

To add a parser:

1. Write a type with the method `Parse`, and register it with `avcodec.RegisterParser`.
2. Embed `avcodec.Combiner` if a frame can be in more than one packet. Its method `Combine` collects the bytes. Give it the position of the end of the frame, which can be negative if the end was in the packet before this one.
3. If the field `Complete` is true, the data is one full frame. Read only its header, and correct the parameters of the stream.

`avcodec.Parser` calculates the times of the frames. Parsers for a codec do not have this code.

To add a bitstream filter:

1. Register a `BitstreamFilterDescriptor` with the codecs that the filter supports. Its `New` function changes the format of the input to the format of the output.
2. If the filter makes a maximum of one packet from each packet, use the type `avcodec.PacketFilter`. If not, write a type with the method `Filter`.
3. If the filter keeps data from earlier packets, add the method `Flush`.
4. If the filter needs no more packets, return `io.EOF` from the method `Filter`. The program then stops the input or the output stream. The filter `trim` does this.

The tests in `internal/components` give damaged packets to all registered filters. A filter must not change the bytes of its input, because packets can share them.

Information that is not in the data of a packet, such as a new color palette, is in `Packet.SideData`. Information for the full stream is in `Parameters.SideData`. The bytes are the same as in FFmpeg on a little-endian computer.

Information about a decoded frame, such as the levels to mix 5.1 channels to stereo, is in `Frame.SideData`. Each type of information is a Go type that implements `avutil.FrameData`. A value does not change after it is on a frame, thus frames can share it. The `ffmpeg` command gives the levels to the filter graph, and the filter `aresample` uses them. If the levels change in a stream, the command configures the graph again.

Some information can apply to a full stream or to one frame, for example the display matrix. `avcodec.OpenDecoder` adds such side data of a video stream to each frame, and the information in the coded data has priority. The function returns a decoder that contains the usual decoder. Thus use `avcodec.DecoderAs` to find the other interfaces of a decoder. `SideDataList.AddFrameData` does the conversion in the other direction, for encoded streams.

### Add the syntax of coded headers

Some filters change the headers of a stream, such as its colors. The package `avcodec/cbs` reads and writes these headers:

1. Write one method for each table of the specification. The method calls a function of `cbs.Coder` for each element. The coder reads or writes, and thus one description is sufficient for the two directions.
2. Implement `cbs.Codec`: find the units in a packet, read and write one unit, and join the units.
3. Call `cbs.Register` in an `init` function. Then `trace_headers` and `filter_units` support the codec.
4. For a filter that changes the headers, give a function to `cbs.NewFilter`. It gets the units of each packet and changes them.
5. Write a test with `internal/cbstest`. Its generator makes correct units with random elements. The test writes and reads these units, and compares each element with the output of `trace_headers` in FFmpeg.

### Add a filter

1. Write the `Descriptor` in a package below `avfilter`. Its `New` function reads the options.
2. Add the interfaces that the filter needs. Most filters need only `FilterFrame`. If the filter does not support all formats, it also needs `Negotiate`.
3. Use the common parts where possible. A source of pictures is one more `kind` in `avfilter/source`. An audio source embeds `tone`.
4. Add graphs to `avfilter/reference_test.go`. The test compares the times and the data of each frame with the C program.

A filter that needs its own queue has the method `Activate`. The graph calls it when a frame, a request or the end of a stream comes. `Context.Step` has the usual steps for a filter with one input and one output.

A filter with more than one input embeds `avfilter.Synchronizer`. It collects the frames with the same time from all inputs, and it repeats a frame when an input has a lower frame rate. The filter `scale` is an example.

A filter with more than one output uses `Context.Distribute` to send each frame to all outputs, or `Context.Route` to select one output for each frame. A picture filter that changes each value independently of its position uses `pixels.Table`. The filters `lut` and `negate` are examples.

The filters `sendcmd` and `asendcmd` change the options of other filters during a run. To permit this for a filter:

- Set the field `Commands` of the descriptor to `avfilter.AllOptions`, `avfilter.Only("x", "y")` or `avfilter.Except("size")`. A command for a different option has no effect.
- After a command, the library makes a new filter with the new options. If the filter has a state, add the method `Succeed`, which gets the state from the previous filter. A processor in `avfilter/sound` has the method `inherit` for this. A filter that contains `avfilter.Synchronizer` gets the method from it.
- Set the field `Reinit` if FFmpeg has the command `reinit` for the filter. This command changes several options, and the new filter does not get the state.

If FFmpeg needs `--enable-gpl` for a filter, put the filter in `gpl/picture`, and put its graphs in `gpl/picture/reference_test.go`. A program gets these filters when it imports `github.com/avsuite-go/ffmpeg/gpl/picture`. The command `gpl/cmd/ffmpeg` has them. The command `cmd/ffmpeg` does not, because the core module must not import a GPL module.

These common parts are for more picture filters. The parts whose names start with `pixels` are in `internal/pixels`, and the GPL module can also use them:

- `Synchronizer.StartPair` and `TakePair`: a filter with a main picture and a second picture. The filters `overlay` and `blend` are examples.
- `eachRGBRow`: one function for packed and planar RGB formats. The filter `colorkey` is an example.
- `pixels.FormatFilter`: a filter that supports only some pixel formats.
- `planeFilter`: a filter with the option `planes`, such as `gblur`.
- `colorFilter` and `changePicture`: a filter that calculates new colors with the type `float32`. A new filter supplies only `changeColors`, which changes one row. The common part converts the integers of all RGB formats. The filter `vibrance` is an example.
- `colorTable`: a table of colors from a file, for `lut1d` and `lut3d`.
- `pixels.AnyFormat`: a filter that supports all pixel formats, but not the ones with some flags.
- `planeCombiner`: a filter that calculates each value from the values at the same position in several pictures. A new filter supplies only a function for one row. The filter `maskedmerge` is an example.
- `comparison`: a filter that compares two videos and shows the result for each component, such as `psnr`.
- `sphereView`: the projection of a sphere on a picture. The filter `ssim360` uses it.
- `projections`: the table of the 25 projections of the filter `v360`. A new projection supplies a function from the picture to a direction, and a function from a direction to the picture. The functions `radial`, `cylinder` and `cubeProjection` make the projections that have a common method.
- `pairFilter`: a filter with a second video that can have a different size. A new filter supplies only a `pairMethod`. The filters `convolve` and `morpho` are examples.
- `spectrumTransform`: the two-dimensional Fourier transform of a plane. The filters `convolve`, `fftfilt` and `fftdnoiz` use it.
- `motionSearch`: the search for the movement of a block, with nine methods. The filters `mestimate` and `minterpolate` use it. A filter can supply its own function for the difference between two blocks.
- `blockMixer`: a picture from blocks that move between two pictures. The filter `minterpolate` uses it.
- `sceneMeter`: tells if a new scene starts between two frames. The filters `framerate` and `minterpolate` use it.
- `mixWords`: calculates one color component from three components with integers. The filter `colorspace` uses it for all its matrices.
- `postProcessor`, in the GPL module: a filter that removes the block edges of a video codec. A new filter supplies only the function for one plane. The filters `spp`, `pp7` and `fspp` use it.
- `captions.Queue`, in `internal/captions`: a filter that changes the frame rate of a video with closed captions. The filters `fps` and `yadif` are examples.
- `matrix`: a matrix with 3x3 numbers of 32 or 64 bits, for the conversion between color spaces. The filter `ciescope` uses it.
- `draw.Line` and `draw.SmoothLine`: a line between two points. The filters `avectorscope` and `ciescope` use them.
- `stillimage.Load` and `stillimage.Scale`: the picture for an option that names an image file. The filter `removelogo` is an example.
- `avfilter.OpenReport` and `avfilter.TimeText`: the file for the text of a filter, and the text of a time.
- `pixels.PlaneRows` and `pixels.RowSet`: a filter that moves rows or fields and does not read the values. The filters `weave` and `telecine` are examples.
- `pixels.Edit`, `pixels.Draw` and `pixels.Replace`: a filter that changes a picture in its memory, or that makes a new one. `pixels.Draw` does not copy the pixels first.
- `colorMap`: a table with a number for each color of a video. The filters `palettegen` and `paletteuse` use it.
- `colorPoints`: a set of colors on a lattice, with a function that removes the colors with the smallest effect. The filter `latticepal` uses it.
- `ditherPatterns` and `errorRows`: two methods that hide the steps between the colors of a palette. The filter `latticepal` uses them.
- `neighborhood`: a filter that calculates each value from the values near it. It converts the rows to 16 bits, and it adds the values outside the picture. The filters `convolution` and `erosion` are examples. A new edge filter supplies only an `edgeDetector`.
- `deinterlacer`: a filter that makes a full picture from each field. A new filter supplies only `rowFilter`, which calculates one row.
- `enlarger`: a filter that replaces each pixel with a square of pixels. A new filter supplies only a `blockMaker`. The filters `epx`, `xbr` and `hqx` are examples.

These common parts are for more audio filters:

- `biquad`: a filter with two poles and two zeros. A new type supplies only the functions that calculate the coefficients.
- `dynamics` and `gainCurve`: a filter that changes the gain with the volume, such as `acompressor`. A new type supplies only the curve.
- `tail`: a filter that sends more sound after the end of the input. The filters `adelay` and `aecho` are examples.
- `effect`, with `registerEffects`: a filter that changes the samples of each channel. A new filter supplies only a `processor` for 32-bit or 64-bit samples. If the processor needs a constant number of samples, it has the method `block`. The filter `anlmdn` is an example.
- `pairedInputs` and `predictor`: a filter that compares two sounds, or that predicts one sound from the other. The filters `axcorrelate` and `aap` are examples.
- `responseOutput`: a second output with a picture of the gain for each frequency. The filters `anequalizer` and `aiir` use it.
- `overlapped`: a filter that changes the spectrum of long blocks of sound, where each block starts before the end of the previous one. A new filter supplies only the function that adds its results to the sums. The filters `surround`, `afftfilt`, `adrc` and `apsyclip` are examples.
- `binauralEngine`: the calculation of the sound for two ears, from impulse responses for each channel. The filter `headphone` has one engine with transforms and one with sums.
- `internal/gaincurve`: a line or a cubic curve between the points of an equalizer.
- `coefficients`, in `avfilter/source`: a source that sends the coefficients of a filter as sound. A new source supplies only the numbers. The source `afirsrc` is an example.
- `selectChannels`: the option `channels`. `channelViews` gives access to the samples of each channel in packed and planar formats.
- `internal/ebur128`: the measurement of the loudness according to EBU R 128.

These common parts, in `avfilter/visual`, are for more filters that show sound as pictures:

- `painter`: makes one picture for a constant number of samples. A new filter supplies only the two methods of this interface and a `kind`. The filter `ahistogram` is an example.
- `summary`: a filter that makes one picture for the complete sound. The filters `showwavespic` and `showspectrumpic` use it.
- `pictureOutput`: the output for the pictures, for a filter that has its own queue or a second output. The filter `aphasemeter` is an example.
- `spectrum` and `chirpTransform`: the Fourier transform of a part of the sound, for all frequencies or for a range of them.
- `spectrumColors`: the palettes that convert a level to a color.

A filter that shows measurements uses `Context.Log`. The program gets the messages from the field `Log` of the graph. If the result is ready only at the end, show it in the method `Close`.

To add a transition to the filter `xfade`, write its name in `transitionNames`. If the transition mixes the pictures with a factor for each position, add it to `mixtures`. If it shows a picture in a rectangle, add it to `layouts`.

### The command

The code is in `internal/ffmpeg`. Several commands use it, and the only difference is the list of modules that they import. `cmd/ffmpeg` has the licence LGPL, `gpl/cmd/ffmpeg` has the licence GPL, version 2 or later, `gpl3/cmd/ffmpeg` has the licence GPL, version 3 or later, and `atmos/cmd/ffmpeg` has the licence LGPL 3. The package itself has no components. `internal/components` imports those of the core module. To make a command with other components, import their packages and call `ffmpeg.Main`.

Other Go programs can use the package `transcode`. A `transcode.Job` has the arguments of the command, and files in memory with addresses such as `job:in.mp4`. The program imports only the components that it needs, which keeps it small. A playlist or a script in memory cannot open files of the computer or network addresses.

If a program has an encoder for H.264, the muxers for MP4, MOV, PSP and Matroska select H.264 as the usual codec. If not, they select MPEG-4. This is the same as in FFmpeg. Refer to `PreferredVideoCodec` in `avformat.MuxerDescriptor`.

The command sends all frames through a filter graph, also if the user gives no filter. The graph then changes the rate, the size and the format for the encoder. Only `-c copy` sends the packets directly to the output.

| File | Function |
| --- | --- |
| `options.go`, `specifier.go` | Read the arguments, and find the options that belong to a stream |
| `input.go`, `decode.go` | Read packets, correct their times and decode them |
| `graph.go` | Connect decoders, filter graphs and encoders |
| `canvas.go` | Put subtitle images on transparent pictures for a filter graph |
| `rotation.go` | Rotate the frames as the display matrix specifies |
| `device.go` | Open the devices, and select a device for each decoder |
| `videosync.go` | Repeat or drop frames for a constant frame rate |
| `selection.go`, `encode.go` | Select the streams of each output, and encode or copy them |
| `syncqueue.go` | Stop all streams at the end of the shortest one |
| `output.go`, `metadata.go` | Write the packets in the order of their times, and set the metadata |
| `convert.go` | Do the work, one step at a time |

The C version uses one thread for each file, decoder, graph and encoder. The port does one step at a time in one goroutine: it finds the output with the earliest time and does the work that this output needs. Thus the output is always the same. With `-shortest`, the output of the C version can be different each time.

A subtitle can stop for minutes, but a filter such as `overlay` waits for the next frame of each input. Thus the type `subtitleCanvas` repeats its last picture. It gets the time of each packet of the file through the interface `clock`. The size of the pictures can change during a file. A filter that can process such frames has the method `AcceptsAllSizes`. In `avfilter/flow`, include the type `allSizes` to get this method.

Some functions use more goroutines for one step. An example is the picture scaler.

### The H.264 decoder

The type `decoder` divides a packet into units and controls the pictures. The type `slice` decodes the macroblocks of one slice. These are the steps:

| File | Function |
| --- | --- |
| `decoder.go` | Reads the units, starts and ends pictures, and puts the frames in the order of the output |
| `header.go`, `references.go`, `marking.go` | Read the header of a slice, make the lists of reference pictures, and change the pictures that the decoder keeps |
| `work.go` | Decodes the slices of a frame or of a field in a goroutine, and tells the other goroutines which rows are complete |
| `syntaxblock.go` | Reads a macroblock. The interface `symbols` gives the elements |
| `arithmetic.go`, `runs.go` | The two implementations of `symbols`: CABAC and CAVLC |
| `mvpred.go`, `direct.go` | Calculate the motion vectors |
| `paint.go`, `predict.go`, `motion.go`, `transform.go` | Make the samples. The type `samplePainter` is generic, with one version for 8 bits and one for more bits |
| `loopfilter.go`, `strengths.go`, `largeparts.go`, `deblock.go` | Find the strengths of the edges, and filter the edges when all macroblocks near them are complete. `largeparts.go` has a faster method for macroblocks with one or two parts |
| `repair.go` | Connects the decoder to `avcodec/conceal` |

`kernels.go` has the table of the functions with vector code.

The option `threads` sets the number of frames or fields that the decoder decodes at the same time. `decoder.go` reads the headers in one goroutine. The type `progress.Queue`, which the HEVC decoder also uses, starts a goroutine for each frame or field. This goroutine waits for the necessary rows of its reference pictures. The number of threads does not change the output of a correct stream. The flag `low_delay` sets one thread.

### The HEVC decoder

The type `decoder` divides a packet into units and controls the pictures. The type `worker` decodes one picture, and the type `tree` decodes its coding tree blocks. These are the steps:

| File | Function |
| --- | --- |
| `decoder.go`, `settings.go` | Read the units, start the pictures, and put the frames in the order of the output |
| `slice.go`, `references.go`, `layout.go` | Prepare the parameters of a slice, its reference pictures, and the positions of the blocks and tiles |
| `worker.go` | Decodes the slices of a picture, and starts the filters when a row of blocks is complete |
| `tree.go`, `residual.go`, `motion.go` | Read the modes, the coefficients and the vectors of a block |
| `kernels.go`, `intra.go`, `inter.go`, `transform.go` | Make the samples. The type `samplePainter` is generic, with one version for 8 bits and one for more bits |
| `filter.go` | Filters the edges of the blocks, and adds the sample offsets |

The files `*_vector.go` have the vector code. On amd64, `transform_asm_amd64.s` has the transforms with 8, 16 and 32 rows. The painter asks the processor to load the reference samples for all planes of a block, and those at the right side of the block, before it calculates the first plane.

The option `threads` sets the number of pictures that the decoder decodes at the same time. A picture waits for the necessary rows of its reference pictures. The number of threads does not change the output.

### The VVC decoder

The type `decoder` divides a packet into units and controls the pictures. The type `worker` decodes one picture, and the type `tree` decodes its coding tree blocks. These are the steps:

| File | Function |
| --- | --- |
| `decoder.go`, `metadata.go` | Read the units, start the pictures, and put the frames in the order of the output |
| `slice.go`, `references.go`, `layout.go`, `adaptation.go` | Prepare the parameters of a slice, its reference pictures, the positions of the blocks and tiles, and the parameters of the filters |
| `worker.go` | Decodes the slices of a picture, and starts the filters when a row of blocks is complete |
| `tree.go`, `units.go`, `modes.go`, `residual.go`, `palette.go` | Read the structure, the modes and the coefficients of the blocks |
| `motion.go`, `merge.go`, `affine.go` | Find the vectors of a block |
| `painter.go`, `intra.go`, `luma.go`, `inter.go`, `refine.go`, `transform.go` | Make the samples. The type `samplePainter` is generic, with one version for 8 bits and one for more bits |
| `deblock.go`, `filter.go`, `adaptivefilter.go` | Filter the edges of the blocks, add the sample offsets, and apply the adaptive filters |

`kernels.go` has the tables of the functions with vector code. The interpolation, the weighted prediction and the sample offsets are in the package `h26x` of [the shared kernels](#shared-kernels). The option `threads` sets the number of pictures that the decoder decodes at the same time. A picture waits for the necessary rows of its reference pictures. The number of threads does not change the output.

### The VP9 decoder

The type `decoder` divides a packet into frames, reads the headers and keeps the reference pictures. The type `work` has the data of the current frame, and the type `tile` decodes one column of tiles. These are the steps:

| File | Function |
| --- | --- |
| `decoder.go`, `header.go` | Read the headers, select the probabilities and give the frames to the user |
| `work.go` | Divides the frame into columns of tiles, and starts the loop filter when a row is complete |
| `probability.go` | The changes to the probabilities after a frame |
| `block.go`, `motion.go`, `coefficients.go` | Read the modes, the vectors and the coefficients of a block |
| `picture.go`, `intra.go`, `inter.go`, `transform.go` | Make the samples. The type `samplePainter` is generic, with one version for 8 bits and one for more bits |
| `loopfilter.go` | Finds the edges of the transform blocks and filters them |

`kernels.go` has the table of the functions with vector code. The option `threads` sets the number of cores. The decoder uses one goroutine for each column of tiles and one for the loop filter. The number of goroutines does not change the output. A narrow video has only one column of tiles.

### The MPEG-1 and MPEG-2 decoder

The type `decoder` reads the headers and controls the pictures. The type `slice` decodes the macroblocks of one slice, which can be in a frame or in one field. These are the steps:

| File | Function |
| --- | --- |
| `decoder.go`, `headers.go` | Divide a packet into units, and read the headers |
| `captions.go` | Reads the closed captions and other information in the user data |
| `picture.go` | Keeps the pictures, and puts the frames in the order of the output |
| `codes.go`, `coefficients.go` | The codes of the standard, and the coefficients of a block |
| `slice.go`, `motion.go` | Read the macroblocks and the vectors, and make the samples with the functions of the shared package `blocks` |
| `damage.go` | Gives the slices to the threads, and connects the decoder to `avcodec/conceal` |
| `ipu.go` | The decoder for IPU video, which uses the macroblocks of `slice.go` without the slices |

The option `threads` sets the number of slices that the decoder decodes at the same time. It does not change the output.

### The AV1 decoder

FFmpeg decodes AV1 with a separate library or with the graphics processor. Thus this decoder is a port of [dav1d](https://code.videolan.org/videolan/dav1d) 1.6.0, which has the BSD 2-clause licence. The files keep the notices of dav1d, and the directory contains its licence and its patent licence.

The type `decoder` divides a packet into units and keeps the reference frames. The type `frame` decodes one frame. The work on a frame has three stages, and each stage uses rows of superblocks. These are the steps:

| File | Function |
| --- | --- |
| `decoder.go`, `sequence.go`, `header.go` | Read the headers, start the frames, and give them to the user |
| `frame.go`, `tile.go` | Divide a frame into tiles and rows of superblocks, and start the three stages |
| `entropy.go`, `model.go`, `context.go` | The arithmetic decoder, its probabilities, and the data of the adjacent blocks |
| `modes.go`, `modesinter.go`, `palette.go`, `motion.go`, `warp.go`, `coefficients.go` | The first stage: read the modes, the palettes, the vectors and the coefficients of a block |
| `plan.go` | Keeps the data that the filters use |
| `painter.go`, `painterinter.go`, `intra.go`, `inter.go`, `masks.go`, `transform.go` | The second stage: make the samples. The type `samplePainter` is generic, with one version for 8 bits and one for more bits |
| `filter.go`, `deblock.go`, `directional.go`, `restoration.go` | The third stage: filter the edges of the blocks, apply the directional filter, change the width (super resolution), and apply the restoration filters |
| `grain.go` | Adds the film grain to a copy of the frame |

`kernels.go` has the table of the functions with vector code, and the files `*_vector.go` have the vector code. The prediction from adjacent samples has only plain code.

The vector code has one implementation for the transforms of all sizes. `network_vector.go` makes a list of simple operations for each transform: rotations, and sums with differences. Each operation changes two vectors with one value for each column. Some lists are for blocks where only the first half, quarter or eighth of the coefficients can have values. The code uses 16-bit values. For video with 10 bits, it first examines if the coefficients are small. If they are not, or if the video has 12 bits, it uses the plain code.

On amd64, `transform_asm_amd64.s` replaces the operations of the cosine transforms for 8, 16 and 32 values, and `entropy_asm_amd64.s` has the arithmetic decoder. `entropy_asm_arm64.s` has the arithmetic decoder for arm64, without the function for one bit, because the plain code has the same speed there. Each function of the arithmetic decoder agrees with a plain function. `readSquareAsm` and `readSignsAsm` read all tokens and all signs of a transform. They stop 64 bytes before the end of the data, and the plain code reads the other tokens.

The option `threads` sets the number of cores, and `max_frame_delay` sets the number of frames that the decoder decodes at the same time. A frame waits for the necessary rows of its reference frames. The number of threads does not change the output.

The tests also decode random streams. `generate_test.go` makes these streams with almost all tools of the format. The file `testdata/random.txt` has the results of dav1d for them.

### The MPEG video encoders

The encoders for the MPEG formats and their relatives have almost all steps in common. The type `encoder` has the state of the stream, and the type `slice` has the state of a group of macroblock rows. The interface `format` contains the steps that are different for each format: the headers, the macroblocks and the tables of code lengths. Each format has a type that implements it, such as `mpeg12` or `microsoft`. A type can contain a different one. For example, `amv` contains `jpeg` and changes only the header. These are the steps for each picture:

| File | Function |
| --- | --- |
| `options.go`, `encoder.go` | Read the options, examine if the format permits them, and prepare the tables |
| `pipeline.go` | Keeps the pictures that wait, selects the type and the order of the pictures, and does the steps below |
| `search.go`, `estimate.go`, `motion.go` | Find the motion vectors, and select the possible types for each macroblock |
| `rate.go` | Selects the quantizers for the bit rate, and reads and writes the statistics for two passes |
| `move.go`, `transform.go`, `compare.go` | Move blocks, calculate the transforms, and calculate the difference between blocks |
| `quantize.go`, `trellis.go` | Quantize the coefficients. With `-trellis 1`, the encoder finds the levels with the best relation between the size and the error |
| `macroblock.go` | Encodes the macroblocks. With `-mbd`, it compares the results of all possible types |
| `overlap.go` | Mixes the predictions of adjacent blocks for the option `-obmc` of H.263 |
| `mpeg12.go`, `mpeg4.go`, `h261.go`, `h263.go`, `h263video.go`, `microsoft.go`, `jpeg.go`, `speedhq.go` | Write the headers and the macroblocks |

`kernels_vector.go` and `transform_vector.go` have the vector code.

The option `threads` sets the number of cores, and `slices` sets the number of slices. The usual number of slices is the number of threads. Each slice uses one goroutine. The number of slices changes the output, but the number of threads does not.

Some formats have no slices, such as WMV 1 and motion JPEG. For motion JPEG, each goroutine keeps the codes of its rows, and the encoder joins them. Thus motion JPEG can use many cores, and the output stays the same. The encoder calculates new Huffman codes for each picture, unless you use `-huffman default` or more than one slice.

### The picture encoders

In these formats, each packet contains one picture. The package `avcodec/picture` has the part that all encoders use. An encoder implements the interface `Coder`, and `RegisterEncoder` connects it to the program. If the pictures are independent, each thread has its own `Coder` and compresses a different frame. The option `threads` sets the number of threads. It does not change the output.

| Encoder | Method |
| --- | --- |
| `png` | A filter changes each row, and `internal/deflate` compresses the result. `-pred mixed` selects the best filter for each row |
| `apng` | Each image contains only the area that changes. The encoder compresses each image with a maximum of six methods at the same time, and keeps the smallest result |
| `gif` | Each image contains only the area that changes. The pixels in this area that do not change become transparent, because such pixels need fewer bytes |
| `prores`, `prores_aw` | These encoders are fast. Each slice uses the first quantizer that makes it sufficiently small |
| `prores_ks` | It calculates the size and the error of each slice for many quantizers. Then it finds the best sequence of quantizers for a row of slices |
| `dnxhd` | All pictures have the same size in bytes. The encoder finds the smallest quantizer for this size, and then uses a larger one for the macroblocks with the most details. `-mbd rd` compares the errors of all quantizers instead. This is slower |
| `ffv1` | The encoder predicts each sample from the samples near it. It writes the difference with Golomb-Rice codes (`-coder rice`) or with an arithmetic coder (`-coder range_tab`), which is slower and makes smaller files |
| `cfhd` | A wavelet transform with three steps separates the low and the high frequencies. The option `quality` selects the quantizers of the high frequencies |
| `tiff` | The encoder divides the picture into strips and compresses each one. The option `compression_algo` selects PackBits, LZW, Deflate or no compression |
| `jpeg2000` | A wavelet transform makes blocks of 16x16 coefficients, and an arithmetic coder writes their bits, the highest ones first. With `-q:v`, the encoder omits the last bits if they do not decrease the error sufficiently. With `-layer_rates`, it finds the bits that make the largest decrease of the error for each size. `-pred 1` has no loss |
| `libopenjpeg` | The Go port of OpenJPEG. It has the profiles for digital cinema, and layers with a given quality (`-fixed_quality 1`) or compression |
| `libwebp`, `libwebp_anim` | The Go port of libwebp. `-lossless 1` has no loss. `-quality` and `-preset` select the quality, and `-compression_level` the speed. `libwebp_anim` writes one file with all pictures. Each picture contains only the area that changes |
| `libjxl`, `libjxl_anim` | An encoder for JPEG XL in Go. `-distance` selects the loss: 0 is no loss and 1 is a loss that is almost not visible. `-effort` selects the speed. `libjxl_anim` writes an animation. To write it to one file, use `-f image2pipe` |
| `exr` | The option `compression` selects no compression, runs of equal bytes (`rle`) or Deflate for each row (`zip1`) or for 16 rows (`zip16`). `-format half` writes numbers with 16 bits |
| `sgi`, `targa`, `sunrast` | These encoders write equal pixels only one time. `-rle 0` writes all pixels |
| `huffyuv`, `ffvhuff` | The encoder predicts each sample from the samples near it, and writes the differences with Huffman codes. `-pred median` usually makes the smallest files. `-context 1` calculates new codes for each picture |
| `utvideo`, `magicyuv` | The same method, but with new codes for each plane of a picture. The option `slices` divides a picture into parts, thus a decoder can use more threads |
| `qtrle` | Each row contains only the pixels that change. The encoder finds the smallest sequence of commands for a row |
| `jpegls` | The encoder predicts each sample and writes the difference with Golomb codes. `-pred plane` and `-pred median` permit small errors |
| `dvvideo` | Groups of five macroblocks have a constant size. The encoder uses larger quantizers until a group is sufficiently small. `-flags +ildct` permits a separate transform for each field |

The encoders for BMP, DPX, FITS, HDR, PCX, PIX, QOI, WBMP, XBM, X-Face, XWD and the PNM formats have no options. Such simple formats use the type `picture.Writer`, which is one function that writes a frame. `picture.RegisterWriter` connects it to the program.

The options `-pass 1` and `-pass 2` make FFV1 files smaller. They need `-coder range_def` or `-coder range_tab`. The first pass counts the decisions of the arithmetic coder. The second pass uses the numbers to select the first states of the coder.

The same options also make HuffYUV files smaller. The first pass counts the differences, and the second pass uses better codes for them.

The DV encoder accepts only the sizes of the DV formats: 720x480 and 720x576, and for DVCPRO HD 960x720, 1280x1080 and 1440x1080.

GIF pictures have a maximum of 256 colors. The filters `palettegen` and `paletteuse` select the best colors for a video. Without them, the encoder uses a constant palette.

One ProRes, DNxHD, DV or FFV1 encoder uses all threads for the parts of a picture. The quantizer of ProRes and DNxHD and the median prediction of the HuffYUV family have versions with vectors, and the tests compare the versions.

Some results are different from FFmpeg:

- If interlaced video for `prores` or `prores_aw` has a height of 32n+1 lines, FFmpeg omits a row of the second field. Decoders cannot read such a file. The port writes all rows.
- With 10 bits and `-mbd rd`, the `dnxhd` encoder of FFmpeg calculates slightly different errors on x86 with AVX. The port gives the result of FFmpeg without vector code.
- With the formats `grayf16` and `yaf16`, some FFV1 files of FFmpeg have the wrong number of bits in each sample. Decoders get incorrect pictures from them. This occurs with `-coder rice` and with slices that have no compression. The port writes the correct number.
- With the format `gbrpf32`, a number in FFmpeg can become too large if a picture has much noise. Then FFmpeg writes an incorrect file, or a file that is a little larger. The port always writes a correct file.
- The option `-remap_mode 1` gives an error if the samples are not floating-point numbers. Decoders cannot read such files.
- For RGB formats, the FFV1 encoder ignores a value of `bits_per_raw_sample` that is less than the number of bits in the format.
- If the height of a CineForm video is not a multiple of 8, the port repeats the last row to complete the picture. FFmpeg uses rows with unrelated values. The files of the port are smaller, and the lowest rows are more accurate.
- For some sizes, such as a width of 144 with `yuv422p10`, decoders cannot read the CineForm files of FFmpeg because two bytes are missing. The port writes these bytes.
- If the width of a CineForm video is less than 48 (YUV) or 32 (RGB), the port gives an error. Decoders cannot read such files.
- A very large CineForm coefficient becomes zero in FFmpeg. The port writes the largest possible coefficient.
- JPEG 2000 coefficients of noise can need more bits than FFmpeg permits. The port then increases the number of guard bits in the header.
- The output of `libwebp`, `libwebp_anim` and `libopenjpeg` is equal to that of FFmpeg. The output of `libjxl` is not, because the encoder uses different methods. Files with loss can have a lower quality at the same size. In tests with calculated pictures, the difference was 1 dB to 4 dB. Files without loss give the same pictures.
- With loss, `libjxl` gives an error for `-modular 1` and `-xyb 0`.
- With 16-bit pictures that have 8 bits or less in each sample, `libjxl` in FFmpeg reads the samples incorrectly. The port reads them correctly.
- The `pgmyuv` encoder accepts only an even width and an even height. With 16 bits, FFmpeg also accepts an odd size, but then the file is not complete.
- If `exr` or `phm` writes numbers with 16 bits, FFmpeg on ARM rounds them to the nearest number. On x86, it removes the last bits. The port gives the x86 result on all processors.
- The frames of a DV video with 720 rows contain the numbers of their channels. In FFmpeg these numbers are correct only with `-threads 1`. The port always writes the correct numbers.
- For the option `ildctcmp`, the `dvvideo` encoder has only the methods `vsad`, `vsse` and `zero`. With `satd`, FFmpeg reads rows that are not in the block.
- FFmpeg on x86 uses a faster transform for `dvvideo` and `dnxhd`. The port gives the result of `-dct int`, which is also the usual result of FFmpeg on ARM.
- With `huffyuv` and `ffvhuff`, the option `non_deterministic` has no effect. The output of the port does not depend on the threads.
- The `magicyuv` encoder permits a maximum of 256 slices for all planes.
- With `-layer_rates`, JPEG 2000 files have a small loss, also with `-pred 1`. This is the same in FFmpeg.

The last encoders use Go modules from [avsuite-go/imagelibs](https://github.com/avsuite-go/imagelibs). This table shows their time in milliseconds for 5 noisy pictures of 1280x720, on 4 processor cores (2.1 GHz). The C version has vector code for x86.

| Encoder | C, 1 thread | Go, 1 thread | C, 4 threads | Go, 4 threads |
| --- | --- | --- | --- | --- |
| `libwebp` | 849 | 949 | 863 | 411 |
| `libwebp -lossless 1` | 1883 | 2590 | 1895 | 1061 |
| `libwebp -compression_level 0` | 135 | 262 | 139 | 126 |
| `libopenjpeg` | 1771 | 2737 | 749 | 1057 |
| `libjxl` | 1611 | 816 | 680 | 636 |
| `libjxl -effort 3` | 181 | 531 | 154 | 443 |

To add an encoder, put its checksums in a list for `codectest.CheckVideoEncoders`. This function also compares the packets with those of FFmpeg. If the encoder has no loss, put its formats in a list for `codectest.CheckLossless`, which decodes the packets.

### The encoders for older formats

These encoders use the same parts as [the picture encoders](#the-picture-encoders). Most of them compare a picture with the last one, thus they use only one thread. The planes or the slices of a picture can use more threads.

| Encoder | Method |
| --- | --- |
| `cinepak` | Each block of 4x4 pixels uses one or four vectors from two codebooks. `internal/elbg` finds the best codebooks. The encoder compares some divisions of a picture into strips, which is slow. `-max_strips 1` is the fastest |
| `svq1` | The encoder finds the motion, and then the best vectors of the constant codebooks for each block. `-motion-est` selects the search |
| `roqvideo` | Each block of 8x8 pixels uses a vector, one cell or four smaller parts. The encoder calculates new cells for each picture |
| `a64multi`, `a64multi5` | Four pictures (`-q:v` changes the number) have one set of characters in common. A packet contains these pictures |
| `msvideo1`, `rpza`, `smc` | Each block of 4x4 pixels has a small number of colors. The options of `rpza` select the permitted errors |
| `msrle` | Rows with runs of equal pixels. Pixels that do not change need almost no bytes |
| `zmbv` | Lossless. The encoder finds the motion of blocks of 16x16 pixels, and compresses the differences with Deflate. `-me_range` sets the size of the search |
| `flashsv`, `flashsv2` | Only the blocks that change are in a packet, with Deflate. `flashsv` is lossless |
| `zlib`, `pdv` | Lossless. Deflate compresses the full picture |
| `cljr` | Each sample has a constant size of 5 or 6 bits. `-dither_type` selects the method to decrease the visible errors |
| `asv1`, `asv2` | A cosine transform and constant tables, without references to other pictures |
| `dxv`, `vbn` | Textures that a graphics card can read directly. `dxv` also removes equal parts |
| `vc2` | A wavelet transform, without references to other pictures. Each packet has the size that `-b:v` gives. The encoder finds the best quantizer for each slice |
| `snow` | A wavelet transform and motion with blocks that overlap. `-motion_est iter` examines each block again after a change of its neighbors. This is slow, but the files are smaller. `-q:v 0 -pred dwt53` has no loss |

These parts of other packages make the encoders smaller:

- `mpegenc.BlockSearch` finds the motion of one block. `svq1` and `snow` use it with their own filters.
- `mpegenc.PictureRate` is the control of the bit rate for a codec without macroblocks. `snow` uses it.
- `deflate.Packer` keeps the compressed data in memory. `deflate.Writer.Sync` writes all data, but does not end the stream.

The files of the Snow encoder have the steps in their names: the search (`encodermotion.go`, `refiner.go`), the transform (`decompose.go`) and the codes of the coefficients (`encoderbands.go`).

Some results are different from FFmpeg:

- FFmpeg on x86 uses approximate functions in the motion search of `svq1` and `snow`. The port gives the result of `-flags bitexact`. For `asv1` and `asv2`, it gives the result of `-dct int`.
- `rpza`: FFmpeg changes red and blue in blocks with four colors, and its files never have the mark for independent pictures. The port writes the correct colors and marks.
- `smc`: If the width is not a multiple of 4, FFmpeg can compare pixels that are not in the picture. The port does not use them.
- `asv1`: A very large coefficient gets a wrong value in FFmpeg. The port writes the largest possible coefficient.
- `roqvideo`: If the number of macroblocks is odd, FFmpeg writes a wrong size into the packet. The port writes the correct size.
- `a64multi`, `a64multi5`: FFmpeg loses one picture after each group. The port keeps all pictures. If the width is less than 320, the characters of FFmpeg are at wrong positions.
- `cinepak`: FFmpeg can write a wrong type for the strips of a picture. The port writes the type that agrees with the data.
- `svq1`: FFmpeg does not limit its decoded pixels to 8 bits. Thus the errors can become larger from picture to picture. The port limits them, as decoders do.
- `vc2`: The port marks all packets as independent, but FFmpeg does not. For very small pictures with `yuv420p`, FFmpeg writes wrong colors. The decoder of FFmpeg cannot read two of the formats that `-strict strict` permits, but the port can.
- `vc2`: FFmpeg can stop with an error if the video is interlaced and the second field is larger than the first one. The port writes the packet.
- `snow`: With an extremely small quantizer, such as `-q:v 0.01`, FFmpeg writes almost empty independent pictures. The port writes all coefficients.
- `snow`: If the width or the height is not a multiple of 16, or if a gray video uses `-motion_est iter`, FFmpeg reads undefined values. The port uses the nearest pixels of the picture.
- `snow`: The methods `w53` and `w97` for `-cmp` are not available.

Some small pictures of `msrle` and `zlib` have the same size with and without compression. Then the decoders of FFmpeg and of the port read them incorrectly. This is a property of the formats.

The table has the time in ms for some videos with a size of 1280x720. The size for `svq1` is 640x480, that for `vc2` is 1920x1080 and that for `cinepak` is 320x240. The computer has 4 processor cores.

| Encoder | C, 1 thread | C, 4 threads | Port, 1 thread | Port, 4 threads |
| --- | --- | --- | --- | --- |
| `snow` | 699 | 701 | 551 | 488 |
| `snow` with `-motion_est iter` | 759 | 771 | 1223 | 1129 |
| `svq1` | 599 | 619 | 648 | 299 |
| `vc2` | 1004 | 472 | 1042 | 525 |
| `cinepak` | 3860 | 3858 | 3302 | 3223 |
| `zmbv` | 14449 | 14555 | 17900 | 16818 |
| `flashsv2` | 2185 | 2135 | 2425 | 2525 |
| `zlib` | 485 | 208 | 572 | 247 |
| `msvideo1` | 710 | 721 | 1344 | 1694 |
| `rpza` | 193 | 153 | 323 | 325 |
| `asv2` | 105 | 107 | 193 | 105 |

### The smaller sound encoders

These encoders use `audioenc.Base` from `internal/audioenc`. An encoder gives `Base.Run` a function that adds the data of one frame to a packet. An encoder with a delay uses `Base.Send` and calculates the times of the packets with `avcodec.FrameTimes`.

| Encoder | Method and limits |
| --- | --- |
| `wavpack` | Lossless. The encoder predicts each sample with up to 16 adaptive steps. `-compression_level` (0 to 8) selects the number of steps and the number of trials. From level 2, the encoder compares different steps for each block |
| `tta` | Lossless. There is only one method, thus the encoder is fast |
| `wmav1`, `wmav2` | Up to two channels and 50 kHz. The encoder finds the volume with which a packet has the correct size |
| `sbc` | Bluetooth sound. `-msbc 1` selects the format for calls, and `-sbc_delay` the maximum delay |
| `aptx`, `aptx_hd` | Bluetooth sound with two channels. With 48 kHz, `aptx` has 384 kbit/s and `aptx_hd` has 576 kbit/s. Add the option `-strict -2` |
| `g723_1` | Speech with 8000 Hz, one channel and 6300 bit/s |
| `real_144` | Speech with 8000 Hz, one channel and 8000 bit/s |
| `nellymoser` | Speech for Flash Video. `-trellis 1` uses a slower search with a better result |
| `comfortnoise` | The noise in the pauses of a call |
| `pcm_bluray`, `pcm_dvd`, `s302m` | Samples without compression for Blu-ray, DVD-Video and MPEG transport streams. `s302m` needs the option `-strict -2` |
| `dfpwm`, `roq_dpcm` | Sound for the ComputerCraft game and for id RoQ videos |

The output is the same as that of FFmpeg, except for these differences:

- The port gives the result of FFmpeg without vector code. For `wmav1`, `wmav2` and `nellymoser`, the vector code of FFmpeg rounds some numbers differently. Use the FFmpeg option `-cpuflags 0` to compare the packets.
- With eight channels and 24 bits, `pcm_bluray` in FFmpeg writes the incorrect 8 bits of each 32-bit sample. The port writes the correct bits.
- If the bit rate is too low for `sbc`, the port gives an error. FFmpeg writes packets that decoders cannot read.

To add an encoder, put its checksums in a list in its test, and use `codectest.CheckEncodeList`. If the encoder has no loss, use `codectest.CheckLosslessList`.

### The picture scaler

A `swscale.Context` converts one frame at a time. It keeps its filters and tables while the properties of the frames stay the same. There are two methods:

- **Direct conversions** keep the size. Each one implements `step`. `unscaled.go` selects the first one that supports the two formats. For example, `mover` moves components without a calculation, and `fastRGB` changes YUV to RGB with tables.
- **The scaler** changes the size, and it does all conversions that have no direct method. A reader changes a row of the source to luma, chroma and alpha. The horizontal filter changes the width. A writer then mixes the rows with the vertical filter and writes the output format.

A filter for a graphics card can use the same weights as the scaler. `Options.NewFilters` calculates them.

The scaler divides the output into slices and uses one goroutine for each slice. The number of goroutines does not change the output.

If the color primaries or the transfer function change, `color_map.go` makes one more step. An example is HDR to SDR. The step calculates a table with the output color for 65 values of each of red, green and blue. For all other colors, it uses the four nearest entries. The table depends on the option `intent`:

| `intent` | Colors that the output cannot show |
| --- | --- |
| `perceptual` | Reduce the contrast and the saturation of the full picture |
| `relative_colorimetric` (default) | Move only these colors into the range of the output |
| `saturation` | Change the full range of the source to the full range of the output |
| `absolute_colorimetric` | The same as `relative_colorimetric`, but keep the white of the source |

To add a pixel format, add its properties to the table in `avutil`. The readers and writers use these properties, so most formats need no new code. Then add the format to the lists in `format.go`.

### Memory

Packets and frames use buffers from `avutil.NewBuffer`. A buffer counts its owners, and it goes back to a pool when the last owner calls `Release`. A decoder can give its caller the memory of the packet. Thus, do not change the data of a packet or a frame that a function gives you.

A callback gets each frame or packet. It must copy the data, or call `Retain` on the buffer, if it needs the data after it returns.

### Frames in a device

A graphics card has its own memory. A copy between this memory and the program is slow. Thus a frame can stay in the device from the decoder through the filters to the encoder. A filter graph moves only a reference to the frame.

| Type in `avutil` | Function |
| --- | --- |
| `DeviceType` | An interface to devices, such as Vulkan. A module registers it, and a user gives its name |
| `Device` | A connection to one device. `Derive` connects a different interface to the same hardware |
| `SurfacePool` | Supplies the frames of one format and size. A frame goes back to the pool when its last owner releases it |
| `Surface` | The memory of one frame in the device. `Frame.Surface` returns it, and the frame then has no planes |

These functions move a frame:

| Function | Result |
| --- | --- |
| `SurfacePool.Upload`, `Frame.Download` | A copy of the frame in the device or in the program |
| `Frame.Map` | The same memory as a frame with a different format, without a copy. To map it back gives the original frame |

In a filter graph, `Properties.Pool` is the pool of the frames on a link. The graph copies it from the input to the output of each filter. The filters `hwupload`, `hwdownload` and `hwmap` set it. The filter `crop` cannot change the start of a frame in a device, so it only sets `Frame.Crop`. A filter or an encoder in the device must obey this field.

The option `-hwaccel` asks for a device. If the device does not open, the command stops. If the device opens but cannot decode the stream, the command shows a warning and uses the Go decoder.

To add a type of device, make a module in `gpu`:

1. Write a `DeviceDriver` and a `PoolDriver`, and register them with `avutil.RegisterDeviceType`. If the device can share memory, the pool also implements `PoolMapper`.
2. For a decoder, call `avcodec.RegisterAccelerator`. It replaces the Go decoder if the user asks for the device. It gets the device in `Parameters.Device`, and returns `avutil.ErrUnsupported` for a stream that the device cannot decode.
3. For an encoder, set the field `Devices` of its descriptor. It gets the pool of the frames in `Parameters.Pool`.
4. If a codec has a session in the device, give it the method `Close`.
5. If a device must know when a frame has no more owners, its pool also implements `SurfaceRecycler`.

A codec with the field `Devices` is not the default codec if there is one that needs no device. A user gives its name to select it.

The module `gpu/nvidia` is the example for a graphics card.

`internal/hardwaretest` is a small example. Its device is a part of the memory of the program. The tests in `internal/ffmpeg/device_test.go` use it to count the copies. They show that no download occurs between the decoder and the encoder, and that nothing stays open at the end. These tests need no graphics card.

## Acceleration levels

| Level | When the program has it |
| --- | --- |
| Assembly | Always, on amd64 and arm64. The build tag `purego` removes it |
| Go vector package | If the build uses `GOEXPERIMENT=simd`, on amd64, arm64 and WebAssembly. The Makefile and CI set this variable |
| Plain Go | Always |

The program selects the fastest level for each function when it starts. On amd64, the first two levels need a processor with AVX2. Thus a program operates on all processors, and you do not have to select a level.

Go 1.27 enables its vector package only when `GOEXPERIMENT=simd` is set. A module cannot set this variable, thus a usual `go build` or `go install` makes a program without the vector code. If your program imports this library, set the variable in your own build. To set it for all your Go programs, use `go env -w GOEXPERIMENT=simd`.

The MPEG video encoders, the H.264 encoder, the H.265 encoder, the VP9 decoder, the H.264 decoder, the HEVC decoder, the AV1 decoder and the picture scaler have assembly for some functions. The other parts, such as the filters and the sound codecs, have only vector code.

This table shows the processor time to decode a video, in seconds, on a 2.1 GHz Intel Xeon with one thread.

| Build | H.264, 720p, 100 frames | VP9, 1080p, 50 frames |
| --- | ---: | ---: |
| `GOEXPERIMENT=simd go build`, or `make` | 4.9 | 0.8 |
| `GOEXPERIMENT=simd go build -tags purego`, or `make ASM=0` | 6.8 | 1.0 |
| `go build` | 7.0 | 1.0 |
| `go build -tags purego` | 12.2 | 4.5 |

CI tests the first three builds on amd64 and on arm64.

No package of this project uses cgo in the usual build, and CI checks this. The build tag `ffplugins`, together with `CGO_ENABLED=1`, adds the parts that load C libraries of other projects. `make PLUGINS=1` sets both. Only the effect `ladspa` of the [SoX port](sox/DETAILS.md#plugins) uses this tag. It is not an acceleration level, and you can use it with each level.

### Shared kernels

The repository [avsuite-go/kernels](https://github.com/avsuite-go/kernels) has the functions that other projects can also use. The packages here have only the functions for one codec or one filter. These modules come from that repository:

| Module | Contents |
| --- | --- |
| `kernels/base` | The vector types `vec`, the tables of functions `kernel`, the support of the processor `cpu`, and the common tests `kerneltest` |
| `kernels/ffmpeg` | The operations on blocks of pixels `blocks`, the filters for HEVC and VVC `h26x`, the rows of pixels `pixelvec`, the groups of samples `audiodsp`, and the sums for linear prediction `lpcdsp` |
| `kernels/dav1d` | The interpolation `mocomp` for the decoders for AV1, HEVC and VVC |

To change a shared function, change that repository first. After the merge, use `GOWORK=off go get` with the new commit in each module here that names it. To test the two changes together, add the directories of your copy to `go.work`, but do not commit this.

### Add an accelerated function

1. Write the plain Go function first. Make sure that it agrees with the C version.
2. Put it in a table from the package `base/kernel` of [the shared kernels](#shared-kernels).
3. Write the vector function in a file `*_vector.go` with the build constraint `goexperiment.simd`. If it uses `base/vec`, the constraint is `goexperiment.simd && (amd64 || arm64 || wasm)`. Add it to the table from an `init` function.
4. Use the portable `simd` package if it has the necessary operations. Then one function operates on all types of processors. If it does not, use `base/vec`, which operates on amd64, arm64 and WebAssembly. Do not use `simd/archsimd` in new code, because it is different for each type of processor.
5. Test and measure all versions with the `All` method of the table. For functions on blocks of pixels, `base/kerneltest` does this.

These rules prevent slow vector code on amd64:

- If a function uses only 128-bit vectors, call `pixelvec.PrepareSmallVectors` at its start. If it uses 256-bit vectors, call `vec.ClearUpperHalves` at its end. If it uses the package `simd`, call `kernel.FinishVectors` after its last vector operation.
- Go 1.27 can write the upper halves of the vector registers when it interrupts a calculation that is longer than 10 ms. After that, fused operations are very slow on Intel processors. This also occurs in code without vectors, because `math.FMA` and `math.Exp` use fused operations, and `math.Pow` and `math.Tanh` use `math.Exp`. In loops, use the functions of `internal/libm`, such as `QuickPow` and `QuickExp`, or call `kernel.FinishVectors` first. To find this fault, compare the time of a command on one core with its time when `GODEBUG=asyncpreemptoff=1` is set. The development version of Go saves these registers in a different way, so examine this again with Go 1.28.
- Use a broadcast of zero, and not an empty vector such as `vec.Uint8x16{}`. Go makes an empty vector with an SSE instruction.
- Do not put vectors in an array or in a structure after the first 256-bit instruction. Do not copy arrays there.
- Use `pixelvec.View` to read and write the rows of a block. It examines the size of the block one time. A slice needs a check for each row.
- If a function with 256-bit vectors returns a number, put the calculation in an inner function with `//go:noinline`. If you do not, the compiler can move vector instructions after `ClearUpperHalves`.

### Vectors for amd64, arm64 and WebAssembly

The package `base/vec` has one set of vector types with 128 and 256 bits. On amd64, they are the types of `simd/archsimd`. On arm64 and WebAssembly, a type with 256 bits contains two vectors with 128 bits, and the methods have the names and the results of the amd64 methods. Thus the vector functions of the codecs, the filters and the scaler have one source for all types of processors. The versions have the names `avx` and `avx2` on amd64, `neon` on arm64 and `wasm` on WebAssembly. The versions `fma3` are only for amd64, because they round as the x86 assembly code of FFmpeg does.

- If a method is not in `vec_arm64.go` or `vec_wasm.go`, add it there, in the repository of the shared kernels. `vec_test.go` compares the methods that are difficult to make on these processors with plain calculations.
- One file of each package that uses `base/vec` must have a blank import of `simd/archsimd`. The compiler inlines a method only if the package imports the package of the method. Without the import, the vector code is much slower. A test finds packages without it.
- Two results are different on amd64. `ConvertToInt32` gives the smallest integer on amd64 if a number is too large, and the nearest integer on the other processors. If a value is not a number, `Max` and `Min` give one of their two values on amd64, and always the second one on the other processors.

### WebAssembly

The project builds for `GOOS=js` (browsers and Node.js) and for `GOOS=wasip1` (servers). Set `GOARCH=wasm`. With `GOEXPERIMENT=simd`, the program uses the 128-bit vectors of WebAssembly. All current browsers support them. There is no assembly level.

This table shows the approximate time of the full command in Node.js 22, in seconds, on one core of a 2.1 GHz Intel Xeon. Each time includes 0.8 seconds, in which Node.js reads and compiles the program.

| Command | Vector code | Plain Go |
| --- | ---: | ---: |
| Decode 50 frames of VP9, 1080p | 4.5 | 12.6 |
| Decode 60 frames of H.264, 720p | 2.9 | 3.5 |
| Encode 40 frames with `mpeg4`, 720p | 2.4 | 3.4 |
| Change the size of 40 frames, 1280x720 to 1920x1080 | 2.4 | 4.5 |

These properties of WebAssembly change the methods in `vec_wasm.go`:

- A shift has one count for all elements of a vector.
- Go 1.27 has only one operation that moves elements, `LookupOrZero`. It needs a vector with the positions. Shifts and additions of wider elements are frequently faster.
- A call puts the vectors in memory. Keep a method small, because the compiler inlines only small functions.

### Add an assembly function

Write assembly only if a benchmark of the full command shows that the vector code is too slow.

1. Put the assembly in `*_asm_amd64.s` and `*_asm_arm64.s`, with the build constraint `!purego`. Write the name of the FFmpeg file at its start. Make sure that the license of this file is the LGPL. Some files are only for the GPL.
2. Declare the functions in `*_asm.go` with the constraint `!purego && (amd64 || arm64)`, which the two types of processors share, and write a Go function that examines the sizes. The assembly does not examine them. If a function is only for one type of processor, use `*_asm_amd64.go`.
3. Add the functions to the tables in a function such as `addAssembly`. The `init` function of the vector code calls it last, thus the assembly becomes the best version. The file `*_noasm.go` has an empty `addAssembly` for programs without assembly. The file `*_asmonly.go` has the `init` function for programs without vector code. Thus the assembly functions must not use `base/vec`. Get the support of the processor from `base/cpu`.
4. On amd64, end each function with `VZEROUPPER`. The Go code that calls it has SSE instructions.
5. Put all macros before the first function. If you do not, `go vet` reports errors that are not correct. A `TEXT` line cannot be in a macro.
6. If a function gets a pointer to a local variable, call the assembly directly and use `//go:noescape`. A call through a variable puts the local variable on the heap. This made the trial for H.264 slower. For the same reason, a function in a table must not have pointers to small local variables as parameters. Use values.
7. Two packages cannot share the macros of an assembly file. If two packages need the same assembly, put it in one package and export a Go function. For example, the shared package `dav1d/mocomp` has the interpolation for the decoders for AV1, HEVC and VVC.
8. The assembler of Go does not have all NEON instructions. For example, it does not have `UABD` and `SQRSHRUN`. Write a macro that makes the instruction with `WORD` from the numbers of the registers. `llvm-mc --triple=aarch64 --show-encoding` shows the correct number.
9. To test the arm64 code on an amd64 computer, build the test with `GOARCH=arm64 go test -c`, and run it with `qemu-aarch64-static`. Do not use this to measure the speed.

`avutil/adler32` is a complete example of vector code. These are the median speeds of three methods for one CIF video frame of 152,064 bytes. The test used Go 1.27.5 on one core of a 2.1 GHz Intel Xeon with AVX-512.

| Method | Speed (GB/s) |
| --- | ---: |
| One byte in each step | 2.5 |
| 8 bytes in each step, as in FFmpeg (the plain Go version) | 4.7 |
| AVX2 dot products from `simd/archsimd` | 9.8 |
| Portable vectors (the vector version) | 19.1 |

### Floating-point results

The order of the additions changes the last bits of a floating-point result. The assembly code of FFmpeg uses a different order from its C code, so the two do not agree with each other.

- The plain Go functions agree with the C code of FFmpeg (`-cpuflags 0`).
- The vector functions of the resampler agree with the FMA3 assembly code, which FFmpeg uses on most computers.
- All other vector functions give the same result as the plain Go functions.

The option `-cpuflags` has no effect, because the versions of a function give the same results.

For tables, use `internal/libm` and not `math`. The functions of `math` are different from the C library for up to 25% of the values. The functions of `internal/libm` are different for 0.2%. The sine and the cosine use a table and need approximately 20 ns. They use a slower calculation only if the last bit is not certain. For the exponential of each sample, use `libm.FastExp`. It is faster than `math.Exp` and has almost the same accuracy as the C library. `FastExp2`, `FastLog`, `FastLog2`, `FastPow` and `FastAtan` have the same purpose.

## Speed

The [speed dashboard](speed/README.md) has the current comparison with FFmpeg. The values in this part are older, and come from different computers.

This table compares the full command with the C version. Each test converts 20 minutes of 48 kHz stereo audio (230 MB) or 100 frames of 1920x1080 video (311 MB) and writes to `/dev/null`. The values are the median time of 5 runs, in milliseconds, on 4 cores of a 2.3 GHz Intel Xeon with AVX-512. The files were in the memory cache.

| Conversion | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| WAV, stream copy | 183 | 52 | 52 |
| WAV to `pcm_s16le` | 339 | 71 | 63 |
| WAV to `pcm_s24le` | 390 | 118 | 278 |
| WAV to `pcm_f32le` | 358 | 100 | 193 |
| WAV to `pcm_alaw` | 382 | 117 | 111 |
| WAV, `-ac 1` | 331 | 253 | 253 |
| WAV, `-af volume=0.5` | 368 | 152 | 353 |
| WAV, `-ar 44100` | 801 | 1422 | 2007 |
| Raw video | 61 | 69 | 66 |
| Raw video, `-vf crop=1280:720` | 55 | 56 | 57 |
| Raw video, `-vf vflip` | 55 | 88 | 88 |
| Raw video, two pictures with `hstack` | 116 | 150 | 148 |
| Raw video, `-s 1280x720` | 100 | 339 | 652 |
| Raw video, `-pix_fmt rgb24` | 131 | 527 | 508 |

This table compares the decoders for an MP3 file of 10.7 minutes and an MP2 file of 5 minutes. The command discards the decoded audio (`-f null`). The values are in milliseconds.

| Decoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `mp3float` (the default for MP3) | 533 | 323 | 484 |
| `mp3` | 744 | 394 | 506 |
| `mp2float` | 329 | 363 | 474 |
| `mp2` (the default for MP2) | 439 | 370 | 470 |

This table compares the decoders for an AC-3 file of 9.4 minutes and an E-AC-3 file of 8 minutes, with 5.1 channels.

| Decoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `ac3` | 1086 | 1604 | 2204 |
| `ac3_fixed` | 1682 | 1859 | 2341 |
| `eac3` | 893 | 1372 | 1731 |

This table compares the DTS decoder. The core and the lossless file contain audio with 5.1 and 7.1 channels. The lossless extension uses most of its time to read the bits of the residuals. Each result depends on the one before it, so vector code does not help there.

| File | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| Core, 2.1 minutes | 540 | 1182 | 1375 |
| DTS-HD Master Audio (lossless), 12.5 seconds | 185 | 303 | 300 |

This table compares the decoders for an AAC file of 9 minutes at 48 kHz, with 2 channels.

| Decoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `aac` | 657 | 709 | 884 |
| `aac_fixed` | 1008 | 679 | 880 |
| `aac_latm` | 698 | 631 | 885 |

This table compares the decoders for HE-AAC files of 7 minutes at 44.1 kHz, with 2 channels. HE-AAC v2 has parametric stereo.

| Decoder and format | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `aac`, HE-AAC | 544 | 948 | 1620 |
| `aac_fixed`, HE-AAC | 1463 | 1450 | 2051 |
| `aac`, HE-AAC v2 | 547 | 913 | 1659 |
| `aac_fixed`, HE-AAC v2 | 1319 | 1353 | 1845 |

For a USAC file without spectral band replication, the C version uses 281 ms, the vector code 230 ms, and plain Go 268 ms.

This table compares the Vorbis decoder for files at 44.1 kHz. Old files use the floor of type 0.

| File | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| Floor of type 1 | 772 | 827 | 1105 |
| Floor of type 0 | 1424 | 1312 | 1537 |

This table compares the Opus decoder for 4.5 to 5 minutes of audio. It contains the time for the conversion of the voice part to 48 kHz.

| Method | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| SILK (voice) | 511 | 564 | 642 |
| SILK and CELT together | 783 | 943 | 1058 |
| CELT (music) | 550 | 869 | 894 |

This table compares the Vorbis encoder for 4.5 minutes of audio at 48 kHz, with 2 channels. As in FFmpeg, the encoder is experimental. Thus it needs the option `-strict experimental`. Most of the time goes to the search of the nearest vector in a codebook.

| Quality | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `-q:a 3` | 3105 | 1098 | 2087 |
| `-q:a 8` (usual) | 4392 | 1612 | 3645 |

This table compares the Opus encoder for 30 seconds of audio at 48 kHz, with 2 channels. As in FFmpeg, the encoder is experimental. Thus it needs the option `-strict experimental`. For each frame, it calculates the errors for 24 different relations between the channels.

| Encoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `opus` | 658 | 1337 | 1469 |

This table compares the MP2 encoders for 4.5 minutes of audio at 48 kHz.

| Encoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `mp2` | 620 | 441 | 701 |
| `mp2fixed` | 599 | 419 | 677 |

This table compares the AC-3 and E-AC-3 encoders for 5 minutes of audio at 48 kHz, with 5.1 channels.

| Encoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `ac3` | 1443 | 1446 | 1990 |
| `ac3_fixed` | 1609 | 1529 | 2057 |
| `eac3` | 1458 | 1528 | 2251 |

This table compares the MP3 encoder `libmp3lame` for 1 minute of audio at 48 kHz, with 2 channels. The C version is FFmpeg with LAME 3.100, which the compiler optimized with `-O3 -ffast-math`.

| Options | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `-b:a 128k` | 725 | 871 | 1128 |
| `-b:a 320k` | 792 | 842 | 1189 |
| `-b:a 128k -compression_level 0` | 2365 | 3065 | 4518 |
| `-abr 1 -b:a 128k` | 735 | 857 | 1134 |
| `-q:a 2` | 637 | 792 | 1306 |
| `-q:a 2 -compression_level 7` | 333 | 464 | 492 |

This table compares the DTS encoder for 15 seconds of audio at 48 kHz, with 5.1 channels. As in FFmpeg, the encoder is experimental. Thus it needs the option `-strict experimental`. With `-dca_adpcm 1`, it calculates the errors of 4096 predictors for each subband.

| Options | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| None | 690 | 624 | 1032 |
| `-dca_adpcm 1` | 5414 | 5145 | 15638 |

This table compares the encoders for TrueHD and MLP for 16-bit sound at 48 kHz, without a container. The values are nanoseconds for each sample on one core. As in FFmpeg, these encoders are experimental. Thus they need the option `-strict experimental`.

| Encoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `truehd`, 2 channels | 43 | 35 | 38 |
| `truehd`, 2 channels, `-lpc_type cholesky` | 61 | 82 | 92 |
| `mlp`, 6 channels | 34 | 27 | 31 |

This table compares the methods of the AAC encoder (`-aac_coder`) for 1 minute of audio at 48 kHz, with 2 channels. The usual method is `nmr`.

| Method | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `fast` | 508 | 646 | 731 |
| `twoloop` | 1431 | 2044 | 2261 |
| `nmr` | 1081 | 1590 | 2005 |

This table compares the ADPCM codecs without a container. The values are nanoseconds for each sample on one core. These codecs use each result to calculate the next sample, so vector code does not help.

| Codec | Decoder, C version | Decoder, port | Encoder, C version | Encoder, port |
| --- | ---: | ---: | ---: | ---: |
| `adpcm_ima_wav` | 4.7 | 6.7 | 14 | 17 |
| `adpcm_ms` | 3.4 | 5.4 | 8.5 | 17 |
| `adpcm_adx` | 6.4 | 4.8 | 20 | 28 |
| `adpcm_g722` | 28 | 30 | 44 | 48 |
| `adpcm_g726` | 78 | 57 | 87 | 77 |

The option `-trellis` makes the search of an encoder better but much slower. With `-trellis 5`, `adpcm_ima_wav` uses 1140 ns for each sample in the C version and 1650 ns in the port.

This table compares the lossless decoders in the same way, for 16-bit stereo sound. The C version uses its assembly code. Vector code helps only the long filters of Monkey's Audio.

| Decoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `alac` | 25 | 34 | 36 |
| `tta` | 17 | 30 | 33 |
| `wavpack` | 21 | 30 | 31 |
| `truehd` | 26 | 25 | 32 |
| `ape`, level "normal" | 46 | 64 | 70 |
| `ape`, level "extra high" | 78 | 100 | 241 |
| `wmalossless` | 72 | 69 | 108 |

The next table has the other lossless decoders. The port uses vector code. The values depend on the file, thus some lines have a range.

| Decoder | C version | Port |
| --- | ---: | ---: |
| `tak` | 20–25 | 27 |
| `als` | 17–80 | 19–68 |
| `ralf` | 19–20 | 19–27 |
| `shorten` | 10.5 | 11.5 |
| `osq` | 21 | 14 |
| `rka` | 78–93 | 87–109 |
| `dst` | 124 | 115 |

These are the values for two decoders with transforms and with vector code.

| Decoder | C version | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: |
| `wmav2`, stereo | 3.9 | 7 | 16 |
| `wmapro`, 6 channels | 3.7 | 5.9 | 13 |

This table compares the other decoders with transforms or filter banks.

| Decoder | C version | Port |
| --- | ---: | ---: |
| `atrac1` | 16–19 | 15 |
| `atrac3` | 19–35 | 17–20 |
| `atrac3plus` | 9–14 | 14–22 |
| `cook` | 9.8–14.5 | 17–25 |
| `mpc7` | 8.8 | 9.4 |
| `mpc8` | 9.0 | 11 |
| `qdm2` | 22 | 22 |
| `qdmc` | 7.2 | 11 |
| `imc` | 28–29 | 30–33 |
| `nellymoser` | 9–11 | 12–14 |
| `twinvq` | 4–6 | 10 |
| `binkaudio_dct` | 3.3–11 | 7.3–14 |
| `hca` | 3.5–7 | 8.5–9.8 |
| `dolby_e` | 3.7–6.4 | 9–12 |
| `sbc` | 22–48 | 25–40 |
| `aptx` | 50 | 75 |

This table compares the decoders for speech. Their sample rate is low (8,000 or 16,000), thus the time for each second of sound is small. These codecs use each sample to calculate the next one, so vector code does not help.

| Decoder | C version | Port |
| --- | ---: | ---: |
| `amrnb` | 36–56 | 37 |
| `evrc` | 113 | 101 |
| `qcelp` | 32 | 41 |
| `g723_1` | 52 | 44 |
| `g729` | 135 | 137 |
| `g728` | 137 | 181–187 |
| `gsm` | 9.8 | 17–19 |
| `ilbc` | 32.5 | 24 |
| `real_144` | 15 | 17 |
| `real_288` | 68 | 113 |
| `truespeech` | 23.5 | 18 |
| `siren` | 21 | 26–45 |
| `wmavoice` | 57–89 | 128–151 |
| `dss_sp` | 49 | 69 |

The simple codecs of games need 1 ns to 14 ns for each sample.

The C version starts several threads and sends each packet through them. The audio packets are small, so this has a large effect. Do not expect the same difference for complex codecs. The C version is faster when the resampler or the scaler does most of the work, because its assembly code is faster than the vector code of the port.

The Ogg demuxer reads 600 MB/s and the muxer writes 400 MB/s on one core, with packets of 1,000 bytes in the memory. The NUT demuxer reads 4 GB/s and the muxer writes 300 MB/s, with packets that have a mean size of 1,500 bytes. The CAF demuxer reads 7 GB/s and the muxer writes 480 MB/s, with packets that have a mean size of 4,000 bytes.

These are the speeds of the conversion functions for 2,048 samples on one core:

| Function | Plain Go (ns) | Vector (ns) |
| --- | ---: | ---: |
| 16-bit integer to 32-bit float | 1645 | 261 |
| 32-bit float to 16-bit integer | 3682 | 423 |
| 16-bit to 32-bit integer | 1962 | 257 |
| 32-bit integer to 24-bit little-endian packet | 1500 to 3300 | 710 |
| 24-bit little-endian packet to 32-bit integer | 1250 to 1550 | 680 |

These are the times of one transform on one core, in nanoseconds. The C version has assembly code only for floating-point numbers.

| Transform | C, no assembly | C, assembly | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| FFT, 256 numbers, `float32` | 980 | 240 | 570 | 1600 |
| FFT, 1024 numbers, `float32` | 4790 | 1080 | 2520 | 7470 |
| FFT, 1024 numbers, `int32` | 4660 | 4660 | 3150 | 7790 |
| MDCT, 1024 coefficients, `float32` | 3210 | 1620 | 3430 | 6790 |
| Inverse MDCT, 256 coefficients, `float32` | 620 | 150 | 480 | 1370 |
| Inverse MDCT, 1024 coefficients, `float32` | 2860 | 670 | 2030 | 5350 |
| Inverse MDCT, 1024 coefficients, `int32` | 3330 | 3320 | 2360 | 5530 |
| Inverse MDCT, 960 coefficients, `float32` | 2840 | 840 | 5930 | 6920 |

The vector code supports the lengths that are a power of two. The transforms give the same result as the C version without assembly code, for `float32` and `int32`. There is one exception. FFmpeg calculates an in-place transform of nine `int32` numbers incorrectly, because it reads a number after it changed that number. The port gives the correct result. For `float64`, the last bit can be different, because the C library does not always round a sine or a cosine to the nearest number.

These are the times to convert one second of audio on one core. They include the time to calculate the filter.

| Conversion | Plain Go (ms) | Vector (ms) |
| --- | ---: | ---: |
| 44.1 kHz to 48 kHz, 16-bit stereo, 32-bit float calculation | 2.1 | 1.3 |
| The same, 16-bit calculation | 2.5 | 1.4 |
| The same, 32-bit integer calculation | 3.3 | 2.9 |
| The same, 64-bit float calculation | 2.2 | 1.7 |
| 5.1 to stereo, 48 kHz, 32-bit float | 1.3 | 0.9 |

These are the times of complete graphs for one second of audio, or for 25 frames of 1280x720 video, on one core. The pictures have the format `yuv420p`.

| Graph | Time (ms) |
| --- | ---: |
| `crop=640:360` | 0.1 |
| `vflip` | 2.1 |
| `pad=1300:740:10:10` | 2.6 |
| `hflip` | 9.3 |
| `testsrc2` | 13.6 |
| `sine,volume=0.5` | 0.24 |

These are the approximate times to convert one frame on one core. The source is a 1920x1080 picture, and the scaler uses the bicubic filter. The processor is a 2.1 GHz Intel Xeon with AVX-512.

| Conversion | Plain Go (ms) | Vector (ms) |
| --- | ---: | ---: |
| `yuv420p` to 1280x720 | 17 | 6 |
| `yuv420p` to 3840x2160 | 68 | 16 |
| `yuv420p` to `rgba`, 1280x720 | 19 | 8 |
| `rgba` to `yuv420p`, 1280x720 | 29 | 13 |
| `yuv420p10le` to 1280x720 | 19 | 10 |
| `rgba` to `yuv420p`, same size | 26 | 5 |
| `yuv420p` to `rgba`, same size | 6 | 2 |
| `rgb24` to `bgra`, same size | 7 | 6 |
| `yuv420p` to `nv12`, same size | 1 | 1 |

These are the times of some picture filters for one second of 1280x720 video in `yuv420p` (25 frames) on one core. The C version uses its assembly code. The times include the source, which uses less than 1 ms.

| Filter | C version (ms) | Port (ms) |
| --- | ---: | ---: |
| `overlay` of a full picture with alpha | 50 | 76 |
| `transpose` | 8 | 13 |
| `fade` | 19 | 11 |
| `negate` | 2 | 4 |
| `lutyuv` | 9 | 11 |
| `select` with `scene` | 0.4 | 1 |
| `drawbox` of 900x500, not filled | 24 | 4 |
| `drawgrid` | 79 | 9 |
| `drawtext`, 12 letters of 60 pixels that change | 6 | 5 |
| `drawtext`, 17 letters of 60 pixels with a box, a border and a shadow | 13 | 15 |
| `yadif` | 45 | 63 |
| `bwdif` (50 frames) | 30 | 75 |
| `w3fdif` (50 frames) | 22 | 78 |
| `w3fdif` (50 frames), `yuv420p10` | 124 | 48 |
| `estdif` (50 frames) | 1550 | 1440 |
| `estdif=rslope=5:redge=5` (50 frames) | 9170 | 5300 |
| `curves=vintage`, `gbrp` | 26 | 23 |
| `chromakey`, `yuva420p` | 600 | 280 |
| `colorkey`, `rgba` | 86 | 174 |
| `colorchannelmixer`, `gbrp` | 52 | 156 |
| `gblur=5` | 63 | 107 |
| `avgblur=5` | 40 | 42 |
| `unsharp` | 94 | 62 |
| `hue=30` | 9 | 15 |
| `rotate=PI/6` | 185 | 214 |
| `tblend=average` | 5 | 10 |
| `maskedmerge` | 9 | 10 |
| `threshold` | 4 | 7 |
| `ssim` | 11 | 25 |
| `lut3d`, `gbrp` | 267 | 262 |
| `lut3d=interp=trilinear`, `gbrp` | 359 | 568 |
| `lut1d=interp=cubic`, `gbrp` | 220 | 8 |
| `colorbalance`, `gbrp` | 373 | 577 |
| `vibrance`, `gbrp` | 152 | 156 |
| `colorlevels`, `gbrp` | 50 | 12 |
| `monochrome` | 174 | 137 |
| `colorcorrect`, `yuv444p` | 36 | 150 |
| `exposure`, `gbrpf32` from `gbrp` | 78 | 593 |
| `grayworld`, `gbrpf32` from `gbrp` | 560 | 2114 |
| `convolution`, 3x3 | 35 | 37 |
| `convolve` with a picture of the same size | 9760 | 8270 |
| `deconvolve` with a picture of the same size | 11290 | 7430 |
| `xcorrelate` with a picture of 100x90 | 9830 | 8080 |
| `sobel` | 21 | 84 |
| `kirsch` | 273 | 75 |
| `erosion` | 119 | 31 |
| `inflate` | 56 | 52 |
| `morpho=erode` with a structure of 15x15 | 7 | 48 |
| `morpho=open` with a structure of 15x15 | 63 | 118 |
| `xfade=fade`, `yuv444p` | 27 | 20 |
| `xfade=slideleft`, `yuv444p` | 115 | 7 |
| `xfade=radial`, `yuv444p` | 331 | 702 |
| `vignette` | 57 | 108 |
| `noise=alls=20:allf=a` | 6 | 56 |
| `deband` | 150 | 255 |
| `lumakey`, `yuva420p` | 6 | 20 |
| `pixelize` | 9 | 23 |
| `chromashift` | 9 | 11 |
| `telecine` | 12 | 6 |
| `thumbnail=10` | 20 | 29 |
| `zoompan=d=1:z=1.5` | 17 | 114 |
| `palettegen`, `rgb32` | 43 | 74 |
| `palettegen`, `rgb32` with much noise | 993 | 2108 |
| `paletteuse=bayer`, `rgb32` | 221 | 163 |
| `paletteuse`, `rgb32` with much noise | 1460 | 1886 |
| `latticepal`, `rgb24` | 431 | 1041 |
| `eq=1.2:0.1:1.4` | 2 | 5 |
| `eq` with gamma | 5 | 7 |
| `boxblur` | 114 | 79 |
| `boxblur=20:1` | 89 | 38 |
| `hqdn3d` | 98 | 156 |
| `smartblur` | 26 | 150 |
| `sab` | 434 | 677 |
| `vaguedenoiser` | 538 | 636 |
| `owdenoise` | 35365 | 23149 |
| `spp=qp=9` | 460 | 970 |
| `pp7=9` | 600 | 780 |
| `fspp=qp=9` | 250 | 1360 |
| `bm3d`, 3 frames | 1160 | 2720 |
| `bm3d=group=8`, 3 frames | 22090 | 12500 |
| `ciescope` | 340 | 622 |
| `removelogo` with a logo of 200x80 | 819 | 181 |
| `colormatrix=bt709:bt601` | 44 | 47 |
| `phase` | 17 | 38 |
| `interlace=lowpass=complex` | 6 | 28 |
| `kerndeint` | 45 | 71 |
| `kerndeint=sharp=1:twoway=1` | 34 | 74 |
| `pullup` | 24 | 92 |
| `nnedi` | 7993 | 30204 |
| `mix` of two videos | 40 | 91 |
| `tmix` | 58 | 65 |
| `tmix=weights=1 2 3` | 55 | 104 |
| `maskedmerge` | 1 | 45 |
| `maskedmin` | 1 | 67 |
| `ssim` | 4 | 46 |
| `ssim360`, 1920x960 | 43 | 119 |
| `ssim360=use_tape=1`, 1920x960 | 840 | 1300 |
| `blackdetect` | 2 | 13 |
| `gainmap` | 1020 | 3200 |
| `v360=e:c3x2`, 1920x960, 200 frames | 1530 | 3200 |
| `v360=e:c3x2:cubic`, 1920x960, 200 frames | 6360 | 11540 |
| `perspective=10:10:W-9:0:3:H:W:H-20` | 122 | 282 |
| `stereo3d=sbsl:arcg` | 36 | 266 |
| `median` | 606 | 95 |
| `median=5` | 615 | 817 |
| `median=20` | 640 | 1050 |
| `tmedian` | 182 | 17 |
| `cas` | 252 | 51 |
| `hsvkey`, `yuva420p` | 519 | 147 |
| `backgroundkey`, `yuva420p` | 35 | 70 |
| `lagfun` | 40 | 35 |
| `amplify` | 132 | 112 |
| `shear=0.3` | 351 | 294 |
| `normalize`, `gbrp` | 92 | 34 |
| `idet` | 11 | 15 |
| `decimate` | 14 | 25 |
| `deflicker` | 47 | 17 |
| `lenscorrection=k1=-0.2:k2=0.1` | 54 | 94 |
| `signalstats` | 260 | 74 |
| `edgedetect`, `gray` | 140 | 103 |
| `blurdetect`, `gray` | 157 | 110 |
| `tlut2=c0=abs(x-y)` | 17 | 44 |
| `bitplanenoise` | 39 | 41 |
| `geq=lum(X\,Y)*(X+N)/W` | 1189 | 1063 |
| `geq=128+100*sin(X/20)` | 1270 | 1357 |
| `pseudocolor=p=magma` | 75 | 37 |
| `histogram` | 56 | 58 |
| `thistogram` | 42 | 56 |
| `vectorscope` | 24 | 21 |
| `waveform` | 39 | 45 |
| `waveform=row:c=7` | 77 | 152 |
| `waveform=f=aflat` | 90 | 205 |
| `datascope` | 108 | 189 |
| `pixscope` | 18 | 28 |
| `oscilloscope` | 6 | 39 |
| `removegrain=1:1` | 11 | 29 |
| `removegrain=4:4` | 16 | 267 |
| `removegrain=5:5` | 8 | 38 |
| `siti` | 876 | 174 |
| `blockdetect` | 150 | 293 |
| `chromanr` | 1187 | 1405 |
| `dblur` | 174 | 247 |
| `tmidequalizer` | 104 | 82 |
| `midequalizer` | 130 | 131 |
| `deblock` | 35 | 60 |
| `deblock=weak` | 20 | 41 |
| `yaepblur` | 404 | 279 |
| `guided` | 4660 | 779 |
| `varblur` | 460 | 567 |
| `greyedge` (`gbrp`) | 3211 | 1300 |
| `photosensitivity` | 32 | 51 |
| `tiltandshift` | 141 | 61 |
| `detelecine` | 7 | 8 |
| `fieldmatch` | 57 | 97 |
| `telecine,fieldmatch=combmatch=full` | 193 | 128 |
| `colormap=nb_patches=24` (`gbrpf32`) | 1608 | 1190 |
| `gradfun` | 9 | 18 |
| `dedot` | 54 | 110 |
| `tonemap=hable` | 242 | 454 |
| `huesaturation=30` | 252 | 408 |
| `despill` | 117 | 268 |
| `epx` | 139 | 289 |
| `xbr=2` | 446 | 380 |
| `xbr=4` | 511 | 796 |
| `xbr=2` with much noise | 2700 | 5030 |
| `hqx=2` | 1080 | 495 |
| `hqx=4` | 1960 | 891 |
| `hqx=2` with much noise | 2110 | 2950 |
| `multiply` | 32 | 58 |
| `corr` | 68 | 131 |
| `vif` | 2070 | 1690 |
| `xpsnr` | 70 | 65 |
| `vmafmotion` | 147 | 40 |
| `mestimate` | 670 | 205 |
| `mestimate=epzs` | 320 | 116 |
| `minterpolate=fps=50` | 4740 | 360 |
| `minterpolate=fps=50:me_mode=bidir` | 7620 | 840 |
| `deshake` | 411 | 111 |
| `deshake=edge=clamp` | 377 | 313 |
| `colorspace=all=bt709:iall=bt601-6-625` | 118 | 89 |
| `colorspace=all=bt709:iall=smpte170m:fast=1` | 9 | 4 |
| `colorspace=all=bt709:iall=bt2020:dither=fsb` | 260 | 349 |
| `colordetect` | less than 1 | 26 |
| `entropy` | 43 | 62 |
| `floodfill` | 38 | 182 |
| `selectivecolor` with two ranges | 212 | 348 |
| `atadenoise` | 55 | 149 |
| `fftfilt=dc_Y=1` | 1215 | 1420 |
| `fftdnoiz` | 768 | 2900 |
| `dctdnoiz=10` (`gbrp`) | 13200 | 24300 |
| `bilateral` | 153 | 275 |
| `framerate=60` | 10 | 19 |

For a format with 16 bits, FFmpeg examines all possible values for each value in the filter `midequalizer`, which takes some seconds for one picture. The port continues from the result of the previous value, thus it examines each value only one time.

For one picture, `nlmeans` needs 377 ms in the C version and 401 ms in the port. For each position in the research window, FFmpeg calculates the sum of the squared differences from the corner of the picture to each pixel. The port keeps only one row of sums and moves it down. Thus it needs less memory.

The filter `median` has three algorithms. For 25 values or less, it uses a sorting network that operates on full rows. For formats with more than 12 bits, and for 5 rows or less, it moves one histogram along the row. In the other cases, it keeps a histogram for each column, and the time does not depend on the radius. The benchmark `BenchmarkMedian` compares them.

Adjacent blocks of the filter `dctdnoiz` have most of their rows in common. FFmpeg transforms the rows of each block again. The port transforms each part of a row only one time and keeps the results for the next blocks.

For the filter `minterpolate`, FFmpeg writes a list of blocks for each pixel, and reads the lists at the end. The port adds each block immediately to the sum of the pixel, thus it reads and writes much less memory. The search also ignores a movement early if its cost is already larger than the smallest cost.

In a function with vectors, use `ShiftRight` with a vector of equal numbers if the shift is not a constant. `ShiftAllRight` uses an older instruction to move the shift to a vector. With it, the filter `colorspace` was seven times slower.

In a function with vectors, do not copy an array in a loop. The compiler uses older instructions for the copy, and the processor then needs much more time for each change of the instruction type. The filter `xpsnr` became two times faster when its functions did not copy arrays.

The filter `estdif` compares the pixels near each pair of rows along many slopes. FFmpeg calculates the cost of each slope again for each pixel. The port calculates the costs of a full row for each slope and adds the adjacent costs. Thus the time increases less when the search is larger.

The filter `removelogo` replaces each pixel of the logo with the mean value of the pixels in a circle. FFmpeg adds all pixels of the circle again for each pixel of the logo. The port keeps the sums of each row from its start, and thus it needs only two values for each row of the circle.

The filter `v360` calculates the position in the input for each pixel at the start. FFmpeg keeps the coordinates of all pixels that the interpolation uses. The port usually keeps only the first pixel of each square, and a list of pixels for the positions near the borders. For `interp=cubic`, this decreases the size of the map from 96 bytes to 36 bytes for each pixel. The time decreased from 81 ms to 57 ms for each frame.

The filter `bm3d` searches for similar blocks. It stops the comparison of two blocks when the difference is too large for the group. FFmpeg always compares all rows.

For five pictures with 640x360 pixels, `elbg` needs 470 ms in the C version and 628 ms in the port. The benchmark `BenchmarkFind` in `internal/elbg` measures the algorithm.

This table shows the processor time for the filters that show sound as pictures. The input is 20 seconds of stereo noise, and the times contain the generation of the noise. The C version uses its assembly code.

| Filter | C version (ms) | Port (ms) |
| --- | ---: | ---: |
| `a3dscope` | 370 | 540 |
| `abitscope` | 170 | 110 |
| `ahistogram` | 230 | 430 |
| `showcqt` | 701 | 1452 |
| `showcwt` | 235 | 295 |
| `showfreqs` | 1210 | 670 |
| `showfreqs=mode=line` | 160 | 250 |
| `showspatial` | 110 | 180 |
| `showspectrum` | 84 | 149 |
| `showspectrum=slide=scroll:overlap=0.8` | 492 | 736 |
| `showspectrum=start=100:stop=5000` | 154 | 172 |
| `showspectrumpic` | 455 | 577 |

For the filter `showwaves`, FFmpeg writes each pixel of a line for each sample. The port stores only the start and the end of the line, and adds the values one time for each column. Thus the time does not depend on the height of the lines.

This table shows the processor time for audio filters. The input is 10 minutes of 48 kHz stereo audio with 16 bits, except for `loudnorm`. The times contain the conversion of the sample format.

| Filter | C version (ms) | Port (ms) |
| --- | ---: | ---: |
| `equalizer`, 32-bit float | 262 | 302 |
| `equalizer`, 64-bit float | 323 | 345 |
| `lowpass` with `transform=zdf` | 405 | 423 |
| `lowpass` with `blocksize=2000` | 761 | 953 |
| `acompressor` | 786 | 923 |
| `agate` | 788 | 937 |
| `aecho`, one echo | 315 | 296 |
| `compand` | 940 | 1236 |
| `alimiter` | 797 | 1109 |
| `dynaudnorm` | 346 | 264 |
| `dynaudnorm=compress=5` | 752 | 1039 |
| `silenceremove` | 609 | 618 |
| `silenceremove` with `detection=peak` | 1069 | 1551 |
| `silencedetect` | 473 | 498 |
| `volumedetect` | 202 | 168 |
| `tremolo` | 340 | 231 |
| `vibrato` | 521 | 312 |
| `flanger` | 936 | 595 |
| `aphaser` | 357 | 239 |
| `chorus`, two copies | 554 | 541 |
| `apulsator` | 1241 | 2309 |
| `acrusher` | 2025 | 2495 |
| `stereotools` | 483 | 355 |
| `crossfeed` | 355 | 265 |
| `earwax` | 630 | 881 |
| `headphone`, 5.1 channels, 2000 values of response (1 minute) | 330 | 370 |
| `headphone=type=time`, 5.1 channels, 2000 values of response (1 minute) | 4960 | 3194 |
| `afwtdn=sigma=0.1` (1 minute) | 690 | 682 |
| `mcompand` (1 minute) | 700 | 809 |
| `surround` (1 minute) | 541 | 851 |
| `afftfilt` (1 minute) | 461 | 516 |
| `aspectralstats` (1 minute) | 307 | 311 |
| `adrc` (1 minute) | 873 | 639 |
| `arnndn` (30 seconds, a network with 168 neurons that have a state) | 946 | 630 |
| `spectrumsynth` (900 pictures with 128 columns) | 1287 | 431 |
| `apsyclip` (1 minute) | 2595 | 3700 |
| `acontrast` | 1052 | 1393 |
| `deesser=0.5` | 667 | 766 |
| `aemphasis` | 543 | 448 |
| `loudnorm` (1 minute) | 1183 | 1333 |
| `astats` | 1116 | 1455 |
| `ebur128` | 607 | 538 |
| `ebur128=peak=true` | 1995 | 3955 |
| `acrossover`, four bands of the 8th order | 4318 | 4538 |
| `asubcut` | 1461 | 829 |
| `atilt` | 1337 | 647 |
| `asoftclip` | 974 | 1121 |
| `asoftclip=oversample=4` | 3703 | 3647 |
| `afreqshift` | 2035 | 1829 |
| `adynamicequalizer` | 1097 | 1677 |
| `adynamicequalizer=auto=adaptive` | 2426 | 3641 |
| `adynamicequalizer` with `precision=double` | 1209 | 2259 |
| `adecorrelate` | 1135 | 1585 |
| `asubboost` | 522 | 665 |
| `aexciter` | 909 | 1214 |
| `virtualbass` | 755 | 2667 |
| `adynamicsmooth` | 1022 | 1157 |
| `dialoguenhance` | 2324 | 2361 |
| `speechnorm` | 998 | 860 |
| `drmeter` | 291 | 550 |
| `anlms` (1 minute) | 513 | 1465 |
| `arls` (1 minute) | 2324 | 2278 |
| `aap` (1 minute, mono) | 256 | 344 |
| `anlmdn` (1 minute, mono) | 1902 | 2535 |
| `adeclick` (1 minute, mono) | 665 | 465 |
| `adeclip` (2 seconds) | 17150 | 1000 |
| `afftdn` (mono) | 1704 | 2010 |
| `afir`, 2 seconds of response, `minp=256` (mono) | 1419 | 1848 |
| `aiir`, order 2 (mono) | 650 | 287 |
| `anequalizer`, two bands (mono) | 523 | 596 |
| `superequalizer` (mono) | 38 | 363 |
| `firequalizer` (mono) | 192 | 225 |

For the filter `adeclip`, FFmpeg solves the equations for the incorrect samples with all values of a matrix. Most of these values are zero. The port does not calculate with the zeros at the start of each row, and it gives the same result.

These are the times for the table that changes HDR video (`bt2020`, `smpte2084`) to `bt709`. The calculation uses 4 cores, and occurs one time for each stream.

| Method | Time (ms) |
| --- | ---: |
| `perceptual` | 1370 |
| `relative_colorimetric` | 810 |
| `saturation` | 82 |
| `absolute_colorimetric` | 890 |

The table then converts one 1920x1080 frame in 22 ms on one core.

This table shows the time to decode video with H.264, from the start of the command to its end. The values are the median time of 7 runs, in milliseconds, on one core of a 2.1 GHz Intel Xeon. The C version used one thread.

| Video | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| 100 frames of 1280x720, CABAC | 347 | 648 | 836 | 1169 |
| 100 frames of 1280x720, CAVLC, fields | 272 | 569 | 719 | 1034 |
| 13 frames of 1920x1080, CABAC | 76 | 103 | 209 | 241 |

The vector code calculates the samples between two samples 6 to 10 times faster than the plain code. It filters the edges of the blocks 3 to 7 times faster. After this, the arithmetic decoding uses the most time (approximately 15%).

This table shows the times with more threads, in seconds, on four cores of a 2.1 GHz Intel Xeon. The port used the vector code and the assembly code. The C version selected the number of threads.

| Video | C version | Port, 1 thread | Port, 4 threads |
| --- | ---: | ---: | ---: |
| 100 frames of 1280x720, 8.9 MB | 2.08 | 7.85 | 2.68 |
| 25 frames of 1920x1080, 1.6 MB | 0.46 | 2.04 | 0.58 |

This table shows the same times for VP9, on one core of a 2.3 GHz Intel Xeon.

| Video | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| 50 frames of 1920x1080 | 572 | 1158 | 1347 | 4199 |

The vector code calculates the samples between two samples approximately 30 times faster than the plain code. It filters the edges of the blocks 5 to 8 times faster, and calculates the 32x32 transform 5 times faster.

This table shows the same times for HEVC. The videos are conformance streams, and the values are the median time of 3 runs.

| Video | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| 60 frames of 2560x1600, 8 bits, 4:2:0 | 1248 | 2383 | 2964 | 8603 |
| 17 frames of 2560x1600, 10 bits, 4:2:2 | 1003 | 1747 | 1952 | 4746 |
| 30 frames of 832x480, 8 bits, 4:2:0 | 425 | 532 | 658 | 1260 |

With four threads, the port decodes the first video in 1007 ms. The vector code calculates the samples between two samples 10 to 25 times faster than the plain code, and calculates the transforms 4 to 10 times faster.

This table shows the same times for VVC. The videos are conformance streams with 10 bits, and the values are the median time of 3 runs.

| Video | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| 100 frames of 1280x720, 4:4:4 | 3807 | 6511 | 5427 | 14010 |
| 32 frames of 1920x1080, 4:2:0 | 935 | 1754 | 1536 | 3191 |
| 17 frames of 1920x1080, 4:2:2 | 635 | 773 | 765 | 1152 |

With four threads, the port decodes the first video in 3090 ms. The vector code of the interpolation, the adaptive filters and the transforms has the largest effect.

This table shows the time to decode 150 frames of 1920x1080 MPEG-2 video with 20 Mbit/s, on a 2.1 GHz Intel Xeon. The values are the median time of 5 runs, in milliseconds.

| Threads | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| 1 | 468 | 755 | 840 | 1388 |
| 4 | 196 | 360 | 354 | 484 |

The transform and the movement of blocks each use approximately 30% of the time, and the coefficients use 20%.

This table shows the same times for AV1, with dav1d as the C version, on one core of a 2.1 GHz Intel Xeon. The videos have the format 4:2:0. The values are the shortest time of 3 runs.

| Video | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| 60 frames of 1920x1080 from SVT-AV1, 8 bits | 509 | 2099 | 1986 | 8479 |
| 50 frames of 1280x720 from SVT-AV1, 8 bits | 143 | 417 | 553 | 2434 |
| 30 frames of 1280x720 from libaom, 8 bits | 53 | 192 | 309 | 1162 |
| 30 frames of 1280x720 from SVT-AV1, 10 bits | 124 | 598 | 461 | 1789 |

With four threads, the port decodes the first video in 797 ms. The vector code calculates the samples between two samples 8 to 20 times faster than the plain code. The directional filter is 10 times faster, and the Wiener filter is 6 to 14 times faster. The transforms with 16 rows or more are 3 to 15 times faster.

This table shows the time to encode 50 frames of 1280x720 video with 5 Mbit/s, on one core of a 2.1 GHz Intel Xeon. The values are the median time of 3 runs, in milliseconds.

| Encoder and options | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| `mpeg1video` | 155 | 389 | 441 | 1190 |
| `mpeg2video` | 150 | 386 | 444 | 1168 |
| `mpeg4 -bf 2` | 297 | 1153 | 871 | 3815 |
| `mpeg4 -bf 2 -flags +qpel` | 949 | 3401 | 2926 | 11601 |
| `mpeg4 -bf 2 -flags +mv4+aic -mbd rd -trellis 1` | 2208 | 2732 | 2702 | 5712 |

This table shows the same times for the related formats, on one core of a 2.8 GHz Intel Xeon.

| Encoder and options | C version, assembly code | C version, C code | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| `h263p` | 189 | 435 | 459 | 1343 |
| `flv` | 190 | 456 | 468 | 1382 |
| `msmpeg4` | 208 | 486 | 511 | 1426 |
| `wmv2` | 235 | 480 | 659 | 1569 |
| `wmv2 -flags +loop -mbd rd -trellis 1` | 1188 | 1592 | 2404 | 3500 |
| `mjpeg -q:v 4` | 339 | 580 | 455 | 815 |
| `mjpeg -q:v 4 -trellis 1` | 2305 | 2387 | 2460 | 2661 |
| `ljpeg` | 976 | 976 | 817 | 818 |
| `speedhq -q:v 4` | 253 | 488 | 484 | 766 |

The value for `wmv2` is from before its inverse transform had vector code. With more than one core, `mjpeg` is approximately 2 times faster.

The benchmark `BenchmarkKernels` measures each function that has vector code.

If the upper half of a vector register contains data, each change between SSE and AVX instructions is very slow. On a 2.1 GHz Intel Xeon (Emerald Rapids), it needs approximately 50 ns. Go uses SSE instructions to clear and to copy arrays. Go also restores the full registers after it stops a goroutine, and it does not clear the upper halves. Thus a function with only 128-bit vectors can be slow too. [Add an accelerated function](#add-an-accelerated-function) has the rules that prevent this. They made the MPEG-4 encoder 1.4 times faster, and the filter `mcompand` 6 times faster after a change of the channel layout.

This table compares the vector code with the assembly code. It shows the CPU time of the full command on one core of a 2.1 GHz Intel Xeon, in milliseconds. The values are the median of 5 runs for the encoders and VP9, 15 runs for H.264 and 3 runs for the sizes. The results of the decoders change by up to 10% between runs.

| Command | C version, assembly code | Port, vector code | Port, assembly |
| --- | ---: | ---: | ---: |
| Encode `mpeg2video` | 168 | 394 | 313 |
| Encode `mpeg4 -bf 2` | 283 | 813 | 555 |
| Encode `mpeg4 -bf 2 -flags +qpel` | 1134 | 3052 | 2265 |
| Decode H.264, 720p, 12 Mbit/s | 542 | 1121 | 892 |
| Decode VP9, 1080p | 350 | 726 | 567 |
| Decode AV1, 1080p, compared with dav1d | 509 | 1986 | 1581 |
| Decode HEVC, 1080p | 464 | 935 | 889 |
| Decode HEVC, 720p, 10 bits | 119 | 268 | 235 |
| Change the size of 50 frames, 1280x720 to 1920x1080 | 59 | 276 | 128 |
| Change the size of 50 frames, 1280x720 to 640x360 | 45 | 129 | 68 |

The assembly functions are up to 3 times faster than the vector functions. In the AV1 decoder and the HEVC decoder, the interpolation and the average of two predictions are up to 7 times faster.

This table shows the same comparison on one Arm Neoverse N2 core, in milliseconds. The values are the shortest times of 7 runs. FFmpeg does not have ARM assembly code for all quarter-pel functions of the MPEG-4 encoder. The time of dav1d without assembly code is not known.

| Command | C version, assembly code | C version, C code | Port, assembly | Port, vector code | Port, plain Go |
| --- | ---: | ---: | ---: | ---: | ---: |
| Encode `mpeg2video`, 720p | 223 | 332 | 457 | 700 | 1091 |
| Encode `mpeg4 -bf 2`, 720p | 344 | 653 | 765 | 1466 | 3094 |
| Encode `mpeg4 -bf 2 -flags +qpel`, 720p | 4261 | 4302 | 2864 | 7189 | 16265 |
| Decode MPEG-2, 1080p | 190 | 315 | 377 | 682 | 691 |
| Decode H.264, 1080p | 439 | 823 | 888 | 1200 | 1502 |
| Decode VP9, 1080p | 417 | 986 | 714 | 1728 | 3262 |
| Decode HEVC, 1080p | 492 | 809 | 853 | 1154 | 2753 |
| Decode HEVC, 720p, 10 bits | 200 | 224 | 284 | 408 | 912 |
| Decode AV1, 1080p, compared with dav1d | 684 | - | 2069 | 2933 | 5895 |
| Change the size of 50 frames, 1280x720 to 1920x1080 | 153 | 753 | 243 | 490 | 1113 |

These measurements show why the port is slower than FFmpeg with its assembly code:

- Checks of the bounds of slices do not have an effect that is possible to measure. A build without them (`-gcflags=-B`) was not more than 6% faster, which is less than the difference between runs. Thus more `unsafe` code does not help.
- Without assembly code, FFmpeg needs approximately the same time as the port.
- In H.264, the largest part of the difference is the control code, such as the decisions about the edges. In VP9 and in the encoders, it is the code for samples and transforms.
- The control code can wait for the memory of its own structures. If the code writes the fields of a structure and immediately copies the structure, the copy reads 16 bytes that come from two writes, and the processor stops for approximately 15 cycles. This was 5% of the time of the H.264 decoder and 8% of the time of the AV1 decoder. Write the fields in their final place, or give a pointer to the function that calculates them. The compiler keeps a structure with a maximum of four words in registers, thus such a copy is not slow.
- The positions of the reference samples are difficult to predict. `internal/prefetch` loads them approximately four macroblocks before the H.264 decoder uses them, as FFmpeg does. This made the motion compensation 1.3 times faster.
- The AV1 decoder reads the modes of a full row of superblocks before it makes the samples. Thus it loads the reference samples of the correct position four blocks before it uses them.
- The Go runtime needs approximately 1% of the time. But an allocation for each block needed 20% of the time of the VP9 decoder.

A vector shift by a variable number of bits is very slow in Go 1.27, because it mixes SSE and AVX instructions. Use `ShiftRight` with a vector of shifts. This change made the scaler 3 to 7 times faster.

The benchmark of the Matroska demuxer reads 1600 MB in each second, and the benchmark of the muxer writes 430 MB in each second. The packets are small (200 to 3000 bytes).

The benchmark of the MPEG-TS demuxer reads 2400 MB in each second, and the benchmark of the muxer writes 590 MB in each second.

The benchmark of the MP4 demuxer reads a file with 100 000 samples of 1000 bytes in 25 ms. This is 4000 MB in each second. The benchmark of the muxer writes small packets (200 to 3000 bytes) at 300 MB in each second, and at 200 MB in each second with encryption.

The benchmark of the IAMF demuxer reads 8,000 packets in 9 ms. The benchmark of the muxer writes them in 8 ms.

The demuxers for text subtitles read 65 MB (SRT) to 90 MB (ASS) in each second. The decoders read 15 MB (WebVTT) to 60 MB (ASS) in each second. A subtitle file usually has less than 100 KB.

The video parsers read 320 MB (H.261) to 1450 MB in each second on one core. The H.264 parser reads 400 MB in each second.

The headers of AV1 have many elements. The benchmark reads the headers of 60 000 temporal units in each second, and writes those of 140 000. For H.264, it reads the headers of 230 000 pictures in each second, and writes those of 340 000. For HEVC, it reads 48 000 and writes 76 000. For VVC, it reads 51 000 and writes 115 000. For MPEG-2, it reads 170 000 and writes 300 000. For VP9, it reads 860 000 frames and writes 3 000 000.

The MP4 muxer needs 2 microseconds for each TTML paragraph in a file without fragments, and 18 microseconds for each fragment with a TTML document.

A full HD picture with two lines of subtitle images for a filter graph needs 0.5 milliseconds. The command makes a new picture only when the subtitle changes.

The decoders for subtitle images need 10 to 60 microseconds for each subtitle. The encoders need 15 to 70 microseconds. The encoder for DVD subtitles counts the pixels of each color, and this is the largest part of its time.

The demuxer for TTML reads and divides 9 MB of text in each second. The time for each subtitle does not depend on the size of the file. The decoders for TTML, USF, EBU STL and TextST need 6 to 71 microseconds for each subtitle.

The decoder for line 21 captions reads 17 MB in each second. The decoder for digital captions reads 3 MB in each second, and the decoder for teletext reads 70 MB. One second of video has only 1200 bytes of captions. The filter `readeia608` examines the usual 30 lines of a picture in 1 ms.

## Protocols

A protocol opens the addresses that start with its name, such as `tcp://host:port`. It gives an `avformat.Resource`, which reads and writes bytes. To add a protocol, call `avformat.RegisterProtocol` in an `init` function.

An `avformat.Access` tells how to open an address:

- `Direction` selects the input, the output, or the two together.
- `Context` stops all operations. When the context ends, an operation that waits for data returns immediately.
- `Options` has the options of all protocols. The options after the question mark in an address have priority.
- `Allowed` and `Blocked` limit the protocols. A file from the network can contain the addresses of other files. Thus it must not open the files of the computer.

A resource can also implement these interfaces:

| Interface | Effect |
|---|---|
| `PacketResource` | The writer fills one packet of the network, and then sends it |
| `ShortSeeker` | The reader reads and discards data for a short distance, because a new request takes more time |
| `TimeSeeker` | The server goes to a time, and then continues to send the stream |
| `TypedResource` | The content type from the server helps to find the format |
| `LocatedResource` | The server gives a different address for the file. The addresses in the file start from it |
| `TaggedResource` | The metadata of a station, such as the title of the song, goes to the metadata of the input |

A protocol can use a different protocol as its transport. For example, `tls` calls `network.Dial` with a `tcp` address or an `httpproxy` address. All connections use the type `network.Stream`, which adds the context and the time limits to a `net.Conn`.

The protocol `http` has these parts:

- `session` sends a request. It follows redirects, gives the password, keeps the cookies, and tries again after an error.
- `download` reads a file. It uses ranges for seek operations, and continues at the same position after the connection stops.
- `upload` and `server` send data whose size is not known before its end.

It uses `net/http` only to read the messages, because FFmpeg keeps one connection and controls when to use it again. The type `Poster` sends the requests of other protocols.

A demuxer that opens many files from one server puts a `http.Shared` in the field `Shared` of its `Access`. The files then use the same cookies, and each complete file gives its connection to the next file.

The demuxer `hls` has these parts:

- `playlist` reads the text of a playlist. It does not open files, and thus a test or a fuzzer can call it directly.
- `loader` opens the files. The package `internal/fetch` makes sure that a playlist from the network cannot read the files of the computer.
- `source` joins the segments of one playlist into one stream of bytes. It adds the header segments, removes the ID3 tags, and asks for the next segment before the program needs it.
- `stream` gives these bytes to the demuxer of the segments. It reads the playlist of a live stream again until the server ends the stream.
- `demux` reads the playlists that the program selected, and gives the packets in the order of their times.
- `lowlatency` reads the parts of a segment before the segment is complete. It asks the server for the next part early, and the server answers when the part is ready.
- `encryption` decrypts the samples of the method SAMPLE-AES. The package `avformat/crypto` decrypts full segments.

One processor core reads more than 400 MB of segments in each second from a local web server.

The muxer `hls` divides a stream into segments. It has these parts:

- `mux` has the options, and gives each packet to the variant that contains its stream.
- `muxvariants` reads the option `var_stream_map`, which divides the streams into variants. `muxnames` makes the names of their files.
- `muxsegment` finds the start of each segment. It gives the packets to a different muxer, which writes to memory. `Output.Nested` makes this muxer. When a segment is complete, one operation writes it.
- `muxkeys` encrypts the segments.
- `muxplaylist` writes the playlists, deletes the old segments, and reads the playlist from the last run.
- `muxparts` divides the segments into parts for a low delay. `muxserver` is the web server for the players.

Low-latency HLS needs a web server that keeps a request until the next part is ready. Usual web servers do not do this. Thus the muxer has a small web server, which sends only the files of the stream:

```
ffmpeg -re -i in.mp4 -c copy -f hls -hls_time 2 -hls_part_time 0.25 -hls_segment_type fmp4 \
    -hls_flags delete_segments+independent_segments -hls_server :8080 out/live.m3u8
```

| Option | Function |
| --- | --- |
| `hls_part_time` | The duration of a part. The muxer adjusts it to a full number of frames. Without this option, the muxer writes no parts |
| `hls_server` | The address of the web server, such as `:8080` or `127.0.0.1:8080`. Without this option, you can send the files to a different web server. Then the players ask for the playlist again after a fixed time |
| `hls_server_cert`, `hls_server_key` | The files with the certificate and its key for HTTPS. Apple devices need HTTPS for a low delay |

With these options, the player hls.js 1.7.5 in Chromium shows the stream with a delay of 1.0 second. The recommended smallest delay is 3 parts. At the end of the stream, the server waits until the players have the last part, for a maximum of 3 segments.

The demuxer `dash` has these parts:

- `presentation` reads the text of a manifest. It does not open files.
- `track` calculates the number, the time and the address of each segment of one representation.
- `component` waits for a segment, downloads it, and gives it to a new demuxer together with the header.
- `demux` selects the representation with the lowest time. For a live stream, it reads the manifest again when the program needs a segment that is not in the manifest.

One processor core reads more than 3000 MB of DASH segments in each second from a disk. It reads 20 MB of manifests in each second.

The muxer `dash` also divides a stream into segments, but each stream has its own files. It has these parts:

- `mux` has the options. When a video stream has a key frame, it completes the segments of the audio streams too.
- `muxgroups` reads the option `adaptation_sets`. An adaptation set contains the streams from which a player can select one.
- `muxsegment` writes the segments of one stream. In the streaming mode, it sends each fragment immediately.
- `muxmanifest` writes the manifest. `muxplaylist` writes the playlists for HLS players.
- `template` makes the names of the files from the templates of the manifest.

One processor core writes approximately 1000 MB of DASH segments in each second.

The package `internal/publish` writes and deletes the files, on the disk or on a web server. The package `internal/m3u8` writes the text of the playlists. The two muxers use both packages.

One processor core writes approximately 700 MB of segments in each second, or 350 MB with encryption.

The muxers `segment`, `tee`, `fifo`, `hds` and `smoothstreaming` contain a different muxer. These functions are for all of them:

- `Output.Mirror` makes an inner output with the same streams, and `Output.OpenNested` opens its file. `Forward` sends a packet to it.
- `CheckNested` lets the inner muxer select the bitstream filters.
- `publish.Fragmenter` has the options, the times and the deletion of the fragments for `hds` and `smoothstreaming`.

The muxer `fifo` has its own goroutine, which gets the packets from a channel. If an operation is not successful, it opens the output again and continues with the same packet.

The muxer `smoothstreaming` gives the MP4 muxer a virtual file. This muxer goes back to write the times of new fragments into old fragments. The virtual file puts these bytes into the correct files.

The protocols for RTMP give the reader an FLV file, and they accept an FLV file from the writer. The package `avformat/rtmp` has these parts:

- `message` divides messages into chunks, and joins the chunks of the other program.
- `handshake` starts a connection. `crypt` adds the encryption of RTMPE, and `tunnel` sends the data as HTTP requests for RTMPT.
- `session` does what the messages tell. The files `client` and `server` have the commands of the two types of program, and `login` has the passwords.
- `player` makes the FLV file from the messages, and `publisher` makes the messages from the FLV file. When the program publishes, a goroutine also reads the messages of the server. Thus the program finds immediately that the server ended the stream.

At the end of a stream, the program sends the commands that end the stream. It then closes its direction of the connection, and waits up to 1 second for the other program. Thus the server receives all data.

A message of 50 000 bytes takes approximately 0.04 ms in the two directions together, with chunks of 128 bytes.

The package `avformat/rtp` divides media packets into RTP packets, and joins them again. It has these parts:

- `mux` writes the RTP packets of one stream, and a report about each 5 seconds. The files whose names start with `pack` have one type for each group of codecs. `payloads` has the numbers of the formats.
- `receive` puts the packets in the correct order, and gives them to the type for their format. These types are in the files whose names start with `unpack`. `assembly` joins the parts of a frame.
- `receiveclock` calculates the times of the media packets. It also writes the reports for the sender: how many packets are missing, and if the decoder needs a key frame.
- `describe` writes the text that a receiver needs to understand the stream (SDP). `srtp` encrypts and decrypts packets.

One processor core sends or receives more than 2000 MB of H.264 in RTP packets in each second, without the time of the network.

The package `avformat/rtsp` has these parts:

- `message` reads and writes the messages. `sdp` reads the text of a session. They do not open connections, and thus a fuzzer can call them directly.
- `control` is the connection for the commands. A goroutine reads the messages, because media packets can be between them. A timer sends a command before the server stops an idle session.
- `client` has the commands that the demuxer and the muxer have in common. It selects a transport. `tunnel` sends the commands and the media as HTTP requests, for networks that permit only HTTP.
- `session` receives the packets of all streams, and gives each packet to the receiver of its stream. The demuxers `rtsp`, `sdp`, `rtp` and `sap` use it.
- `play` is the demuxer `rtsp`. If no packet arrives over UDP, it starts again with TCP. `listen` lets one client send a stream to this program.
- `mux` publishes a stream on a server. `sap` and `sapmux` find and announce streams.

The package `avformat/webrtc` has these parts:

- `description` makes the text that describes the streams of this program (the offer of SDP), and reads the answer of the server.
- `stun` reads and writes the messages that find a route between two computers.
- `link` is the connection. One UDP socket transports the messages of STUN, the handshake of DTLS and the encrypted media packets. The handshake makes the keys for the media.
- `webrtc` sends the offer to the server with HTTP, and deletes the session at the end. The muxer and the demuxer have it in common.
- `whip` is the muxer from FFmpeg. It sends a packet again if the server asks for it.
- `whep` is the demuxer. It gives the decrypted packets to the package `avformat/rtsp`, which puts them in order and asks for missing packets.

The muxer accepts H.264 without B-frames, and Opus with 48000 Hz and 2 channels. The demuxer receives H.264, H.265, VP8, VP9, AV1, Opus, G.722 and G.711. The first packet of each stream selects the format, because some servers put a different format in the answer. The decryption of a packet takes approximately 1.2 µs, which is sufficient for more than 5 Gbit/s.

This command publishes a stream, and the next command plays it:

```
ffmpeg -re -i in.mkv -c copy -f whip http://localhost:8889/live/whip
ffmpeg -i whep://localhost:8889/live/whep -c copy out.mkv
```

An address with `wheps://` uses HTTPS. For an address with `http://` or `https://`, use the option `-f whep`. The option `authorization` has the password (the bearer token) of the server.

The package `avformat/moq` is a new program from the current drafts of the IETF, because these specifications are not complete: draft 23 of the transport (MOQT), draft 02 of the catalog (MSF) and draft 05 of the media format (LOC). The two sides must have the same version. The packages quic-go and webtransport-go give the connection. The package has these parts:

- `wire`, `message` and `object` have the numbers, the control messages and the media streams.
- `connection` opens a connection with QUIC or with WebTransport. `session` exchanges the first messages, and starts a goroutine for each stream.
- `receive` puts the frames in the correct order. Each group of pictures arrives in its own stream, thus a lost packet delays only one group. The option `max_delay` is the longest wait for a missing frame.
- `catalog` is the list of the tracks as JSON. `format` changes the media packets into the form of LOC and back.
- `demux` is the demuxer, and `mux` is the muxer.

These commands publish a stream and play it:

```
ffmpeg -re -i in.mkv -c copy -f moq moqt://localhost:4443/live
ffmpeg -i moqt://localhost:4443/live -c copy out.mkv
```

The part after `#` in the address selects a different catalog, such as `moqt://localhost/live#msf:customer-room--catalog`. The options have these functions:

| Option | Function |
|---|---|
| `transport` | `quic` (usual), or `webtransport` for servers that support only web browsers |
| `listen` | The program is the server, and waits for one client. It needs `cert_file` and `key_file` |
| `authorization` | The token for the server, such as `Bearer 1234`. A user and a password in the address also make a token |
| `flow` | For the muxer: `publish` sends the tracks to the server (usual). `announce` tells the server which tracks exist, and the server asks for them |
| `mapping` | For the muxer: `group` sends all frames from a key frame to the next one in one stream (usual). `frame` sends each frame in its own stream |
| `live` | For the muxer: tells the players if the stream is live |
| `timeout` | The longest time without data from the other side, in microseconds |

The server MediaMTX needs `mapping=frame`, because it reads only one frame from each stream. The package supports H.264, H.265, AV1, VP8, VP9, AAC, Opus, FLAC, Vorbis, MP3, AC-3, E-AC-3, G.711 and PCM. It does not support tracks with fragmented MP4 (CMSF), and it does not send older frames to a player that starts late. Such a player starts with the next group. A session on one computer transports approximately 600 MB in each second.

The package `avformat/srt` is a new program from the specification of SRT, because FFmpeg uses the library libsrt. It has these parts:

- `packet` has the headers and the numbers of the packets. `greeting` has the messages before the connection is open. `keys` has the encryption.
- `handshake` starts a connection in the modes `caller`, `listener` and `rendezvous`.
- `sender` keeps the packets until the receiver has them. `congestion` controls its speed: a constant limit for live streams, and a search for the best speed for files.
- `receiver` puts the packets in the correct order, and gives each packet to the reader at its time. The delay is the option `latency`.
- `connection` has one goroutine that receives packets, and one goroutine for the work that depends on the time.

One connection on one computer transports more than 60 MB in each second. The usual limit of SRT is 125 MB in each second (`maxbw`).

The package `avformat/rist` is a new program from the specifications VSF TR-06-1 (simple profile) and VSF TR-06-2 (main profile), because FFmpeg uses the library librist. It has these parts:

- `packet` has the packets of RTP and the messages of RTCP.
- `tunnel` puts these packets in UDP packets. Each profile has its own type. The type for the main profile also encrypts the packets.
- `sender` keeps the packets for the time in which a receiver can ask for them, and limits the speed (option `bandwidth`).
- `receiver` puts the packets in the correct order, asks for missing packets, and gives each packet to the reader at its time (option `buffer`).
- `link` has the parts that are the same for an input and an output: the other programs, the regular reports, and the time of a round trip.

An address with `@` waits for a different program (`rist://@:5000`). An address without it connects to a different program (`rist://host:5000`). One connection on one computer transports more than 100 MB in each second.

The first interrupt (Ctrl-C) ends the context of the inputs. The command then writes the end of the output files and closes the connections. The second interrupt stops the program immediately.

The protocol `udp` receives packets in a separate goroutine and keeps them in a queue. Thus the operating system does not lose packets while the program decodes. A packet of 1316 bytes takes approximately 13 µs through the queue and 4 µs without it (`fifo_size=0`), which is sufficient for more than 700 Mbit/s.

## Parts that are not from FFmpeg

FFmpeg has no demuxer `whep`, which plays a WebRTC stream from a server. It also has no support for low-latency HLS and for Media over QUIC.

FFmpeg does not have the decoders in this table, or it needs a separate library for them. The port has the code of VLC, and for `hdmv_text_subtitle` also code of libbluray. For Kate, it also has code of libkate. The parity report does not count them.

| Decoder | Data | Input |
| --- | --- | --- |
| `cea708` | Digital captions (CEA-708). The option `service` selects one of 63 services. | The captions in the pictures, as for `cc_dec`. Select it with `-c:s cea708` before the input. |
| `teletext` | Teletext subtitles. The options `page` and `language` select the page. | MPEG transport streams |
| `scte_27` | Subtitle images of cable television | MPEG transport streams with an American registration (`GA94`, `SCTE` or `CUEI`) |
| `scte_18` | Emergency alerts that a receiver must show | MPEG transport streams |
| `cvd_subtitle`, `svcd_subtitle` | Subtitle images of Video CD | No demuxer gives these streams yet |
| `ebu_stl` | Subtitles of European television | EBU STL files (`.stl`) |
| `ttml` | Timed Text Markup Language, also with the names DFXP, IMSC and iTT | TTML files (`.ttml`, `.dfxp`, `.itt`) and MP4 files |
| `usf` | Universal Subtitle Format | USF files (`.usf`) and Matroska files |
| `kate` | Text subtitles, lyrics and karaoke of Ogg files | Ogg and Matroska files |
| `hdmv_text_subtitle` | Text subtitles of Blu-ray discs (TextST) | MPEG transport streams (`.m2ts`) and Matroska files |

The decoders give the same subtitles as VLC, with these differences:

- The digital captions use the anchor points of the windows as the standard specifies. VLC does not use all of them.
- If a program writes a line word by word, the decoder waits for the full line. Use the option `real_time` to get each word.
- The commands for a delay and for a reset operate as the standard specifies.
- The teletext decoder corrects errors of one bit, and it keeps the colors and the position at the top of the screen.
- The images of a CVD keep their width. VLC makes them narrower.
- The decoder ignores alerts with compressed text.
- A subtitle of an EBU STL file can have more than one block. The port joins them, and it puts subtitles from the upper half of the screen at the top.
- The TTML code also reads times in ticks, the frame rate of the document, and documents with the namespaces of 2004 and 2006.
- The TTML and USF decoders do not show images. The TTML decoder does not show the colors behind the text.
- The USF decoder keeps the italic, bold, underlined and colored parts of a text. The first two digits of a color with 8 digits are the transparency.
- The Kate decoder uses the style, the region and the markup of a text. It does not show images, and it does not move the text during an event. VLC also needs the library libtiger for these effects.
- The TextST decoder also reads the styles of the disc. It uses the transparency of the colors as libbluray does, which is the opposite of VLC.

The Ogg demuxer also reads OggSpots, which contains a picture for each part of an audio stream. VLC has a decoder for this format. The port gives the PNG or JPEG pictures as a usual video stream. It thus needs a decoder for these pictures only to change them, and not to copy them.

### Dolby Vision colors

FFmpeg needs the library libplacebo and a graphics card to show the correct colors of Dolby Vision. The filter `dolbyvision` is a port of this conversion, and it uses the processor. Its output is HDR10 video: the primaries of BT.2020, the PQ transfer function and the limited range. The profile 5 needs the filter, because its video has green and purple colors without it.

```
ffmpeg -i in.mp4 -vf dolbyvision,format=yuv420p10 out.yuv
```

To get SDR video, put `scale=out_transfer=bt709:out_primaries=bt709` after the filter.

Discs of the profile 7 can have a second video with corrections (the enhancement layer). If its corrections are not zero, its name is FEL. The option `enhancement` adds an input for this video. It must have the size of the base video or the half of it. `dovi_split` gets it from the file:

```
ffmpeg -i in.mkv -c copy -bsf:v dovi_split=mode=el el.mkv
ffmpeg -i in.mkv -i el.mkv -filter_complex "[0:v][1:v]dolbyvision=enhancement=1,format=yuv420p10" out.yuv
```

libplacebo also adds this layer (function `sh_dovi_compose_nlq`), but the filter `libplacebo` of FFmpeg 9.1 does not give the layer to it.

These are the properties of the filter:

- If a picture has no metadata, the filter uses the metadata of the picture before it. If the video has no metadata at all, the filter gives an error.
- If a picture of the enhancement layer has a time that is different by more than 2 ms, the filter does not use it.
- The filter does not use the data for displays with less brightness (the levels 1, 2 and 8), and it does not add noise to hide steps of the brightness (dithering).
- FFmpeg gives a picture that has no description of its colors incorrect offsets, which are 4 times too large. The filter corrects them. libplacebo does not.

The test compares the filter with libplacebo for 6 small pictures. The largest difference is 23 of 65535, which is less than half a step of 10-bit video. The software driver for the graphics card causes this difference: a calculation with 64-bit numbers agrees with the port. `avfilter/picture/testdata/dolbyvision.c` is the program that made the pictures with libplacebo. FFmpeg 9.1 cannot decode AV1 without other libraries, thus the test for AV1 compares the metadata only with the data that the test wrote.

This table shows the time for one picture with 1920x1080 pixels, in milliseconds, on an Intel Xeon with AVX-512.

| Metadata | 1 core | 4 cores |
| --- | ---: | ---: |
| Profile 5, with regressions for two components | 103 | 33 |
| Profile 8, with polynomials | 95 | 26 |
| Profile 7, with an enhancement layer of half the size | 221 | 58 |

The vector version of the regression makes the profile 5 1.9 times faster on one core. Tables with linear interpolation replace the power functions of the PQ curve.

### Music

The demuxers `midi` and `mus` and the decoder `midi` are ports of VLC. The synthesizer is a port of FluidSynth 2.6.4, which VLC uses. FFmpeg can also play some of these files, but only with separate libraries.

| Demuxer | Files |
| --- | --- |
| `midi` | Standard MIDI files of the types 0 and 1 (`.mid`, `.midi`, `.kar`), also in a RIFF file (`.rmi`) |
| `mus` | The music of Doom and of other games with the DMX sound library (`.mus`) |

A MIDI file has no sounds, only notes. The sounds come from a SoundFont file of version 2 (`.sf2`) or of version 3 with Vorbis compression (`.sf3`). Without the option `soundfont`, the decoder searches the directories `sounds` and `soundfonts` in `$XDG_DATA_HOME` (or `~/.local/share`), `/usr/local/share` and `/usr/share`, and their subdirectories `sf2` and `sf3`. It uses the first correct file. Put the options before the input:

| Option | Function | Default |
| --- | --- | --- |
| `soundfont` | The name of the SoundFont file | The first file in the usual directories |
| `synth_gain` | The volume, from 0 to 10 | 0.5 |
| `synth_polyphony` | The maximum number of voices, from 1 to 65535 | 256 |
| `synth_sample_rate` | The sample rate, from 22050 to 96000 | 44100 |
| `synth_chorus` | Chorus, 0 or 1 | 1 |
| `synth_reverb` | Reverberation, 0 or 1 | 1 |

VLC has the same options with hyphens, such as `synth-gain`. The music stops at the time of the last message, as in VLC.

The samples are equal to those of FluidSynth if the C compiler does not change the sequence of the calculations (the option `-ffast-math` does this). A test with 875 random groups of messages, with 475 random SoundFont files and one real file, found no difference. These are the other differences:

- If all voices play and a new note stops one of them, FluidSynth can lose voices for the remaining time. The port uses them again. Thus the sound can be different after there were more voices than `synth_polyphony` permits.
- The samples of a SoundFont file of version 3 can have a difference of the last bit, because the Vorbis decoder rounds as FFmpeg does.
- After a seek, the demuxers send the messages again that select the instruments and the controllers. VLC does not do this, and it cannot seek in a MUS file.
- The metadata has the title and the copyright of a MIDI file.

The synthesizer has vector code for the function that adds a voice to the outputs. This table shows the time in seconds for 34 seconds of music with up to 256 voices.

| Work | FluidSynth | Port |
| --- | ---: | ---: |
| No effects | 3.77 | 3.21 |
| Reverberation and chorus | 4.07 | 3.37 |

### Commodore 64 music

The demuxer `sid` plays files with the music of the Commodore 64 (`.sid`, `.psid`, `.rsid`), of the versions 1 to 5. Such a file contains a program for the processor of the computer. The demuxer thus has an emulation of the full computer, and its packets contain the samples of the sound chip. The stream has one channel, or two channels if the music uses more than one sound chip.

The package `gpl/sid` is a port of parts of libsidplayfp 3.2.0 and libresidfp 1.1.0. This library is the successor of libsidplay2, which VLC uses. The code has the GPL, thus only the command `gpl/cmd/ffmpeg` has the demuxer. A program gets it when it imports `github.com/avsuite-go/ffmpeg/gpl/sid`. FFmpeg can read these files only with the separate library libgme. Put the options before the input:

| Option | Function | Default |
| --- | --- | --- |
| `track_index` | The number of the song, from 1. The value 0 selects the usual song of the file | 0 |
| `song_duration` | The duration. The value 0 plays without an end | The duration in the file, or 210 seconds |
| `sample_rate` | The sample rate, from 8000 to 192000 | 48000 |
| `video_standard` | The type of the computer: `auto`, `pal` or `ntsc` | `auto`, which uses the data in the file |
| `sid_model` | The version of the sound chip: `auto`, `6581` or `8580` | `auto`, which uses the data in the file |
| `kernal_rom`, `basic_rom`, `character_rom` | The names of files with the ROM contents of the computer | None |

Only version 5 of the file has durations. Other files do not tell when the music stops.

The ROM contents have a copyright, thus the port does not include them. Most music does not use them. Music in the language BASIC needs `kernal_rom` and `basic_rom`.

The samples are equal to those of libsidplayfp in a test with approximately 400 random programs. For this test, the library used the noise of the port, because it adds different noise to its output each time. The port uses the same noise each time, thus the output is always the same. These are the other differences:

- The port always starts a program at the same time after the start of the computer. The library selects this time at random.
- The port has the interface chip MOS8521 and the video chips MOS6569 and MOS6567R8. It does not have the older versions of these chips.
- The port does not read Compute! Sidplayer files (`.mus`) and does not have the FM sound chip YM3526.
- If an instruction stops the processor, the stream ends with a warning.
- A seek to an earlier time starts the music again and calculates all samples before the new time.

The function that changes the sample rate has vector code, because it uses much of the time. This table shows the time in seconds for 30 seconds of music with one sound chip.

| Sound chip | libsidplayfp | Port |
| --- | ---: | ---: |
| MOS6581 | 4.2 | 4.6 |
| CSG8580 | 3.5 | 3.9 |

### Dolby AC-4

AC-4 is a sound format of streaming services and of digital television (ATSC 3.0). FFmpeg reads and writes the files, but it cannot decode them. The package `gpl3/ac4` started as a port of the decoder in librempeg, which has version 3 of the GPL. The port has new code for most tools, because the original decoder has only parts of them. This code agrees with the standard ETSI TS 103 190, parts 1 and 2.

The code is in its own module, because the package `sox/dolby` permits only version 2 of the GPL. Do not put the two in one program. The command `gpl3/cmd/ffmpeg` has the decoder. A program gets it when it imports `github.com/avsuite-go/ffmpeg/gpl3/ac4`.

| Part | Support |
| --- | --- |
| Channels | Mono, stereo, 3.0, 5.0, 5.1, 7.0, 7.1, 7.0.4, 7.1.4, 9.0.4, 9.1.4 and 22.2. The layout contains only the channels that have sound, thus a stream can also have 5.1.4 |
| Frame rates | All rates, also streams with 2 or 4 codec frames in a frame, or with a codec frame in 2 or 4 frames |
| Tools | Spectral lines, stereo and multichannel matrices, noise fill, companding (dynamic range), A-SPX (high frequencies), A-CPL and A-JCC (channel coupling), S-CPL (sums and differences) |
| Presentations | The option `presentation` selects one, from 0. The decoder uses its first group of channels |

The decoder gives an error for a stream with sound objects, and for a stream with the speech frontend (SSF). It ignores the metadata for loudness, dynamic range and clear dialogue, the extension for sample rates of 96000 and 192000 Hz, and all other groups of the presentation.

The sample rate of the output is the rate of the codec, which is a function of the frame rate. For example, the rate is 51200 Hz for 25 frames in a second, and 46080 Hz for 24 or 30 frames in a second. Use `-ar 48000` to change it.

The text of the standard has mistakes, or is not clear, in these places. The decoder does what gives correct levels with 8 test files from Dolby:

| Place | Decoder |
| --- | --- |
| Preparation of the low frequencies for A-SPX (`aspx_preflat`) | It multiplies by the gain and does not divide. With a division, the spectrum has a larger slope, and three times as many gains are more than their limit |
| Energy of the copied high frequencies | It is the mean for one slot of the filter bank, as for the noise and the tones, and not for one A-SPX time slot |
| Pairs of the channels in A-SPX for modes with channels on top | The pairs are the two surround channels, and the two channels on top |

The tests cannot contain the files from Dolby. They make streams with one spectral line and compare the level and the frequency with the formulas of the standard. The tests of the tools use noise. For the files from Dolby, the decoder reads the full data of each of the 6880 frames. Without companding, the usual sound of a channel is equal to that of the original decoder, with a signal-to-noise ratio of more than 60 dB.

The filter bank uses most of the time, and its functions have vector code. This table shows the time in seconds for files of 32 seconds. The C program is a build without assembly. It does not have the channel coupling, thus it makes only a part of the sound of the second file.

| File | librempeg | Port |
| --- | ---: | ---: |
| Stereo | 0.84 | 0.24 |
| 5.1 | 2.82 | 0.45 |
| 5.1.4 | - | 0.87 |

### Text on pictures

The filter `drawtext` does its work in these steps:

1. `visualOrder` puts the text in the order in which the eye sees the letters, for scripts from right to left. It also connects the Arabic letters.
2. `expand` calculates the parts such as `%{pts}` for each frame.
3. `newLayout` divides the text into lines, and finds the glyphs of each line and their positions. The filter keeps the layout until the text or the size changes.
4. `glyphCache` keeps the outline of each glyph. It draws a picture of a glyph only for the positions in a pixel that are necessary. There are 16 positions.
5. `draw.Drawer.BlendMask` mixes the pictures of the glyphs with the frame.

The output is equal to that of FFmpeg with FreeType 2.14.3, HarfBuzz 12.3.2 and FriBidi 1.0.16. The comparison used 6000 random sets of options with 117 fonts. These parts are different:

- If there is no option `fontfile`, the filter finds the font with the name in the option `font`. The default is `Sans`. FFmpeg does this only if it has the library Fontconfig, and the two programs can find different fonts. The option `font` accepts only a name, and not a pattern of Fontconfig.
- If `fontfile` names a file that the filter cannot read, the filter gives an error. FFmpeg with Fontconfig uses a different font.
- After the command `text`, the filter puts the new text in the visual order. FFmpeg does not. After the command `reinit`, FFmpeg does it two times.
- If the filter has the option `textfile`, the command `text` gives an error.
- If a command has an incorrect value, the filter continues with the old value. FFmpeg can stop.
- The third argument `24HH` of `%{pts}` operates as the manual of FFmpeg tells. In FFmpeg 9.1, it gives an error.
- With `tabsize=0`, a tab has the width of a space character. FFmpeg stops with a fault.
- The option `reload` has no effect without `textfile`. FFmpeg gives an error.
- These values of `ft_load_flags` have no effect: `vertical_layout`, `crop_bitmap`, `pedantic`, `ignore_global_advance_width`, `ignore_transform` and `linear_design`.

As in FFmpeg, a tab after a letter that is not in ASCII can become a space, because the filter compares a number of characters with a number of bytes.

### Subtitles on pictures

The filter `subtitles` reads the subtitles of a media file. The filter `ass` reads a script in the format SSA or ASS, and does not need a decoder. The two filters have the same type `renderer`, and only the source of the script is different. They do their work in these steps:

1. `ass.Parse` reads a script. For the filter `subtitles`, the decoder changes each subtitle to an event of a script, and `Track.AddEvent` adds it.
2. `subtitle.Engine` selects a font for each part of the text. The fonts in the attachments of the file, in the option `fontsdir` and in the script have priority before the fonts of the computer.
3. `ass.Renderer` calculates the pictures of the subtitles for the time of a frame.
4. `draw.Drawer.BlendMask` mixes the pictures with the frame.

The output is equal to that of FFmpeg with libass 0.17.5. The comparison used 2000 random scripts with random sizes, pixel formats and options. It also used approximately 10,000 scripts with fonts for Latin, Arabic, Hebrew, Hindi, Thai, Chinese and Japanese text. These parts are different:

- If the fonts above do not have the correct name, the filters use a font of the computer. libass asks Fontconfig, DirectWrite or Core Text for this font, and the result can be different.
- If the decoder cannot read the last packet of the subtitles, the filter `subtitles` ignores the packet. FFmpeg stops.
- If the command `script` has an incorrect value, the filter `ass` continues with the old script. FFmpeg can stop.
- A style with the font size 0 has no visible text.

For one frame of 1920x1080 pixels on one core, `subtitles` with three lines of usual text needs 1.7 ms, and FFmpeg needs 2.4 ms. The filter `ass` with a large blurred text, a rotation and a shape needs 5.3 ms, and FFmpeg needs 8.2 ms. libass was a build without assembly code.

### The Lagarith encoder

Lagarith is a lossless codec for AVI files on Windows. FFmpeg has only a decoder. The package `gpl/lagarith` has the code of the original encoder, version 1.3.27. The codec has the GPL, thus the command `ffmpeg` of this repository does not have the encoder. A program gets it when it imports `github.com/avsuite-go/ffmpeg/gpl/lagarith`.

The encoder accepts the pixel formats `gbrp`, `gbrap`, `yuv420p` and `yuv422p`. For the two YUV formats, the width must be a multiple of 4. For `yuv420p`, the height must be a multiple of 2. These are the limits of the original codec.

The packets have the same bytes as those of the original encoder with one thread, with these differences:

- The original encoder can store a plane without range coding, if this makes it some bytes smaller. FFmpeg cannot decode such a plane. The port always uses range coding.
- If a plane has only differences of 128 or more, the port changes the frequencies such that their sum is a power of two. FFmpeg refuses the other sums, and the original encoder possibly does not stop.
- The port does not make an empty packet for a picture that is equal to the one before.

The encoder and the decoder process the planes of a picture at the same time. This table shows the time in milliseconds for 40 pictures of 1920x1080 with noise, on a computer with 4 cores.

| Work | C, 1 thread | C, 4 threads | Port, 1 thread | Port, 4 threads |
| --- | ---: | ---: | ---: | ---: |
| Decode `yuv420p` | 1792 | 591 | 2690 | 1648 |
| Decode `gbrp` | 3779 | 1211 | 5286 | 2124 |
| Encode `yuv420p` | 722 | - | 1423 | 965 |
| Encode `gbrp` | 1708 | - | 3272 | 1325 |

## Differences from FFmpeg

These parts give an error:

- Options for components that are not in the port yet.
- The conversion of images to text, which FFmpeg also does not have.
- The types of devices, except `cuda` in the module `gpu/nvidia`, `vulkan` in the module `gpu/vulkan`, and `webcodecs` in the module `gpu/browser`. The options and the filters for devices are ready. The type `webcodecs` is only in the port. Refer to [gpu/browser/DETAILS.md](gpu/browser/DETAILS.md).
- The hash functions MurmurHash3 and RIPEMD in the checksum muxers.
- The options `-stereo3d`, `-dump_attachment` and `-force_key_frames` of `ffmpeg`.
- The conversion of channels that have a custom order. The formats can read and write these channel layouts.
- Some tools of USAC (xHE-AAC): the codec for speech, the time warping, the enhanced spectral band replication, and the replication with a ratio that is not 2:1. The fixed-point decoder does not decode USAC. FFmpeg has the same limits.

- The functions of LAME that FFmpeg does not use: the change of the sample rate, the old method for a variable bit rate, mixed blocks, the free format, the checksums, the replay gain, and the tags of LAME. The MP3 muxer writes the tags.

- The protocol `udplite`, because the Go library does not support it.
- A TCP server for more than one client (`listen=2`).
- RTP packets with the formats of QuickTime (`X-QT`) and of Windows Media, and the transport RDT of RealNetworks servers.
- The flag `custom_io` of the demuxer `sdp`.

These parts have a different behaviour:

- The protocol `tls` uses the Go library for encryption, and always verifies the server as a default. The option `verify=0` disables this.
- At the end of an upload, the protocol `http` waits up to 5 seconds for the answer of the server, and reports an error status. FFmpeg does not examine the answer.
- If a web server does not give the size of a file, the end of the connection is the end of the file. FFmpeg also shows an error.
- The protocol `http` does not have the corrections for the servers AkamaiGHost and MediaGateway, which gave incorrect file sizes.
- If the other program ends an RTMP stream with a command, the port ends the input without an error. FFmpeg waits for the end of the connection, and then shows an error.
- An RTMP publisher finds an error of the server at the next write operation. FFmpeg examines the messages of the server after 10 packets.
- If a playlist has MP3 segments with ID3 tags, the demuxer `hls` uses the time of a tag from the first frame of its segment, and keeps the title. FFmpeg uses the time some frames too early, and discards the title.
- If a server divides the HLS segments into parts, the demuxer `hls` reads the parts and starts near the end of the stream. FFmpeg ignores the parts. The option `-low_latency 0` gives the function of FFmpeg.
- The demuxer `dash` uses the field `startNumber` of a `SegmentList` correctly. FFmpeg does not read the first segments of such a list.
- The demuxer `dash` waits for a segment of a live stream until the server has it. FFmpeg asks for it immediately, and goes to the next segment after an error.
- The demuxer `dash` calculates relative addresses (`BaseURL`) as a web browser does. FFmpeg puts a slash after an address that does not have one.
- If the program cannot read one representation of a manifest, the demuxer `dash` continues with the others. FFmpeg stops with an error.
- The muxer `hls` keeps the flags of `mpegts_flags` in the option `hls_segment_options`. FFmpeg uses them only before the first segment.
- For an encrypted single file, the muxer `hls` does not write the file with the extension `.tmp`, which FFmpeg does not delete.
- If a server rejects a file, the muxers `hls` and `dash` try it again one time, and then stop with an error. FFmpeg does this only for persistent connections. The option `ignore_io_errors` continues the stream.
- The protocol `rtmpt` always sends all data that waits in one request. Thus the option `rtmp_flush_interval` has no effect. At the end, it sends the last packets, which FFmpeg discards.
- The protocol `rtmpe` finds the key of the server also if the server puts it in the other half of the handshake.
- At the end of a live stream, the protocol `srt` waits until the receiver has all data. FFmpeg closes the connection immediately, and the receiver loses the last packets.
- After the other program closes an SRT connection, the input ends without an error. FFmpeg shows an error.
- For a file, the protocol `srt` does not calculate a lower speed from a packet that is lost before the receiver measured the speed. libsrt makes a guess, and the transfer can stay slow for seconds.
- If all packets at the end of a live stream are lost, the protocol `srt` sends the last packet again after a fifth of the latency or earlier. libsrt uses only the time of the round trip, which can be too late.
- The protocol `srt` has the option `localaddr` for the mode `rendezvous`. FFmpeg uses the address of the other computer for the local socket, and thus this mode operates only on one computer.
- The modes of libsrt for groups of connections and for packet filters are not available. FFmpeg does not have options for them.
- At the end of a stream, the protocol `rist` waits until the receivers have all data, and then sends the message BYE of RTCP. The input ends when it gets this message. FFmpeg loses the last packets, and its input never ends.
- An output with the protocol `rist` waits for a receiver before it sends data. If the address has a host, the longest wait is the option `session-timeout`. FFmpeg does not wait, and loses the start.
- The protocol `rist` sends all data slower than the option `bandwidth`. In FFmpeg, this option has an effect only on packets that it sends again.
- The option `secret` of the protocol `rist` without the option `encryption` gives an error. FFmpeg ignores it, and sends the data without encryption.
- The protocol `rist` does not have the login with a name (`username`), and does not change the delay automatically. If `buffer-min` and `buffer-max` are different, the delay is the mean value.
- The muxer `whip` describes the packets that it sends again. FFmpeg does not describe them, and Chrome rejects its description.
- If the server does not support a separate format for repeated packets, the muxer `whip` sends the same encrypted packet again.
- The muxer `whip` compares the certificate of the server with its description, and stops if they are different.
- At the end of a stream, the RTP muxers send the last sound packets, which FFmpeg discards.
- An RTP receiver asks for all missing packets, a maximum of 20 times in each second. FFmpeg asks for the first 17, a maximum of 5 times.
- The RTP receiver for VP9 uses RFC 9628. FFmpeg uses an old draft, and cannot receive VP9 from Chrome.
- An RTP receiver ignores packets that arrive two times. FFmpeg uses them, and the picture can be damaged.
- An RTP receiver knows MPEG audio and MPEG video also with a dynamic format number, and it sets the key frames of Theora, VP9 and VC-2.
- With `-rtsp_flags listen`, the demuxer `rtsp` does not need the option `listen_timeout`. FFmpeg stops with an error without it.
- After a seek operation, the demuxer `rtsp` discards the packets from the old position that are still in the network.
- The FLV muxer gives an error for PCM and ADPCM sound with more than two channels. FFmpeg stops with a failed assertion.
- With the options `no_metadata` and `add_keyframe_index` together, the FLV muxer writes no index. FFmpeg writes a damaged file.
- With the option `bitrate`, the protocol `udp` waits in the write operation. FFmpeg uses a separate thread and a queue.
- With `-re`, the command waits in the goroutine that also reads the other inputs. FFmpeg waits in the thread of the file.
- FFmpeg shows USF subtitles in a Matroska file as a stream without a known codec.
- FFmpeg shows Kate and OggSpots streams as streams without a known codec.
- FFmpeg shows the streams with SCTE 27 subtitles as streams without a known codec. It does not show emergency alerts.
- FFmpeg decodes teletext only with the library libzvbi. The text of the port has different markup.
- The command does not ask before it replaces a file. It stops, unless you use `-y`.
- The messages on the terminal are shorter.
- In a DVD subtitle that is damaged, FFmpeg can read old bytes after the end of the data. The port reads zeros.
- If the port has no encoder for the subtitles of a file format, such as SUP, `-c copy` copies them. FFmpeg needs `-c:s copy` or `-map`.
- In a UTF-16 subtitle file, FFmpeg removes a part of a character that is not ASCII if it comes directly after a line break. The port keeps the character.
- With `-stream_loop`, FFmpeg cannot go to the start of a text subtitle file, and stops with an error. The port reads the file again.
- The command does not show the chapters and the ID3 tags of a WAV file.
- FFmpeg writes incorrect colors of the display in the PNG chunk mDCV. The port writes the correct colors.
- FFmpeg writes some GIF animations incorrectly, and the port writes them correctly. This applies to these pictures: a picture after one with transparent pixels, a picture after one with a different palette, a picture in which only the last row has pixels at the left or right edge, and a palette that has one color two times. All other GIF files are the same.
- The command does not find the size of a PNG picture in an audio file, because the decoder for this format is not in the port yet. FLAC files contain the size. For MP3 files, copy only the audio (`-map 0:a`).
- For a picture file whose decoder is not in the port yet, the command does not find the size and the pixel format. You can copy such pictures (`-c copy`) to other files with the muxers `image2`, `image2pipe`, `gif` and `apng`. The muxers `ico` and `webp` need the size.
- H.264 streams with flexible macroblock order, which FFmpeg cannot decode, can have a different number of delayed frames (`has_b_frames`).
- The H.264 decoder does not add film grain to the pictures. It does not export the parameters of the grain, the quantizers (`-export_side_data venc_params`) or the motion vectors.
- The H.264 decoder ignores the messages for HDR10+ and HDR Vivid, and the messages about the use of energy.
- The H.264 decoder repairs damaged pictures as FFmpeg does with one thread (`-threads 1`). With more threads, FFmpeg and the port can give different samples, because the repair can use old vectors. The port gives the same samples each time for the same number of threads.
- If a damaged H.264 stream does not contain a part of a picture, and the decoder cannot repair it, the port uses black or gray samples. FFmpeg uses the samples that are in the memory.
- FFmpeg uses incorrect sizes when it repairs a damaged H.264 picture with more than 8 bits, or with the formats 4:2:2 and 4:4:4. The port repairs all formats correctly.
- If an H.264 slice is damaged, the assembly code and the C code of FFmpeg can give different samples, because coefficients stay in the memory. The port agrees with the assembly code or with the C code, but not always with the two. If a damaged slice overlaps the next one, FFmpeg filters some edges two times. The port filters them one time.
- If a damaged H.264 slice is too short, FFmpeg can read the bytes after it. The port reads zeros.
- If a VP5 or VP6 frame ends too early, the port shows the macroblock at the end without its coefficients. FFmpeg shows noise there. If there is no frame to repair the damage, FFmpeg also ignores the next frame, and the port does not.
- If a VP6 stream with an alpha channel has fields, FFmpeg puts the fields of the alpha channel in incorrect rows.
- If a VP3, VP4 or Theora frame has an error, the next frame uses the last correct frame. FFmpeg uses the memory of the damaged frame.
- If more than 8191 blocks end together in a VP3 or Theora frame, a counter of FFmpeg can overflow, and the picture has errors. The port does not have this problem.
- If a VP3, VP4, VP5, VP6, VP8 or Theora stream has coefficients that are too large for the format, the vector code of the port, the assembly code of FFmpeg and the C code of FFmpeg can give different samples.
- If a VP8 or VP7 packet ends too early, the missing part of the frame is green in the port. FFmpeg shows the contents of an older frame there.
- In some VP7 streams, a frame changes the brightness of the previous frame. FFmpeg can also change the previous frame after the user gets it. The port does not.
- If a VP9 stream has coefficients that are too large for the format, the assembly code and the C code of FFmpeg give different samples. The port agrees with the C code (`-cpuflags 0`).
- If a VP9 block uses a reference with a size that is not permitted, FFmpeg adds its coefficients to a subsequent block. The port removes them.
- The VP9 decoder does not export the quantizers (`-export_side_data venc_params`).
- The AV1 decoder agrees with dav1d 1.6.0. If a stream is damaged, the number of frames can be different, because dav1d removes different reference frames for different numbers of threads.
- FFmpeg can also decode AV1 with `libaom` or with the graphics processor. The port has only the decoder `libdav1d`.
- The HEVC decoder does not add film grain to the pictures, and does not export the messages for film grain, HDR10+ and HDR Vivid.
- The HEVC decoder ignores the layers above the base layer, such as a second view or an alpha layer. FFmpeg also decodes an alpha layer.
- For HEVC with 12 bits and a quantizer of 50 or 51, FFmpeg loses coefficients, because two tables are too short. The port uses the correct values.
- If an HEVC stream has blocks without a loss, the last filter of FFmpeg also changes some of their chroma samples in the formats 4:2:0 and 4:2:2. The port keeps the samples.
- FFmpeg ignores `high_precision_offsets_enabled_flag` of HEVC, which changes the brightness offsets for more than 8 bits. The port obeys it.
- These parts of the HEVC decoder agree with the specification, and not with FFmpeg: the direction of the differences between the samples of a residual, the largest number of a chroma quantizer offset, the filter between two slices with different flags, and streams that have tiles and also start the arithmetic decoding again at each row.
- As in FFmpeg, the HEVC decoder does not support the extended precision, the aligned bypass decoding and the tools for screen content.
- If an HEVC stream has coefficients that are too large, the assembly code and the C code of FFmpeg give different samples. The port agrees with the C code (`-cpuflags 0`).
- If an MPEG-1 or MPEG-2 stream has coefficients that are too large, the assembly code and the C code of FFmpeg give different samples. The port agrees with the C code (`-cpuflags 0`).
- If an MPEG-1 or MPEG-2 stream does not have all fields of a picture, or if a damaged vector points out of the picture, FFmpeg can show samples that are in the memory from an earlier picture. Its output can be different each time. The port uses zeros for samples that the stream does not give.
- The MPEG video encoders agree with the C code of FFmpeg (`-cpuflags 0`). The assembly code of FFmpeg rounds the transforms and the quantizers differently.
- With more than one slice, FFmpeg gives a different result each time for some options of the MPEG video encoders: `-last_pred`, `-quantizer_noise_shaping 2` with `-trellis` and B-pictures, and in some conditions `-mbd rd` with interlaced motion. The port always gives the result of one thread for these options.
- If an interlaced MPEG-2 picture has an odd number of macroblock rows, FFmpeg encodes the memory after the picture for the rows that are not visible. The port repeats the last rows.
- With `-flags +gray` and `-mbd rd`, FFmpeg compares colors that come from an older picture. The port does not have this defect, thus it can select different types.
- If a small MPEG-2 picture needs many filler bytes for a constant bit rate, FFmpeg stops with an error, because its memory for the packet is too small. The port writes the packet.
- FFmpeg uses incorrect memory for a part of the colors when it encodes motion JPEG or SpeedHQ with the format 4:4:4 and one of these options: `-flags +psnr`, `-mbd rd`, `-quantizer_noise_shaping`, or an option that skips pictures. This damages its pictures. The port encodes them correctly.
- With more than one slice and `-trellis` or `-flags +psnr`, the motion JPEG encoder of FFmpeg uses the quantizers of the previous picture for some slices. The port uses the correct quantizers.
- The encoders for motion JPEG, AMV and SpeedHQ ignore the option `-ps`. SpeedHQ gives an error for `-mpv_flags +qp_rd`. FFmpeg writes damaged streams with these options.
- If the size of a picture is not a multiple of the size of a color sample, the lossless JPEG encoder of FFmpeg reads the memory after the picture. The port repeats the last samples.
- The AMV encoder examines the height of the video when it opens. FFmpeg does this at the first frame.
- The MPEG video encoders have only the usual transforms. If `-dct` or `-idct` selects a different one, the command shows a warning and uses the usual one.
- If a frame of MPEG audio or AC-3 is too short for its contents, the decoder reads zeros. FFmpeg reads the bytes that are in the memory after the frame.
- FFmpeg does not calculate the windows for USAC frames of 768 samples, and thus its output has gaps. This program calculates them.
- If the samples are much too loud (for example 6 times the full scale), the AC-3 encoders limit some mantissas. FFmpeg writes numbers with too many bits, which damage the data before them.
- If the data of a DTS Express stream ends too early, FFmpeg reads some bits after the end. The port reads zeros.
- The `libjxl` decoder does not add dither. FFmpeg adds it if the file has loss, or if it has fewer than 8 bits in each sample. The difference is at most 1 in samples with 8 bits.
- For a JPEG XL file with a full ICC profile, the decoder compares the profile with the known color primaries and transfer functions. For a profile with a gamma of 2.2, the frames of the port have these values, and the frames of FFmpeg have only the profile.
- The decoders for Siren, MSN Siren, Dolby E, HCA, TAK and MPEG-4 ALS do not have the checks that FFmpeg does with the option `-err_detect`.
- If the data of a sound frame is damaged or ends too early, some decoders of FFmpeg use memory that has no defined contents, or the bytes of an earlier frame. The port uses zeros. This applies to the decoders for EVRC, ATRAC3, MISC4 and Interplay ACM, to channels that are not in a packet of Cook or ATRAC3+, and to RKA. For damaged files of Shorten and QDesign Music 2 the samples can also be different.
- If a Speex packet with stereo sound has more than one frame, FFmpeg writes the frames one above the other. The port writes each frame at its correct position.
- For an incorrect packet, the decoders for Bink Audio and OSQ of FFmpeg return an error and also a frame without defined contents. The port returns only the error.
- If a packet of A-pac has no full block, FFmpeg returns a frame without samples. The port returns no frame.
- The decoder for On2 AVC does not calculate the wavelet transform of three window types. FFmpeg calculates it, but does not use the result.
- The decoders for aptX give the sample format before the first frame. FFmpeg gives it with the first frame.
- For some sound with 2 channels, the encoders for MLP and TrueHD of FFmpeg write streams that are not lossless. A decoder then removes low bits that are not zero. This occurs if the difference of the channels has more zero bits than the channels, for example with loud square waves. The port keeps these bits.
- If the sound has fewer frames than the option `-max_interval` (16 frames, which is 13 ms at 48 kHz), the encoders for MLP and TrueHD of FFmpeg write a stream that no decoder can read. The port writes a correct stream.
- If the last TrueHD frame is not full, FFmpeg writes the number of absent samples in the frame and also in the container, such as Matroska. A decoder can then remove correct samples from the end. The port writes the number only in the frame.
- The encoders for MLP and TrueHD do not accept 0 for the option `-lpc_coeff_precision`. In FFmpeg, the result for this value is not defined.
- The decoders for TTA, WavPack, Monkey's Audio, MLP and TrueHD do not compare the checksums of the samples. FFmpeg shows a message if such a checksum is not correct, but it does not change the samples.
- If a WMA stream ends in the middle of a frame, FFmpeg reads some bits after the end. These bits come from an earlier frame. The decoder for WMA Lossless reads the same bits for the samples, but reads zeros for the headers. The other WMA decoders always read zeros.
- The decoder for WMA Lossless does not have the filter with linear prediction. FFmpeg does not have it too. The samples of a stream with this filter are not correct.
- The MP3 encoder makes the same files as LAME, if the C compiler does not change the order of floating-point operations. With `-ffast-math`, which LAME selects for some compilers, the C library makes files that are a little different.
- If the bit rate for AAC is too low for a frame and the option `-bt 0` is set, the encoder writes a larger frame. FFmpeg does not stop its search in this case.
- In an expression, a minus sign before `while`, `taylor` or `root` changes the sign of the result. FFmpeg ignores it.
- The functions of an expression use the package `math`. Thus the last bits of a sine can be different.
- The filter `volume` does not use the replay gain of a file.
- In the filters `loudnorm` and `dynaudnorm` (with the option `compress`), the last bit of some 64-bit samples can be different, because the C library does not round the power function and the error function in the same way. On ARM, this also occurs without the option `compress`, because the error function there uses fused operations.
- With 64-bit samples, the last bit of some values from the filters `asoftclip`, `afreqshift`, `dialoguenhance` and `virtualbass` can be different, because the C library rounds its functions differently.
- The filters `anlms`, `anlmf`, `arls`, `aap` and `anlmdn` add the values in the same order as the C code of FFmpeg. The x86 assembly code of FFmpeg uses a different order, and thus its last bits are different.
- The filters `adrc`, `afftdn`, `afftfilt`, `afir`, `apsyclip`, `arnndn`, `firequalizer`, `headphone`, `spectrumsynth`, `superequalizer`, `surround`, `aiir` and `anequalizer`, and the sources `afirsrc` and `afireqsrc`, agree with the C code of FFmpeg (`-cpuflags 0`) for 32-bit samples. For 64-bit samples, the last bit can be different, because the C library rounds the sine and the cosine differently.
- With the option `curves`, the filter `anequalizer` draws the gain for each frequency. FFmpeg 9.1 stops with an error for this option.
- For a band at 0 Hz or at half of the sample rate, the filter `anequalizer` uses the correct formula for the types 1 and 2. FFmpeg squares a value two times.
- If two times the option `taps` is not a power of two, the source `afireqsrc` of FFmpeg gives incorrect coefficients, and most of them are zero. The port gives the correct coefficients.
- In the filter `afftfilt`, the functions `real` and `imag` always read the spectrum of the input. In FFmpeg, the values of a different channel can be wrong, because the filter writes its result to the same memory.
- The output of the filter `afwtdn` always has the same length as the input. In FFmpeg, there is no output for some very short inputs, and there are too many samples at the end of some other inputs.
- In the filter `mcompand`, the delay is correct for more than one channel. The first samples are zeros. In FFmpeg, the channels use the same position in their buffers, and the first samples can contain any data. As in FFmpeg, the gain of a band has no effect.
- The filter `hdcd` does not show the messages for the level `verbose`.
- If a part of the mark is out of the picture, the source `avsynctest` of FFmpeg can write it to the next row. The port does not draw this part.
- The filter `adrc` gives an error if the option `channels` contains an unknown name.
- The option `map` of the filter `headphone` gives the channel for each input, in any order. In FFmpeg, this is correct only with `type=time`.
- If the impulse responses for the filter `headphone` have different lengths, the port adds zeros at the end of the short responses. FFmpeg uses old data, or it delays the short responses.
- With `type=time`, the filter `headphone` uses the correct samples for all lengths of the impulse responses. For some lengths, FFmpeg uses incorrect samples at the end of its ring buffer.
- The source `afirsrc` must have the same number of frequencies, magnitudes and phases. FFmpeg reads memory after the shorter list.
- If the order of the filter `arls` is not a multiple of 16, FFmpeg reads bytes that are outside of its memory for the coefficients. The port always reads the correct coefficients.
- The filter `speechnorm` keeps all frames that it needs. FFmpeg removes frames if more than 1024 frames wait.
- The filter `volumedetect` does not show `n_samples: 0` before the start. FFmpeg makes each graph two times and shows this message for the first one.
- The filter `overlay` gives the same result as FFmpeg with one filter thread (`-filter_complex_threads 1`). With more threads, FFmpeg gives a different result each time when the main picture has transparency and colors at a lower resolution, because two threads use the same rows.
- If the overlay picture is premultiplied, the filter `overlay` uses the formula in the C code of FFmpeg. The x86 assembly code of FFmpeg uses the formula for straight alpha for some formats.
- The filters `drawbox` and `drawgrid` do not have the option `box_source`.
- The filter `drawtext` does not draw the labels of detected objects, because the frames have no such data. [Text on pictures](#text-on-pictures) has the other differences.
- The filters `blend`, `tblend` and `gblur` do not support the formats with 32-bit floating-point values.
- The filter `chromakey` gives the same result as FFmpeg with one filter thread. At the edges of the picture, FFmpeg uses values of the pixel before it, and thus its result depends on the number of threads.
- The filters `alphaextract` and `extractplanes` read the correct alpha of the format `ya8`. FFmpeg reads the alpha of the next pixel.
- For 14-bit formats, the filter `yadif` gives the same result as the C code of FFmpeg. The x86 assembly code of FFmpeg has an overflow and gives a different result.
- The filters `w3fdif` and `estdif` copy closed captions from the source frame.
- The filter `haldclut` reads the correct colors from a table in a planar format with integers. FFmpeg exchanges the three colors.
- With a negative input limit, the filter `colorlevels` finds the limits of each channel in planar formats. FFmpeg uses the values of the green channel for all channels.
- The automatic modes of `colorcorrect` give the same result as FFmpeg with one filter thread. The result of FFmpeg depends on the number of threads.
- The filter `telecine` sets the marks for interlaced pictures on each frame. FFmpeg can keep an old mark when it uses the memory of a frame again.
- The filter `fieldorder` always fills its new row from the nearest row of the same field. In FFmpeg, the row depends on whether other filters use the frame.
- With the option `ppsrc`, the filter `fieldmatch` also sends the last frame. FFmpeg does not send it.
- For the format `yuv444p`, the memory of the filter `fieldmatch` in FFmpeg is too narrow for the chroma differences, and thus its rows overlap. The port has sufficient memory.
- The filter `chromashift` keeps alpha. FFmpeg does not write the alpha of the output.
- With `edge=wrap`, the filter `rgbashift` moves alpha as it moves the colors. FFmpeg uses an incorrect row for alpha.
- If a picture has an odd number of rows, the filter `il` keeps the last row. FFmpeg does not write this row.
- If a picture has an odd number of rows, the filter `repeatfields` keeps the last row. FFmpeg does not copy this row.
- The filter `boxblur` does not support floating-point formats, or formats with the two chroma values in one plane, such as `nv12`. FFmpeg permits these formats, but its result is not correct.
- The filters `convolve`, `deconvolve`, `xcorrelate`, `fftfilt` and `fftdnoiz` agree with the C code of FFmpeg (`-cpuflags 0`). The assembly code of FFmpeg rounds the transforms differently.
- The filter `bm3d` agrees with the assembly code of FFmpeg. For some options, such as `estim=final`, FFmpeg uses the same memory for the input and the output of a transform. Its C code, and its assembly code for groups of 64 blocks or more, then give an incorrect result.
- If a plane has an odd width or height, the filters `convolve` and `deconvolve` repeat the nearest pixel outside the plane. FFmpeg can use old data for one column and one row.
- Without the options `prev` and `next`, the filter `fftdnoiz` of FFmpeg can change a frame while it reads it. Then the result depends on whether other filters use the frame. The port always reads the original values.
- In 8-bit formats, the filter `unpremultiply` limits the chroma to zero. In FFmpeg, a chroma value below zero becomes a large value.
- If the timeline disables the filter `tmix` for some frames, the mean value after them contains only the last frames. In FFmpeg, it also contains a part of older frames.
- The filter `cropdetect` does not have the mode `mvedges`.
- With the option `field=af`, the filter `nnedi` makes one picture from each field. If the top field is first, FFmpeg uses the same field two times.
- With the option `pscrn=original`, the filter `nnedi` reads the weights of the first layer from the correct positions. FFmpeg reads some of them from incorrect positions.
- The filter `spp` does not have the options of its transform, such as `dct` and `idct`. For planes with a width of less than approximately 80 pixels, the filter `fspp` of FFmpeg reads memory that it did not set. The port always gives the same result.
- The filter `pullup` agrees with the C code of FFmpeg (`-cpuflags 0`). The assembly code of FFmpeg calculates the differences between fields in a different way.
- The filter `vaguedenoiser` gives an error for a picture that is too small for its transform.
- The filter `find_rect` reads the picture of the object from any file with a video stream that the port can decode, and the filter `cover_rect` does the same with its picture. FFmpeg reads more image formats.
- If the first input of the filter `signature` ends before the others, the port still compares the videos. FFmpeg stops without the comparison.
- The option `th_it` of the filter `signature` operates as the FFmpeg manual specifies. In FFmpeg, it has no effect for values such as 0.5.
- The filter `signature` gives an error for pictures that are smaller than 32x32. FFmpeg stops with a crash.
- The decoders do not export motion vectors or quantizers. Thus the filter `codecview` shows only the results of the filters `mestimate` and `qp`.
- The filter `qp` replaces the quantizers of the frame. If a frame already has quantizers, FFmpeg adds a second list, and the other filters continue to use the first one.
- The filter `deshake` compares blocks that continue below the picture. The port reads zeros there. FFmpeg reads the unused memory after the picture, which usually contains zeros.
- If the option `ry` of the filter `deshake` is zero, the search `less` finds only horizontal movements. FFmpeg can count a vertical movement in the wrong position of its list.
- With the option `dither`, the result of the filter `colorspace` in FFmpeg depends on the number of threads. The port gives the result of FFmpeg with one thread.
- For more than 8 bits, the filter `xpsnr` of FFmpeg gives an incorrect result if the rows in the memory have unused bytes. The port always reads the correct rows.
- For more than 12 bits, the filter `ssim360` calculates the tape without an integer overflow.
- For pictures with the two eyes side by side, the filter `ssim360` uses the correct weight for each position. FFmpeg writes the weights in the wrong rows, and it ignores the bottom half of the picture.
- For two videos with the projection `barrelsplit`, the filter `ssim360` always uses the tape. Without the tape, the result of FFmpeg is not a number, because all its weights are zero.
- The filter `gainmap` calculates the parameters of the map again for each frame. In FFmpeg, a frame for which the map is empty also removes the values of the options `min` and `max` for the subsequent frames.
- For 16 bits and `interp=linear`, the filter `v360` limits values that are too large. The assembly code of FFmpeg gives a dark pixel for them.
- If the options `in_stereo` and `out_stereo` of the filter `v360` give an odd size, the second picture of a small plane starts one pixel earlier. FFmpeg then reads or writes outside the plane.
- The messages of the filters in a `lavfi` input are warnings. In FFmpeg, most of them have the level `info`.
- The filters that show sound as pictures use the time base of the video for the end time of their output. FFmpeg uses the time base of the sound, and a subsequent filter such as `fps` can then make thousands of frames.
- The filters `showcqt`, `showcwt`, `showfreqs`, `showspatial`, `showspectrum` and `showspectrumpic`, and the option `phase` of the source `sinc`, agree with the C code of FFmpeg (`-cpuflags 0`). The assembly code of FFmpeg rounds the transforms differently.
- If the option `channels` of the filter `showfreqs` hides a channel in the mode `separate`, FFmpeg can stop with a crash. The port shows the other channels without a space between them.
- The filter `showfreqs` uses zero as the delay before the first frequency. FFmpeg reads the memory before its data. The port also ignores a column that is outside the picture.
- With the option `data=uphase`, the filter `showspectrum` of FFmpeg reads the memory after its data for the last frequency. The port uses zero.
- If the height of the spectrum is not a multiple of 16, the zoom of the filter `showspectrum` in FFmpeg can use an incorrect part of its memory. The port always uses the correct part.
- The filter `showcqt` ignores the options `fontfile` and `font`, because the port has no font library. It shows a message and draws the names of the tones with its own font. The FFmpeg program does the same when it does not have the library.
- The option `axisfile` of the filter `showcqt` reads any file with a video stream that the port can decode. If the port cannot read the file, it shows a message and draws the names with its own font. FFmpeg does the same, but it reads more image formats.
- For some options, such as `scale=log`, the filter `showcwt` needs a Fourier transform with more than 131072 values. FFmpeg has no fast function for this length, and one transform can take minutes. The port has a fast function for lengths up to 1048576.
- The filters that show sound as pictures ignore the part of a text that is outside a small picture. FFmpeg writes outside its memory.
- On ARM, FFmpeg moves a point of the filter `avectorscope` that is outside the left or top side to the first column or row, and it shows a different color for one channel in the filter `a3dscope`. The port gives the x86 result on all processors.
- For formats with more than 12 bits, the filter `phase` calculates its sums without an overflow.
- The filter `lumakey` has no integer overflow for formats with 16 bits.
- The filter `paletteuse` does not have the option `debug_kdtree`. It accepts a palette without opaque colors, which stops FFmpeg with a crash.
- With the option `pal8`, the filter `elbg` sets the entries of the palette that it does not use to zero. FFmpeg does not write them. For formats without alpha, the option `use_alpha` has no effect. FFmpeg reads the byte of a different pixel.
- In the filter `geq`, an expression can use the sums of any plane, such as `lumsum`. In FFmpeg, the sums of a plane that has not had its turn stop the program with a crash.
- If an expression of the filter `geq` or `lut2` gives a negative value or a value that is too large, the port gives the result of FFmpeg on x86 on all processors. The result of FFmpeg is different on ARM.
- With the option `block_size`, the filter `crossfeed` does not send an empty frame before the first block. It fills a short last block with silence. FFmpeg uses samples of an older block and sends too many samples.
- If the timeline disables the filter `crossfeed` with the option `block_size`, the port sends the correct samples for each frame. FFmpeg sends the samples of the next block.
- The filter `chorus` does not accept negative delays or depths.
- The filter `framerate` mixes all chroma rows. If the height of the video is odd, FFmpeg does not write the last chroma row of a mixed frame.
- The filter `thistogram` makes a copy of its picture before it draws again. FFmpeg draws in frames that are already at the output, thus these frames can show later values.
- The filters `drawgraph` and `adrawgraph` also make a copy of the picture before they draw again. They ignore a curve that has no value yet. FFmpeg writes outside the picture for such a curve.
- The filters `graphmonitor` and `agraphmonitor` start the difference between two pictures at zero. FFmpeg uses memory that it did not set for the first picture.
- The filter `waveform` uses the depth and the color model of its input for the output. If the filter before it accepts many formats, as `crop` does, FFmpeg can choose an output with a different depth, and then it writes outside the rows of the picture.
- The filters `datascope`, `pixscope` and `oscilloscope` show the correct Cr value of formats with two planes, such as `nv12`. FFmpeg shows zero.
- For the format `xyz12`, the filter `ciescope` uses the correct gamma. FFmpeg writes this value in the wrong format, and thus it shows no colors.
- The filter `removelogo` reads any file with a video stream that the port can decode. FFmpeg reads more image formats.
- The filter `oscilloscope` draws correct lines in packed formats with 16 bits. FFmpeg writes them at incorrect positions.
- If a picture has no edges, the filter `blockdetect` shows `nan`. FFmpeg shows `-nan` on x86 processors.
- The filter `gradfun` gives the result of the C code of FFmpeg. If the option `strength` is larger than approximately 32, the assembly code of FFmpeg has an overflow, and it makes black dots.
- The filter `tonemap` gets the peak from the option `peak` or from the transfer function. It does not use the light levels in the frame.
- The filter `framepack` does not add the information that the video is stereoscopic. For formats with alpha, it moves the full alpha plane. FFmpeg copies a part of the plane, or stops with a crash.
- If the new color of the filter `floodfill` has more bits than the format, the port uses the low bits. FFmpeg can continue without an end.
- For planes that have fewer rows than the luma, the output of the filter `pseudocolor` in FFmpeg depends on the number of threads. The port gives the same result for each number of threads.
- For formats with more than 8 bits, the filter `hysteresis` clears its full rows for each frame. FFmpeg clears one half of each row, thus its later frames contain a part of the older frames.
- The filter `blurdetect` finds no edges at the borders of a plane. If the planes have different sizes, FFmpeg uses old values from the previous plane there.
- For the formats `0rgb` and `rgb0`, and the similar formats, the filter `displace` moves all the colors. FFmpeg moves the first three bytes only.
- The filter `idet` shows its results one time. FFmpeg makes each graph two times and also shows results without frames for the other one.
- The filter `corr` gives the same result as FFmpeg with one filter thread. With more threads, FFmpeg adds the sums in a different order, and the last digits can change.
- The filter `zoompan` gives the same result as the C code of FFmpeg (`-cpuflags 0`). The x86 assembly code of the scaler rounds some values differently.
- The source `smptehdbars` marks its frames as BT.709, which is correct for its colors. FFmpeg marks them as BT.470 BG, because it compares the wrong name.
- If only the primaries or only the transfer function of a video changes, `iccgen` in FFmpeg keeps the old profile. The port makes a new one.
- The filter `iccgen` accepts all names of transfer functions that other options accept. FFmpeg has a shorter list.
- The filters `sendcmd` and `asendcmd` can change the options of the most-used filters, but not of all filters that FFmpeg permits. For example, they cannot change the options of `adelay`, `afftdn`, `gblur` and `surround`, or the size of the output of `crop` and `scale`. The field `Commands` of a filter shows the options that can change.
- In FFmpeg, commands for the options `threshold`, `attack`, `release` and `knee` of `agate` and `sidechaingate` have no effect. In the port, they change the filter.
- If `tmix` or `mix` gets a second command in FFmpeg, it uses only the first number of the option `weights`. The port uses all numbers.
- FFmpeg 9.1 stops with a failed assertion if `streamselect` or `astreamselect` has more than one output. Here, these filters can have several outputs.
- The filter `segment` continues if one of its outputs is closed. In FFmpeg, the other outputs then get no frames, and the program can wait without an end.
- The mode `ro` of the filter `perms` has no effect. In FFmpeg, it has an effect only on the messages.
- The filter `deblock` does not change an edge if the plane has too few values at the right side of it. FFmpeg reads the memory after the end of the row.
- If the rows of a picture have unused memory at their end, the filter `greyedge` in FFmpeg uses this memory for its result. The port uses only the picture.
- If the first positions of the filter `remap` start later than the video, FFmpeg fails. The port fills these pictures with the color of the option `fill`.
- If the file for the filter `fieldhint` has no hints, the port gives an error. In the mode `pattern`, FFmpeg continues without an end.
- The filter `detelecine` makes a new frame for each output. FFmpeg uses the memory of two frames again, thus it can change a frame that a later filter has not used yet.
- It is not possible to change the options of a filter while it operates.
- The resampler corrects two defects of FFmpeg. FFmpeg gives incorrect sound when it mixes three channels or more with 32-bit integers, and when it uses noise shaping for 32-bit output.
- A float sample that is much too large becomes the largest integer, as in the C code of FFmpeg. The assembly code of FFmpeg gives the lowest integer.
- A float sample that is exactly between two 16-bit integers becomes the even integer, as in the C code and the x86 assembly code of FFmpeg. The ARM assembly code of FFmpeg rounds it up. Thus the comparison tests on ARM disable that code with `-cpuflags 0`.
- On ARM, the C library calculates functions such as `atan2f`, `hypotf` and `cbrtf` with fused operations, and their last bits are different from x86. The port gives the x86 result on all processors. Thus the filters `v360`, `ssim360`, `surround`, `deshake` and `ahistogram` can have small differences from FFmpeg on ARM. The tests on ARM permit them with `filtertest.CompareNearly` and similar functions.

These parts of the containers have a different behaviour:

- If a VVC picture has damaged data, FFmpeg does not do a part of the work that it already read. Thus the samples of this picture, and of the pictures that depend on it, can be different. The errors are the same.
- If a VVC picture has several subpictures, FFmpeg writes an incorrect bit depth in the configuration record. The port writes the correct one.
- If the HEVC parameter sets contain the timing of a decoder, FFmpeg can read the values after it from an incorrect position. The port reads them from the correct position.
- For HEIF and AVIF files, the MP4 demuxer finds the pictures, the tiles, the gain maps and the EXIF metadata. The decoders for these pictures are not in the port yet.
- If an IAMF parameter corrects the gain of more than seven channels, FFmpeg writes an incorrect bit, and its demuxer cannot read the values. The port writes the bit that the demuxer expects.
- If a part of a mix in `-stream_group` does not start with `submix=`, FFmpeg shows an error but writes the file. The port stops. With the property `map`, the other properties that you give have priority over the properties of the source.
- `ffprobe` does not show the IAMF parameters of decoded frames yet.
- If a program seeks in an MP4 file with the option `-seek_streams_individually 0`, FFmpeg can give incorrect presentation times for the other streams. The port gives the correct times.
- The MP4 demuxer has a limit for the number of samples if the file does not contain data for each of them, and if the input is a pipe. Thus a small damaged file cannot use all memory.
- The MP4 muxer cannot write tracks with hints for RTP and encrypted VVC video yet. It gives an error.
- An MP4 file has one TTML document in each fragment, or one in the full file if it has no fragments. The type `paragraphs` in `avformat/mov` collects the paragraphs from the encoder until the muxer writes the document. If a file with fragments also has a `mov_text` stream, FFmpeg can write a TTML sample without data, and it cannot read the file again. The port writes the correct sample.
- FFmpeg stops with an assertion if a file with `-movflags frag_every_frame` has only TTML subtitles from the encoder. The port writes the file.
- If the MP4 muxer encrypts a file with fragments, FFmpeg can write a file that no program can read: it does not start the information about the encryption again for each fragment, and the first header does not have this information. The port writes the correct information.
- FFmpeg also encrypts subtitles in an MP4 file, but the file does not show this. The port does not encrypt them.
- An encrypted H.264 or HEVC packet can have a maximum of 40 units, because the size of its information is one byte. FFmpeg writes an incorrect size if there are more. The port gives an error.
- FFmpeg writes APV packets in the fragments of an MP4 file at an incorrect position. The port writes them correctly.
- If the output of the MP4 muxer is a pipe, FFmpeg writes an incorrect file for `hybrid_fragmented`, and it ignores `global_sidx`. The port writes a usual file with fragments for the first option, and gives an error for the second.
- FFmpeg stops with an assertion for some streams without presentation times if the MP4 muxer uses negative offsets, for example with `-movflags cmaf`. The port writes the file.
- After a seek in an AV1 file with sizes (Annex B), FFmpeg keeps the sizes from the old position and cannot read more packets. The port starts again at the new position.
- FFmpeg reads an incorrect size for an AV1 tile that is higher than 256 superblocks. The port reads the correct size.
- FFmpeg keeps only 8 bits of some numbers in the headers of H.264: the repetition period of the film grain and the numbers of long-term pictures. It keeps only 16 bits of the positions in the map of the slice groups. Thus it writes different numbers when a filter changes such a stream. The port keeps the full numbers.
- FFmpeg also keeps only a part of some numbers in the headers of HEVC: 8 bits of the numbers of long-term pictures, of the coefficients in a table for colors, and of the sizes of displays for depth, and 16 bits of the offsets for weighted prediction of 15 and 16 bits. The port keeps the full numbers.
- FFmpeg also keeps only a part of some numbers in the headers of VVC: 8 bits of the distances to reference pictures, of the latency of the output, and of the number of tiles in a slice, and 16 bits of the numbers of long-term pictures. If a VVC stream has a buffer model for all units and a second one for the slices, FFmpeg keeps only the second one. The port keeps all numbers.
- If a header of MPEG-2 has a new intra matrix for the brightness and for the colors, FFmpeg keeps only the second one. The port keeps the two matrices.
- FFmpeg does not read the header of two types of APV units: the information about an access unit, and the filler. Thus it cannot read a stream with the first type, and it writes incorrect units of the second type. The port reads the header.
- If the frames in an APV access unit have different numbers of tiles, the option `delete_filler` of `apv_metadata` in FFmpeg can keep some of the bytes without a function. The port removes all of them.
- If the profile or the level of an LCEVC stream uses the elements for higher values, FFmpeg writes an incorrect configuration when a filter changes the stream. It also keeps only 8 bits of the height in the aspect ratio of a pixel. The port writes the correct values.
- The filter `lcevc_merge` has two inputs, and thus `-bsf` cannot use it. The command `ffmpeg` of the port has the same function for a stream group in an input file. If the LCEVC stream ends before the base stream, FFmpeg loses the last packets of the base stream. If the base stream also has a filter from `-bsf`, FFmpeg writes no packets. The port writes all packets.
- The filter `h264_metadata` shows one half of the rotation in a message when it moves the rotation to the packet. The port does the same, because the output must agree.
- If the metadata of Dolby Vision contains negative coefficients in the form of floating-point numbers, the filter `dovi_rpu` of FFmpeg writes incorrect values. The port writes the correct values.
- FFmpeg stops with an error when it encrypts an AV1 picture that has several groups of tiles. The port writes the picture.
- If a Media 100 packet has no second field, the filter `media100_to_mjpegb` gives an error. FFmpeg writes a field from incorrect data.
- If a NUT file has synchronization points with the time of the clock (`-syncpoints timestamped`) and no index, FFmpeg compares that time with the position of a seek. The port uses the time of the stream.
- If the checksum of the metadata in a NUT file is not correct, the port ignores that metadata.
- `mpegtsraw` reads files that are shorter than 8192 bytes. FFmpeg gives an error for these files.

These parts for devices have a different behaviour:

- If a device cannot decode a stream, the command shows a warning. FFmpeg shows no message at the usual level.
- `hwmap` copies the frames of a program to the device if the filter before it did not write them there. FFmpeg does not support this. With the mode `direct`, the port also gives an error.
- After `-stream_loop` starts the file again, the command does not add the filter `scale` for frames in a device, because this filter cannot use them.

These parts of `ffprobe` have a different behaviour:

- FFmpeg shows 424 bytes as the size of a packet that contains a picture of a filter graph. This is the size of a structure in its memory. The port shows 0, because the packet has no data.
- The port does not have `-show_log` yet. The hash functions `murmur3` and `RIPEMD` are also not available yet.
- `-show_program_version` shows the version of the port and of the Go compiler.

These parts of the picture scaler have a different behaviour:

- When color primaries or transfer functions change, a few values are different by 1 in 65535 for 16-bit formats. Near black, the difference can be larger, but it is not visible. The C library and the Go library do not round the power function in the same way.
- The scaler does not use the brightness data of a frame for the conversion of HDR video yet.
- The output agrees with the C code of FFmpeg (`-cpuflags 0`). The assembly code of FFmpeg gives different values unless you use the flags `accurate_rnd` and `bitexact`.
- FFmpeg writes incorrect pixels at the end of a row in some conversions. This occurs when the width is not a multiple of 8 and the source has its values in the high bits, such as `p010le`. It also occurs for `monob` with an odd width. The port writes the correct pixels.
- If the width or the height is odd, FFmpeg does not write the last chroma samples in some conversions, such as `nv24` to `yuv420p`. The port writes them.
- FFmpeg copies only half of the last row between `gbrp` and `gbrap` formats with more than 8 bits. The port copies the full row.
- If a Bayer picture has an odd width, FFmpeg reads memory outside the picture. The port does not.
- With several threads, FFmpeg gives different output for Bayer pictures and for the option `gamma`. The port gives the output of one thread.

## Comparison with the C version

A test calls `reftest.FFmpeg` to run the C program and get its output. `reftest.Probe` prepares the C version of `ffprobe`. The variable `FFMPEG_REFERENCE` gives the path of the program. If the variable is not set, the test is skipped. CI always sets it for these tests.

The tests in `internal/ffmpeg` and `cmd/ffprobe` run the port and the C program with the same arguments and compare all output bytes. The tests also contain checksums from FATE, so a test without the C program is still useful. For example, `avfilter/testdata/pixfmt.txt` has all 1132 checksums of the FATE group `pixfmt`.

`scripts/fate.sh` runs the tests of FATE with the commands of the port. For example: `scripts/fate.sh ffmpeg-9.1 fate-suite work fate-mp3`. Some of these tests start small C programs. The packages in `internal/fate` and the program `tools/cmd/fatetest` do the same work with the port. `internal/fate/seek` tests the seeks of a demuxer, and `internal/fate/streammeta` shows the metadata of each packet and frame. Not all tests are possible now, because many of them use formats and options that are not in the port yet.

Each container has the tests from `internal/formattest`: it writes a file and reads it again, reads damaged files, and measures the speed.

The ADPCM codecs have the files `testdata/decoders.txt` and `testdata/encoders.txt`. Each line is one codec with its parameters, and the checksum that FFmpeg gives for a constant input. The two C programs in `internal/codectest/testdata` calculate these checksums with the libraries of FFmpeg. To compare again, compile them and set `DECODE_REFERENCE` and `ENCODE_REFERENCE` to their paths.

The other audio decoders have small recorded streams in their directory `testdata`. A file `.stream` contains the format of the stream and its packets, and a file `.sum` contains the checksum of the samples from FFmpeg. Thus the test of a decoder does not need a demuxer. `scripts/make-recordings.sh` makes these files from artificial sound with the encoders of FFmpeg and the C program `internal/codectest/testdata/record.c`. If FFmpeg has no encoder for a codec, the test uses random packets, as for ADPCM, or streams that a small writer in the test makes. For WMA Pro, WMA Lossless and XMA, a test makes streams from random numbers. It changes the bits that are not permitted until the decoder accepts each frame.

`record.c` can also record the audio of any file that FFmpeg can read. To compare the decoders with these files, put them in one directory. Then run `AUDIO_RECORDINGS=directory go test ./internal/components -run Recordings`. If a stream is different, the test shows the first sample that is different. Each decoder agrees with the C version for all of its FATE samples in this test.

A decoder for video has the test streams in its directory `testdata`, and the file `decoded.txt` with the checksum of the frames for each stream. `codectest.CheckVideoList` examines them. The functions of `codectest` use the memory of each packet again for the subsequent packet, as a program does. Thus a decoder that reads a packet too late fails its tests. If `FFMPEG_REFERENCE` is set, it also decodes the streams with the C version and compares all samples. The tests of H.264 also make random streams with a mixture of fields, frames and all types of motion. VP9 has no format for streams without a container, and thus its test streams are IVF files. The tests of VP9 make frames with correct headers and random data, which use all sizes, formats and types of prediction. The tests of MPEG-1, MPEG-2 and IPU video also make random streams. They compare damaged streams with the C version. `scripts/fate.sh` with the targets `fate-h264` and `fate-vp9` examines the official conformance streams.

The decoders for pictures have one archive for each package, `testdata/pictures.zip`. The directory of a file in the archive is the name of the decoder. The file `pictures.txt` has the result for each picture. `internal/picturetest` examines them, compares the frames with the reference program, and starts the fuzz tests with these pictures.

An encoder for video has the checksums of its streams in the package. The tests in `internal/ffmpeg/encoder_reference_test.go` compare its packets with the C version for approximately 250 groups of options, and compare full files and the statistics of the first pass. These tests use one thread and the C code of FFmpeg. The options of the FATE group `vsynth` are in this list.

To look for bad input that causes a failure, run a fuzz test. For example: `go test ./avformat/wav -fuzz FuzzDemuxer -fuzztime 1m -fuzzminimizetime 1x`. Without the last option, the fuzzer uses most of the time to make its files smaller.

`scripts/build-reference.sh` downloads the FFmpeg source, checks its SHA-256 value and builds it. The build includes GPL parts. Use it only for tests, and do not distribute it.

This build does not contain x264 and x265, because x264 changes the usual codec of some formats. `scripts/build-x264-reference.sh` and `scripts/build-x265-reference.sh` make different, small builds for the tests of the modules `x264` and `x265`.

This build contains libwebp, OpenJPEG and Little CMS. `scripts/build-picture-libraries.sh` builds them. It does not contain libjxl, because the files of the port are not equal to those of libjxl. To compare the pictures of JPEG XL, use a build with `--enable-libjxl`.

This build does not contain LAME. Thus the comparison test for `libmp3lame` is skipped. To run it, build LAME 3.100 with `CFLAGS="-O2 -ffp-contract=off"`, and add `--enable-libmp3lame` to the configuration of FFmpeg. The checksums in the tests of `avcodec/lame` come from such a build.

## Parity ledger

`parity/components.csv` has one row for each of the 2,338 FFmpeg components.

| Column | Meaning |
| --- | --- |
| `kind`, `name` | The component, with the name from FFmpeg's `configure` script |
| `module` | The part of this repository where the port belongs |
| `builtin` | `yes` if FFmpeg on Linux needs no external library except zlib and bzip2 |
| `status` | `todo`, `in_progress` or `done` |
| `go_package` | The directory of the port. Necessary when work starts |
| `upstream_files` | The C files to port. Empty if the component uses the files of a related component |
| `upstream_deps` | Other parts of FFmpeg that the component needs |

A component is `done` when its output agrees with the C version for its FATE samples. FATE is the regression test suite of FFmpeg.

After a change to the ledger, run `make parity`. It checks the ledger and shows the report. CI fails if the ledger is not correct.

The [parity report](https://github.com/avsuite-go/ffmpeg/blob/parity-report/README.md) is in the branch `parity-report`, not in `main`. The workflow `.github/workflows/parity.yml` writes it again when the ledger changes on `main`. Thus pull requests do not change the report, and they cannot conflict in it.

To move to a new FFmpeg release, build that release and run `go run ./tools/cmd/parity import SOURCE CONFIG`. `CONFIG` is the `config_components.h` file from the build. The command keeps the recorded progress. Then run `go run ./tools/cmd/pixfmt SOURCE > avutil/pixdesc_table.go` to make the table of pixel formats again.

## Continuous integration

- **Pull requests:** `tools/cmd/affected` finds the changed packages and all packages that import them. CI tests only those packages on amd64 and arm64, with vector code and with plain Go code.
- **Required check:** The job `CI passed` gives one result for each pull request. It passes when the other jobs pass, or when no package is affected and thus no test is necessary. Use only this check in the branch rule for `main`.
- **Fused operations:** On arm64, Go can join a multiplication and an addition to one operation that rounds only one time. The result can then have a different last bit. CI runs `tools/cmd/fused`, which finds these operations. To prevent one, use an explicit conversion for the product, such as `float64(a*b) + c`.
- **AVX-512 instructions:** A method of `simd/archsimd` can need AVX-512 although its vectors have only 256 bits. A processor that has only AVX2 stops the program at such an instruction. CI runs `tools/cmd/avx2`, which finds these instructions in AVX2 code. It also finds functions that do not call `kernel.FinishVectors`.
- **Imports of packages with vectors:** The compiler can inline the methods of the vectors only if the package imports `simd/archsimd`. CI always runs the test `TestImports` in `internal/reftest`, which finds the packages without this import.
- **Plugins:** If a package that uses cgo with the build tag `ffplugins` is affected, CI also tests it with this tag on Linux and macOS.
- **Main branch:** CI builds and tests all modules on amd64 and arm64, at both levels. It also builds them for Windows and macOS.
- **Caches:** CI keeps the Go build output and the C versions of FFmpeg, SoX, x264 and x265. It builds a C version again only when its script `scripts/build-*reference.sh` changes.

A change to `go.work` affects all packages, because it can change the Go version.

### Nightly releases

The workflow `nightly.yml` replaces the release `nightly` each night at 03:17 UTC. The tag `nightly` moves to the new commit. You can also start the workflow manually. These actions do the work, and PictureMagic uses the same actions:

| Action | Function |
| --- | --- |
| `select` | Finds the newest commit of `main` that passed the workflow `Main`. If the release already has this commit, a scheduled run stops |
| `package` | Builds the programs for all systems with vector code. Each archive also has the licence files of all code in the programs, and `BUILD.txt` with the commit and the versions of the modules |
| `publish` | Uploads the files to a draft, and then replaces the release |

Before the release, the workflow starts the programs on each system and converts a short video. A pull request that changes these files also does this, but does not publish.

The release has the editions `cmd/ffmpeg` and `gpl/cmd/ffmpeg`. To add an edition, add a step with the action `package`, a line in the test and a row in the release notes. If you change an action, also change the commit in the workflow of PictureMagic.
