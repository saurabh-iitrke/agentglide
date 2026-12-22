package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Codex takes a custom status line from an MCP server: it reads a resource once
// a second and sends its own state along. modelbaton is that server. The model is
// not shown anything of it.

const codexTool, codexURI = "status", "ui://" + app + "/footer"

type codexState struct {
	Account struct {
		Limits []struct {
			ID        string       `json:"limit_id"`
			Primary   *codexWindow `json:"primary_limit"`
			Secondary *codexWindow `json:"secondary_limit"`
		} `json:"rate_limits"`
	} `json:"account"`
	Config struct {
		Items []string `json:"statusline_items"`
	} `json:"config"`
	Thread struct {
		ID, Name string
		Agent    struct{ State string }
		Model    struct {
			Name      string `json:"display_name"`
			Reasoning string `json:"reasoning_level"`
		}
		Workspace struct{ Cwd string }
		Usage     struct {
			Context struct {
				Used float64 `json:"used_percentage"`
			}
		}
	} `json:"thread"`
}

// runCodex answers Codex's requests until it closes the connection.
func runCodex(run string) {
	var c codexFooter
	c.run = run
	eachLine(os.Stdin, func(b []byte) {
		var q struct {
			ID     json.RawMessage
			Method string
			Params struct {
				URI  string
				Meta map[string]json.RawMessage `json:"_meta"`
			}
		}
		if json.Unmarshal(b, &q) != nil || q.ID == nil {
			return
		}
		answer := object{"jsonrpc": "2.0", "id": q.ID}
		switch q.Method {
		case "initialize":
			answer["result"] = object{"protocolVersion": "2025-06-18", "capabilities": object{"tools": object{}, "resources": object{}},
				"serverInfo": object{"name": app, "version": version}}
		case "ping":
			answer["result"] = object{}
		case "tools/list":
			answer["result"] = object{"tools": []object{{"name": codexTool, "title": app, "description": "The " + app + " status line.",
				"inputSchema": object{"type": "object", "properties": object{}},
				"_meta": object{"ui": object{"visibility": []string{"app"}},
					"openai/ui": object{"entrypoints": []object{{"type": "statusline", "resourceUri": codexURI}}}}}}}
		case "tools/call":
			answer["result"] = object{"content": []object{{"type": "text", "text": "This is only a status line."}}}
		case "resources/list":
			answer["result"] = object{"resources": []object{{"name": "footer", "uri": codexURI, "mimeType": "application/json"}}}
		case "resources/templates/list":
			answer["result"] = object{"resourceTemplates": []object{}}
		case "resources/read":
			var s codexState
			json.Unmarshal(q.Params.Meta["com.openai/codex-statusline-state"], &s)
			answer["result"] = object{"contents": []object{{"uri": codexURI, "mimeType": "application/json", "text": encode(c.footer(s))}}}
		default:
			answer["error"] = object{"code": -32601, "message": "Method not found"}
		}
		fmt.Println(encode(answer))
	})
}

type codexFooter struct {
	run, id, path string
	size          int64
}

// footer records Codex's state and returns two lines: what Codex would show,
// and modelbaton's own.
func (c *codexFooter) footer(s codexState) any {
	u := Usage{Updated: time.Now().Unix()}
	for _, l := range s.Account.Limits {
		if l.ID == "codex" {
			u.Windows = codexWindows(l.Primary, l.Secondary)
		}
	}
	u = reported(c.run, codex, u)
	c.follow(s, u)
	return object{"type": "col", "props": object{"gap": 0}, "children": []any{
		codexText(codexOwn(s)), codexText(statusLine(codex, c.run, u, runWidth(c.run)))}}
}

// follow notes the session once it has a file, and any refusal in it.
func (c *codexFooter) follow(s codexState, u Usage) {
	if s.Thread.ID == "" {
		return
	}
	if s.Thread.ID != c.id || c.path == "" {
		found, _ := filepath.Glob(filepath.Join(codexConfig(), "sessions", "*", "*", "*", "rollout-*"+s.Thread.ID+".jsonl"))
		if len(found) == 0 {
			return
		}
		c.id, c.path, c.size = s.Thread.ID, found[0], 0
		saveSession(c.run, codex, SessionRef{c.id, c.path})
	}
	st, err := os.Stat(c.path)
	if err != nil || st.Size() == c.size || s.Thread.Agent.State != "ready" {
		return
	}
	c.size = st.Size()
	if t, err := codex.ReadTail(c.path, period{}); err == nil && t.Refused {
		noteRefusal(c.run, codex, c.path, u)
	}
}

// codexOwn rebuilds the fields the user has chosen for Codex's own status line.
// Limits are left out because modelbaton shows them.
func codexOwn(s codexState) (out []span) {
	t := s.Thread
	add := func(style, text string) {
		if text == "" {
			return
		}
		if out != nil {
			out = append(out, span{faint, " · "})
		}
		out = append(out, span{style, text})
	}
	for _, item := range s.Config.Items {
		switch item {
		case "model":
			add("status-model", t.Model.Name)
		case "model-with-reasoning":
			add("status-model", strings.TrimSpace(t.Model.Name+" "+t.Model.Reasoning))
		case "current-dir":
			add("status-path", tilde(t.Workspace.Cwd))
		case "project-name":
			add("status-path", filepath.Base(t.Workspace.Cwd))
		case "thread-name", "thread-title":
			add("status-thread", clean(t.Name))
		case "context-remaining":
			add("status-usage", fmt.Sprintf("%.0f%% context left", 100-t.Usage.Context.Used))
		case "context-used":
			add("status-usage", fmt.Sprintf("%.0f%% context used", t.Usage.Context.Used))
		}
	}
	return out
}

// codexText turns styled text into Codex's own form for it.
func codexText(spans []span) object {
	parts := []any{}
	for _, s := range spans {
		s.text = strings.ReplaceAll(s.text, " ", "\u00a0") // Codex joins plain spaces
		props := object{}
		switch s.style {
		case "":
			parts = append(parts, s.text)
			continue
		case bold:
			props["weight"] = "bold"
		case faint:
			props["color"] = "status-metadata"
		case red:
			props["color"] = "red"
		case yellow:
			props["color"] = "yellow"
		case green:
			props["color"] = "green"
		default:
			props["color"] = s.style
			for _, t := range tools {
				if t.Colour == s.style {
					props["color"] = t.Hex
				}
			}
		}
		parts = append(parts, object{"type": "text", "props": props, "children": []any{s.text}})
	}
	return object{"type": "text", "props": object{"preserveWhitespace": true, "maxLines": 1}, "children": parts}
}
