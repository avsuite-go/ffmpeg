module github.com/avsuite-go/ffmpeg/gpl3

go 1.27.0

require (
	github.com/avsuite-go/ffmpeg v0.0.0
	github.com/avsuite-go/ffmpeg/gpl v0.0.0
	github.com/avsuite-go/ffmpeg/gpu/nvidia v0.0.0
	github.com/avsuite-go/ffmpeg/gpu/vulkan v0.0.0
	github.com/avsuite-go/ffmpeg/x264 v0.0.0
)

replace (
	github.com/avsuite-go/ffmpeg => ../
	github.com/avsuite-go/ffmpeg/gpl => ../gpl
	github.com/avsuite-go/ffmpeg/gpu/nvidia => ../gpu/nvidia
	github.com/avsuite-go/ffmpeg/gpu/vulkan => ../gpu/vulkan
	github.com/avsuite-go/ffmpeg/x264 => ../x264
)
