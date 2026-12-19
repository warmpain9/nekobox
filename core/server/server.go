//go:build !darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"nekobox_core/gen"
	"nekobox_core/internal"
	"nekobox_core/internal/boxbox"
	"nekobox_core/internal/boxmain"
	"nekobox_core/internal/process"
	"nekobox_core/internal/wg"

	//	"nekobox_core/internal/sys"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/shlex"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/service"
)

// server is used to implement myservice.MyServiceServer.
type server struct {
}

// To returns a pointer to the given value.
func To[T any](v T) *T {
	return &v
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		return false
	}
	return !info.IsDir()
}

func (s *server) IsSupported(ctx context.Context, in *gen.Type) (*gen.Supported, error) {
	out := new(gen.Supported)
	ok := true
	if in.Type == "naive" {
		ok = CheckNaive()
	}
	out.Ok = ok
	return out, nil
}

func (s *server) CacheHTTP(ctx context.Context, in *gen.CacheURLRequest) (*gen.CacheURLResult_, error) {
	out := new(gen.CacheURLResult_)
	var exists bool
	out.FilePath = internal.CacheHttpBool(in.HTTPURL, in.UseDefaultOutbound, &exists)
	out.Exists = exists
	return out, nil
}

var testCtxMu sync.Mutex

func getTestCtx() context.Context {
	testCtxMu.Lock()
	defer testCtxMu.Unlock()
	return testCtx
}

func resetTestCtx() {
	testCtxMu.Lock()
	defer testCtxMu.Unlock()
	if cancelTests != nil {
		cancelTests()
	}
	testCtx, cancelTests = context.WithCancel(context.Background())
}

func isElevatedExtraProcessDisallowed(targetAbs string) bool {
	base := strings.ToLower(filepath.Base(targetAbs))
	switch base {
	case "nekobox_core", "nekobox_core.exe", "updater", "updater.exe", "nekobox", "nekobox.exe":
		return true
	}
	return false
}

func (s *server) Start(ctx context.Context, in *gen.LoadConfigReq) (*gen.ErrorResp, error) {
	out := new(gen.ErrorResp)
	internal.InstanceMu.Lock()
	defer internal.InstanceMu.Unlock()

	if internal.BoxInstance != nil {
		out.Error = "instance already started"
		return out, nil
	}
	var err error

	defer func() {
		if err != nil {
			out.Error = err.Error()
			if internal.ExtraProcess != nil {
				internal.ExtraProcess.Stop()
				internal.ExtraProcess = nil
			}
			internal.BoxInstance = nil
			internal.InstanceCancel = nil
			_ = internal.ResetSystemProxy()
		}
	}()

	if internal.Debug {
		log.Println("Start:", in.CoreConfig)
	}

	if in.NeedExtraProcess {
		elevated, _ := isElevated()
		if elevated && os.Getenv("NEKOBOX_ALLOW_ELEVATED_EXTRA_PROCESS") != "1" {
			exePath, exeErr := os.Executable()
			exeDir := filepath.Clean(filepath.Dir(exePath))
			if resolvedDir, evalErr := filepath.EvalSymlinks(exeDir); evalErr == nil {
				exeDir = resolvedDir
			}
			targetAbs, pathErr := filepath.Abs(in.ExtraProcessPath)
			if resolvedTarget, evalErr := filepath.EvalSymlinks(targetAbs); evalErr == nil {
				targetAbs = resolvedTarget
			}
			rel, relErr := filepath.Rel(exeDir, targetAbs)
			if exeErr != nil || pathErr != nil || relErr != nil || rel == ".." ||
				strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) ||
				isElevatedExtraProcessDisallowed(targetAbs) {
				err = E.New("refusing to launch untrusted extra process with elevated privileges")
				return out, nil
			}
		}

		args, e := shlex.Split(in.GetExtraProcessArgs_())
		if e != nil {
			err = E.Cause(e, "Failed to parse args")
			return out, nil
		}
		if in.ExtraProcessConf != "" {
			confDir := filepath.Clean(in.ExtraProcessConfDir)
			dirInfo, statErr := os.Lstat(confDir)
			if statErr != nil || !dirInfo.IsDir() || (dirInfo.Mode()&os.ModeSymlink != 0) {
				err = E.New("invalid extra_process_conf_dir")
				return out, nil
			}
			extraConfPath := filepath.Join(confDir, "extra.conf")
			if linfo, lerr := os.Lstat(extraConfPath); lerr == nil && (linfo.Mode()&os.ModeSymlink != 0) {
				err = E.New("refusing to overwrite symlink extra.conf")
				return out, nil
			}
			f, e := os.OpenFile(extraConfPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if e != nil {
				err = E.Cause(e, "Failed to open extra.conf")
				return out, nil
			}
			_, e = f.WriteString(in.ExtraProcessConf)
			closeErr := f.Close()
			if e != nil {
				err = E.Cause(e, "Failed to write extra.conf")
				return out, nil
			}
			if closeErr != nil {
				err = E.Cause(closeErr, "Failed to close extra.conf")
				return out, nil
			}
			for idx, arg := range args {
				if strings.Contains(arg, "%s") {
					args[idx] = fmt.Sprintf(arg, extraConfPath)
					break
				}
			}
		}

		proc := process.NewProcess(in.ExtraProcessPath, args, in.ExtraNoOut)
		err = proc.Start()
		if err != nil {
			return out, nil
		}
		internal.ExtraProcess = proc
	}

	internal.BoxInstance, internal.InstanceCancel, err = boxmain.Create([]byte(in.CoreConfig))
	if err != nil {
		return out, nil
	}
	//	if strings.Contains(
	//		in.CoreConfig, "tun-in") && strings.Contains(
	//		in.CoreConfig, "172.19.0.1/24") {
	//		err := sys.SetSystemDNS("172.19.0.2", boxInstance.Network().InterfaceMonitor())
	//		if err != nil {
	//			log.Println("Failed to set system DNS:", err)
	//		}
	//		needUnsetDNS = true
	//	}

	return out, nil
}

