# Technical information about the x265 module

The module is a port of x265 4.2 (commit `e444744c`). The package `libx265` is a port of the file `libavcodec/libx265.c` of FFmpeg 9.1.

## Packages

| Package | Contents |
| --- | --- |
| `x265` | The encoder. Its functions agree with the functions of the C library |
| `x265/libx265` | Registers the encoder `libx265`, and reads the options of FFmpeg |
| `x265/internal/x265test` | Runs the C version for the tests |

To use the encoder without FFmpeg's options, do these steps:

1. Call `x265.Preset`, and change the settings. `Parameters.Parse` accepts the names and values of the command `x265`.
2. Call `x265.NewEncoder`.
3. Call `Encode` for each picture. Then call it with `nil` until `Delayed` is zero.
4. Call `Close`. This also completes the file with the statistics.

## The encoder

Most types are generic for the size of a sample: `uint8` for 8 bits, and `uint16` for 10 and 12 bits. Thus one program has the three depths. The C library must be built three times for this.

| Files | Function |
| --- | --- |
| `encoder.go`, `engine.go`, `frameencoder.go`, `framerows.go`, `threads.go` | Accept pictures, divide the work between threads, and return packets |
| `parameters.go`, `options.go`, `validate.go`, `level.go`, `describe.go`, `summary.go` | The settings: presets, names, limits, levels, and the messages about them |
| `picture.go`, `frame.go`, `framebuffer.go`, `framedata.go`, `dpb.go`, `slice.go`, `weights.go` | The pictures, the lists of references, and the weights for fades |
| `lookahead.go`, `lookaheadcost.go`, `adaptive.go`, `tree.go` | Examine the next pictures, select their types, and find the blocks that later pictures use |
| `ratecontrol.go`, `ratebuffer.go`, `ratepasses.go` | Select the quantizers of the pictures, of the rows and of the blocks |
| `analysis.go`, `analysisinter.go`, `costs.go` | Divide each block of 64x64 pixels, and select the type of each part |
| `search.go`, `searchintra.go`, `searchinter.go`, `searchresidual.go` | Find the best prediction and the best transforms for a part |
| `motion.go`, `candidates.go`, `neighbors.go` | Find and predict the vectors |
| `cudata.go`, `geometry.go`, `block.go` | The data of a coding unit, and the positions of its parts |
| `intra.go`, `predict.go`, `interpolate.go` | Predict the pixels of a block |
| `transform.go`, `quant.go`, `rdoquant.go`, `scalinglist.go`, `noise.go`, `scan.go` | Calculate and round the coefficients |
| `entropy.go`, `coefficients.go`, `syntax.go`, `bitstream.go` | Write the blocks with arithmetic codes |
| `filter.go`, `deblock.go`, `sao.go` | Filter the decoded pictures, and measure the quality |
| `headers.go`, `parametersets.go`, `sei.go`, `nal.go` | Write the headers and the messages |
| `pixel.go`, `kernels.go`, `kernels_vector.go`, `transform_vector.go`, `transform_factors.go` | The functions for blocks, and their versions with vector code |
| `*_asm_amd64.s`, `*_asm_amd64.go` | The versions with assembly |

