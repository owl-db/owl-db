// Package types defines the data types and runtime values used throughout OwlDB.
package types

import (
	"bytes"
	"fmt"
	"strings"
	"time"
)

// Kind identifies the runtime kind of a Value.
type Kind int

// Kind constants.
const (
	KindNull    Kind = iota
	KindInt          // int64
	KindFloat        // float64
	KindDecimal      // decimal stored as string + prec/scale
	KindBool         // bool
	KindString       // string
	KindBytes        // []byte
	KindTime         // time.Time
	KindUUID         // [16]byte stored in ByteVal
)

// DataType is the OQL column type.
type DataType int

// DataType constants.
const (
	TypeNull      DataType = iota
	TypeInt                // INT / BIGINT
	TypeSmallInt           // SMALLINT
	TypeFloat              // FLOAT / DOUBLE
	TypeDecimal            // DECIMAL(p,s)
	TypeBool               // BOOL
	TypeChar               // CHAR(n)
	TypeVarchar            // VARCHAR(n)
	TypeText               // TEXT
	TypeBlob               // BLOB
	TypeDate               // DATE
	TypeTime               // TIME
	TypeDatetime           // DATETIME
	TypeTimestamp          // TIMESTAMP
	TypeUUID               // UUID
	TypeJSON               // JSON
)

// Value holds a single runtime value. The active field is determined by Kind.
type Value struct {
	Kind    Kind
	IsNull  bool
	IntVal  int64
	FltVal  float64
	StrVal  string
	ByteVal []byte
	TimeVal time.Time
	// Decimal uses StrVal for digit storage and DecPrec/DecScal for metadata.
	DecPrec int
	DecScal int
}

// NullValue returns a null Value.
func NullValue() Value { return Value{Kind: KindNull, IsNull: true} }

// IntValue returns a KindInt Value.
func IntValue(n int64) Value { return Value{Kind: KindInt, IntVal: n} }

// FloatValue returns a KindFloat Value.
func FloatValue(f float64) Value { return Value{Kind: KindFloat, FltVal: f} }

// DecimalValue returns a KindDecimal Value.
func DecimalValue(digits string, prec, scale int) Value {
	return Value{Kind: KindDecimal, StrVal: digits, DecPrec: prec, DecScal: scale}
}

// BoolValue returns a KindBool Value.
func BoolValue(b bool) Value {
	v := Value{Kind: KindBool}
	if b {
		v.IntVal = 1
	}
	return v
}

// StringValue returns a KindString Value.
func StringValue(s string) Value { return Value{Kind: KindString, StrVal: s} }

// BytesValue returns a KindBytes Value.
func BytesValue(b []byte) Value { return Value{Kind: KindBytes, ByteVal: b} }

// TimeValue returns a KindTime Value.
func TimeValue(t time.Time) Value { return Value{Kind: KindTime, TimeVal: t} }

// UUIDValue returns a KindUUID Value from a 16-byte array.
func UUIDValue(u [16]byte) Value { return Value{Kind: KindUUID, ByteVal: u[:]} }

// BoolVal returns the boolean value of a KindBool Value.
func (v Value) BoolVal() bool { return v.IntVal != 0 }

// String returns a human-readable representation of v.
func (v Value) String() string {
	if v.IsNull {
		return "NULL"
	}
	switch v.Kind {
	case KindNull:
		return "NULL"
	case KindInt:
		return fmt.Sprintf("%d", v.IntVal)
	case KindFloat:
		return fmt.Sprintf("%g", v.FltVal)
	case KindDecimal:
		return v.StrVal
	case KindBool:
		if v.IntVal != 0 {
			return "true"
		}
		return "false"
	case KindString:
		return v.StrVal
	case KindBytes:
		return fmt.Sprintf("0x%X", v.ByteVal)
	case KindTime:
		return v.TimeVal.Format(time.RFC3339)
	case KindUUID:
		if len(v.ByteVal) == 16 {
			b := v.ByteVal
			return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
				b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
		}
		return fmt.Sprintf("0x%X", v.ByteVal)
	default:
		return "?"
	}
}

