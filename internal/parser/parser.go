package parser

import (
	"fmt"
	"strconv"
	"strings"

	oerr "github.com/hemish/owldb/internal/errors"
	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/types"
)

// Parser converts a token stream into an AST.
type Parser struct {
	tokens     []lexer.Token
	pos        int
	paramCount int // incremented for each ? encountered
}

// New creates a Parser from a token slice.
func New(tokens []lexer.Token) *Parser {
	return &Parser{tokens: tokens}
}

// Parse parses one statement from the token stream.
func (p *Parser) Parse() (Statement, error) {
	return p.parseStatement()
}

// ParseAll parses all `;`-separated statements.
func (p *Parser) ParseAll() ([]Statement, error) {
	var stmts []Statement
	for {
		p.skipSemicolons()
		if p.peek().Type == lexer.TokEOF {
			break
		}
		stmt, err := p.parseStatement()
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, stmt)
		p.skipSemicolons()
	}
	return stmts, nil
}

// ParseExpr parses a single OQL expression from src.
// Useful for evaluating stored CHECK constraint strings at runtime.
func ParseExpr(src string) (Expr, error) {
	lx := lexer.New(src)
	tokens := lx.Tokenise()
	p := New(tokens)
	return p.parseExpr()
}

func (p *Parser) skipSemicolons() {
	for p.peek().Type == lexer.TokSemicolon {
		p.advance()
	}
}

// ---- Token navigation ----

func (p *Parser) peek() lexer.Token {
	if p.pos < len(p.tokens) {
		return p.tokens[p.pos]
	}
	return lexer.Token{Type: lexer.TokEOF}
}

func (p *Parser) peekAt(offset int) lexer.Token {
	idx := p.pos + offset
	if idx < len(p.tokens) {
		return p.tokens[idx]
	}
	return lexer.Token{Type: lexer.TokEOF}
}

func (p *Parser) advance() lexer.Token {
	tok := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *Parser) expect(tt lexer.TokenType) (lexer.Token, error) {
	tok := p.peek()
	if tok.Type != tt {
		return tok, p.errorf(tok, "expected %v, got %q", tt, tok.Literal)
	}
	return p.advance(), nil
}

func (p *Parser) expectIdent() (string, error) {
	tok := p.peek()
	if tok.Type != lexer.TokIdent && !isTypeKeyword(tok.Type) && !isNonReservedKeyword(tok.Type) {
		return "", p.errorf(tok, "expected identifier, got %q", tok.Literal)
	}
	p.advance()
	return tok.Literal, nil
}

func (p *Parser) check(tt lexer.TokenType) bool {
	return p.peek().Type == tt
}

func (p *Parser) checkLiteral(lit string) bool {
	return strings.EqualFold(p.peek().Literal, lit)
}

func (p *Parser) consume(tt lexer.TokenType) bool {
	if p.check(tt) {
		p.advance()
		return true
	}
	return false
}

func (p *Parser) errorf(tok lexer.Token, format string, args ...any) error {
	return oerr.New(oerr.ErrSyntax, tok.Line, tok.Col, fmt.Sprintf(format, args...), "")
}

// ---- Top-level dispatcher ----

func (p *Parser) parseStatement() (Statement, error) {
	tok := p.peek()
	switch tok.Type {
	case lexer.TokSelect:
		return p.parseSelect()
	case lexer.TokInsert:
		return p.parseInsert()
	case lexer.TokUpsert:
		return p.parseUpsert()
	case lexer.TokUpdate:
		return p.parseUpdate()
	case lexer.TokDelete:
		return p.parseDelete()
	case lexer.TokMerge:
		return p.parseMerge()
	case lexer.TokCreate:
		return p.parseCreate()
	case lexer.TokDrop:
		return p.parseDrop()
	case lexer.TokAlter:
		return p.parseAlter()
	case lexer.TokTruncate:
		return p.parseTruncate()
	case lexer.TokBegin:
		return p.parseBegin()
	case lexer.TokCommit:
		p.advance()
		return &CommitStmt{}, nil
	case lexer.TokRollback:
		return p.parseRollback()
	case lexer.TokSavepoint:
		p.advance()
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		return &SavepointStmt{Name: name}, nil
	case lexer.TokRelease:
		return p.parseRelease()
	case lexer.TokGrant:
		return p.parseGrant()
	case lexer.TokRevoke:
		return p.parseRevoke()
	case lexer.TokUse:
		p.advance()
		db, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		return &UseStmt{Database: db}, nil
	case lexer.TokShow:
		return p.parseShow()
	case lexer.TokDescribe:
		p.advance()
		tbl, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		return &DescribeStmt{Table: tbl}, nil
	case lexer.TokDesc:
		// DESC could be DESC tablename (DESCRIBE) or ORDER BY ... DESC
		// If followed by an ident, treat as DESCRIBE
		if p.peekAt(1).Type == lexer.TokIdent {
			p.advance()
			tbl, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			return &DescribeStmt{Table: tbl}, nil
		}
		return nil, p.errorf(tok, "unexpected DESC")
	case lexer.TokPrint:
		p.advance()
		msg, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return &PrintStmt{Message: msg}, nil
	case lexer.TokVacuum:
		p.advance()
		// Accept VERBOSE option: VACUUM [VERBOSE] [TABLE] [tablename]
		verbose := false
		if p.check(lexer.TokVerbose) {
			p.advance()
			verbose = true
		}
		if p.check(lexer.TokTable) {
			p.advance()
		}
		var tbl string
		if p.check(lexer.TokIdent) {
			tbl = p.advance().Literal
		}
		return &VacuumStmt{Table: tbl, Verbose: verbose}, nil
	case lexer.TokExplain:
		return p.parseExplain()
	case lexer.TokWith:
		return p.parseWithSelect()
	case lexer.TokPrepare:
		return p.parsePrepare()
	case lexer.TokExecute:
		return p.parseExecute()
	case lexer.TokDeallocate:
		return p.parseDeallocate()
	}
	return nil, p.errorf(tok, "unexpected token %q", tok.Literal)
}

func (p *Parser) parseExplain() (*ExplainStmt, error) {
	p.advance() // EXPLAIN
	analyze := p.consume(lexer.TokAnalyze)
	inner, err := p.parseStatement()
	if err != nil {
		return nil, err
	}
	return &ExplainStmt{Analyze: analyze, Statement: inner}, nil
}

func (p *Parser) parsePrepare() (*PrepareStmt, error) {
	p.advance() // PREPARE
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	if !p.checkLiteral("as") {
		return nil, p.errorf(p.peek(), "expected AS after prepare name")
	}
	p.advance() // AS
	inner, err := p.parseStatement()
	if err != nil {
		return nil, err
	}
	return &PrepareStmt{Name: name, Query: inner}, nil
}

