// Package sourcemap parses and queries Source Map v3 files emitted
// by the Sova JavaScript codegen. The write side lives in
// internal/codegen/javascript/jsgen; this package is deliberately
// symmetric so we can round-trip a mapping through the encoder and
// the decoder in a unit test.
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

// DecodeVLQ pulls one signed base-64 VLQ value off the front of s
// and returns it along with the remaining, undrained string. Errors
// out on non-alphabet characters or truncated (continuation-bit
// still set at end-of-input) sequences — callers relying on those
// invariants should treat those as "malformed source map".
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
