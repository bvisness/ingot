package ingot2go

import (
	"bytes"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"io"
	"reflect"
	"slices"

	"github.com/bvisness/ingot/utils"
)

func ParseFile(filename string, src []byte, out io.Writer) {
	var l Lexer

	// NOTE(ben): It's very stupid, but we have to give the lexer its own copy of
	// the source because it will actually overwrite the source with whitespace
	// as part of babysitting the standard Go lexer.
	l.src = slices.Clone(src)
	l.fset = NewFileSet()
	l.file = l.fset.AddFile(filename, src)

	l.goScanner.Init(l.file, src, l.scanErrorHandler, scanner.ScanComments)

	p := NewParser(&l)
	parsed, ok := p.parseIngotList(token.EOF)
	fmt.Printf("%s\n", parsed.Dump(p.l.fset))
	parsed.Validate()
	if !ok {
		// TODO(ben): Better error handling (but I don't yet know what I want this
		// function's own API to be)
		for _, err := range p.errors {
			fmt.Printf("ERROR: %s\n", err.String())
		}
		panic("failed to parse")
	}
	output, err := transpileFile(p.l.fset, parsed)
	if err != nil {
		fmt.Printf("ERROR: %v\n", err)
		panic("failed to transpile")
	}
	fmt.Printf("%s\n", string(output))

	// TODO(ben): Return the writer's error so the caller can handle it, but also
	// return all the other errors :)
	out.Write(output)
}

// ============================================================================
// LEXER

const ingotTokenStart = 1000

const (
	Text token.Token = iota + ingotTokenStart

	TagStart        // < (note that this is a distinct token from [token.LSS])
	ClosingTagStart // </
	TagEndUnclosed  // > (note that this is a distinct token from [token.GTR])
	TagEndClosed    // />

	Eq          // =
	String      // "foo"
	GoExprStart // {{
	GoExprEnd   // }}

	// NOTE(ben): For loops, if/else, etc. are lexed using the actual Go scanner.
)

type operator struct {
	lit string
	tok token.Token
}

var operators = []operator{
	// NOTE(ben): Longest first, at least in cases where there is ambiguity
	{"</", ClosingTagStart}, {"/>", TagEndClosed},
	{"<", TagStart}, {">", TagEndUnclosed},

	{"=", Eq}, {"{{", GoExprStart},
	// NOTE(ben): We don't include GoExprEnd here because it is encountered
	// specially by the Go scanner, not by the Ingot lexer.
}

type Lexer struct {
	src  []byte
	fset *FileSet
	file *token.File

	state       ingotLexerState
	outerStates []ingotLexerState

	// Position in the file. Kept in sync with the Go scanner since it has its
	// own cursor. Modifying this is not recommended :)
	cur int

	// For Go lexing
	goScanner  scanner.Scanner
	prevGoTok  token.Token
	blankedCur int
}

type ingotLexerState int

const (
	ilStateGo ingotLexerState = iota
	ilStateTag
	ilStateTagContents
	ilStateClosingTag
)

type ingotToken struct {
	// The token's kind.
	Kind token.Token
	// The token's position as a [token.Pos].
	Pos token.Pos
	// The token's length in the source
	Len int
}

func (t *ingotToken) String() string {
	return fmt.Sprintf("%s(%v)", t.Kind.String(), t.Pos)
}

func (t ingotToken) Valid() bool {
	return t.Kind != token.ILLEGAL
}

func (t ingotToken) Offset(fset *FileSet) int {
	return fset.OffsetInFile(t.Pos)
}

func (t ingotToken) End() token.Pos {
	return t.Pos + token.Pos(t.Len)
}

func (t ingotToken) EndOffset(fset *FileSet) int {
	return t.Offset(fset) + t.Len
}

func (t ingotToken) Lit(fset *FileSet) string {
	off := t.Offset(fset)
	return string(fset.SourceForPos(t.Pos)[off : off+t.Len])
}

