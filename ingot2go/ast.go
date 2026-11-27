package ingot2go

type ASTNodeType int

const (
	ASTFile ASTNodeType = iota + 1
	ASTGoSource
)

type ASTNode struct {
	Type           ASTNodeType
	Offset, Length int
	Children       []ASTNode
}
