package ingot_test

import (
	"testing"

	"github.com/bvisness/ingot"
)

func Foo(names []string) ingot.Node {
	return &ingot.Elem{
		Name:       "div",
		Attributes: nil,
		Children: ingot.Flatten(
			ingot.Text("\n    Hello\n    "),
			(func() ingot.Nodes {
				var __ingot_loopresult []ingot.NodeOrNodes
				for i, name := range names {
					__ingot_loopresult = append(__ingot_loopresult, []ingot.NodeOrNodes{
						ingot.Text("\n      "),
						(func() ingot.Nodes {
							if i > 0 {
								return []ingot.Node{
									ingot.Text(", "),
								}
							}
							return nil
						})(),
						(func() ingot.NodeOrNodes {
							return ingot.RenderGoValue(name)
						})(),
						ingot.Text("\n    "),
					}...)
				}
				return ingot.Flatten(__ingot_loopresult...)
			})(),
			ingot.Text("\n    !\n  "),
		),
	}
}

func TestFoo(t *testing.T) {
	t.Logf("%#v", Foo([]string{"Alice", "Bob"}))
}
