package lexer

import (
	"fmt"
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

func (l *Lexer) skipSpacesAndComments() (bool, error) {
	sawNewline := false
	for !l.eof() {
		r := l.peek()
		switch {
		case r == ' ' || r == '\t' || r == '\r':
			l.advance()
		case r == '\n':
			l.advance()
			sawNewline = true
		case r == '/' && l.peekNext() == '/':
			for !l.eof() && l.peek() != '\n' {
				l.advance()
			}
		case r == '/' && l.peekNext() == '*':
			startPos := l.curPos()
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
				return false, fmt.Errorf("%s: unterminated block comment", startPos)
			}
		default:
			return sawNewline, nil
		}
	}
	return sawNewline, nil
}

// Next returns the next token from the input stream.
func (l *Lexer) Next() (token.Token, error) {
	nlPos := l.curPos()
	sawNewline, err := l.skipSpacesAndComments()
	if err != nil {
		return token.Token{}, err
	}
	if sawNewline {
		return token.Token{Type: token.NEWLINE, Literal: "\n", Pos: nlPos}, nil
	}
	if l.eof() {
		if len(l.interpStack) > 0 {
			return token.Token{}, fmt.Errorf("%s: unterminated string interpolation", l.curPos())
		}
		return token.Token{Type: token.EOF, Pos: l.curPos()}, nil
	}

	pos := l.curPos()
	r := l.peek()

	// String literal or interpolated string start
	if r == '"' {
		l.advance()
		return l.scanStringSegment(pos, false)
	}

	// Closing brace may resume an interpolated string
	if r == '}' && len(l.interpStack) > 0 {
		top := len(l.interpStack) - 1
		if l.interpStack[top] == 0 {
			l.advance() // consume '}'
			l.interpStack = l.interpStack[:top]
			return l.scanStringSegment(pos, true)
		}
		l.interpStack[top]--
		l.advance()
		return token.Token{Type: token.RBRACE, Literal: "}", Pos: pos}, nil
	}

	// Track nested '{' inside string interpolation
	if r == '{' {
		if len(l.interpStack) > 0 {
			l.interpStack[len(l.interpStack)-1]++
		}
		l.advance()
		return token.Token{Type: token.LBRACE, Literal: "{", Pos: pos}, nil
	}

	// Record opener `#{`
	if r == '#' && l.peekNext() == '{' {
		if len(l.interpStack) > 0 {
			l.interpStack[len(l.interpStack)-1]++
		}
		l.advance()
		l.advance()
		return token.Token{Type: token.HASH_LBRACE, Literal: "#{", Pos: pos}, nil
	}

	// Identifiers and keywords
	if isIdentStart(r) {
		return l.scanIdent(pos), nil
	}

	// Numbers
	if unicode.IsDigit(r) {
		return l.scanNumber(pos)
	}

	// Two-character operators
	next := l.peekNext()
	switch {
	case r == '-' && next == '>':
		l.advance()
		l.advance()
		return token.Token{Type: token.ARROW, Literal: "->", Pos: pos}, nil
	case r == '|' && next == '>':
		l.advance()
		l.advance()
		return token.Token{Type: token.PIPE, Literal: "|>", Pos: pos}, nil
	case r == '=' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.EQ, Literal: "==", Pos: pos}, nil
	case r == '!' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.NEQ, Literal: "!=", Pos: pos}, nil
	case r == '<' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.LTE, Literal: "<=", Pos: pos}, nil
	case r == '>' && next == '=':
		l.advance()
		l.advance()
		return token.Token{Type: token.GTE, Literal: ">=", Pos: pos}, nil
	case r == '&' && next == '&':
		l.advance()
		l.advance()
		return token.Token{Type: token.AND, Literal: "&&", Pos: pos}, nil
	case r == '|' && next == '|':
		l.advance()
		l.advance()
		return token.Token{Type: token.OR, Literal: "||", Pos: pos}, nil
	}

	// Single-character operators and punctuation
	l.advance()
	switch r {
	case ':':
		return token.Token{Type: token.COLON, Literal: ":", Pos: pos}, nil
	case '(':
		return token.Token{Type: token.LPAREN, Literal: "(", Pos: pos}, nil
	case ')':
		return token.Token{Type: token.RPAREN, Literal: ")", Pos: pos}, nil
	case '}':
		return token.Token{Type: token.RBRACE, Literal: "}", Pos: pos}, nil
	case '[':
		return token.Token{Type: token.LBRACK, Literal: "[", Pos: pos}, nil
	case ']':
		return token.Token{Type: token.RBRACK, Literal: "]", Pos: pos}, nil
	case ',':
		return token.Token{Type: token.COMMA, Literal: ",", Pos: pos}, nil
	case ';':
		return token.Token{Type: token.SEMI, Literal: ";", Pos: pos}, nil
	case '.':
		return token.Token{Type: token.DOT, Literal: ".", Pos: pos}, nil
	case '+':
		return token.Token{Type: token.PLUS, Literal: "+", Pos: pos}, nil
	case '-':
		return token.Token{Type: token.MINUS, Literal: "-", Pos: pos}, nil
	case '*':
		return token.Token{Type: token.STAR, Literal: "*", Pos: pos}, nil
	case '/':
		return token.Token{Type: token.SLASH, Literal: "/", Pos: pos}, nil
	case '%':
		return token.Token{Type: token.PERCENT, Literal: "%", Pos: pos}, nil
	case '=':
		return token.Token{Type: token.ASSIGN, Literal: "=", Pos: pos}, nil
	case '<':
		return token.Token{Type: token.LT, Literal: "<", Pos: pos}, nil
	case '>':
		return token.Token{Type: token.GT, Literal: ">", Pos: pos}, nil
	case '!':
		return token.Token{Type: token.BANG, Literal: "!", Pos: pos}, nil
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
	var sb strings.Builder
	isFloat := false
	for !l.eof() {
		r := l.peek()
		if unicode.IsDigit(r) {
			sb.WriteRune(l.advance())
		} else if r == '_' {
			l.advance()
		} else if r == '.' && !isFloat && unicode.IsDigit(l.peekNext()) {
			isFloat = true
			sb.WriteRune(l.advance())
		} else {
			break
		}
	}
	if isFloat {
		return token.Token{Type: token.FLOAT, Literal: sb.String(), Pos: startPos}, nil
	}
	return token.Token{Type: token.INT, Literal: sb.String(), Pos: startPos}, nil
}

func isIdentStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