func (s *server) EnableSystemProxy(ctx context.Context, in *gen.SystemProxy) (*gen.ErrorResp, error) {
	out := new(gen.ErrorResp)
	var err error

	defer func() {
		if err != nil {
			out.Error = (err.Error())
		}
	}()

	err = internal.SetSystemProxy(ctx, in.Address, uint16(in.Port), in.SupportSocks)

	return out, nil
}

func (s *server) DisableSystemProxy(ctx context.Context, in *gen.EmptyReq) (*gen.ErrorResp, error) {
	out := new(gen.ErrorResp)
	var err error

	defer func() {
		if err != nil {
			out.Error = (err.Error())
		}
	}()

	err = internal.ResetSystemProxy()

	return out, nil
}

func (s *server) Stop(ctx context.Context, in *gen.EmptyReq) (*gen.ErrorResp, error) {
	out := new(gen.ErrorResp)
	var err error

	_ = internal.ResetSystemProxy()

	internal.InstanceMu.Lock()
	defer internal.InstanceMu.Unlock()

	defer func() {
		if err != nil {
			out.Error = (err.Error())
		}
	}()

	if internal.BoxInstance == nil {
		return out, err
	}

	//	if needUnsetDNS {
	//		needUnsetDNS = false
	//		err := sys.SetSystemDNS("Empty", boxInstance.Network().InterfaceMonitor())
	//		if err != nil {
	//			log.Println("Failed to unset system DNS:", err)
	//		}
	//	}
	if internal.InstanceCancel != nil {
		internal.BoxInstance.CloseWithTimeout(internal.InstanceCancel, time.Second*2, log.Println)
	} else {
		_ = internal.BoxInstance.Close()
	}

	internal.BoxInstance = nil
	internal.InstanceCancel = nil

	if internal.ExtraProcess != nil {
		internal.ExtraProcess.Stop()
		internal.ExtraProcess = nil
	}

	return out, nil
}

