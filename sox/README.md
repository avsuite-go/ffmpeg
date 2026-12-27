# SoX for Go

This module is a port of [SoX](https://codeberg.org/sox_ng/sox_ng), the audio tool, to the Go language. It adds effects to a sound: filters, echoes, reverb, volume changes, speed and pitch changes, noise reduction, cuts, fades and more. It also changes the sample rate, measures sounds, and draws their frequencies in a picture. The usual build needs no C compiler and no separate programs.

**This is not the official SoX project.** The SoX project does not make or endorse it.

## Status

The port has all 69 effects. They give the same sound as the C version. The [list of effects](PARITY.md) shows which ones are ready. The `sox` command and the file formats come next.

## Use it in a program

Name the effects as you do on the command line of SoX:

```go
import (
	"github.com/avsuite-go/ffmpeg/sox/effect"
	_ "github.com/avsuite-go/ffmpeg/sox/effect/all"
)

chain, err := effect.NewChain(effect.Signal{Rate: 44100, Channels: 2, Length: effect.UnknownLength}, effect.Config{})
err = chain.Add("bass", "+6")
err = chain.Add("fade", "0.5")
err = chain.Run(source, destination)
```

## Use external plugins

The effect `ladspa` uses audio plugins of other projects. These plugins are C libraries, so the usual build does not include the effect. To add it, install a C compiler and build your program with one more option:

```sh
CGO_ENABLED=1 go build -tags ffplugins
```

The effect then finds the plugins that are installed on a Linux or macOS computer:

```go
err = chain.Add("ladspa", "-r", "amp", "amp_mono", "0.5")
```

## Licence

The licence is the GPL, version 2 or later. A program that includes this module must follow it. The other parts of ffmpeg-go do not need this module.

The [Dolby noise reduction for tapes](dolby/README.md) is a separate module with the GPL, version 2 only.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
