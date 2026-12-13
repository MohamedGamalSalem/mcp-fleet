package relay

import (
	"fmt"
	"reflect"
	"strings"
)

// ToolDoc is one MCP tool. The README table is generated from Catalog,
// and registerTools uses the same names and descriptions.
type ToolDoc struct {
	Name        string
	Description string
	Input       reflect.Type
}

// Catalog is the MCP tool surface in documentation order.
func Catalog() []ToolDoc {
	return []ToolDoc{
		{Name: "list_machines", Description: "List machines this token may use, and whether each one is connected.", Input: reflect.TypeOf(struct{}{})},
		{Name: "run_command", Description: "Run a shell command on a machine. cwd must be inside the agent's allowed roots. The command itself is a shell string and is not sandboxed beyond that. Output is not stored on the relay.", Input: reflect.TypeOf(runIn{})},
		{Name: "read_file", Description: "Read a text file on a machine. offset is a 1-based line number. limit is a line count.", Input: reflect.TypeOf(readIn{})},
		{Name: "write_file", Description: "Write a text file on a machine, replacing the file. Path must sit inside an allowed root and must not match the denylist.", Input: reflect.TypeOf(writeIn{})},
		{Name: "edit_file", Description: "Replace one exact occurrence of old_string with new_string in a file on a machine. Fails if old_string is missing or appears more than once.", Input: reflect.TypeOf(editIn{})},
		{Name: "list_dir", Description: "List one directory on a machine.", Input: reflect.TypeOf(dirIn{})},
		{Name: "search_files", Description: "Search file contents under a directory. Uses ripgrep when it is on PATH, otherwise a Go walk. pattern is a regular expression, passed as an argument, not a shell string.", Input: reflect.TypeOf(searchIn{})},
		{Name: "git_status", Description: "Run git status --short --branch in a directory on a machine.", Input: reflect.TypeOf(gitPathIn{})},
		{Name: "git_diff", Description: "Run git diff in a directory on a machine. Set staged to diff the index.", Input: reflect.TypeOf(gitDiffIn{})},
		{Name: "transfer_file", Description: "Copy a file from one machine to another by streaming chunks through the relay. v0.1 supports mode=relay only. mode=p2p is reserved and rejected.", Input: reflect.TypeOf(transferIn{})},
		{Name: "start_job", Description: "Start a shell command on a machine and return immediately. The process keeps running after this chat disconnects. Logs stay on the machine; use job_logs to read them.", Input: reflect.TypeOf(jobStartIn{})},
		{Name: "job_status", Description: "Read status metadata for a job. The relay does not keep the job's output.", Input: reflect.TypeOf(jobIDIn{})},
		{Name: "job_logs", Description: "Read a page of a job's output from the machine. offset is a log sequence number; pass next_seq back to read the following page.", Input: reflect.TypeOf(jobLogsIn{})},
		{Name: "cancel_job", Description: "Stop a running job on the machine that owns it.", Input: reflect.TypeOf(jobIDIn{})},
		{Name: "start_session", Description: "Start an interactive terminal on a machine. The process keeps running after this chat disconnects. Output stays on the machine; use session_read to read it and session_write to send input.", Input: reflect.TypeOf(sessionStartIn{})},
		{Name: "session_write", Description: "Send input to an interactive terminal. data is written to the process as-is.", Input: reflect.TypeOf(sessionWriteIn{})},
		{Name: "session_read", Description: "Read terminal output from an absolute byte offset. Pass next_offset back to read what followed.", Input: reflect.TypeOf(sessionReadIn{})},
		{Name: "list_sessions", Description: "List interactive terminals on a machine. Omit machine to list every terminal this token may see.", Input: reflect.TypeOf(sessionListIn{})},
		{Name: "kill_session", Description: "Stop an interactive terminal.", Input: reflect.TypeOf(sessionIDIn{})},
		{Name: "browser", Description: "Drive a local browser on a machine inside its configured origin allow-list. Actions: goto, snapshot, screenshot, click, fill, press, back, reload, close. Disabled unless browser_origins is configured on the agent.", Input: reflect.TypeOf(browserIn{})},
		{Name: "computer_screenshot", Description: "Capture a screenshot of a machine's desktop. Off unless computer_use is enabled on the agent, and gated by the agent's approval switch.", Input: reflect.TypeOf(computerScreenshotIn{})},
		{Name: "computer_action", Description: "Send a mouse or keyboard event on a machine's desktop. Actions: click, double_click, right_click, move, drag, scroll, type, key. Off unless computer_use is enabled on the agent, and gated by the agent's approval switch.", Input: reflect.TypeOf(computerActionIn{})},
		{Name: "search_tools", Description: "Search the tools this client can call. query is matched against the name and description. Hidden tools are omitted. An alias is listed under the name the client calls.", Input: reflect.TypeOf(searchToolsIn{})},
	}
}

func catalogByName() map[string]ToolDoc {
	out := make(map[string]ToolDoc, len(Catalog()))
	for _, doc := range Catalog() {
		out[doc.Name] = doc
	}
	return out
}

const (
	// ToolsBegin marks the generated MCP tool table in README.md.
	ToolsBegin = "<!-- BEGIN GENERATED TOOLS -->"
	// ToolsEnd marks the end of that table.
	ToolsEnd = "<!-- END GENERATED TOOLS -->"
)

// ToolTable is the Markdown table inserted between ToolsBegin and ToolsEnd.
func ToolTable() string {
	var b strings.Builder
	b.WriteString("| Tool | Arguments | Description |\n")
	b.WriteString("| --- | --- | --- |\n")
	for _, doc := range Catalog() {
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", doc.Name, formatArgs(doc.Input), cell(doc.Description))
	}
	return b.String()
}

// ToolsSection is the generated README block, including its markers.
func ToolsSection() string {
	return ToolsBegin + "\n" + ToolTable() + ToolsEnd + "\n"
}

type argDoc struct {
	Name        string
	Type        string
	Required    bool
	Description string
}

func formatArgs(t reflect.Type) string {
	args := argsOf(t)
	if len(args) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(args))
	for _, a := range args {
		req := "optional"
		if a.Required {
			req = "required"
		}
		item := fmt.Sprintf("`%s` (%s, %s)", a.Name, a.Type, req)
		if a.Description != "" {
			item += " " + a.Description
		}
		parts = append(parts, cell(item))
	}
	return strings.Join(parts, "<br>")
}

func argsOf(t reflect.Type) []argDoc {
	if t == nil {
		return nil
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var out []argDoc
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, opt, _ := strings.Cut(tag, ",")
		required := !strings.Contains(opt, "omitempty") && !strings.Contains(opt, "omitzero")
		out = append(out, argDoc{
			Name:        name,
			Type:        jsonType(f.Type),
			Required:    required,
			Description: f.Tag.Get("jsonschema"),
		})
	}
	return out
}

func jsonType(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice, reflect.Array:
		return "array"
	case reflect.Map, reflect.Struct:
		return "object"
	default:
		return t.Kind().String()
	}
}

func cell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}
