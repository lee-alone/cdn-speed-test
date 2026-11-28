package tester

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
)

// PrefixCensusConfig controls coarse datacenter discovery across prefixes.
type PrefixCensusConfig struct {
	Workers          int
	SamplesPerPrefix int
}

// PrefixCensusRecord stores the observed datacenter for a sampled IP in a prefix.
type PrefixCensusRecord struct {
	Prefix    netip.Prefix
	SampleIP  string
	Colo      string
	LatencyMs float64
}

// PrefixCensusSummary captures the outcome of a prefix census run.
type PrefixCensusSummary struct {
	Total       int
	Scanned     int
	Classified  int
	RateLimited bool
	ColoCounts  map[string]int
	Records     []PrefixCensusRecord
}

// PrefixProbeFunc probes an IP and returns its datacenter code and latency in milliseconds.
type PrefixProbeFunc func(ctx context.Context, ip string) (string, float64, error)

// PrefixCensusCallbacks receives progress and incremental discovery events.
type PrefixCensusCallbacks struct {
	OnProgress func(scanned, total, classified int, coloCounts map[string]int)
	OnDiscover func(record PrefixCensusRecord)
}

// RunPrefixCensus samples up to cfg.SamplesPerPrefix distinct random IPs per
// prefix across shuffled rounds so nested/mixed colos can be surfaced.
func RunPrefixCensus(ctx context.Context, prefixes []netip.Prefix, cfg PrefixCensusConfig, probe PrefixProbeFunc, cb PrefixCensusCallbacks) (PrefixCensusSummary, error) {
	if probe == nil {
		return PrefixCensusSummary{}, errors.New("prefix census requires a probe function")
	}
	samples := cfg.SamplesPerPrefix
	if samples < 1 {
		samples = 1
	}
	if samples > 10 {
		samples = 10
	}
	totalProbes := len(prefixes) * samples
	summary := PrefixCensusSummary{
		Total:      totalProbes,
		ColoCounts: make(map[string]int),
	}
	if len(prefixes) == 0 {
		return summary, nil
	}

	workers := cfg.Workers
	if workers < 1 {
		workers = 16
	}
	if workers > totalProbes {
		workers = totalProbes
	}

	censusCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan netip.Prefix, workers*2)
	var mu sync.Mutex
	seenIPs := make(map[string]bool, totalProbes)
	var scanned atomic.Int64
	var classified atomic.Int64
	var rateLimited atomic.Bool

	pickUniqueIP := func(prefix netip.Prefix) (string, bool) {
		for attempt := 0; attempt < 8; attempt++ {
			addr, err := SamplePrefixIP(prefix)
			if err != nil {
				return "", false
			}
			ip := addr.String()
			mu.Lock()
			dup := seenIPs[ip]
			if !dup {
				seenIPs[ip] = true
			}
			mu.Unlock()
			if !dup {
				return ip, true
			}
		}
		return "", false
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for prefix := range jobs {
				if censusCtx.Err() != nil {
					return
				}
				ip, ok := pickUniqueIP(prefix)
				if !ok {
					scanned.Add(1)
					continue
				}
				dc, latency, probeErr := probe(censusCtx, ip)
				var statusErr *DataCenterHTTPError
				if errors.As(probeErr, &statusErr) && statusErr.StatusCode == 429 {
					rateLimited.Store(true)
					cancel()
					return
				}
				dc = strings.ToUpper(strings.TrimSpace(dc))
				curScanned := int(scanned.Add(1))

				var rec PrefixCensusRecord
				var countsCopy map[string]int
				if probeErr == nil && dc != "" {
					rec = PrefixCensusRecord{
						Prefix:    prefix,
						SampleIP:  ip,
						Colo:      dc,
						LatencyMs: latency,
					}
					mu.Lock()
					summary.Records = append(summary.Records, rec)
					summary.ColoCounts[dc]++
					curClassified := int(classified.Add(1))
					if cb.OnProgress != nil && (curScanned%25 == 0 || curScanned == totalProbes) {
						countsCopy = copyColoCounts(summary.ColoCounts)
					}
					mu.Unlock()
					if cb.OnDiscover != nil {
						cb.OnDiscover(rec)
					}
					if countsCopy != nil {
						cb.OnProgress(curScanned, totalProbes, curClassified, countsCopy)
					}
					continue
				}

				if cb.OnProgress != nil && (curScanned%25 == 0 || curScanned == totalProbes) {
					mu.Lock()
					countsCopy = copyColoCounts(summary.ColoCounts)
					curClassified := int(classified.Load())
					mu.Unlock()
					cb.OnProgress(curScanned, totalProbes, curClassified, countsCopy)
				}
			}
		}()
	}

	for round := 0; round < samples; round++ {
		shuffled := shufflePrefixes(prefixes)
		for _, p := range shuffled {
			select {
			case <-censusCtx.Done():
				goto waitDone
			case jobs <- p:
			}
		}
	}
waitDone:
	close(jobs)
	wg.Wait()

	summary.Scanned = int(scanned.Load())
	summary.Classified = int(classified.Load())
	summary.RateLimited = rateLimited.Load()
	if cb.OnProgress != nil {
		cb.OnProgress(summary.Scanned, summary.Total, summary.Classified, copyColoCounts(summary.ColoCounts))
	}
	if summary.RateLimited {
		return summary, errors.New("收到 HTTP 429 限流，已停止粗检并保存已识别前缀")
	}
	if ctx.Err() != nil {
		return summary, ctx.Err()
	}
	return summary, nil
}

func shufflePrefixes(prefixes []netip.Prefix) []netip.Prefix {
	out := make([]netip.Prefix, len(prefixes))
	for i, p := range prefixes {
		out[i] = p.Masked()
	}
	for i := len(out) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			continue
		}
		j := int(n.Int64())
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func copyColoCounts(src map[string]int) map[string]int {
	dst := make(map[string]int, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
