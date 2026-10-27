package assistant

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testRuntime(t *testing.T) (*toolRuntime, string) {
	t.Helper()
	root := t.TempDir()
	return &toolRuntime{root: root, skillsDir: filepath.Join(t.TempDir(), "skills"), cfg: DefaultConfig()}, root
}

func TestResolveRejectsTraversalAndOutsidePaths(t *testing.T) {
	runtime, root := testRuntime(t)
	outside := filepath.Join(filepath.Dir(root), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"../outside.txt", `..\outside.txt`, outside, filepath.Join(root, "..", "outside.txt")} {
		if _, err := runtime.resolve(raw, false); err == nil {
			t.Fatalf("expected rejection for %q", raw)
		}
	}
	if got, err := runtime.resolve("a.txt", false); err != nil || !strings.HasPrefix(got, root) {
		t.Fatalf("valid path rejected: %q %v", got, err)
	}
}

func TestReadFileRejectsBinaryAndTruncates(t *testing.T) {
	runtime, root := testRuntime(t)
	if err := os.WriteFile(filepath.Join(root, "binary.bin"), []byte{0, 1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, failed := runtime.readFile("binary.bin", 1024); !failed {
		t.Fatal("binary file was accepted as text")
	}
	if err := os.WriteFile(filepath.Join(root, "text.txt"), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, failed := runtime.readFile("text.txt", 4)
	if failed || !strings.Contains(out, "0123") || !strings.Contains(out, "仅读取前 4 字节") {
		t.Fatalf("unexpected read result: %q %v", out, failed)
	}
}

func TestWriteFileStaysInsideRoot(t *testing.T) {
	runtime, root := testRuntime(t)
	if _, failed := runtime.writeFile("../escape.txt", "x", false); !failed {
		t.Fatal("write outside root succeeded")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("escape file exists: %v", err)
	}
}

func TestHTTPGetBlocksLocalAndPrivateAddresses(t *testing.T) {
	runtime, _ := testRuntime(t)
	for _, raw := range []string{
		"http://127.0.0.1/",
		"http://localhost/",
		"http://10.1.2.3/",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/",
		"file:///c:/windows/win.ini",
	} {
		if _, failed := runtime.httpGet(context.Background(), raw); !failed {
			t.Fatalf("expected blocked URL: %s", raw)
		}
	}
}

func TestDangerousCommandDetection(t *testing.T) {
	runtime, _ := testRuntime(t)
	for _, command := range []string{
		"format C: /q",
		"shutdown /s /t 0",
		"Remove-Item C:\\work -Recurse -Force",
		"vssadmin delete shadows /all",
	} {
		if ok, _ := runtime.dangerous(command); !ok {
			t.Fatalf("dangerous command not detected: %s", command)
		}
	}
	for _, command := range []string{"Get-ChildItem", "go test ./...", "Get-Content README.md"} {
		if ok, _ := runtime.dangerous(command); ok {
			t.Fatalf("safe command flagged: %s", command)
		}
	}
}

func TestTrimContextKeepsUserBoundary(t *testing.T) {
	messages := []Message{
		{Role: RoleUser, Content: strings.Repeat("a", 20000)},
		{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "c1", Name: "read_file", Arguments: "{}"}}},
		{Role: RoleTool, ToolCallID: "c1", Name: "read_file", Content: strings.Repeat("b", 20000)},
		{Role: RoleUser, Content: "new question"},
		{Role: RoleAssistant, Content: "new answer"},
	}
	result := trimContext(messages, "system", 8000)
	if len(result.Messages) == 0 || result.Messages[0].Role != RoleUser {
		t.Fatalf("trim did not start at user boundary: %+v", result.Messages)
	}
	wire := wireMessages(result.Messages)
	if len(wire) > 0 && wire[0].Role == RoleTool {
		t.Fatal("wire request starts with orphan tool result")
	}
}

func TestWireMessagesDropsOrphanTool(t *testing.T) {
	wire := wireMessages([]Message{
		{Role: RoleTool, ToolCallID: "missing", Content: "result"},
		{Role: RoleUser, Content: "hi"},
		{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "c1", Name: "read_file", Arguments: "{}"}}},
		{Role: RoleTool, ToolCallID: "c1", Name: "read_file", Content: "ok"},
	})
	if len(wire) != 3 || wire[0].Role != RoleUser || wire[2].Role != RoleTool {
		t.Fatalf("unexpected wire messages: %+v", wire)
	}
}

func TestSkillDescriptionReadsFrontmatter(t *testing.T) {
	dir := t.TempDir()
	skill := filepath.Join(dir, "demo")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: demo\ndescription: 处理演示项目\n---\n\n# Demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := skillDescription(filepath.Join(skill, "SKILL.md")); got != "处理演示项目" {
		t.Fatalf("unexpected description: %q", got)
	}
}

func TestValidateEndpoint(t *testing.T) {
	for _, raw := range []string{"https://api.deepseek.com", "http://127.0.0.1:11434"} {
		if err := ValidateEndpoint(raw); err != nil {
			t.Fatalf("valid endpoint rejected: %s %v", raw, err)
		}
	}
	for _, raw := range []string{"http://api.deepseek.com", "ftp://example.com", "https://user:pass@example.com"} {
		if err := ValidateEndpoint(raw); err == nil {
			t.Fatalf("invalid endpoint accepted: %s", raw)
		}
	}
}
