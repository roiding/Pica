package gateway

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// picaHubRawTools are ordinary Library MCP servers a Pica user can add:
// GitHub's, the reference filesystem server's, Linear's, and an image
// server. The image server is an external Library entry, not the old
// built-in image server Pica no longer runs.
func picaHubRawTools() []HubTool {
	var ts []HubTool
	add := func(server, tool, desc string) {
		d, _ := json.Marshal(desc)
		n, _ := json.Marshal(tool)
		ts = append(ts, HubTool{Server: server, Tool: tool, Spec: map[string]json.RawMessage{
			"name": n, "description": d, "inputSchema": json.RawMessage(`{"type":"object","properties":{}}`),
		}})
	}
	add("github", "create_issue", "Create a new issue in a GitHub repository.")
	add("github", "list_issues", "List issues in a GitHub repository. For pagination, use the 'endCursor' from the previous response's 'pageInfo' in the 'after' parameter.")
	add("github", "search_code", "Fast and precise code search across ALL GitHub repositories using GitHub's native search engine. Best for finding exact symbols, functions, classes, or specific code patterns.")
	add("github", "create_pull_request", "Create a new pull request in a GitHub repository.")
	add("github", "get_file_contents", "Get the contents of a file or directory from a GitHub repository")
	add("filesystem", "read_file", "Read the complete contents of a file from the file system. Handles various text encodings and provides detailed error messages if the file cannot be read. Use this tool when you need to examine the contents of a single file. Only works within allowed directories.")
	add("filesystem", "write_file", "Create a new file or completely overwrite an existing file with new content. Use with caution as it will overwrite existing files without warning. Handles text content with proper encoding. Only works within allowed directories.")
	add("filesystem", "list_directory", "Get a detailed listing of all files and directories in a specified path. Results clearly distinguish between files and directories with [FILE] and [DIR] prefixes. This tool is essential for understanding directory structure and finding specific files within a directory. Only works within allowed directories.")
	add("filesystem", "search_files", "Recursively search for files and directories matching a pattern. Searches through all subdirectories from the starting path. The search is case-insensitive and matches partial names. Returns full paths to all matching items. Great for finding files when you don't know their exact location. Only searches within allowed directories.")
	add("linear", "save_issue", "Create or update a Linear issue. If `id` is provided, updates the existing issue; otherwise creates a new one. When creating, `team` is required, and `title` is required unless `template` is set.")
	add("linear", "list_issues", "List issues in the user's Linear workspace, including active Triage Intelligence suggestions for issues in triage. For issues assigned to me, use \"me\" as the assignee.")
	add("linear", "search_documentation", "Search Linear's product documentation for feature and usage guidance. Returns up to five results with titles, URLs, and content snippets per page.")
	add("image-tools", "generate_image", "Generate an image from a text prompt, or edit/combine images given as reference_images. The image is saved as a file in the project and its path is returned.")
	return ts
}

func picaHubFixtureTools() []hubTool {
	return hubNamed(picaHubRawTools())
}

func picaHubCJKFixture() []hubTool {
	ts := picaHubRawTools()
	add := func(server, tool, desc string) {
		d, _ := json.Marshal(desc)
		n, _ := json.Marshal(tool)
		ts = append(ts, HubTool{Server: server, Tool: tool, Spec: map[string]json.RawMessage{
			"name": n, "description": d, "inputSchema": json.RawMessage(`{"type":"object","properties":{}}`),
		}})
	}
	add("puppeteer", "puppeteer_screenshot", "Take a screenshot of the current page or a specific element.")
	add("desktop", "snap", "截取当前屏幕或窗口的截图，保存为 PNG 文件。")
	add("feishu", "send_message", "发送飞书消息到群聊或个人。")
	add("截屏工具", "capture", "Capture the whole screen as a PNG.")
	return hubNamed(ts)
}

func picaFindText(t *testing.T, ts []hubTool, args string) string {
	t.Helper()
	b, _ := json.Marshal(hubFind(ts, json.RawMessage(args), ""))
	var r struct {
		Content []struct{ Text string }
		IsError bool
	}
	if err := json.Unmarshal(b, &r); err != nil || len(r.Content) == 0 {
		t.Fatalf("%v: %s", err, b)
	}
	return r.Content[0].Text
}

func picaHubToolNames(ts []hubTool) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.name
	}
	return out
}

