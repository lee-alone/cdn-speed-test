package tester

import (
	"bufio"
	"cloudflare-speedtest/internal/generator"
	"crypto/rand"
	"fmt"
	"math/big"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// IPReader reads IP addresses from files
type IPReader struct {
	dataDir  string
	ipGen    *generator.IPGenerator
	customMu sync.Mutex
}

// NewIPReader creates a new IP reader
func NewIPReader(dataDir string) *IPReader {
	return &IPReader{
		dataDir: dataDir,
		ipGen:   generator.New(),
	}
}

// ReadIPs reads IP addresses from file based on IP type
// Returns up to batchSize IPs randomly selected from the file
func (ir *IPReader) ReadIPs(ipType string, batchSize int) ([]string, error) {
	var filename string
	switch ipType {
	case "ipv4":
		filename = "ips-v4.txt"
	case "ipv6":
		filename = "ips-v6.txt"
	default:
		return nil, fmt.Errorf("invalid IP type: %s", ipType)
	}

	filePath := filepath.Join(ir.dataDir, filename)
	var subnets []string
	seenSubnets := make(map[string]bool)
	file, err := os.Open(filePath)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to open %s: %w", filename, err)
		}
	} else {
		defer file.Close()
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			// Skip empty lines and comments
			if line != "" && !strings.HasPrefix(line, "#") {
				subnets = append(subnets, line)
				seenSubnets[line] = true
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("error reading %s: %w", filename, err)
		}
	}

	for _, custom := range ir.loadCustomPrefixStrings(ipType) {
		if !seenSubnets[custom] {
			seenSubnets[custom] = true
			subnets = append(subnets, custom)
		}
	}

	if len(subnets) == 0 {
		if err != nil {
			return nil, fmt.Errorf("failed to open %s: %w", filename, err)
		}
		return nil, fmt.Errorf("no subnets found in %s", filename)
	}

	// Clear previous generation history for fresh start
	ir.ipGen.ClearGenerated()

	// Shuffle subnet indices so each subnet is tried at most once without
	// relying on random collisions to make progress.
	order := make([]int, len(subnets))
	for i := range order {
		order[i] = i
	}
	for i := len(order) - 1; i > 0; i-- {
		j, randErr := ir.generateSecureRandomInt(i + 1)
		if randErr != nil {
			j = i
		}
		order[i], order[j] = order[j], order[i]
	}

	var ips []string
	for _, idx := range order {
		if len(ips) >= batchSize {
			break
		}
		subnet := subnets[idx]

		// Generate a random IP from the CIDR subnet
		result := ir.ipGen.GenerateIP(subnet, ipType)
		if result.Success {
			ips = append(ips, result.IP)
		} else {
			fmt.Printf("Failed to generate IP from subnet %s: %v\n", subnet, result.Error)
		}
	}

	return ips, nil
}

// generateSecureRandomInt generates a cryptographically secure random integer
func (ir *IPReader) generateSecureRandomInt(max int) (int, error) {
	if max <= 0 {
		return 0, fmt.Errorf("max must be positive")
	}

	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0, err
	}

	return int(n.Int64()), nil
}

// ReadPrefixes loads, validates, and deduplicates CIDR prefixes from ips-v4.txt or ips-v6.txt.
func (ir *IPReader) ReadPrefixes(ipType string) ([]netip.Prefix, error) {
	var filename string
	switch ipType {
	case "ipv4":
		filename = "ips-v4.txt"
	case "ipv6":
		filename = "ips-v6.txt"
	default:
		return nil, fmt.Errorf("invalid IP type: %s", ipType)
	}

	var prefixes []netip.Prefix
	f, err := os.Open(filepath.Join(ir.dataDir, filename))
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to open %s: %w", filename, err)
		}
	} else {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(strings.SplitN(scanner.Text(), "#", 2)[0])
			if line == "" {
				continue
			}
			p, parseErr := netip.ParsePrefix(line)
			if parseErr != nil {
				addr, addrErr := netip.ParseAddr(line)
				if addrErr != nil {
					return nil, fmt.Errorf("invalid IP or CIDR %q", line)
				}
				p = netip.PrefixFrom(addr, addr.BitLen())
			}
			if p.Addr().Is4() != (ipType == "ipv4") {
				return nil, fmt.Errorf("address family mismatch: %s", line)
			}
			prefixes = append(prefixes, p.Masked())
		}
		if scanErr := scanner.Err(); scanErr != nil {
			return nil, fmt.Errorf("error reading %s: %w", filename, scanErr)
		}
	}

	prefixes = append(prefixes, ir.loadCustomPrefixes(ipType)...)
	if len(prefixes) == 0 {
		if err != nil {
			return nil, fmt.Errorf("failed to open %s: %w", filename, err)
		}
		return nil, fmt.Errorf("no addresses in IP source")
	}

	// Keep stable relative order among equal-length prefixes so tests remain deterministic.
	sort.SliceStable(prefixes, func(i, j int) bool { return prefixes[i].Bits() < prefixes[j].Bits() })
	deduped := make([]netip.Prefix, 0, len(prefixes))
	for _, p := range prefixes {
		covered := false
		for _, existing := range deduped {
			if existing.Contains(p.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			deduped = append(deduped, p)
		}
	}
	return deduped, nil
}
