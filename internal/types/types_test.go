package types

import (
	"testing"
	"time"
)

func TestNullValue(t *testing.T) {
	v := NullValue()
	if !v.IsNull {
		t.Fatal("expected IsNull=true")
	}
	if v.String() != "NULL" {
		t.Fatalf("expected NULL, got %q", v.String())
	}
}

func TestIntValue(t *testing.T) {
	v := IntValue(42)
	if v.Kind != KindInt {
		t.Fatal("wrong kind")
	}
	if v.IntVal != 42 {
		t.Fatal("wrong value")
	}
	if v.String() != "42" {
		t.Fatalf("unexpected string: %q", v.String())
	}
}

func TestFloatValue(t *testing.T) {
	v := FloatValue(3.14)
	if v.Kind != KindFloat {
		t.Fatal("wrong kind")
	}
	if v.FltVal != 3.14 {
		t.Fatal("wrong value")
	}
}

func TestBoolValue(t *testing.T) {
	tr := BoolValue(true)
	fa := BoolValue(false)
	if tr.String() != "true" {
		t.Fatalf("expected true, got %q", tr.String())
	}
	if fa.String() != "false" {
		t.Fatalf("expected false, got %q", fa.String())
	}
}

func TestStringValue(t *testing.T) {
	v := StringValue("hello")
	if v.StrVal != "hello" {
		t.Fatal("wrong value")
	}
	if v.String() != "hello" {
		t.Fatal("wrong string")
	}
}

func TestEqual(t *testing.T) {
	tests := []struct {
		a, b  Value
		equal bool
	}{
		{IntValue(1), IntValue(1), true},
		{IntValue(1), IntValue(2), false},
		{NullValue(), NullValue(), false}, // NULL != NULL
		{NullValue(), IntValue(1), false},
		{StringValue("a"), StringValue("a"), true},
		{BoolValue(true), BoolValue(true), true},
		{BoolValue(true), BoolValue(false), false},
	}
	for _, tt := range tests {
		got := tt.a.Equal(tt.b)
		if got != tt.equal {
			t.Errorf("Equal(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.equal)
		}
	}
}

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b Value
		want int
	}{
		{IntValue(1), IntValue(2), -1},
		{IntValue(2), IntValue(1), 1},
		{IntValue(1), IntValue(1), 0},
		{FloatValue(1.0), IntValue(2), -1},
		{IntValue(3), FloatValue(2.5), 1},
		{StringValue("a"), StringValue("b"), -1},
		{NullValue(), IntValue(1), -1},
		{IntValue(1), NullValue(), 1},
		{NullValue(), NullValue(), 0},
	}
	for _, tt := range tests {
		got, err := tt.a.Compare(tt.b)
		if err != nil {
			t.Errorf("Compare(%v, %v) unexpected error: %v", tt.a, tt.b, err)
			continue
		}
		if got != tt.want {
			t.Errorf("Compare(%v, %v) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestCompareIncompatible(t *testing.T) {
	_, err := IntValue(1).Compare(StringValue("a"))
	if err == nil {
		t.Fatal("expected error comparing int with string")
	}
}

func TestCoerceIntToFloat(t *testing.T) {
	v, err := Coerce(IntValue(5), TypeFloat)
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != KindFloat || v.FltVal != 5.0 {
		t.Fatalf("unexpected: %v", v)
	}
}

func TestCoerceFloatToInt(t *testing.T) {
	v, err := Coerce(FloatValue(3.9), TypeInt)
	if err != nil {
		t.Fatal(err)
	}
	if v.IntVal != 3 {
		t.Fatalf("expected 3, got %d", v.IntVal)
	}
}

func TestCoerceStringToInt(t *testing.T) {
	v, err := Coerce(StringValue("42"), TypeInt)
	if err != nil {
		t.Fatal(err)
	}
	if v.IntVal != 42 {
		t.Fatalf("expected 42, got %d", v.IntVal)
	}
}

func TestCoerceInvalidStringToInt(t *testing.T) {
	_, err := Coerce(StringValue("abc"), TypeInt)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestCoerceToString(t *testing.T) {
	v, err := Coerce(IntValue(99), TypeText)
	if err != nil {
		t.Fatal(err)
	}
	if v.StrVal != "99" {
		t.Fatalf("expected '99', got %q", v.StrVal)
	}
}

func TestCoerceNullToAny(t *testing.T) {
	v, err := Coerce(NullValue(), TypeInt)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsNull {
		t.Fatal("expected null")
	}
}

func TestCoerceStringToBool(t *testing.T) {
	for _, s := range []string{"true", "TRUE", "1", "yes"} {
		v, err := Coerce(StringValue(s), TypeBool)
		if err != nil {
			t.Fatalf("coerce %q: %v", s, err)
		}
		if !v.BoolVal() {
			t.Fatalf("expected true for %q", s)
		}
	}
}

func TestCoerceTimeToTimestamp(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	v, err := Coerce(TimeValue(now), TypeTimestamp)
	if err != nil {
		t.Fatal(err)
	}
	if v.IntVal != now.UnixNano() {
		t.Fatal("wrong unix nano")
	}
}

func TestCanImplicitlyCoerce(t *testing.T) {
	if !CanImplicitlyCoerce(TypeInt, TypeFloat) {
		t.Fatal("int should coerce to float")
	}
	if !CanImplicitlyCoerce(TypeChar, TypeVarchar) {
		t.Fatal("char should coerce to varchar")
	}
	if CanImplicitlyCoerce(TypeFloat, TypeInt) {
		t.Fatal("float should not implicitly coerce to int")
	}
}

func TestKindForType(t *testing.T) {
	if KindForType(TypeInt) != KindInt {
		t.Fatal("int → KindInt")
	}
	if KindForType(TypeText) != KindString {
		t.Fatal("text → KindString")
	}
	if KindForType(TypeBool) != KindBool {
		t.Fatal("bool → KindBool")
	}
	if KindForType(TypeTimestamp) != KindInt {
		t.Fatal("timestamp → KindInt")
	}
	if KindForType(TypeUUID) != KindUUID {
		t.Fatal("uuid → KindUUID")
	}
}
