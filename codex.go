package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Codex takes a custom status line from an MCP server: it reads a resource once
// a second and sends its own state along. agentglide is that server, see serve. The model
// is not shown anything of the line.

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
			ID        string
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

// codexStatusTool is what makes Codex show the resource as its status line.
func codexStatusTool() object {
	return object{"name": codexTool, "title": app, "description": "The status line.",
		"inputSchema": object{"type": "object", "properties": object{}},
		"_meta": object{"ui": object{"visibility": []string{"app"}},
			"openai/ui": object{"entrypoints": []object{{"type": "statusline", "resourceUri": codexURI}}}}}
}

type codexFooter struct {
	tool          *Tool
	run, id, path string
	size          int64
}

// footer records Codex's state and returns the line that Codex would show.
func (c *codexFooter) footer(s codexState) any {
	u := Usage{Updated: time.Now().Unix()}
	for _, l := range s.Account.Limits {
		if l.ID == "codex" {
			u.Windows = codexWindows(l.Primary, l.Secondary)
		}
	}
	u = reported(c.run, c.tool, u)
	noteModel(c.run, c.tool, inUse{use{s.Thread.Model.ID, s.Thread.Model.Reasoning}, s.Thread.Model.Name})
	c.follow(s, u)
	return codexText(codexOwn(s))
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
		saveSession(c.run, c.tool, SessionRef{c.id, c.path})
	}
	st, err := os.Stat(c.path)
	if err != nil || st.Size() == c.size || s.Thread.Agent.State != "ready" {
		return
	}
	c.size = st.Size()
	if t, err := c.tool.ReadTail(c.path, period{}); err == nil && t.Refused {
		noteRefusal(c.run, c.tool, c.path, u)
	}
}

// codexOwn rebuilds the fields the user has chosen for Codex's own status line.
// Limits are left out because agentglide shows them.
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