// NOTE(ben): The final "literal" return value is normalized somewhat to always
// return the characters recognized as the token, even for normal Go operators.
func (l *Lexer) Lex() ingotToken {
	switch l.state {
	case ilStateGo:
		// NOTE(ben): Lex a Go token
		pos, tok, _ := l.goScanner.Scan()
		// NOTE(ben): Sync general cursor with the Go scanner.
		l.cur = scannerOffset(&l.goScanner)

		if tokenCanPrecedeTag(l.prevGoTok) && tok == token.LSS {
			// NOTE(ben): Saw '<' in a place that supports tags; switch to Ingot and
			// re-lex the '<' as a tag start
			l.pushOuterState()
			l.state = ilStateTag
			l.cur = l.posToOffset(pos)
			return l.Lex()
		}
		if tok == token.RBRACE && l.remaining() > 0 && l.src[l.cur] == '}' {
			// NOTE(ben): Crude way of detecting '}}', which switches back to Ingot
			l.state = l.popOuterState()
			l.cur = l.posToOffset(pos + 2)
			return l.newToken(pos, GoExprEnd, "}}")
		}
		l.prevGoTok = tok
		return l.newToken(pos, tok, string(l.src[l.posToOffset(pos):l.cur]))
	case ilStateTag:
		// NOTE(ben): Advance past whitespace, maybe EOF
		for l.remaining() > 0 && isspace(l.src[l.cur]) {
			l.cur++
		}
		if l.remaining() == 0 {
			return l.eof()
		}

		if tok := l.lexOperator(); tok.Valid() {
			switch tok.Kind {
			case TagEndClosed:
				// NOTE(ben): Tag self-closed; back to previous state
				l.state = l.popOuterState()
			case TagEndUnclosed:
				// NOTE(ben): Now inside the tag
				l.state = ilStateTagContents
			case GoExprStart:
				// NOTE(ben): Go expression inside the tag somewhere. Switch back to
				// Go and note that we just parsed a `<` from Go's perspective so we
				// don't have to worry about semicolon insertion below.
				l.pushOuterState()
				l.state = ilStateGo
			}
			if l.state == ilStateGo {
				l.blankOutIngotCodeAndResetScanner()
			}
			return tok
		}
		if tok := l.lexIdent(); tok.Valid() {
			return tok
		}
		if tok := l.lexString(); tok.Valid() {
			return tok
		}

		pos := l.pos()
		lit := string(l.src[l.cur])
		l.cur++
		return l.newToken(pos, token.ILLEGAL, lit)
	case ilStateTagContents:
		start := l.cur
		for l.remaining() > 0 && l.src[l.cur] != '<' && !l.peekLit("{{") {
			l.cur++
		}

		if start < l.cur {
			return l.newToken(l.posAt(start), Text, string(l.src[start:l.cur]))
		} else if l.remaining() == 0 {
			return l.eof()
		} else {
			// NOTE(ben): Some operator
			tok := l.lexOperator()
			utils.Assert(tok.Valid())
			switch tok.Kind {
			case GoExprStart:
				l.pushOuterState()
				l.state = ilStateGo
				l.blankOutIngotCodeAndResetScanner()
			case ClosingTagStart:
				l.state = ilStateClosingTag
			case TagStart:
				l.pushOuterState()
				l.state = ilStateTag
			default:
				panic(fmt.Sprintf("unexpected operator %s", tok.Lit(l.fset)))
			}
			return tok
		}
	case ilStateClosingTag:
		// NOTE(ben): Advance past whitespace, maybe EOF
		for l.remaining() > 0 && isspace(l.src[l.cur]) {
			l.cur++
		}
		if l.remaining() == 0 {
			return l.eof()
		}

		for _, op := range operators {
			if l.peekLit(op.lit) {
				if op.tok == TagEndClosed || op.tok == TagEndUnclosed {
					// NOTE(ben): Tag closed; back to previous state
					l.state = l.popOuterState()
				}
				pos := l.pos()
				l.cur += len(op.lit)
				if l.state == ilStateGo {
					// NOTE(ben): Reset Go scanner
					l.blankOutIngotCodeAndResetScanner()
					l.src[l.cur-1] = '_'                  // NOTE(ben): Reset semicolon insertion
					_, goTok, goLit := l.goScanner.Scan() // NOTE(ben): Consume the underscore
					l.prevGoTok = token.ILLEGAL
					utils.Assert(goTok == token.IDENT && goLit == "_")
				}
				return l.newToken(pos, op.tok, op.lit)
			}
		}
		if tok := l.lexOperator(); tok.Valid() {
			if tok.Kind == TagEndClosed || tok.Kind == TagEndUnclosed {
				// NOTE(ben): Tag closed; back to previous state
				l.state = l.popOuterState()
			}
			if l.state == ilStateGo {
				// NOTE(ben): Reset Go scanner
				l.blankOutIngotCodeAndResetScanner()
				l.src[l.cur-1] = '_'                  // NOTE(ben): Reset semicolon insertion
				_, goTok, goLit := l.goScanner.Scan() // NOTE(ben): Consume the underscore
				utils.Assert(goTok == token.IDENT && goLit == "_")
			}
			return tok
		}
		if tok := l.lexIdent(); tok.Valid() {
			return tok
		}

		start := l.cur
		l.cur++
		return l.illegal(start)
	default:
		panic(fmt.Sprintf("unexpected state %v", l.state))
	}
}

