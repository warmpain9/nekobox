package internal

import (
	"context"
	"fmt"
	"io"
	"log"
	"nekobox_core/internal/boxbox"
	"nekobox_core/internal/process"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"net"

	"github.com/sagernet/sing-box/common/settings"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/metadata"
)

const (
	Gb                      = 1000 * Mb
	Mb                      = 1000 * Kb
	Kb                      = 1000
	maxRulesetDownloadBytes = 128 << 20
)

var ruleset_cachedir string

var InstanceMu sync.RWMutex
var BoxInstance *boxbox.Box
var ExtraProcess *process.Process
var NeedUnsetDNS bool

var systemProxyMu sync.Mutex
var SystemProxyController settings.SystemProxy
var SystemProxyAddr string
var SystemProxyPort uint16
var SystemProxySupportSOCKS bool

var InstanceCancel context.CancelFunc
var Debug bool

func isSystemProxyEnabledLocked() bool {
	return SystemProxyController != nil && SystemProxyController.IsEnabled()
}

func IsSystemProxyEnabled() bool {
	systemProxyMu.Lock()
	defer systemProxyMu.Unlock()
	return isSystemProxyEnabledLocked()
}

func ResetSystemProxy() error {
	systemProxyMu.Lock()
	defer systemProxyMu.Unlock()
	if isSystemProxyEnabledLocked() {
		return SystemProxyController.Disable()
	}
	return nil
}

func SetSystemProxy(ctx context.Context, serverAddr string, serverPort uint16, supportSOCKS bool) error {
	InstanceMu.RLock()
	hasBox := BoxInstance != nil
	InstanceMu.RUnlock()
	if !hasBox {
		return nil
	}

	systemProxyMu.Lock()
	defer systemProxyMu.Unlock()

	if serverAddr == SystemProxyAddr && serverPort == SystemProxyPort && supportSOCKS == SystemProxySupportSOCKS {
		if isSystemProxyEnabledLocked() {
			return nil
		}
	} else if isSystemProxyEnabledLocked() {
		_ = SystemProxyController.Disable()
	}

	addr := metadata.ParseSocksaddrHostPort(serverAddr, serverPort)
	ctrl, err := settings.NewSystemProxy(ctx, addr, supportSOCKS, nil)
	if err != nil {
		return err
	}
	if err := ctrl.Enable(); err != nil {
		return err
	}
	SystemProxyController = ctrl
	SystemProxyAddr = serverAddr
	SystemProxyPort = serverPort
	SystemProxySupportSOCKS = supportSOCKS
	return nil
}

func SetRulesetCachedir(v string) bool {
	ruleset_cachedir = v
	return true
}

func BoxCreateHttpClient(instance *boxbox.Box) *http.Client {
	if instance == nil || instance.Outbound() == nil || instance.Outbound().Default() == nil {
		return &http.Client{Timeout: 30 * time.Second}
	}
	outbound := instance.Outbound().Default()
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network string, addr string) (net.Conn, error) {
				return outbound.DialContext(ctx, "tcp", metadata.ParseSocksaddr(addr))
			},
		},
	}
	return client
}

func DownloadFile(originalURL, targetPath string, use_default_outbound bool) error {
	var client *http.Client
	if use_default_outbound {
		InstanceMu.RLock()
		inst := BoxInstance
		InstanceMu.RUnlock()
		if inst != nil {
			client = BoxCreateHttpClient(inst)
		}
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	defer client.CloseIdleConnections()

	parsedURL, err := url.Parse(originalURL)
	if err != nil {
		return fmt.Errorf("error parsing URL: %v", err)
	}

	// Extract credentials (if available)
	var username, password string
	if parsedURL.User != nil {
		username = parsedURL.User.Username()
		password, _ = parsedURL.User.Password()
		// Remove the credentials from the URL (we don't need them in the URL anymore)
		parsedURL.User = nil
	}

	// Rebuild the cleaned URL without credentials
	cleanedURL := parsedURL.String()

	// Create a new GET request with the cleaned URL
	req, err := http.NewRequest("GET", cleanedURL, nil)
	if err != nil {
		return fmt.Errorf("error creating request: %v", err)
	}

	// If credentials were found, set Basic Authentication header
	if username != "" && password != "" {
		req.SetBasicAuth(username, password)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download file: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("unexpected HTTP status %d for %s", resp.StatusCode, cleanedURL)
	}

	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %v", err)
	}

	tmpFile, err := os.CreateTemp(dir, ".ruleset-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %v", err)
	}
	tmpPath := tmpFile.Name()

	n, copyErr := io.Copy(tmpFile, io.LimitReader(resp.Body, maxRulesetDownloadBytes+1))
	closeErr := tmpFile.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to save file: %v", copyErr)
	}
	if n > maxRulesetDownloadBytes {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("ruleset file exceeds %d bytes limit", maxRulesetDownloadBytes)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to close file: %v", closeErr)
	}

	_ = os.Remove(targetPath)
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to move downloaded file: %v", err)
	}
	return nil
}

