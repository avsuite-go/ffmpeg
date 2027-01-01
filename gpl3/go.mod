module github.com/avsuite-go/ffmpeg/gpl3

go 1.27.5

require (
	github.com/avsuite-go/ffmpeg v0.0.0
	github.com/avsuite-go/ffmpeg/gpl v0.0.0
	github.com/avsuite-go/kernels/base v0.0.0-20261227120216-6857dbf13264
	github.com/avsuite-go/kernels/ffmpeg v0.0.0-20261231142618-b02b27ea3b8d
)

require (
	github.com/avsuite-go/ffmpeg/gpu/nvidia v0.0.0 // indirect
	github.com/avsuite-go/ffmpeg/gpu/vulkan v0.0.0 // indirect
	github.com/avsuite-go/ffmpeg/x264 v0.0.0 // indirect
	github.com/avsuite-go/ffmpeg/x265 v0.0.0 // indirect
	github.com/avsuite-go/imagelibs/ass v0.0.0-20261231134845-738a677eae7b // indirect
	github.com/avsuite-go/imagelibs/freetype v0.0.0-20261231122245-7657f8ecefec // indirect
	github.com/avsuite-go/imagelibs/harfbuzz v0.0.0-20261231122245-7657f8ecefec // indirect
	github.com/avsuite-go/imagelibs/jxl v0.0.0-20261231174241-8c5ee782c6fa // indirect
	github.com/avsuite-go/imagelibs/lcms v0.0.0-20261231134845-738a677eae7b // indirect
	github.com/avsuite-go/imagelibs/openjpeg v0.0.0-20261231134845-738a677eae7b // indirect
	github.com/avsuite-go/imagelibs/webp v0.0.0-20261231174241-8c5ee782c6fa // indirect
	github.com/avsuite-go/kernels/dav1d v0.0.0-20261227120216-6857dbf13264 // indirect
	github.com/dunglas/httpsfv v1.1.1 // indirect
	github.com/kolesa-team/go-webp/v2 v2.1.0 // indirect
	github.com/pion/dtls/v3 v3.1.16 // indirect
	github.com/pion/logging v0.2.4 // indirect
	github.com/pion/transport/v5 v5.0.0 // indirect
	github.com/quic-go/qpack v0.6.0 // indirect
	github.com/quic-go/quic-go v0.66.0 // indirect
	github.com/quic-go/webtransport-go v0.14.0 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace (
	github.com/avsuite-go/ffmpeg => ../
	github.com/avsuite-go/ffmpeg/gpl => ../gpl
	github.com/avsuite-go/ffmpeg/gpu/nvidia => ../gpu/nvidia
	github.com/avsuite-go/ffmpeg/gpu/vulkan => ../gpu/vulkan
	github.com/avsuite-go/ffmpeg/x264 => ../x264
	github.com/avsuite-go/ffmpeg/x265 => ../x265
)
