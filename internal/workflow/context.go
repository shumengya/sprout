package workflow

type ContextPart struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
}

// Parts 按 contextParts 的固定顺序提供全部类别；Tools 只列最大的几个工具定义。
type ContextReport struct {
	Model       string        `json:"model"`
	Parts       []ContextPart `json:"parts"`
	Tools       []ContextPart `json:"tools"`
	ToolCount   int           `json:"toolCount"`
	Messages    int           `json:"messages"`
	Estimated   int           `json:"estimated"`
	Current     int           `json:"current"`
	Window      int           `json:"window"`
	Budget      int           `json:"budget"`
	ModelWindow int           `json:"modelWindow"`
	Limit       int           `json:"limit"`
}
