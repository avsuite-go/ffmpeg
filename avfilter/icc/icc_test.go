// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

package icc_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/filtertest"
)

// TestFilters makes profiles and finds their colors.
func TestFilters(t *testing.T) {
	const film = "iccgen=color_primaries=film:color_trc=linear,"
	for graph, want := range map[string]avutil.Color{
		film + "iccdetect": {Primaries: avutil.PrimariesFilm, Transfer: avutil.TransferLinear},
		film + "setparams=color_primaries=bt709:color_trc=bt709,iccdetect=force=0": {Primaries: avutil.PrimariesBT709, Transfer: avutil.TransferBT709},
		film + "setparams=color_primaries=bt709:color_trc=bt709,iccdetect":         {Primaries: avutil.PrimariesFilm, Transfer: avutil.TransferLinear},
		film + "iccgen=color_primaries=bt2020:color_trc=bt709,iccdetect":           {Primaries: avutil.PrimariesFilm, Transfer: avutil.TransferLinear},
		film + "iccgen=color_primaries=bt2020:color_trc=bt709:force=1,iccdetect":   {Primaries: avutil.PrimariesBT2020, Transfer: avutil.TransferBT709},
		"setparams=color_primaries=smpte432:color_trc=bt709,iccgen,iccdetect":      {Primaries: avutil.PrimariesSMPTE432, Transfer: avutil.TransferBT709},
	} {
		g, sink, err := filtertest.NewGraph("testsrc2=s=16x16:d=0.1,format=gbrp,"+graph, avfilter.Formats{})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := sink.Read()
		if err != nil {
			t.Fatalf("%s: %v", graph, err)
		}
		if _, found := avutil.FindFrameData[avcodec.FrameICCProfile](frame.SideData); !found {
			t.Errorf("%s: no profile", graph)
		}
		if c := frame.Color; c.Primaries != want.Primaries || c.Transfer != want.Transfer {
			t.Errorf("%s: got %v and %v, not %v and %v", graph, c.Primaries, c.Transfer, want.Primaries, want.Transfer)
		}
		frame.Release()
		g.Close()
	}
}
