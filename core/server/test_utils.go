//go:build !darwin
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"nekobox_core/internal"
	"nekobox_core/internal/boxbox"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"nekobox_core/speedtest"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

var testCtx context.Context
var cancelTests context.CancelFunc
var SpTQuerier SpeedTestResultQuerier
var URLReporter URLTestReporter
var CountryResults CountryTestResults

const URLTestTimeout = 3 * time.Second
const FetchServersTimeout = 8 * time.Second
const MaxConcurrentTests = 100

type URLTestResult struct {
	Duration time.Duration
	Tag      string
	Error    error
}

type URLTestReporter struct {
	results []*URLTestResult
	mu      sync.Mutex
}

func (u *URLTestReporter) AddResult(result *URLTestResult) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.results = append(u.results, result)
}

func (u *URLTestReporter) Results() []*URLTestResult {
	u.mu.Lock()
	defer u.mu.Unlock()
	res := u.results
	u.results = nil
	return res
}

type SpeedTestResult struct {
	Tag           string
	DlSpeed       string
	UlSpeed       string
	Latency       int32
	ServerName    string
	ServerCountry string
	Error         error
	Cancelled     bool
}

type SpeedTestResultQuerier struct {
	isRunning bool
	current   SpeedTestResult
	mu        sync.RWMutex
}

func (s *SpeedTestResultQuerier) Result() (SpeedTestResult, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current, s.isRunning
}

func (s *SpeedTestResultQuerier) storeResult(result *SpeedTestResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = *result
}

func (s *SpeedTestResultQuerier) setIsRunning(isRunning bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.isRunning = isRunning
}

type CountryTestResults struct {
	results []*SpeedTestResult
	mu      sync.Mutex
}

func (c *CountryTestResults) AddResult(result *SpeedTestResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.results = append(c.results, result)
}

func (c *CountryTestResults) Results() []*SpeedTestResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := c.results
	c.results = nil
	return cp
}

