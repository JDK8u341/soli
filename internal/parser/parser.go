package parser

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/lexer"
	"github.com/JDK8u341/soli/internal/token"
)

// Parse tokenizes and parses a Soli source file into an AST Program.
func Parse(src string) (*ast.Program, error) {
	toks, err := lexer.Tokenize(src)
	if err != nil {
		return nil, err
	}
	p := &Parser{toks: toks}
	return p.parseProgram()
}

// Parser is a recursive-descent parser for Pure Soli (5-keyword expression kernel).
type Parser struct {
	toks             []token.Token
	pos              int
	ternaryElseDepth int
	colonChoices     map[int]bool // speculative decision for `:` before same-line `-`: true=trigger, false=delimiter
}

type ambiguousColonSignal struct {
	colonIdx int
	pos      token.Pos
}

func (s *ambiguousColonSignal) Error() string {
	return fmt.Sprintf("%s: ambiguous `:` before `-` in ternary expression; use parentheses to disambiguate", s.pos)
}

type ambiguousColonError struct {
	pos token.Pos
}

func (e *ambiguousColonError) Error() string {
	return fmt.Sprintf("%s: ambiguous `:` before `-` in ternary expression (could be postfix trigger `expr:` or ternary delimiter `:`); use parentheses to disambiguate (e.g. `-(expr:)` or `(expr:) - ...`)", e.pos)
}

func (p *Parser) cur() token.Token {
	if p.pos >= len(p.toks) {
		return token.Token{Type: token.EOF}
	}
	return p.toks[p.pos]
}

func (p *Parser) peek(offset int) token.Token {
	idx := p.pos + offset
	if idx < 0 || idx >= len(p.toks) {
		return token.Token{Type: token.EOF}
	}
	return p.toks[idx]
}

// peekNonNewline returns the next non-NEWLINE token starting from start.
func (p *Parser) peekNonNewline(start int) (token.Token, int) {
	i := start
	for i < len(p.toks) && p.toks[i].Type == token.NEWLINE {
		i++
	}
	if i >= len(p.toks) {
		return token.Token{Type: token.EOF}, i
	}
	return p.toks[i], i
}

func (p *Parser) advance() token.Token {
	t := p.cur()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

func (p *Parser) skipNewlines() {
	for p.cur().Type == token.NEWLINE {
		p.advance()
	}
}

func (p *Parser) skipTerminators() {
	for p.cur().Type == token.NEWLINE || p.cur().Type == token.SEMI {
		p.advance()
	}
}

func (p *Parser) expect(tt token.Type) (token.Token, error) {
	t := p.cur()
	if t.Type != tt {
		return token.Token{}, fmt.Errorf("%s: expected %s, got %s", t.Pos, tt, t)
	}
	p.advance()
	return t, nil
}

func (p *Parser) parseProgram() (*ast.Program, error) {
	prog := &ast.Program{}
	p.skipTerminators()
	for p.cur().Type != token.EOF {
		switch p.cur().Type {
		case token.IMPORT:
			imp, err := p.parseImportDecl()
			if err != nil {
				return nil, err
			}
			prog.Decls = append(prog.Decls, imp)
		case token.MEMO, token.DEF:
			d, err := p.parseDefDecl()
			if err != nil {
				return nil, err
			}
			prog.Decls = append(prog.Decls, d)
		case token.ENTRY:
			e, err := p.parseEntryDecl()
			if err != nil {
				return nil, err
			}
			prog.Decls = append(prog.Decls, e)
		default:
			return nil, fmt.Errorf("%s: unexpected token %s at top level (expected `import`, `memo def`, `def`, or `entry`)", p.cur().Pos, p.cur())
		}
		p.skipTerminators()
	}
	return prog, nil
}

func (p *Parser) parseImportDecl() (*ast.ImportDecl, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.IMPORT); err != nil {
		return nil, err
	}
	pathTok, err := p.expect(token.STRING)
	if err != nil {
		return nil, err
	}
	return &ast.ImportDecl{Pos: pos, Path: pathTok.Literal}, nil
}

