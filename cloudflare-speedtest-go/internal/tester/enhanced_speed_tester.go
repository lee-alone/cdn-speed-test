package tester

import (
	"cloudflare-speedtest/pkg/models"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SpeedSample represents a speed measurement sample
type SpeedSample struct {
	Timestamp time.Time `json:"timestamp"`
	Speed     float64   `json:"speed"`    // Speed in Mbps
	Bytes     int64     `json:"bytes"`    // Bytes downloaded at this point
	Duration  float64   `json:"duration"` // Duration in seconds
}

type DataCenterHTTPError struct{ StatusCode int }

func (e *DataCenterHTTPError) Error() string {
	return fmt.Sprintf("机房查询返回 HTTP %d", e.StatusCode)
}

// EnhancedSpeedTester provides advanced speed testing with sliding window algorithm
type EnhancedSpeedTester struct {
	client     *http.Client
	domain     string
	filePath   string
	timeout    time.Duration
	sampleRate time.Duration // How often to take samples
	windowSize int           // Number of samples in sliding window
	mu         sync.Mutex    // Protect concurrent access
}

// NewEnhanced creates a new enhanced speed tester
func NewEnhanced(timeout int) *EnhancedSpeedTester {
	return &EnhancedSpeedTester{
		timeout:    time.Duration(timeout) * time.Second,
		sampleRate: 500 * time.Millisecond, // Sample every 500ms
		windowSize: 4,                      // 2s sliding window for steady peak tracking
	}
}

// SetConfig sets the test configuration
func (est *EnhancedSpeedTester) SetConfig(domain, filePath string, downloadTime float64) {
	est.mu.Lock()
	defer est.mu.Unlock()

	est.domain = domain
	est.filePath = filePath
}

// TestDataCenterOnly tests only the data center information (for concurrent phase)
func (est *EnhancedSpeedTester) TestDataCenterOnly(ip string, useTLS bool, timeout int) (string, float64, error) {
	return est.TestDataCenterOnlyContext(context.Background(), ip, useTLS, timeout)
}

// TestDataCenterOnlyContext allows search cancellation to abort active requests.
func (est *EnhancedSpeedTester) TestDataCenterOnlyContext(ctx context.Context, ip string, useTLS bool, timeout int) (string, float64, error) {
	protocol := "http"
	port := "80"
	if useTLS {
		protocol = "https"
		port = "443"
	}

	// Handle IPv6 addresses
	if strings.Contains(ip, ":") {
		ip = "[" + ip + "]"
	}

	url := fmt.Sprintf("%s://%s:%s/cdn-cgi/trace", protocol, ip, port)

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", -1, fmt.Errorf("failed to create request: %w", err)
	}

	domain, _ := est.getTarget()
	req.Host = domain
	req.Header.Set("Host", domain)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Cache-Control", "no-cache")

	client := est.createHTTPClient(useTLS, timeout, timeout)
	defer client.CloseIdleConnections()
	// A redirect must not silently identify a different IP's datacenter.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", -1, fmt.Errorf("failed to get datacenter info: %w", err)
	}
	defer resp.Body.Close()

	latency := time.Since(start).Seconds() * 1000 // Convert to milliseconds

	if resp.StatusCode != 200 {
		return "", latency, &DataCenterHTTPError{StatusCode: resp.StatusCode}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil {
		return "", latency, fmt.Errorf("failed to read response: %w", err)
	}

	// Parse response to find colo
	lines := strings.Split(string(body), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "colo=") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) > 1 {
				datacenter := strings.TrimSpace(parts[1])
				return datacenter, latency, nil
			}
		}
	}

	return "", latency, fmt.Errorf("no datacenter info found")
}

// TestSpeedOnly tests only the download speed (for serial phase)
func (est *EnhancedSpeedTester) TestSpeedOnly(ip string, useTLS bool, timeout int, downloadTime float64) (*models.SpeedTestResult, error) {
	return est.TestSpeedOnlyContext(context.Background(), ip, useTLS, timeout, downloadTime)
}

