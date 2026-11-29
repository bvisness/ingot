package ingot2go

import "strings"

type ASTNodeKind int

const (
	ASTInvalid  ASTNodeKind = iota
	ASTList                 // Just multiple nodes, glom their children together. Used for files and Go expressions with Ingot in them.
	ASTGoSource             // Go source code, emit as-is.
	ASTTag                  // Ingot tag, to be transpiled.
	ASTText                 // Ingot text contents.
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
	Kind           ASTNodeKind
	Offset, Length int

	Children []*ASTNode

	TagName       string
	TagAttributes []Attribute

	Condition *ASTNode // For `if` and `for`
}

type Attribute struct {
	Name  string
	Value *ASTNode
}

func (n *ASTNode) Dump() string {
	var b strings.Builder
	n.dumpImpl(&b, 0)
	return b.String()
}

func (n *ASTNode) dumpImpl(b *strings.Builder, indent int) {
	for i := 0; i < indent; i++ {
		b.WriteString("  ")
	}
	b.WriteString(n.Kind.String())
	b.WriteString("(")
	if n.TagName != "" {
		b.WriteString("TagName=")
		b.WriteString(n.TagName)
	}
	b.WriteString(")")
	b.WriteString("\n")
	for _, child := range n.Children {
		child.dumpImpl(b, indent+1)
	}
}