func (p *Parser) parseDefDecl() (*ast.DefDecl, error) {
	pos := p.cur().Pos
	isMemo := false
	if p.cur().Type == token.MEMO {
		isMemo = true
		p.advance()
		p.skipNewlines()
	}
	if _, err := p.expect(token.DEF); err != nil {
		return nil, err
	}
	nameTok, err := p.expect(token.IDENT)
	if err != nil {
		return nil, err
	}

	d := &ast.DefDecl{
		Pos:    pos,
		IsMemo: isMemo,
		Name:   nameTok.Literal,
	}

	// Optional params `(...)` (same line) and/or using header `(using ...)` (same or next line).
	// Do NOT consume a next-line `(...)` that is not `(using ...)` so bodyless `def P\n(P, 1)`
	// preserves `(P, 1)` as the enclosing def's trailing tuple expression.
	if p.cur().Type == token.LPAREN {
		nextTok, _ := p.peekNonNewline(p.pos + 1)
		if nextTok.Type == token.USING {
			usings, err := p.parseUsingHeader()
			if err != nil {
				return nil, err
			}
			d.Usings = usings
		} else {
			params, defaults, err := p.parseDefParamList()
			if err != nil {
				return nil, err
			}
			d.Params = params
			d.ParamDefaults = defaults
			if nextLP, idx := p.peekNonNewline(p.pos); nextLP.Type == token.LPAREN {
				afterParen, _ := p.peekNonNewline(idx + 1)
				if afterParen.Type == token.USING {
					p.pos = idx
					usings, err := p.parseUsingHeader()
					if err != nil {
						return nil, err
					}
					d.Usings = usings
				}
			}
		}
	} else if nextLP, idx := p.peekNonNewline(p.pos); nextLP.Type == token.LPAREN {
		afterParen, _ := p.peekNonNewline(idx + 1)
		if afterParen.Type == token.USING {
			p.pos = idx
			usings, err := p.parseUsingHeader()
			if err != nil {
				return nil, err
			}
			d.Usings = usings
		}
	}

	if nextLB, idx := p.peekNonNewline(p.pos); nextLB.Type != token.LBRACE {
		return d, nil
	} else {
		p.pos = idx
	}
	if err := p.parseDefBody(d); err != nil {
		return nil, err
	}
	return d, nil
}

// parseDefBody parses `{ { using | def } [ trailingExpr ] }`.
// The optional trailing expression becomes the def's anonymous lazy `using` output (`:`).
func (p *Parser) parseDefBody(d *ast.DefDecl) error {
	if _, err := p.expect(token.LBRACE); err != nil {
		return err
	}
	p.skipTerminators()

	for p.cur().Type != token.RBRACE && p.cur().Type != token.EOF {
		switch p.cur().Type {
		case token.MEMO, token.DEF:
			nested, err := p.parseDefDecl()
			if err != nil {
				return err
			}
			d.Members = append(d.Members, nested)
		case token.USING:
			u, err := p.parseUsingItem()
			if err != nil {
				return err
			}
			d.Usings = append(d.Usings, u)
		case token.COLON:
			return fmt.Errorf("%s: `: { ... }` output blocks are not supported; write the output expression directly as the final expression of `def %s`", p.cur().Pos, d.Name)
		default:
			expr, err := p.parseExpr()
			if err != nil {
				return err
			}
			d.Result = expr
			p.skipTerminators()
			if p.cur().Type != token.RBRACE {
				return fmt.Errorf("%s: expected '}' after trailing output expression in def %q (got %s)", p.cur().Pos, d.Name, p.cur())
			}
		}
		p.skipTerminators()
	}
	if _, err := p.expect(token.RBRACE); err != nil {
		return err
	}
	return nil
}