func (p *Parser) parseExecute() (*ExecuteStmt, error) {
	p.advance() // EXECUTE
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt := &ExecuteStmt{Name: name}
	if p.check(lexer.TokLParen) {
		p.advance()
		if !p.check(lexer.TokRParen) {
			params, err := p.parseExprList()
			if err != nil {
				return nil, err
			}
			stmt.Params = params
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
	}
	return stmt, nil
}

func (p *Parser) parseDeallocate() (*DeallocateStmt, error) {
	p.advance() // DEALLOCATE
	// Optional PREPARE keyword.
	if p.checkLiteral("prepare") {
		p.advance()
	}
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	return &DeallocateStmt{Name: name}, nil
}

// parseWithSelect parses WITH [RECURSIVE] cte [(cols)] AS (...), ... SELECT ...
func (p *Parser) parseWithSelect() (*SelectStmt, error) {
	p.advance() // WITH
	recursive := p.consume(lexer.TokRecursive)

	var ctes []CTEClause
	for {
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		cte := CTEClause{Name: name, Recursive: recursive}

		// Optional column list: name(col1, col2, ...)
		if p.check(lexer.TokLParen) {
			p.advance()
			for {
				col, err := p.expectIdent()
				if err != nil {
					return nil, err
				}
				cte.Columns = append(cte.Columns, col)
				if !p.consume(lexer.TokComma) {
					break
				}
			}
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return nil, err
			}
		}

		// AS (query)
		if !p.checkLiteral("as") {
			return nil, p.errorf(p.peek(), "expected AS in CTE definition")
		}
		p.advance()
		if _, err := p.expect(lexer.TokLParen); err != nil {
			return nil, err
		}
		q, err := p.parseSelect()
		if err != nil {
			return nil, err
		}
		cte.Query = q
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
		ctes = append(ctes, cte)

		if !p.consume(lexer.TokComma) {
			break
		}
	}

	// Main SELECT
	if !p.check(lexer.TokSelect) {
		return nil, p.errorf(p.peek(), "expected SELECT after WITH clause")
	}
	sel, err := p.parseSelect()
	if err != nil {
		return nil, err
	}
	sel.CTEs = ctes
	return sel, nil
}

// ---- SELECT ----

func (p *Parser) parseSelect() (*SelectStmt, error) {
	p.advance() // consume SELECT
	stmt := &SelectStmt{}

	if p.consume(lexer.TokDistinct) {
		stmt.Distinct = true
	}

	// Column list
	cols, err := p.parseSelectList()
	if err != nil {
		return nil, err
	}
	stmt.Columns = cols

	// FROM
	if p.consume(lexer.TokFrom) {
		fc, err := p.parseFromClause()
		if err != nil {
			return nil, err
		}
		stmt.From = fc
	}

	// WHERE
	if p.consume(lexer.TokWhere) {
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Where = cond
	}

	// GROUP BY
	if p.check(lexer.TokGroupBy) {
		p.advance()
		if p.checkLiteral("by") {
			p.advance()
		}
		groups, err := p.parseExprList()
		if err != nil {
			return nil, err
		}
		stmt.GroupBy = groups
	}

	// HAVING
	if p.consume(lexer.TokHaving) {
		h, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Having = h
	}

	// ORDER BY
	if p.check(lexer.TokOrderBy) {
		p.advance()
		if p.checkLiteral("by") {
			p.advance()
		}
		obs, err := p.parseOrderByList()
		if err != nil {
			return nil, err
		}
		stmt.OrderBy = obs
	}

	// LIMIT
	if p.consume(lexer.TokLimit) {
		lim, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Limit = lim
	}

	// OFFSET
	if p.consume(lexer.TokOffset) {
		off, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Offset = off
	}

	// UNION / INTERSECT / EXCEPT
	for {
		var op string
		all := false
		if p.check(lexer.TokUnion) {
			op = "UNION"
		} else if p.check(lexer.TokIntersect) {
			op = "INTERSECT"
		} else if p.check(lexer.TokExcept) {
			op = "EXCEPT"
		} else {
			break
		}
		p.advance()
		if p.consume(lexer.TokAll) {
			all = true
		}
		rhs, err := p.parseSelect()
		if err != nil {
			return nil, err
		}
		stmt.Unions = append(stmt.Unions, UnionClause{Op: op, All: all, Query: rhs})
	}

	return stmt, nil
}

func (p *Parser) parseSelectList() ([]SelectExpr, error) {
	var list []SelectExpr
	for {
		var se SelectExpr
		if p.check(lexer.TokStar) {
			p.advance()
			se.Star = true
			se.Expr = &StarExpr{}
		} else {
			expr, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			se.Expr = expr
			if p.consume(lexer.TokAs) {
				alias, err := p.expectIdent()
				if err != nil {
					return nil, err
				}
				se.Alias = alias
			} else if p.check(lexer.TokIdent) {
				// implicit alias
				se.Alias = p.advance().Literal
			}
		}
		list = append(list, se)
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	return list, nil
}

func (p *Parser) parseFromClause() (*FromClause, error) {
	fc := &FromClause{}

	// Derived table: (SELECT ...) AS alias
	if p.check(lexer.TokLParen) {
		p.advance()
		sub, err := p.parseSelect()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokAs); err != nil {
			return nil, err
		}
		alias, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		fc.Derived = sub
		fc.Alias = alias
	} else {
		tbl, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		fc.Table = tbl
		if p.check(lexer.TokAs) {
			p.advance()
			alias, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			fc.Alias = alias
		} else if p.check(lexer.TokIdent) {
			fc.Alias = p.advance().Literal
		}
	}

	// Joins
	for {
		jt, ok := p.peekJoinType()
		if !ok {
			break
		}
		jc, err := p.parseJoinClause(jt)
		if err != nil {
			return nil, err
		}
		fc.Joins = append(fc.Joins, jc)
	}

	return fc, nil
}

func (p *Parser) peekJoinType() (JoinType, bool) {
	tok := p.peek()
	switch tok.Type {
	case lexer.TokJoin:
		return JoinInner, true
	case lexer.TokInner:
		if p.peekAt(1).Type == lexer.TokJoin {
			return JoinInner, true
		}
	case lexer.TokLeft:
		return JoinLeft, true
	case lexer.TokRight:
		return JoinRight, true
	case lexer.TokFull:
		return JoinFull, true
	case lexer.TokCross:
		if p.peekAt(1).Type == lexer.TokJoin {
			return JoinCross, true
		}
	case lexer.TokNatural:
		return JoinNatural, true
	}
	return 0, false
}

func (p *Parser) parseJoinClause(jt JoinType) (JoinClause, error) {
	jc := JoinClause{Type: jt}
	// Consume join keywords
	switch jt {
	case JoinInner:
		if p.check(lexer.TokInner) {
			p.advance()
		}
		p.advance() // JOIN
	case JoinLeft:
		p.advance() // LEFT
		p.consume(lexer.TokOuter)
		if _, err := p.expect(lexer.TokJoin); err != nil {
			return jc, err
		}
	case JoinRight:
		p.advance() // RIGHT
		p.consume(lexer.TokOuter)
		if _, err := p.expect(lexer.TokJoin); err != nil {
			return jc, err
		}
	case JoinFull:
		p.advance() // FULL
		p.consume(lexer.TokOuter)
		if _, err := p.expect(lexer.TokJoin); err != nil {
			return jc, err
		}
	case JoinCross:
		p.advance() // CROSS
		if _, err := p.expect(lexer.TokJoin); err != nil {
			return jc, err
		}
	case JoinNatural:
		p.advance() // NATURAL
		if _, err := p.expect(lexer.TokJoin); err != nil {
			return jc, err
		}
	}

	if p.check(lexer.TokLParen) {
		p.advance()
		sub, err := p.parseSelect()
		if err != nil {
			return jc, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return jc, err
		}
		if _, err := p.expect(lexer.TokAs); err != nil {
			return jc, err
		}
		alias, err := p.expectIdent()
		if err != nil {
			return jc, err
		}
		jc.Derived = sub
		jc.Alias = alias
	} else {
		tbl, err := p.expectIdent()
		if err != nil {
			return jc, err
		}
		jc.Table = tbl
		if p.consume(lexer.TokAs) {
			alias, err := p.expectIdent()
			if err != nil {
				return jc, err
			}
			jc.Alias = alias
		} else if p.check(lexer.TokIdent) {
			jc.Alias = p.advance().Literal
		}
	}

	if jt != JoinCross && jt != JoinNatural {
		if _, err := p.expect(lexer.TokOn); err != nil {
			return jc, err
		}
		cond, err := p.parseExpr()
		if err != nil {
			return jc, err
		}
		jc.On = cond
	}

	return jc, nil
}

