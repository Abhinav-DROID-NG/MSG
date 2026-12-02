package mcrypto

import (
	"encoding/binary"
	"errors"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// ErrPadding is returned when padded data is malformed.
var ErrPadding = errors.New("mcrypto: bad padding")

// Pad returns uint32-BE(len(p)) || p || zeros, rounded up to a multiple of
// proto.PadBlock bytes.
func Pad(p []byte) ([]byte, error) {
	if len(p) > proto.MaxPayloadBytes {
		return nil, proto.ErrTooLarge
	}
	n := 4 + len(p)
	if rem := n % proto.PadBlock; rem != 0 {
		n += proto.PadBlock - rem
	}
	out := make([]byte, n)
	binary.BigEndian.PutUint32(out, uint32(len(p)))
	copy(out[4:], p)
	return out, nil
}

// Unpad reverses Pad and verifies that every padding byte is zero.
func Unpad(b []byte) ([]byte, error) {
	if len(b) < proto.PadBlock || len(b)%proto.PadBlock != 0 {
		return nil, ErrPadding
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) || n > proto.MaxPayloadBytes {
		return nil, ErrPadding
	}
	var acc byte
	for _, c := range b[4+n:] {
		acc |= c
	}
	if acc != 0 {
		return nil, ErrPadding
	}
	// Reject padding longer than needed so each length has one encoding.
	if len(b)-int(4+n) >= proto.PadBlock {
		return nil, ErrPadding
	}
	return b[4 : 4+n], nil
}