func (p *Parser) parseDefParamList() ([]string, []ast.Expr, error) {
	if _, err := p.expect(token.LPAREN); err != nil {
		return nil, nil, err
	}
	savedDepth := p.ternaryElseDepth
	p.ternaryElseDepth = 0
	defer func() { p.ternaryElseDepth = savedDepth }()
	p.skipNewlines()
	var params []string
	var defaults []ast.Expr
	hasDefault := false
	for p.cur().Type != token.RPAREN && p.cur().Type != token.EOF {
		tok, err := p.expect(token.IDENT)
		if err != nil {
			return nil, nil, err
		}
		params = append(params, tok.Literal)
		var defExpr ast.Expr
		if p.cur().Type == token.ASSIGN {
			p.advance()
			defExpr, err = p.parseExpr()
			if err != nil {
				return nil, nil, err
			}
			hasDefault = true
		}
		defaults = append(defaults, defExpr)
		p.skipNewlines()
		if p.cur().Type == token.COMMA {
			p.advance()
			p.skipNewlines()
		} else {
			break
		}
	}
	if _, err := p.expect(token.RPAREN); err != nil {
		return nil, nil, err
	}
	if !hasDefault {
		defaults = nil
	}
	return params, defaults, nil
}

func (p *Parser) parseParamList() ([]string, error) {
	if _, err := p.expect(token.LPAREN); err != nil {
		return nil, err
	}
	p.skipNewlines()
	var params []string
	for p.cur().Type != token.RPAREN && p.cur().Type != token.EOF {
		tok, err := p.expect(token.IDENT)
		if err != nil {
			return nil, err
		}
		params = append(params, tok.Literal)
		p.skipNewlines()
		if p.cur().Type == token.COMMA {
			p.advance()
			p.skipNewlines()
		} else {
			break
		}
	}
	if _, err := p.expect(token.RPAREN); err != nil {
		return nil, err
	}
	return params, nil
}

func (p *Parser) parseUsingHeader() ([]*ast.UsingItem, error) {
	if _, err := p.expect(token.LPAREN); err != nil {
		return nil, err
	}
	p.skipTerminators()
	var items []*ast.UsingItem
	for p.cur().Type != token.RPAREN && p.cur().Type != token.EOF {
		item, err := p.parseUsingItem()
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		for p.cur().Type == token.SEMI || p.cur().Type == token.COMMA || p.cur().Type == token.NEWLINE {
			p.advance()
		}
	}
	if _, err := p.expect(token.RPAREN); err != nil {
		return nil, err
	}
	return items, nil
}

func (p *Parser) parseUsingItem() (*ast.UsingItem, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.USING); err != nil {
		return nil, err
	}
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	item := &ast.UsingItem{
		Pos:  pos,
		Expr: expr,
	}

	if nextTok, idx := p.peekNonNewline(p.pos); nextTok.Type == token.ARROW {
		p.pos = idx
	}
	if p.cur().Type != token.ARROW {
		return nil, fmt.Errorf("%s: `using` expression must specify `-> target` binding", pos)
	}
	p.advance()
	p.skipNewlines()
	target, err := p.parseUsingTarget()
	if err != nil {
		return nil, err
	}
	item.Target = target
	return item, nil
}

func (p *Parser) parseUsingPattern() (*ast.UsingTarget, error) {
	pos := p.cur().Pos
	if p.cur().Type == token.LPAREN {
		names, err := p.parseParamList()
		if err != nil {
			return nil, err
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("%s: empty tuple pattern in using binding", pos)
		}
		return &ast.UsingTarget{
			Pos: pos,
			Pattern: &ast.UsingPattern{
				Pos:     pos,
				Names:   names,
				IsTuple: true,
			},
		}, nil
	}
	tok, err := p.expect(token.IDENT)
	if err != nil {
		return nil, err
	}
	return &ast.UsingTarget{
		Pos: pos,
		Pattern: &ast.UsingPattern{
			Pos:   pos,
			Names: []string{tok.Literal},
		},
	}, nil
}

