package x265

const saoBand = 4

type saoUnit struct {
	kind, band int
	offsets    [4]int
	merge      int
}
type saoParameters struct {
	enabled [2]bool
	units   [3][]saoUnit
}
