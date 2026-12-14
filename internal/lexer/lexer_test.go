package lexer_test

import (
	"math"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/lexer"
	"github.com/JDK8u341/soli/internal/parser"
	"github.com/JDK8u341/soli/internal/token"
)

func TestIntegerLiterals(t *testing.T) {
	cases := []struct {
		src     string
		wantLit string
		wantVal int64
	}{
		{"0", "0", 0},
		{"42", "42", 42},
		{"1_000_000", "1000000", 1_000_000},
		{"0x0", "0", 0},
		{"0xff", "255", 255},
		{"0XFF", "255", 255},
		{"0xDEAD_BEEF", "3735928559", 0xDEADBEEF},
		{"0x_10", "16", 16},
		{"0x7fff_ffff_ffff_ffff", "9223372036854775807", math.MaxInt64},
		{"0x8000_0000_0000_0000", "-9223372036854775808", math.MinInt64},
		{"0xffff_ffff_ffff_ffff", "-1", -1},
		{"0xcbf29ce484222325", "-3750763034362895579", -3750763034362895579},
		{"0b0", "0", 0},
		{"0b1", "1", 1},
		{"0b1010_0101", "165", 0b10100101},
		{"0B1111_0000", "240", 0b11110000},
		{"0b_101", "5", 5},
		{"0o0", "0", 0},
		{"0o755", "493", 0o755},
		{"0O1_2_3", "83", 0o123},
		{"0o_77", "63", 0o77},
	}

	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			toks, err := lexer.Tokenize(tc.src)
			if err != nil {
				t.Fatalf("Tokenize(%q) unexpected error: %v", tc.src, err)
			}
			if len(toks) != 2 || toks[0].Type != token.INT || toks[1].Type != token.EOF {
				t.Fatalf("Tokenize(%q) = %v, want [INT, EOF]", tc.src, toks)
			}
			if toks[0].Literal != tc.wantLit {
				t.Fatalf("Tokenize(%q).Literal = %q, want %q", tc.src, toks[0].Literal, tc.wantLit)
			}

			// Verify end-to-end parser compatibility
			prog, err := parser.Parse("def main { " + tc.src + " }")
			if err != nil {
				t.Fatalf("parser.Parse(%q) failed: %v", tc.src, err)
			}
			def := prog.Decls[0].(*ast.DefDecl)
			intLit, ok := def.Result.(*ast.IntLit)
			if !ok {
				t.Fatalf("expected *ast.IntLit, got %T", def.Result)
			}
			if intLit.Value != tc.wantVal {
				t.Fatalf("parsed IntLit = %d, want %d", intLit.Value, tc.wantVal)
			}
		})
	}
}

func TestFloatAndScientificLiterals(t *testing.T) {
	cases := []struct {
		src     string
		wantLit string
		wantVal float64
	}{
		{"0.5", "0.5", 0.5},
		{"3.14", "3.14", 3.14},
		{"3.14_15", "3.1415", 3.1415},
		{"1e5", "1e5", 1e5},
		{"1E5", "1E5", 1e5},
		{"2.5e-3", "2.5e-3", 2.5e-3},
		{"1E+2", "1E+2", 1e+2},
		{"0e0", "0e0", 0.0},
		{"1_000.5_0e-2", "1000.50e-2", 10.005},
		{"6.022_140e+2_3", "6.022140e+23", 6.022140e23},
	}

	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			toks, err := lexer.Tokenize(tc.src)
			if err != nil {
				t.Fatalf("Tokenize(%q) unexpected error: %v", tc.src, err)
			}
			if len(toks) != 2 || toks[0].Type != token.FLOAT || toks[1].Type != token.EOF {
				t.Fatalf("Tokenize(%q) = %v, want [FLOAT, EOF]", tc.src, toks)
			}
			if toks[0].Literal != tc.wantLit {
				t.Fatalf("Tokenize(%q).Literal = %q, want %q", tc.src, toks[0].Literal, tc.wantLit)
			}

			prog, err := parser.Parse("def main { " + tc.src + " }")
			if err != nil {
				t.Fatalf("parser.Parse(%q) failed: %v", tc.src, err)
			}
			def := prog.Decls[0].(*ast.DefDecl)
			fltLit, ok := def.Result.(*ast.FloatLit)
			if !ok {
				t.Fatalf("expected *ast.FloatLit, got %T", def.Result)
			}
			if math.Abs(fltLit.Value-tc.wantVal) > 1e-12*math.Max(1, math.Abs(tc.wantVal)) {
				t.Fatalf("parsed FloatLit = %g, want %g", fltLit.Value, tc.wantVal)
			}
		})
	}
}