func (p *Parser) parseOrderByList() ([]OrderByClause, error) {
	var list []OrderByClause
	for {
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		ob := OrderByClause{Expr: expr}
		if p.consume(lexer.TokDesc) {
			ob.Desc = true
		} else {
			p.consume(lexer.TokAsc)
		}
		list = append(list, ob)
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	return list, nil
}

// ---- INSERT ----

func (p *Parser) parseInsert() (*InsertStmt, error) {
	p.advance() // INSERT
	p.consume(lexer.TokInsertInto)
	stmt := &InsertStmt{}
	tbl, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Table = tbl

	if p.consume(lexer.TokLParen) {
		stmt.Columns, err = p.parseIdentList()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
	}

	if p.check(lexer.TokValues) {
		p.advance()
		stmt.Values, err = p.parseValuesList()
		if err != nil {
			return nil, err
		}
	} else if p.check(lexer.TokSelect) {
		sub, err := p.parseSelect()
		if err != nil {
			return nil, err
		}
		stmt.SelectStmt = sub
	} else {
		return nil, p.errorf(p.peek(), "expected VALUES or SELECT after INSERT")
	}
	if p.check(lexer.TokReturning) {
		p.advance()
		stmt.Returning, err = p.parseSelectList()
		if err != nil {
			return nil, err
		}
	}
	return stmt, nil
}

func (p *Parser) parseValuesList() ([][]Expr, error) {
	var rows [][]Expr
	for {
		if _, err := p.expect(lexer.TokLParen); err != nil {
			return nil, err
		}
		row, err := p.parseExprList()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
		rows = append(rows, row)
		if !p.consume(lexer.TokComma) {
			break
		}
		// Only continue if next token is '('
		if !p.check(lexer.TokLParen) {
			break
		}
	}
	return rows, nil
}

// ---- UPSERT ----

func (p *Parser) parseUpsert() (*UpsertStmt, error) {
	p.advance() // UPSERT
	p.consume(lexer.TokInsertInto)
	stmt := &UpsertStmt{}
	tbl, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Table = tbl

	if p.consume(lexer.TokLParen) {
		stmt.Columns, err = p.parseIdentList()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
	}

	if _, err := p.expect(lexer.TokValues); err != nil {
		return nil, err
	}
	vals, err := p.parseValuesList()
	if err != nil {
		return nil, err
	}
	stmt.Values = vals

	// ON CONFLICT (col) DO UPDATE SET ... | DO NOTHING
	if p.checkLiteral("on") {
		p.advance()
		if !p.check(lexer.TokConflict) {
			return nil, p.errorf(p.peek(), "expected CONFLICT after ON")
		}
		p.advance()
		if p.consume(lexer.TokLParen) {
			col, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			stmt.ConflictColumn = col
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return nil, err
			}
		}
		// DO UPDATE SET ... | DO NOTHING
		if !p.checkLiteral("do") {
			return nil, p.errorf(p.peek(), "expected DO after ON CONFLICT (...)")
		}
		p.advance()
		if p.check(lexer.TokNothing) {
			p.advance()
			stmt.DoNothing = true
		} else if p.check(lexer.TokUpdate) {
			p.advance()
			if _, err := p.expect(lexer.TokSet); err != nil {
				return nil, err
			}
			sets, err := p.parseSetClauses()
			if err != nil {
				return nil, err
			}
			stmt.SetClauses = sets
		} else {
			return nil, p.errorf(p.peek(), "expected UPDATE or NOTHING after DO")
		}
	}
	return stmt, nil
}

// ---- UPDATE ----

func (p *Parser) parseUpdate() (*UpdateStmt, error) {
	p.advance() // UPDATE
	stmt := &UpdateStmt{}
	tbl, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Table = tbl
	if p.consume(lexer.TokAs) {
		alias, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		stmt.Alias = alias
	} else if p.check(lexer.TokIdent) {
		stmt.Alias = p.advance().Literal
	}

	if _, err := p.expect(lexer.TokSet); err != nil {
		return nil, err
	}
	sets, err := p.parseSetClauses()
	if err != nil {
		return nil, err
	}
	stmt.Sets = sets

	if p.consume(lexer.TokFrom) {
		fc, err := p.parseFromClause()
		if err != nil {
			return nil, err
		}
		stmt.From = fc
	}

	if p.consume(lexer.TokWhere) {
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Where = cond
	}
	if p.check(lexer.TokReturning) {
		p.advance()
		var err error
		stmt.Returning, err = p.parseSelectList()
		if err != nil {
			return nil, err
		}
	}
	return stmt, nil
}

func (p *Parser) parseSetClauses() ([]SetClause, error) {
	var sets []SetClause
	for {
		col, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		// handle table.col
		if p.consume(lexer.TokDot) {
			col2, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			col = col2 // use just the column name
		}
		if _, err := p.expect(lexer.TokEq); err != nil {
			return nil, err
		}
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		sets = append(sets, SetClause{Column: col, Value: val})
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	return sets, nil
}

// ---- DELETE ----

func (p *Parser) parseDelete() (*DeleteStmt, error) {
	p.advance() // DELETE
	p.consume(lexer.TokFrom)
	stmt := &DeleteStmt{}
	tbl, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Table = tbl
	if p.consume(lexer.TokAs) {
		alias, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		stmt.Alias = alias
	}
	if p.consume(lexer.TokWhere) {
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		stmt.Where = cond
	}
	if p.check(lexer.TokReturning) {
		p.advance()
		var err error
		stmt.Returning, err = p.parseSelectList()
		if err != nil {
			return nil, err
		}
	}
	return stmt, nil
}

// ---- MERGE ----

func (p *Parser) parseMerge() (*MergeStmt, error) {
	p.advance()                    // MERGE
	p.consume(lexer.TokInsertInto) // INTO
	stmt := &MergeStmt{}
	tgt, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Target = tgt
	if p.consume(lexer.TokAs) {
		stmt.TargetAlias, err = p.expectIdent()
		if err != nil {
			return nil, err
		}
	}

	if !p.checkLiteral("using") {
		return nil, p.errorf(p.peek(), "expected USING")
	}
	p.advance()
	src, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Source = src
	if p.consume(lexer.TokAs) {
		stmt.SourceAlias, err = p.expectIdent()
		if err != nil {
			return nil, err
		}
	}

	if _, err := p.expect(lexer.TokOn); err != nil {
		return nil, err
	}
	stmt.On, err = p.parseExpr()
	if err != nil {
		return nil, err
	}

	for p.check(lexer.TokWhen) {
		mw, err := p.parseMergeWhen()
		if err != nil {
			return nil, err
		}
		stmt.WhenClauses = append(stmt.WhenClauses, mw)
	}
	return stmt, nil
}

func (p *Parser) parseMergeWhen() (MergeWhen, error) {
	var mw MergeWhen
	p.advance() // WHEN
	if p.consume(lexer.TokNot) {
		mw.Matched = false
		if !p.check(lexer.TokMatched) {
			return mw, p.errorf(p.peek(), "expected MATCHED")
		}
		p.advance()
		if p.checkLiteral("by") {
			p.advance()
			if p.checkLiteral("source") {
				p.advance()
				mw.BySource = true
			}
		}
	} else {
		if !p.check(lexer.TokMatched) {
			return mw, p.errorf(p.peek(), "expected MATCHED")
		}
		p.advance()
		mw.Matched = true
	}

	if !p.checkLiteral("then") {
		return mw, p.errorf(p.peek(), "expected THEN")
	}
	p.advance()

	switch p.peek().Type {
	case lexer.TokUpdate:
		p.advance()
		if _, err := p.expect(lexer.TokSet); err != nil {
			return mw, err
		}
		sets, err := p.parseSetClauses()
		if err != nil {
			return mw, err
		}
		mw.Action = "UPDATE"
		mw.Sets = sets
	case lexer.TokInsert:
		p.advance()
		mw.Action = "INSERT"
		if p.consume(lexer.TokLParen) {
			cols, err := p.parseIdentList()
			if err != nil {
				return mw, err
			}
			mw.InsertColumns = cols
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return mw, err
			}
		}
		if _, err := p.expect(lexer.TokValues); err != nil {
			return mw, err
		}
		if _, err := p.expect(lexer.TokLParen); err != nil {
			return mw, err
		}
		vals, err := p.parseExprList()
		if err != nil {
			return mw, err
		}
		mw.InsertValues = vals
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return mw, err
		}
	case lexer.TokDelete:
		p.advance()
		mw.Action = "DELETE"
	default:
		return mw, p.errorf(p.peek(), "expected UPDATE, INSERT, or DELETE in MERGE WHEN")
	}
	return mw, nil
}

