package ingot2go

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io"
	"reflect"
	"slices"

	"github.com/bvisness/ingot/utils"
)

func ParseFile(filename string, src []byte, out io.Writer) {
	var l ingotLexer

	// NOTE(ben): It's very stupid, but we have to give the lexer its own copy of
	// the source because it will actually overwrite the source with whitespace
	// as part of babysitting the standard Go lexer.
	l.src = slices.Clone(src)
	l.fset = token.NewFileSet()
	l.file = l.fset.AddFile(filename, l.fset.Base(), len(src))
	l.file.SetLinesForContent(src)

	l.goScanner.Init(l.file, src, l.scanErrorHandler, scanner.ScanComments)

	p := ingotParser{
		l: &l,
	}
	parsed, ok := p.parseGoFile()
	fmt.Printf("%#v\n", parsed)
	if !ok {
		// TODO(ben): Better error handling (but I don't yet know what I want this
		// function's own API to be)
		panic("failed to parse")
	}

	// for {
	// 	tok := l.Lex()
	// 	if tok.Type == token.EOF {
	// 		break
	// 	}
	// 	fmt.Printf("%s\t%s\t%q\n", l.fset.Position(tok.Pos), tok.Type, tok.Lit)
	// 	if !tok.Valid() {
	// 		break
	// 	}
	// }
}

// ============================================================================
// LEXER

const ingotTokenStart = 1000

