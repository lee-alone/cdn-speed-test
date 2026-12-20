package tester

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net/netip"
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
	mu           sync.Mutex
	ranges       []*addressRange
	next         int
	turn         uint64
	seen         map[netip.Addr]bool
	seeds        []netip.Addr
	strictTiered bool
	activeTier   int
	tierDraws    [3]int
	tierBudgets  [3]int
	tierCursor   [3]int
	tiersWrapped bool
}

const (
	rangeTierPreferred = iota
	rangeTierUnclassified
	rangeTierDeprioritized
)

const minStrictTierBudget = 24

type addressRange struct {
	prefix                                    netip.Prefix
	base, offset, stride, remaining, capacity *big.Int
	priority, credit                          int
	tier                                      int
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
	prefixes, err := ir.ReadPrefixes(ipType)
	if err != nil {
		return nil, err
	}
	seq := &IPSequence{seen: make(map[netip.Addr]bool)}
	for _, p := range prefixes {
		r, err := newAddressRange(p)
		if err != nil {
			return nil, err
		}
		seq.ranges = append(seq.ranges, r)
	}
	return seq, nil
}

// Shuffle randomizes the traversal order of source ranges.
func (s *IPSequence) Shuffle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	shuffleRanges(s.ranges)
	s.next = 0
}

// OrderRanges prioritizes preferred prefixes (preserving their order), shuffles
// unclassified prefixes in the middle, and places deprioritized prefixes last.
func (s *IPSequence) OrderRanges(preferred, deprioritized []netip.Prefix) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefOrder := make(map[netip.Prefix]int, len(preferred))
	for i, p := range preferred {
		p = p.Masked()
		if _, exists := prefOrder[p]; !exists {
			prefOrder[p] = i
		}
	}
	depSet := make(map[netip.Prefix]bool, len(deprioritized))
	for _, p := range deprioritized {
		p = p.Masked()
		if _, isPref := prefOrder[p]; !isPref {
			depSet[p] = true
		}
	}

	tier1 := make([]*addressRange, len(preferred))
	var tier2 []*addressRange
	var tier3 []*addressRange
	for _, r := range s.ranges {
		if idx, ok := prefOrder[r.prefix]; ok {
			tier1[idx] = r
		} else if depSet[r.prefix] {
			tier3 = append(tier3, r)
		} else {
			tier2 = append(tier2, r)
		}
	}

	shuffleRanges(tier2)
	shuffleRanges(tier3)

	ordered := make([]*addressRange, 0, len(s.ranges))
	for _, r := range tier1 {
		if r != nil {
			ordered = append(ordered, r)
		}
	}
	ordered = append(ordered, tier2...)
	ordered = append(ordered, tier3...)
	s.ranges = ordered
	s.next = 0
}

// OrderRangesStrict shuffles each tier independently (preferred -> unclassified
// -> deprioritized) and enforces fair round-robin within the active tier before
// automatically advancing to the next tier when the pass budget completes or
// the tier exhausts.
func (s *IPSequence) OrderRangesStrict(preferred, deprioritized []netip.Prefix) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefSet := make(map[netip.Prefix]bool, len(preferred))
	for _, p := range preferred {
		prefSet[p.Masked()] = true
	}
	depSet := make(map[netip.Prefix]bool, len(deprioritized))
	for _, p := range deprioritized {
		p = p.Masked()
		if !prefSet[p] {
			depSet[p] = true
		}
	}

	var tier1, tier2, tier3 []*addressRange
	for _, r := range s.ranges {
		r.priority = 0
		r.credit = 0
		r.hotspots = nil
		if prefSet[r.prefix] {
			r.tier = rangeTierPreferred
			tier1 = append(tier1, r)
		} else if depSet[r.prefix] {
			r.tier = rangeTierDeprioritized
			tier3 = append(tier3, r)
		} else {
			r.tier = rangeTierUnclassified
			tier2 = append(tier2, r)
		}
	}

	shuffleRanges(tier1)
	shuffleRanges(tier2)
	shuffleRanges(tier3)

	ordered := make([]*addressRange, 0, len(s.ranges))
	ordered = append(ordered, tier1...)
	ordered = append(ordered, tier2...)
	ordered = append(ordered, tier3...)

	s.ranges = ordered
	s.next = 0
	s.strictTiered = true
	s.activeTier = rangeTierPreferred
	s.tierDraws = [3]int{}
	s.tierCursor = [3]int{}
	s.tiersWrapped = false
	s.tierBudgets = [3]int{
		strictTierBudget(len(tier1)),
		strictTierBudget(len(tier2)),
		strictTierBudget(len(tier3)),
	}
}

func strictTierBudget(count int) int {
	if count == 0 {
		return 0
	}
	if count < minStrictTierBudget {
		return minStrictTierBudget
	}
	return count
}

