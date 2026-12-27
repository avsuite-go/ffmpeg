# Technical details

This module is a port of truehdd 0.8.0 with its libraries truehd 0.9.0 and oamd 0.1.3. The Rust version of these releases decides if the port is correct.

## Packages

| Package | Contents |
| --- | --- |
| `truehd` | The decoder `truehd_atmos` |
| `emdf` | The frames that contain the metadata. For TrueHD, their name is Evolution frames |
| `oamd` | The object audio metadata: the program, the positions, and the data for renderers |
| `damf` | The muxer `damf` for Dolby Atmos masters, and its codec `wrapped_atmos` |
| `cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of this module |

The decoder uses the prediction filters and the tables of `avcodec/mlp` in the core module. `avcodec/mlp/export.go` makes them available.

## The decoder

A TrueHD stream has up to four presentations. Each one is a complete mix.

| Option `-presentation` | Contents |
| --- | --- |
| 0 | Stereo |
| 1 | Up to 5.1 |
| 2 | Up to 7.1 |
| 3 (default) | Up to 16 channels: a bed for loudspeakers, and the objects |

If the stream does not have the presentation, the decoder uses the next smaller one. The program does not select this decoder automatically, because most programs cannot use objects. Use `-c:a truehd_atmos` before `-i`.

The samples have 24 bits in the format `s32`. If all channels are for loudspeakers, they have the usual order of a channel layout. If there are objects, the channels keep the order of the stream: first the bed, then the objects. The layout shows an object as an unknown channel.

The frames have the metadata as an `*oamd.List`. Not each frame has metadata. The state of the objects stays the same until the next update. Filters that change the time of the samples do not change the times in the metadata.

After an error, the decoder waits for the next major header. An incorrect payload with metadata does not stop the audio.

## Matrices

A substream with objects has up to 16 matrices. Their factors can change in each access unit, and the output shifts can change in each block. The decoder thus applies the matrices and the shifts to each block. The decoder of the core module applies them one time for each access unit, as FFmpeg does. This gives the same result for the streams of the usual encoders.

## The master

| File | Contents |
| --- | --- |
| `.atmos` | The list of the bed channels and of the objects, and the levels for smaller sets of loudspeakers |
| `.atmos.metadata` | The events. Each event has the time in samples and the properties that change |
| `.atmos.audio` | A CAF file with 24-bit samples |

The first two files are YAML files. The option `fps` sets the frame rate that other programs show with the times. It has no effect on the audio.

The muxer needs the metadata, thus its codec keeps the complete frame in the packet. Do not use a filter that changes the number of channels.

The muxer does not support metadata with more than one bed or with the intermediate spatial format, which is the same as in truehdd.

## Tests

The test streams of truehdd are not in this repository, because its authors cannot permit other persons to publish them. `truehd/stream_test.go` makes a stream with random parameters instead. It uses almost all parts of the syntax. The test compares checksums of the samples. We compared the samples for these checksums with the output of truehdd.

If you change the generator, compare the result again:

```
go test ./atmos/truehd -run StreamFile -args -stream stream.mlp -seed 1
truehdd decode --presentation 3 --output-path reference stream.mlp
ffmpeg-atmos -c:a truehd_atmos -i stream.mlp result.atmos
```

The files `reference.atmos.audio` and `result.atmos.audio` must be the same. The files with the metadata must also be the same.
