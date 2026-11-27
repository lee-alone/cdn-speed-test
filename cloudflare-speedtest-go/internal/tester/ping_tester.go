package tester

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"net"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// PingMethodICMP uses OS ICMP echo probes (default)
	PingMethodICMP = "icmp"
	// PingMethodTCP uses TCP handshake probes on port 80/443 (optional upgrade)
	PingMethodTCP = "tcp"
)

var rttRegex = regexp.MustCompile(`(?i)[=<]\s*([0-9]+(?:\.[0-9]+)?)\s*ms`)

// PingStats holds aggregated latency and stability statistics for an IP
type PingStats struct {
	IP          string
	Method      string
	Sent        int
	Success     int
	LossRate    float64
	MinMs       float64
	AvgMs       float64
	MaxMs       float64
	JitterMs    float64
	Reachable   bool
	LastError   string
	RawSamples  []float64
}

// PingTester performs ICMP or TCP latency probing and calculates stability metrics
type PingTester struct{}

// NewPingTester creates a new PingTester
func NewPingTester() *PingTester {
	return &PingTester{}
}

// NormalizePingMethod normalizes a ping method string to icmp or tcp
func NormalizePingMethod(method string) string {
	if strings.EqualFold(strings.TrimSpace(method), PingMethodTCP) {
		return PingMethodTCP
	}
	return PingMethodICMP
}

// PingOnce executes a single ping probe against the target IP and returns RTT in milliseconds
func (pt *PingTester) PingOnce(ctx context.Context, ip string, method string, useTLS bool, timeout time.Duration) (float64, error) {
	if NormalizePingMethod(method) == PingMethodTCP {
		return pt.tcpPingOnce(ctx, ip, useTLS, timeout)
	}
	return pt.icmpPingOnce(ctx, ip, timeout)
}

// PingMultiple executes count ping probes sequentially for an IP and computes stability metrics
func (pt *PingTester) PingMultiple(
	ctx context.Context,
	ip string,
	method string,
	useTLS bool,
	count int,
	timeout time.Duration,
	interval time.Duration,
	onProgress func(PingStats),
) PingStats {
	normalizedMethod := NormalizePingMethod(method)
	if count < 1 {
		count = 1
	}

	rtts := make([]float64, 0, count)
	var lastErr string

	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			break
		}

		rtt, err := pt.PingOnce(ctx, ip, normalizedMethod, useTLS, timeout)
		if err != nil {
			lastErr = err.Error()
		} else {
			rtts = append(rtts, rtt)
		}

		if onProgress != nil {
			stats := CalculatePingStats(ip, normalizedMethod, rtts, i+1)
			stats.LastError = lastErr
			onProgress(stats)
		}

		if i < count-1 && interval > 0 {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return CalculatePingStats(ip, normalizedMethod, rtts, i+1)
			case <-timer.C:
			}
		}
	}

	sent := count
	if ctx.Err() != nil && len(rtts) < count {
		// Preserve actual sent count if cancelled mid-way
		sent = len(rtts)
		if lastErr != "" {
			sent++
		}
		if sent == 0 {
			sent = 1
		}
	}

	stats := CalculatePingStats(ip, normalizedMethod, rtts, sent)
	stats.LastError = lastErr
	return stats
}

// CalculatePingStats computes min/avg/max latency, jitter (standard deviation), and packet loss rate
func CalculatePingStats(ip, method string, rtts []float64, sent int) PingStats {
	stats := PingStats{
		IP:         ip,
		Method:     NormalizePingMethod(method),
		Sent:       sent,
		Success:    len(rtts),
		RawSamples: append([]float64(nil), rtts...),
	}

	if sent <= 0 {
		stats.LossRate = 100
		return stats
	}

	if len(rtts) == 0 {
		stats.LossRate = 100
		return stats
	}

	stats.Reachable = true
	stats.LossRate = float64(sent-len(rtts)) / float64(sent) * 100.0
	if stats.LossRate < 0 {
		stats.LossRate = 0
	}

	minVal := rtts[0]
	maxVal := rtts[0]
	sum := 0.0
	for _, v := range rtts {
		if v < minVal {
			minVal = v
		}
		if v > maxVal {
			maxVal = v
		}
		sum += v
	}
	avgVal := sum / float64(len(rtts))

	varianceSum := 0.0
	for _, v := range rtts {
		diff := v - avgVal
		varianceSum += diff * diff
	}
	jitter := math.Sqrt(varianceSum / float64(len(rtts)))

	stats.MinMs = minVal
	stats.AvgMs = avgVal
	stats.MaxMs = maxVal
	stats.JitterMs = jitter
	return stats
}

func (pt *PingTester) tcpPingOnce(ctx context.Context, ip string, useTLS bool, timeout time.Duration) (float64, error) {
	port := "80"
	if useTLS {
		port = "443"
	}

	addr := net.JoinHostPort(ip, port)
	dialer := net.Dialer{Timeout: timeout}

	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, err
	}
	elapsed := float64(time.Since(start).Microseconds()) / 1000.0
	_ = conn.Close()
	return elapsed, nil
}

func (pt *PingTester) icmpPingOnce(ctx context.Context, ip string, timeout time.Duration) (float64, error) {
	timeoutMs := int(timeout.Milliseconds())
	if timeoutMs < 500 {
		timeoutMs = 500
	}
	timeoutSec := int(math.Ceil(timeout.Seconds()))
	if timeoutSec < 1 {
		timeoutSec = 1
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeout+2*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	isIPv6 := strings.Contains(ip, ":")

	switch runtime.GOOS {
	case "windows":
		args := []string{"-n", "1", "-w", strconv.Itoa(timeoutMs)}
		if isIPv6 {
			args = append(args, "-6")
		} else {
			args = append(args, "-4")
		}
		args = append(args, ip)
		cmd = exec.CommandContext(cmdCtx, "ping", args...)
	case "darwin":
		if isIPv6 {
			cmd = exec.CommandContext(cmdCtx, "ping6", "-c", "1", ip)
		} else {
			cmd = exec.CommandContext(cmdCtx, "ping", "-c", "1", "-W", strconv.Itoa(timeoutMs), ip)
		}
	default:
		args := []string{"-c", "1", "-W", strconv.Itoa(timeoutSec)}
		if isIPv6 {
			args = append(args, "-6")
		}
		args = append(args, ip)
		cmd = exec.CommandContext(cmdCtx, "ping", args...)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("icmp ping failed: %w", err)
	}

	rtt, ok := ParsePingOutputRTT(stdout.String())
	if !ok {
		return 0, fmt.Errorf("icmp ping unreachable or no RTT in output")
	}
	return rtt, nil
}

// ParsePingOutputRTT extracts the RTT (ms) from OS ping output in a locale-independent way
func ParsePingOutputRTT(output string) (float64, bool) {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if matches := rttRegex.FindStringSubmatch(trimmed); len(matches) == 2 {
			val, err := strconv.ParseFloat(matches[1], 64)
			if err != nil {
				continue
			}
			// Handle `<1ms` reported on Windows localhost/fast LAN
			if strings.Contains(matches[0], "<") && val <= 1 {
				return 0.5, true
			}
			return val, true
		}
	}
	return 0, false
}
