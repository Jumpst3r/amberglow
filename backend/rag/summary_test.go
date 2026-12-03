package rag

import "testing"

func TestStripOuterCodeFence(t *testing.T) {
	const body = "## Overview\nThis paper explores techniques...\n\n## Methodology\nIt introduces MAGE...\n\n## Sample Questions\n- What is MAGE?\n- How does it reduce TCB?"

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "no fence is returned unchanged",
			in:   body,
			want: body,
		},
		{
			name: "language-tagged fence is stripped",
			in:   "```markdown\n" + body + "\n```",
			want: body,
		},
		{
			name: "bare fence is stripped",
			in:   "```\n" + body + "\n```",
			want: body,
		},
		{
			name: "tilde fence is stripped",
			in:   "~~~\n" + body + "\n~~~",
			want: body,
		},
		{
			name: "surrounding whitespace and trailing fence whitespace tolerated",
			in:   "  ```markdown\n" + body + "\n```  \n",
			want: body,
		},
		{
			name: "inner code blocks are preserved",
			in:   "```markdown\n## Overview\n```go\nx := 1\n```\n```",
			want: "## Overview\n```go\nx := 1\n```",
		},
		{
			name: "unterminated opening fence is left intact",
			in:   "```markdown\n" + body,
			want: "```markdown\n" + body,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripOuterCodeFence(tt.in); got != tt.want {
				t.Errorf("stripOuterCodeFence()\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}