func (l *Lexer) peekLit(lit string) bool {
	if l.remaining() < len(lit) {
		return false
	}
	return string(l.src[l.cur:l.cur+len(lit)]) == lit
}

func (l *Lexer) lexOperator() ingotToken {
	start := l.cur
	for _, op := range operators {
		if l.peekLit(op.lit) {
			pos := l.pos()
			l.cur += len(op.lit)
			return l.newToken(pos, op.tok, op.lit)
		}
	}
	return l.illegal(start)
}

func (l *Lexer) lexIdent() ingotToken {
	utils.Assert(l.remaining() > 0)
	start := l.cur
	if isalpha(l.src[l.cur]) {
		l.cur++
		for l.remaining() > 0 && (isalpha(l.src[l.cur]) || isdigit(l.src[l.cur])) {
			l.cur++
		}
		return l.newToken(l.posAt(start), token.IDENT, string(l.src[start:l.cur]))
	}
	return l.illegal(start)
}

func (l *Lexer) lexString() ingotToken {
	utils.Assert(l.remaining() > 0)
	start := l.cur
	if l.src[l.cur] == '"' {
		l.cur++
		escapeNext := false
		for ; ; l.cur++ {
			if l.remaining() == 0 {
				return l.illegal(start)
			}
			if escapeNext {
				escapeNext = false
				continue
			}

			switch l.src[l.cur] {
			case '"':
				l.cur++
				return l.newToken(l.posAt(start), token.STRING, string(l.src[start:l.cur]))
			case '\\':
				escapeNext = true
			}
		}
	}
	return l.illegal(start)
}

func (l *Lexer) pushOuterState() {
	l.outerStates = append(l.outerStates, l.state)
}

func (l *Lexer) popOuterState() ingotLexerState {
	res := l.outerStates[len(l.outerStates)-1]
	l.outerStates = l.outerStates[:len(l.outerStates)-1]
	return res
}

func (l *Lexer) pos() token.Pos {
	return l.posAt(l.cur)
}

func (l *Lexer) posAt(offset int) token.Pos {
	return token.Pos(l.file.Base() + offset)
}

func (l *Lexer) posToOffset(pos token.Pos) int {
	return int(pos) - l.file.Base()
}

func (l *Lexer) remaining() int {
	utils.Assert(l.cur <= len(l.src))
	return len(l.src) - l.cur
}

func (l *Lexer) blankOutIngotCodeAndResetScanner() {
	for i := l.blankedCur; i < l.cur; i++ {
		l.src[i] = ' '
	}
	l.blankedCur = l.cur
	l.goScanner.Init(l.file, l.src, l.scanErrorHandler, scanner.ScanComments)
	l.prevGoTok = token.ILLEGAL
}

func (l *Lexer) newToken(pos token.Pos, tok token.Token, lit string) ingotToken {
	return ingotToken{
		Kind: tok,
		Pos:  pos,
		Len:  len(lit),
	}
}

func (l *Lexer) eof() ingotToken {
	return l.newToken(l.posAt(len(l.src)), token.EOF, "")
}

func (l *Lexer) illegal(at int) ingotToken {
	return l.newToken(l.posAt(at), token.ILLEGAL, string(l.src[at:]))
}

func (l *Lexer) scanErrorHandler(pos token.Position, msg string) {
	fmt.Printf("ERROR: %s\t%s", pos, msg)
}

