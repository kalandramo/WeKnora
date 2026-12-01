package im

import (
	"strings"
	"testing"
)

// Internal MCP handles reach the answer text when the model narrates what it
// loaded. A 64-char hex blob mid-sentence reads as corrupted output, and the
// handle is meaningless to whoever receives the reply.
func TestStripIMToolRefs(t *testing.T) {
	const handle = "mcp_8e8f83fe8c9ff345789529a7c0488ed29da23177200ca11fb9918f8d8e01b8f1"

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "bracketed enumeration is removed whole",
			in:   "四个工具定义已加载（tool_ref: " + handle + "=资产台账、mcp_56440d40443e0bfbee9dee64cb1113120e314029f07daaa5cfb948553b505f6c=上网行为）。现在并行查询。",
			want: "四个工具定义已加载。现在并行查询。",
		},
		{
			name: "ascii parentheses behave the same",
			in:   "已加载 (tool_ref: " + handle + "=asset)。继续。",
			want: "已加载 。继续。",
		},
		{
			name: "bare token without brackets",
			in:   "tool_ref: " + handle + "=资产台账、mcp_56440d40443e0bfbee9dee64cb1113120e314029f07daaa5cfb948553b505f6c=上网行为 已就绪",
			want: "已就绪",
		},
		{
			name: "orphaned handle",
			in:   "查询 " + handle + " 的结果",
			want: "查询  的结果",
		},
		{
			name: "ordinary text is untouched",
			in:   "IP 10.82.138.191 归属 CMDB 资产，负责人 alice。",
			want: "IP 10.82.138.191 归属 CMDB 资产，负责人 alice。",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripIMToolRefs(tc.in); got != tc.want {
				t.Fatalf("stripIMToolRefs:\n got = %q\nwant = %q", got, tc.want)
			}
		})
	}
}

// cleanIMContent is the single choke point every outbound message passes
// through, so the filter must be wired there rather than at each call site.
func TestCleanIMContentStripsToolRefs(t *testing.T) {
	in := "工具已加载（tool_ref: mcp_8e8f83fe8c9ff345789529a7c0488ed29da23177200ca11fb9918f8d8e01b8f1=资产台账）。继续。"
	got := cleanIMContent(t.Context(), in, nil)
	if strings.Contains(got, "tool_ref") || strings.Contains(got, "mcp_8e8f") {
		t.Fatalf("cleanIMContent left an internal handle: %q", got)
	}
	if !strings.Contains(got, "继续。") {
		t.Fatalf("cleanIMContent dropped the visible text: %q", got)
	}
}