func (p *Parser) parseUsingTarget() (*ast.UsingTarget, error) {
	savedDepth := p.ternaryElseDepth
	p.ternaryElseDepth = 0
	defer func() { p.ternaryElseDepth = savedDepth }()

	pos := p.cur().Pos
	lhs, err := p.parsePipe()
	if err != nil {
		return nil, err
	}

	if p.cur().Type != token.QUESTION {
		if nextTok, idx := p.peekNonNewline(p.pos); nextTok.Type == token.QUESTION {
			p.pos = idx
		}
	}

	if p.cur().Type == token.QUESTION {
		qPos := p.advance().Pos
		p.skipNewlines()
		thenTarget, err := p.parseUsingPattern()
		if err != nil {
			return nil, err
		}
		var elseTarget *ast.UsingTarget
		if next, idx := p.peekNonNewline(p.pos); next.Type == token.COLON {
			p.pos = idx + 1
			p.skipNewlines()
			elseTarget, err = p.parseUsingTarget()
			if err != nil {
				return nil, err
			}
		}
		return &ast.UsingTarget{
			Pos:        qPos,
			Cond:       lhs,
			ThenTarget: thenTarget,
			ElseTarget: elseTarget,
		}, nil
	}

	switch t := lhs.(type) {
	case *ast.Ident:
		return &ast.UsingTarget{
			Pos: pos,
			Pattern: &ast.UsingPattern{
				Pos:   t.Pos,
				Names: []string{t.Name},
			},
		}, nil
	case *ast.TupleLit:
		if len(t.Elems) == 0 {
			return nil, fmt.Errorf("%s: empty tuple pattern in using binding", pos)
		}
		names := make([]string, len(t.Elems))
		for i, el := range t.Elems {
			id, ok := el.(*ast.Ident)
			if !ok {
				return nil, fmt.Errorf("%s: using tuple target elements must be identifiers", el.Position())
			}
			names[i] = id.Name
		}
		return &ast.UsingTarget{
			Pos: pos,
			Pattern: &ast.UsingPattern{
				Pos:     pos,
				Names:   names,
				IsTuple: true,
			},
		}, nil
	default:
		return nil, fmt.Errorf("%s: expected target identifier, tuple, or conditional `cond ? target` after `->`", pos)
	}
}

func (p *Parser) parseEntryDecl() (*ast.EntryDecl, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.ENTRY); err != nil {
		return nil, err
	}
	entry := &ast.EntryDecl{Pos: pos, Name: "default"}
	// `entry prod main():` vs `entry main():` vs `entry fib(40):` vs `entry host:done()`
	if p.cur().Type == token.IDENT && p.peek(1).Type == token.IDENT {
		entry.Name = p.advance().Literal
	}
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	entry.Expr = expr
	return entry, nil
}

// --- Expressions (precedence climbing) ---

func (p *Parser) parseExpr() (ast.Expr, error) {
	return p.parseTernary()
}

func (p *Parser) parseTernary() (ast.Expr, error) {
	if p.ternaryElseDepth == 0 {
		return p.parseTopTernary()
	}
	return p.parseTernaryBody()
}

func (p *Parser) parseTopTernary() (ast.Expr, error) {
	startPos := p.pos
	expr, err := p.parseTernaryBody()
	if err == nil {
		return expr, nil
	}
	var sig *ambiguousColonSignal
	if !errors.As(err, &sig) {
		return nil, err
	}
	return p.disambiguateTernary(startPos, sig, p.colonChoices)
}

func (p *Parser) isValidTopTernaryEnd() bool {
	tok := p.cur()
	if tok.Type == token.NEWLINE {
		tok, _ = p.peekNonNewline(p.pos)
	}
	switch tok.Type {
	case token.EOF, token.SEMI, token.RBRACE, token.RPAREN, token.RBRACK,
		token.COMMA, token.ARROW, token.STR_MID, token.STR_TAIL,
		token.IMPORT, token.MEMO, token.DEF, token.ENTRY:
		return true
	default:
		return false
	}
}

