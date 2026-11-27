package tester

import (
	"bufio"
	"context"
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

// CandidateFeedback guides sampling without treating a prefix as proof of colo.
type CandidateFeedback uint8

const (
	CandidateMatch CandidateFeedback = iota
	CandidateMismatch
	CandidateUnavailable
	CandidateValidationFailed
)

// IPSequence combines nonrepeating global traversal with bounded exploration
// near successful addresses. Feedback may arrive concurrently with NextBatch.
type IPSequence struct {
	mu     sync.Mutex
	ranges []*addressRange
	next   int
	turn   uint64
	seen   map[netip.Addr]bool
	seeds  []netip.Addr
}

type addressRange struct {
	prefix                                    netip.Prefix
	base, offset, stride, remaining, capacity *big.Int
	priority, credit                          int
	localTurn                                 bool
	hotspots                                  []*addressHotspot
}

type addressHotspot struct {
	rangeCursor *addressRange
	budget      int
}

func newAddressRange(p netip.Prefix) (*addressRange, error) {
	capacity := new(big.Int).Lsh(big.NewInt(1), uint(p.Addr().BitLen()-p.Bits()))
	offset, err := rand.Int(rand.Reader, capacity)
	if err != nil {
		return nil, err
	}
	stride, err := rand.Int(rand.Reader, capacity)
	if err != nil {
		return nil, err
	}
	stride.SetBit(stride, 0, 1)
	return &addressRange{
		prefix: p, base: new(big.Int).SetBytes(p.Addr().AsSlice()),
		offset: offset, stride: stride, remaining: new(big.Int).Set(capacity), capacity: capacity,
	}, nil
}

func (ir *IPReader) OpenSequence(ipType string) (*IPSequence, error) {
	if ipType != "ipv4" && ipType != "ipv6" {
		return nil, fmt.Errorf("invalid IP type: %s", ipType)
	}
	suffix := "v4"
	if ipType == "ipv6" {
		suffix = "v6"
	}
	f, err := os.Open(filepath.Join(ir.dataDir, "ips-"+suffix+".txt"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var prefixes []netip.Prefix
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.SplitN(scanner.Text(), "#", 2)[0])
		if line == "" {
			continue
		}
		p, err := netip.ParsePrefix(line)
		if err != nil {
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
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(prefixes) == 0 {
		return nil, fmt.Errorf("no addresses in IP source")
	}
	sort.Slice(prefixes, func(i, j int) bool { return prefixes[i].Bits() < prefixes[j].Bits() })
	seq := &IPSequence{seen: make(map[netip.Addr]bool)}
	for _, p := range prefixes {
		covered := false
		for _, r := range seq.ranges {
			if r.prefix.Contains(p.Addr()) {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		r, err := newAddressRange(p)
		if err != nil {
			return nil, err
		}
		seq.ranges = append(seq.ranges, r)
	}
	return seq, nil
}

// NextBatch returns an empty batch only after the source is exhausted.
// At least 20% of sampling opportunities always follow global round-robin.
func (s *IPSequence) NextBatch(ctx context.Context, size int) ([]string, error) {
	if size < 1 {
		return nil, fmt.Errorf("batch size must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var ips []string
	for len(ips) < size {
		if err := ctx.Err(); err != nil {
			return ips, err
		}
		if len(s.seeds) > 0 {
			addr := s.seeds[0]
			s.seeds = s.seeds[1:]
			if !s.seen[addr] {
				s.seen[addr] = true
				ips = append(ips, addr.String())
			}
			continue
		}
		r := s.chooseRange()
		if r == nil {
			break
		}
		// Alternate local and source-wide samples, even for very large IPv6
		// sources. A /64 here is only a sampling neighborhood, never a colo ID.
		r.localTurn = !r.localTurn
		if r.priority > 0 && r.localTurn {
			if addr, ok := s.nextLocal(ctx, r); ok {
				s.seen[addr] = true
				ips = append(ips, addr.String())
				continue
			}
		}
		if addr, ok := s.nextUnseen(ctx, r, r.prefix, 0); ok {
			s.seen[addr] = true
			ips = append(ips, addr.String())
		}
	}
	return ips, nil
}

func (s *IPSequence) chooseRange() *addressRange {
	maxPriority := 0
	for _, r := range s.ranges {
		if r.remaining.Sign() > 0 {
			maxPriority = max(maxPriority, r.priority)
		}
	}
	preferred := maxPriority > 0 && s.turn%10 < uint64(min(8, 3+maxPriority))
	s.turn++
	if preferred {
		var best *addressRange
		total := 0
		for _, r := range s.ranges {
			if r.priority == 0 || r.remaining.Sign() == 0 {
				continue
			}
			total += r.priority
			r.credit += r.priority
			if best == nil || r.credit > best.credit {
				best = r
			}
		}
		if best != nil {
			best.credit -= total
			return best
		}
	}
	for i := 0; i < len(s.ranges); i++ {
		r := s.ranges[s.next]
		s.next = (s.next + 1) % len(s.ranges)
		if r.remaining.Sign() > 0 {
			return r
		}
	}
	return nil
}

// maxAttempts bounds duplicate skipping in local neighborhoods. Global cursors
// remain exhaustive and skip anything already emitted by local exploration.
func (s *IPSequence) nextUnseen(ctx context.Context, r *addressRange, source netip.Prefix, maxAttempts int) (netip.Addr, bool) {
	for attempts := 0; r.remaining.Sign() > 0 && (maxAttempts == 0 || attempts < maxAttempts); attempts++ {
		if ctx.Err() != nil {
			return netip.Addr{}, false
		}
		offset := new(big.Int).Set(r.offset)
		r.offset.Add(r.offset, r.stride).Mod(r.offset, r.capacity)
		r.remaining.Sub(r.remaining, big.NewInt(1))
		value := new(big.Int).Add(r.base, offset)
		buf := make([]byte, r.prefix.Addr().BitLen()/8)
		value.FillBytes(buf)
		addr, _ := netip.AddrFromSlice(buf)
		if source.Addr().Is4() && source.Bits() <= 30 {
			base := new(big.Int).SetBytes(source.Addr().AsSlice())
			last := new(big.Int).Lsh(big.NewInt(1), uint(32-source.Bits()))
			last.Add(last, base).Sub(last, big.NewInt(1))
			if value.Cmp(base) == 0 || value.Cmp(last) == 0 {
				continue
			}
		}
		if !s.seen[addr] {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

func (s *IPSequence) nextLocal(ctx context.Context, r *addressRange) (netip.Addr, bool) {
	for len(r.hotspots) > 0 {
		h := r.hotspots[0]
		r.hotspots = r.hotspots[1:]
		addr, ok := s.nextUnseen(ctx, h.rangeCursor, r.prefix, 16)
		h.budget--
		if ok && h.budget > 0 && h.rangeCursor.remaining.Sign() > 0 {
			r.hotspots = append(r.hotspots, h)
		}
		if ok {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// SeedCandidates schedules historical successes for fresh verification. History
// cannot introduce addresses outside the current source or boost an unverified
// prefix. Only new HTTP feedback can promote that prefix. The returned count
// excludes duplicates and historical addresses outside the current source.
func (s *IPSequence) SeedCandidates(ips []string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.seeds)
	queued := make(map[netip.Addr]bool, len(s.seeds))
	for _, addr := range s.seeds {
		queued[addr] = true
	}
	for _, ip := range ips {
		addr, err := netip.ParseAddr(ip)
		if err != nil || s.seen[addr] || queued[addr] {
			continue
		}
		for _, r := range s.ranges {
			if !r.prefix.Contains(addr) {
				continue
			}
			if addr.Is4() && r.prefix.Bits() <= 30 {
				value := new(big.Int).SetBytes(addr.AsSlice())
				last := new(big.Int).Add(r.base, r.capacity)
				last.Sub(last, big.NewInt(1))
				if value.Cmp(r.base) == 0 || value.Cmp(last) == 0 {
					break
				}
			}
			s.seeds = append(s.seeds, addr)
			queued[addr] = true
			break
		}
	}
	return len(s.seeds) - before
}

// ReportFeedback changes only sampling preference. Every emitted address still
// requires HTTP colo verification and long ping. Unknown/query errors decrease
// confidence in availability, without asserting that the region mismatches.
func (s *IPSequence) ReportFeedback(ip string, outcome CandidateFeedback) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.ranges {
		if !r.prefix.Contains(addr) || r.remaining.Sign() == 0 {
			continue
		}
		switch outcome {
		case CandidateMatch:
			if r.priority == 0 {
				r.priority = 4 // First hit: 70% preferred, 30% global opportunities.
			} else {
				r.priority = min(6, r.priority+1)
			}
			bits := 64
			if addr.Is4() {
				bits = 24
			}
			p := netip.PrefixFrom(addr, max(bits, r.prefix.Bits())).Masked()
			for _, h := range r.hotspots {
				if h.rangeCursor.prefix == p {
					h.budget = min(8, h.budget+4)
					return
				}
			}
			local, err := newAddressRange(p)
			if err == nil {
				if len(r.hotspots) >= 4 {
					r.hotspots = r.hotspots[1:]
				}
				r.hotspots = append(r.hotspots, &addressHotspot{rangeCursor: local, budget: 8})
			}
		case CandidateMismatch, CandidateUnavailable, CandidateValidationFailed:
			penalty := 1
			if outcome == CandidateValidationFailed {
				penalty = 2
			}
			r.priority = max(0, r.priority-penalty)
			r.credit = 0
			if r.priority == 0 {
				r.hotspots = nil
			}
		}
		return
	}
}
