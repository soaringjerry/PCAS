// Package mcp implements the stateless PCAS subset of MCP.
package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	write       bool
}

func describe(name, description, required, optional string, write bool) tool {
	props := map[string]any{}
	for _, p := range strings.Fields(required + " " + optional) {
		typ := "string"
		switch p {
		case "limit", "baseVersion", "stepIndex":
			typ = "integer"
		case "done":
			typ = "boolean"
		}
		props[p] = map[string]string{"type": typ}
	}
	return tool{name, description, map[string]any{"type": "object", "properties": props, "required": strings.Fields(required), "additionalProperties": false}, write}
}

var catalog = []tool{
	describe("recall_memories", "Recall matching memories by relevance.", "query", "projectId limit", false),
	describe("search_memories", "Search memory text by kind and project.", "query", "kind projectId limit", false),
	describe("list_projects", "List visible projects.", "", "", false),
	describe("get_project_context", "Read a project, its handover and open tasks.", "projectId", "", false),
	describe("list_tasks", "List tasks filtered by status or project.", "", "projectId status limit", false),
	describe("create_task", "Create a task or idea. Use RFC3339 for due.", "title", "projectId due notes kind", true),
	describe("update_task_status", "Set todo, doing, waiting, done or cancelled.", "taskId status", "baseVersion", true),
	describe("toggle_checklist_item", "Set a step by ID or zero-based index.", "taskId done", "stepId stepIndex", true),
	describe("append_task_note", "Append a note to a task.", "taskId note", "baseVersion", true),
	describe("save_memory", "Save a fact, preference, decision, intention or plan. Drawer cannot lower sensitivity.", "text", "kind projectId drawer", true),
}

func (s Server) Handle(ctx context.Context, key Key, raw []byte) *Response {
	var r Request
	out := &Response{JSONRPC: "2.0"}
	fail := func(code int, msg string) *Response { out.Error = &RPCError{code, msg}; return out }
	if !json.Valid(raw) {
		return fail(-32700, "Parse error")
	}
	if json.Unmarshal(raw, &r) != nil || r.JSONRPC != "2.0" || r.Method == "" {
		return fail(-32600, "Invalid Request")
	}
	if len(r.ID) == 0 {
		return nil
	}
	if !strings.ContainsRune(`"-0123456789`, rune(r.ID[0])) {
		return fail(-32600, "Invalid Request")
	}
	out.ID = r.ID
	switch r.Method {
	case "initialize":
		var p struct{ ProtocolVersion string }
		if json.Unmarshal(r.Params, &p) != nil {
			return fail(-32602, "Invalid params")
		}
		if p.ProtocolVersion != "2024-11-05" {
			p.ProtocolVersion = "2025-03-26"
		}
		out.Result = map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": struct{}{}}, "serverInfo": map[string]string{"name": "pcas", "version": "1.0"}}
	case "ping":
		out.Result = struct{}{}
	case "tools/list":
		tools := []tool{}
		for _, t := range catalog {
			if key.AllowWrite || !t.write {
				tools = append(tools, t)
			}
		}
		out.Result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string
			Arguments json.RawMessage
		}
		if json.Unmarshal(r.Params, &p) != nil {
			return fail(-32602, "Invalid params")
		}
		i := slices.IndexFunc(catalog, func(t tool) bool { return t.Name == p.Name })
		if i < 0 {
			return fail(-32602, "Unknown tool")
		}
		t := catalog[i]
		if t.write && !key.AllowWrite {
			return fail(-32602, "Write access denied")
		}
		var fields map[string]json.RawMessage
		var args Arguments
		if len(p.Arguments) > 0 && (json.Unmarshal(p.Arguments, &fields) != nil || fields == nil || json.Unmarshal(p.Arguments, &args) != nil) {
			return fail(-32602, "Invalid arguments")
		}
		for name, value := range fields {
			if _, ok := t.InputSchema["properties"].(map[string]any)[name]; !ok || string(value) == "null" {
				return fail(-32602, "Invalid arguments")
			}
		}
		for _, name := range t.InputSchema["required"].([]string) {
			if fields[name] == nil {
				return fail(-32602, "Missing argument")
			}
		}
		value, err := s.call(ctx, key, t, args)
		data, marshalErr := json.Marshal(value)
		if err != nil || marshalErr != nil {
			data = []byte("Request denied or invalid")
		}
		out.Result = map[string]any{"isError": err != nil || marshalErr != nil, "content": []map[string]string{{"type": "text", "text": string(data)}}}
	default:
		return fail(-32601, "Method not found")
	}
	return out
}