func TestNumberMethodChaining(t *testing.T) {
	cases := []struct {
		src       string
		firstType token.Type
		firstLit  string
		method    string
	}{
		{"0xff:to_str()", token.INT, "255", "to_str"},
		{"0b1010:is_even()", token.INT, "10", "is_even"},
		{"0o755:to_float()", token.INT, "493", "to_float"},
		{"1e5:to_int()", token.FLOAT, "1e5", "to_int"},
		{"2.5e-1:ceil()", token.FLOAT, "2.5e-1", "ceil"},
	}

	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			toks, err := lexer.Tokenize(tc.src)
			if err != nil {
				t.Fatalf("Tokenize(%q) error: %v", tc.src, err)
			}
			if len(toks) != 6 {
				t.Fatalf("got %d tokens (%v), want 6", len(toks), toks)
			}
			if toks[0].Type != tc.firstType || toks[0].Literal != tc.firstLit {
				t.Fatalf("tok[0] = %v, want %s(%q)", toks[0], tc.firstType, tc.firstLit)
			}
			if toks[1].Type != token.COLON {
				t.Fatalf("tok[1] = %v, want COLON", toks[1])
			}
			if toks[2].Type != token.IDENT || toks[2].Literal != tc.method {
				t.Fatalf("tok[2] = %v, want IDENT(%q)", toks[2], tc.method)
			}
		})
	}
}

func TestInvalidNumberLiterals(t *testing.T) {
	bad := []string{
		"0x",
		"0x_",
		"0X",
		"0b",
		"0b_",
		"0o",
		"0o_",
		"0b102",
		"0o78",
		"0x1g",
		"0x1_0000_0000_0000_0000",
		"1e",
		"1e+",
		"1e-",
		"2.5e-",
		"1E_",
		"1e5e2",
		"123abc",
	}

	for _, src := range bad {
		t.Run(src, func(t *testing.T) {
			toks, err := lexer.Tokenize(src)
			if err == nil {
				t.Fatalf("Tokenize(%q) expected error, got tokens %v", src, toks)
			}
		})
	}
}

func TestStringEscapesAndUnicode(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{`"hello\nworld"`, "hello\nworld"},
		{`"a\tb\rc\\d\"e\{f\}g"`, "a\tb\rc\\d\"e{f}g"},
		{`"\0"`, "\x00"},
		{`"a\0b"`, "a\x00b"},
		{`"\u{41}"`, "A"},
		{`"\u{0041}"`, "A"},
		{`"\u{00000041}"`, "A"},
		{`"\u{0}"`, "\x00"},
		{`"\u{4E2D}\u{6587}"`, "中文"},
		{`"\u{1F600}"`, "😀"},
		{`"\u{10FFFF}"`, "\U0010FFFF"},
		{`"brace \u{7B} ok \u{7D}"`, "brace { ok }"},
	}

	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			toks, err := lexer.Tokenize(tc.src)
			if err != nil {
				t.Fatalf("Tokenize(%q) error: %v", tc.src, err)
			}
			if len(toks) != 2 || toks[0].Type != token.STRING || toks[1].Type != token.EOF {
				t.Fatalf("Tokenize(%q) = %v, want [STRING, EOF]", tc.src, toks)
			}
			if toks[0].Literal != tc.want {
				t.Fatalf("Tokenize(%q).Literal = %q (len %d), want %q (len %d)",
					tc.src, toks[0].Literal, len(toks[0].Literal), tc.want, len(tc.want))
			}
		})
	}
}

func TestInvalidStringEscapes(t *testing.T) {
	bad := []string{
		`"\u"`,
		`"\u1234"`,
		`"\u{}"`,
		`"\u{GGGG}"`,
		`"\u{D800}"`,
		`"\u{DFFF}"`,
		`"\u{110000}"`,
		`"\u{FFFFFFFFFFFFFFFFF}"`,
		`"\u{41"`,
		"\"\\u{41\n}\"",
		`"\q"`,
		`"unterminated`,
	}

	for _, src := range bad {
		t.Run(src, func(t *testing.T) {
			toks, err := lexer.Tokenize(src)
			if err == nil {
				t.Fatalf("Tokenize(%q) expected error, got %v", src, toks)
			}
		})
	}
}