func isalpha(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func isdigit(c byte) bool {
	return '0' <= c && c <= '9'
}

func isspace(c byte) bool {
	switch c {
	case ' ', '\f', '\n', '\r', '\t', '\v':
		return true
	default:
		return false
	}
}

// NOTE(ben): The Go [scanner.Scanner] type hides its cursor position,
// `.offset`, for absolutely no good reason.
//
// The result of this is a direct index into the source file, so equivalent
// to `p.cur`.
func scannerOffset(s *scanner.Scanner) int {
	return int(reflect.ValueOf(s).Elem().FieldByName("offset").Int())
}

// NOTE(ben): This is far from an exact science. Certainly we need to avoid
// those places where it is valid to put a less-than operator. But outside of
// that, there are still many places where it is invalid to put a Go struct as
// well, and at that point the question is: do you want the error to be a bad
// less-than, or a bad struct?
func tokenCanPrecedeTag(tok token.Token) bool {
	switch tok {
	case token.RETURN:
		return true
	case
		token.INC, token.DEC,
		token.PERIOD,
		token.RPAREN, token.RBRACK, token.RBRACE,
		token.SEMICOLON:
		return false
	default:
		return tok.IsOperator()
	}
}

// ============================================================================
// PARSER

type Parser struct {
	l      *Lexer
	errors []ParserError // TODO(ben): Better error type

	peeked *ingotToken
	pos    token.Pos // NOTE(ben): Peeking shouldn't move the "current" position.
}

func NewParser(lexer *Lexer) Parser {
	return Parser{
		l:   lexer,
		pos: lexer.pos(),
	}
}

type ParserError struct {
	Message string
	Pos     token.Pos
}

func (e *ParserError) String() string {
	return fmt.Sprintf("%v: %s", e.Pos, e.Message)
}

func (p *Parser) err[T any](v T, at token.Pos, msg string, args ...any) (T, bool) {
	p.errors = append(p.errors, ParserError{
		Message: fmt.Sprintf(msg, args...),
		Pos:     at,
	})
	return v, false
}

func (p *Parser) expect(kind token.Token) (ingotToken, bool) {
	tok := p.next()
	return tok, tok.Kind == kind
}

func (p *Parser) next() ingotToken {
	if p.peeked != nil {
		res := *p.peeked
		p.peeked = nil
		p.pos = p.l.pos()
		return res
	}
	tok := p.l.Lex()
	p.pos = p.l.pos()
	return tok
}

func (p *Parser) peek() ingotToken {
	if p.peeked != nil {
		return *p.peeked
	}

	tok := p.l.Lex()
	p.peeked = &tok
	return tok
}

// Parses an "Ingot list", which is just a sequence of Go code and Ingot tags, up until the
// provided delimiter. Does not consume the delimiter.
func (p *Parser) parseIngotList(delimiter token.Token) (*ASTNode, bool) {
	// Runs of Go tokens with Ingot tags here and there
	list := &ASTNode{Kind: ASTList}
	list.Pos = p.pos
	overallStart, overallEnd := list.Pos, list.Pos
	goStart := list.Pos
	for {
		tok := p.peek()
		if tok.Kind == delimiter {
			break
		}
		overallEnd = tok.End() // NOTE(ben): Make sure to exclude the delimiter from the result nodes' lengths.

		if tok.Kind == token.ILLEGAL {
			return p.err(list, tok.Pos, "invalid token")
		} else if tokenIsGo(tok.Kind) {
			p.next()
		} else {
			if overallEnd-goStart > 0 {
				list.Children = append(list.Children, &ASTNode{
					Kind: ASTGoSource,
					Pos:  goStart,
					Len:  int(tok.Pos - goStart),
				})
			}
			tag, ok := p.parseTag()
			if !ok {
				return list, false
			}
			list.Children = append(list.Children, tag)
			goStart = p.pos
		}
	}
	if overallEnd-goStart > 0 {
		list.Children = append(list.Children, &ASTNode{
			Kind: ASTGoSource,
			Pos:  goStart,
			Len:  int(overallEnd - goStart),
		})
	}

	list.Len = int(overallEnd - overallStart)
	return list, true
}

func (p *Parser) parseTag() (*ASTNode, bool) {
	t := &ASTNode{Kind: ASTTag}

	// Parse tag start
	if tok, ok := p.expect(TagStart); ok {
		t.Pos = tok.Pos
	} else {
		return p.err(t, tok.Pos, "expected '<' to open tag")
	}

	// Parse tag name
	// TODO(ben): Fragments
	if name, ok := p.expect(token.IDENT); ok {
		t.TagName = name.Lit(p.l.fset)
	} else {
		return p.err(t, name.Pos, "expected tag name")
	}

	// Parse attributes
	for {
		tok := p.peek()
		if tok.Kind != token.IDENT {
			break
		}
		if att, ok := p.parseAttribute(); ok {
			t.TagAttributes = append(t.TagAttributes, att)
		} else {
			return t, false // NOTE(ben): parseAttribute already emitted errors
		}
	}

	// Parse tag end / contents
	tagEnd := p.next()
	switch tagEnd.Kind {
	case TagEndUnclosed:
		if tagContents, ok := p.parseTagContents(t); ok {
			t.Children = tagContents
		} else {
			return t, false // NOTE(ben): parseTagContents already emitted errors
		}
		t.Len = int(p.pos - t.Pos)
	case TagEndClosed:
		t.Len = int(tagEnd.End() - t.Pos)
	default:
		return p.err(t, tagEnd.Pos, "expected end of tag")
	}

	return t, true
}

func (p *Parser) parseAttribute() (Attribute, bool) {
	var att Attribute

	// Attribute name
	if name, ok := p.expect(token.IDENT); ok {
		att.Name = name.Lit(p.l.fset)
	} else {
		return p.err(att, name.Pos, "expected attribute name")
	}

	// =
	if eq, ok := p.expect(Eq); !ok {
		return p.err(att, eq.Pos, "expected '=' for attribute")
	}

	// expr (either string or Go expression)
	exprStart := p.peek()
	switch exprStart.Kind {
	case token.STRING:
		p.next()
		att.Value = &ASTNode{
			Kind: ASTGoSource,
			Pos:  exprStart.Pos,
			Len:  exprStart.Len,
		}
	case GoExprStart:
		if expr, ok := p.parseGoExpression( /*allowControlFlow=*/ false); ok {
			att.Value = expr
		} else {
			return att, false
		}
	default:
		return p.err(att, exprStart.Pos, "expected attribute value")
	}

	return att, true
}

func (p *Parser) parseTagContents(opening *ASTNode) ([]*ASTNode, bool) {
	var res []*ASTNode
contents:
	for {
		tok := p.peek()
		switch tok.Kind {
		case Text:
			p.next()
			res = append(res, &ASTNode{
				Kind: ASTText,
				Pos:  tok.Pos,
				Len:  tok.Len,
			})
		case GoExprStart:
			expr, ok := p.parseGoExpression( /*allowControlFlow=*/ true)
			if !ok {
				return res, false
			}
			if expr.Kind == ASTEnd {
				if opening.Kind != ASTFor && opening.Kind != ASTIf {
					return p.err(res, tok.Pos, "unexpected {{ end }}")
				}
				break contents
			} else {
				res = append(res, expr)
			}
		case TagStart:
			if tag, ok := p.parseTag(); ok {
				res = append(res, tag)
			} else {
				return res, false
			}
		case ClosingTagStart:
			p.next()
			// TODO(ben): Fragments
			if opening.Kind != ASTTag {
				return p.err(res, tok.Pos, "expected \"{{ end }}\", not a closing tag")
			}
			if name, ok := p.expect(token.IDENT); ok {
				if name.Lit(p.l.fset) != opening.TagName {
					// TODO(ben): Swanky add-on error info showing the opening tag
					// (probably just a "note"-style error appended as well)
					return p.err(res, name.Pos, "incorrect closing tag name (expected %s)", opening.TagName)
				}
			} else {
				return p.err(res, name.Pos, "expected name for closing tag")
			}
			if tok, ok := p.expect(TagEndUnclosed); !ok {
				return p.err(res, tok.Pos, "expected '>' for closing tag")
			}
			break contents
		default:
			return p.err(res, tok.Pos, "unexpected token in tag")
		}
	}
	return res, true
}

func (p *Parser) parseGoExpression(allowControlFlow bool) (*ASTNode, bool) {
	n := &ASTNode{Kind: ASTExpr}
	if start, ok := p.expect(GoExprStart); ok {
		n.Pos = start.Pos
	} else {
		return p.err(n, start.Pos, "expected '{{' to start Go expression")
	}

	// NOTE(ben): Parse first token, telling us if it's control flow.
	firstTok := p.peek()
	isControlFlow := firstTok.Kind == token.FOR || firstTok.Kind == token.IF ||
		(firstTok.Kind == token.IDENT && firstTok.Lit(p.l.fset) == "end")
	if isControlFlow {
		if !allowControlFlow {
			return p.err(n, firstTok.Pos, "control flow expressions are not allowed here")
		}
		switch firstTok.Lit(p.l.fset) {
		case "for":
			n.Kind = ASTFor
		case "if":
			n.Kind = ASTIf
		case "end":
			n.Kind = ASTEnd
		default:
			panic("exhaustive")
		}

		// NOTE(ben): For control flow, consume the initial token so the expr we
		// parse is only the condition.
		p.next()
	}

	// NOTE(ben): Early-out for {{ end }} without parsing an expression
	if n.Kind == ASTEnd {
		if end, ok := p.expect(GoExprEnd); ok {
			n.Len = int(end.End() - n.Pos)
			return n, true
		} else {
			return p.err(n, end.Pos, "expected '}}' to close \"{{ end }}\"")
		}
	}

	expr, ok := p.parseIngotList(GoExprEnd)
	if !ok {
		return expr, false
	}
	exprEnd, ok := p.expect(GoExprEnd)
	utils.Assert(ok)
	n.Len = int(exprEnd.End() - n.Pos)

	if isControlFlow {
		n.Condition = expr

		// NOTE(ben): Parse the control flow expression's body
		if contents, ok := p.parseTagContents(n); ok {
			n.Children = contents
			n.Len = int(p.pos - n.Pos)
		} else {
			return n, false
		}
	} else {
		n.Children = expr.Children
	}

	return n, true
}

func tokenIsGo(tok token.Token) bool {
	return tok < ingotTokenStart
}

// ============================================================================
// TRANSPILING TO GO

func transpileFile(fset *FileSet, fileNode *ASTNode) ([]byte, error) {
	var buf bytes.Buffer
	err := transpileNode(fset, fileNode, &buf)
	if err != nil {
		return nil, err
	}
	unformatted := buf.Bytes()
	fmt.Printf("%s\n", string(unformatted))
	formatted, err := format.Source(unformatted)
	if err != nil {
		return nil, err
	}
	return formatted, nil
}

func transpileNode(fset *FileSet, n *ASTNode, w io.Writer) error {
	switch n.Kind {
	case ASTList:
		for _, child := range n.Children {
			if err := transpileNode(fset, child, w); err != nil {
				return err
			}
		}
	case ASTGoSource:
		if _, err := w.Write([]byte(n.Lit(fset))); err != nil {
			return err
		}
	case ASTTag:
		w.Write([]byte("&ingot.Elem{\n"))
		w.Write([]byte("    Name: \"" + n.TagName + "\",\n"))
		w.Write([]byte("    Attributes: nil,\n")) // TODO(ben): attributes!
		w.Write([]byte("    Children: ingot.Flatten(\n"))
		for _, child := range n.Children {
			if err := transpileNode(fset, child, w); err != nil {
				return err
			}
			w.Write([]byte(",\n"))
		}
		w.Write([]byte("    ),\n"))
		w.Write([]byte("}")) // no newline
	case ASTText:
		w.Write([]byte("ingot.Text(`"))
		w.Write([]byte(n.Lit(fset))) // TODO(ben): Escape backticks (only?)
		w.Write([]byte("`)"))        // no newline
	case ASTExpr:
		w.Write([]byte("ingot.RenderExpression("))
		for _, child := range n.Children {
			if err := transpileNode(fset, child, w); err != nil {
				return err
			}
		}
		w.Write([]byte(")"))
	case ASTFor:
		w.Write([]byte("(func() ingot.Nodes {\n"))
		w.Write([]byte("    var __ingot_loopresult []ingot.NodeOrNodes\n"))
		w.Write([]byte("    for "))
		// TODO(ben): What to do about newlines in these conditions? Strip all the whitespace out of everything? Not sure that will actually work overall.
		if err := transpileNode(fset, n.Condition, w); err != nil {
			return err
		}
		w.Write([]byte(" {\n"))
		w.Write([]byte("        __ingot_loopresult = append(__ingot_loopresult, []ingot.NodeOrNodes{\n"))
		for _, child := range n.Children {
			if err := transpileNode(fset, child, w); err != nil {
				return err
			}
			w.Write([]byte(",\n"))
		}
		w.Write([]byte("        }...)\n"))
		w.Write([]byte("    }\n"))
		w.Write([]byte("    return ingot.Flatten(__ingot_loopresult...)"))
		w.Write([]byte("})()")) // no newline
	case ASTIf:
		w.Write([]byte("(func() ingot.Nodes {"))
		w.Write([]byte("    if "))
		// TODO(ben): Ditto newline questions
		if err := transpileNode(fset, n.Condition, w); err != nil {
			return err
		}
		w.Write([]byte(" {\n"))
		w.Write([]byte("        return ingot.Flatten(\n"))
		for _, child := range n.Children {
			if err := transpileNode(fset, child, w); err != nil {
				return err
			}
			w.Write([]byte(",\n"))
		}
		w.Write([]byte("        )\n"))
		w.Write([]byte("    }\n"))
		w.Write([]byte("    return nil\n"))
		w.Write([]byte("})()")) // no newline
	default:
		panic(fmt.Errorf("unknown node kind %v", n.Kind))
	}
	return nil
}
