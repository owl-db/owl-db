package lexer

import (
	"strings"
)

// Lexer scans an OQL string into a sequence of tokens.
type Lexer struct {
	input string
	pos   int
	line  int
	col   int
}

// New creates a Lexer for the given OQL input string.
func New(input string) *Lexer {
	return &Lexer{input: input, line: 1, col: 1}
}

// Tokenise scans the entire input and returns all tokens, ending with TokEOF.
func (l *Lexer) Tokenise() []Token {
	var tokens []Token
	for {
		tok := l.NextToken()
		tokens = append(tokens, tok)
		if tok.Type == TokEOF || tok.Type == TokIllegal {
			break
		}
	}
	return tokens
}

// NextToken advances the lexer and returns the next token.
func (l *Lexer) NextToken() Token {
	l.skipWhitespaceAndComments()

	if l.pos >= len(l.input) {
		return l.makeToken(TokEOF, "")
	}

	line, col := l.line, l.col
	ch := l.input[l.pos]

	// Backtick-quoted identifier
	if ch == '`' {
		return l.readBacktickIdent()
	}

	// Single-quoted string
	if ch == '\'' {
		return l.readString()
	}

	// Hex blob literal: 0x...
	if ch == '0' && l.pos+1 < len(l.input) && (l.input[l.pos+1] == 'x' || l.input[l.pos+1] == 'X') {
		return l.readHexBlob()
	}

	// Number (integer or float)
	if isDigit(ch) {
		return l.readNumber()
	}

	// Identifier or keyword
	if isLetter(ch) || ch == '_' {
		return l.readIdentOrKeyword()
	}

	// Operators and punctuation
	l.advance()
	switch ch {
	case '=':
		return Token{Type: TokEq, Literal: "=", Line: line, Col: col}
	case '+':
		return Token{Type: TokPlus, Literal: "+", Line: line, Col: col}
	case '%':
		return Token{Type: TokPercent, Literal: "%", Line: line, Col: col}
	case '(':
		return Token{Type: TokLParen, Literal: "(", Line: line, Col: col}
	case ')':
		return Token{Type: TokRParen, Literal: ")", Line: line, Col: col}
	case ',':
		return Token{Type: TokComma, Literal: ",", Line: line, Col: col}
	case ';':
		return Token{Type: TokSemicolon, Literal: ";", Line: line, Col: col}
	case '.':
		return Token{Type: TokDot, Literal: ".", Line: line, Col: col}
	case '*':
		return Token{Type: TokStar, Literal: "*", Line: line, Col: col}

	case '!':
		if l.pos < len(l.input) && l.input[l.pos] == '=' {
			l.advance()
			return Token{Type: TokNeq, Literal: "!=", Line: line, Col: col}
		}
		return Token{Type: TokIllegal, Literal: "!", Line: line, Col: col}

	case '<':
		if l.pos < len(l.input) {
			if l.input[l.pos] == '=' {
				l.advance()
				return Token{Type: TokLte, Literal: "<=", Line: line, Col: col}
			}
			if l.input[l.pos] == '>' {
				l.advance()
				return Token{Type: TokNeq, Literal: "<>", Line: line, Col: col}
			}
		}
		return Token{Type: TokLt, Literal: "<", Line: line, Col: col}

	case '>':
		if l.pos < len(l.input) && l.input[l.pos] == '=' {
			l.advance()
			return Token{Type: TokGte, Literal: ">=", Line: line, Col: col}
		}
		return Token{Type: TokGt, Literal: ">", Line: line, Col: col}

	case '-':
		if l.pos < len(l.input) {
			if l.input[l.pos] == '>' {
				l.advance()
				if l.pos < len(l.input) && l.input[l.pos] == '>' {
					l.advance()
					return Token{Type: TokDblArrow, Literal: "->>", Line: line, Col: col}
				}
				return Token{Type: TokArrow, Literal: "->", Line: line, Col: col}
			}
		}
		return Token{Type: TokMinus, Literal: "-", Line: line, Col: col}

	case '/':
		return Token{Type: TokSlash, Literal: "/", Line: line, Col: col}

	case ':':
		if l.pos < len(l.input) && l.input[l.pos] == ':' {
			l.advance()
			return Token{Type: TokDblColon, Literal: "::", Line: line, Col: col}
		}
		return Token{Type: TokIllegal, Literal: ":", Line: line, Col: col}

	case '|':
		if l.pos < len(l.input) && l.input[l.pos] == '|' {
			l.advance()
			return Token{Type: TokConcat, Literal: "||", Line: line, Col: col}
		}
		return Token{Type: TokIllegal, Literal: "|", Line: line, Col: col}
	}

	if ch == '?' {
		return Token{Type: TokParam, Literal: "?", Line: line, Col: col}
	}
	return Token{Type: TokIllegal, Literal: string(ch), Line: line, Col: col}
}