func (est *EnhancedSpeedTester) getTarget() (domain, filePath string) {
	est.mu.Lock()
	defer est.mu.Unlock()
	return est.domain, est.filePath
}

func applyDownloadHeaders(req *http.Request, domain string) {
	req.Host = domain
	req.Header.Set("Host", domain)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Cache-Control", "no-cache")
	if strings.EqualFold(domain, "speed.cloudflare.com") {
		req.Header.Set("Referer", "https://speed.cloudflare.com/")
	}
}

func (est *EnhancedSpeedTester) openDownloadResponse(
	ctx context.Context,
	ip string,
	useTLS bool,
	timeout int,
) (*http.Client, *http.Response, context.Context, context.CancelFunc, error) {
	domain, filePath := est.getTarget()
	protocol := "http"
	port := "80"
	if useTLS {
		protocol = "https"
		port = "443"
	}

	// Handle IPv6 addresses
	host := ip
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}

	url := fmt.Sprintf("%s://%s:%s/%s", protocol, host, port, filePath)

	reqCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(reqCtx, "GET", url, nil)
	if err != nil {
		cancel()
		return nil, nil, nil, nil, fmt.Errorf("failed to create download request: %w", err)
	}

	applyDownloadHeaders(req, domain)

	client := est.createHTTPClient(useTLS, timeout, 0)
	// Never follow a redirect to a different host/IP resolved by default DNS.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if tr, ok := client.Transport.(*http.Transport); ok && timeout > 0 {
		tr.ResponseHeaderTimeout = time.Duration(timeout) * time.Second
	}

	resp, err := client.Do(req)
	if err != nil {
		cancel()
		client.CloseIdleConnections()
		if ctx.Err() != nil {
			return nil, nil, nil, nil, ctx.Err()
		}
		return nil, nil, nil, nil, fmt.Errorf("failed to start download: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		client.CloseIdleConnections()
		return nil, nil, nil, nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	return client, resp, reqCtx, cancel, nil
}

// TestSpeedOnlyContext tests download speed while honoring ctx cancellation,
// preventing redirects off the target IP, and excluding TTFB and TCP slow-start
// warm-up from the steady-state speed calculation.
func (est *EnhancedSpeedTester) TestSpeedOnlyContext(ctx context.Context, ip string, useTLS bool, timeout int, downloadTime float64) (*models.SpeedTestResult, error) {
	client, resp, reqCtx, cancel, err := est.openDownloadResponse(ctx, ip, useTLS, timeout)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	defer cancel()
	defer resp.Body.Close()

	result, _, err := est.performSpeedTestCore(ctx, reqCtx, cancel, resp.Body, timeout, downloadTime, false, ip)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("speed test failed: %w", err)
	}

	return result, nil
}

// performSpeedTest performs the actual speed test with sliding window algorithm
func (est *EnhancedSpeedTester) performSpeedTest(reader io.Reader, downloadTime float64) (*models.SpeedTestResult, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	return est.performSpeedTestContext(context.Background(), ctx, cancel, reader, 0, downloadTime)
}

func (est *EnhancedSpeedTester) performSpeedTestContext(
	parentCtx context.Context,
	reqCtx context.Context,
	cancelReq context.CancelFunc,
	reader io.Reader,
	ttfbTimeout int,
	downloadTime float64,
) (*models.SpeedTestResult, error) {
	result, _, err := est.performSpeedTestCore(parentCtx, reqCtx, cancelReq, reader, ttfbTimeout, downloadTime, false, "")
	return result, err
}

