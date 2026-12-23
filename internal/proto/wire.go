package proto

import (
	"encoding/binary"
	"errors"
)

// Wire types defined by the protobuf encoding specification.
const (
	WireVarint  = 0
	WireFixed64 = 1
	WireBytes   = 2
	WireFixed32 = 5
)

// ErrTruncated is returned when a buffer ends before completing a field or varint.
var ErrTruncated = errors.New("protobuf: truncated input")

// ErrBadWireType is returned when an unsupported wire type is encountered.
var ErrBadWireType = errors.New("protobuf: invalid wire type")

// ErrVarintOverflow is returned when a varint exceeds 64 bits.
var ErrVarintOverflow = errors.New("protobuf: varint overflow")

// Field represents a single decoded top-level protobuf field.
type Field struct {
	Num    uint64
	Wire   int
	Varint uint64
	Bytes  []byte
}

// DecodeVarint reads a base-128 varint starting at offset 0.
func DecodeVarint(buf []byte) (uint64, int, error) {
	v, n := binary.Uvarint(buf)
	if n > 0 {
		return v, n, nil
	}
	if n == 0 {
		return 0, 0, ErrTruncated
	}
	return 0, 0, ErrVarintOverflow
}

// Walk iterates over top-level fields in buf without allocating a slice.
// Parsing stops early if fn returns false.
func Walk(buf []byte, fn func(Field) bool) error {
	i := 0
	for i < len(buf) {
		tag, n, err := DecodeVarint(buf[i:])
		if err != nil {
			return err
		}
		i += n
		num := tag >> 3
		if num == 0 {
			return ErrBadWireType
		}
		wire := int(tag & 7)
		f := Field{Num: num, Wire: wire}
		switch wire {
		case WireVarint:
			v, vn, err := DecodeVarint(buf[i:])
			if err != nil {
				return err
			}
			i += vn
			f.Varint = v
		case WireFixed64:
			if len(buf)-i < 8 {
				return ErrTruncated
			}
			f.Bytes = buf[i : i+8]
			i += 8
		case WireBytes:
			ln, lnBytes, err := DecodeVarint(buf[i:])
			if err != nil {
				return err
			}
			i += lnBytes
			if uint64(len(buf)-i) < ln {
				return ErrTruncated
			}
			f.Bytes = buf[i : i+int(ln)]
			i += int(ln)
		case WireFixed32:
			if len(buf)-i < 4 {
				return ErrTruncated
			}
			f.Bytes = buf[i : i+4]
			i += 4
		default:
			return ErrBadWireType
		}
		if !fn(f) {
			return nil
		}
	}
	return nil
}

// WalkPackedVarints iterates over packed varints encoded in a length-delimited field payload.
func WalkPackedVarints(buf []byte, fn func(uint64) bool) error {
	i := 0
	for i < len(buf) {
		v, n, err := DecodeVarint(buf[i:])
		if err != nil {
			return err
		}
		i += n
		if !fn(v) {
			return nil
		}
	}
	return nil
}
