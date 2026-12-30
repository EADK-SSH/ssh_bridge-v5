package help

import (
	"net"
	"strings"
	"testing"
)

func TestOperationsReturnsDefensiveCopy(t *testing.T) {
	in := []Operation{{Name: "a", Method: "GET", Path: "/a"}}
	out := Operations(in)
	in[0].Name = "mutated"
	list := out["operations"].([]Operation)
	if out["count"] != 1 || list[0].Name != "a" {
		t.Fatalf("Operations must copy input and report count: %+v", out)
	}
}

func TestIndexAutoExampleAndCustomExample(t *testing.T) {
	ops := []Operation{
		{Name: "auto_get", Method: "GET", Path: "/a"},
		{Name: "auto_post", Method: "POST", Path: "/b"},
		{Name: "custom", Method: "POST", Path: "/x", Example: "curl -s -X POST http://x/y"},
	}
	out := Index(ops, "", 18081)
	if out["base_url"] != "http://127.0.0.1:18081" {
		t.Fatalf("base_url=%v", out["base_url"])
	}
	ex := out["examples"].([]Example)
	if len(ex) != 3 {
		t.Fatalf("examples=%d want 3", len(ex))
	}
	if ex[0].Curl != "curl -s http://127.0.0.1:18081/a" || ex[0].Method != "GET" {
		t.Fatalf("GET example=%+v", ex[0])
	}
	if ex[1].Method != "POST" || ex[1].Curl != "curl -s -X POST http://127.0.0.1:18081/b" {
		t.Fatalf("POST example=%+v", ex[1])
	}
	if ex[2].Curl != "curl -s -X POST http://x/y" || ex[2].Method != "POST" {
		t.Fatalf("custom example=%+v", ex[2])
	}
}

func TestIndexCuratedAndBearerExamples(t *testing.T) {
	ops := []Operation{
		{Name: "status", Method: "GET", Path: "/status", Auth: "bearer"},
		{Name: "agent_exec", Method: "POST", Path: "/agent/exec", Auth: "bearer"},
	}
	out := Index(ops, "", 18081)
	if _, ok := out["auth_hint"].(string); !ok {
		t.Fatalf("missing auth_hint: %+v", out)
	}
	ex := out["examples"].([]Example)
	if len(ex) != 2 {
		t.Fatalf("examples=%d want 2", len(ex))
	}
	if !strings.Contains(ex[0].Curl, `Authorization: Bearer $SSH_BRIDGE_TOKEN`) || !strings.Contains(ex[0].Curl, `/status?board=main`) {
		t.Fatalf("curated status example=%s", ex[0].Curl)
	}
	if !strings.Contains(ex[1].Curl, `Authorization: Bearer $SSH_BRIDGE_TOKEN`) || !strings.Contains(ex[1].Curl, `-d '{"board":"main"`) {
		t.Fatalf("curated agent_exec example=%s", ex[1].Curl)
	}
}

func TestIndexIPv6BaseURL(t *testing.T) {
	out := Index(nil, "::1", 18081)
	if out["base_url"] != "http://[::1]:18081" {
		t.Fatalf("IPv6 base_url=%v", out["base_url"])
	}
	out = Index(nil, "[::1]", 18081)
	if out["base_url"] != "http://[::1]:18081" {
		t.Fatalf("bracketed IPv6 base_url=%v", out["base_url"])
	}
	if got := Index(nil, "::1", 0)["base_url"]; got != "http://127.0.0.1" {
		t.Fatalf("port 0 base_url=%v", got)
	}
}

func TestIndexExamplePathMatchesJoinHostPort(t *testing.T) {
	out := Index([]Operation{{Name: "a", Method: "GET", Path: "/a"}}, "192.0.2.10", 80)
	ex := out["examples"].([]Example)
	want := "curl -s http://" + net.JoinHostPort("192.0.2.10", "80") + "/a"
	if len(ex) != 1 || ex[0].Curl != want {
		t.Fatalf("example=%+v want=%s", ex, want)
	}
	if !strings.HasPrefix(ex[0].Curl, "curl ") {
		t.Fatalf("unexpected curl: %s", ex[0].Curl)
	}
}

func TestShareUploadExampleUsesMultipartDirField(t *testing.T) {
	out := Index([]Operation{{Name: "share_upload", Method: "POST", Path: "/share/upload", Auth: "bearer"}}, "", 18081)
	ex := out["examples"].([]Example)
	if len(ex) != 1 {
		t.Fatalf("examples=%d want 1", len(ex))
	}
	curl := ex[0].Curl
	if !strings.Contains(curl, `-F "dir=common"`) || !strings.Contains(curl, `-F "file=@eadk_board.py"`) {
		t.Fatalf("share_upload 示例应使用 multipart 表单字段 dir/file: %s", curl)
	}
	if strings.Contains(curl, "?dir=") {
		t.Fatalf("share_upload 示例不得把 dir 放在查询参数: %s", curl)
	}
}

func TestIndexForChannelUsesRuntimeChannelAndKey(t *testing.T) {
	ops := []Operation{
		{Name: "status", Method: "GET", Path: "/status"},
		{Name: "agent_exec", Method: "POST", Path: "/agent/exec"},
		{Name: "channel_help", Method: "GET", Path: "/agent-help/name"},
		{Name: "agent_help", Method: "GET", Path: "/agent-help"},
	}
	out := IndexForChannel(ops, "192.0.2.10", 39251, "SER_A", "board")
	if out["examples_channel"] != "SER_A" || out["examples_key"] != "board" {
		t.Fatalf("channel metadata=%v/%v", out["examples_channel"], out["examples_key"])
	}
	ex := out["examples"].([]Example)
	if !strings.Contains(ex[0].Curl, "/status?board=SER_A") {
		t.Fatalf("status example=%s", ex[0].Curl)
	}
	if !strings.Contains(ex[1].Curl, `-d '{"board":"SER_A"`) {
		t.Fatalf("agent_exec example=%s", ex[1].Curl)
	}
	if !strings.Contains(ex[2].Curl, "/agent-help/SER_A") || !strings.Contains(ex[3].Curl, "board=SER_A&format=md") {
		t.Fatalf("help examples=%s / %s", ex[2].Curl, ex[3].Curl)
	}
	linkOut := IndexForChannel(ops, "", 18081, "SSH_LINK", "link")
	linkEx := linkOut["examples"].([]Example)
	if !strings.Contains(linkEx[0].Curl, "/status?link=SSH_LINK") || !strings.Contains(linkEx[1].Curl, `-d '{"link":"SSH_LINK"`) {
		t.Fatalf("link examples=%s / %s", linkEx[0].Curl, linkEx[1].Curl)
	}
}