func (est *EnhancedSpeedTester) performSpeedTestCore(
	parentCtx context.Context,
	reqCtx context.Context,
	cancelReq context.CancelFunc,
	reader io.Reader,
	ttfbTimeout int,
	downloadTime float64,
	collectSamples bool,
	label string,
) (*models.SpeedTestResult, []SpeedSample, error) {
	measureDuration := time.Duration(downloadTime * float64(time.Second))
	if measureDuration <= 0 {
		measureDuration = 5 * time.Second
	}
	warmupDuration := min(2*time.Second, measureDuration/3)
	if measureDuration < 1500*time.Millisecond {
		warmupDuration = 0
	}

	var durationDone atomic.Bool
	var firstByteTimedOut atomic.Bool
	var stopTimer *time.Timer
	var ttfbTimer *time.Timer
	if ttfbTimeout > 0 {
		ttfbTimer = time.AfterFunc(time.Duration(ttfbTimeout)*time.Second, func() {
			firstByteTimedOut.Store(true)
			cancelReq()
		})
	}
	defer func() {
		if ttfbTimer != nil {
			ttfbTimer.Stop()
		}
		if stopTimer != nil {
			stopTimer.Stop()
		}
	}()

	totalBytes := int64(0)
	var allSamples []SpeedSample
	windowSamples := make([]SpeedSample, 0, est.windowSize+1)
	peakSpeed := 0.0
	chunk := make([]byte, 65536) // 64KB reusable buffer
	var startTime time.Time      // Set after first data chunk
	var lastSampleTime time.Time
	firstChunkReceived := false
	steadyStarted := false
	var steadyStartTime time.Time
	var steadyBaseBytes int64
	endReason := "loop"

	for {
		if parentCtx.Err() != nil {
			return nil, allSamples, parentCtx.Err()
		}
		if durationDone.Load() {
			endReason = "timer"
			break
		}

		n, err := reader.Read(chunk)
		now := time.Now()
		if n > 0 {
			totalBytes += int64(n)

			// Start both speed measurement and duration timer only after first byte arrives (exclude TTFB).
			if !firstChunkReceived {
				if ttfbTimer != nil {
					ttfbTimer.Stop()
				}
				startTime = now
				lastSampleTime = startTime
				firstChunkReceived = true
				stopTimer = time.AfterFunc(measureDuration, func() {
					durationDone.Store(true)
					cancelReq()
				})
				if warmupDuration == 0 {
					steadyStarted = true
					steadyStartTime = now
					steadyBaseBytes = 0
				}
			} else if !steadyStarted && now.Sub(startTime) >= warmupDuration {
				// Record baseline right after warm-up ends so subsequent bytes reflect steady-state throughput.
				steadyStarted = true
				steadyStartTime = now
				steadyBaseBytes = totalBytes
			}
		}

		if err == io.EOF {
			endReason = "eof"
			break
		}
		if err != nil {
			if durationDone.Load() && firstChunkReceived {
				endReason = "timer"
				break
			}
			if parentCtx.Err() != nil {
				return nil, allSamples, parentCtx.Err()
			}
			if firstByteTimedOut.Load() {
				return nil, allSamples, fmt.Errorf("timeout waiting for first byte")
			}
			if reqCtx.Err() != nil {
				return nil, allSamples, reqCtx.Err()
			}
			return nil, allSamples, fmt.Errorf("error reading data: %w", err)
		}

		// Take sample if enough time has passed
		if firstChunkReceived && now.Sub(lastSampleTime) >= est.sampleRate {
			elapsed := now.Sub(startTime).Seconds()
			if elapsed > 0 {
				currentSpeed := (float64(totalBytes) * 8) / (elapsed * 1000000)
				sample := SpeedSample{
					Timestamp: now,
					Speed:     currentSpeed,
					Bytes:     totalBytes,
					Duration:  elapsed,
				}
				if collectSamples {
					allSamples = append(allSamples, sample)
				}
				windowSamples = append(windowSamples, sample)
				if len(windowSamples) > est.windowSize {
					windowSamples = windowSamples[1:]
				}

				windowedSpeed := est.calculateWindowedSpeed(windowSamples)
				if windowedSpeed > peakSpeed {
					peakSpeed = windowedSpeed
				}
				lastSampleTime = now
			}
		}
	}

	if !firstChunkReceived {
		return nil, allSamples, fmt.Errorf("no data received")
	}

	totalDuration := time.Since(startTime).Seconds()
	finalSpeed := 0.0
	measuredBytes := totalBytes
	measuredDuration := totalDuration
	if steadyStarted {
		if steadyElapsed := time.Since(steadyStartTime).Seconds(); steadyElapsed >= 0.25 {
			measuredBytes = totalBytes - steadyBaseBytes
			measuredDuration = steadyElapsed
		}
	}
	if measuredDuration > 0 && measuredBytes > 0 {
		finalSpeed = (float64(measuredBytes) * 8) / (measuredDuration * 1000000)
	}
	if label != "" {
		fmt.Printf("Speed test [%s] ended by %s: total=%.2fMB/%.2fs, steady=%.2fMB/%.2fs, speed=%.2fMbps, peak=%.2fMbps\n",
			label, endReason,
			float64(totalBytes)/(1024*1024), totalDuration,
			float64(measuredBytes)/(1024*1024), measuredDuration,
			finalSpeed, peakSpeed,
		)
	}

	return &models.SpeedTestResult{
		Status:    "已完成",
		Speed:     fmt.Sprintf("%.2f", finalSpeed),
		PeakSpeed: peakSpeed,
	}, allSamples, nil
}

