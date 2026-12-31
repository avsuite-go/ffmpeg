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
| Read video | 🟠 1.8× slower | 🟠 1.7× slower | – |
| Write video | 🔴 2.4× slower | 🔴 2.5× slower | – |
| Change video | 🟠 1.7× slower | 🔴 2.2× slower | – |
| Sound | 🟠 1.6× slower | 🟠 1.6× slower | – |
| Pictures | 🟢 1.3× faster | 🟢 1.5× faster | – |
| NVIDIA interface | – | – | ⚪ same |
| Vulkan interface | – | – | ⚪ same |

## One core

Each program can use only one processor core. Measured on 2026-12-27 to 2026-12-31: Intel Xeon virtual machine with AVX-512, 4 cores, Linux.

### Read video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 | 118 | 67 | 🟠 1.8× slower | 2.03 s | 3.57 s | 🟠 1.8× more |
| HEVC | 104 | 59 | 🟠 1.8× slower | 2.30 s | 4.05 s | 🟠 1.8× more |
| AV1 | 137 | 51 | 🔴 2.7× slower | 1.75 s | 4.67 s | 🔴 2.7× more |
| VP9 | 133 | 79 | 🟠 1.7× slower | 1.80 s | 3.04 s | 🟠 1.7× more |
| MPEG-2 | 350 | 240 | 🟠 1.5× slower | 0.69 s | 1.00 s | 🟠 1.5× more |
| VVC, 10 bits | 53 | 28 | 🟠 1.9× slower | 0.60 s | 1.13 s | 🟠 1.9× more |

### Write video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 (`libx264`, preset `medium`) | 8.8 | 2.4 | 🔴 3.7× slower | 5.45 s | 19.99 s | 🔴 3.7× more |
| H.264 (`libx264`, preset `veryfast`) | 25 | 6.6 | 🔴 3.8× slower | 4.85 s | 18.22 s | 🔴 3.8× more |
| MPEG-4 | 67 | 35 | 🟠 1.9× slower | 1.79 s | 3.38 s | 🟠 1.9× more |
| MPEG-2 | 74 | 40 | 🟠 1.8× slower | 1.63 s | 2.98 s | 🟠 1.8× more |
| Motion JPEG | 113 | 73 | 🟠 1.5× slower | 1.07 s | 1.64 s | 🟠 1.5× more |

### Change video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Make smaller, to 1280x720 | 561 | 454 | 🟠 1.2× slower | 0.43 s | 0.53 s | 🟠 1.2× more |
| Change to RGB | 669 | 376 | 🟠 1.8× slower | 0.36 s | 0.64 s | 🟠 1.8× more |
| Blur (`gblur`) | 194 | 110 | 🟠 1.8× slower | 0.62 s | 1.09 s | 🟠 1.8× more |
| Deinterlace (`yadif`) | 256 | 194 | 🟠 1.3× slower | 0.47 s | 0.62 s | 🟠 1.3× more |
| Full job: H.264 to smaller H.264 | 38 | 13 | 🔴 3.0× slower | 6.28 s | 18.70 s | 🔴 3.0× more |

### Sound

| Work | FFmpeg, × real time | Go, × real time | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read AAC | 976 | 800 | 🟠 1.2× slower | 0.61 s | 0.75 s | 🟠 1.2× more |
| Read MP3 | 814 | 642 | 🟠 1.3× slower | 0.74 s | 0.93 s | 🟠 1.3× more |
| Read FLAC | 939 | 713 | 🟠 1.3× slower | 0.64 s | 0.84 s | 🟠 1.3× more |
| Write AAC | 65 | 39 | 🟠 1.7× slower | 9.21 s | 15.22 s | 🟠 1.7× more |
| Write FLAC | 778 | 372 | 🔴 2.1× slower | 0.77 s | 1.61 s | 🔴 2.1× more |
| Change the sample rate | 1887 | 782 | 🔴 2.4× slower | 0.32 s | 0.77 s | 🔴 2.4× more |

### Pictures

