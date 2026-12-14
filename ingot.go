package ingot

import "fmt"

//
// This file is the runtime part of ingot. See the ingot2go package for the
// transpiler.
//

type Node interface {
	NodeKind() string
}

type Nodes []Node

type NodeOrNodes interface {
	Nodes() Nodes
}

func (n Nodes) Nodes() Nodes {
	return n
}

type Text string

func (t Text) NodeKind() string {
	return "Text"
}

func (t Text) Nodes() Nodes {
	return Nodes{t}
}

type Elem struct {
	Name       string
	Attributes []string // TODO(ben): not string
	Children   Nodes
}

func (e *Elem) NodeKind() string {
	return "Elem"
}

func (e *Elem) Nodes() Nodes {
	return Nodes{e}
}

// Produces a flat array of nodes by concatenating all the given items
// together, whether they themselves are single or multiple.
func Flatten(nodeses ...NodeOrNodes) Nodes {
	var res Nodes
	for _, nodes := range nodeses {
		for _, node := range nodes.Nodes() {
			res = append(res, node)
		}
	}
	return res
}

func RenderExpression(v any) Nodes {
	// NOTE(ben): Can't just return Node, because the bare Node interface can't
	// itself have a Nodes method...whatever, man.
	if asNode, ok := v.(Node); ok {
		return Nodes{asNode}
	}
	return Nodes{Text(fmt.Sprintf("%v", v))}
}