// calculateWindowedSpeed calculates the average speed using sliding window
func (est *EnhancedSpeedTester) calculateWindowedSpeed(samples []SpeedSample) float64 {
	if len(samples) == 0 {
		return 0
	}

	if len(samples) == 1 {
		return samples[0].Speed
	}

	// Calculate speed based on the difference between first and last sample in window
	first := samples[0]
	last := samples[len(samples)-1]

	bytesDiff := last.Bytes - first.Bytes
	timeDiff := last.Duration - first.Duration

	if timeDiff > 0 && bytesDiff > 0 {
		return (float64(bytesDiff) * 8) / (timeDiff * 1000000)
	}

	// Fallback to simple average
	total := 0.0
	for _, sample := range samples {
		total += sample.Speed
	}
	return total / float64(len(samples))
}

// createHTTPClient creates an HTTP client with proper configuration
// connectTimeout: timeout for establishing connection
// totalTimeout: timeout for the entire request (0 for no timeout/infinite)
func (est *EnhancedSpeedTester) createHTTPClient(useTLS bool, connectTimeout int, totalTimeout int) *http.Client {
	dialTimeout := time.Duration(connectTimeout) * time.Second
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:   true,
		DisableKeepAlives:   false,
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: dialTimeout,
		ReadBufferSize:      256 * 1024,
		WriteBufferSize:     64 * 1024,
	}

	// Configure TLS if needed
	if useTLS {
		domain, _ := est.getTarget()
		transport.TLSClientConfig = &tls.Config{
			InsecureSkipVerify: true,
			ServerName:         domain,
		}
	}

	return &http.Client{
		Timeout:   time.Duration(totalTimeout) * time.Second,
		Transport: transport,
	}
}

// TestSpeedWithSamples tests speed and returns detailed samples (for analysis)
func (est *EnhancedSpeedTester) TestSpeedWithSamples(ip string, useTLS bool, timeout int, downloadTime float64) (*models.SpeedTestResult, []SpeedSample, error) {
	ctx := context.Background()
	client, resp, reqCtx, cancel, err := est.openDownloadResponse(ctx, ip, useTLS, timeout)
	if err != nil {
		return nil, nil, err
	}
	defer client.CloseIdleConnections()
	defer cancel()
	defer resp.Body.Close()

	result, samples, err := est.performSpeedTestCore(ctx, reqCtx, cancel, resp.Body, timeout, downloadTime, true, ip)
	if err != nil {
		return nil, nil, fmt.Errorf("speed test failed: %w", err)
	}

	return result, samples, nil
}
