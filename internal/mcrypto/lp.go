package mcrypto

import "encoding/binary"

// LP concatenates fields, each prefixed by its length as a big-endian uint32.
// It gives every signed or authenticated byte string an unambiguous layout.
func LP(fields ...[]byte) []byte {
	n := 0
	for _, f := range fields {
		n += 4 + len(f)
	}
	out := make([]byte, 0, n)
	for _, f := range fields {
		out = binary.BigEndian.AppendUint32(out, uint32(len(f)))
		out = append(out, f...)
	}
	return out
}

// u64 encodes v as 8 big-endian bytes.
func u64(v int64) []byte { return binary.BigEndian.AppendUint64(nil, uint64(v)) }
