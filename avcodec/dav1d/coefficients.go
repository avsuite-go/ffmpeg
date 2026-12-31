// dav1d, coefficients
// Copyright © 2018-2021, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

// Ported to Go from src/recon_tmpl.c in dav1d 1.6.0.

package dav1d

// Each element of a list of tokens has the largest value that a token in the bitstream can have in bits 0 to 5. Bits 6 and 7 have the
// same value with a maximum of 3.
const (
	tokenUnit  = 0x41
	largeToken = 3 << 6
	longToken  = 15 // A larger value has more bits in the stream.
)

// tokenList has the tokens around the current coefficient. The next columns and rows have the value zero.
type tokenList [32 * (32 + 2)]uint8

// golomb decodes a number with an Exp-Golomb code.
func (r *symbolReader) golomb() uint32 {
	n := 0
	for !r.evenBit() && n < 32 {
		n++
	}
	v := uint32(1)
	for range n {
		v = v<<1 + uint32(number(r.evenBit()))
	}
	return v - 1
}

// skipContext returns the context for the element that tells if a transform has no coefficients.
//
// Parameters:
//   - size: the size of the transform.
//   - above, left: the values for the adjacent transforms.
//   - chroma: true for a plane with chroma.
func (t *tileReader) skipContext(size uint8, above, left []uint8, chroma bool) int {
	d, extent := &transformDimensions[size], &blockExtents[t.block.size]
	if chroma {
		isOther := func(list []uint8) int {
			for _, v := range list {
				if v != noCoefficients {
					return 1
				}
			}
			return 0
		}
		smaller := func(log2 uint8, small int) uint8 {
			if log2 > 0 {
				return log2 - uint8(small)
			}
			return 0
		}
		isPart := smaller(extent.log2Width, t.smallX) > d.log2Width || smaller(extent.log2Height, t.smallY) > d.log2Height
		return 7 + 3*number(isPart) + isOther(above) + isOther(left)
	}
	if extent.log2Width == d.log2Width && extent.log2Height == d.log2Height {
		return 0
	}
	var a, l uint8
	for _, v := range above {
		a |= v
	}
	for _, v := range left {
		l |= v
	}
	return int(skipContexts[min(a&0x3f, 4)][min(l&0x3f, 4)])
}

// signContext returns the context for the sign of the mean coefficient.
//
// Parameters:
//   - above, left: the values for the adjacent transforms.
func signContext(above, left []uint8) int {
	n := -len(above) - len(left)
	for _, v := range above {
		n += int(v >> 6)
	}
	for _, v := range left {
		n += int(v >> 6)
	}
	return compare1(n)
}

// compare1 returns 0 for zero, 1 for a negative number and 2 for a positive number.
//
// Parameters:
//   - n: the number.
func compare1(n int) int { return number(n != 0) + number(n > 0) }

// readKind reads the type of a transform for the luma samples.
//
// Parameters:
//   - d: the size of the transform.
func (t *tileReader) readKind(d *transformDimension) uint8 {
	b, m := t.block, &t.model.modes
	if b.intra {
		mode := b.mode
		if mode == modeFilter {
			mode = filterModeOf[b.angle]
		}
		if t.header.fewTransforms || d.least == size16x16 {
			return transformSets[t.symbols.symbol(m.intraTypes5[d.least][mode][:], 4)]
		}
		return transformSets[5+t.symbols.symbol(m.intraTypes7[d.least][mode][:], 6)]
	}
	switch {
	case t.header.fewTransforms || d.most == size32x32:
		if t.symbols.adaptiveBit(&m.interTypes2[d.least]) {
			return cosineCosine
		}
		return identityIdentity
	case d.least == size16x16:
		return transformSets[12+t.symbols.symbol(m.interTypes12[:], 11)]
	}
	return transformSets[24+t.symbols.symbol(m.interTypes16[d.least][:], 15)]
}

// kindOf returns the type of a transform. The bitstream contains it only for some transforms.
//
// Parameters:
//   - d: the size of the transform.
//   - plane: the plane.
//   - lumaKind: the type of the transform for the luma samples in the same position. It is only for a block with motion.
func (t *tileReader) kindOf(d *transformDimension, plane int, lumaKind uint8) uint8 {
	b := t.block
	switch {
	case t.header.segments.lossless[b.segment]:
		return walshWalsh
	case int(d.most)+number(b.intra) >= size64x64:
		return cosineCosine
	case plane > 0 && b.intra:
		return chromaTransforms[b.chromaMode]
	case plane > 0:
		switch {
		case d.most == size32x32 && lumaKind != identityIdentity,
			d.least == size16x16 && lumaKind >= sineIdentity && lumaKind <= identityFlip:
			return cosineCosine
		}
		return lumaKind
	case t.header.segments.quantizers[b.segment] == 0:
		return cosineCosine
	}
	return t.readKind(d)
}

