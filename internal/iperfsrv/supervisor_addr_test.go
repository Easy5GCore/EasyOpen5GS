package iperfsrv

import "testing"

// The address check must work without netlink (the unit forbids AF_NETLINK):
// it binds a throwaway socket instead of listing the interfaces.
func TestHostHasAddrByBind(t *testing.T) {
	if !hostHasAddr("127.0.0.1") {
		t.Fatal("127.0.0.1 is on every host")
	}
	if hostHasAddr("192.0.2.123") {
		t.Skip("this host binds non-local addresses (ip_nonlocal_bind); nothing to check")
	}
	if hostHasAddr("not-an-ip") {
		t.Fatal("a non-address is never on the host")
	}
}
