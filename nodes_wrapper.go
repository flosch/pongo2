package pongo2

import "fmt"

// NodeWrapper holds the nodes between a tag and its end tag, as returned by Parser.WrapUntilTag.
type NodeWrapper struct {
	Endtag string // Endtag is the name of the end tag that closed the wrapped block.
	nodes  []INode
}

// Execute renders all wrapped nodes in order and stops at the first error.
func (wrapper *NodeWrapper) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	if !ctx.enterNested() {
		ctx.leaveNested()
		return ctx.Error(fmt.Sprintf("maximum render recursion depth reached (max is %v)", maxRenderDepth), nil)
	}
	defer ctx.leaveNested()

	writer = ctx.limitWriter(writer)
	// The nodes are counted up front, to keep this loop cheap.
	if err := ctx.countSteps(len(wrapper.nodes)); err != nil {
		return err
	}
	for _, n := range wrapper.nodes {
		err := n.Execute(ctx, writer)
		if err != nil {
			return err
		}
	}
	return nil
}
