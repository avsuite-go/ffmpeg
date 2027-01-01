# GOEXPERIMENT=simd enables Go's vector package. Without it, the program has only the assembly code and is slower.
export GOEXPERIMENT ?= simd
export CGO_ENABLED ?= 0
comma := ,
# "make ASM=0" removes the assembly code.
ifeq ($(ASM),0)
TAGS := purego
endif
# "make PLUGINS=1" adds the effects that use plugins of other projects. It needs a C compiler.
ifeq ($(PLUGINS),1)
TAGS := $(if $(TAGS),$(TAGS)$(comma))ffplugins
CGO_ENABLED := 1
endif
ifneq ($(TAGS),)
export GOFLAGS += -tags=$(TAGS)
endif

MODULES   := $(shell go list -m -f '{{.Dir}}/...')
REFERENCE := $(CURDIR)/.reference
SOX       := $(CURDIR)/.reference-sox
X264      := $(CURDIR)/.reference-x264
X265      := $(CURDIR)/.reference-x265

.PHONY: speed build test test-reference test-sox test-plugins test-x264 test-x265 bench reference sox-reference x264-reference x265-reference parity

build:
	go build $(MODULES)

test:
	go vet $(MODULES)
	go test $(MODULES)

# Compare the port with the C version of FFmpeg.
test-reference: reference
	FFMPEG_REFERENCE=$(REFERENCE)/bin/ffmpeg go test $(MODULES)

# Compare the effects with the C version of SoX.
test-sox: sox-reference
	SOX_REFERENCE=$(SOX)/bin/sox_ng go test ./sox/... ./sox/dolby/...

# Compare the effects that use plugins with the C version of SoX.
test-plugins: sox-reference
	CGO_ENABLED=1 SOX_REFERENCE=$(SOX)/bin/sox_ng go test -tags ffplugins ./sox/effect/ladspa

# Compare the encoder with the C version of x264.
test-x264: x264-reference
	X264_REFERENCE=$(X264)/bin/ffmpeg go test ./x264/...

# Compare the encoder with the C version of x265.
test-x265: x265-reference
	X265_REFERENCE=$(X265)/bin/ffmpeg go test ./x265/...

bench:
	go test -run '^$$' -bench . $(MODULES)

# Build the C version of FFmpeg. This occurs only one time.
reference:
	scripts/build-reference.sh $(REFERENCE)

# Build the C version of SoX. This occurs only one time.
sox-reference:
	scripts/build-sox-reference.sh $(SOX)

# Build the C version of FFmpeg with x264. This occurs only one time.
x264-reference:
	scripts/build-x264-reference.sh $(X264)

# Build the C version of FFmpeg with x265. This occurs only one time.
x265-reference:
	scripts/build-x265-reference.sh $(X265)

# Check parity/components.csv and show the parity report.
parity:
	go run ./tools/cmd/parity check
	go run ./tools/cmd/parity summary

# Write the speed dashboard again from speed/results.csv. speed/DETAILS.md tells you how to measure.
speed:
	go run ./tools/cmd/speed render