// An agent working in Chinese finds tools by Chinese descriptions, mixed
// Chinese/English queries, and a server named in Chinese. A Chinese word
// counts only for a tool that itself has such letters.
func TestPicaHubFindChineseQueries(t *testing.T) {
	ts := picaHubCJKFixture()
	for q, want := range map[string]string{
		"截图 screenshot":        "puppeteer__puppeteer_screenshot",
		"截图screenshot":         "puppeteer__puppeteer_screenshot",
		"take a screenshot 截图": "puppeteer__puppeteer_screenshot",
		"帮我截个图":                "desktop__snap",
		"截取屏幕":                 "desktop__snap",
		"发送飞书消息":               "feishu__send_message",
		"发消息到群聊":               "feishu__send_message",
		"截屏":                   "截屏工具/capture",
	} {
		ms := hubMatches(ts, q)
		if len(ms) == 0 || ms[0].name != want && ms[0].Server+"/"+ms[0].Tool != want {
			t.Errorf("%q matched %v, want %s first", q, picaHubToolNames(ms), want)
		}
	}
	for q, not := range map[string]string{
		"发送飞书消息": "desktop__snap",
		"帮我截个图":  "feishu__send_message",
		"截图":     "github__create_issue",
	} {
		if ms := hubMatches(ts, q); slices.ContainsFunc(ms, func(t hubTool) bool { return t.name == not }) {
			t.Errorf("%q matched %v", q, picaHubToolNames(ms))
		}
	}
	if text := picaFindText(t, ts, `{"query":"截图 screenshot"}`); !strings.Contains(text, `"puppeteer__puppeteer_screenshot"`) || strings.HasPrefix(text, "No tool") {
		t.Errorf("截图 screenshot: %s", text)
	}
}

// A Chinese query that no English-described tool matches names every tool
// so the model can retry in English or pick one directly. Too many tools
// are truncated at eight per server with a way to list all of them.
func TestPicaHubFindNotFoundNamesEveryTool(t *testing.T) {
	var raw []HubTool
	for i := range 12 {
		d, _ := json.Marshal("Does thing " + fmt.Sprint(i) + ".")
		raw = append(raw, HubTool{Server: "chrome-devtools", Tool: fmt.Sprintf("tool_%d", i), Spec: map[string]json.RawMessage{"description": d}})
	}
	ts := hubNamed(raw)
	text := picaFindText(t, ts, `{"query":"帮我截个图"}`)
	if !strings.HasPrefix(text, "No tool was found for") || !strings.Contains(text, "chrome-devtools (12 tools: tool_0,") || !strings.Contains(text, "tool_11)") || strings.Contains(text, "…") {
		t.Errorf("not every tool: %s", text)
	}
	if !strings.Contains(text, "described in English") {
		t.Errorf("no word of English: %s", text)
	}
	if text := picaFindText(t, ts, `{"query":"send an email"}`); strings.Contains(text, "described in English") || !strings.Contains(text, "tool_11)") {
		t.Errorf("send an email: %s", text)
	}
	raw = nil
	for i := range 300 {
		d, _ := json.Marshal("Does thing.")
		raw = append(raw, HubTool{Server: "big", Tool: fmt.Sprintf("a_rather_long_tool_name_%d", i), Spec: map[string]json.RawMessage{"description": d}})
	}
	text = picaFindText(t, hubNamed(raw), `{"query":"send an email"}`)
	if !strings.Contains(text, "big (300 tools: a_rather_long_tool_name_0,") || !strings.Contains(text, "…") || !strings.Contains(text, hubFindTool+" with an empty query names every tool") || runeLen(text) > hubSayMax+500 {
		t.Errorf("300 tools: %s", text)
	}
}

// English matching keeps the same ranking contract: a word in the tool's
// own name ranks above a word only in its server's name, and a near match
// that does not do what the query asks is not returned.
func TestPicaHubFindEnglishContract(t *testing.T) {
	ts := picaHubFixtureTools()
	for q, want := range map[string][]string{
		"generate an image":           {"image-tools__generate_image"},
		"read a file":                 {"filesystem__read_file"},
		"create a GitHub issue":       {"github__create_issue", "github__list_issues", "github__create_pull_request", "linear__save_issue"},
		"open a pull request":         {"github__create_pull_request"},
		"list my Linear issues":       {"linear__list_issues", "github__list_issues", "linear__save_issue"},
		"search code":                 {"github__search_code"},
		"write_file":                  {"filesystem__write_file"},
		"issue":                       {"github__create_issue", "github__list_issues", "linear__save_issue", "linear__list_issues"},
		"issues":                      {"github__create_issue", "github__list_issues", "linear__save_issue", "linear__list_issues"},
		"search":                      {"github__search_code", "filesystem__search_files", "linear__search_documentation"},
		"file":                        {"github__get_file_contents", "filesystem__read_file", "filesystem__write_file", "filesystem__search_files", "filesystem__list_directory", "image-tools__generate_image"},
		"list":                        {"github__list_issues", "filesystem__list_directory", "linear__list_issues"},
		"create":                      {"github__create_issue", "github__create_pull_request", "filesystem__write_file", "linear__save_issue"},
		"repository":                  {"github__create_issue", "github__list_issues", "github__create_pull_request", "github__get_file_contents"},
		"directory listing":           {"filesystem__list_directory"},
		"search files in a directory": {"filesystem__search_files", "filesystem__list_directory", "github__get_file_contents"},
		"Linear documentation":        {"linear__search_documentation"},
		"github":                      {"github__create_issue", "github__list_issues", "github__search_code", "github__create_pull_request", "github__get_file_contents"},
		"linear":                      {"linear__save_issue", "linear__list_issues", "linear__search_documentation"},
		"send an email":               nil,
		"create or update":            {"linear__save_issue"},
		"contents of a file":          {"github__get_file_contents", "filesystem__read_file", "filesystem__write_file"},
		"image":                       {"image-tools__generate_image"},
		"pull request":                {"github__create_pull_request"},
		"find files":                  {"filesystem__search_files", "filesystem__list_directory"},
		"edit images":                 {"image-tools__generate_image"},
	} {
		if got := picaHubToolNames(hubMatches(ts, q)); !slices.Equal(got, want) && !(len(got) == 0 && len(want) == 0) {
			t.Errorf("%q matched %q, want %q", q, got, want)
		}
	}
}