// readLast reads the index of the last coefficient that is not zero.
//
// Parameters:
//   - log2: the logarithm of the number of coefficients, minus 4.
//   - context: the context for the size and for the plane.
//   - chroma: 1 for a plane with chroma.
//   - line: 1 if the class is not [classSquare].
func (t *tileReader) readLast(log2, context, chroma, line int) int {
	m := &t.model.coefficients
	var list []uint16
	switch log2 {
	case 0:
		list = m.ends16[chroma][line][:]
	case 1:
		list = m.ends32[chroma][line][:]
	case 2:
		list = m.ends64[chroma][line][:]
	case 3:
		list = m.ends128[chroma][line][:]
	case 4:
		list = m.ends256[chroma][line][:]
	case 5:
		list = m.ends512[chroma][:]
	default:
		list = m.ends1024[chroma][:]
	}
	last := t.symbols.symbol(list, 4+log2)
	if last <= 1 {
		return last
	}
	n := last - 2
	high := number(t.symbols.adaptiveBit(&m.endBits[context][n]))
	return (high|2)<<uint(n) | t.symbols.bits(n)
}

// tokenContexts is the number of contexts for the tokens. A line has fewer contexts.
const tokenContexts = 26

// magnitudeContext returns the part of the context for a large token that comes from the adjacent tokens.
//
// Parameters:
//   - sum: the sum of the tokens.
func magnitudeContext(sum int) int {
	if sum > 12 {
		return 6
	}
	return (sum + 1) >> 1
}

// readTokens reads the tokens after the first coefficient. It writes them in the list of coefficients with the position of the
// subsequent coefficient that is not zero. It returns the position of the first coefficient in this chain, and the token for the
// mean coefficient.
//
// Parameters:
//   - coefficients: receives the tokens.
//   - size: the size of the transform.
//   - kind: the type of the transform.
//   - last: the index of the last coefficient that is not zero. It is more than zero.
//   - context: the context for the size and for the plane.
//   - chroma: 1 for a plane with chroma.
func (t *tileReader) readTokens(coefficients []int32, size, kind uint8, last, context, chroma int) (next, mean int) {
	d := &transformDimensions[size]
	log2Width, log2Height := uint(min(d.log2Width, size32x32)), uint(min(d.log2Height, size32x32))
	m, r := &t.model.coefficients, &t.symbols
	large := &m.largeTokens[min(d.context, 3)][chroma]
	ends := int(1) << (log2Width + log2Height)

	first := 1 + number(last > 2*ends) + number(last > 4*ends)
	token := r.symbol(m.lastTokens[context][first][:], 2) + 1
	if transformClasses[kind] == classSquare {
		stride := 4 << log2Height
		levels := t.tokens[:stride*(4<<log2Width+2)]
		clear(levels)
		s := &t.squareTokens
		s.reader, s.coefficients, s.levels, s.steps = r, coefficients, levels, squareSteps[size][:last+1]
		s.small, s.large, s.stride, s.next = &m.tokens[context], large, stride, 0
		return s.read(token)
	}
	shift, vertical := log2Height+2, uint(0)
	if transformClasses[kind] == classVertical {
		shift, vertical = log2Width+2, log2Height+2
	}
	clear(t.tokens[:lineStride*(1<<shift+2)])
	return readLines(r, coefficients, &t.tokens, last, shift, vertical, &m.lineTokens[context], large, token)
}

// squareStep describes one coefficient of a transform of [classSquare] in the order of the bitstream. The assembly code uses the order
// of the fields.
type squareStep struct {
	position uint16
	context  uint8 // The part of the context for a token that comes from the position.
	large    uint8 // The part of the context for a large token that comes from the position.
}

// squareSteps gives the coefficients for each size of a transform.
var squareSteps = func() (steps [transformSizes][]squareStep) {
	for size, order := range scanOrders {
		offsets := &tokenOffsets[0]
		if size >= size4x8 {
			offsets = &tokenOffsets[1+size&1]
		}
		height := min(4*int(transformDimensions[size].height), 32)
		steps[size] = make([]squareStep, len(order))
		for i, position := range order {
			x, y := int(position)/height, int(position)%height
			s := squareStep{position: position, context: offsets[min(y, 4)][min(x, 4)], large: 7}
			if x|y > 1 {
				s.large = 14
			}
			steps[size][i] = s
		}
	}
	return steps
}()

// squareTokens reads the tokens of a transform of [classSquare]. The assembly code uses the order of the fields.
type squareTokens struct {
	reader       *symbolReader
	index        int          // The index in steps of the subsequent coefficient.
	next         int          // The position of the last coefficient that is not zero.
	stride       int          // The length of a column.
	coefficients []int32      // Receives the tokens.
	levels       []uint8      // Memory for the tokens. It contains zeros. It has two columns more than the transform.
	steps        []squareStep // The coefficients, up to the last one that is not zero.
	small        *[tokenContexts][4]uint16
	large        *[21][4]uint16
}

