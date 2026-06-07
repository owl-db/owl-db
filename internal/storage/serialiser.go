package storage

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"

	"github.com/hemish/owldb/internal/types"
)

// SerialiseKey encodes a single column value as a B-Tree lookup key.
// A NULL value is encoded as a single zero byte (sorts before all real values).
func SerialiseKey(col ColumnDef, val types.Value) ([]byte, error) {
	if val.IsNull {
		return []byte{0x00}, nil
	}
	return encodeValue(col, val)
}

// Serialise encodes a row of values into a binary blob.
// Format: [null_bitmap: ceil(ncols/8) bytes][col0 bytes][col1 bytes]...
func Serialise(cols []ColumnDef, vals []types.Value) ([]byte, error) {
	if len(vals) != len(cols) {
		return nil, fmt.Errorf("serialise: column count mismatch (%d cols, %d vals)", len(cols), len(vals))
	}
	n := len(cols)
	bitmapLen := (n + 7) / 8
	bitmap := make([]byte, bitmapLen)

	// First pass: encode each value.
	encoded := make([][]byte, n)
	for i, v := range vals {
		if v.IsNull {
			bitmap[i/8] |= 1 << (uint(i) % 8)
			encoded[i] = nil
			continue
		}
		b, err := encodeValue(cols[i], v)
		if err != nil {
			return nil, fmt.Errorf("serialise column %q: %w", cols[i].Name, err)
		}
		encoded[i] = b
	}

	// Compute total size.
	total := bitmapLen
	for _, b := range encoded {
		total += len(b)
	}

	buf := make([]byte, total)
	copy(buf, bitmap)
	off := bitmapLen
	for _, b := range encoded {
		copy(buf[off:], b)
		off += len(b)
	}
	return buf, nil
}

// Deserialise decodes a binary blob into a row of values.
func Deserialise(cols []ColumnDef, data []byte) ([]types.Value, error) {
	n := len(cols)
	bitmapLen := (n + 7) / 8
	if len(data) < bitmapLen {
		return nil, fmt.Errorf("deserialise: data too short (%d bytes)", len(data))
	}
	bitmap := data[:bitmapLen]
	off := bitmapLen

	vals := make([]types.Value, n)
	for i := range cols {
		if bitmap[i/8]&(1<<(uint(i)%8)) != 0 {
			vals[i] = types.NullValue()
			continue
		}
		v, read, err := decodeValue(cols[i], data[off:])
		if err != nil {
			return nil, fmt.Errorf("deserialise column %q: %w", cols[i].Name, err)
		}
		vals[i] = v
		off += read
	}
	return vals, nil
}

func encodeValue(col ColumnDef, v types.Value) ([]byte, error) {
	switch col.TypeSpec.Type {
	case types.TypeInt, types.TypeSmallInt, types.TypeTimestamp:
		b := make([]byte, 8)
		binary.LittleEndian.PutUint64(b, uint64(v.IntVal))
		return b, nil

	case types.TypeFloat:
		b := make([]byte, 8)
		binary.LittleEndian.PutUint64(b, math.Float64bits(v.FltVal))
		return b, nil

	case types.TypeBool:
		if v.IntVal != 0 {
			return []byte{1}, nil
		}
		return []byte{0}, nil

	case types.TypeChar, types.TypeVarchar, types.TypeText, types.TypeJSON:
		s := []byte(v.StrVal)
		b := make([]byte, 4+len(s))
		binary.LittleEndian.PutUint32(b, uint32(len(s)))
		copy(b[4:], s)
		return b, nil

	case types.TypeBlob:
		b := make([]byte, 4+len(v.ByteVal))
		binary.LittleEndian.PutUint32(b, uint32(len(v.ByteVal)))
		copy(b[4:], v.ByteVal)
		return b, nil

	case types.TypeDate, types.TypeTime, types.TypeDatetime:
		b := make([]byte, 8)
		binary.LittleEndian.PutUint64(b, uint64(v.TimeVal.UnixNano()))
		return b, nil

	case types.TypeDecimal:
		s := []byte(v.StrVal)
		b := make([]byte, 2+4+len(s))
		b[0] = byte(v.DecPrec)
		b[1] = byte(v.DecScal)
		binary.LittleEndian.PutUint32(b[2:], uint32(len(s)))
		copy(b[6:], s)
		return b, nil

	case types.TypeUUID:
		if len(v.ByteVal) != 16 {
			return nil, fmt.Errorf("uuid value must be 16 bytes, got %d", len(v.ByteVal))
		}
		b := make([]byte, 16)
		copy(b, v.ByteVal)
		return b, nil
	}
	return nil, fmt.Errorf("unsupported type for serialisation: %v", col.TypeSpec.Type)
}

func decodeValue(col ColumnDef, data []byte) (types.Value, int, error) {
	switch col.TypeSpec.Type {
	case types.TypeInt, types.TypeSmallInt, types.TypeTimestamp:
		if len(data) < 8 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for int")
		}
		n := int64(binary.LittleEndian.Uint64(data[:8]))
		return types.IntValue(n), 8, nil

	case types.TypeFloat:
		if len(data) < 8 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for float")
		}
		f := math.Float64frombits(binary.LittleEndian.Uint64(data[:8]))
		return types.FloatValue(f), 8, nil

	case types.TypeBool:
		if len(data) < 1 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for bool")
		}
		return types.BoolValue(data[0] != 0), 1, nil

	case types.TypeChar, types.TypeVarchar, types.TypeText, types.TypeJSON:
		if len(data) < 4 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for string length")
		}
		l := int(binary.LittleEndian.Uint32(data[:4]))
		if len(data) < 4+l {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for string data")
		}
		return types.StringValue(string(data[4 : 4+l])), 4 + l, nil

	case types.TypeBlob:
		if len(data) < 4 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for blob length")
		}
		l := int(binary.LittleEndian.Uint32(data[:4]))
		if len(data) < 4+l {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for blob data")
		}
		b := make([]byte, l)
		copy(b, data[4:4+l])
		return types.BytesValue(b), 4 + l, nil

	case types.TypeDate, types.TypeTime, types.TypeDatetime:
		if len(data) < 8 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for time")
		}
		ns := int64(binary.LittleEndian.Uint64(data[:8]))
		t := time.Unix(0, ns).UTC()
		return types.TimeValue(t), 8, nil

	case types.TypeDecimal:
		if len(data) < 6 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for decimal")
		}
		prec := int(data[0])
		scale := int(data[1])
		l := int(binary.LittleEndian.Uint32(data[2:6]))
		if len(data) < 6+l {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for decimal digits")
		}
		digits := string(data[6 : 6+l])
		return types.DecimalValue(digits, prec, scale), 6 + l, nil

	case types.TypeUUID:
		if len(data) < 16 {
			return types.Value{}, 0, fmt.Errorf("not enough bytes for uuid")
		}
		var u [16]byte
		copy(u[:], data[:16])
		return types.UUIDValue(u), 16, nil
	}
	return types.Value{}, 0, fmt.Errorf("unsupported type for deserialisation: %v", col.TypeSpec.Type)
}
