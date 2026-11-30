package pbwire

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"
)

func TestWireRoundTrip(t *testing.T) {
	var data []byte
	data = AppendVarint(data, 1, math.MaxUint64)
	data = AppendFixed32(data, 2, 0x11223344)
	data = AppendFixed64(data, 3, 0x1122334455667788)
	data = AppendBytes(data, 4, []byte{0xff, 0x00})
	data = AppendMessage(data, 5, AppendString(nil, 2, "消息"))
	r := NewReader(data)
	for i, want := range []struct {
		typ   WireType
		value uint64
	}{
		{Varint, math.MaxUint64}, {Fixed32, 0x11223344}, {Fixed64, 0x1122334455667788},
	} {
		field, err := r.Next()
		if err != nil || field.Number != i+1 || field.Type != want.typ || field.Uint64 != want.value {
			t.Fatalf("field %d = %+v, %v", i+1, field, err)
		}
	}
	raw, err := r.Next()
	if err != nil || raw.Type != Bytes || raw.Number != 4 || !bytes.Equal(raw.Data, []byte{0xff, 0}) {
		t.Fatalf("bytes = %+v, %v", raw, err)
	}
	msg, err := r.Next()
	if err != nil || msg.Number != 5 || msg.Type != Bytes {
		t.Fatalf("message = %+v, %v", msg, err)
	}
	field, err := msg.Message().Next()
	if err != nil || field.Number != 2 || field.String() != "消息" {
		t.Fatalf("nested field = %+v, %v", field, err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("at end = %v", err)
	}
}

func TestWireEncoding(t *testing.T) {
	data := AppendString(AppendVarint(nil, 1, 300), 2, "OK")
	if want := []byte{0x08, 0xac, 0x02, 0x12, 0x02, 'O', 'K'}; !bytes.Equal(data, want) {
		t.Fatalf("wire encoding %x, want %x", data, want)
	}
}

func TestMalformedWire(t *testing.T) {
	for _, data := range [][]byte{
		{0x00}, {0x80}, {0x08, 0x80}, {0x09, 0x01}, {0x0d, 0x01},
		{0x0a, 0x80}, {0x0a, 0x02, 0x01}, {0x0b}, {0x80, 0x80, 0x80, 0x80, 0x10, 0},
		AppendVarint([]byte{0x0a}, maxFieldNumber+1, 0),
	} {
		if _, err := NewReader(data).Next(); !errors.Is(err, ErrInvalidWire) {
			t.Errorf("data %x: got %v", data, err)
		}
	}
}