| Work | ImageMagick, pictures/s | Go, pictures/s | Speed of the port | ImageMagick, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read JPEG | 50 | 37 | 🟠 1.3× slower | 0.60 s | 0.80 s | 🟠 1.3× more |
| Read PNG | 21 | 19 | 🟠 1.1× slower | 0.95 s | 1.07 s | 🟠 1.1× more |
| Write JPEG | 22 | 12 | 🟠 1.9× slower | 0.46 s | 0.87 s | 🟠 1.9× more |
| Write PNG | 1.3 | 2.6 | 🟢 1.9× faster | 1.49 s | 0.77 s | 🟢 1.9× less |
| Write WebP | 13 | 8.2 | 🟠 1.6× slower | 0.31 s | 0.49 s | 🟠 1.6× more |
| Make smaller, to 50% | 17 | 41 | 🟢 2.4× faster | 1.15 s | 0.48 s | 🟢 2.4× less |
| Blur | 3.1 | 14 | 🟢 4.6× faster | 3.23 s | 0.71 s | 🟢 4.6× less |
| Sharpen (`-unsharp`) | 4.4 | 14 | 🟢 3.3× faster | 2.30 s | 0.70 s | 🟢 3.3× less |
| Turn by 5 degrees | 3.0 | 4.2 | 🟢 1.4× faster | 3.33 s | 2.40 s | 🟢 1.4× less |
| Change brightness and saturation | 7.3 | 10 | 🟢 1.4× faster | 1.37 s | 0.96 s | 🟢 1.4× less |
| Change to the Lab color space | 3.5 | 2.0 | 🟠 1.7× slower | 1.43 s | 2.46 s | 🟠 1.7× more |

## Four cores

Each program can use all four processor cores. Measured on 2026-12-27 to 2026-12-31: Intel Xeon virtual machine with AVX-512, 4 cores, Linux.

### Read video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 | 291 | 186 | 🟠 1.6× slower | 2.40 s | 4.23 s | 🟠 1.8× more |
| HEVC | 276 | 148 | 🟠 1.9× slower | 2.38 s | 4.22 s | 🟠 1.8× more |
| AV1 | 240 | 113 | 🔴 2.1× slower | 2.12 s | 4.97 s | 🔴 2.3× more |
| VP9 | 305 | 199 | 🟠 1.5× slower | 1.94 s | 3.67 s | 🟠 1.9× more |
| MPEG-2 | 784 | 649 | 🟠 1.2× slower | 0.73 s | 1.11 s | 🟠 1.5× more |
| VVC, 10 bits | 124 | 64 | 🟠 1.9× slower | 0.83 s | 1.18 s | 🟠 1.4× more |

### Write video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 (`libx264`, preset `medium`) | 26 | 7.5 | 🔴 3.4× slower | 5.27 s | 19.24 s | 🔴 3.6× more |
| H.264 (`libx264`, preset `veryfast`) | 87 | 25 | 🔴 3.4× slower | 4.77 s | 17.86 s | 🔴 3.7× more |
| MPEG-4 | 171 | 90 | 🟠 1.9× slower | 1.79 s | 3.42 s | 🟠 1.9× more |
| MPEG-2 | 178 | 97 | 🟠 1.8× slower | 1.67 s | 3.05 s | 🟠 1.8× more |
| Motion JPEG | 369 | 147 | 🔴 2.5× slower | 1.11 s | 1.75 s | 🟠 1.6× more |

### Change video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Make smaller, to 1280x720 | 1311 | 727 | 🟠 1.8× slower | 0.49 s | 0.68 s | 🟠 1.4× more |
| Change to RGB | 1420 | 762 | 🟠 1.9× slower | 0.38 s | 0.67 s | 🟠 1.8× more |
| Blur (`gblur`) | 179 | 112 | 🟠 1.6× slower | 1.00 s | 1.09 s | ⚪ same |
| Deinterlace (`yadif`) | 625 | 194 | 🔴 3.2× slower | 0.49 s | 0.63 s | 🟠 1.3× more |
| Full job: H.264 to smaller H.264 | 132 | 49 | 🔴 2.7× slower | 6.34 s | 18.91 s | 🔴 3.0× more |

### Sound

| Work | FFmpeg, × real time | Go, × real time | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read AAC | 780 | 817 | ⚪ same | 1.63 s | 0.77 s | 🟢 2.1× less |
| Read MP3 | 630 | 648 | ⚪ same | 1.80 s | 0.95 s | 🟢 1.9× less |
| Read FLAC | 1760 | 716 | 🔴 2.5× slower | 0.87 s | 0.85 s | ⚪ same |
| Write AAC | 63 | 39 | 🟠 1.6× slower | 10.31 s | 15.37 s | 🟠 1.5× more |
| Write FLAC | 766 | 375 | 🔴 2.0× slower | 1.07 s | 1.63 s | 🟠 1.5× more |
| Change the sample rate | 1739 | 789 | 🔴 2.2× slower | 0.59 s | 0.78 s | 🟠 1.3× more |