func TestPicaHubFindRejectsNearMatches(t *testing.T) {
	ts := picaHubFixtureTools()
	for _, q := range []string{"send an email", "search the web", "picture of a cat", "book a flight to Tokyo", "draw an image of a cat", "translate this text to French", "it"} {
		if ms := hubMatches(ts, q); len(ms) > 0 {
			t.Errorf("%q matched %v", q, picaHubToolNames(ms))
		}
		text := picaFindText(t, ts, `{"query":`+jsonString(q)+`}`)
		if !strings.HasPrefix(text, "No tool was found for") || strings.Contains(text, "inputSchema") || strings.Contains(text, "__") {
			t.Errorf("%q: %s", q, text)
		}
		for _, s := range []string{"github (5 tools: create_issue, list_issues,", "filesystem (4 tools:", "linear (3 tools:", "image-tools (1 tool: generate_image)"} {
			if !strings.Contains(text, s) {
				t.Errorf("%q: no %q in %s", q, s, text)
			}
		}
	}
	for q, want := range map[string]string{
		"generate an image":     "image-tools__generate_image",
		"read a file":           "filesystem__read_file",
		"create a GitHub issue": "github__create_issue",
		"open a pull request":   "github__create_pull_request",
		"list my Linear issues": "linear__list_issues",
		"search code":           "github__search_code",
		"write_file":            "filesystem__write_file",
		"列出":                    "",
	} {
		ms := hubMatches(ts, q)
		if want == "" {
			if len(ms) > 0 {
				t.Errorf("%q matched %v", q, picaHubToolNames(ms))
			}
			continue
		}
		if len(ms) == 0 || ms[0].name != want {
			t.Errorf("%q matched %v, want %s first", q, picaHubToolNames(ms), want)
		}
	}
	text := picaFindText(t, ts, `{"query":"read a file"}`)
	if !strings.Contains(text, `"filesystem__read_file"`) || strings.Contains(text, "linear__") {
		t.Fatalf("read a file: %s", text)
	}
}

func TestPicaHubFindRanksAction(t *testing.T) {
	ts := hubNamed([]HubTool{
		{Server: "image-tools", Tool: "generation_result", Spec: map[string]json.RawMessage{
			"description": json.RawMessage(`"Get the result of an image or video generation task"`),
		}},
		{Server: "image-tools", Tool: "generate_video", Spec: map[string]json.RawMessage{
			"description": json.RawMessage(`"Generate a video from a text prompt"`),
		}},
		{Server: "image-tools", Tool: "generate_image", Spec: map[string]json.RawMessage{
			"description": json.RawMessage(`"Generate an image from a text prompt"`),
		}},
	})
	for _, tc := range []struct{ query, first string }{
		{"image generation", "image-tools__generate_image"},
		{"IMAGE GENERATIONS", "image-tools__generate_image"},
		{"generating images", "image-tools__generate_image"},
		{"generate image", "image-tools__generate_image"},
		{"video generation", "image-tools__generate_video"},
		{"generation result", "image-tools__generation_result"},
		{"generation_result", "image-tools__generation_result"},
		{"general image", ""},
		{"image genealogy", ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			for range 2 {
				got := hubMatches(ts, tc.query)
				if tc.first == "" {
					if len(got) != 0 {
						t.Errorf("unrelated query matched %v", picaHubToolNames(got))
					}
				} else if len(got) == 0 || got[0].name != tc.first {
					t.Errorf("%q matched %v, want %s first", tc.query, picaHubToolNames(got), tc.first)
				}
				slices.Reverse(ts)
			}
		})
	}
}

func TestPicaHubFindActionNouns(t *testing.T) {
	for _, tc := range []struct {
		tool, query string
		match       bool
	}{
		{"create_image", "image creation", true},
		{"validate_schema", "schema validation", true},
		{"validate_schema", "schema validations", true},
		{"create_image", "creating images", true},
		{"state_data", "station data", false},
		{"general_info", "generation info", false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			ts := hubNamed([]HubTool{{Server: "tools", Tool: tc.tool}})
			if got := hubMatches(ts, tc.query); (len(got) != 0) != tc.match {
				t.Errorf("%q matched %v, want match %v", tc.query, picaHubToolNames(got), tc.match)
			}
		})
	}
}
