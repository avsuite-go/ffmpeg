# Licensing

ffmpeg-go is a direct port of FFmpeg, so it has the same licences. Some decoders for subtitles, captions and music are ports of VLC, libbluray and FluidSynth files that have the same licence, LGPL 2.1 or later. The conversion of Dolby Vision colors is a port of libplacebo files, which also have this licence.

| Part | Licence | Text |
| --- | --- | --- |
| Core module and tools | LGPL 2.1 or later | [LICENSE](LICENSE) |
| `gpl` module | GPL 2 or later | [gpl/LICENSE](gpl/LICENSE) |
| `gpl3` module | GPL 3 or later | [gpl3/LICENSE](gpl3/LICENSE) |
| `sox` module | GPL 2 or later | [sox/LICENSE](sox/LICENSE) |
| `sox/dolby` module | GPL 2 only | [sox/dolby/LICENSE](sox/dolby/LICENSE) |
| `x264` module | GPL 2 or later | [x264/LICENSE](x264/LICENSE) |
| `x265` module | GPL 2 or later | [x265/LICENSE](x265/LICENSE) |
| `atmos` module | Apache 2.0 | [atmos/LICENSE](atmos/LICENSE), [atmos/NOTICE](atmos/NOTICE) |

Some files have a different, compatible licence, such as the zlib licence. The top of each such file gives its licence. The AV1 decoder is a port of dav1d and has the BSD 2-clause licence, [avcodec/dav1d/COPYING](avcodec/dav1d/COPYING). The programs for NVIDIA graphics cards in `gpu/nvidia/cudafilter/kernels` have the MIT licence. The file `gpu/vulkan/internal/vk/api.go` comes from the registry of Vulkan, which has the Apache 2.0 licence or the MIT licence. This project uses the MIT licence for it.

The vector and assembly functions that several projects share are in [avsuite-go/kernels](https://github.com/avsuite-go/kernels). The core module uses three of its modules: `base` has the licence MPL 2.0, `ffmpeg` has the licence LGPL 2.1 or later, and `dav1d` has the BSD 2-clause licence. These licences are compatible with all modules here.

The filters that draw text and subtitles use three modules of [avsuite-go/imagelibs](https://github.com/avsuite-go/imagelibs). The module `ass` has the licences ISC, zlib, MIT and Unicode. The module `harfbuzz` has the licences MIT, BSD (3 clauses) and Unicode. The module `freetype` has the FreeType Project License:

> Portions of this software are copyright © 2026 The FreeType Project (https://freetype.org). All rights reserved.

The picture encoders and the filters for color profiles use four other modules of avsuite-go/imagelibs. The module `webp` has the BSD 3-clause licence, and a part with the MIT licence. The module `jxl` has the BSD 3-clause licence, `openjpeg` has the BSD 2-clause licence, and `lcms` has the MIT licence. All of them are compatible with all modules here.

## If you distribute a program

- **With the core module only:** you can keep your own source code closed. But Go puts all code in one program file, so you must let your users link your program again with a changed copy of this library. For example, supply your object files or your source code. Refer to section 6 of the LGPL.
- **With the `gpl`, `sox`, `sox/dolby`, `x264` or `x265` module:** your full program must follow the GPL.
- **With text or subtitles on pictures (`avfilter/text` and `avfilter/subtitles`, which all commands have):** the documentation of your program must contain the sentence about FreeType above. The FreeType Project License is compatible with version 3 of the GPL, but not with version 2. Thus a program that also has a GPL module must follow version 3, and you cannot use these packages together with `sox/dolby`.
- **With the `gpl3` module:** your full program must follow version 3 of the GPL. No other module imports it.
- **With the `atmos` module:** Apache 2.0 is compatible with version 3 of the LGPL and of the GPL, but not with version 2. Thus your program must follow version 3: the LGPL with the core module, and the GPL if the program also has a GPL module. Give your users a copy of the files LICENSE and NOTICE of the module. You cannot use this module together with `sox/dolby`.

The player for Commodore 64 music in the `gpl` module is a port of libsidplayfp and libresidfp, which have the licence GPL 2 or later. The Dolby AC-4 decoder in the `gpl3` module is a port of a librempeg file, which has the licence GPL 3 or later.

SoX is distributed under the GPL. Most of its source files have more permissive licences, and the ported files keep these notices.

The `sox/dolby` module does not permit a later version of the GPL. If your program uses it, the full program must follow version 2. Thus you cannot use it together with code that needs version 3, such as the `gpl3` module. No other module imports it.

The core module never imports a GPL module or the `atmos` module.

Codecs such as H.264 and HEVC can have patents in some countries. This licence does not give you rights to those patents. For AV1, the members of the Alliance for Open Media give a patent licence with no charge, [avcodec/dav1d/PATENTS](avcodec/dav1d/PATENTS).

This page is a summary and not legal advice. The licence texts have priority.

## If you contribute

- Keep the original copyright notice in each file that you port.
- Add a line with the path of the original file and the version of FFmpeg, SoX, VLC, libbluray, FluidSynth, libplacebo, libsidplayfp, libresidfp, librempeg, dav1d, truehdd or OpenJOC.
- Put a port of a GPL file only in a GPL module.
- Put a port of an Apache 2.0 file only in the `atmos` module.

FFmpeg marks a few files as LGPL but builds them only with `--enable-gpl`. The parity ledger puts these components in the `gpl` module, the same as FFmpeg does.
