package settings

import "testing"

func TestGatewayAddrAndPICAAddr(t *testing.T) {
	if DefaultPort != 4425 {
		t.Fatalf("DefaultPort = %d, want 4425", DefaultPort)
	}
	t.Setenv(AddrEnv, "")
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:3425")
	if got := EnvAddr(); got != "" {
		t.Fatalf("EnvAddr() = %q with only MAGPIE_ADDR set", got)
	}
	if got := GatewayAddr(); got != "127.0.0.1:4425" {
		t.Fatalf("GatewayAddr() = %q, want 127.0.0.1:4425", got)
	}
	if got := SavedAddrOf(Settings{}); got != "127.0.0.1:4425" {
		t.Fatalf("SavedAddrOf(default) = %q, want 127.0.0.1:4425", got)
	}
	t.Setenv(AddrEnv, "0.0.0.0:5555")
	if got := EnvAddr(); got != "0.0.0.0:5555" {
		t.Fatalf("EnvAddr() = %q", got)
	}
	if got := GatewayAddr(); got != "0.0.0.0:5555" {
		t.Fatalf("GatewayAddr() = %q, want PICA_ADDR", got)
	}
}
