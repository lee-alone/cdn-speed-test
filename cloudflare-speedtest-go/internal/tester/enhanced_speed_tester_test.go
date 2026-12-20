package tester

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDataCenterRequestHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tester := NewEnhanced(5)
	tester.SetConfig("example.com", "", 0)
	_, _, err := tester.TestDataCenterOnlyContext(ctx, "127.0.0.1", false, 5)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("request did not honor context: %v", err)
	}
}

func TestSpeedOnlyContextCancelsAndExcludesTTFB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.WriteHeader(http.StatusOK)
		if flusher != nil {
			flusher.Flush()
		}
		// Simulate slow TTFB before the first body byte arrives.
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		buf := make([]byte, 32*1024)
		for {
			select {
			case <-r.Context().Done():
				return
			default:
				if _, err := w.Write(buf); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(15 * time.Millisecond)
			}
		}
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port := u.Port()
	if port == "" {
		t.Fatal("missing test server port")
	}

	tester := NewEnhanced(3)
	// Reuse PerformSpeedTestContext directly with slow TTFB reader check plus cancellation.
	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()
	req, err := http.NewRequestWithContext(reqCtx, "GET", srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	// Measure 0.25s after first byte; if TTFB (0.3s) were counted, this would fail with no data.
	start := time.Now()
	res, err := tester.performSpeedTestContext(context.Background(), reqCtx, cancelReq, resp.Body, 2, 0.25)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected clean measurement after slow TTFB, got %v", err)
	}
	speedVal, parseErr := strconv.ParseFloat(strings.TrimSpace(res.Speed), 64)
	if parseErr != nil || speedVal <= 0 {
		t.Fatalf("expected positive speed, got %q (err=%v)", res.Speed, parseErr)
	}
	if elapsed < 450*time.Millisecond {
		t.Fatalf("duration timer started before first byte (elapsed=%v)", elapsed)
	}

	// Verify immediate cancellation of an active download.
	cCtx, cCancel := context.WithCancel(context.Background())
	req2, _ := http.NewRequestWithContext(cCtx, "GET", srv.URL, nil)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cCancel()
	}()
	if _, err := tester.performSpeedTestContext(cCtx, cCtx, cCancel, resp2.Body, 2, 5); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	_ = port
}

func TestCreateHTTPClientEnablesHTTP2AndBuffers(t *testing.T) {
	tester := NewEnhanced(5)
	tester.SetConfig("example.com", "test.bin", 10)
	client := tester.createHTTPClient(true, 5, 0)
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", client.Transport)
	}
	if !tr.ForceAttemptHTTP2 {
		t.Fatal("expected ForceAttemptHTTP2 to be true")
	}
	if tr.ReadBufferSize < 256*1024 {
		t.Fatalf("expected enlarged ReadBufferSize, got %d", tr.ReadBufferSize)
	}
	if tr.WriteBufferSize < 64*1024 {
		t.Fatalf("expected enlarged WriteBufferSize, got %d", tr.WriteBufferSize)
	}
	if tr.TLSHandshakeTimeout != 5*time.Second {
		t.Fatalf("expected TLSHandshakeTimeout=5s, got %v", tr.TLSHandshakeTimeout)
	}
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.ServerName != "example.com" {
		t.Fatalf("unexpected TLSClientConfig: %+v", tr.TLSClientConfig)
	}
}

func TestPerformSpeedTestExcludesWarmupFromSteadySpeed(t *testing.T) {
	// Total measureDuration = 1.6s -> warmupDuration = min(2s, 1.6/3s) ≈ 533ms.
	// Send tiny bytes during warm-up, then sustained high throughput afterwards.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.WriteHeader(http.StatusOK)
		tiny := make([]byte, 1024)
		for range 6 {
			_, _ = w.Write(tiny)
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-time.After(100 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		big := make([]byte, 64*1024)
		for {
			select {
			case <-r.Context().Done():
				return
			default:
				if _, err := w.Write(big); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}))
	defer srv.Close()

	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(reqCtx, "GET", srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	tester := NewEnhanced(3)
	res, samples, err := tester.performSpeedTestCore(context.Background(), reqCtx, cancel, resp.Body, 2, 1.6, true, "test-ip")
	if err != nil {
		t.Fatalf("performSpeedTestCore failed: %v", err)
	}
	speedVal, err := strconv.ParseFloat(strings.TrimSpace(res.Speed), 64)
	if err != nil {
		t.Fatalf("invalid speed %q: %v", res.Speed, err)
	}
	// Steady phase pushes ~6.4 MB/s (~51 Mbps), far higher than the 0.08 Mbps warm-up.
	if speedVal < 20 {
		t.Fatalf("expected steady-state speed >= 20 Mbps after warm-up exclusion, got %.2f Mbps (samples=%d)", speedVal, len(samples))
	}
	if len(samples) == 0 {
		t.Fatal("expected samples when collectSamples=true")
	}
}

func TestApplyDownloadHeadersSetsRefererForCloudflareSpeed(t *testing.T) {
	reqCF, _ := http.NewRequest("GET", "https://127.0.0.1/__down?bytes=100000000", nil)
	applyDownloadHeaders(reqCF, "speed.cloudflare.com")
	if got := reqCF.Header.Get("Referer"); got != "https://speed.cloudflare.com/" {
		t.Fatalf("expected Cloudflare speed Referer, got %q", got)
	}
	if reqCF.Host != "speed.cloudflare.com" || reqCF.Header.Get("Accept-Encoding") != "identity" {
		t.Fatalf("unexpected headers: host=%q enc=%q", reqCF.Host, reqCF.Header.Get("Accept-Encoding"))
	}

	reqOther, _ := http.NewRequest("GET", "https://127.0.0.1/file.iso", nil)
	applyDownloadHeaders(reqOther, "cloudflaremirrors.com")
	if got := reqOther.Header.Get("Referer"); got != "" {
		t.Fatalf("expected empty Referer for other domain, got %q", got)
	}
}
