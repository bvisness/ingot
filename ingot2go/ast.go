package ingot2go

import (
	"go/token"
	"strings"

	"github.com/bvisness/ingot/utils"
)

type ASTNodeKind int

const (
	ASTInvalid  ASTNodeKind = iota
	ASTList                 // Just a raw list of nodes to be emitted back to back with nothing between. Used for Go code with Ingot inside.
	ASTGoSource             // Go source code, emit as-is.
	ASTTag                  // Ingot tag, to be transpiled.
	ASTText                 // Ingot text contents.
	ASTExpr                 // A {{ }} expression in Ingot contents. Children are rendered like a list.
	ASTFor                  // Ingot for loop.
	ASTIf                   // Ingot if statement.
	ASTEnd                  // Ingot end statement, only used while constructing the AST.
)

func (k ASTNodeKind) String() string {
	switch k {
	case ASTInvalid:
		return "INVALID"
	case ASTList:
		return "List"
	case ASTGoSource:
		return "GoSource"
	case ASTTag:
		return "Tag"
	case ASTText:
		return "Text"
	case ASTExpr:
		return "Expr"
	case ASTFor:
		return "For"
	case ASTIf:
		return "If"
	case ASTEnd:
		return "End"
	default:
		return "?UNKNOWN?"
	}
}

type ASTNode struct {
	Kind ASTNodeKind
	Pos  token.Pos
	Len  int

	Children []*ASTNode

	TagName       string
	TagAttributes []Attribute

	Condition *ASTNode // For `if` and `for`
}

func (n *ASTNode) Offset(fset *FileSet) int {
	return fset.OffsetInFile(n.Pos)
}

func (n *ASTNode) EndOffset(fset *FileSet) int {
	return n.Offset(fset) + n.Len
}

func (n *ASTNode) Lit(fset *FileSet) string {
	off := fset.OffsetInFile(n.Pos)
	return string(fset.SourceForPos(n.Pos)[off : off+n.Len])
}

type Attribute struct {
	Name  string
	Value *ASTNode
}

func (n *ASTNode) Validate() {
	utils.Assert(n.Kind != ASTInvalid, "all nodes must have a kind")
	utils.Assert(n.Kind != ASTEnd, "end nodes must only be used during AST construction")
	utils.Assert(n.Len > 0, "empty nodes are not allowed")
	if n.Kind == ASTIf || n.Kind == ASTFor {
		utils.Assert(n.Condition, "ifs and fors must have conditions")
		n.Condition.Validate()
	}
	var lastNodeEnd token.Pos = -1
	for _, child := range n.Children {
		utils.Assert(child.Pos >= lastNodeEnd, "siblings must not overlap")
		child.Validate()
		lastNodeEnd = child.Pos + token.Pos(child.Len)
	}
}

func (n *ASTNode) Dump(fset *FileSet) string {
	var b strings.Builder
	n.dumpImpl(fset, &b, 0)
	return b.String()
}

func (n *ASTNode) dumpImpl(fset *FileSet, b *strings.Builder, indent int) {
	const maxPreviewLen = 20

	sanitize := func(s string) string {
		return strings.ReplaceAll(
			strings.ReplaceAll(
				strings.ReplaceAll(s, "\n", "\\n"),
				"\"", "\\\"",
			),
			"\t", "\\t",
		)
	}

	lit := n.Lit(fset)

	for i := 0; i < indent; i++ {
		b.WriteString("  ")
	}
	b.WriteString(n.Kind.String())
	b.WriteString("(")
	if n.TagName != "" {
		b.WriteString("TagName=")
		b.WriteString(n.TagName)
		b.WriteString(", ")
	}
	b.WriteString("\"")
	if len(lit) <= maxPreviewLen {
		b.WriteString(sanitize(lit))
	} else {
		b.WriteString(sanitize(lit[:maxPreviewLen/2]))
		b.WriteString("…")
		b.WriteString(sanitize(lit[len(lit)-maxPreviewLen/2:]))
	}
	b.WriteString("\"")
	b.WriteString(")")
	b.WriteString("\n")
	for _, child := range n.Children {
		child.dumpImpl(fset, b, indent+1)
	}
}
