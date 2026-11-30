package pbwire

import (
	"encoding/binary"
	"errors"
	"io"
)

type WireType uint8

const (
	Varint         WireType = 0
	Fixed64        WireType = 1
	Bytes          WireType = 2
	Fixed32        WireType = 5
	maxFieldNumber          = 1<<29 - 1
)

var ErrInvalidWire = errors.New("invalid protobuf wire data")

// Field holds a decoded field. Data aliases the source for length-delimited fields.
type Field struct {
	Number int
	Type   WireType
	Uint64 uint64
	Data   []byte
}

func (f Field) String() string   { return string(f.Data) }
func (f Field) Message() *Reader { return NewReader(f.Data) }

type Reader struct {
	data []byte
}

func NewReader(data []byte) *Reader { return &Reader{data: data} }

// Next reads one field, including unknown field numbers using supported wire types.
// It returns io.EOF only after all fields have been read.
func (r *Reader) Next() (Field, error) {
	if len(r.data) == 0 {
		return Field{}, io.EOF
	}
	tag, n := binary.Uvarint(r.data)
	if n <= 0 || tag>>3 == 0 || tag>>3 > maxFieldNumber {
		return Field{}, ErrInvalidWire
	}
	field := Field{Number: int(tag >> 3), Type: WireType(tag & 7)}
	data := r.data[n:]
	switch field.Type {
	case Varint:
		field.Uint64, n = binary.Uvarint(data)
		if n <= 0 {
			return Field{}, ErrInvalidWire
		}
	case Fixed32:
		n = 4
		if len(data) < n {
			return Field{}, ErrInvalidWire
		}
		field.Uint64 = uint64(binary.LittleEndian.Uint32(data))
	case Fixed64:
		n = 8
		if len(data) < n {
			return Field{}, ErrInvalidWire
		}
		field.Uint64 = binary.LittleEndian.Uint64(data)
	case Bytes:
		size, prefix := binary.Uvarint(data)
		if prefix <= 0 || size > uint64(len(data)-prefix) {
			return Field{}, ErrInvalidWire
		}
		n = prefix + int(size)
		field.Data = data[prefix:n:n]
	default:
		return Field{}, ErrInvalidWire
	}
	r.data = data[n:]
	return field, nil
}

func appendTag(dst []byte, field int, typ WireType) []byte {
	return binary.AppendUvarint(dst, uint64(field)<<3|uint64(typ))
}

func AppendVarint(dst []byte, field int, value uint64) []byte {
	return binary.AppendUvarint(appendTag(dst, field, Varint), value)
}

func AppendFixed32(dst []byte, field int, value uint32) []byte {
	return binary.LittleEndian.AppendUint32(appendTag(dst, field, Fixed32), value)
}

func AppendFixed64(dst []byte, field int, value uint64) []byte {
	return binary.LittleEndian.AppendUint64(appendTag(dst, field, Fixed64), value)
}

func AppendBytes(dst []byte, field int, value []byte) []byte {
	return append(binary.AppendUvarint(appendTag(dst, field, Bytes), uint64(len(value))), value...)
}

func AppendString(dst []byte, field int, value string) []byte {
	return append(binary.AppendUvarint(appendTag(dst, field, Bytes), uint64(len(value))), value...)
}

func AppendMessage(dst []byte, field int, encoded []byte) []byte {
	return AppendBytes(dst, field, encoded)
}
