package pongo2

type nodeHTML struct {
	token *Token
}

func (n *nodeHTML) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	_, err := writer.WriteString(n.token.Val)
	return err
}
