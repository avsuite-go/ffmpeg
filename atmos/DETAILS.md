# Technical details

This module is a port of truehdd 0.8.0 with its libraries truehd 0.9.0 and oamd 0.1.3. The part for Dolby Digital Plus and the part for loudspeakers are ports of OpenJOC 0.23.0. The Rust version of these releases decides if the port is correct.

## Packages

| Package | Contents |
| --- | --- |
| `truehd` | The decoder `truehd_atmos` |
| `eac3` | The decoder `eac3_atmos` |
| `joc` | The calculation of the objects from the channels of Dolby Digital Plus (joint object coding) |
| `render` | The filter `atmosrender`, which converts the objects to channels for loudspeakers |
| `emdf` | The frames that contain the metadata. For TrueHD, their name is Evolution frames |
| `oamd` | The object audio metadata: the program, the positions, and the data for renderers |
| `damf` | The muxer `damf` for Dolby Atmos masters, and its codec `wrapped_atmos` |
| `cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of this module |

The decoder `truehd_atmos` uses the prediction filters and the tables of `avcodec/mlp` in the core module. `avcodec/mlp/export.go` makes them available. The decoder `eac3_atmos` uses the decoder of `avcodec/ac3`, and `avcodec/ac3/export.go` gives it the metadata of each frame.

## The decoder for TrueHD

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

## The decoder for Dolby Digital Plus

The stream has a usual mix for 5.1, 7.1 or 5.1.2, and a small quantity of data with factors. The decoder divides each channel into 64 frequency bands. For each band, it multiplies the channels by the factors and adds them. The result is up to 64 objects. The calculation cannot give exactly the original objects, because the stream does not contain them.

The program does not select this decoder automatically. Use `-c:a eac3_atmos` before `-i`. The samples have the format `fltp`. First are the channels for low frequencies, which come from the stream without a change, and then the objects. The frames have the metadata as an `*oamd.List`. If a stream has no objects, the decoder gives the usual channels.

- **Delay:** the filter bank has a delay of 577 samples. If the mix is 7.1, the delay is 1217 samples. The decoder removes the delay, thus the objects, the low frequencies, the metadata and the times agree.
- **Factors:** the rules of the ETSI standard and of the usual decoders for the change of the factors are different by one block of 64 samples. The decoder uses the rules of the usual decoders for a 7.1 mix, and also for a stream whose metadata does not obey the standard.
- **Speed:** the filter bank uses one inverse Fourier transform with 64 points for each block. The benchmark `BenchmarkDecode` measures 15 objects.
- **Errors:** if a frame has no factors, or incorrect factors, the decoder uses the last ones again.

The options are `drc_scale` and `target_level`, as for the decoder `eac3`. The default of `drc_scale` is 0. Thus the decoder does not change the levels.

## The loudspeakers

The filter `atmosrender` converts the output of the two decoders. The metadata of each object decides which loudspeakers have its sound.

| Option | Default | Meaning |
| --- | --- | --- |
| `layout` | `7.1.4` | The set of loudspeakers |
| `limiter` | `1` | Decrease the volume when the sum of the objects is too loud |

The option `layout` permits the layouts of FFmpeg with these channels: `FL`, `FR`, `FC`, `LFE`, `LFE2`, `BL`, `BR`, `SL`, `SR`, `TFL`, `TFR`, `TSL`, `TSR`, `TBL`, `TBR`, `WL` and `WR`. FFmpeg uses the names `7.1.6`, `9.1.4` and `9.1.6` for sets with other loudspeakers. In this filter, these names, `9.1` and `9.1.2` are the sets for Dolby Atmos. The wide loudspeakers are `WL` and `WR`, and the two loudspeakers above you are `TSL` and `TSR`.

- **Position:** an object is between two loudspeakers in each of the three directions: left to right, front to rear, and floor to ceiling. Thus up to eight loudspeakers have its sound. The power does not change.
- **Size:** a large object uses more loudspeakers. The filter calculates tables for this when the first large object occurs.
- **Limits:** the metadata can forbid some loudspeakers, or tell the filter to use only the nearest one.
- **Changes:** the metadata can change every 32 samples. The gains go linearly to the new values in the time that the metadata gives.
- **Limiter:** it needs the next 32 samples. The filter removes this delay from the output.
- **Low frequencies:** they go only to the channel `LFE`. If the layout does not have it, the filter removes them.

The filter does not support the intermediate spatial format, and ignores the divergence, the screen and the trim levels in the metadata.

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

`joc/stream_test.go` makes the streams for Dolby Digital Plus. The encoder of the core makes the channels, and the test adds random factors and random properties of the objects. These streams do not permit the decoder to add noise, thus the two decoders can give the same samples. To compare the result again, use a number from 0 to 4 for the arrangement of the channels:

```
go test ./atmos/joc -run StreamFile -args -stream stream.ec3 -kind 1
openjoc decode stream.ec3 -o reference --internal-base
OPENJOC_POINT_PANNING=objects openjoc render-joc stream.ec3 --layout 7.1.4 --dialnorm analog --drc disabled -o reference.caf
```

The objects are in `reference/diagnostics/reconstruction_rows`. They start with the delay of the filter bank. The difference must be less than 0.000002. The file `reference.caf` starts with the delay of the limiter. The difference must be less than 0.00001.

There is one intended difference. When a different program starts in the middle of a stream, OpenJOC starts the gains at zero again, but the filter continues with the last gains. If the limiter operates, small rounding differences can also become larger, because it has two states and selects one of them with a comparison.
