package parser

import (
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

// Parser is a recursive-descent parser for Soli v0.1.
type Parser struct {
	toks []token.Token
	pos  int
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

// peekNonNewline returns the next non-NEWLINE token starting from p.pos + offset.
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
		case token.EFFECT, token.DEF:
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
			return nil, fmt.Errorf("%s: unexpected token %s at top level (expected `def`, `effect def`, or `entry`)", p.cur().Pos, p.cur())
		}
		p.skipTerminators()
	}
	return prog, nil
}

func (p *Parser) parseDefDecl() (*ast.DefDecl, error) {
	pos := p.cur().Pos
	isEffect := false
	if p.cur().Type == token.EFFECT {
		isEffect = true
		p.advance()
	}
	if _, err := p.expect(token.DEF); err != nil {
		return nil, err
	}
	nameTok, err := p.expect(token.IDENT)
	if err != nil {
		return nil, err
	}

	d := &ast.DefDecl{
		Pos:      pos,
		IsEffect: isEffect,
		Name:     nameTok.Literal,
	}

	// Optional params `(...)` and/or using header `(using ...)`
	p.skipNewlines()
	if p.cur().Type == token.LPAREN {
		nextTok, _ := p.peekNonNewline(p.pos + 1)
		if nextTok.Type == token.USING {
			usings, err := p.parseUsingHeader()
			if err != nil {
				return nil, err
			}
			d.Usings = usings
		} else {
			params, err := p.parseParamList()
			if err != nil {
				return nil, err
			}
			d.Params = params
			p.skipNewlines()
			if p.cur().Type == token.LPAREN {
				usings, err := p.parseUsingHeader()
				if err != nil {
					return nil, err
				}
				d.Usings = usings
			}
		}
	}

	p.skipNewlines()
	if _, err := p.expect(token.LBRACE); err != nil {
		return nil, err
	}
	p.skipTerminators()

	for p.cur().Type != token.RBRACE && p.cur().Type != token.EOF {
		switch p.cur().Type {
		case token.EFFECT, token.DEF:
			nested, err := p.parseDefDecl()
			if err != nil {
				return nil, err
			}
			d.Members = append(d.Members, nested)
		case token.FN:
			fn, err := p.parseFnDecl()
			if err != nil {
				return nil, err
			}
			d.Members = append(d.Members, fn)
		case token.STATE:
			st, err := p.parseStateDecl()
			if err != nil {
				return nil, err
			}
			d.Members = append(d.Members, st)
		default:
			return nil, fmt.Errorf("%s: unexpected token %s inside `def %s` (expected `fn`, `state`, or nested `def`)", p.cur().Pos, p.cur(), d.Name)
		}
		p.skipTerminators()
	}

	if _, err := p.expect(token.RBRACE); err != nil {
		return nil, err
	}
	return d, nil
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
	isNew := false
	if p.cur().Type == token.NEW {
		isNew = true
		p.advance()
	}
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	item := &ast.UsingItem{
		Pos:   pos,
		IsNew: isNew,
		Expr:  expr,
	}

	if p.cur().Type == token.ARROW {
		p.advance()
		if p.cur().Type == token.LPAREN {
			item.IsTuple = true
			names, err := p.parseParamList()
			if err != nil {
				return nil, err
			}
			if len(names) == 0 {
				return nil, fmt.Errorf("%s: empty tuple pattern in using binding", pos)
			}
			item.Names = names
		} else {
			tok, err := p.expect(token.IDENT)
			if err != nil {
				return nil, err
			}
			item.Names = []string{tok.Literal}
		}
	} else {
		// Same-name shorthand: `using io;` -> `using io -> io;`
		ident, ok := expr.(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf("%s: `using` expression must specify `-> name` binding", pos)
		}
		item.Names = []string{ident.Name}
	}
	return item, nil
}

func (p *Parser) parseStateDecl() (*ast.StateDecl, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.STATE); err != nil {
		return nil, err
	}
	nameTok, err := p.expect(token.IDENT)
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(token.ASSIGN); err != nil {
		return nil, err
	}
	initExpr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	return &ast.StateDecl{
		Pos:  pos,
		Name: nameTok.Literal,
		Init: initExpr,
	}, nil
}

