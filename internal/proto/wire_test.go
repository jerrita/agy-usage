package proto

import (
	"encoding/binary"
	"testing"
)

func appendTag(dst []byte, num uint64, wire int) []byte {
	return binary.AppendUvarint(dst, (num<<3)|uint64(wire))
}

func appendBytesField(dst []byte, num uint64, payload []byte) []byte {
	dst = appendTag(dst, num, WireBytes)
	dst = binary.AppendUvarint(dst, uint64(len(payload)))
	return append(dst, payload...)
}

func appendVarintField(dst []byte, num uint64, v uint64) []byte {
	dst = appendTag(dst, num, WireVarint)
	return binary.AppendUvarint(dst, v)
}

func TestWalk(t *testing.T) {
	nested := appendVarintField(nil, 1, 1798014917)
	var msg []byte
	msg = appendBytesField(msg, 1, nested)
	msg = appendVarintField(msg, 3, 2)
	msg = appendBytesField(msg, 11, []byte("req-abc"))
	msg = appendTag(msg, 12, WireFixed32)
	msg = append(msg, 1, 2, 3, 4)
	msg = appendTag(msg, 13, WireFixed64)
	msg = append(msg, 1, 2, 3, 4, 5, 6, 7, 8)

	var fields []Field
	if err := Walk(msg, func(f Field) bool {
		fields = append(fields, f)
		return true
	}); err != nil {
		t.Fatalf("Walk failed: %v", err)
	}
	if len(fields) != 5 {
		t.Fatalf("expected 5 fields, got %d", len(fields))
	}
	if fields[0].Num != 1 || fields[0].Wire != WireBytes {
		t.Fatalf("unexpected field 0: %+v", fields[0])
	}
	var ts uint64
	if err := Walk(fields[0].Bytes, func(f Field) bool {
		if f.Num == 1 && f.Wire == WireVarint {
			ts = f.Varint
		}
		return true
	}); err != nil {
		t.Fatalf("nested Walk failed: %v", err)
	}
	if ts != 1798014917 {
		t.Fatalf("expected ts=1798014917, got %d", ts)
	}
	if fields[1].Num != 3 || fields[1].Varint != 2 {
		t.Fatalf("unexpected field 1: %+v", fields[1])
	}
	if fields[2].Num != 11 || string(fields[2].Bytes) != "req-abc" {
		t.Fatalf("unexpected field 2: %+v", fields[2])
	}
	if fields[3].Num != 12 || len(fields[3].Bytes) != 4 {
		t.Fatalf("unexpected field 3: %+v", fields[3])
	}
	if fields[4].Num != 13 || len(fields[4].Bytes) != 8 {
		t.Fatalf("unexpected field 4: %+v", fields[4])
	}
}

func TestWalkPackedVarints(t *testing.T) {
	var packed []byte
	want := []uint64{1, 2, 130, 1024}
	for _, v := range want {
		packed = binary.AppendUvarint(packed, v)
	}
	var got []uint64
	if err := WalkPackedVarints(packed, func(v uint64) bool {
		got = append(got, v)
		return true
	}); err != nil {
		t.Fatalf("WalkPackedVarints failed: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("len mismatch: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %d want %d", i, got[i], want[i])
		}
	}
}

func TestWalkErrors(t *testing.T) {
	// Truncated bytes field length
	bad := appendTag(nil, 2, WireBytes)
	bad = binary.AppendUvarint(bad, 50)
	bad = append(bad, "short"...)
	if err := Walk(bad, func(Field) bool { return true }); err != ErrTruncated {
		t.Fatalf("expected ErrTruncated, got %v", err)
	}

	// Invalid wire type (3 = deprecated start group)
	badWire := appendTag(nil, 1, 3)
	if err := Walk(badWire, func(Field) bool { return true }); err != ErrBadWireType {
		t.Fatalf("expected ErrBadWireType, got %v", err)
	}

	// Field number 0
	badNum := binary.AppendUvarint(nil, 0)
	if err := Walk(badNum, func(Field) bool { return true }); err != ErrBadWireType {
		t.Fatalf("expected ErrBadWireType for field 0, got %v", err)
	}
}