func (l *Lexer) readIdentOrKeyword() Token {
	line, col := l.line, l.col
	start := l.pos
	for l.pos < len(l.input) && (isLetter(l.input[l.pos]) || isDigit(l.input[l.pos]) || l.input[l.pos] == '_') {
		l.advance()
	}
	lit := l.input[start:l.pos]

	// Special two-word sequences handled by the parser; here we just return the raw word.
	tt := LookupKeyword(lit)
	return Token{Type: tt, Literal: lit, Line: line, Col: col}
}

func (l *Lexer) readBacktickIdent() Token {
	line, col := l.line, l.col
	l.advance() // consume opening `
	start := l.pos
	for l.pos < len(l.input) && l.input[l.pos] != '`' {
		l.advance()
	}
	lit := l.input[start:l.pos]
	if l.pos < len(l.input) {
		l.advance() // consume closing `
	}
	return Token{Type: TokIdent, Literal: lit, Line: line, Col: col}
}

func (l *Lexer) readString() Token {
	line, col := l.line, l.col
	l.advance() // consume opening '
	var sb strings.Builder
	for l.pos < len(l.input) {
		ch := l.input[l.pos]
		if ch == '\'' {
			l.advance()
			// Two consecutive single-quotes = escaped single-quote
			if l.pos < len(l.input) && l.input[l.pos] == '\'' {
				sb.WriteByte('\'')
				l.advance()
				continue
			}
			break
		}
		sb.WriteByte(ch)
		l.advance()
	}
	return Token{Type: TokString, Literal: sb.String(), Line: line, Col: col}
}

func (l *Lexer) readHexBlob() Token {
	line, col := l.line, l.col
	start := l.pos
	l.advance() // '0'
	l.advance() // 'x'
	for l.pos < len(l.input) && isHexDigit(l.input[l.pos]) {
		l.advance()
	}
	return Token{Type: TokBlobHex, Literal: l.input[start:l.pos], Line: line, Col: col}
}

func (l *Lexer) readNumber() Token {
	line, col := l.line, l.col
	start := l.pos
	isFloat := false
	for l.pos < len(l.input) && isDigit(l.input[l.pos]) {
		l.advance()
	}
	if l.pos < len(l.input) && l.input[l.pos] == '.' {
		isFloat = true
		l.advance()
		for l.pos < len(l.input) && isDigit(l.input[l.pos]) {
			l.advance()
		}
	}
	// Optional exponent
	if l.pos < len(l.input) && (l.input[l.pos] == 'e' || l.input[l.pos] == 'E') {
		isFloat = true
		l.advance()
		if l.pos < len(l.input) && (l.input[l.pos] == '+' || l.input[l.pos] == '-') {
			l.advance()
		}
		for l.pos < len(l.input) && isDigit(l.input[l.pos]) {
			l.advance()
		}
	}
	lit := l.input[start:l.pos]
	if isFloat {
		return Token{Type: TokFloat, Literal: lit, Line: line, Col: col}
	}
	return Token{Type: TokInt, Literal: lit, Line: line, Col: col}
}

func (l *Lexer) skipWhitespaceAndComments() {
	for l.pos < len(l.input) {
		ch := l.input[l.pos]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			l.advance()
			continue
		}
		// Single-line comment
		if ch == '-' && l.pos+1 < len(l.input) && l.input[l.pos+1] == '-' {
			for l.pos < len(l.input) && l.input[l.pos] != '\n' {
				l.advance()
			}
			continue
		}
		// Block comment /* ... */
		if ch == '/' && l.pos+1 < len(l.input) && l.input[l.pos+1] == '*' {
			l.advance()
			l.advance()
			for l.pos+1 < len(l.input) {
				if l.input[l.pos] == '*' && l.input[l.pos+1] == '/' {
					l.advance()
					l.advance()
					break
				}
				l.advance()
			}
			continue
		}
		break
	}
}

func (l *Lexer) advance() {
	if l.pos < len(l.input) {
		if l.input[l.pos] == '\n' {
			l.line++
			l.col = 1
		} else {
			l.col++
		}
		l.pos++
	}
}

func (l *Lexer) makeToken(tt TokenType, lit string) Token {
	return Token{Type: tt, Literal: lit, Line: l.line, Col: l.col}
}

func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isHexDigit(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
