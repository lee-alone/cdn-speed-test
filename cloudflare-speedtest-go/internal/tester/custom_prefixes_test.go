package tester

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestIPReaderCustomPrefixesIncludedInNextScanAndDeduplicated(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("192.0.2.0/24\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ir := NewIPReader(dir)

	pNew := DefaultPrefixForAddr(netip.MustParseAddr("198.51.100.42"))
	if pNew != netip.MustParsePrefix("198.51.100.0/24") {
		t.Fatalf("unexpected default IPv4 prefix: %s", pNew)
	}
	added, err := ir.AddCustomPrefix(pNew, "NRT", "198.51.100.42")
	if err != nil || !added {
		t.Fatalf("expected custom prefix to be added, added=%v err=%v", added, err)
	}

	// Duplicate add should be a no-op.
	addedAgain, err := ir.AddCustomPrefix(pNew, "NRT", "198.51.100.42")
	if err != nil || addedAgain {
		t.Fatalf("expected duplicate add to return false, added=%v err=%v", addedAgain, err)
	}

	prefixes, err := ir.ReadPrefixes("ipv4")
	if err != nil {
		t.Fatal(err)
	}
	if len(prefixes) != 2 {
		t.Fatalf("expected 2 prefixes (source + custom), got %v", prefixes)
	}

	// Verify ReadIPs (all mode) draws from both source and custom prefix.
	ips, err := ir.ReadIPs("ipv4", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(ips) != 2 {
		t.Fatalf("expected 2 IPs across 2 prefixes, got %v", ips)
	}

	// Verify OpenSequence (selected/census mode) includes the custom prefix.
	seq, err := ir.OpenSequence("ipv4")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := seq.PrefixForIP("198.51.100.88"); !ok {
		t.Fatal("expected OpenSequence to include custom prefix 198.51.100.0/24")
	}
	batch, err := seq.NextBatch(context.Background(), 2)
	if err != nil || len(batch) != 2 {
		t.Fatalf("unexpected NextBatch: %v %v", batch, err)
	}

	removed, err := ir.RemoveCustomPrefix("198.51.100.0/24")
	if err != nil || !removed {
		t.Fatalf("expected custom prefix removal to succeed, removed=%v err=%v", removed, err)
	}
	prefixesAfter, err := ir.ReadPrefixes("ipv4")
	if err != nil || len(prefixesAfter) != 1 {
		t.Fatalf("expected only original prefix after removal, got %v %v", prefixesAfter, err)
	}
}
