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
	"time"

	"net"

	"github.com/sagernet/sing-box/common/settings"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/metadata"
)

const (
	Gb = 1000 * Mb
	Mb = 1000 * Kb
	Kb = 1000
)

var ruleset_cachedir string

var BoxInstance *boxbox.Box
var ExtraProcess *process.Process
var NeedUnsetDNS bool

var SystemProxyController settings.SystemProxy
var SystemProxyAddr string
var SystemProxyPort uint16
var SystemProxySupportSOCKS bool

var InstanceCancel context.CancelFunc
var Debug bool

func IsSystemProxyEnabled() bool {
	return SystemProxyController != nil && SystemProxyController.IsEnabled()
}

func ResetSystemProxy() error {
	if IsSystemProxyEnabled() {
		return SystemProxyController.Disable()
	}
	return nil
}

func SetSystemProxy(ctx context.Context, serverAddr string, serverPort uint16, supportSOCKS bool) error {
	if BoxInstance == nil {
		return nil
	}
	if serverAddr == SystemProxyAddr && serverPort == SystemProxyPort && supportSOCKS == SystemProxySupportSOCKS {
		if IsSystemProxyEnabled() {
			return nil
		}
	} else {
		ResetSystemProxy()
	}
	SystemProxyAddr = serverAddr
	SystemProxyPort = serverPort
	SystemProxySupportSOCKS = supportSOCKS
	addr := metadata.ParseSocksaddrHostPort(serverAddr, serverPort)
	var err error
	SystemProxyController, err = settings.NewSystemProxy(ctx, addr, supportSOCKS, nil)
	if err != nil {
		return err
	}
	return SystemProxyController.Enable()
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
			DialContext: func(ctx context.Context, network string, addr string) (net.Conn, error) {
				return outbound.DialContext(ctx, "tcp", metadata.ParseSocksaddr(addr))
			},
		},
	}
	return client
}

func DownloadFile(originalURL, targetPath string, use_default_outbound bool) error {
	var client *http.Client
	if use_default_outbound && BoxInstance != nil {
		client = BoxCreateHttpClient(BoxInstance)
	} else {
		client = &http.Client{Timeout: 30 * time.Second}
	}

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

	tmpPath := targetPath + ".tmp"
	outFile, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %v", err)
	}

	_, copyErr := io.Copy(outFile, resp.Body)
	closeErr := outFile.Close()
	if copyErr != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to save file: %v", copyErr)
	}
	if closeErr != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to close file: %v", closeErr)
	}

	_ = os.Remove(targetPath)
	if err := os.Rename(tmpPath, targetPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to move downloaded file: %v", err)
	}
	return nil
}

func urlToPath(url string) string {
	url = strings.Replace(url, ":/", "/", 1)
	url = strings.ReplaceAll(url, "_", "_0_")
	url = strings.ReplaceAll(url, ":", "_1_")
	url = strings.ReplaceAll(url, "@", "_2_")
	url = strings.ReplaceAll(url, "?", "_3_")
	url = strings.ReplaceAll(url, "=", "_4_")
	url = strings.ReplaceAll(url, "&", "_5_")
	url = strings.ReplaceAll(url, "\"", "_6_")
	url = strings.ReplaceAll(url, "'", "_7_")
	url = strings.ReplaceAll(url, "*", "_8_")
	url = filepath.Clean(filepath.FromSlash(url))
	url = filepath.Clean(filepath.Join(ruleset_cachedir, url))
	return url
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func CacheHttpBool(url string, use_default_outbound bool, s *bool) string {
	if url == "" {
		if s != nil {
			*s = false
		}
		return ""
	}
	path := urlToPath(url)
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
	if ruleset_cachedir == "" {
		return
	}
	if opt.Route != nil {
		for u, i := range opt.Route.RuleSet {
			if i.Type == C.RuleSetTypeRemote {
				cached := cacheRuleSet(i)
				if cached.LocalOptions.Path != "" {
					opt.Route.RuleSet[u] = cached
				} else {
					log.Printf("Warning: keeping remote ruleset %v (%s) after cache download failure", i.Tag, i.RemoteOptions.URL)
				}
			}
		}
	}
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
	elapsed := time.Since(startTime).Seconds()
	return bytes / elapsed
}
