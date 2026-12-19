package rpc

import "encoding/json"

type PluginSetting struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Version     string   `json:"version"`
	Scope       string   `json:"scope"`
	Enabled     bool     `json:"enabled"`
	Error       string   `json:"error"`
	Hooks       int      `json:"hooks"`
	Servers     []string `json:"servers"`
	Skills      []string `json:"skills"`
	Prompts     []string `json:"prompts"`
	Agents      []string `json:"agents"`
}

type RuntimeTool struct {
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
	Enabled bool   `json:"enabled"`
	Active  bool   `json:"active"`
}

type Settings struct {
	Tools        []RuntimeTool   `json:"tools"`
	Plugins      []PluginSetting `json:"plugins"`
	MCP          []ServerSetting `json:"mcp"`
	Skills       []SkillSetting  `json:"skills"`
	Hooks        []HookSetting   `json:"hooks"`
	Instructions []Instruction   `json:"instructions"`
}

type ServerSetting struct {
	Name        string        `json:"name"`
	Scope       string        `json:"scope"`
	PluginScope string        `json:"pluginScope,omitempty"`
	Transport   string        `json:"transport"`
	Enabled     bool          `json:"enabled"`
	Status      string        `json:"status"`
	Version     string        `json:"version"`
	Tools       []ToolSetting `json:"tools"`
}

type ToolSetting struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type SkillSetting struct {
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	PluginScope string `json:"pluginScope,omitempty"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Broken      string `json:"broken"`
}

type HookSetting struct {
	Event       string `json:"event"`
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	PluginScope string `json:"pluginScope,omitempty"`
	Dir         string `json:"dir"`
	Matcher     string `json:"matcher"`
	Async       bool   `json:"async"`
	Sequential  bool   `json:"sequential"`
	TimeoutMS   int64  `json:"timeoutMs"`
}

type Instruction struct {
	Scope    string `json:"scope"`
	Path     string `json:"path"`
	Text     string `json:"text"`
	ReadOnly string `json:"readOnly,omitempty"`
}

func (s *Server) saveInstruction(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Path   string  `json:"path"`
		Before *string `json:"before"`
		Text   *string `json:"text"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if p.Path == "" || p.Before == nil || p.Text == nil {
		return nil, nil, errorf(CodeInvalidParams, "需要 path、before 和 text")
	}
	if s.busy() {
		return nil, nil, errBusy()
	}
	if err := s.b.SaveInstruction(p.Path, *p.Before, *p.Text); err != nil {
		return nil, nil, errorf(CodeSettings, "%v", err)
	}
	return struct{}{}, nil, nil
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
	if p.Name == "" || p.Enabled == nil || (p.Kind != "mcp" && p.Kind != "skill" && p.Kind != "plugin" && p.Kind != "tool") || (p.Tool != "" && p.Kind != "mcp") {
		return nil, nil, errorf(CodeInvalidParams, "需要 kind（mcp、skill、plugin 或 tool）、name 和 enabled，只有 MCP 支持 tool")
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

func (s *Server) reloadSettings(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Kind string `json:"kind"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if p.Kind != "skills" && p.Kind != "mcp" && p.Kind != "plugins" {
		return nil, nil, errorf(CodeInvalidParams, "请选择 skills、mcp 或 plugins")
	}
	if s.busy() {
		return nil, nil, errBusy()
	}
	notice, err := s.b.ReloadSettings(p.Kind)
	if err != nil {
		return nil, nil, errorf(CodeSettings, "%v", err)
	}
	return map[string]string{"notice": notice}, nil, nil
}

func (s *Server) contextSettings(method string, params json.RawMessage) (any, func(), *Error) {
	if s.Contexts == nil || !s.b.Info().Available {
		return nil, nil, errorf(CodeUnavailable, "当前没有可用的 agent")
	}
	if method == "context/get" {
		if s.busy() {
			return nil, nil, errBusy()
		}
		return s.Contexts.Usage(), nil, nil
	}
	var p struct {
		Limit string `json:"limit"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	note, err := s.Contexts.Set(p.Limit)
	if err != nil {
		return nil, nil, errorf(CodeInvalidParams, "%v", err)
	}
	return map[string]string{"notice": note}, nil, nil
}