The inverse transforms are in the package `internal/hevcdct` of the core module, because the HEVC decoder uses the same functions. The filters for positions between the pixels are in the module `ffmpeg` of [avsuite-go/kernels](https://github.com/avsuite-go/kernels). The decoder also uses them.

### Threads

The encoder uses the two methods of x265 together. Some goroutines encode different pictures, and wait until the necessary rows of their references are ready. In each picture, other goroutines encode the rows of blocks. Each row starts when the row above it is two blocks ahead (wavefront processing). The lookahead divides its work between goroutines in the same way.

The number of pictures that the encoder works on at the same time changes the output, the same as in x265. The number of processors also changes it, because x265 uses this number to divide the work of the lookahead. Use `-threads 1 -x265-params pools=1` to get the same stream on all computers.

### Vector code and assembly

`kernels.go` has a table of functions for pixels with 8 bits, a table for pixels with more bits, and a table for coefficients. `kernels_vector.go` and `transform_vector.go` put faster functions into these tables if the processor has AVX2. On arm64 and WebAssembly, the same code uses pairs of vectors with 128 bits.

- The type `view` reads the two sizes of pixels to the same vectors with 16 bits. Thus most functions have only one version.
- The transforms of 4x4 and 8x8 values multiply by the full matrix. The transforms of 16x16 and 32x32 values first calculate the sums and the differences of opposite rows.
- Processors from Intel need a long time to change between vectors with 256 bits and old instructions with 128 bits. The compiler uses the old instructions to copy small vectors. Thus the functions keep the factors of a matrix in full vectors, and erase the upper halves of the registers at the end.

On amd64, assembly replaces most of these functions for pixels with 8 bits, and all of them for coefficients. Pixels with more bits use the vector code, but their coefficients use the assembly.

- `kernels_asm_amd64.go` and `transform_asm_amd64.go` declare the assembly, examine the sizes, and put the functions into the tables. `kernels_noasm.go` is for programs without assembly, and `kernels_asmonly.go` is for programs without vector code.
- `block_asm_amd64.s` copies, fills, subtracts and adds blocks. `intra_asm_amd64.s` has the predictions from the same picture.
- `interpolate_asm_amd64.s` has the filters for positions between the pixels. A block that needs the two directions first goes through the filter for the rows.
- `transform_asm_amd64.s` has the transforms, the quantizers, the search for coefficients that are not zero, and the weights. For 16x16 and 32x32 values, the code examines the size of the values. If their sums fit in 16 bits, the code uses a faster method.
- The comparison of blocks and the mean of two blocks are in the package `x264/pixelasm`, because the x264 encoder uses the same functions. Thus the module `x265` needs the module `x264`.
- The functions for copies and for coefficients that get pointers to local variables are not in the tables. A call through a table puts these variables on the heap.

`TestKernels`, `TestCoefficientKernels`, `TestBlocks` and `TestLevelMap` compare the functions with the plain code.

## Speed

The table shows the time in seconds to encode 24 frames of 640x360 pixels with one thread, on a 2.3 GHz Intel Xeon. The values for `veryfast` and `medium` are the median of three runs. The values for `slower` are from one run.

| Preset | x265 with assembly code | x265 without assembly code | Port, vector code and assembly | Port, plain Go |
| --- | ---: | ---: | ---: | ---: |
| `veryfast` | 0.52 | 1.54 | 1.02 | 6.96 |
| `medium` | 0.70 | 2.59 | 1.41 | 8.81 |
| `slower` | 9.21 | 33.5 | 16.3 | 110 |

For 1920x1080 pixels, the assembly makes `medium` approximately 1.8 times faster than the vector code, and `veryfast` approximately 1.9 times faster. No function needs a large part of the time now. For `medium`, the lookahead needs approximately 16%, and the largest single function needs 3%.

## Comparison with the C version

`make test-x265` builds FFmpeg with x265 one time, and then compares the port with it. The build needs a C++ compiler, `cmake` and `git`. The build does not use the assembly code of x265, or the compiler option `-ffast-math`.

The tests in `x265/libx265` compare the packets for approximately 150 groups of options, full files in the usual containers, and the statistics of several passes. They also have checksums from the C version. Thus a test without the C program is still useful.

## Differences from x265

- The port does not have these functions: the temporal filter (`mcstf`), threads for the motion search (`threaded-me`), the motion search in three sizes (`hme`), the search `sea`, files with analysis data (`analysis-save`, `analysis-load`, and the `refine` and `multi-pass-opt` options), `dynamic-refine`, `ctu-info`, `hist-scenecut`, the change of the picture size, `frame-dup`, film grain data, `sbrc`, encoding in chunks, `scenecut-aware-qp`, files with zones, more than two temporal layers, files with other NAL units, files with CSV data, HDR10+ files and the alpha channel. If an option starts one of them, `Parameters.Parse` returns `ErrOptionUnsupported`. The command shows a warning and continues without the function, as FFmpeg does for an unknown option.
- The encoder accepts the options for the assembly code and for the division of the analysis between threads (`asm`, `pmode`, `pme`), but they have no effect. They do not change the stream in x265.
- The port does the calculations with fractions in the order of the C source. The usual build of x265 uses the compiler option `-ffast-math`, which lets the compiler change this order in a different way for each processor. The build for the tests does not use it. Thus the port makes the same stream on amd64 and arm64.
- If a limit for the buffer (`-bufsize`) and the division into rows (`wpp`) are used together, the output of x265 can be different each time. The output of the port can also change then. Use `-x265-params no-wpp=1` to prevent this.
- The command shows only the warnings of x265. Thus the first line of the statistics file always contains the log level for warnings. x265 does not read this value.
- FFmpeg can write an alpha channel with x265. The port cannot.
