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
| Read video | 🟠 1.6× slower | 🟠 1.5× slower | – |
| Write video | 🔴 2.2× slower | 🔴 2.3× slower | – |
| Change video | 🟠 1.6× slower | 🔴 2.0× slower | – |
| Sound | 🟠 1.6× slower | 🟠 1.6× slower | – |
| Pictures | 🟢 1.3× faster | 🟢 1.5× faster | – |
| NVIDIA interface | – | – | ⚪ same |
| Vulkan interface | – | – | ⚪ same |

## One core

Each program can use only one processor core. Measured on 2026-12-27 to 2027-01-01: Intel Xeon virtual machine with AVX-512, 4 cores, Linux.

### Read video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 | 111 | 64 | 🟠 1.7× slower | 2.17 s | 3.73 s | 🟠 1.7× more |
| HEVC | 78 | 58 | 🟠 1.3× slower | 3.09 s | 4.16 s | 🟠 1.3× more |
| AV1 | 86 | 46 | 🟠 1.9× slower | 2.76 s | 5.16 s | 🟠 1.9× more |
| VP9 | 133 | 79 | 🟠 1.7× slower | 1.80 s | 3.04 s | 🟠 1.7× more |
| MPEG-2 | 350 | 240 | 🟠 1.5× slower | 0.69 s | 1.00 s | 🟠 1.5× more |
| VVC, 10 bits | 53 | 28 | 🟠 1.9× slower | 0.60 s | 1.13 s | 🟠 1.9× more |

### Write video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 (`libx264`, preset `medium`) | 6.2 | 2.5 | 🔴 2.5× slower | 7.71 s | 19.31 s | 🔴 2.5× more |
| H.264 (`libx264`, preset `veryfast`) | 16 | 7.1 | 🔴 2.3× slower | 7.27 s | 16.77 s | 🔴 2.3× more |
| HEVC (`libx265`, preset `medium`) | 4.2 | 1.3 | 🔴 3.1× slower | 5.78 s | 18.00 s | 🔴 3.1× more |
| HEVC (`libx265`, preset `veryfast`) | 7.2 | 2.4 | 🔴 3.0× slower | 3.33 s | 9.99 s | 🔴 3.0× more |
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
| Full job: H.264 to smaller H.264 | 30 | 15 | 🔴 2.0× slower | 7.90 s | 15.56 s | 🔴 2.0× more |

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

Each program can use all four processor cores. Measured on 2026-12-27 to 2027-01-01: Intel Xeon virtual machine with AVX-512, 4 cores, Linux.

### Read video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 | 274 | 170 | 🟠 1.6× slower | 2.63 s | 4.80 s | 🟠 1.8× more |
| HEVC | 206 | 141 | 🟠 1.5× slower | 3.42 s | 4.79 s | 🟠 1.4× more |
| AV1 | 141 | 95 | 🟠 1.5× slower | 3.65 s | 6.45 s | 🟠 1.8× more |
| VP9 | 305 | 199 | 🟠 1.5× slower | 1.94 s | 3.67 s | 🟠 1.9× more |
| MPEG-2 | 784 | 649 | 🟠 1.2× slower | 0.73 s | 1.11 s | 🟠 1.5× more |
| VVC, 10 bits | 124 | 64 | 🟠 1.9× slower | 0.83 s | 1.18 s | 🟠 1.4× more |

### Write video

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| H.264 (`libx264`, preset `medium`) | 16 | 8.4 | 🔴 2.0× slower | 8.37 s | 18.12 s | 🔴 2.2× more |
| H.264 (`libx264`, preset `veryfast`) | 57 | 28 | 🔴 2.0× slower | 7.20 s | 15.86 s | 🔴 2.2× more |
| HEVC (`libx265`, preset `medium`) | 16 | 5.1 | 🔴 3.1× slower | 5.77 s | 17.84 s | 🔴 3.1× more |
| HEVC (`libx265`, preset `veryfast`) | 25 | 8.7 | 🔴 2.9× slower | 3.37 s | 9.98 s | 🔴 3.0× more |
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
| Full job: H.264 to smaller H.264 | 95 | 53 | 🟠 1.8× slower | 9.05 s | 17.42 s | 🟠 1.9× more |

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

The graphics card does the work, and the frames stay in its memory. PictureMagic does not use graphics cards. "Not possible" shows that the program cannot do the work with this graphics driver. Measured on 2026-12-31: NVIDIA RTX 5000 Ada Laptop, driver 621.47, Intel i9-13950HX, Windows.

### NVIDIA interface

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read H.264 | 774 | 775 | ⚪ same | 0.86 s | 0.77 s | 🟢 1.1× less |
| Read HEVC | 1262 | 1289 | ⚪ same | 1.05 s | 0.77 s | 🟢 1.4× less |
| Read AV1 | 865 | 975 | 🟢 1.1× faster | 0.67 s | 0.62 s | ⚪ same |
| Read H.264 and make it smaller | 710 | 734 | ⚪ same | 1.50 s | 1.12 s | 🟢 1.3× less |
| Read H.264 and write H.264 | 401 | 404 | ⚪ same | 1.45 s | 1.62 s | 🟠 1.1× more |
| Read H.264 and write HEVC | 387 | 393 | ⚪ same | 1.73 s | 1.25 s | 🟢 1.4× less |
| Read H.264 and write AV1 | 428 | 426 | ⚪ same | 1.59 s | 1.31 s | 🟢 1.2× less |

### Vulkan interface

| Work | FFmpeg, frames/s | Go, frames/s | Speed of the port | FFmpeg, CPU time | Go, CPU time | CPU time of the port |
| --- | ---: | ---: | --- | ---: | ---: | --- |
| Read H.264 | 526 | 628 | 🟢 1.2× faster | 2.22 s | 1.53 s | 🟢 1.4× less |
| Read HEVC | 876 | 1040 | 🟢 1.2× faster | 1.34 s | 1.44 s | ⚪ same |
| Read AV1 | 777 | 880 | 🟢 1.1× faster | 0.89 s | 1.02 s | 🟠 1.1× more |
| Read H.264 and make it smaller | 555 | 620 | 🟢 1.1× faster | 1.94 s | 1.81 s | ⚪ same |
| Read H.264 and write H.264 | 605 | 545 | 🟠 1.1× slower | 1.77 s | 1.03 s | 🟢 1.7× less |
| Read H.264 and write HEVC | 531 | 508 | ⚪ same | 1.58 s | 1.03 s | 🟢 1.5× less |
| Read H.264 and write AV1 | 558 | 546 | ⚪ same | 1.75 s | 0.95 s | 🟢 1.8× less |

[DETAILS.md](DETAILS.md) tells you how we measure, and how to bring this page up to date.