// Equal reports whether v and other are equal. NULL compared to anything is false.
func (v Value) Equal(other Value) bool {
	if v.IsNull || other.IsNull {
		return false
	}
	if v.Kind != other.Kind {
		return false
	}
	switch v.Kind {
	case KindNull:
		return true
	case KindInt:
		return v.IntVal == other.IntVal
	case KindFloat:
		return v.FltVal == other.FltVal
	case KindDecimal:
		return v.StrVal == other.StrVal && v.DecPrec == other.DecPrec && v.DecScal == other.DecScal
	case KindBool:
		return v.IntVal == other.IntVal
	case KindString:
		return v.StrVal == other.StrVal
	case KindBytes:
		return bytes.Equal(v.ByteVal, other.ByteVal)
	case KindTime:
		return v.TimeVal.Equal(other.TimeVal)
	case KindUUID:
		return bytes.Equal(v.ByteVal, other.ByteVal)
	}
	return false
}

// Compare returns -1, 0, or 1 for ordering purposes. NULL values sort before everything else.
func (v Value) Compare(other Value) (int, error) {
	if v.IsNull && other.IsNull {
		return 0, nil
	}
	if v.IsNull {
		return -1, nil
	}
	if other.IsNull {
		return 1, nil
	}

	// Numeric cross-kind comparison: promote int to float when comparing with float.
	lk, rk := v.Kind, other.Kind
	if (lk == KindInt && rk == KindFloat) || (lk == KindFloat && rk == KindInt) {
		lf := toFloat(v)
		rf := toFloat(other)
		return cmpFloat(lf, rf), nil
	}

	if lk != rk {
		return 0, fmt.Errorf("cannot compare %s with %s", kindName(lk), kindName(rk))
	}

	switch v.Kind {
	case KindInt:
		return cmpInt(v.IntVal, other.IntVal), nil
	case KindFloat:
		return cmpFloat(v.FltVal, other.FltVal), nil
	case KindDecimal:
		return strings.Compare(v.StrVal, other.StrVal), nil
	case KindBool:
		return cmpInt(v.IntVal, other.IntVal), nil
	case KindString:
		return strings.Compare(v.StrVal, other.StrVal), nil
	case KindBytes:
		return bytes.Compare(v.ByteVal, other.ByteVal), nil
	case KindTime:
		if v.TimeVal.Before(other.TimeVal) {
			return -1, nil
		}
		if v.TimeVal.After(other.TimeVal) {
			return 1, nil
		}
		return 0, nil
	case KindUUID:
		return bytes.Compare(v.ByteVal, other.ByteVal), nil
	}
	return 0, fmt.Errorf("unsupported kind for comparison: %v", v.Kind)
}

func toFloat(v Value) float64 {
	if v.Kind == KindFloat {
		return v.FltVal
	}
	return float64(v.IntVal)
}

func cmpInt(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func cmpFloat(a, b float64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func kindName(k Kind) string {
	switch k {
	case KindNull:
		return "null"
	case KindInt:
		return "int"
	case KindFloat:
		return "float"
	case KindDecimal:
		return "decimal"
	case KindBool:
		return "bool"
	case KindString:
		return "string"
	case KindBytes:
		return "bytes"
	case KindTime:
		return "time"
	case KindUUID:
		return "uuid"
	default:
		return "unknown"
	}
}

// DataTypeName returns the OQL keyword for a DataType.
func DataTypeName(dt DataType) string {
	switch dt {
	case TypeInt:
		return "INT"
	case TypeSmallInt:
		return "SMALLINT"
	case TypeFloat:
		return "FLOAT"
	case TypeDecimal:
		return "DECIMAL"
	case TypeBool:
		return "BOOL"
	case TypeChar:
		return "CHAR"
	case TypeVarchar:
		return "VARCHAR"
	case TypeText:
		return "TEXT"
	case TypeBlob:
		return "BLOB"
	case TypeDate:
		return "DATE"
	case TypeTime:
		return "TIME"
	case TypeDatetime:
		return "DATETIME"
	case TypeTimestamp:
		return "TIMESTAMP"
	case TypeUUID:
		return "UUID"
	case TypeJSON:
		return "JSON"
	default:
		return "NULL"
	}
}

// KindForType returns the runtime Kind that corresponds to a DataType.
func KindForType(dt DataType) Kind {
	switch dt {
	case TypeInt, TypeSmallInt:
		return KindInt
	case TypeFloat:
		return KindFloat
	case TypeDecimal:
		return KindDecimal
	case TypeBool:
		return KindBool
	case TypeChar, TypeVarchar, TypeText, TypeJSON:
		return KindString
	case TypeBlob:
		return KindBytes
	case TypeDate, TypeTime, TypeDatetime:
		return KindTime
	case TypeTimestamp:
		return KindInt
	case TypeUUID:
		return KindUUID
	default:
		return KindNull
	}
}