func BatchURLTest(ctx context.Context, i *boxbox.Box, outboundTags []string, url string,
	maxConcurrency int, twice bool, timeout time.Duration) []*URLTestResult {
	if timeout <= 0 {
		timeout = URLTestTimeout
	}
	outbounds := service.FromContext[adapter.OutboundManager](i.Context())
	resMap := make(map[string]*URLTestResult)
	resAccess := sync.Mutex{}
	limiter := make(chan struct{}, maxConcurrency)

	wg := &sync.WaitGroup{}
	wg.Add(len(outboundTags))
	for _, tag := range outboundTags {
		select {
		case <-ctx.Done():
			wg.Done()
			resAccess.Lock()
			resMap[tag] = &URLTestResult{
				Duration: 0,
				Error:    errors.New("test aborted"),
			}
			resAccess.Unlock()
		default:
			select {
			case limiter <- struct{}{}:
			case <-ctx.Done():
				wg.Done()
				resAccess.Lock()
				resMap[tag] = &URLTestResult{
					Duration: 0,
					Error:    errors.New("test aborted"),
				}
				resAccess.Unlock()
				continue
			}
			go func(t string) {
				defer wg.Done()
				defer func() { <-limiter }()
				outbound, found := outbounds.Outbound(t)
				if !found {
					resAccess.Lock()
					u := &URLTestResult{
						Tag:   t,
						Error: errors.New("no outbound with tag " + t + " found"),
					}
					resMap[t] = u
					URLReporter.AddResult(u)
					resAccess.Unlock()
					return
				}
				tr := &http.Transport{
					DialContext: func(dialCtx context.Context, network string, addr string) (net.Conn, error) {
						return outbound.DialContext(dialCtx, "tcp", metadata.ParseSocksaddr(addr))
					},
				}
				defer tr.CloseIdleConnections()
				client := &http.Client{
					Transport: tr,
					Timeout:   timeout,
				}
				if twice {
					req, err := http.NewRequestWithContext(ctx, "HEAD", url, nil)
					if err != nil {
						resAccess.Lock()
						u := &URLTestResult{Tag: t, Error: err}
						resMap[t] = u
						URLReporter.AddResult(u)
						resAccess.Unlock()
						return
					}
					resp, err := client.Do(req)
					if err != nil {
						resAccess.Lock()
						u := &URLTestResult{Tag: t, Error: err}
						resMap[t] = u
						URLReporter.AddResult(u)
						resAccess.Unlock()
						return
					}
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
				duration, err := urlTest(ctx, client, url)
				resAccess.Lock()
				u := &URLTestResult{
					Duration: duration,
					Tag:      t,
					Error:    err,
				}
				resMap[t] = u
				URLReporter.AddResult(u)
				resAccess.Unlock()
			}(tag)
		}
	}

	wg.Wait()
	res := make([]*URLTestResult, 0, len(outboundTags))
	for _, tag := range outboundTags {
		res = append(res, resMap[tag])
	}

	return res
}

func urlTest(ctx context.Context, client *http.Client, url string) (time.Duration, error) {
	begin := time.Now()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return time.Since(begin), nil
}

func getNetDialer(dialer func(ctx context.Context, network string, destination metadata.Socksaddr) (net.Conn, error)) func(ctx context.Context, network string, address string) (net.Conn, error) {
	return func(ctx context.Context, network string, address string) (net.Conn, error) {
		return dialer(ctx, network, metadata.ParseSocksaddr(address))
	}
}

func BatchSpeedTest(ctx context.Context, i *boxbox.Box, outboundTags []string, testDl, testUl bool, simpleDL bool, simpleAddress string, timeout time.Duration, countryOnly bool, countryConcurrency int32) []*SpeedTestResult {
	outbounds := service.FromContext[adapter.OutboundManager](i.Context())
	results := make([]*SpeedTestResult, 0)
	var queuer chan struct{}
	wg := &sync.WaitGroup{}
	if countryOnly {
		if countryConcurrency <= 0 {
			countryConcurrency = 5
		}
		queuer = make(chan struct{}, countryConcurrency)
	}

loop_tags:
	for _, tag := range outboundTags {
		select {
		case <-ctx.Done():
			break loop_tags
		default:
		}
		res := new(SpeedTestResult)
		res.Tag = tag
		results = append(results, res)

		outbound, exists := outbounds.Outbound(tag)
		if !exists {
			res.Error = errors.New("no outbound with tag " + tag + " found")
			continue
		}

		var err error
		if countryOnly {
			select {
			case queuer <- struct{}{}:
			case <-ctx.Done():
				break loop_tags
			}
			wg.Add(1)
			go func(res *SpeedTestResult, outbound adapter.Outbound) {
				defer func() { <-queuer }()
				defer wg.Done()
				err := countryTest(ctx, getNetDialer(outbound.DialContext), res)
				if err != nil && !errors.Is(err, context.Canceled) {
					res.Error = err
					fmt.Println("Failed to countryTest with err:", err)
				}
				CountryResults.AddResult(res)
			}(res, outbound)
			continue
		}
		if simpleDL {
			err = simpleDownloadTest(ctx, getNetDialer(outbound.DialContext), res, simpleAddress, timeout)
		} else {
			err = speedTestWithDialer(ctx, getNetDialer(outbound.DialContext), res, testDl, testUl, timeout)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			res.Error = err
			fmt.Println("Failed to speedtest with err:", err)
		}
		if !testDl && !simpleDL {
			res.DlSpeed = ""
		}
		if !testUl {
			res.UlSpeed = ""
		}
	}
	wg.Wait()

	return results
}

type atomicCountWriter struct {
	n atomic.Int64
}

func (w *atomicCountWriter) Write(p []byte) (int, error) {
	w.n.Add(int64(len(p)))
	return len(p), nil
}

func simpleDownloadTest(ctx context.Context, dialer func(ctx context.Context, network string, address string) (net.Conn, error), res *SpeedTestResult, testURL string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = URLTestTimeout
	}
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(dialCtx context.Context, network string, addr string) (net.Conn, error) {
			return dialer(dialCtx, network, addr)
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}

	res.ServerName = "N/A"
	res.ServerCountry = "N/A"

	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()

	counter := &atomicCountWriter{}
	req, err := http.NewRequestWithContext(reqCtx, "GET", testURL, nil)
	if err != nil {
		return err
	}

	done := make(chan error, 1)
	var startNano atomic.Int64
	var latency atomic.Int32

	go func() {
		reqStart := time.Now()
		resp, reqErr := client.Do(req)
		if reqErr != nil {
			done <- reqErr
			return
		}
		defer resp.Body.Close()
		latency.Store(int32(time.Since(reqStart).Milliseconds()))
		startNano.Store(time.Now().UnixNano())
		_, copyErr := io.Copy(counter, resp.Body)
		if copyErr != nil && counter.n.Load() > 0 {
			var netErr net.Error
			if errors.Is(copyErr, context.DeadlineExceeded) || (errors.As(copyErr, &netErr) && netErr.Timeout()) {
				copyErr = nil
			}
		}
		done <- copyErr
	}()

	ticker := time.NewTicker(time.Millisecond * 50)
	defer ticker.Stop()

	SpTQuerier.setIsRunning(true)
	defer SpTQuerier.setIsRunning(false)

	currentRateStr := func() string {
		ns := startNano.Load()
		if ns == 0 {
			return internal.BrateToStr(0)
		}
		return internal.BrateToStr(internal.CalculateBRate(float64(counter.n.Load()), time.Unix(0, ns)))
	}

	for {
		select {
		case workerErr := <-done:
			if workerErr != nil && !errors.Is(workerErr, context.Canceled) {
				res.Error = workerErr
			}
			res.DlSpeed = currentRateStr()
			res.Latency = latency.Load()
			SpTQuerier.storeResult(res)
			return nil
		case <-ctx.Done():
			cancelReq()
			<-done
			res.Cancelled = true
			return ctx.Err()
		case <-ticker.C:
			res.DlSpeed = currentRateStr()
			res.Latency = latency.Load()
			SpTQuerier.storeResult(res)
		}
	}
}