### Pictures

| Work | ImageMagick, pictures/s | Go, pictures/s | Speed of the port | ImageMagick, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read JPEG | 50 | 45 | 🟠 1.1× slower | 0.60 s | 0.89 s | 🟠 1.5× more |
| Read PNG | 21 | 19 | 🟠 1.1× slower | 0.95 s | 1.08 s | 🟠 1.1× more |
| Write JPEG | 22 | 13 | 🟠 1.6× slower | 0.53 s | 0.90 s | 🟠 1.7× more |
| Write PNG | 1.4 | 6.7 | 🟢 4.9× faster | 1.52 s | 0.80 s | 🟢 1.9× less |
| Write WebP | 13 | 9.4 | 🟠 1.4× slower | 0.31 s | 0.50 s | 🟠 1.6× more |
| Make smaller, to 50% | 35 | 66 | 🟢 1.9× faster | 1.24 s | 0.52 s | 🟢 2.4× less |
| Blur | 7.5 | 34 | 🟢 4.5× faster | 3.55 s | 0.82 s | 🟢 4.3× less |
| Sharpen (`-unsharp`) | 9.7 | 35 | 🟢 3.6× faster | 2.66 s | 0.77 s | 🟢 3.5× less |
| Turn by 5 degrees | 8.0 | 14 | 🟢 1.8× faster | 3.44 s | 2.42 s | 🟢 1.4× less |
| Change brightness and saturation | 18 | 23 | 🟢 1.3× faster | 1.38 s | 1.02 s | 🟢 1.4× less |
| Change to the Lab color space | 8.6 | 7.3 | 🟠 1.2× slower | 1.54 s | 2.51 s | 🟠 1.6× more |

## Graphics card

The graphics card does the work, and the frames stay in its memory. PictureMagic does not use graphics cards. "Not possible" shows that the program cannot do the work with this graphics driver. Measured on 2026-12-27: NVIDIA RTX 5000 Ada Laptop, driver 596.58, Intel i9-13950HX, Windows.

### NVIDIA interface

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read H.264 | 735 | 738 | ⚪ same | 1.14 s | 0.88 s | 🟢 1.3× less |
| Read HEVC | 1161 | 1230 | ⚪ same | 1.42 s | 0.72 s | 🟢 2.0× less |
| Read AV1 | 826 | 963 | 🟢 1.2× faster | 0.84 s | 0.75 s | 🟢 1.1× less |
| Read H.264 and make it smaller | 745 | 755 | ⚪ same | 1.14 s | 0.97 s | 🟢 1.2× less |
| Read H.264 and write H.264 | not possible | 415 | – | – | 1.17 s | – |
| Read H.264 and write HEVC | not possible | 393 | – | – | 0.77 s | – |
| Read H.264 and write AV1 | not possible | 403 | – | – | 1.44 s | – |

### Vulkan interface

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read H.264 | 581 | 652 | 🟢 1.1× faster | 1.34 s | 1.73 s | 🟠 1.3× more |
| Read HEVC | 733 | 980 | 🟢 1.3× faster | 1.58 s | 1.36 s | 🟢 1.2× less |
| Read AV1 | 717 | 795 | 🟢 1.1× faster | 0.94 s | 1.17 s | 🟠 1.2× more |
| Read H.264 and make it smaller | 587 | 629 | ⚪ same | 1.45 s | 1.69 s | 🟠 1.2× more |
| Read H.264 and write H.264 | 531 | 524 | ⚪ same | 1.48 s | 1.08 s | 🟢 1.4× less |
| Read H.264 and write HEVC | 506 | 495 | ⚪ same | 1.53 s | 1.06 s | 🟢 1.4× less |
| Read H.264 and write AV1 | 595 | 556 | ⚪ same | 1.55 s | 0.91 s | 🟢 1.7× less |

[DETAILS.md](DETAILS.md) tells you how we measure, and how to bring this page up to date.