func (s *server) CheckConfig(ctx context.Context, in *gen.LoadConfigReq) (*gen.ErrorResp, error) {
	out := new(gen.ErrorResp)
	err := boxmain.Check([]byte(in.CoreConfig))
	if err != nil {
		out.Error = (err.Error())
		return out, nil
	}
	return out, nil
}

func (s *server) QueryIPTest(ctx context.Context, in *gen.EmptyReq) (out *gen.QueryIPTestResponse, _ error) {
	results := IPReporter.Results()
	out = &gen.QueryIPTestResponse{}
	for _, r := range results {
		errStr := ""
		if r.Error != nil {
			errStr = r.Error.Error()
		}

		out.Results = append(out.Results, &gen.IPTestResp{
			OutboundTag: (r.Tag),
			IP:          (r.Result.IP),
			CountryCode: (r.Result.CountryCode),
			Error:       (errStr),
		})
	}
	return out, nil
}

func (s *server) IPTest(ctx context.Context, in *gen.IPTestRequest) (*gen.QueryIPTestResponse, error) {
	out := new(gen.QueryIPTestResponse)
	var testInstance *boxbox.Box
	var cancel context.CancelFunc
	var err error
	testInstance, cancel, err = boxmain.Create([]byte(in.Config))
	if err != nil {
		return nil, err
	}
	if cancel != nil {
		defer cancel()
	}
	defer func() {
		if testInstance != nil {
			_ = testInstance.Close()
		}
	}()

	outboundTags := in.OutboundTags
	if in.UseDefaultOutbound {
		outbound := testInstance.Outbound().Default()
		outboundTags = []string{outbound.Tag()}
	}

	maxConcurrency := in.MaxConcurrency
	if maxConcurrency <= 0 || maxConcurrency > MaxConcurrentTests {
		maxConcurrency = MaxConcurrentTests
	}
	timeout := time.Duration(in.TestTimeoutMs) * time.Millisecond
	results := BatchIPTest(getTestCtx(), testInstance, outboundTags, int(maxConcurrency), timeout)

	res := make([]*gen.IPTestResp, 0, len(results))
	for idx, data := range results {
		errStr := ""
		if data.Error != nil {
			errStr = data.Error.Error()
		}
		tag := outboundTags[idx]

		res = append(res, &gen.IPTestResp{
			OutboundTag: (tag),
			IP:          (data.Result.IP),
			CountryCode: (data.Result.CountryCode),
			Error:       (errStr),
		})
	}
	out.Results = res
	return out, nil
}

// prefer the requested tags, the default one follows route.final
func resolveLiveTags(i *boxbox.Box, tags []string) []string {
	outbounds := service.FromContext[adapter.OutboundManager](i.Context())
	known := make([]string, 0, len(tags))
	for _, tag := range tags {
		if _, found := outbounds.Outbound(tag); found {
			known = append(known, tag)
		}
	}
	if len(known) == 0 {
		return []string{i.Outbound().Default().Tag()}
	}
	return known
}

func (s *server) Test(ctx context.Context, in *gen.TestReq) (*gen.TestResp, error) {
	out := new(gen.TestResp)
	var testInstance *boxbox.Box
	var cancel context.CancelFunc
	var err error
	var twice = true
	if in.TestCurrent {
		internal.InstanceMu.RLock()
		testInstance = internal.BoxInstance
		internal.InstanceMu.RUnlock()
		if testInstance == nil {
			out.Results = []*gen.URLTestResp{{
				OutboundTag: ("proxy"),
				LatencyMs:   (int32(0)),
				Error:       ("Instance is not running"),
			}}
			return out, nil
		}
	} else {
		testInstance, cancel, err = boxmain.Create([]byte(in.Config))
		if err != nil {
			return out, err
		}
		if cancel != nil {
			defer cancel()
		}
		defer func() {
			if testInstance != nil {
				_ = testInstance.Close()
			}
		}()
	}

	outboundTags := in.OutboundTags
	if in.TestCurrent {
		outboundTags = resolveLiveTags(testInstance, in.OutboundTags)
	} else if in.UseDefaultOutbound {
		outbound := testInstance.Outbound().Default()
		outboundTags = []string{outbound.Tag()}
	}

	var maxConcurrency = in.MaxConcurrency
	if maxConcurrency <= 0 || maxConcurrency > MaxConcurrentTests {
		maxConcurrency = MaxConcurrentTests
	}
	results := BatchURLTest(getTestCtx(), testInstance, outboundTags, in.URL,
		int(maxConcurrency), twice, time.Duration(in.TestTimeoutMs)*time.Millisecond)

	res := make([]*gen.URLTestResp, 0)
	for idx, data := range results {
		errStr := ""
		if data.Error != nil {
			errStr = data.Error.Error()
		}
		res = append(res, &gen.URLTestResp{
			OutboundTag: (outboundTags[idx]),
			LatencyMs:   (int32(data.Duration.Milliseconds())),
			Error:       (errStr),
		})
	}

	out.Results = res
	return out, nil
}

