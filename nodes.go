package pongo2

// The root document
type nodeDocument struct {
	Nodes []INode
}

func (doc *nodeDocument) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	writer = ctx.limitWriter(writer)
	// The nodes are counted up front, to keep this loop cheap.
	if err := ctx.countSteps(len(doc.Nodes)); err != nil {
		return err
	}
	for _, n := range doc.Nodes {
		err := n.Execute(ctx, writer)
		if err != nil {
			return err
		}
	}
	return nil
}