func (p *Parser) parseFnDecl() (*ast.FnDecl, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.FN); err != nil {
		return nil, err
	}
	fn := &ast.FnDecl{Pos: pos}
	if p.cur().Type == token.COLON {
		fn.IsDefault = true
		fn.Name = ":"
		p.advance()
	} else {
		nameTok, err := p.expect(token.IDENT)
		if err != nil {
			return nil, err
		}
		fn.Name = nameTok.Literal
	}

	if p.cur().Type == token.LPAREN {
		params, err := p.parseParamList()
		if err != nil {
			return nil, err
		}
		fn.Params = params
	}

	p.skipNewlines()
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	fn.Body = body
	return fn, nil
}

func (p *Parser) parseEntryDecl() (*ast.EntryDecl, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.ENTRY); err != nil {
		return nil, err
	}
	firstTok, err := p.expect(token.IDENT)
	if err != nil {
		return nil, err
	}
	entry := &ast.EntryDecl{Pos: pos}
	if p.cur().Type == token.IDENT {
		entry.Name = firstTok.Literal
		entry.Target = p.advance().Literal
	} else {
		entry.Name = "default"
		entry.Target = firstTok.Literal
	}

	if p.cur().Type == token.LPAREN {
		p.advance()
		p.skipNewlines()
		for p.cur().Type != token.RPAREN && p.cur().Type != token.EOF {
			wPos := p.cur().Pos
			keyTok, err := p.expect(token.IDENT)
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(token.ASSIGN); err != nil {
				return nil, err
			}
			valExpr, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			entry.Wiring = append(entry.Wiring, &ast.WiringItem{
				Pos:   wPos,
				Key:   keyTok.Literal,
				Value: valExpr,
			})
			p.skipNewlines()
			if p.cur().Type == token.COMMA || p.cur().Type == token.SEMI {
				p.advance()
				p.skipNewlines()
			} else {
				break
			}
		}
		if _, err := p.expect(token.RPAREN); err != nil {
			return nil, err
		}
	}

	if _, err := p.expect(token.COLON); err != nil {
		return nil, err
	}
	return entry, nil
}

func (p *Parser) parseBlock() (*ast.Block, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.LBRACE); err != nil {
		return nil, err
	}
	blk := &ast.Block{Pos: pos}
	p.skipTerminators()
	for p.cur().Type != token.RBRACE && p.cur().Type != token.EOF {
		st, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		blk.Stmts = append(blk.Stmts, st)
		p.skipTerminators()
	}
	if _, err := p.expect(token.RBRACE); err != nil {
		return nil, err
	}
	return blk, nil
}

func (p *Parser) parseStmt() (ast.Stmt, error) {
	pos := p.cur().Pos
	if p.cur().Type == token.RETURN {
		p.advance()
		if p.cur().Type == token.NEWLINE || p.cur().Type == token.SEMI || p.cur().Type == token.RBRACE || p.cur().Type == token.EOF {
			return &ast.ReturnStmt{Pos: pos}, nil
		}
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return &ast.ReturnStmt{Pos: pos, Value: val}, nil
	}

	if p.cur().Type == token.IDENT && p.peek(1).Type == token.ASSIGN {
		target := p.advance().Literal
		p.advance() // '='
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return &ast.AssignStmt{Pos: pos, Target: target, Value: val}, nil
	}

	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	return &ast.ExprStmt{Pos: pos, Expr: expr}, nil
}

// --- Expressions (precedence climbing) ---

