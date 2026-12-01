package app

import "testing"

func TestFreeAddrsDistinct(t *testing.T) {
	addrs := freeAddrs(t, 2)
	if len(addrs) != 2 || addrs[0] == addrs[1] {
		t.Fatalf("freeAddrs(t, 2) = %v, want two distinct addresses", addrs)
	}
}

func TestServeEnvPortsDistinct(t *testing.T) {
	for i := 0; i < 500; i++ {
		env := serveEnv(t)
		if env["YH_LISTEN_MCP"] == env["YH_LISTEN_APPROVE"] {
			t.Fatalf("iteration %d: both listen addresses are %s", i, env["YH_LISTEN_MCP"])
		}
	}
}
