# Dolby Atmos for ffmpeg-go

This module reads the sound objects of Dolby Atmos. An object is a sound with a position in the room, such as a helicopter that moves above you. The usual decoder gives only the 7.1 version of the same sound.

**Dolby Laboratories does not make or endorse this project.** Dolby and Dolby Atmos are trademarks of Dolby Laboratories.

## Status

- **Dolby TrueHD (Blu-ray discs):** the module gets the objects without a loss, and their positions.
- **Master files:** the module writes the objects to a Dolby Atmos master (`.atmos`). Many audio programs can open such a master.

These parts are not ready yet: Dolby Atmos in Dolby Digital Plus, as streaming services send it, and the conversion of the objects to a set of loudspeakers.

## Try it

Build the `ffmpeg` command with this module:

```
GOEXPERIMENT=simd go build -o ffmpeg-atmos ./atmos/cmd/ffmpeg
```

Convert the TrueHD sound of a film to a master:

```
./ffmpeg-atmos -c:a truehd_atmos -i film.mkv -map 0:a:0 film.atmos
```

This makes three files: `film.atmos`, `film.atmos.metadata` and `film.atmos.audio`. Keep them in the same directory.

## Licence

The licence is Apache 2.0, which is different from the licence of ffmpeg-go. The module is a port of [truehdd](https://github.com/truehdd/truehdd) by Rainbaby. [LICENSING.md](../LICENSING.md) tells you what this means for your product.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