func urlToPath(rawURL string) (string, error) {
	if ruleset_cachedir == "" {
		return "", fmt.Errorf("ruleset cache directory is not set")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("unsupported ruleset URL scheme")
	}

	u := strings.Replace(rawURL, ":/", "/", 1)
	u = strings.ReplaceAll(u, "_", "_0_")
	u = strings.ReplaceAll(u, ":", "_1_")
	u = strings.ReplaceAll(u, "@", "_2_")
	u = strings.ReplaceAll(u, "?", "_3_")
	u = strings.ReplaceAll(u, "=", "_4_")
	u = strings.ReplaceAll(u, "&", "_5_")
	u = strings.ReplaceAll(u, "\"", "_6_")
	u = strings.ReplaceAll(u, "'", "_7_")
	u = strings.ReplaceAll(u, "*", "_8_")
	u = filepath.Clean(filepath.FromSlash(u))
	target := filepath.Clean(filepath.Join(ruleset_cachedir, u))

	absBase, err := filepath.Abs(ruleset_cachedir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("ruleset path escapes cache directory")
	}
	return target, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func CacheHttpBool(url string, use_default_outbound bool, s *bool) string {
	if url == "" || ruleset_cachedir == "" {
		if s != nil {
			*s = false
		}
		return ""
	}
	path, err := urlToPath(url)
	if err != nil {
		log.Printf("Rejected ruleset URL %s: %v", url, err)
		if s != nil {
			*s = false
		}
		return ""
	}
	if !fileExists(path) {
		log.Printf("Downloading %s %s", url, func() string {
			if use_default_outbound {
				return "with proxy"
			}
			return "without proxy"
		}())
		err := DownloadFile(url, path, use_default_outbound)
		if err != nil {
			log.Printf("Error while downloading %s: %s", url, err.Error())
			if s != nil {
				*s = false
			}
			return ""
		}
		if s != nil {
			*s = true
		}
	} else if s != nil {
		log.Printf("Cached %s", url)
		*s = false
	}
	return path
}

func CacheHttp(url string, use_default_outbound bool) string {
	return CacheHttpBool(url, use_default_outbound, nil)
}

func cacheRuleSet(orig option.RuleSet) option.RuleSet {
	var ruleset option.RuleSet
	ruleset.Tag = orig.Tag
	ruleset.Type = C.RuleSetTypeLocal
	ruleset.Format = orig.Format
	ruleset.LocalOptions.Path = CacheHttp(orig.RemoteOptions.URL, false)
	return ruleset
}

func ClearRulesets() {
	paths := []string{
		"ftps",
		"ftp",
		"http",
		"https",
	}

	for _, path := range paths {
		os.RemoveAll(filepath.Clean(filepath.Join(ruleset_cachedir, path)))
	}
}

func ModifyRulesets(opt *option.Options) {
	if ruleset_cachedir == "" || opt.Route == nil {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for idx := range opt.Route.RuleSet {
		rs := opt.Route.RuleSet[idx]
		if rs.Type != C.RuleSetTypeRemote {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(u int, i option.RuleSet) {
			defer wg.Done()
			defer func() { <-sem }()
			cached := cacheRuleSet(i)
			if cached.LocalOptions.Path != "" {
				opt.Route.RuleSet[u] = cached
			} else {
				log.Printf("Warning: keeping remote ruleset %v (%s) after cache download failure", i.Tag, i.RemoteOptions.URL)
			}
		}(idx, rs)
	}
	wg.Wait()
}

func GetRulesetCachedir() string {
	return ruleset_cachedir
}

func BrateToStr(brate float64) string {
	brate *= 8
	if brate >= Gb {
		return fmt.Sprintf("%.2f%s", brate/Gb, "Gbps")
	}
	if brate >= Mb {
		return fmt.Sprintf("%.2f%s", brate/Mb, "Mbps")
	}
	return fmt.Sprintf("%.2f%s", brate/Kb, "Kbps")
}

func CalculateBRate(bytes float64, startTime time.Time) float64 {
	if startTime.IsZero() {
		return 0
	}
	elapsed := time.Since(startTime).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return bytes / elapsed
}