// ---- CREATE ----

func (p *Parser) parseCreate() (Statement, error) {
	p.advance() // CREATE
	tok := p.peek()
	switch tok.Type {
	case lexer.TokDatabase:
		return p.parseCreateDatabase()
	case lexer.TokTable:
		return p.parseCreateTable()
	case lexer.TokIndex:
		p.advance() // INDEX
		return p.parseCreateIndex(false)
	case lexer.TokUnique:
		p.advance()
		if _, err := p.expect(lexer.TokIndex); err != nil {
			return nil, err
		}
		return p.parseCreateIndex(true)
	case lexer.TokUser:
		return p.parseCreateUser()
	case lexer.TokView:
		return p.parseCreateView()
	}
	// CREATE IF NOT EXISTS TABLE ...
	if p.checkLiteral("if") {
		// handled inside parseCreateTable etc.
		return p.parseCreateTable()
	}
	return nil, p.errorf(tok, "unexpected token after CREATE: %q", tok.Literal)
}

func (p *Parser) parseCreateView() (*CreateViewStmt, error) {
	p.advance() // VIEW
	ifNotExists := p.consumeIfNotExists()
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	if !p.checkLiteral("as") {
		return nil, p.errorf(p.peek(), "expected AS after view name")
	}
	p.advance() // AS

	// Capture raw SQL position before parsing SELECT.
	startPos := p.pos
	q, err := p.parseSelect()
	if err != nil {
		return nil, err
	}
	// Reconstruct a rough raw SQL from the tokens we consumed.
	var rawParts []string
	for i := startPos; i < p.pos; i++ {
		rawParts = append(rawParts, p.tokens[i].Literal)
	}
	rawSQL := strings.Join(rawParts, " ")

	return &CreateViewStmt{Name: name, IfNotExists: ifNotExists, Query: q, RawSQL: rawSQL}, nil
}

func (p *Parser) parseCreateDatabase() (*CreateDatabaseStmt, error) {
	p.advance() // DATABASE
	ifNotExists := p.consumeIfNotExists()
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	return &CreateDatabaseStmt{Name: name, IfNotExists: ifNotExists}, nil
}

func (p *Parser) parseCreateTable() (*CreateTableStmt, error) {
	p.consume(lexer.TokTable)
	ifNotExists := p.consumeIfNotExists()
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt := &CreateTableStmt{Name: name, IfNotExists: ifNotExists}

	if _, err := p.expect(lexer.TokLParen); err != nil {
		return nil, err
	}
	for !p.check(lexer.TokRParen) && !p.check(lexer.TokEOF) {
		if p.check(lexer.TokPrimaryKey) || p.check(lexer.TokUnique) ||
			p.check(lexer.TokForeignKey) || p.check(lexer.TokCheck) ||
			p.check(lexer.TokConstraint) {
			tc, err := p.parseTableConstraint()
			if err != nil {
				return nil, err
			}
			stmt.Constraints = append(stmt.Constraints, tc)
		} else {
			col, err := p.parseColumnDef()
			if err != nil {
				return nil, err
			}
			stmt.Columns = append(stmt.Columns, col)
		}
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	if _, err := p.expect(lexer.TokRParen); err != nil {
		return nil, err
	}
	return stmt, nil
}

func (p *Parser) parseColumnDef() (ColumnDef, error) {
	var col ColumnDef
	name, err := p.expectIdent()
	if err != nil {
		return col, err
	}
	col.Name = name

	ts, err := p.parseDataType()
	if err != nil {
		return col, err
	}
	col.TypeSpec = ts

	// Column constraints
	for {
		tok := p.peek()
		switch tok.Type {
		case lexer.TokPrimaryKey:
			p.advance()
			if p.checkLiteral("key") {
				p.advance()
			}
			col.PrimaryKey = true
		case lexer.TokNotNull:
			p.advance()
			if p.checkLiteral("null") {
				p.advance()
			}
			col.NotNull = true
		case lexer.TokNot:
			p.advance()
			p.consume(lexer.TokNull)
			col.NotNull = true
		case lexer.TokUnique:
			p.advance()
			col.Unique = true
		case lexer.TokAutoIncr:
			p.advance()
			col.AutoIncr = true
		case lexer.TokDefault:
			p.advance()
			def, err := p.parseExpr()
			if err != nil {
				return col, err
			}
			col.Default = def
		case lexer.TokCheck:
			p.advance()
			if _, err := p.expect(lexer.TokLParen); err != nil {
				return col, err
			}
			chk, err := p.parseExpr()
			if err != nil {
				return col, err
			}
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return col, err
			}
			col.Check = chk
		case lexer.TokReferences:
			p.advance()
			fk, err := p.parseFKRef()
			if err != nil {
				return col, err
			}
			col.References = &fk
		default:
			goto doneColConstraints
		}
	}
doneColConstraints:
	return col, nil
}

func (p *Parser) parseDataType() (DataTypeSpec, error) {
	tok := p.peek()
	var ts DataTypeSpec
	switch tok.Type {
	case lexer.TokIntType:
		p.advance()
		ts.Type = types.TypeInt
	case lexer.TokSmallInt:
		p.advance()
		ts.Type = types.TypeSmallInt
	case lexer.TokBigInt:
		p.advance()
		ts.Type = types.TypeInt // bigint = int
	case lexer.TokFloatType, lexer.TokDouble:
		p.advance()
		ts.Type = types.TypeFloat
	case lexer.TokDecimal:
		p.advance()
		ts.Type = types.TypeDecimal
		if p.consume(lexer.TokLParen) {
			prec, err := p.parseInt()
			if err != nil {
				return ts, err
			}
			ts.Precision = prec
			if p.consume(lexer.TokComma) {
				scale, err := p.parseInt()
				if err != nil {
					return ts, err
				}
				ts.Scale = scale
			}
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return ts, err
			}
		}
	case lexer.TokBoolType:
		p.advance()
		ts.Type = types.TypeBool
	case lexer.TokChar:
		p.advance()
		ts.Type = types.TypeChar
		if p.consume(lexer.TokLParen) {
			n, err := p.parseInt()
			if err != nil {
				return ts, err
			}
			ts.Length = n
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return ts, err
			}
		}
	case lexer.TokVarchar:
		p.advance()
		ts.Type = types.TypeVarchar
		if p.consume(lexer.TokLParen) {
			n, err := p.parseInt()
			if err != nil {
				return ts, err
			}
			ts.Length = n
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return ts, err
			}
		}
	case lexer.TokText:
		p.advance()
		ts.Type = types.TypeText
	case lexer.TokBlob:
		p.advance()
		ts.Type = types.TypeBlob
	case lexer.TokDate:
		p.advance()
		ts.Type = types.TypeDate
	case lexer.TokTime:
		p.advance()
		ts.Type = types.TypeTime
	case lexer.TokDatetime:
		p.advance()
		ts.Type = types.TypeDatetime
	case lexer.TokTimestamp:
		p.advance()
		ts.Type = types.TypeTimestamp
	case lexer.TokUUID:
		p.advance()
		ts.Type = types.TypeUUID
	case lexer.TokJSON:
		p.advance()
		ts.Type = types.TypeJSON
	default:
		return ts, p.errorf(tok, "expected data type, got %q", tok.Literal)
	}
	return ts, nil
}