const (
	TagContents token.Token = iota + ingotTokenStart

	TagStart        // <
	ClosingTagStart // </
	TagEndUnclosed  // >
	TagEndClosed    // />

	Ident       // e.g. div, my-element, FooBar123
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

type ingotLexer struct {
	src  []byte
	fset *token.FileSet
	file *token.File

	state       ingotLexerState
	outerStates []ingotLexerState

	// Position in the file. Kept in sync with the Go scanner since it has its
	// own cursor. Modifying this is not recommended :)
	Cur int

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
	Type token.Token
	// The token's position as a [token.Pos] (for error messages or whatever).
	Pos token.Pos
	// The token's offset in its source file.
	Offset int
	// The characters making up the token.
	Lit string
}

func (t ingotToken) Valid() bool {
	return t.Type != token.ILLEGAL
}

// NOTE(ben): The final "literal" return value is normalized somewhat to always
// return the characters recognized as the token, even for normal Go operators.
func (l *ingotLexer) Lex() ingotToken {
	switch l.state {
	case ilStateGo:
		// NOTE(ben): Lex a Go token
		pos, tok, _ := l.goScanner.Scan()
		// NOTE(ben): Sync general cursor with the Go scanner.
		l.Cur = scannerOffset(&l.goScanner)

		if tokenCanPrecedeTag(l.prevGoTok) && tok == token.LSS {
			// NOTE(ben): Saw '<' in a place where tags can go; switch to Ingot and
			// re-lex the '<' as a tag start
			l.pushOuterState()
			l.state = ilStateTag
			l.Cur = l.posToOffset(pos)
			return l.Lex()
		}
		if tok == token.RBRACE && l.remaining() > 0 && l.src[l.Cur] == '}' {
			// NOTE(ben): Crude way of detecting '}}', which switches back to Ingot
			l.state = l.popOuterState()
			l.Cur = l.posToOffset(pos + 2)
			return l.newToken(pos, GoExprEnd, "}}")
		}
		l.prevGoTok = tok
		return l.newToken(pos, tok, string(l.src[l.posToOffset(pos):l.Cur]))
	case ilStateTag:
		// NOTE(ben): Advance past whitespace, maybe EOF
		for l.remaining() > 0 && isspace(l.src[l.Cur]) {
			l.Cur++
		}
		if l.remaining() == 0 {
			return l.eof()
		}

		if tok := l.lexOperator(); tok.Valid() {
			switch tok.Type {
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
		lit := string(l.src[l.Cur])
		l.Cur++
		return l.newToken(pos, token.ILLEGAL, lit)
	case ilStateTagContents:
		start := l.Cur
		for l.remaining() > 0 && l.src[l.Cur] != '<' && !l.peekLit("{{") {
			l.Cur++
		}

		if start < l.Cur {
			return l.newToken(l.posAt(start), TagContents, string(l.src[start:l.Cur]))
		} else if l.remaining() == 0 {
			return l.eof()
		} else {
			// NOTE(ben): Some operator
			tok := l.lexOperator()
			utils.Assert(tok.Valid())
			switch tok.Type {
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
				panic(fmt.Sprintf("unexpected operator %s", tok.Lit))
			}
			return tok
		}
	case ilStateClosingTag:
		// NOTE(ben): Advance past whitespace, maybe EOF
		for l.remaining() > 0 && isspace(l.src[l.Cur]) {
			l.Cur++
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
				l.Cur += len(op.lit)
				if l.state == ilStateGo {
					// NOTE(ben): Reset Go scanner
					l.blankOutIngotCodeAndResetScanner()
					l.src[l.Cur-1] = '_'                  // NOTE(ben): Reset semicolon insertion
					_, goTok, goLit := l.goScanner.Scan() // NOTE(ben): Consume the underscore
					l.prevGoTok = token.ILLEGAL
					utils.Assert(goTok == token.IDENT && goLit == "_")
				}
				return l.newToken(pos, op.tok, op.lit)
			}
		}
		if tok := l.lexOperator(); tok.Valid() {
			if tok.Type == TagEndClosed || tok.Type == TagEndUnclosed {
				// NOTE(ben): Tag closed; back to previous state
				l.state = l.popOuterState()
			}
			if l.state == ilStateGo {
				// NOTE(ben): Reset Go scanner
				l.blankOutIngotCodeAndResetScanner()
				l.src[l.Cur-1] = '_'                  // NOTE(ben): Reset semicolon insertion
				_, goTok, goLit := l.goScanner.Scan() // NOTE(ben): Consume the underscore
				utils.Assert(goTok == token.IDENT && goLit == "_")
			}
			return tok
		}
		if tok := l.lexIdent(); tok.Valid() {
			return tok
		}

		start := l.Cur
		l.Cur++
		return l.illegal(start)
	default:
		panic(fmt.Sprintf("unexpected state %v", l.state))
	}
}

func (l *ingotLexer) peekLit(lit string) bool {
	if l.remaining() < len(lit) {
		return false
	}
	return string(l.src[l.Cur:l.Cur+len(lit)]) == lit
}

func (l *ingotLexer) lexOperator() ingotToken {
	start := l.Cur
	for _, op := range operators {
		if l.peekLit(op.lit) {
			pos := l.pos()
			l.Cur += len(op.lit)
			return l.newToken(pos, op.tok, op.lit)
		}
	}
	return l.illegal(start)
}

func (l *ingotLexer) lexIdent() ingotToken {
	utils.Assert(l.remaining() > 0)
	start := l.Cur
	if isalpha(l.src[l.Cur]) {
		l.Cur++
		for l.remaining() > 0 && (isalpha(l.src[l.Cur]) || isdigit(l.src[l.Cur])) {
			l.Cur++
		}
		return l.newToken(l.posAt(start), token.IDENT, string(l.src[start:l.Cur]))
	}
	return l.illegal(start)
}

func (l *ingotLexer) lexString() ingotToken {
	utils.Assert(l.remaining() > 0)
	start := l.Cur
	if l.src[l.Cur] == '"' {
		l.Cur++
		escapeNext := false
		for ; ; l.Cur++ {
			if l.remaining() == 0 {
				return l.illegal(start)
			}
			if escapeNext {
				escapeNext = false
				continue
			}

			switch l.src[l.Cur] {
			case '"':
				l.Cur++
				return l.newToken(l.posAt(start), token.STRING, string(l.src[start:l.Cur]))
			case '\\':
				escapeNext = true
			}
		}
	}
	return l.illegal(start)
}

func (l *ingotLexer) pushOuterState() {
	l.outerStates = append(l.outerStates, l.state)
}

func (l *ingotLexer) popOuterState() ingotLexerState {
	res := l.outerStates[len(l.outerStates)-1]
	l.outerStates = l.outerStates[:len(l.outerStates)-1]
	return res
}

func (l *ingotLexer) pos() token.Pos {
	return l.posAt(l.Cur)
}

func (l *ingotLexer) posAt(offset int) token.Pos {
	return token.Pos(l.file.Base() + offset)
}

func (l *ingotLexer) posToOffset(pos token.Pos) int {
	return int(pos) - l.file.Base()
}

func (l *ingotLexer) remaining() int {
	utils.Assert(l.Cur <= len(l.src))
	return len(l.src) - l.Cur
}

func (l *ingotLexer) blankOutIngotCodeAndResetScanner() {
	for i := l.blankedCur; i < l.Cur; i++ {
		l.src[i] = ' '
	}
	l.blankedCur = l.Cur
	l.goScanner.Init(l.file, l.src, l.scanErrorHandler, scanner.ScanComments)
	l.prevGoTok = token.ILLEGAL
}

func (l *ingotLexer) newToken(pos token.Pos, tok token.Token, lit string) ingotToken {
	return ingotToken{
		Type:   tok,
		Pos:    pos,
		Offset: l.posToOffset(pos),
		Lit:    lit,
	}
}

func (l *ingotLexer) eof() ingotToken {
	return l.newToken(l.posAt(len(l.src)), token.EOF, "")
}

func (l *ingotLexer) illegal(at int) ingotToken {
	return l.newToken(l.posAt(at), token.ILLEGAL, string(l.src[at:]))
}

func (l *ingotLexer) scanErrorHandler(pos token.Position, msg string) {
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

type ingotParser struct {
	l      *ingotLexer
	errors []error // TODO(ben): Better error type
}

func (p *ingotParser) parseGoFile() (ASTNode, bool) {
	// Runs of Go tokens with Ingot expressions here and there
	f := ASTNode{Type: ASTFile}
	goStart := 0
	for {
		tok := p.l.Lex()
		if !tok.Valid() {
			p.errors = append(p.errors, fmt.Errorf("invalid token: %v", tok))
			return f, false
		}
		if tok.Type == token.EOF {
			break
		}

		if !tokenIsGo(tok.Type) {
			f.Children = append(f.Children, ASTNode{
				Type:   ASTGoSource,
				Offset: goStart,
				Length: tok.Offset - goStart,
			})
			tag, ok := p.parseTag()
			if !ok {
				return f, false
			}
			f.Children = append(f.Children, tag)
			goStart = p.l.Cur
		}
	}
	f.Length = p.l.Cur
	return f, true
}

func (p *ingotParser) parseTag() (ASTNode, bool) {
	return ASTNode{}, false
}

func tokenIsGo(tok token.Token) bool {
	return tok < ingotTokenStart
}

// ============================================================================
// TRANSPILING TO GO