// read reads all tokens. Refer to readTokens for the results.
//
// Parameters:
//   - token: the last token, with a maximum of 3.
func (s *squareTokens) read(token int) (next, mean int) {
	last := s.steps[len(s.steps)-1]
	s.put(int(last.position), int(last.large), token)
	for s.index = len(s.steps) - 2; s.index > 0; s.index-- {
		if s.readFast(); s.index == 0 {
			break
		}
		step := s.steps[s.index]
		position := int(step.position)
		around := s.levels[position : position+2*s.stride+1]
		sum := s.near(position) + int(around[2]) + int(around[2*s.stride])
		context := int(step.context) + min((sum+64)>>7, 4)
		if token := s.reader.symbol(s.small[context][:], 3); token > 0 {
			s.put(position, int(step.large)+magnitudeContext(s.near(position)&63), token)
		}
	}
	if mean = s.reader.symbol(s.small[0][:], 3); mean == 3 {
		mean = s.reader.largeToken(&s.large[magnitudeContext(s.near(0)&63)])
	}
	return s.next, mean
}

// near returns the sum of the levels of the three nearest coefficients.
//
// Parameters:
//   - position: the position of the coefficient.
func (s *squareTokens) near(position int) int {
	around := s.levels[position : position+s.stride+2]
	return int(around[1]) + int(around[s.stride]) + int(around[s.stride+1])
}

// put keeps a token that is not zero. It reads the other part of a large token.
//
// Parameters:
//   - position: the position of the coefficient.
//   - context: the context for a large token.
//   - token: the token, with a maximum of 3.
func (s *squareTokens) put(position, context, token int) {
	level := token * tokenUnit
	if token == 3 {
		token = s.reader.largeToken(&s.large[context])
		level = token + largeToken
	}
	s.levels[position] = uint8(level)
	s.coefficients[position] = int32(token<<11 | s.next)
	s.next = position
}

// lineStride is the distance between two lines in the list of tokens, for the classes other than [classSquare].
const lineStride = 16

// readLines is the version of readTokens for the classes other than [classSquare].
//
// Parameters:
//   - r: the reader.
//   - coefficients: receives the tokens.
//   - levels: memory for the tokens. It contains zeros.
//   - last: the index of the last coefficient that is not zero.
//   - shift: the logarithm of the number of lines.
//   - vertical: the logarithm of the distance between two lines in the list of coefficients, or zero for a distance of one.
//   - small, large: the probabilities.
//   - token: the last token, with a maximum of 3.
func readLines(r *symbolReader, coefficients []int32, levels *tokenList, last int, shift, vertical uint,
	small *[15][4]uint16, large *[21][4]uint16, token int) (next, mean int) {
	mask := 1<<shift - 1
	// locate returns the position of a coefficient.
	locate := func(i int) int {
		if vertical == 0 {
			return i
		}
		return i&mask<<vertical | i>>shift
	}
	level := token * tokenUnit
	if token == 3 {
		context := 7
		if last>>shift != 0 {
			context = 14
		}
		token = r.largeToken(&large[context])
		level = token + largeToken
	}
	next = locate(last)
	coefficients[next] = int32(token << 11)
	levels[last&mask*lineStride+last>>shift] = uint8(level)
	for i := last - 1; i >= 0; i-- {
		y := i >> shift
		around := levels[i&mask*lineStride+y:][:lineStride+1]
		near := int(around[1]) + int(around[lineStride]) + int(around[2])
		sum := near + int(around[3]) + int(around[4])
		context := min(y, 2) * 5
		if sum > 512 {
			context += 4
		} else {
			context += (sum + 64) >> 7
		}
		token := r.symbol(small[context][:], 3)
		if token == 0 {
			continue
		}
		level := token * tokenUnit
		if token == 3 {
			context := magnitudeContext(near & 63)
			switch {
			case i == 0:
			case y > 0:
				context += 14
			default:
				context += 7
			}
			token = r.largeToken(&large[context])
			level = token + largeToken
		}
		if i == 0 {
			mean = token
			break
		}
		around[0] = uint8(level)
		position := locate(i)
		coefficients[position] = int32(token<<11 | next)
		next = position
	}
	return next, mean
}