func (p *Parser) parseTableConstraint() (TableConstraint, error) {
	var tc TableConstraint
	if p.check(lexer.TokConstraint) {
		p.advance()
		name, err := p.expectIdent()
		if err != nil {
			return tc, err
		}
		tc.Name = name
	}
	tok := p.peek()
	switch tok.Type {
	case lexer.TokPrimaryKey:
		p.advance()
		if p.checkLiteral("key") {
			p.advance()
		}
		cols, err := p.parseColumnList()
		if err != nil {
			return tc, err
		}
		tc.Kind = ConstraintPrimaryKey
		tc.Columns = cols
	case lexer.TokUnique:
		p.advance()
		cols, err := p.parseColumnList()
		if err != nil {
			return tc, err
		}
		tc.Kind = ConstraintUnique
		tc.Columns = cols
	case lexer.TokForeignKey:
		p.advance()
		if p.checkLiteral("key") {
			p.advance()
		}
		cols, err := p.parseColumnList()
		if err != nil {
			return tc, err
		}
		if _, err := p.expect(lexer.TokReferences); err != nil {
			return tc, err
		}
		fk, err := p.parseFKRef()
		if err != nil {
			return tc, err
		}
		fk.Column = strings.Join(cols, ",")
		tc.Kind = ConstraintForeignKey
		tc.Columns = cols
		tc.FK = &fk
	case lexer.TokCheck:
		p.advance()
		if _, err := p.expect(lexer.TokLParen); err != nil {
			return tc, err
		}
		expr, err := p.parseExpr()
		if err != nil {
			return tc, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return tc, err
		}
		tc.Kind = ConstraintCheck
		tc.Check = expr
	default:
		return tc, p.errorf(tok, "unexpected constraint keyword: %q", tok.Literal)
	}
	return tc, nil
}

func (p *Parser) parseFKRef() (FKRef, error) {
	var fk FKRef
	tbl, err := p.expectIdent()
	if err != nil {
		return fk, err
	}
	fk.Table = tbl
	if p.consume(lexer.TokLParen) {
		col, err := p.expectIdent()
		if err != nil {
			return fk, err
		}
		fk.Column = col
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return fk, err
		}
	}
	// ON DELETE / ON UPDATE
	for p.check(lexer.TokOn) {
		p.advance()
		tok := p.peek()
		isDelete := tok.Type == lexer.TokDelete
		isUpdate := tok.Type == lexer.TokUpdate
		if !isDelete && !isUpdate {
			break
		}
		p.advance()
		action, err := p.parseFKAction()
		if err != nil {
			return fk, err
		}
		if isDelete {
			fk.OnDelete = action
		} else {
			fk.OnUpdate = action
		}
	}
	return fk, nil
}

func (p *Parser) parseFKAction() (FKAction, error) {
	tok := p.peek()
	switch tok.Type {
	case lexer.TokCascade:
		p.advance()
		return FKCascade, nil
	case lexer.TokRestrict:
		p.advance()
		return FKRestrict, nil
	case lexer.TokSet:
		p.advance()
		if p.consume(lexer.TokNull) {
			return FKSetNull, nil
		}
		if p.checkLiteral("default") {
			p.advance()
			return FKSetDefault, nil
		}
		return FKRestrict, p.errorf(p.peek(), "expected NULL or DEFAULT after SET")
	case lexer.TokIdent:
		if strings.EqualFold(tok.Literal, "no") {
			p.advance()
			if p.checkLiteral("action") {
				p.advance()
			}
			return FKNoAction, nil
		}
	}
	return FKRestrict, p.errorf(tok, "expected FK action, got %q", tok.Literal)
}

func (p *Parser) parseColumnList() ([]string, error) {
	if _, err := p.expect(lexer.TokLParen); err != nil {
		return nil, err
	}
	cols, err := p.parseIdentList()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokRParen); err != nil {
		return nil, err
	}
	return cols, nil
}

func (p *Parser) parseCreateIndex(unique bool) (*CreateIndexStmt, error) {
	stmt := &CreateIndexStmt{Unique: unique}
	if p.checkLiteral("if") {
		p.advance()
		if p.checkLiteral("not") {
			p.advance()
		}
		if p.checkLiteral("exists") {
			p.advance()
		}
		stmt.IfNotExists = true
	}
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Name = name
	if _, err := p.expect(lexer.TokOn); err != nil {
		return nil, err
	}
	tbl, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.TableName = tbl
	if _, err := p.expect(lexer.TokLParen); err != nil {
		return nil, err
	}
	for {
		col, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		ic := IndexColumn{Name: col}
		if p.consume(lexer.TokDesc) {
			ic.Desc = true
		} else {
			p.consume(lexer.TokAsc)
		}
		stmt.Columns = append(stmt.Columns, ic)
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	if _, err := p.expect(lexer.TokRParen); err != nil {
		return nil, err
	}
	return stmt, nil
}

func (p *Parser) parseCreateUser() (*CreateUserStmt, error) {
	p.advance() // USER
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokWith); err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokPassword); err != nil {
		return nil, err
	}
	pwd, err := p.expect(lexer.TokString)
	if err != nil {
		return nil, err
	}
	return &CreateUserStmt{Name: name, Password: pwd.Literal}, nil
}

// ---- DROP ----

func (p *Parser) parseDrop() (Statement, error) {
	p.advance() // DROP
	tok := p.peek()
	switch tok.Type {
	case lexer.TokDatabase:
		p.advance()
		ifExists := p.consumeIfExists()
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		return &DropDatabaseStmt{Name: name, IfExists: ifExists}, nil
	case lexer.TokTable:
		p.advance()
		ifExists := p.consumeIfExists()
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		cascade := p.consume(lexer.TokCascade)
		return &DropTableStmt{Name: name, IfExists: ifExists, Cascade: cascade}, nil
	case lexer.TokIndex:
		p.advance()
		ifExists := p.consumeIfExists()
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		var tbl string
		if p.consume(lexer.TokOn) {
			tbl, err = p.expectIdent()
			if err != nil {
				return nil, err
			}
		}
		return &DropIndexStmt{Name: name, IfExists: ifExists, TableName: tbl}, nil
	case lexer.TokUser:
		p.advance()
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		return &DropUserStmt{Name: name}, nil
	case lexer.TokView:
		p.advance()
		ifExists := p.consumeIfExists()
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		return &DropViewStmt{Name: name, IfExists: ifExists}, nil
	}
	return nil, p.errorf(tok, "unexpected token after DROP: %q", tok.Literal)
}

// ---- ALTER ----

func (p *Parser) parseAlter() (Statement, error) {
	p.advance() // ALTER
	tok := p.peek()
	switch tok.Type {
	case lexer.TokTable:
		return p.parseAlterTable()
	case lexer.TokUser:
		return p.parseAlterUser()
	}
	return nil, p.errorf(tok, "unexpected token after ALTER: %q", tok.Literal)
}