func TestStringInterpolationPreserved(t *testing.T) {
	src := `"hi {name} \u{1F600} hex={0xff} escaped=\{ok\} tail\0!"`
	toks, err := lexer.Tokenize(src)
	if err != nil {
		t.Fatalf("Tokenize error: %v", err)
	}

	wantTypes := []token.Type{
		token.STR_HEAD, // "hi {
		token.IDENT,    // name
		token.STR_MID,  // } 😀 hex={
		token.INT,      // 255
		token.STR_TAIL, // } escaped={ok} tail\0!"
		token.EOF,
	}
	if len(toks) != len(wantTypes) {
		t.Fatalf("got %d tokens (%v), want %d", len(toks), toks, len(wantTypes))
	}
	for i, wt := range wantTypes {
		if toks[i].Type != wt {
			t.Fatalf("tok[%d] = %v, want type %s", i, toks[i], wt)
		}
	}
	if toks[0].Literal != "hi " {
		t.Fatalf("STR_HEAD = %q, want %q", toks[0].Literal, "hi ")
	}
	if toks[2].Literal != " 😀 hex=" {
		t.Fatalf("STR_MID = %q, want %q", toks[2].Literal, " 😀 hex=")
	}
	if toks[3].Literal != "255" {
		t.Fatalf("INT = %q, want %q", toks[3].Literal, "255")
	}
	if toks[4].Literal != " escaped={ok} tail\x00!" {
		t.Fatalf("STR_TAIL = %q, want %q", toks[4].Literal, " escaped={ok} tail\x00!")
	}
}

func TestNestedNamedCallAndBracesInInterpolation(t *testing.T) {
	src := `"val={if true { pt(x = 1e2).x } else { 0 }}"`
	toks, err := lexer.Tokenize(src)
	if err != nil {
		t.Fatalf("Tokenize error: %v", err)
	}
	wantTypes := []token.Type{
		token.STR_HEAD,
		token.IF,
		token.TRUE,
		token.LBRACE,
		token.IDENT,
		token.LPAREN,
		token.IDENT,
		token.ASSIGN,
		token.FLOAT,
		token.RPAREN,
		token.DOT,
		token.IDENT,
		token.RBRACE,
		token.ELSE,
		token.LBRACE,
		token.INT,
		token.RBRACE,
		token.STR_TAIL,
		token.EOF,
	}
	if len(toks) != len(wantTypes) {
		t.Fatalf("got %d tokens (%v), want %d", len(toks), toks, len(wantTypes))
	}
	for i, wt := range wantTypes {
		if toks[i].Type != wt {
			t.Fatalf("tok[%d] = %v, want %s", i, toks[i], wt)
		}
	}
}

func TestCommentsNewlinesAndOperators(t *testing.T) {
	src := `
// line comment
def f(x)(using x |> g -> y;) {
    /* block
       comment */
    y: == 0x10 && !false || true
}
`
	toks, err := lexer.Tokenize(src)
	if err != nil {
		t.Fatalf("Tokenize error: %v", err)
	}
	// Ensure no two consecutive NEWLINE tokens exist
	for i := 1; i < len(toks); i++ {
		if toks[i].Type == token.NEWLINE && toks[i-1].Type == token.NEWLINE {
			t.Fatalf("consecutive NEWLINE tokens at index %d", i)
		}
	}
	// Ensure block comment error is reported
	if _, err := lexer.Tokenize("/* unclosed"); err == nil || !strings.Contains(err.Error(), "unterminated block comment") {
		t.Fatalf("expected unterminated block comment error, got %v", err)
	}
}

func TestTernaryAndSpaceBeforeTokens(t *testing.T) {
	toks, err := lexer.Tokenize("cond ? a:m : b")
	if err != nil {
		t.Fatalf("Tokenize error: %v", err)
	}
	// cond, ?, a, :, m, :, b, EOF
	if len(toks) != 8 {
		t.Fatalf("got %d tokens: %v", len(toks), toks)
	}
	if toks[1].Type != token.QUESTION || !toks[1].SpaceBefore {
		t.Fatalf("tok[1] = %+v, want QUESTION with SpaceBefore=true", toks[1])
	}
	if toks[3].Type != token.COLON || toks[3].SpaceBefore {
		t.Fatalf("tok[3] = %+v, want COLON with SpaceBefore=false", toks[3])
	}
	if toks[5].Type != token.COLON || !toks[5].SpaceBefore {
		t.Fatalf("tok[5] = %+v, want COLON with SpaceBefore=true", toks[5])
	}
}