// readCoefficients reads the coefficients of a transform and multiplies them by the quantizer. It adds the result to the current row
// of the tile. It returns the type of the transform.
//
// Parameters:
//   - size: the size of the transform.
//   - plane: the plane.
//   - above, left: the values for the adjacent transforms. The function replaces them. The lists can go past the end of the frame.
//   - visibleX, visibleY: the size of the part in the frame, in units of 4 samples.
//   - lumaKind: the type of the transform for the luma samples in the same position. It is only for a block with motion.
func (t *tileReader) readCoefficients(size uint8, plane int, above, left []uint8, visibleX, visibleY int, lumaKind uint8) uint8 {
	d := &transformDimensions[size]
	above, left = above[:d.width], left[:d.height]
	chroma := number(plane > 0)
	context := t.skipContext(size, above, left, plane > 0)
	var kind, state uint8
	last := -1
	if t.symbols.adaptiveBit(&t.model.coefficients.isZero[d.context][context]) {
		state = noCoefficients
		if t.header.segments.lossless[t.block.segment] {
			kind = walshWalsh
		}
	} else {
		kind = t.kindOf(d, plane, lumaKind)
		log2 := int(min(d.log2Width, size32x32) + min(d.log2Height, size32x32))
		context := int(d.context)*2 + chroma
		last = t.readLast(log2, context, chroma, number(transformClasses[kind] != classSquare))
		coefficients := t.row.coefficients.next(16 << uint(log2))
		var next, mean int
		if last > 0 {
			next, mean = t.readTokens(coefficients, size, kind, last, context, chroma)
		} else if mean = t.symbols.symbol(t.model.coefficients.lastTokens[context][0][:], 2) + 1; mean == 3 {
			mean = t.symbols.largeToken(&t.model.coefficients.largeTokens[min(d.context, 3)][chroma][0])
		}
		state = t.scale(coefficients, size, plane, kind, next, mean, signContext(above, left))
	}
	fill(above[:min(len(above), visibleX)], state)
	fill(left[:min(len(left), visibleY)], state)
	t.row.residues = append(t.row.residues, residue{int16(last), kind})
	return kind
}

// scale reads the signs and the long tokens, and multiplies the tokens by the quantizer. It returns the state for the contexts of
// later transforms.
//
// Parameters:
//   - coefficients: the tokens. Refer to readTokens.
//   - size: the size of the transform.
//   - plane: the plane.
//   - kind: the type of the transform.
//   - next: the position of the first coefficient after the mean, or zero.
//   - mean: the token of the mean coefficient.
//   - context: the context for the sign of the mean coefficient.
func (t *tileReader) scale(coefficients []int32, size uint8, plane int, kind uint8, next, mean, context int) uint8 {
	quantizers := &t.quantizers[t.block.segment][plane]
	s := &t.signedTokens
	s.reader, s.coefficients, s.next, s.sum, s.weights = &t.symbols, coefficients, next, 0, nil
	if kind < identityIdentity {
		s.weights = t.matrices[size][plane]
	}
	s.shift = uint32(max(int(transformDimensions[size].context), 2) - 2)
	s.most = uint32(1)<<uint(t.sequence.depth+7) - 1

	state := uint8(1 << 6)
	if mean != 0 {
		isNegative := t.symbols.adaptiveBit(&t.model.modes.meanSigns[number(plane > 0)][context])
		if state = 2 << 6; isNegative {
			state = 0
		}
		s.quantizer = uint32(quantizers[0])
		s.put(0, uint32(mean), isNegative)
	}
	s.quantizer = uint32(quantizers[1])
	s.read()
	return uint8(min(s.sum, 63)) | state
}

// signedTokens reads the signs of the tokens and multiplies the tokens by the quantizer. The assembly code uses the order of the
// fields.
type signedTokens struct {
	reader       *symbolReader
	coefficients []int32 // The tokens. Refer to readTokens.
	next         int     // The position of the subsequent token, or zero.
	quantizer    uint32
	shift        uint32
	most         uint32  // The largest positive result.
	sum          uint32  // The sum of the tokens.
	weights      []uint8 // The factors for the quantizer, or nil. A factor of 32 has no effect.
}

// read calculates all coefficients in the chain that starts at the field next.
func (s *signedTokens) read() {
	for s.next != 0 {
		if s.weights == nil {
			if s.readFast(); s.next == 0 {
				return
			}
		}
		position := s.next
		packed := uint32(s.coefficients[position])
		s.next = int(packed & 0x7ff)
		s.put(position, packed>>11, s.reader.evenBit())
	}
}

// put reads the additional bits of a long token, and writes the coefficient.
//
// Parameters:
//   - position: the position of the coefficient.
//   - token: the token.
//   - isNegative: the sign.
func (s *signedTokens) put(position int, token uint32, isNegative bool) {
	quantizer := s.quantizer
	if s.weights != nil {
		quantizer = (quantizer*uint32(s.weights[position]) + 16) >> 5
	}
	if token == longToken {
		token = (s.reader.golomb() + longToken) & 0xfffff
	}
	v := int32(min(quantizer*token&0xffffff>>s.shift, s.most+uint32(number(isNegative))))
	if isNegative {
		v = -v
	}
	s.coefficients[position] = v
	s.sum += token
}