func (p *Parser) parseAlterTable() (*AlterTableStmt, error) {
	p.advance() // TABLE
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt := &AlterTableStmt{Name: name}
	action, err := p.parseAlterAction()
	if err != nil {
		return nil, err
	}
	stmt.Action = action
	return stmt, nil
}

func (p *Parser) parseAlterAction() (AlterAction, error) {
	tok := p.peek()
	switch tok.Type {
	case lexer.TokAdd:
		p.advance()
		if p.consume(lexer.TokConstraint) {
			tc, err := p.parseTableConstraint()
			if err != nil {
				return nil, err
			}
			return &AlterAddConstraint{Constraint: tc}, nil
		}
		p.consume(lexer.TokColumn)
		col, err := p.parseColumnDef()
		if err != nil {
			return nil, err
		}
		return &AlterAddColumn{Col: col}, nil
	case lexer.TokDrop:
		p.advance()
		if p.check(lexer.TokConstraint) {
			p.advance()
			name, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			return &AlterDropConstraint{Name: name}, nil
		}
		p.consume(lexer.TokColumn)
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		cascade := p.consume(lexer.TokCascade)
		return &AlterDropColumn{Name: name, Cascade: cascade}, nil
	case lexer.TokRename:
		p.advance()
		if p.check(lexer.TokColumn) {
			p.advance()
			old, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(lexer.TokTo); err != nil {
				return nil, err
			}
			newName, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			return &AlterRenameColumn{OldName: old, NewName: newName}, nil
		}
		if _, err := p.expect(lexer.TokTo); err != nil {
			return nil, err
		}
		newName, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		return &AlterRenameTable{NewName: newName}, nil
	case lexer.TokAlter:
		p.advance()
		p.consume(lexer.TokColumn)
		colName, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		action2 := p.peek()
		switch action2.Type {
		case lexer.TokType:
			p.advance()
			ts, err := p.parseDataType()
			if err != nil {
				return nil, err
			}
			return &AlterColumnType{Column: colName, TypeSpec: ts}, nil
		case lexer.TokSet:
			p.advance()
			if p.consume(lexer.TokDefault) {
				def, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				return &AlterSetDefault{Column: colName, Default: def}, nil
			}
			if p.checkLiteral("not") {
				p.advance()
				p.consume(lexer.TokNull)
				return &AlterSetNotNull{Column: colName}, nil
			}
		case lexer.TokDrop:
			p.advance()
			if p.consume(lexer.TokDefault) {
				return &AlterDropDefault{Column: colName}, nil
			}
			if p.checkLiteral("not") {
				p.advance()
				p.consume(lexer.TokNull)
				return &AlterDropNotNull{Column: colName}, nil
			}
		}
		return nil, p.errorf(p.peek(), "unexpected ALTER COLUMN sub-command")
	}
	return nil, p.errorf(tok, "unexpected ALTER TABLE action: %q", tok.Literal)
}

func (p *Parser) parseAlterUser() (*AlterUserStmt, error) {
	p.advance() // USER
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokWith); err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokPassword); err != nil {
		return nil, err
	}
	pwd, err := p.expect(lexer.TokString)
	if err != nil {
		return nil, err
	}
	return &AlterUserStmt{Name: name, Password: pwd.Literal}, nil
}

// ---- TRUNCATE ----

func (p *Parser) parseTruncate() (*TruncateTableStmt, error) {
	p.advance() // TRUNCATE
	p.consume(lexer.TokTable)
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt := &TruncateTableStmt{Name: name}
	if p.check(lexer.TokRestart) {
		p.advance()
		p.consume(lexer.TokIdentity)
		stmt.RestartIdentity = true
	}
	return stmt, nil
}

// ---- TCL ----

func (p *Parser) parseBegin() (*BeginStmt, error) {
	p.advance() // BEGIN
	stmt := &BeginStmt{}
	if p.check(lexer.TokIsolation) {
		p.advance()
		var parts []string
		for p.check(lexer.TokRead) || p.check(lexer.TokRepeatable) || p.check(lexer.TokSerializable) ||
			p.check(lexer.TokCommitted) || p.check(lexer.TokUncommitted) || p.checkLiteral("serializable") {
			parts = append(parts, p.advance().Literal)
		}
		stmt.Isolation = strings.ToUpper(strings.Join(parts, " "))
	}
	return stmt, nil
}

func (p *Parser) parseRollback() (*RollbackStmt, error) {
	p.advance() // ROLLBACK
	stmt := &RollbackStmt{}
	if p.consume(lexer.TokTo) {
		p.consume(lexer.TokSavepoint)
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		stmt.Savepoint = name
	}
	return stmt, nil
}

func (p *Parser) parseRelease() (*ReleaseStmt, error) {
	p.advance() // RELEASE
	p.consume(lexer.TokSavepoint)
	name, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	return &ReleaseStmt{Name: name}, nil
}

// ---- DCL ----

func (p *Parser) parseGrant() (*GrantStmt, error) {
	p.advance() // GRANT
	stmt := &GrantStmt{}
	privs, err := p.parsePrivilegeList()
	if err != nil {
		return nil, err
	}
	stmt.Privileges = privs
	if _, err := p.expect(lexer.TokOn); err != nil {
		return nil, err
	}
	p.consume(lexer.TokTable)
	obj, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Object = obj
	if _, err := p.expect(lexer.TokTo); err != nil {
		return nil, err
	}
	to, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.To = to
	if p.check(lexer.TokWith) {
		p.advance()
		if p.checkLiteral("grant") {
			p.advance()
		}
		p.consume(lexer.TokIdent) // OPTION
		stmt.WithGrant = true
	}
	return stmt, nil
}

func (p *Parser) parseRevoke() (*RevokeStmt, error) {
	p.advance() // REVOKE
	stmt := &RevokeStmt{}
	privs, err := p.parsePrivilegeList()
	if err != nil {
		return nil, err
	}
	stmt.Privileges = privs
	if _, err := p.expect(lexer.TokOn); err != nil {
		return nil, err
	}
	p.consume(lexer.TokTable)
	obj, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.Object = obj
	if _, err := p.expect(lexer.TokFrom); err != nil {
		return nil, err
	}
	from, err := p.expectIdent()
	if err != nil {
		return nil, err
	}
	stmt.From = from
	return stmt, nil
}