func (s *server) StopTest(ctx context.Context, in *gen.EmptyReq) (*gen.EmptyResp, error) {
	out := new(gen.EmptyResp)

	resetTestCtx()

	return out, nil
}

func (s *server) QueryURLTest(ctx context.Context, in *gen.EmptyReq) (*gen.QueryURLTestResponse, error) {
	out := new(gen.QueryURLTestResponse)
	results := URLReporter.Results()
	for _, r := range results {
		errStr := ""
		if r.Error != nil {
			errStr = r.Error.Error()
		}
		out.Results = append(out.Results, &gen.URLTestResp{
			OutboundTag: (r.Tag),
			LatencyMs:   (int32(r.Duration.Milliseconds())),
			Error:       (errStr),
		})
	}
	return out, nil
}

func (s *server) QueryStats(ctx context.Context, in *gen.EmptyReq) (*gen.QueryStatsResp, error) {
	out := new(gen.QueryStatsResp)
	out.Ups = make(map[string]int64)
	out.Downs = make(map[string]int64)
	internal.InstanceMu.RLock()
	inst := internal.BoxInstance
	internal.InstanceMu.RUnlock()
	if inst == nil {
		return out, nil
	}
	counters := service.PtrFromContext[boxbox.TrafficCounters](inst.Context())
	if counters == nil {
		return out, nil
	}
	counters.TakeAll(out.Ups, out.Downs)
	return out, nil
}

func (s *server) ListConnections(ctx context.Context, in *gen.EmptyReq) (*gen.ListConnectionsResp, error) {
	out := new(gen.ListConnectionsResp)
	internal.InstanceMu.RLock()
	inst := internal.BoxInstance
	internal.InstanceMu.RUnlock()
	if inst == nil {
		return out, nil
	}
	manager := service.PtrFromContext[trafficcontrol.Manager](inst.Context())
	if manager == nil {
		return out, nil
	}
	connections := manager.Connections()

	res := make([]*gen.ConnectionMetaData, 0)
	for _, c := range connections {
		process := ""
		if c.Metadata.ProcessInfo != nil && c.Metadata.ProcessInfo.ProcessPath != "" {
			process = filepath.Base(c.Metadata.ProcessInfo.ProcessPath)
		}
		r := &gen.ConnectionMetaData{
			ID:        (c.ID.String()),
			CreatedAt: (c.CreatedAt.UnixMilli()),
			Upload:    (c.Upload.Load()),
			Download:  (c.Download.Load()),
			Outbound:  (c.Outbound),
			Network:   (c.Metadata.Network),
			Dest:      (c.Metadata.Destination.String()),
			Protocol:  (c.Metadata.Protocol),
			Domain:    (c.Metadata.Domain),
			Process:   (process),
		}
		res = append(res, r)
	}
	out.Connections = res
	return out, nil
}