func (p *Parser) tryTopTernary(startPos int, choices map[int]bool) (ast.Expr, int, error) {
	sub := Parser{
		toks:             p.toks,
		pos:              startPos,
		ternaryElseDepth: 0,
		colonChoices:     choices,
	}
	expr, err := sub.parseTernaryBody()
	if err != nil {
		var sig *ambiguousColonSignal
		if errors.As(err, &sig) {
			if len(choices) >= 8 {
				return nil, 0, &ambiguousColonError{pos: sig.pos}
			}
			res, derr := sub.disambiguateTernary(startPos, sig, choices)
			return res, sub.pos, derr
		}
		return nil, 0, err
	}
	if !sub.isValidTopTernaryEnd() {
		return nil, 0, fmt.Errorf("%s: unexpected token %s after ternary expression", sub.cur().Pos, sub.cur())
	}
	return expr, sub.pos, nil
}

func (p *Parser) disambiguateTernary(startPos int, sig *ambiguousColonSignal, baseChoices map[int]bool) (ast.Expr, error) {
	choicesTrigger := make(map[int]bool, len(baseChoices)+1)
	choicesDelim := make(map[int]bool, len(baseChoices)+1)
	for k, v := range baseChoices {
		choicesTrigger[k] = v
		choicesDelim[k] = v
	}
	choicesTrigger[sig.colonIdx] = true
	choicesDelim[sig.colonIdx] = false

	exprA, posA, errA := p.tryTopTernary(startPos, choicesTrigger)
	exprB, posB, errB := p.tryTopTernary(startPos, choicesDelim)

	if errA == nil && errB == nil {
		return nil, &ambiguousColonError{pos: sig.pos}
	}
	if errA == nil {
		p.pos = posA
		return exprA, nil
	}
	if errB == nil {
		p.pos = posB
		return exprB, nil
	}
	var ambA, ambB *ambiguousColonError
	if errors.As(errA, &ambA) {
		return nil, errA
	}
	if errors.As(errB, &ambB) {
		return nil, errB
	}
	return nil, errB
}

func (p *Parser) parseTernaryBody() (ast.Expr, error) {
	cond, err := p.parsePipe()
	if err != nil {
		return nil, err
	}
	if p.cur().Type != token.QUESTION {
		if nextTok, idx := p.peekNonNewline(p.pos); nextTok.Type == token.QUESTION {
			p.pos = idx
		} else {
			return cond, nil
		}
	}
	pos := p.advance().Pos
	p.skipNewlines()
	p.ternaryElseDepth++
	thenExpr, err := p.parseTernaryBody()
	p.ternaryElseDepth--
	if err != nil {
		return nil, err
	}
	p.skipNewlines()
	if _, err := p.expect(token.COLON); err != nil {
		return nil, fmt.Errorf("%s: expected `:` in ternary expression (%w)", pos, err)
	}
	p.skipNewlines()
	elseExpr, err := p.parseTernaryBody()
	if err != nil {
		return nil, err
	}
	return &ast.TernaryExpr{Pos: pos, Cond: cond, Then: thenExpr, Else: elseExpr}, nil
}

func (p *Parser) parsePipe() (ast.Expr, error) {
	left, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	for {
		// Allow `|>` on the same line or at the start of the next line.
		if p.cur().Type == token.PIPE {
			pos := p.advance().Pos
			p.skipNewlines()
			right, err := p.parseOr()
			if err != nil {
				return nil, err
			}
			left = &ast.PipeExpr{Pos: pos, Left: left, Right: right}
			continue
		}
		if p.cur().Type == token.NEWLINE {
			if nextTok, idx := p.peekNonNewline(p.pos); nextTok.Type == token.PIPE {
				p.pos = idx
				pos := p.advance().Pos
				p.skipNewlines()
				right, err := p.parseOr()
				if err != nil {
					return nil, err
				}
				left = &ast.PipeExpr{Pos: pos, Left: left, Right: right}
				continue
			}
		}
		break
	}
	return left, nil
}