func (p *Parser) parsePrivilegeList() ([]string, error) {
	var privs []string
	for {
		tok := p.peek()
		lit := strings.ToUpper(tok.Literal)
		switch lit {
		case "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALL":
			p.advance()
			privs = append(privs, lit)
		default:
			if len(privs) == 0 {
				return nil, p.errorf(tok, "expected privilege keyword, got %q", tok.Literal)
			}
			return privs, nil
		}
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	return privs, nil
}

// ---- SHOW ----

func (p *Parser) parseShow() (*ShowStmt, error) {
	p.advance() // SHOW
	tok := p.peek()
	what := strings.ToUpper(tok.Literal)
	p.advance()
	return &ShowStmt{What: what}, nil
}

// ---- Expression parsing (Pratt / precedence climbing) ----

const (
	precLowest  = 0
	precOr      = 1
	precAnd     = 2
	precNot     = 3
	precCompare = 4
	precConcat  = 5
	precAdd     = 6
	precMul     = 7
	precUnary   = 8
	precPostfix = 9
)

func (p *Parser) parseExpr() (Expr, error) {
	return p.parseExprPrec(precLowest)
}

func (p *Parser) parseExprPrec(minPrec int) (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}

	for {
		tok := p.peek()

		// Postfix: IS [NOT] NULL
		if tok.Type == lexer.TokIs {
			p.advance()
			isNot := p.consume(lexer.TokNot)
			if !p.consume(lexer.TokNull) {
				return nil, p.errorf(p.peek(), "expected NULL after IS [NOT]")
			}
			left = &IsNullExpr{Expr: left, IsNot: isNot}
			continue
		}

		// Postfix: [NOT] BETWEEN x AND y
		isNot := false
		if tok.Type == lexer.TokNot {
			p.advance()
			tok = p.peek()
			isNot = true
		}
		if tok.Type == lexer.TokBetween {
			p.advance()
			low, err := p.parseExprPrec(precCompare + 1)
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(lexer.TokAnd); err != nil {
				return nil, err
			}
			high, err := p.parseExprPrec(precCompare + 1)
			if err != nil {
				return nil, err
			}
			left = &BetweenExpr{Expr: left, Low: low, High: high, IsNot: isNot}
			continue
		}
		if isNot {
			// Put back the NOT — it's a unary NOT
			p.pos--
			tok = p.peek()
		}

		// Postfix: [NOT] LIKE
		if tok.Type == lexer.TokNot && p.peekAt(1).Type == lexer.TokLike {
			p.advance()
			p.advance()
			pat, err := p.parseExprPrec(precCompare + 1)
			if err != nil {
				return nil, err
			}
			left = &LikeExpr{Expr: left, Pattern: pat, IsNot: true}
			continue
		}
		if tok.Type == lexer.TokLike {
			p.advance()
			pat, err := p.parseExprPrec(precCompare + 1)
			if err != nil {
				return nil, err
			}
			left = &LikeExpr{Expr: left, Pattern: pat, IsNot: false}
			continue
		}

		// Postfix: [NOT] IN (list | subquery)
		if tok.Type == lexer.TokNot && p.peekAt(1).Type == lexer.TokIn {
			p.advance()
			p.advance()
			ie, err := p.parseInBody(left, true)
			if err != nil {
				return nil, err
			}
			left = ie
			continue
		}
		if tok.Type == lexer.TokIn {
			p.advance()
			ie, err := p.parseInBody(left, false)
			if err != nil {
				return nil, err
			}
			left = ie
			continue
		}

		// Postfix: :: type cast
		if tok.Type == lexer.TokDblColon {
			p.advance()
			ts, err := p.parseDataType()
			if err != nil {
				return nil, err
			}
			left = &CastExpr{Expr: left, TypeSpec: ts}
			continue
		}

		// Postfix: -> and ->>
		if tok.Type == lexer.TokArrow {
			p.advance()
			key, err := p.parsePrimary()
			if err != nil {
				return nil, err
			}
			left = &JsonAccessExpr{Expr: left, Key: key, AsText: false}
			continue
		}
		if tok.Type == lexer.TokDblArrow {
			p.advance()
			key, err := p.parsePrimary()
			if err != nil {
				return nil, err
			}
			left = &JsonAccessExpr{Expr: left, Key: key, AsText: true}
			continue
		}

		prec, op := infixPrec(tok)
		if prec <= minPrec || prec == 0 {
			break
		}
		p.advance()
		right, err := p.parseExprPrec(prec)
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Left: left, Op: op, Right: right}
	}
	return left, nil
}

func infixPrec(tok lexer.Token) (int, string) {
	switch tok.Type {
	case lexer.TokOr:
		return precOr, "OR"
	case lexer.TokAnd:
		return precAnd, "AND"
	case lexer.TokEq:
		return precCompare, "="
	case lexer.TokNeq:
		return precCompare, "!="
	case lexer.TokLt:
		return precCompare, "<"
	case lexer.TokLte:
		return precCompare, "<="
	case lexer.TokGt:
		return precCompare, ">"
	case lexer.TokGte:
		return precCompare, ">="
	case lexer.TokConcat:
		return precConcat, "||"
	case lexer.TokPlus:
		return precAdd, "+"
	case lexer.TokMinus:
		return precAdd, "-"
	case lexer.TokStar:
		return precMul, "*"
	case lexer.TokSlash:
		return precMul, "/"
	case lexer.TokPercent:
		return precMul, "%"
	}
	return 0, ""
}

func (p *Parser) parseUnary() (Expr, error) {
	tok := p.peek()
	switch tok.Type {
	case lexer.TokNot:
		p.advance()
		expr, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: "NOT", Expr: expr}, nil
	case lexer.TokMinus:
		p.advance()
		expr, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: "-", Expr: expr}, nil
	case lexer.TokPlus:
		p.advance()
		return p.parseUnary()
	}
	return p.parsePrimary()
}

func (p *Parser) parsePrimary() (Expr, error) {
	tok := p.peek()

	switch tok.Type {
	case lexer.TokInt:
		p.advance()
		n, err := strconv.ParseInt(tok.Literal, 10, 64)
		if err != nil {
			return nil, p.errorf(tok, "invalid integer: %q", tok.Literal)
		}
		return &LiteralExpr{Value: types.IntValue(n)}, nil

	case lexer.TokFloat:
		p.advance()
		f, err := strconv.ParseFloat(tok.Literal, 64)
		if err != nil {
			return nil, p.errorf(tok, "invalid float: %q", tok.Literal)
		}
		return &LiteralExpr{Value: types.FloatValue(f)}, nil

	case lexer.TokString:
		p.advance()
		return &LiteralExpr{Value: types.StringValue(tok.Literal)}, nil

	case lexer.TokBlobHex:
		p.advance()
		b := parseHex(tok.Literal)
		return &LiteralExpr{Value: types.BytesValue(b)}, nil

	case lexer.TokNull:
		p.advance()
		return &LiteralExpr{Value: types.NullValue()}, nil

	case lexer.TokTrue:
		p.advance()
		return &LiteralExpr{Value: types.BoolValue(true)}, nil

	case lexer.TokFalse:
		p.advance()
		return &LiteralExpr{Value: types.BoolValue(false)}, nil

	case lexer.TokStar:
		p.advance()
		return &StarExpr{}, nil

	case lexer.TokLParen:
		p.advance()
		// Subquery?
		if p.check(lexer.TokSelect) {
			sub, err := p.parseSelect()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(lexer.TokRParen); err != nil {
				return nil, err
			}
			return &SubQueryExpr{Query: sub}, nil
		}
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
		return expr, nil

	case lexer.TokExists:
		p.advance()
		if _, err := p.expect(lexer.TokLParen); err != nil {
			return nil, err
		}
		sub, err := p.parseSelect()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
		return &ExistsExpr{SubQuery: sub}, nil

	case lexer.TokCase:
		return p.parseCase()

	case lexer.TokParam:
		p.advance()
		p.paramCount++
		return &ParamExpr{Index: p.paramCount}, nil

	case lexer.TokCast:
		return p.parseCast()

	case lexer.TokCoalesce, lexer.TokNullif, lexer.TokIfNull, lexer.TokIIF,
		lexer.TokCount, lexer.TokSum, lexer.TokAvg, lexer.TokMin, lexer.TokMax:
		p.advance()
		ce, err := p.parseCall(tok.Literal)
		if err != nil {
			return nil, err
		}
		return p.maybeParseOver(ce)

	case lexer.TokIdent:
		name := tok.Literal
		p.advance()
		// table.column
		if p.check(lexer.TokDot) {
			p.advance()
			col, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			return &QualifiedIdent{Table: name, Column: col}, nil
		}
		// function call
		if p.check(lexer.TokLParen) {
			ce, err := p.parseCall(name)
			if err != nil {
				return nil, err
			}
			return p.maybeParseOver(ce)
		}
		return &IdentExpr{Name: name}, nil
	}

	// Type keywords used as identifiers (e.g. column named "type")
	if isNonReservedKeyword(tok.Type) {
		p.advance()
		if p.check(lexer.TokDot) {
			p.advance()
			col, err := p.expectIdent()
			if err != nil {
				return nil, err
			}
			return &QualifiedIdent{Table: tok.Literal, Column: col}, nil
		}
		if p.check(lexer.TokLParen) {
			ce, err := p.parseCall(tok.Literal)
			if err != nil {
				return nil, err
			}
			return p.maybeParseOver(ce)
		}
		return &IdentExpr{Name: tok.Literal}, nil
	}

	return nil, p.errorf(tok, "unexpected token in expression: %q", tok.Literal)
}

