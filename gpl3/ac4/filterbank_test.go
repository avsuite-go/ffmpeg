package ac4

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"
)

// noise returns random samples.
//
// Parameters:
//   - n: the number of samples.
func noise(n int) []float32 {
	r := rand.New(rand.NewPCG(1, 2))
	result := make([]float32, n)
	for i := range result {
		result[i] = float32(r.Float64()*2 - 1)
	}
	return result
}

// TestAnalysis compares the analysis with the formula of the standard.
func TestAnalysis(t *testing.T) {
	b, err := newFilterBank()
	if err != nil {
		t.Fatal(err)
	}
	samples := noise(filterLength)
	var s slot
	b.analyse(&s, samples)
	for band := range bandCount {
		want := complex128(0)
		for n := range filterLength {
			phase := math.Pi / 128 * (float64(band) + 0.5) * float64(2*(n%foldLength)-1)
			want += complex(float64(samples[filterLength-1-n])*float64(filterWindow[n]), 0) * cmplx.Exp(complex(0, phase))
		}
		if got := complex(float64(s.re[band]), float64(s.im[band])); cmplx.Abs(got-want) > 1e-5 {
			t.Fatalf("subband %d: got %v, want %v", band, got, want)
		}
	}
}

// TestFilterBank tests that the synthesis gives the samples back.
func TestFilterBank(t *testing.T) {
	b, err := newFilterBank()
	if err != nil {
		t.Fatal(err)
	}
	const frames, count = 6, 16
	samples := noise(frames*count*bandCount + filterLength)
	clear(samples[:filterLength-bandCount])
	output := make([]float32, frames*count*bandCount)
	var y synthesizer
	for f := range frames {
		slots := make([]slot, count)
		for i := range slots {
			b.analyse(&slots[i], samples[(f*count+i)*bandCount:])
		}
		y.synthesize(b, output[f*count*bandCount:][:count*bandCount], slots)
	}
	const delay = filterLength - bandCount + 1
	worst, sum := 0.0, 0.0
	for i := delay; i < len(output); i++ {
		d := math.Abs(float64(output[i] - samples[filterLength-bandCount+i-delay]))
		worst = max(worst, d)
		sum += d * d
	}
	if worst > 1e-3 {
		t.Fatalf("the largest difference is %g rms %g", worst, math.Sqrt(sum/float64(len(output))))
	}
}

// TestTransform compares the transform with the algorithm in the standard.
func TestTransform(t *testing.T) {
	const n = 128
	lines := noise(n)
	got := make([]float32, n)
	newTransforms().get(n).transform.Real(got, lines, 1)
	turn := func(k int) complex128 { return -cmplx.Exp(complex(0, 2*math.Pi*float64(8*k+1)/(16*n))) }
	var z [n / 2]complex128
	for i := range z {
		for k := range n / 2 {
			v := complex(float64(lines[n-2*k-1]), float64(lines[2*k])) * turn(k)
			z[i] += v * cmplx.Exp(complex(0, 4*math.Pi*float64(k*i)/n))
		}
		z[i] *= turn(i) / n
	}
	// These are the samples from the middle of the output.
	want := make([]float64, n)
	for i := range n / 4 {
		want[2*i], want[2*i+1] = real(z[i]), -imag(z[n/2-i-1])
		want[n/2+2*i], want[n/2+2*i+1] = real(z[n/4+i]), -imag(z[n/4-i-1])
	}
	for i := range got {
		if math.Abs(want[i]-float64(got[i])) > 1e-6 {
			t.Fatalf("sample %d: got %g, want %g", i, got[i], want[i])
		}
	}
}
