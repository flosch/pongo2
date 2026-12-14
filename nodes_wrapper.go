package pongo2

type NodeWrapper struct {
	Endtag string
	nodes  []INode
}

func (wrapper *NodeWrapper) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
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
