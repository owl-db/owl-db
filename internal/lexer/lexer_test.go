package lexer

import (
	"testing"
)

func tokenise(input string) []Token {
	return New(input).Tokenise()
}

func TestEmpty(t *testing.T) {
	toks := tokenise("")
	if len(toks) != 1 || toks[0].Type != TokEOF {
		t.Fatalf("expected EOF, got %v", toks)
	}
}

func TestSelectKeyword(t *testing.T) {
	toks := tokenise("SELECT")
	if toks[0].Type != TokSelect {
		t.Fatalf("expected TokSelect, got %v", toks[0])
	}
}

func TestKeywordsCaseInsensitive(t *testing.T) {
	for _, s := range []string{"select", "SELECT", "Select", "sElEcT"} {
		toks := tokenise(s)
		if toks[0].Type != TokSelect {
			t.Errorf("keyword %q: expected TokSelect, got %v", s, toks[0].Type)
		}
	}
}

func TestIntLiteral(t *testing.T) {
	toks := tokenise("42")
	if toks[0].Type != TokInt || toks[0].Literal != "42" {
		t.Fatalf("unexpected: %v", toks[0])
	}
}

func TestFloatLiteral(t *testing.T) {
	toks := tokenise("3.14")
	if toks[0].Type != TokFloat || toks[0].Literal != "3.14" {
		t.Fatalf("unexpected: %v", toks[0])
	}
}

func TestFloatExponent(t *testing.T) {
	toks := tokenise("1.5e10")
	if toks[0].Type != TokFloat {
		t.Fatalf("expected float, got %v", toks[0])
	}
}

func TestStringLiteral(t *testing.T) {
	toks := tokenise("'hello world'")
	if toks[0].Type != TokString || toks[0].Literal != "hello world" {
		t.Fatalf("unexpected: %v", toks[0])
	}
}

func TestStringEscapedQuote(t *testing.T) {
	toks := tokenise("'it''s'")
	if toks[0].Type != TokString || toks[0].Literal != "it's" {
		t.Fatalf("unexpected: %v", toks[0])
	}
}

func TestHexBlob(t *testing.T) {
	toks := tokenise("0xDEADBEEF")
	if toks[0].Type != TokBlobHex {
		t.Fatalf("expected TokBlobHex, got %v", toks[0])
	}
	if toks[0].Literal != "0xDEADBEEF" {
		t.Fatalf("unexpected literal: %v", toks[0].Literal)
	}
}

func TestBacktickIdent(t *testing.T) {
	toks := tokenise("`my table`")
	if toks[0].Type != TokIdent || toks[0].Literal != "my table" {
		t.Fatalf("unexpected: %v", toks[0])
	}
}

func TestOperators(t *testing.T) {
	tests := []struct {
		input string
		want  TokenType
	}{
		{"=", TokEq},
		{"!=", TokNeq},
		{"<>", TokNeq},
		{"<", TokLt},
		{"<=", TokLte},
		{">", TokGt},
		{">=", TokGte},
		{"+", TokPlus},
		{"-", TokMinus},
		{"*", TokStar},
		{"/", TokSlash},
		{"%", TokPercent},
		{"->", TokArrow},
		{"->>", TokDblArrow},
		{"::", TokDblColon},
		{"||", TokConcat},
	}
	for _, tt := range tests {
		toks := tokenise(tt.input)
		if toks[0].Type != tt.want {
			t.Errorf("input %q: expected %v, got %v", tt.input, tt.want, toks[0].Type)
		}
	}
}

func TestPunctuation(t *testing.T) {
	tests := []struct {
		input string
		want  TokenType
	}{
		{"(", TokLParen},
		{")", TokRParen},
		{",", TokComma},
		{";", TokSemicolon},
		{".", TokDot},
	}
	for _, tt := range tests {
		toks := tokenise(tt.input)
		if toks[0].Type != tt.want {
			t.Errorf("input %q: expected %v, got %v", tt.input, tt.want, toks[0].Type)
		}
	}
}

func TestSingleLineComment(t *testing.T) {
	toks := tokenise("-- this is a comment\n42")
	if toks[0].Type != TokInt {
		t.Fatalf("comment should be skipped, got %v", toks[0])
	}
}

func TestBlockComment(t *testing.T) {
	toks := tokenise("/* block comment */ 42")
	if toks[0].Type != TokInt {
		t.Fatalf("block comment should be skipped, got %v", toks[0])
	}
}

func TestLineNumbers(t *testing.T) {
	toks := tokenise("SELECT\nFROM")
	if toks[0].Line != 1 {
		t.Fatalf("expected line 1, got %d", toks[0].Line)
	}
	if toks[1].Line != 2 {
		t.Fatalf("expected line 2, got %d", toks[1].Line)
	}
}

func TestFullQuery(t *testing.T) {
	input := "SELECT id, name FROM users WHERE age > 18;"
	toks := tokenise(input)
	types := make([]TokenType, 0, len(toks))
	for _, t := range toks {
		types = append(types, t.Type)
	}
	expected := []TokenType{
		TokSelect, TokIdent, TokComma, TokIdent,
		TokFrom, TokIdent,
		TokWhere, TokIdent, TokGt, TokInt,
		TokSemicolon, TokEOF,
	}
	if len(types) != len(expected) {
		t.Fatalf("token count mismatch: got %d, want %d\ngot: %v", len(types), len(expected), types)
	}
	for i, want := range expected {
		if types[i] != want {
			t.Errorf("token[%d]: got %v, want %v", i, types[i], want)
		}
	}
}

func TestAllKeywords(t *testing.T) {
	kws := []struct {
		word string
		tt   TokenType
	}{
		{"CREATE", TokCreate},
		{"DROP", TokDrop},
		{"ALTER", TokAlter},
		{"INSERT", TokInsert},
		{"UPDATE", TokUpdate},
		{"DELETE", TokDelete},
		{"SELECT", TokSelect},
		{"FROM", TokFrom},
		{"WHERE", TokWhere},
		{"AND", TokAnd},
		{"OR", TokOr},
		{"NOT", TokNot},
		{"NULL", TokNull},
		{"TRUE", TokTrue},
		{"FALSE", TokFalse},
		{"BEGIN", TokBegin},
		{"COMMIT", TokCommit},
		{"ROLLBACK", TokRollback},
		{"GRANT", TokGrant},
		{"REVOKE", TokRevoke},
	}
	for _, kw := range kws {
		toks := tokenise(kw.word)
		if toks[0].Type != kw.tt {
			t.Errorf("keyword %q: expected %v, got %v", kw.word, kw.tt, toks[0].Type)
		}
	}
}

func TestUnicodeString(t *testing.T) {
	toks := tokenise("'こんにちは'")
	if toks[0].Type != TokString {
		t.Fatal("expected TokString")
	}
	if toks[0].Literal != "こんにちは" {
		t.Fatalf("unexpected literal: %q", toks[0].Literal)
	}
}