func (p *Parser) parseOr() (ast.Expr, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.OR {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseAnd() (ast.Expr, error) {
	left, err := p.parseBitOr()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.AND {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseBitOr()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseBitOr() (ast.Expr, error) {
	left, err := p.parseBitXor()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.BIT_OR {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseBitXor()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseBitXor() (ast.Expr, error) {
	left, err := p.parseBitAnd()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.BIT_XOR {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseBitAnd()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseBitAnd() (ast.Expr, error) {
	left, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.BIT_AND {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseEquality()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseEquality() (ast.Expr, error) {
	left, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.EQ || p.cur().Type == token.NEQ {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseComparison() (ast.Expr, error) {
	left, err := p.parseShift()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.LT || p.cur().Type == token.LTE || p.cur().Type == token.GT || p.cur().Type == token.GTE {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseShift()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseShift() (ast.Expr, error) {
	left, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.SHL || p.cur().Type == token.SHR || p.cur().Type == token.USHR {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseAdditive() (ast.Expr, error) {
	left, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.PLUS || p.cur().Type == token.MINUS {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseMultiplicative() (ast.Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.STAR || p.cur().Type == token.SLASH || p.cur().Type == token.PERCENT {
		tok := p.advance()
		p.skipNewlines()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &ast.BinaryExpr{Pos: tok.Pos, Left: left, Op: tok.Type, Right: right}
	}
	return left, nil
}

func (p *Parser) parseUnary() (ast.Expr, error) {
	if p.cur().Type == token.MINUS || p.cur().Type == token.BANG || p.cur().Type == token.TILDE {
		tok := p.advance()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &ast.UnaryExpr{Pos: tok.Pos, Op: tok.Type, Right: right}, nil
	}
	return p.parsePostfix()
}

func (p *Parser) parsePostfix() (ast.Expr, error) {
	expr, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		switch p.cur().Type {
		case token.LPAREN:
			// Parameterized def instantiation or Node copy-update: `Foo(a, b)` / `p(x = 10)` (same line)
			pos := p.cur().Pos
			args, named, err := p.parseArgList()
			if err != nil {
				return nil, err
			}
			expr = &ast.CallExpr{Pos: pos, Callee: expr, Args: args, NamedArgs: named}

		case token.DOT:
			pos := p.advance().Pos
			fieldTok, err := p.expect(token.IDENT)
			if err != nil {
				return nil, err
			}
			expr = &ast.FieldExpr{Pos: pos, Object: expr, Field: fieldTok.Literal}

		case token.COLON:
			stop, err := p.shouldStopPostfixColon()
			if err != nil {
				return nil, err
			}
			if stop {
				return expr, nil
			}
			expr, err = p.parseColonSuffix(expr)
			if err != nil {
				return nil, err
			}

		case token.NEWLINE:
			// Allow multi-line leading `.` path chaining (e.g. `s\n  .tail\n  .head`)
			if nextTok, idx := p.peekNonNewline(p.pos); nextTok.Type == token.DOT {
				p.pos = idx
				pos := p.advance().Pos
				fieldTok, err := p.expect(token.IDENT)
				if err != nil {
					return nil, err
				}
				expr = &ast.FieldExpr{Pos: pos, Object: expr, Field: fieldTok.Literal}
				continue
			}
			return expr, nil

		default:
			return expr, nil
		}
	}
}

// parseColonSuffix parses `:` (strictly 0-arg __getvalue__).
// Method syntax `:name` and parameterized triggers `:(...)` are rejected.
func (p *Parser) parseColonSuffix(target ast.Expr) (ast.Expr, error) {
	pos := p.advance().Pos // consume ':'
	if p.cur().Type == token.LPAREN {
		return nil, fmt.Errorf("%s: default `:` (__getvalue__) does not accept arguments; pass arguments to `def(...)` before `:`", pos)
	}
	if p.cur().Type == token.IDENT && !p.cur().SpaceBefore {
		return nil, fmt.Errorf("%s: `:%s` method syntax is not supported; use `.%s` for nested defs/fields or built-in def modules (e.g. `list.get(xs, i):`, `is(x, D):`)", pos, p.cur().Literal, p.cur().Literal)
	}
	return &ast.TriggerExpr{Pos: pos, Target: target}, nil
}

// canContinueAfterTriggerSameLine lists every token (other than MINUS, which overlaps with
// unary negation after a ternary delimiter) that can legally follow postfix `:` on the same line.
func canContinueAfterTriggerSameLine(t token.Type) bool {
	switch t {
	case token.COLON, token.DOT, token.PIPE, token.QUESTION,
		token.OR, token.AND, token.BIT_OR, token.BIT_XOR, token.BIT_AND,
		token.EQ, token.NEQ, token.LT, token.LTE, token.GT, token.GTE,
		token.SHL, token.SHR, token.USHR,
		token.PLUS, token.STAR, token.SLASH, token.PERCENT:
		return true
	default:
		return false
	}
}

// canContinueAfterTriggerAfterNewline lists every token that can legally continue an expression
// on a new line after postfix `:`. (Binary `-` cannot start on a new line, so `:\n -expr` is
// uniquely a ternary delimiter followed by unary `-expr`.)
func canContinueAfterTriggerAfterNewline(t token.Type) bool {
	switch t {
	case token.COLON, token.DOT, token.PIPE, token.QUESTION:
		return true
	default:
		return false
	}
}

// shouldStopPostfixColon decides whether `:` inside a ternary `then` branch terminates `<Then>`
// (returns true) or acts as postfix `__getvalue__` trigger (returns false).
// Whitespace and operand type are never used to guess: the sole grammatical overlap (`:` followed
// on the same line by `-`) raises ambiguousColonSignal so parseTopTernary tests both parses and
// rejects genuinely ambiguous expressions unless disambiguated with parentheses.
func (p *Parser) shouldStopPostfixColon() (bool, error) {
	if p.ternaryElseDepth == 0 {
		return false, nil
	}
	next := p.peek(1)
	if next.Type == token.NEWLINE {
		afterNL, _ := p.peekNonNewline(p.pos + 1)
		return !canContinueAfterTriggerAfterNewline(afterNL.Type), nil
	}
	if next.Type == token.MINUS {
		if forceTrigger, decided := p.colonChoices[p.pos]; decided {
			return !forceTrigger, nil
		}
		return false, &ambiguousColonSignal{colonIdx: p.pos, pos: p.cur().Pos}
	}
	return !canContinueAfterTriggerSameLine(next.Type), nil
}

func (p *Parser) parseArgList() ([]ast.Expr, []ast.NamedArg, error) {
	if _, err := p.expect(token.LPAREN); err != nil {
		return nil, nil, err
	}
	savedDepth := p.ternaryElseDepth
	p.ternaryElseDepth = 0
	defer func() { p.ternaryElseDepth = savedDepth }()
	p.skipNewlines()
	var args []ast.Expr
	var named []ast.NamedArg
	for p.cur().Type != token.RPAREN && p.cur().Type != token.EOF {
		if p.cur().Type == token.IDENT && p.peek(1).Type == token.ASSIGN {
			nPos := p.cur().Pos
			name := p.advance().Literal
			p.advance() // consume '='
			val, err := p.parseExpr()
			if err != nil {
				return nil, nil, err
			}
			named = append(named, ast.NamedArg{Pos: nPos, Name: name, Value: val})
		} else {
			if len(named) > 0 {
				return nil, nil, fmt.Errorf("%s: positional argument cannot follow named argument", p.cur().Pos)
			}
			arg, err := p.parseExpr()
			if err != nil {
				return nil, nil, err
			}
			args = append(args, arg)
		}
		p.skipNewlines()
		if p.cur().Type == token.COMMA {
			p.advance()
			p.skipNewlines()
		} else {
			break
		}
	}
	if _, err := p.expect(token.RPAREN); err != nil {
		return nil, nil, err
	}
	return args, named, nil
}

func (p *Parser) parsePrimary() (ast.Expr, error) {
	tok := p.cur()
	switch tok.Type {
	case token.INT:
		p.advance()
		v, err := strconv.ParseInt(tok.Literal, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid integer %q: %w", tok.Pos, tok.Literal, err)
		}
		return &ast.IntLit{Pos: tok.Pos, Value: v}, nil

	case token.FLOAT:
		p.advance()
		v, err := strconv.ParseFloat(tok.Literal, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid float %q: %w", tok.Pos, tok.Literal, err)
		}
		return &ast.FloatLit{Pos: tok.Pos, Value: v}, nil

	case token.TRUE:
		p.advance()
		return &ast.BoolLit{Pos: tok.Pos, Value: true}, nil

	case token.FALSE:
		p.advance()
		return &ast.BoolLit{Pos: tok.Pos, Value: false}, nil

	case token.NIL:
		p.advance()
		return &ast.NilLit{Pos: tok.Pos}, nil

	case token.STRING:
		p.advance()
		return &ast.StrLit{Pos: tok.Pos, Value: tok.Literal}, nil

	case token.STR_HEAD:
		return p.parseInterpStr()

	case token.IDENT:
		p.advance()
		return &ast.Ident{Pos: tok.Pos, Name: tok.Literal}, nil

	case token.LBRACK:
		return p.parseListLit()

	case token.LPAREN:
		return p.parseParenOrTuple()

	default:
		return nil, fmt.Errorf("%s: unexpected token %s in expression", tok.Pos, tok)
	}
}

func (p *Parser) parseInterpStr() (ast.Expr, error) {
	head := p.advance()
	savedDepth := p.ternaryElseDepth
	p.ternaryElseDepth = 0
	defer func() { p.ternaryElseDepth = savedDepth }()
	node := &ast.InterpStr{Pos: head.Pos}
	if head.Literal != "" {
		node.Parts = append(node.Parts, ast.InterpPart{Text: head.Literal})
	}
	for {
		p.skipNewlines()
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		node.Parts = append(node.Parts, ast.InterpPart{Expr: expr})
		p.skipNewlines()
		switch p.cur().Type {
		case token.STR_MID:
			mid := p.advance()
			if mid.Literal != "" {
				node.Parts = append(node.Parts, ast.InterpPart{Text: mid.Literal})
			}
		case token.STR_TAIL:
			tail := p.advance()
			if tail.Literal != "" {
				node.Parts = append(node.Parts, ast.InterpPart{Text: tail.Literal})
			}
			return node, nil
		default:
			return nil, fmt.Errorf("%s: expected `}` to close string interpolation, got %s", p.cur().Pos, p.cur())
		}
	}
}

func (p *Parser) parseListLit() (ast.Expr, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.LBRACK); err != nil {
		return nil, err
	}
	savedDepth := p.ternaryElseDepth
	p.ternaryElseDepth = 0
	defer func() { p.ternaryElseDepth = savedDepth }()
	p.skipNewlines()
	var elems []ast.Expr
	for p.cur().Type != token.RBRACK && p.cur().Type != token.EOF {
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		elems = append(elems, e)
		p.skipNewlines()
		if p.cur().Type == token.COMMA {
			p.advance()
			p.skipNewlines()
		} else {
			break
		}
	}
	if _, err := p.expect(token.RBRACK); err != nil {
		return nil, err
	}
	return &ast.ListLit{Pos: pos, Elems: elems}, nil
}

func (p *Parser) parseParenOrTuple() (ast.Expr, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.LPAREN); err != nil {
		return nil, err
	}
	savedDepth := p.ternaryElseDepth
	p.ternaryElseDepth = 0
	defer func() { p.ternaryElseDepth = savedDepth }()
	p.skipNewlines()
	if p.cur().Type == token.RPAREN {
		p.advance()
		return &ast.TupleLit{Pos: pos}, nil
	}
	first, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	p.skipNewlines()
	if p.cur().Type == token.RPAREN {
		p.advance()
		return first, nil
	}
	if _, err := p.expect(token.COMMA); err != nil {
		return nil, err
	}
	p.skipNewlines()
	elems := []ast.Expr{first}
	for p.cur().Type != token.RPAREN && p.cur().Type != token.EOF {
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		elems = append(elems, e)
		p.skipNewlines()
		if p.cur().Type == token.COMMA {
			p.advance()
			p.skipNewlines()
		} else {
			break
		}
	}
	if _, err := p.expect(token.RPAREN); err != nil {
		return nil, err
	}
	return &ast.TupleLit{Pos: pos, Elems: elems}, nil
}
