package conversation

import "testing"

func TestTypedResearchRequest(t *testing.T) {
	cases := []struct {
		query string
		want  bool
	}{
		// Imperative requests for research.
		{"research LSM tree compaction strategies", true},
		{"Research: how Raft handles leader election under partitions", true},
		{"  RESEARCH the latest work on BERT distillation  ", true},
		{"research, briefly, what replaces two-phase commit", true},
		{"research deeper into RPC tail latency", true},
		{"do research on log-structured merge trees", true},
		{"Do some research into kernel bypass networking", true},
		{"do a bit of research on hypervisor scheduling", true},
		{"can you research consensus protocols for geo-replication?", true},
		{"Could you please research how BERT handles long inputs", true},
		{"please research RPC frameworks with zero-copy serialization", true},
		{"Please, research what hypervisors do on a VM exit", true},
		{"please can you research Raft membership changes", true},

		// Questions about research, not requests for it.
		{"what research exists on LSM tree compaction?", false},
		{"What does research say about RPC batching?", false},
		{"researchers have proposed many Raft variants; which are in my library?", false},
		{"Researched approaches to kernel isolation", false},
		{"which papers research BERT distillation?", false},
		{"summarize the research on Raft", false},
		{"research shows that batching helps RPC throughput; is that right?", false},
		{"Research gaps in LSM tree compaction", false},
		{"research directions for hypervisor scheduling", false},
		{"research questions about consensus", false},
		{"research", false},
		{"research:", false},
		{"please research", false},
		{"do you have research on Raft?", false},
		{"does research on BERT cover long inputs?", false},
		{"research-grade tools for profiling RPC", false},
		{"", false},
	}
	for _, c := range cases {
		if got := typedResearchRequest(c.query); got != c.want {
			t.Errorf("typedResearchRequest(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}
