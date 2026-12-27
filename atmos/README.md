# Dolby Atmos for ffmpeg-go

This module reads the sound objects of Dolby Atmos. An object is a sound with a position in the room, such as a helicopter that moves above you. The usual decoders give only the 5.1 or 7.1 version of the same sound.

**Dolby Laboratories does not make or endorse this project.** Dolby and Dolby Atmos are trademarks of Dolby Laboratories.

## Status

- **Dolby TrueHD (Blu-ray discs):** the module gets the objects without a loss, and their positions.
- **Dolby Digital Plus (streaming services):** the module calculates the objects from the channels, and gets their positions.
- **Loudspeakers:** the module plays the objects on your set of loudspeakers, from stereo to 9.1.6.
- **Master files:** the module writes the objects to a Dolby Atmos master (`.atmos`). Many audio programs can open such a master.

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

Convert the Dolby Digital Plus sound of a film for a 5.1.4 set of loudspeakers:

```
./ffmpeg-atmos -c:a eac3_atmos -i film.mp4 -map 0:a:0 -af atmosrender=5.1.4 film.wav
```

## Licence

The licence is Apache 2.0, which is different from the licence of ffmpeg-go. The module is a port of [truehdd](https://github.com/truehdd/truehdd) by Rainbaby and of [OpenJOC](https://github.com/chyinan/OpenJOC) by chyinan. [LICENSING.md](../LICENSING.md) tells you what this means for your product.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