func (s *server) SpeedTest(ctx context.Context, in *gen.SpeedTestRequest) (*gen.SpeedTestResponse, error) {
	out := new(gen.SpeedTestResponse)
	if !in.TestDownload && !in.TestUpload && !in.SimpleDownload && !in.OnlyCountry {
		return out, errors.New("cannot run empty test")
	}
	var testInstance *boxbox.Box
	var cancel context.CancelFunc
	outboundTags := in.OutboundTags
	var err error
	if in.TestCurrent {
		internal.InstanceMu.RLock()
		testInstance = internal.BoxInstance
		internal.InstanceMu.RUnlock()
		if testInstance == nil {
			out.Results = []*gen.SpeedTestResult_{{
				OutboundTag: ("proxy"),
				Error:       ("Instance is not running"),
			}}
			return out, nil
		}
	} else {
		testInstance, cancel, err = boxmain.Create([]byte(in.Config))
		if err != nil {
			return out, err
		}
		if cancel != nil {
			defer cancel()
		}
		defer func() {
			if testInstance != nil {
				_ = testInstance.Close()
			}
		}()
	}

	if in.TestCurrent {
		outboundTags = resolveLiveTags(testInstance, in.OutboundTags)
	} else if in.UseDefaultOutbound {
		outbound := testInstance.Outbound().Default()
		outboundTags = []string{outbound.Tag()}
	}

	results := BatchSpeedTest(getTestCtx(), testInstance, outboundTags,
		in.TestDownload, in.TestUpload, in.SimpleDownload,
		in.SimpleDownloadAddr, time.Duration(in.TimeoutMs)*time.Millisecond,
		in.OnlyCountry, in.CountryConcurrency)

	res := make([]*gen.SpeedTestResult_, 0)
	for _, data := range results {
		errStr := ""
		if data.Error != nil {
			errStr = data.Error.Error()
		}
		res = append(res, &gen.SpeedTestResult_{
			DlSpeed:       (data.DlSpeed),
			UlSpeed:       (data.UlSpeed),
			Latency:       (data.Latency),
			OutboundTag:   (data.Tag),
			Error:         (errStr),
			ServerName:    (data.ServerName),
			ServerCountry: (data.ServerCountry),
			Cancelled:     (data.Cancelled),
		})
	}

	out.Results = res
	return out, nil
}

func (s *server) QuerySpeedTest(ctx context.Context, in *gen.EmptyReq) (*gen.QuerySpeedTestResponse, error) {
	out := new(gen.QuerySpeedTestResponse)
	res, isRunning := SpTQuerier.Result()
	errStr := ""
	if res.Error != nil {
		errStr = res.Error.Error()
	}
	out.Result_ = &gen.SpeedTestResult_{
		DlSpeed:       (res.DlSpeed),
		UlSpeed:       (res.UlSpeed),
		Latency:       (res.Latency),
		OutboundTag:   (res.Tag),
		Error:         (errStr),
		ServerName:    (res.ServerName),
		ServerCountry: (res.ServerCountry),
		Cancelled:     (res.Cancelled),
	}
	out.IsRunning = (isRunning)
	return out, nil
}

func (s *server) GenWgKeyPair(ctx context.Context, _ *gen.EmptyReq) (out *gen.GenWgKeyPairResponse, _ error) {
	res := new(gen.GenWgKeyPairResponse)
	privateKey, err := wg.GeneratePrivateKey()
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}
	res.PrivateKey = privateKey.String()
	res.PublicKey = privateKey.PublicKey().String()
	return res, nil
}

func (s *server) QueryCountryTest(ctx context.Context, in *gen.EmptyReq) (*gen.QueryCountryTestResponse, error) {
	out := new(gen.QueryCountryTestResponse)
	results := CountryResults.Results()
	for _, res := range results {
		var errStr string
		if res.Error != nil {
			errStr = res.Error.Error()
		}
		out.Results = append(out.Results, &gen.SpeedTestResult_{
			DlSpeed:       (res.DlSpeed),
			UlSpeed:       (res.UlSpeed),
			Latency:       (res.Latency),
			OutboundTag:   (res.Tag),
			Error:         (errStr),
			ServerName:    (res.ServerName),
			ServerCountry: (res.ServerCountry),
			Cancelled:     (res.Cancelled),
		})
	}
	return out, nil
}
