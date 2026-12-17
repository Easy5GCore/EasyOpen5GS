package network

import (
	"context"
	"testing"
)

// The network state carries the core plan's UE pools from the hook the API
// wires to the provisioner; never null, so the pages can say "none".
func TestCorePoolsHook(t *testing.T) {
	ctx := context.Background()
	s := &Service{}
	if got := s.CorePools(ctx); got == nil || len(got) != 0 {
		t.Fatalf("no hook: %#v", got)
	}
	s.SetCorePools(func(context.Context) []CorePool { return nil })
	if got := s.CorePools(ctx); got == nil {
		t.Fatal("nil pools must be an empty list")
	}
	want := CorePool{DNN: "internet", Subnet: "10.45.0.0/16", Gateway: "10.45.0.1", Interface: "ogstun", NAT: true}
	s.SetCorePools(func(context.Context) []CorePool { return []CorePool{want} })
	if got := s.CorePools(ctx); len(got) != 1 || got[0] != want {
		t.Fatalf("pools %#v", got)
	}
}
