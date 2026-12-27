# Speed dashboard

This page compares the speed of the Go ports with the speed of the original programs: FFmpeg and ImageMagick. Both programs do the same work on the same computer.

| Mark | Meaning |
| --- | --- |
| 🟢 | The port is more than 10% better |
| ⚪ | The difference is 10% or less |
| 🟠 | The port is worse, but by less than two times |
| 🔴 | The port is two times worse, or more |

**Speed** is the work in each second. More is better. **CPU time** is the time that all processor cores together need for the full work. Less is better.

## Summary

This is the mean speed of the port in each group, compared with the original.

| Work | One core | Four cores | Graphics card |
| --- | --- | --- | --- |
| Read video | 🟠 1.7× slower | 🟠 1.5× slower | – |

## One core

Each program can use only one processor core. Measured on 2026-12-27: Intel Xeon (Sapphire Rapids or newer), 4 cores, Linux.

### Read video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 | 145 | 73 | 🟠 2.0× slower | 1.65 s | 3.29 s | 🟠 2.0× more |
| MPEG-2 | 349 | 241 | 🟠 1.4× slower | 0.69 s | 0.99 s | 🟠 1.4× more |

## Four cores

Each program can use all four processor cores. Measured on 2026-12-27: Intel Xeon (Sapphire Rapids or newer), 4 cores, Linux.

### Read video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 | 386 | 207 | 🟠 1.9× slower | 1.78 s | 3.47 s | 🟠 1.9× more |
| MPEG-2 | 789 | 652 | 🟠 1.2× slower | 0.73 s | 1.11 s | 🟠 1.5× more |

[DETAILS.md](DETAILS.md) tells you how we measure, and how to bring this page up to date.
