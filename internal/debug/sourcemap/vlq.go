package sourcemap

import "fmt"

const vlqAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

var vlqAlphabetIndex = func() [128]int8 {
	var idx [128]int8
	for i := range idx {
		idx[i] = -1
	}

	for i, c := range vlqAlphabet {
		idx[c] = int8(i)
	}

	return idx
}()

const (
	vlqBaseShift       = 5
	vlqBase            = 1 << vlqBaseShift
	vlqBaseMask        = vlqBase - 1
	vlqContinuationBit = vlqBase
)

func DecodeVLQ(s string) (int, string, error) {
	var result int
	shift := 0

	for i := 0; i < len(s); i++ {
		b := s[i]
		if int(b) >= len(vlqAlphabetIndex) || vlqAlphabetIndex[b] < 0 {
			return 0, s, fmt.Errorf("sourcemap: invalid VLQ base-64 character %q at offset %d", b, i)
		}

		digit := int(vlqAlphabetIndex[b])
		result |= (digit & vlqBaseMask) << shift
		if digit&vlqContinuationBit == 0 {
			signed := result >> 1
			if result&1 != 0 {
				signed = -signed
			}

			return signed, s[i+1:], nil
		}

		shift += vlqBaseShift
	}

	return 0, s, fmt.Errorf("sourcemap: unterminated VLQ sequence")
}