func (p *Parser) parseInBody(left Expr, isNot bool) (Expr, error) {
	if _, err := p.expect(lexer.TokLParen); err != nil {
		return nil, err
	}
	if p.check(lexer.TokSelect) {
		sub, err := p.parseSelect()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokRParen); err != nil {
			return nil, err
		}
		return &InExpr{Expr: left, SubQuery: sub, IsNot: isNot}, nil
	}
	list, err := p.parseExprList()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokRParen); err != nil {
		return nil, err
	}
	return &InExpr{Expr: left, List: list, IsNot: isNot}, nil
}

func (p *Parser) parseCase() (*CaseExpr, error) {
	p.advance() // CASE
	ce := &CaseExpr{}
	// Simple CASE?
	if !p.check(lexer.TokWhen) {
		input, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		ce.Input = input
	}
	for p.check(lexer.TokWhen) {
		p.advance()
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.TokThen); err != nil {
			return nil, err
		}
		res, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		ce.Whens = append(ce.Whens, WhenClause{Condition: cond, Result: res})
	}
	if p.consume(lexer.TokElse) {
		el, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		ce.Else = el
	}
	if _, err := p.expect(lexer.TokEnd); err != nil {
		return nil, err
	}
	return ce, nil
}

func (p *Parser) parseCast() (*CastExpr, error) {
	p.advance() // CAST
	if _, err := p.expect(lexer.TokLParen); err != nil {
		return nil, err
	}
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokAs); err != nil {
		return nil, err
	}
	ts, err := p.parseDataType()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokRParen); err != nil {
		return nil, err
	}
	return &CastExpr{Expr: expr, TypeSpec: ts}, nil
}

func (p *Parser) parseCall(name string) (*CallExpr, error) {
	if _, err := p.expect(lexer.TokLParen); err != nil {
		return nil, err
	}
	ce := &CallExpr{Name: strings.ToLower(name)}
	if p.check(lexer.TokRParen) {
		p.advance()
		return ce, nil
	}
	if p.check(lexer.TokStar) {
		p.advance()
		ce.Star = true
	} else {
		if p.consume(lexer.TokDistinct) {
			ce.Distinct = true
		}
		args, err := p.parseExprList()
		if err != nil {
			return nil, err
		}
		ce.Args = args
	}
	if _, err := p.expect(lexer.TokRParen); err != nil {
		return nil, err
	}
	return ce, nil
}

// maybeParseOver wraps ce in a WindowExpr if followed by OVER.
func (p *Parser) maybeParseOver(ce *CallExpr) (Expr, error) {
	if !p.check(lexer.TokOver) {
		return ce, nil
	}
	p.advance() // OVER
	if _, err := p.expect(lexer.TokLParen); err != nil {
		return nil, err
	}
	spec, err := p.parseWindowSpec()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.TokRParen); err != nil {
		return nil, err
	}
	return &WindowExpr{Func: ce, Over: spec}, nil
}

// parseWindowSpec parses [PARTITION BY exprs] [ORDER BY cols] inside OVER (...).
func (p *Parser) parseWindowSpec() (WindowSpec, error) {
	var spec WindowSpec
	if p.check(lexer.TokPartition) {
		p.advance()
		if !p.checkLiteral("by") {
			return spec, p.errorf(p.peek(), "expected BY after PARTITION")
		}
		p.advance()
		exprs, err := p.parseExprList()
		if err != nil {
			return spec, err
		}
		spec.PartitionBy = exprs
	}
	if p.check(lexer.TokOrderBy) {
		p.advance()
		if p.checkLiteral("by") {
			p.advance()
		}
		cols, err := p.parseOrderByList()
		if err != nil {
			return spec, err
		}
		spec.OrderBy = cols
	}
	return spec, nil
}

// ---- Helpers ----

func (p *Parser) parseExprList() ([]Expr, error) {
	var list []Expr
	for {
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		list = append(list, expr)
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	return list, nil
}

func (p *Parser) parseIdentList() ([]string, error) {
	var list []string
	for {
		name, err := p.expectIdent()
		if err != nil {
			return nil, err
		}
		list = append(list, name)
		if !p.consume(lexer.TokComma) {
			break
		}
	}
	return list, nil
}

func (p *Parser) parseInt() (int, error) {
	tok, err := p.expect(lexer.TokInt)
	if err != nil {
		return 0, err
	}
	n, err2 := strconv.Atoi(tok.Literal)
	if err2 != nil {
		return 0, p.errorf(tok, "expected integer, got %q", tok.Literal)
	}
	return n, nil
}

func (p *Parser) consumeIfExists() bool {
	if p.checkLiteral("if") {
		p.advance()
		if p.checkLiteral("exists") {
			p.advance()
			return true
		}
	}
	return false
}

func (p *Parser) consumeIfNotExists() bool {
	if p.checkLiteral("if") {
		p.advance()
		if p.checkLiteral("not") {
			p.advance()
		}
		if p.checkLiteral("exists") {
			p.advance()
			return true
		}
	}
	return false
}

func parseHex(s string) []byte {
	// s is like "0xDEADBEEF"
	if len(s) > 2 && (s[1] == 'x' || s[1] == 'X') {
		s = s[2:]
	}
	if len(s)%2 != 0 {
		s = "0" + s
	}
	b := make([]byte, len(s)/2)
	for i := range b {
		hi := hexNibble(s[i*2])
		lo := hexNibble(s[i*2+1])
		b[i] = hi<<4 | lo
	}
	return b
}

func hexNibble(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}

func isTypeKeyword(tt lexer.TokenType) bool {
	switch tt {
	case lexer.TokIntType, lexer.TokSmallInt, lexer.TokBigInt, lexer.TokFloatType,
		lexer.TokDouble, lexer.TokDecimal, lexer.TokBoolType, lexer.TokChar,
		lexer.TokVarchar, lexer.TokText, lexer.TokBlob, lexer.TokDate,
		lexer.TokTime, lexer.TokDatetime, lexer.TokTimestamp, lexer.TokUUID, lexer.TokJSON:
		return true
	}
	return false
}

// isNonReservedKeyword returns true for keywords that can appear as identifiers.
func isNonReservedKeyword(tt lexer.TokenType) bool {
	switch tt {
	case lexer.TokDesc, lexer.TokAsc, lexer.TokType, lexer.TokAdd, lexer.TokColumn,
		lexer.TokRename, lexer.TokModify, lexer.TokWith, lexer.TokRestart,
		lexer.TokIdentity, lexer.TokUser, lexer.TokPassword, lexer.TokPrivilege,
		lexer.TokRead, lexer.TokWrite, lexer.TokIsolation,
		lexer.TokNoAction, lexer.TokConflict, lexer.TokNothing, lexer.TokExcluded,
		lexer.TokMatched, lexer.TokReferences, lexer.TokRecursive,
		lexer.TokReturning, lexer.TokExplain, lexer.TokAnalyze,
		lexer.TokOver, lexer.TokPartition, lexer.TokRows,
		lexer.TokRange, lexer.TokUnbounded, lexer.TokPreceding, lexer.TokFollowing,
		lexer.TokPrepare, lexer.TokExecute, lexer.TokDeallocate:
		return true
	}
	return false
}