func (p *Parser) parseExpr() (ast.Expr, error) {
	return p.parsePipe()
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
	left, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.AND {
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
	left, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	for p.cur().Type == token.LT || p.cur().Type == token.LTE || p.cur().Type == token.GT || p.cur().Type == token.GTE {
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
	if p.cur().Type == token.MINUS || p.cur().Type == token.BANG {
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
			// Parameterized def instantiation: `Foo(a, b)` (same line)
			pos := p.cur().Pos
			args, err := p.parseArgList()
			if err != nil {
				return nil, err
			}
			expr = &ast.CallExpr{Pos: pos, Callee: expr, Args: args}

		case token.DOT:
			pos := p.advance().Pos
			fieldTok, err := p.expect(token.IDENT)
			if err != nil {
				return nil, err
			}
			expr = &ast.FieldExpr{Pos: pos, Object: expr, Field: fieldTok.Literal}

		case token.HASH_LBRACE:
			// Immutable record update: `r#{ k = v }` (same line)
			pos := p.cur().Pos
			fields, err := p.parseRecordFields()
			if err != nil {
				return nil, err
			}
			expr = &ast.RecordUpdate{Pos: pos, Base: expr, Fields: fields}

		case token.COLON:
			expr, err = p.parseColonSuffix(expr)
			if err != nil {
				return nil, err
			}

		case token.NEWLINE:
			// Allow multi-line leading `:` chaining (e.g. `io\n  :println("hi")\n  :`)
			if nextTok, idx := p.peekNonNewline(p.pos); nextTok.Type == token.COLON {
				p.pos = idx
				expr, err = p.parseColonSuffix(expr)
				if err != nil {
					return nil, err
				}
				continue
			}
			return expr, nil

		default:
			return expr, nil
		}
	}
}

// parseColonSuffix parses `:`, `:(args)`, `:member`, or `:member(args)`.
// Crucially, it inspects the immediate next token WITHOUT skipping newlines so
// that a trailing `:` at end-of-line never swallows the next line's identifier.
func (p *Parser) parseColonSuffix(target ast.Expr) (ast.Expr, error) {
	pos := p.advance().Pos // consume ':'
	switch p.cur().Type {
	case token.LPAREN:
		args, err := p.parseArgList()
		if err != nil {
			return nil, err
		}
		return &ast.TriggerExpr{Pos: pos, Target: target, Args: args}, nil
	case token.IDENT:
		name := p.advance().Literal
		if p.cur().Type == token.LPAREN {
			args, err := p.parseArgList()
			if err != nil {
				return nil, err
			}
			return &ast.MemberExpr{Pos: pos, Target: target, Name: name, Args: args, HasCall: true}, nil
		}
		return &ast.MemberExpr{Pos: pos, Target: target, Name: name, HasCall: false}, nil
	default:
		return &ast.TriggerExpr{Pos: pos, Target: target}, nil
	}
}

func (p *Parser) parseArgList() ([]ast.Expr, error) {
	if _, err := p.expect(token.LPAREN); err != nil {
		return nil, err
	}
	p.skipNewlines()
	var args []ast.Expr
	for p.cur().Type != token.RPAREN && p.cur().Type != token.EOF {
		arg, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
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
	return args, nil
}

func (p *Parser) parseRecordFields() ([]ast.RecordField, error) {
	if _, err := p.expect(token.HASH_LBRACE); err != nil {
		return nil, err
	}
	p.skipNewlines()
	var fields []ast.RecordField
	for p.cur().Type != token.RBRACE && p.cur().Type != token.EOF {
		fPos := p.cur().Pos
		keyTok, err := p.expect(token.IDENT)
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(token.ASSIGN); err != nil {
			return nil, err
		}
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		fields = append(fields, ast.RecordField{Pos: fPos, Key: keyTok.Literal, Value: val})
		p.skipNewlines()
		if p.cur().Type == token.COMMA || p.cur().Type == token.SEMI {
			p.advance()
			p.skipNewlines()
		} else {
			break
		}
	}
	if _, err := p.expect(token.RBRACE); err != nil {
		return nil, err
	}
	return fields, nil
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

	case token.HASH_LBRACE:
		fields, err := p.parseRecordFields()
		if err != nil {
			return nil, err
		}
		return &ast.RecordLit{Pos: tok.Pos, Fields: fields}, nil

	case token.LPAREN:
		return p.parseParenOrTuple()

	case token.IF:
		return p.parseIfExpr()

	case token.NEW:
		p.advance()
		target, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		if p.cur().Type == token.LPAREN {
			callPos := p.cur().Pos
			args, err := p.parseArgList()
			if err != nil {
				return nil, err
			}
			target = &ast.CallExpr{Pos: callPos, Callee: target, Args: args}
		}
		return &ast.NewExpr{Pos: tok.Pos, Expr: target}, nil

	default:
		return nil, fmt.Errorf("%s: unexpected token %s in expression", tok.Pos, tok)
	}
}

func (p *Parser) parseInterpStr() (ast.Expr, error) {
	head := p.advance()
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

func (p *Parser) parseIfExpr() (ast.Expr, error) {
	pos := p.cur().Pos
	if _, err := p.expect(token.IF); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	p.skipNewlines()
	thenBlk, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	node := &ast.IfExpr{Pos: pos, Cond: cond, Then: thenBlk}
	if nextTok, idx := p.peekNonNewline(p.pos); nextTok.Type == token.ELSE {
		p.pos = idx
		p.advance() // consume 'else'
		p.skipNewlines()
		if p.cur().Type == token.IF {
			elseIf, err := p.parseIfExpr()
			if err != nil {
				return nil, err
			}
			node.Else = elseIf
		} else {
			elseBlk, err := p.parseBlock()
			if err != nil {
				return nil, err
			}
			node.Else = elseBlk
		}
	}
	return node, nil
}