func getSpeedtestServer(ctx context.Context, dialer func(ctx context.Context, network string, address string) (net.Conn, error)) (*speedtest.Server, error) {
	clt := speedtest.New(speedtest.WithUserConfig(&speedtest.UserConfig{
		DialContextFunc: dialer,
		PingMode:        speedtest.HTTP,
		MaxConnections:  8,
	}))
	fetchCtx, cancel := context.WithTimeout(ctx, FetchServersTimeout)
	defer cancel()
	srv, err := clt.FetchServerListContext(fetchCtx)
	if err != nil {
		return nil, err
	}
	srv, err = srv.FindServer(nil)
	if err != nil {
		return nil, err
	}

	if srv.Len() == 0 {
		return nil, errors.New("no server found for speedTest")
	}

	return srv[0], nil
}

func countryTest(ctx context.Context, dialer func(ctx context.Context, network string, address string) (net.Conn, error), res *SpeedTestResult) error {
	srv, err := getSpeedtestServer(ctx, dialer)
	if err != nil {
		return err
	}
	defer srv.Context.CloseIdleConnections()
	res.ServerName = srv.Name
	res.ServerCountry = srv.Country
	res.Latency = int32(srv.Latency.Milliseconds())
	return nil
}

func speedTestWithDialer(ctx context.Context, dialer func(ctx context.Context, network string, address string) (net.Conn, error), res *SpeedTestResult, testDl, testUl bool, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	srv, err := getSpeedtestServer(ctx, dialer)
	if err != nil {
		return err
	}
	defer srv.Context.CloseIdleConnections()
	res.ServerName = srv.Name
	res.ServerCountry = srv.Country

	done := make(chan error, 1)

	SpTQuerier.setIsRunning(true)
	defer SpTQuerier.setIsRunning(false)

	go func() {
		if testDl {
			timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
			dlErr := srv.DownloadTestContext(timeoutCtx)
			cancel()
			if dlErr != nil && !errors.Is(dlErr, context.Canceled) {
				done <- dlErr
				return
			}
		}
		if testUl {
			timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
			ulErr := srv.UploadTestContext(timeoutCtx)
			cancel()
			if ulErr != nil && !errors.Is(ulErr, context.Canceled) {
				done <- ulErr
				return
			}
		}
		done <- nil
	}()

	ticker := time.NewTicker(time.Millisecond * 50)
	defer ticker.Stop()

	for {
		select {
		case workerErr := <-done:
			if workerErr != nil {
				res.Error = workerErr
			}
			res.DlSpeed = internal.BrateToStr(float64(srv.DLSpeed))
			res.UlSpeed = internal.BrateToStr(float64(srv.ULSpeed))
			res.Latency = int32(srv.Latency.Milliseconds())
			SpTQuerier.storeResult(res)
			return nil
		case <-ctx.Done():
			<-done
			res.Cancelled = true
			return ctx.Err()
		case <-ticker.C:
			res.DlSpeed = internal.BrateToStr(srv.Context.GetEWMADownloadRate())
			res.UlSpeed = internal.BrateToStr(srv.Context.GetEWMAUploadRate())
			res.Latency = int32(srv.Latency.Milliseconds())
			SpTQuerier.storeResult(res)
		}
	}
}

