package lexer

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JDK8u341/soli/internal/token"
)

// Lexer tokenizes Soli source code, including nested string interpolations.
type Lexer struct {
	src         string
	pos         int
	line        int
	col         int
	interpStack []int // brace nesting depth per active string interpolation
}

// New creates a new Lexer for src.
func New(src string) *Lexer {
	return &Lexer{
		src:  src,
		pos:  0,
		line: 1,
		col:  1,
	}
}

// Tokenize lexes the entire source string into a slice of tokens ending with EOF.
func Tokenize(src string) ([]token.Token, error) {
	l := New(src)
	var toks []token.Token
	for {
		tok, err := l.Next()
		if err != nil {
			return nil, err
		}
		// Collapse consecutive NEWLINE tokens.
		if tok.Type == token.NEWLINE && len(toks) > 0 && toks[len(toks)-1].Type == token.NEWLINE {
			continue
		}
		toks = append(toks, tok)
		if tok.Type == token.EOF {
			break
		}
	}
	return toks, nil
}

func (l *Lexer) curPos() token.Pos {
	return token.Pos{Line: l.line, Col: l.col}
}

func (l *Lexer) eof() bool {
	return l.pos >= len(l.src)
}

func (l *Lexer) peek() rune {
	if l.eof() {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(l.src[l.pos:])
	return r
}

func (l *Lexer) peekNext() rune {
	if l.eof() {
		return 0
	}
	_, w := utf8.DecodeRuneInString(l.src[l.pos:])
	if l.pos+w >= len(l.src) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(l.src[l.pos+w:])
	return r
}

func (l *Lexer) advance() rune {
	if l.eof() {
		return 0
	}
	r, w := utf8.DecodeRuneInString(l.src[l.pos:])
	l.pos += w
	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return r
}

func (l *Lexer) skipSpacesAndComments() (bool, bool, error) {
	sawSpace := false
	sawNewline := false
	for !l.eof() {
		r := l.peek()
		switch {
		case r == ' ' || r == '\t' || r == '\r':
			l.advance()
			sawSpace = true
		case r == '\n':
			l.advance()
			sawSpace = true
			sawNewline = true
		case r == '/' && l.peekNext() == '/':
			sawSpace = true
			for !l.eof() && l.peek() != '\n' {
				l.advance()
			}
		case r == '/' && l.peekNext() == '*':
			startPos := l.curPos()
			sawSpace = true
			l.advance()
			l.advance()
			closed := false
			for !l.eof() {
				if l.peek() == '*' && l.peekNext() == '/' {
					l.advance()
					l.advance()
					closed = true
					break
				}
				if l.advance() == '\n' {
					sawNewline = true
				}
			}
			if !closed {
				return false, false, fmt.Errorf("%s: unterminated block comment", startPos)
			}
		default:
			return sawSpace, sawNewline, nil
		}
	}
	return sawSpace, sawNewline, nil
}

// Next returns the next token from the input stream.
func (l *Lexer) Next() (token.Token, error) {
	nlPos := l.curPos()
	sawSpace, sawNewline, err := l.skipSpacesAndComments()
	if err != nil {
		return token.Token{}, err
	}
	if sawNewline {
		return token.Token{Type: token.NEWLINE, Literal: "\n", Pos: nlPos, SpaceBefore: sawSpace}, nil
	}
	if l.eof() {
		if len(l.interpStack) > 0 {
			return token.Token{}, fmt.Errorf("%s: unterminated string interpolation", l.curPos())
		}
		return token.Token{Type: token.EOF, Pos: l.curPos(), SpaceBefore: sawSpace}, nil
	}

	pos := l.curPos()
	r := l.peek()

	// String literal or interpolated string start
	if r == '"' {
		l.advance()
		tok, err := l.scanStringSegment(pos, false)
		tok.SpaceBefore = sawSpace
		return tok, err
	}

	// Closing brace may resume an interpolated string
	if r == '}' && len(l.interpStack) > 0 {
		top := len(l.interpStack) - 1
		if l.interpStack[top] == 0 {
			l.advance() // consume '}'
			l.interpStack = l.interpStack[:top]
			tok, err := l.scanStringSegment(pos, true)
			tok.SpaceBefore = sawSpace
			return tok, err
		}
		l.interpStack[top]--
		l.advance()
		return token.Token{Type: token.RBRACE, Literal: "}", Pos: pos, SpaceBefore: sawSpace}, nil
	}

	// Track nested '{' inside string interpolation
	if r == '{' {
		if len(l.interpStack) > 0 {
			l.interpStack[len(l.interpStack)-1]++
		}
		l.advance()
		return token.Token{Type: token.LBRACE, Literal: "{", Pos: pos, SpaceBefore: sawSpace}, nil
	}

	// Identifiers and keywords
	if isIdentStart(r) {
		tok := l.scanIdent(pos)
		tok.SpaceBefore = sawSpace
		return tok, nil
	}

	// Numbers
	if isDecDigit(r) {
		tok, err := l.scanNumber(pos)
		tok.SpaceBefore = sawSpace
		return tok, err
	}

	// Two- and three-character operators
	next := l.peekNext()
	switch {
	case r == '-' && next == '>':
		l.advance()
		l.advance()
		return token.Token{Type: token.ARROW, Literal: "->", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '|' && next == '>':
		l.advance()
		l.advance()
		return token.Token{Type: token.PIPE, Literal: "|>", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '=' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.EQ, Literal: "==", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '!' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.NEQ, Literal: "!=", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '<' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.LTE, Literal: "<=", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '<' && next == '<':
		l.advance()
		l.advance()
		return token.Token{Type: token.SHL, Literal: "<<", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '>' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.GTE, Literal: ">=", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '>' && next == '>':
		l.advance()
		l.advance()
		if l.peek() == '>' {
			l.advance()
			return token.Token{Type: token.USHR, Literal: ">>>", Pos: pos, SpaceBefore: sawSpace}, nil
		}
		return token.Token{Type: token.SHR, Literal: ">>", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '&' && next == '&':
		l.advance()
		l.advance()
		return token.Token{Type: token.AND, Literal: "&&", Pos: pos, SpaceBefore: sawSpace}, nil
	case r == '|' && next == '|':
		l.advance()
		l.advance()
		return token.Token{Type: token.OR, Literal: "||", Pos: pos, SpaceBefore: sawSpace}, nil
	}

	// Single-character operators and punctuation
	l.advance()
	switch r {
	case ':':
		return token.Token{Type: token.COLON, Literal: ":", Pos: pos, SpaceBefore: sawSpace}, nil
	case '?':
		return token.Token{Type: token.QUESTION, Literal: "?", Pos: pos, SpaceBefore: sawSpace}, nil
	case '(':
		return token.Token{Type: token.LPAREN, Literal: "(", Pos: pos, SpaceBefore: sawSpace}, nil
	case ')':
		return token.Token{Type: token.RPAREN, Literal: ")", Pos: pos, SpaceBefore: sawSpace}, nil
	case '}':
		return token.Token{Type: token.RBRACE, Literal: "}", Pos: pos, SpaceBefore: sawSpace}, nil
	case '[':
		return token.Token{Type: token.LBRACK, Literal: "[", Pos: pos, SpaceBefore: sawSpace}, nil
	case ']':
		return token.Token{Type: token.RBRACK, Literal: "]", Pos: pos, SpaceBefore: sawSpace}, nil
	case ',':
		return token.Token{Type: token.COMMA, Literal: ",", Pos: pos, SpaceBefore: sawSpace}, nil
	case ';':
		return token.Token{Type: token.SEMI, Literal: ";", Pos: pos, SpaceBefore: sawSpace}, nil
	case '.':
		return token.Token{Type: token.DOT, Literal: ".", Pos: pos, SpaceBefore: sawSpace}, nil
	case '+':
		return token.Token{Type: token.PLUS, Literal: "+", Pos: pos, SpaceBefore: sawSpace}, nil
	case '-':
		return token.Token{Type: token.MINUS, Literal: "-", Pos: pos, SpaceBefore: sawSpace}, nil
	case '*':
		return token.Token{Type: token.STAR, Literal: "*", Pos: pos, SpaceBefore: sawSpace}, nil
	case '/':
		return token.Token{Type: token.SLASH, Literal: "/", Pos: pos, SpaceBefore: sawSpace}, nil
	case '%':
		return token.Token{Type: token.PERCENT, Literal: "%", Pos: pos, SpaceBefore: sawSpace}, nil
	case '=':
		return token.Token{Type: token.ASSIGN, Literal: "=", Pos: pos, SpaceBefore: sawSpace}, nil
	case '<':
		return token.Token{Type: token.LT, Literal: "<", Pos: pos, SpaceBefore: sawSpace}, nil
	case '>':
		return token.Token{Type: token.GT, Literal: ">", Pos: pos, SpaceBefore: sawSpace}, nil
	case '!':
		return token.Token{Type: token.BANG, Literal: "!", Pos: pos, SpaceBefore: sawSpace}, nil
	case '&':
		return token.Token{Type: token.BIT_AND, Literal: "&", Pos: pos, SpaceBefore: sawSpace}, nil
	case '|':
		return token.Token{Type: token.BIT_OR, Literal: "|", Pos: pos, SpaceBefore: sawSpace}, nil
	case '^':
		return token.Token{Type: token.BIT_XOR, Literal: "^", Pos: pos, SpaceBefore: sawSpace}, nil
	case '~':
		return token.Token{Type: token.TILDE, Literal: "~", Pos: pos, SpaceBefore: sawSpace}, nil
	}

	return token.Token{}, fmt.Errorf("%s: unexpected character %q", pos, r)
}

func (l *Lexer) scanStringSegment(startPos token.Pos, continuing bool) (token.Token, error) {
	var sb strings.Builder
	for !l.eof() {
		r := l.peek()
		if r == '"' {
			l.advance()
			if continuing {
				return token.Token{Type: token.STR_TAIL, Literal: sb.String(), Pos: startPos}, nil
			}
			return token.Token{Type: token.STRING, Literal: sb.String(), Pos: startPos}, nil
		}
		if r == '{' {
			l.advance()
			l.interpStack = append(l.interpStack, 0)
			if continuing {
				return token.Token{Type: token.STR_MID, Literal: sb.String(), Pos: startPos}, nil
			}
			return token.Token{Type: token.STR_HEAD, Literal: sb.String(), Pos: startPos}, nil
		}
		if r == '\\' {
			l.advance()
			if l.eof() {
				return token.Token{}, fmt.Errorf("%s: unterminated escape in string", l.curPos())
			}
			escPos := l.curPos()
			esc := l.advance()
			switch esc {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case '\\':
				sb.WriteByte('\\')
			case '"':
				sb.WriteByte('"')
			case '{':
				sb.WriteByte('{')
			case '}':
				sb.WriteByte('}')
			case '0':
				sb.WriteByte(0)
			case 'u':
				ur, err := l.scanUnicodeEscape(escPos)
				if err != nil {
					return token.Token{}, err
				}
				sb.WriteRune(ur)
			default:
				return token.Token{}, fmt.Errorf("%s: unknown escape sequence \\%c", l.curPos(), esc)
			}
			continue
		}
		if r == '\n' {
			return token.Token{}, fmt.Errorf("%s: unterminated string literal", startPos)
		}
		sb.WriteRune(l.advance())
	}
	return token.Token{}, fmt.Errorf("%s: unterminated string literal", startPos)
}

func (l *Lexer) scanUnicodeEscape(escPos token.Pos) (rune, error) {
	if l.eof() || l.peek() != '{' {
		return 0, fmt.Errorf("%s: expected '{' after \\u escape", escPos)
	}
	l.advance() // consume '{'
	var hexDigits strings.Builder
	for !l.eof() {
		r := l.peek()
		if r == '}' {
			l.advance() // consume '}'
			if hexDigits.Len() == 0 {
				return 0, fmt.Errorf("%s: empty unicode escape \\u{}", escPos)
			}
			code, err := strconv.ParseUint(hexDigits.String(), 16, 64)
			if err != nil || code > utf8.MaxRune || !utf8.ValidRune(rune(code)) {
				return 0, fmt.Errorf("%s: invalid unicode scalar value \\u{%s}", escPos, hexDigits.String())
			}
			return rune(code), nil
		}
		if r == '\n' || r == '"' {
			return 0, fmt.Errorf("%s: unterminated unicode escape", escPos)
		}
		if !isHexDigit(r) {
			return 0, fmt.Errorf("%s: invalid hex digit %q in unicode escape", l.curPos(), r)
		}
		hexDigits.WriteRune(l.advance())
	}
	return 0, fmt.Errorf("%s: unterminated unicode escape", escPos)
}

func (l *Lexer) scanIdent(startPos token.Pos) token.Token {
	start := l.pos
	for !l.eof() && isIdentPart(l.peek()) {
		l.advance()
	}
	lit := l.src[start:l.pos]
	return token.Token{
		Type:    token.LookupIdent(lit),
		Literal: lit,
		Pos:     startPos,
	}
}

func (l *Lexer) scanNumber(startPos token.Pos) (token.Token, error) {
	// Prefixed integer literals: 0x (hex), 0b (binary), 0o (octal)
	if l.peek() == '0' {
		next := l.peekNext()
		var (
			base       int
			baseName   string
			validDigit func(rune) bool
		)
		switch next {
		case 'x', 'X':
			base = 16
			baseName = "hex"
			validDigit = isHexDigit
		case 'b', 'B':
			base = 2
			baseName = "binary"
			validDigit = isBinDigit
		case 'o', 'O':
			base = 8
			baseName = "octal"
			validDigit = isOctDigit
		}
		if base != 0 {
			l.advance() // '0'
			l.advance() // prefix
			var digits strings.Builder
			for !l.eof() {
				r := l.peek()
				if validDigit(r) {
					digits.WriteRune(l.advance())
				} else if r == '_' {
					l.advance()
				} else {
					break
				}
			}
			if !l.eof() && isIdentPart(l.peek()) {
				return token.Token{}, fmt.Errorf("%s: invalid digit %q in %s literal", l.curPos(), l.peek(), baseName)
			}
			if digits.Len() == 0 {
				return token.Token{}, fmt.Errorf("%s: %s literal has no digits", startPos, baseName)
			}
			uval, err := strconv.ParseUint(digits.String(), base, 64)
			if err != nil {
				return token.Token{}, fmt.Errorf("%s: invalid %s integer literal: %w", startPos, baseName, err)
			}
			// Preserve full 64-bit bit pattern (e.g. 0xcbf29ce484222325) as two's-complement int64.
			return token.Token{Type: token.INT, Literal: strconv.FormatInt(int64(uval), 10), Pos: startPos}, nil
		}
	}

	var sb strings.Builder
	isFloat := false

	// Decimal integer part
	for !l.eof() {
		r := l.peek()
		if isDecDigit(r) {
			sb.WriteRune(l.advance())
		} else if r == '_' {
			l.advance()
		} else {
			break
		}
	}

	// Optional fractional part: `.digits`
	if !l.eof() && l.peek() == '.' && isDecDigit(l.peekNext()) {
		isFloat = true
		sb.WriteRune(l.advance()) // '.'
		for !l.eof() {
			r := l.peek()
			if isDecDigit(r) {
				sb.WriteRune(l.advance())
			} else if r == '_' {
				l.advance()
			} else {
				break
			}
		}
	}

	// Optional scientific exponent: `(e|E)[+|-]digits`
	if !l.eof() && (l.peek() == 'e' || l.peek() == 'E') {
		isFloat = true
		sb.WriteRune(l.advance()) // 'e' or 'E'
		if !l.eof() && (l.peek() == '+' || l.peek() == '-') {
			sb.WriteRune(l.advance())
		}
		expDigits := 0
		for !l.eof() {
			r := l.peek()
			if isDecDigit(r) {
				sb.WriteRune(l.advance())
				expDigits++
			} else if r == '_' {
				l.advance()
			} else {
				break
			}
		}
		if expDigits == 0 {
			return token.Token{}, fmt.Errorf("%s: float literal has no exponent digits", startPos)
		}
	}

	if !l.eof() && isIdentPart(l.peek()) {
		return token.Token{}, fmt.Errorf("%s: unexpected character %q in number literal", l.curPos(), l.peek())
	}

	if isFloat {
		return token.Token{Type: token.FLOAT, Literal: sb.String(), Pos: startPos}, nil
	}
	return token.Token{Type: token.INT, Literal: sb.String(), Pos: startPos}, nil
}

func isDecDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func isHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

func isBinDigit(r rune) bool {
	return r == '0' || r == '1'
}

func isOctDigit(r rune) bool {
	return r >= '0' && r <= '7'
}

func isIdentStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
