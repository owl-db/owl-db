package types

import (
	"fmt"
	"strconv"
	"time"
)

// CanImplicitlyCoerce reports whether a value of type from can be implicitly widened to to.
func CanImplicitlyCoerce(from, to DataType) bool {
	if from == to {
		return true
	}
	switch from {
	case TypeInt, TypeSmallInt:
		return to == TypeFloat || to == TypeDecimal || to == TypeText
	case TypeFloat:
		return to == TypeText
	case TypeChar:
		return to == TypeVarchar || to == TypeText
	case TypeVarchar:
		return to == TypeText
	case TypeNull:
		return true // NULL coerces to anything
	}
	return false
}

// Coerce converts v to the target DataType, applying implicit or explicit rules.
// Call this from CAST expressions or for implicit promotions.
func Coerce(v Value, target DataType) (Value, error) {
	if v.IsNull {
		return NullValue(), nil
	}

	switch target {
	case TypeInt, TypeSmallInt:
		return coerceToInt(v)
	case TypeFloat:
		return coerceToFloat(v)
	case TypeDecimal:
		return coerceToDecimal(v)
	case TypeBool:
		return coerceToBool(v)
	case TypeChar, TypeVarchar, TypeText, TypeJSON:
		return coerceToString(v)
	case TypeBlob:
		return coerceToBytes(v)
	case TypeDate:
		return coerceToTime(v, "2006-01-02")
	case TypeTime:
		return coerceToTime(v, "15:04:05")
	case TypeDatetime:
		return coerceToTime(v, "2006-01-02 15:04:05")
	case TypeTimestamp:
		return coerceToTimestamp(v)
	case TypeUUID:
		return coerceToUUID(v)
	case TypeNull:
		return NullValue(), nil
	}
	return Value{}, fmt.Errorf("unsupported coercion target type %v", target)
}

func coerceToInt(v Value) (Value, error) {
	switch v.Kind {
	case KindInt:
		return v, nil
	case KindFloat:
		return IntValue(int64(v.FltVal)), nil
	case KindBool:
		return IntValue(v.IntVal), nil
	case KindString:
		n, err := strconv.ParseInt(v.StrVal, 10, 64)
		if err != nil {
			return Value{}, fmt.Errorf("cannot cast %q to int", v.StrVal)
		}
		return IntValue(n), nil
	case KindDecimal:
		// strip fractional part
		n, err := strconv.ParseFloat(v.StrVal, 64)
		if err != nil {
			return Value{}, fmt.Errorf("cannot cast decimal %q to int", v.StrVal)
		}
		return IntValue(int64(n)), nil
	}
	return Value{}, fmt.Errorf("cannot cast %s to int", kindName(v.Kind))
}

func coerceToFloat(v Value) (Value, error) {
	switch v.Kind {
	case KindFloat:
		return v, nil
	case KindInt:
		return FloatValue(float64(v.IntVal)), nil
	case KindDecimal:
		f, err := strconv.ParseFloat(v.StrVal, 64)
		if err != nil {
			return Value{}, fmt.Errorf("cannot cast decimal %q to float", v.StrVal)
		}
		return FloatValue(f), nil
	case KindString:
		f, err := strconv.ParseFloat(v.StrVal, 64)
		if err != nil {
			return Value{}, fmt.Errorf("cannot cast %q to float", v.StrVal)
		}
		return FloatValue(f), nil
	case KindBool:
		return FloatValue(float64(v.IntVal)), nil
	}
	return Value{}, fmt.Errorf("cannot cast %s to float", kindName(v.Kind))
}

func coerceToDecimal(v Value) (Value, error) {
	switch v.Kind {
	case KindDecimal:
		return v, nil
	case KindInt:
		return DecimalValue(strconv.FormatInt(v.IntVal, 10), 19, 0), nil
	case KindFloat:
		s := strconv.FormatFloat(v.FltVal, 'f', -1, 64)
		return DecimalValue(s, 38, 10), nil
	case KindString:
		// validate it parses
		_, err := strconv.ParseFloat(v.StrVal, 64)
		if err != nil {
			return Value{}, fmt.Errorf("cannot cast %q to decimal", v.StrVal)
		}
		return DecimalValue(v.StrVal, 38, 10), nil
	}
	return Value{}, fmt.Errorf("cannot cast %s to decimal", kindName(v.Kind))
}

