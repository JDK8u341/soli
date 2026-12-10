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
	COLON       // :
	ARROW       // ->
	PIPE        // |>
	HASH_LBRACE // #{
	LPAREN      // (
	RPAREN      // )
	LBRACE      // {
	RBRACE      // }
	LBRACK      // [
	RBRACK      // ]
	COMMA       // ,
	SEMI        // ;
	DOT         // .

	PLUS    // +
	MINUS   // -
	STAR    // *
	SLASH   // /
	PERCENT // %

	ASSIGN // =
	EQ     // ==
	NEQ    // !=
	LT     // <
	LTE    // <=
	GT     // >
	GTE    // >=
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

	// Keywords
	DEF
	MEMO
	EFFECT
	USING
	NEW
	FN
	STATE
	IF
	ELSE
	RETURN
	ENTRY
	LET
	PERFORM
	HANDLE
	WITH
	RUN_ST
	IMPORT

	// Reserved literals (3)
	TRUE
	FALSE
	NIL
)

var typeNames = map[Type]string{
	ILLEGAL:     "ILLEGAL",
	EOF:         "EOF",
	NEWLINE:     "NEWLINE",
	IDENT:       "IDENT",
	INT:         "INT",
	FLOAT:       "FLOAT",
	STRING:      "STRING",
	STR_HEAD:    "STR_HEAD",
	STR_MID:     "STR_MID",
	STR_TAIL:    "STR_TAIL",
	COLON:       ":",
	ARROW:       "->",
	PIPE:        "|>",
	HASH_LBRACE: "#{",
	LPAREN:      "(",
	RPAREN:      ")",
	LBRACE:      "{",
	RBRACE:      "}",
	LBRACK:      "[",
	RBRACK:      "]",
	COMMA:       ",",
	SEMI:        ";",
	DOT:         ".",
	PLUS:        "+",
	MINUS:       "-",
	STAR:        "*",
	SLASH:       "/",
	PERCENT:     "%",
	ASSIGN:      "=",
	EQ:          "==",
	NEQ:         "!=",
	LT:          "<",
	LTE:         "<=",
	GT:          ">",
	GTE:         ">=",
	AND:         "&&",
	OR:          "||",
	BANG:        "!",
	BIT_AND:     "&",
	BIT_OR:      "|",
	BIT_XOR:     "^",
	SHL:         "<<",
	SHR:         ">>",
	USHR:        ">>>",
	TILDE:       "~",
	DEF:         "def",
	MEMO:        "memo",
	EFFECT:      "effect",
	USING:       "using",
	NEW:         "new",
	FN:          "fn",
	STATE:       "state",
	IF:          "if",
	ELSE:        "else",
	RETURN:      "return",
	ENTRY:       "entry",
	LET:         "let",
	PERFORM:     "perform",
	HANDLE:      "handle",
	WITH:        "with",
	RUN_ST:      "run_st",
	IMPORT:      "import",
	TRUE:        "true",
	FALSE:       "false",
	NIL:         "nil",
}

func (t Type) String() string {
	if s, ok := typeNames[t]; ok {
		return s
	}
	return fmt.Sprintf("TOKEN(%d)", int(t))
}

var keywords = map[string]Type{
	"def":     DEF,
	"memo":    MEMO,
	"effect":  EFFECT,
	"using":   USING,
	"new":     NEW,
	"fn":      FN,
	"state":   STATE,
	"if":      IF,
	"else":    ELSE,
	"return":  RETURN,
	"entry":   ENTRY,
	"let":     LET,
	"perform": PERFORM,
	"handle":  HANDLE,
	"with":    WITH,
	"run_st":  RUN_ST,
	"import":  IMPORT,
	"true":    TRUE,
	"false":   FALSE,
	"nil":     NIL,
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
	Type    Type
	Literal string
	Pos     Pos
}

func (t Token) String() string {
	if t.Literal != "" {
		return fmt.Sprintf("%s(%q)@%s", t.Type, t.Literal, t.Pos)
	}
	return fmt.Sprintf("%s@%s", t.Type, t.Pos)
}
