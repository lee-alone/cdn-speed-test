package tester

import (
	"cloudflare-speedtest/pkg/models"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type IPBatchSource func(context.Context, int) ([]string, error)

// RunSelected searches beyond the first sampling round until ExpectedServers is
// validated or the source ends. Ping feeds a bounded HTTP queue; long ping
// pauses both stages so their traffic does not overlap stability measurements.
func (pw *PingWorkflow) RunSelected(ctx context.Context, cfg PingWorkflowConfig, next IPBatchSource, cb PingWorkflowCallbacks) ([]*models.SpeedTestResult, error) {
	if (cb.CheckDataCenter == nil && cb.CheckDataCenterContext == nil) || cb.FilterDataCenter == nil || next == nil {
		return nil, fmt.Errorf("selected datacenter search requires a source and datacenter callbacks")
	}
	target := cfg.ExpectedServers
	if target < 1 {
		target = 3
	}
	roundSize := cfg.InitialPingCount
	if roundSize < 1 {
		roundSize = 100
	}
	workers := max(1, cfg.ConcurrentWorkers)
	probes := max(1, cfg.InitialPingProbes)
	longCount := cfg.LongPingCount
	if longCount < 1 {
		longCount = 20
	}
	interval := cfg.LongPingInterval
	if interval <= 0 {
		interval = 300 * time.Millisecond
	}
	validationSize := cfg.LongPingCandidates
	if validationSize < 1 {
		validationSize = 6
	}
	searchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	feedback := func(ip string, outcome CandidateFeedback) {
		if searchCtx.Err() == nil && cb.OnCandidateFeedback != nil {
			cb.OnCandidateFeedback(ip, outcome)
		}
	}
	// Serialize progress and publish immutable snapshots, including callbacks
	// issued concurrently by initial ping and datacenter workers.
	var callbackMu sync.Mutex
	publish := func(res *models.SpeedTestResult) {
		if cb.OnResultUpdate == nil {
			return
		}
		copyRes := *res
		callbackMu.Lock()
		defer callbackMu.Unlock()
		cb.OnResultUpdate(&copyRes)
	}
	var scanned, checked, qualified atomic.Int64
	progress := func() {
		if cb.OnPhaseChange == nil {
			return
		}
		callbackMu.Lock()
		defer callbackMu.Unlock()
		cb.OnPhaseChange("datacenter_search", fmt.Sprintf("指定机房搜索：初筛 %d，机房查询 %d，合格 %d/%d", scanned.Load(), checked.Load(), qualified.Load(), target), int(qualified.Load()), target)
	}
	reachable := make(chan *models.SpeedTestResult, 10)
	matched := make(chan *models.SpeedTestResult, 20)
	sourceErrors := make(chan error, 1)
	recordError := func(err error) {
		select {
		case sourceErrors <- err:
		default:
		}
	}
	var traffic sync.RWMutex
	var producer sync.WaitGroup
	producer.Add(1)
	go func() {
		defer producer.Done()
		defer close(reachable)
		seen := make(map[string]bool)
		roundRemaining := roundSize
		for searchCtx.Err() == nil {
			// Draw only the next ping batch so HTTP feedback can influence
			// sampling without waiting for a whole preselected round to drain.
			ips, err := next(searchCtx, min(10, roundRemaining))
			if err != nil {
				recordError(err)
				return
			}
			if len(ips) == 0 {
				return
			}
			roundRemaining -= len(ips)
			if roundRemaining <= 0 {
				roundRemaining = roundSize
			}
			fresh := make([]string, 0, len(ips))
			for _, ip := range ips {
				if !seen[ip] {
					seen[ip] = true
					fresh = append(fresh, ip)
				}
			}
			if len(fresh) == 0 {
				recordError(fmt.Errorf("地址来源未提供新 IP，已停止重复扫描"))
				return
			}
			for start := 0; start < len(fresh); start += 10 {
				if searchCtx.Err() != nil {
					return
				}
				traffic.RLock()
				results := pw.runInitialPing(searchCtx, fresh[start:min(start+10, len(fresh))], cfg, workers, probes, PingWorkflowCallbacks{OnResultUpdate: func(res *models.SpeedTestResult) {
					if searchCtx.Err() != nil {
						return
					}
					scanned.Add(1)
					publish(res)
					progress()
				}})
				traffic.RUnlock()
				SortPingResults(results)
				for _, res := range results {
					if res.PingSuccess == 0 {
						feedback(res.IP, CandidateUnavailable)
						continue
					}
					select {
					case reachable <- res:
					case <-searchCtx.Done():
						return
					}
				}
			}
		}
	}()
	// Space actual launches rather than buffering ticker tokens during long ping.
	// The first request after a pause may start immediately; the next waits 500ms.
	var requestMu sync.Mutex
	var nextRequest time.Time
	waitRequest := func() bool {
		requestMu.Lock()
		defer requestMu.Unlock()
		if delay := time.Until(nextRequest); delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-searchCtx.Done():
				return false
			}
		}
		if searchCtx.Err() != nil {
			return false
		}
		nextRequest = time.Now().Add(500 * time.Millisecond)
		return true
	}
	var httpWorkers sync.WaitGroup
	for i := 0; i < min(2, workers); i++ {
		httpWorkers.Add(1)
		go func() {
			defer httpWorkers.Done()
			for {
				var res *models.SpeedTestResult
				select {
				case <-searchCtx.Done():
					return
				case item, ok := <-reachable:
					if !ok {
						return
					}
					res = item
				}
				traffic.RLock()
				if !waitRequest() {
					traffic.RUnlock()
					return
				}
				var dc string
				var err error
				if cb.CheckDataCenterContext != nil {
					dc, err = cb.CheckDataCenterContext(searchCtx, res.IP)
				} else {
					dc, err = cb.CheckDataCenter(res.IP)
				}
				traffic.RUnlock()
				if searchCtx.Err() != nil {
					return
				}
				checked.Add(1)
				res.Phase = "datacenter_filter"
				match := false
				if err != nil {
					res.Status = "机房查询失败"
					feedback(res.IP, CandidateUnavailable)
				} else if dc == "" {
					res.Status = "机房未知"
					feedback(res.IP, CandidateUnavailable)
				} else {
					res.DataCenter = dc
					if cb.FriendlyDCName != nil {
						res.DataCenter = cb.FriendlyDCName(dc)
					}
					match = cb.FilterDataCenter(dc)
					if match {
						res.Status = "区域符合"
						feedback(res.IP, CandidateMatch)
					} else {
						res.Status = "区域不符"
						feedback(res.IP, CandidateMismatch)
					}
				}
				publish(res)
				progress()
				var statusErr *DataCenterHTTPError
				if errors.As(err, &statusErr) && statusErr.StatusCode == 429 {
					recordError(fmt.Errorf("收到 HTTP 429 限流，已停止搜索并保留合格节点"))
					cancel()
					return
				}
				if match {
					select {
					case matched <- res:
					case <-searchCtx.Done():
						return
					}
				}
			}
		}()
	}
	finished := make(chan struct{})
	go func() {
		producer.Wait()
		httpWorkers.Wait()
		close(matched)
		close(finished)
	}()
	var winners []*models.SpeedTestResult
	pending := make([]*models.SpeedTestResult, 0, min(validationSize, target))
	validate := func() {
		if len(pending) == 0 || searchCtx.Err() != nil {
			return
		}
		traffic.Lock()
		if cb.OnPhaseChange != nil {
			callbackMu.Lock()
			cb.OnPhaseChange("long_ping", fmt.Sprintf("指定机房长 Ping 验证 %d 个候选；已合格 %d/%d", len(pending), qualified.Load(), target), int(qualified.Load()), target)
			callbackMu.Unlock()
		}
		results := pw.runLongPing(searchCtx, pending, cfg, longCount, interval, PingWorkflowCallbacks{OnResultUpdate: func(res *models.SpeedTestResult) {
			copyRes := *res
			if copyRes.Status == "Ping完成" {
				copyRes.Status = "待确认"
			}
			publish(&copyRes)
		}, OnPhaseChange: func(phase, message string, current, total int) {
			if cb.OnPhaseChange == nil {
				return
			}
			callbackMu.Lock()
			defer callbackMu.Unlock()
			cb.OnPhaseChange("long_ping", fmt.Sprintf("指定机房长 Ping 验证 %d/%d；已合格 %d/%d", current, total, qualified.Load(), target), int(qualified.Load()), target)
		}})
		traffic.Unlock()
		for _, res := range results {
			res.Phase = "long_ping"
			if searchCtx.Err() == nil && res.PingSuccess == longCount && res.PingSent == longCount {
				res.Phase = "ping_done"
				res.Status = "Ping完成"
				winners = append(winners, res)
				qualified.Add(1)
			} else if searchCtx.Err() != nil {
				res.Status = "测试已停止"
			} else {
				res.Status = "无效"
				feedback(res.IP, CandidateValidationFailed)
			}
			publish(res)
		}
		pending = pending[:0]
		progress()
	}
	progress()
search:
	for len(winners) < target {
		select {
		case <-searchCtx.Done():
			break search
		case res, ok := <-matched:
			if !ok {
				validate()
				break search
			}
			pending = append(pending, res)
			if len(pending) >= min(validationSize, target-len(winners)) {
				validate()
			}
		}
	}
	cancel()
	<-finished
	SortPingResults(winners)
	for i, res := range winners {
		res.Rank = i + 1
		publish(res)
	}
	if ctx.Err() != nil {
		return winners, ctx.Err()
	}
	if len(winners) >= target {
		return winners, nil
	}
	select {
	case err := <-sourceErrors:
		return winners, err
	default:
		return winners, nil
	}
}