func coerceToBool(v Value) (Value, error) {
	switch v.Kind {
	case KindBool:
		return v, nil
	case KindInt:
		return BoolValue(v.IntVal != 0), nil
	case KindString:
		s := v.StrVal
		switch s {
		case "true", "TRUE", "1", "yes", "YES":
			return BoolValue(true), nil
		case "false", "FALSE", "0", "no", "NO":
			return BoolValue(false), nil
		}
		return Value{}, fmt.Errorf("cannot cast %q to bool", s)
	}
	return Value{}, fmt.Errorf("cannot cast %s to bool", kindName(v.Kind))
}

func coerceToString(v Value) (Value, error) {
	return StringValue(v.String()), nil
}

func coerceToBytes(v Value) (Value, error) {
	switch v.Kind {
	case KindBytes:
		return v, nil
	case KindString:
		return BytesValue([]byte(v.StrVal)), nil
	}
	return Value{}, fmt.Errorf("cannot cast %s to blob", kindName(v.Kind))
}

func coerceToTime(v Value, layout string) (Value, error) {
	switch v.Kind {
	case KindTime:
		return v, nil
	case KindString:
		t, err := time.Parse(layout, v.StrVal)
		if err != nil {
			// Try alternate layouts
			for _, alt := range []string{
				time.RFC3339,
				"2006-01-02T15:04:05",
				"2006-01-02 15:04:05",
				"2006-01-02",
				"15:04:05",
			} {
				if t2, err2 := time.Parse(alt, v.StrVal); err2 == nil {
					return TimeValue(t2), nil
				}
			}
			return Value{}, fmt.Errorf("cannot parse %q as datetime", v.StrVal)
		}
		return TimeValue(t), nil
	case KindInt:
		return TimeValue(time.Unix(0, v.IntVal).UTC()), nil
	}
	return Value{}, fmt.Errorf("cannot cast %s to time", kindName(v.Kind))
}

func coerceToTimestamp(v Value) (Value, error) {
	switch v.Kind {
	case KindInt:
		return v, nil
	case KindTime:
		return IntValue(v.TimeVal.UnixNano()), nil
	case KindString:
		for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
			if t, err := time.Parse(layout, v.StrVal); err == nil {
				return IntValue(t.UnixNano()), nil
			}
		}
		return Value{}, fmt.Errorf("cannot parse %q as timestamp", v.StrVal)
	}
	return Value{}, fmt.Errorf("cannot cast %s to timestamp", kindName(v.Kind))
}

func coerceToUUID(v Value) (Value, error) {
	switch v.Kind {
	case KindUUID:
		return v, nil
	case KindBytes:
		if len(v.ByteVal) != 16 {
			return Value{}, fmt.Errorf("uuid requires 16 bytes, got %d", len(v.ByteVal))
		}
		return v, nil
	case KindString:
		b, err := parseUUIDString(v.StrVal)
		if err != nil {
			return Value{}, err
		}
		return UUIDValue(b), nil
	}
	return Value{}, fmt.Errorf("cannot cast %s to uuid", kindName(v.Kind))
}

func parseUUIDString(s string) ([16]byte, error) {
	var b [16]byte
	// Accept format xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx
	clean := ""
	for _, c := range s {
		if c != '-' {
			clean += string(c)
		}
	}
	if len(clean) != 32 {
		return b, fmt.Errorf("invalid uuid string: %q", s)
	}
	for i := 0; i < 16; i++ {
		hi := hexVal(clean[i*2])
		lo := hexVal(clean[i*2+1])
		if hi > 15 || lo > 15 {
			return b, fmt.Errorf("invalid uuid string: %q", s)
		}
		b[i] = hi<<4 | lo
	}
	return b, nil
}

func hexVal(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 255
}