// ActiveTierLabel returns a human-readable label for the tier currently being
// sampled when strict tiered traversal is active.
func (s *IPSequence) ActiveTierLabel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.strictTiered {
		return ""
	}
	if s.tiersWrapped {
		return "全网段继续轮询"
	}
	switch s.activeTier {
	case rangeTierPreferred:
		return "已知匹配段"
	case rangeTierUnclassified:
		return "未分类新段"
	default:
		return "其他网段"
	}
}

func shuffleRanges(ranges []*addressRange) {
	for i := len(ranges) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			continue
		}
		j := int(n.Int64())
		ranges[i], ranges[j] = ranges[j], ranges[i]
	}
}

// SamplePrefixIP picks a single usable random IP from p.
func SamplePrefixIP(p netip.Prefix) (netip.Addr, error) {
	p = p.Masked()
	r, err := newAddressRange(p)
	if err != nil {
		return netip.Addr{}, err
	}
	for r.remaining.Sign() > 0 {
		offset := new(big.Int).Set(r.offset)
		r.offset.Add(r.offset, r.stride).Mod(r.offset, r.capacity)
		r.remaining.Sub(r.remaining, big.NewInt(1))
		value := new(big.Int).Add(r.base, offset)
		buf := make([]byte, p.Addr().BitLen()/8)
		value.FillBytes(buf)
		addr, _ := netip.AddrFromSlice(buf)
		if p.Addr().Is4() && p.Bits() <= 30 {
			last := new(big.Int).Add(r.base, r.capacity)
			last.Sub(last, big.NewInt(1))
			if value.Cmp(r.base) == 0 || value.Cmp(last) == 0 {
				continue
			}
		}
		return addr, nil
	}
	return netip.Addr{}, fmt.Errorf("no usable address in prefix %s", p)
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
	if s.strictTiered {
		return s.chooseStrictTierRange()
	}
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

func (s *IPSequence) chooseStrictTierRange() *addressRange {
	for !s.tiersWrapped && s.activeTier <= rangeTierDeprioritized {
		tier := s.activeTier
		if s.tierBudgets[tier] > 0 && s.tierDraws[tier] < s.tierBudgets[tier] {
			if r := s.nextRangeInTier(tier); r != nil {
				s.tierDraws[tier]++
				return r
			}
		}
		s.activeTier++
	}
	// All initial tier passes finished or exhausted; keep drawing round-robin
	// across any remaining prefixes (e.g. huge IPv6 /48 ranges).
	s.tiersWrapped = true
	for i := 0; i < len(s.ranges); i++ {
		r := s.ranges[s.next]
		s.next = (s.next + 1) % len(s.ranges)
		if r.remaining.Sign() > 0 {
			return r
		}
	}
	return nil
}

func (s *IPSequence) nextRangeInTier(tier int) *addressRange {
	if len(s.ranges) == 0 {
		return nil
	}
	start := s.tierCursor[tier] % len(s.ranges)
	for offset := 0; offset < len(s.ranges); offset++ {
		idx := (start + offset) % len(s.ranges)
		r := s.ranges[idx]
		if r.tier == tier && r.remaining.Sign() > 0 {
			s.tierCursor[tier] = (idx + 1) % len(s.ranges)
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

// PrefixForIP returns the source prefix containing ip, if present.
func (s *IPSequence) PrefixForIP(ip string) (netip.Prefix, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return netip.Prefix{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.ranges {
		if r.prefix.Contains(addr) {
			return r.prefix, true
		}
	}
	return netip.Prefix{}, false
}

// SeedCandidates schedules historical successes for fresh verification. History
// cannot introduce addresses outside the current source or boost an unverified
// prefix. Only new HTTP feedback can promote that prefix. The returned count
// excludes duplicates and historical addresses outside the current source.
func (s *IPSequence) SeedCandidates(ips []string) int {
	return s.seedIPs(ips, false)
}

// SeedManualCandidates schedules user-verified reference IPs for fresh verification,
// including addresses outside the source range list when their IP family matches.
func (s *IPSequence) SeedManualCandidates(ips []string) int {
	return s.seedIPs(ips, true)
}

func (s *IPSequence) seedIPs(ips []string, allowOutsideSource bool) int {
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
		if len(s.ranges) > 0 && addr.Is4() != s.ranges[0].prefix.Addr().Is4() {
			continue
		}
		inRange := false
		excluded := false
		for _, r := range s.ranges {
			if !r.prefix.Contains(addr) {
				continue
			}
			inRange = true
			if addr.Is4() && r.prefix.Bits() <= 30 {
				value := new(big.Int).SetBytes(addr.AsSlice())
				last := new(big.Int).Add(r.base, r.capacity)
				last.Sub(last, big.NewInt(1))
				if value.Cmp(r.base) == 0 || value.Cmp(last) == 0 {
					excluded = true
				}
			}
			break
		}
		if excluded || (!inRange && !allowOutsideSource) {
			continue
		}
		s.seeds = append(s.seeds, addr)
		queued[addr] = true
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
	if s.strictTiered {
		// Strict tiered mode keeps every known/unclassified segment fairly
		// sampled with random host bits instead of locking onto one hit.
		return
	}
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
