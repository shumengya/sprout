package rpc

import "encoding/json"

type Settings struct {
	MCP          []ServerSetting `json:"mcp"`
	Skills       []SkillSetting  `json:"skills"`
	Hooks        []HookSetting   `json:"hooks"`
	Instructions []Instruction   `json:"instructions"`
}

type ServerSetting struct {
	Name      string        `json:"name"`
	Scope     string        `json:"scope"`
	Transport string        `json:"transport"`
	Enabled   bool          `json:"enabled"`
	Status    string        `json:"status"`
	Version   string        `json:"version"`
	Tools     []ToolSetting `json:"tools"`
}

type ToolSetting struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type SkillSetting struct {
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Broken      string `json:"broken"`
}

type HookSetting struct {
	Event      string `json:"event"`
	Name       string `json:"name"`
	Scope      string `json:"scope"`
	Dir        string `json:"dir"`
	Matcher    string `json:"matcher"`
	Async      bool   `json:"async"`
	Sequential bool   `json:"sequential"`
	TimeoutMS  int64  `json:"timeoutMs"`
}

type Instruction struct {
	Scope string `json:"scope"`
	Path  string `json:"path"`
	Text  string `json:"text"`
}

func (s *Server) setEnabled(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Kind    string `json:"kind"`
		Name    string `json:"name"`
		Tool    string `json:"tool"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if p.Name == "" || p.Enabled == nil || (p.Kind != "mcp" && p.Kind != "skill") || (p.Tool != "" && p.Kind != "mcp") {
		return nil, nil, errorf(CodeInvalidParams, "需要 kind（mcp 或 skill）、name 和 enabled，只有 MCP 支持 tool")
	}
	if s.busy() {
		return nil, nil, errBusy()
	}
	notice, err := s.b.SetEnabled(p.Kind, p.Name, p.Tool, *p.Enabled)
	if err != nil {
		return nil, nil, errorf(CodeSettings, "%v", err)
	}
	return map[string]string{"notice": notice}, nil, nil
}