type IPInfo struct {
	IP          string `json:"ip"`
	CountryCode string `json:"country_code"`
}

var IPReporter IPTestReporter

const IPTestTimeout = 3 * time.Second
const ipInfoAPI = "https://api.ip2location.io/"

type IPTestResult struct {
	Result IPInfo
	Tag    string
	Error  error
}

type IPTestReporter struct {
	results []*IPTestResult
	mu      sync.Mutex
}

func (u *IPTestReporter) AddResult(result *IPTestResult) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.results = append(u.results, result)
}

func (u *IPTestReporter) Results() []*IPTestResult {
	u.mu.Lock()
	defer u.mu.Unlock()
	res := u.results
	u.results = nil
	return res
}

func BatchIPTest(ctx context.Context, i *boxbox.Box, outboundTags []string, maxConcurrency int, timeout time.Duration) []*IPTestResult {
	if timeout <= 0 {
		timeout = IPTestTimeout
	}
	outbounds := service.FromContext[adapter.OutboundManager](i.Context())
	resMap := make(map[string]*IPTestResult)
	resAccess := sync.Mutex{}
	limiter := make(chan struct{}, maxConcurrency)

	wg := &sync.WaitGroup{}
	wg.Add(len(outboundTags))
	for _, tag := range outboundTags {
		select {
		case <-ctx.Done():
			wg.Done()
			resAccess.Lock()
			resMap[tag] = &IPTestResult{
				Error: errors.New("test aborted"),
			}
			resAccess.Unlock()
		default:
			select {
			case limiter <- struct{}{}:
			case <-ctx.Done():
				wg.Done()
				resAccess.Lock()
				resMap[tag] = &IPTestResult{
					Error: errors.New("test aborted"),
				}
				resAccess.Unlock()
				continue
			}
			go func(t string) {
				defer wg.Done()
				defer func() { <-limiter }()
				outbound, found := outbounds.Outbound(t)
				if !found {
					resAccess.Lock()
					u := &IPTestResult{
						Tag:   t,
						Error: errors.New("no outbound with tag " + t + " found"),
					}
					resMap[t] = u
					IPReporter.AddResult(u)
					resAccess.Unlock()
					return
				}
				tr := &http.Transport{
					DisableKeepAlives: true,
					DialContext: func(dialCtx context.Context, network string, addr string) (net.Conn, error) {
						return outbound.DialContext(dialCtx, "tcp", metadata.ParseSocksaddr(addr))
					},
				}
				defer tr.CloseIdleConnections()
				client := &http.Client{
					Transport: tr,
					Timeout:   timeout,
				}
				resp, err := ipTest(ctx, client)
				resAccess.Lock()
				u := &IPTestResult{
					Result: resp,
					Tag:    t,
					Error:  err,
				}
				resMap[t] = u
				IPReporter.AddResult(u)
				resAccess.Unlock()
			}(tag)
		}
	}

	wg.Wait()
	res := make([]*IPTestResult, 0, len(outboundTags))
	for _, tag := range outboundTags {
		res = append(res, resMap[tag])
	}

	return res
}

func ipTest(ctx context.Context, client *http.Client) (IPInfo, error) {
	var res IPInfo
	req, err := http.NewRequestWithContext(ctx, "GET", ipInfoAPI, nil)
	if err != nil {
		return res, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return res, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return res, err
	}
	err = json.Unmarshal(data, &res)
	if err != nil {
		return res, err
	}
	return res, nil
}
