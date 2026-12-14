package token

import "fmt"

// Pos represents a 1-based source position.
type Pos struct {
	Line int
	Col  int
}

func (p Pos) String() string {
	return fmt.Sprintf("%d:%d", p.Line, p.Col)
}

// Type identifies the lexical category of a token.
type Type int

const (
	ILLEGAL Type = iota
	EOF
	NEWLINE

	// Identifiers and literals
	IDENT
	INT
	FLOAT
	STRING
	STR_HEAD // "text{
	STR_MID  // }text{
	STR_TAIL // }text"

	// Operators and punctuation
	COLON    // :
	QUESTION // ?
	ARROW    // ->
	PIPE     // |>
	LPAREN   // (
	RPAREN   // )
	LBRACE   // {
	RBRACE   // }
	LBRACK   // [
	RBRACK   // ]
	COMMA    // ,
	SEMI     // ;
	DOT      // .

	PLUS    // +
	MINUS   // -
	STAR    // *
	SLASH   // /
	PERCENT // %

	ASSIGN  // = (default parameters & named args / copy-update only)
	EQ      // ==
	NEQ     // !=
	LT      // <
	LTE     // <=
	GT      // >
	GTE     // >=
	AND     // &&
	OR      // ||
	BANG    // !
	BIT_AND // &
	BIT_OR  // |
	BIT_XOR // ^
	SHL     // <<
	SHR     // >>
	USHR    // >>>
	TILDE   // ~

	// Keywords (7)
	IMPORT
	DEF
	MEMO
	USING
	IF
	ELSE
	ENTRY

	// Reserved literals (3)
	TRUE
	FALSE
	NIL
)

var typeNames = map[Type]string{
	ILLEGAL:  "ILLEGAL",
	EOF:      "EOF",
	NEWLINE:  "NEWLINE",
	IDENT:    "IDENT",
	INT:      "INT",
	FLOAT:    "FLOAT",
	STRING:   "STRING",
	STR_HEAD: "STR_HEAD",
	STR_MID:  "STR_MID",
	STR_TAIL: "STR_TAIL",
	COLON:    ":",
	QUESTION: "?",
	ARROW:    "->",
	PIPE:     "|>",
	LPAREN:   "(",
	RPAREN:   ")",
	LBRACE:   "{",
	RBRACE:   "}",
	LBRACK:   "[",
	RBRACK:   "]",
	COMMA:    ",",
	SEMI:     ";",
	DOT:      ".",
	PLUS:     "+",
	MINUS:    "-",
	STAR:     "*",
	SLASH:    "/",
	PERCENT:  "%",
	ASSIGN:   "=",
	EQ:       "==",
	NEQ:      "!=",
	LT:       "<",
	LTE:      "<=",
	GT:       ">",
	GTE:      ">=",
	AND:      "&&",
	OR:       "||",
	BANG:     "!",
	BIT_AND:  "&",
	BIT_OR:   "|",
	BIT_XOR:  "^",
	SHL:      "<<",
	SHR:      ">>",
	USHR:     ">>>",
	TILDE:    "~",
	IMPORT:   "import",
	DEF:      "def",
	MEMO:     "memo",
	USING:    "using",
	IF:       "if",
	ELSE:     "else",
	ENTRY:    "entry",
	TRUE:  "true",
	FALSE: "false",
	NIL:   "nil",
}

func (t Type) String() string {
	if s, ok := typeNames[t]; ok {
		return s
	}
	return fmt.Sprintf("TOKEN(%d)", int(t))
}

var keywords = map[string]Type{
	"import": IMPORT,
	"def":    DEF,
	"memo":   MEMO,
	"using":  USING,
	"if":     IF,
	"else":   ELSE,
	"entry":  ENTRY,
	"true":   TRUE,
	"false":  FALSE,
	"nil":    NIL,
}

// LookupIdent returns the keyword token type or IDENT.
func LookupIdent(ident string) Type {
	if tok, ok := keywords[ident]; ok {
		return tok
	}
	return IDENT
}

// Token represents a single lexical token.
type Token struct {
	Type        Type
	Literal     string
	Pos         Pos
	SpaceBefore bool
}

func (t Token) String() string {
	if t.Literal != "" {
		return fmt.Sprintf("%s(%q)@%s", t.Type, t.Literal, t.Pos)
	}
	return fmt.Sprintf("%s@%s", t.Type, t.Pos)
}
