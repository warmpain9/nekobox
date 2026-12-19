//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"nekobox_core/gen"
	"nekobox_core/internal"
	"nekobox_core/internal/boxdns"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"github.com/giert/taskmaster"
	"golang.org/x/sys/windows"

	"github.com/qr243vbi/cmdescape"
)

const (
	SEE_MASK_NOCLOSEPROCESS = 0x00000040
	SW_HIDE                 = 0
)

type ShellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         syscall.Handle
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     syscall.Handle
	lpIDList     unsafe.Pointer
	lpClass      *uint16
	hkeyClass    syscall.Handle
	dwHotKey     uint32
	hIcon        syscall.Handle
	hProcess     syscall.Handle
}

func shellExecuteEx(sei *ShellExecuteInfo) error {
	modShell32 := syscall.NewLazyDLL("shell32.dll")
	procShellExecuteExW := modShell32.NewProc("ShellExecuteExW")

	r, _, err := procShellExecuteExW.Call(uintptr(unsafe.Pointer(sei)))
	if r == 0 {
		return err
	}
	return nil
}

func registerTask(taskName, path, pipe string) error {
	svc, err := taskmaster.Connect()
	if err != nil {
		return (err)
	}
	defer svc.Disconnect()

	def := svc.NewTaskDefinition()

	def.Principal.UserID = ""
	def.Principal.LogonType = taskmaster.TASK_LOGON_INTERACTIVE_TOKEN
	def.Principal.RunLevel = taskmaster.TASK_RUNLEVEL_HIGHEST
	def.Settings.MultipleInstances = taskmaster.TASK_INSTANCES_IGNORE_NEW
	def.Settings.AllowDemandStart = true
	def.Settings.Enabled = true
	def.Settings.Hidden = false
	def.Settings.RunOnlyIfIdle = false
	def.Settings.StartWhenAvailable = false
	def.Settings.StopIfGoingOnBatteries = false
	def.Settings.DontStartOnBatteries = false
	def.Settings.RunOnlyIfNetworkAvailable = false
	def.Settings.WakeToRun = false
	def.Settings.Priority = 7

	execAction := taskmaster.ExecAction{
		Path: path,
		Args: cmdescape.QuoteCommand([]string{"launch-server-mode", pipe}),
	}
	def.Actions = append(def.Actions, execAction)

	_, _, err = svc.CreateTask(taskName, def, true)
	if err != nil {
		return (err)
	}

	fmt.Printf("Windows task %s created successfully!", taskName)
	return nil
}

func getExitCode(hProcess syscall.Handle) (uint32, error) {
	var exitCode uint32
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	getExitCodeProcess := kernel32.NewProc("GetExitCodeProcess")

	r, _, err := getExitCodeProcess.Call(uintptr(hProcess), uintptr(unsafe.Pointer(&exitCode)))
	if r == 0 {
		return 0, err
	}
	return exitCode, nil
}

type taskScheduleConfig struct {
	Exec  string `json:"exec"`
	Task  string `json:"task"`
	Stdin string `json:"stdin"`
}

func AcceptWithContext(ctx context.Context, l net.Listener) (net.Conn, error) {
	ch := make(chan struct {
		c   net.Conn
		err error
	}, 1)

	go func() {
		c, err := l.Accept()
		ch <- struct {
			c   net.Conn
			err error
		}{c, err}
	}()

	select {
	case res := <-ch:
		return res.c, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func restrictedPipeConfig() *winio.PipeConfig {
	// Restrict named pipes to SYSTEM, Administrators, and the current user SID.
	sddl := "D:P(A;;GA;;;SY)(A;;GA;;;BA)"
	if tu, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil && tu != nil && tu.User.Sid != nil {
		sddl += "(A;;GA;;;" + tu.User.Sid.String() + ")"
	}
	return &winio.PipeConfig{
		SecurityDescriptor: sddl,
	}
}

var defaultTimeout time.Duration = 15 * time.Second
var durableTimeout time.Duration = 15 * time.Minute

func startPipeListener(pipeName string, output io.Writer, wg *sync.WaitGroup, timeout time.Duration) error {
	ln, err := winio.ListenPipe(pipeName, restrictedPipeConfig())
	if err != nil {
		return fmt.Errorf("Error listening on pipe %s: %v", pipeName, err)
	}
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		if wg != nil {
			defer wg.Done()
		}
		defer ln.Close()

		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		conn, err := AcceptWithContext(ctx, ln)
		if err != nil || conn == nil {
			return
		}
		defer conn.Close()

		_, _ = io.Copy(output, conn)
	}()
	return nil
}

func unregisterTask(TaskName string) error {
	if strings.HasPrefix(TaskName, "\\Iblis_") {
		if strings.HasSuffix(TaskName, "_UAC") {
			svc, err := taskmaster.Connect()
			if err != nil {
				return err
			}
			defer svc.Disconnect()
			err = svc.DeleteTask(TaskName)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func taskExists(taskName string) (bool, error) {
	svc, err := taskmaster.Connect()
	if err != nil {
		return false, err
	}
	defer svc.Disconnect()

	_, err = svc.GetRegisteredTask(taskName)
	if err != nil {
		// Task does not exist
		return false, nil
	}
	return true, nil
}

func checkTaskScheduler(save bool) error {
	elevated, err := isElevated()
	var TaskName string = ""
	path, _ := os.Executable()
	path = filepath.Clean(path)
	execpath := path
	path = path + ".elevated_launcher"

	if _, err := os.Stat(path); err == nil {
		var cfg taskScheduleConfig
		data, err := os.ReadFile(path)
		if err != nil {
			goto elevated_pointer
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			goto elevated_pointer
		}
		TaskName = cfg.Task
		if execpath != filepath.Clean(cfg.Exec) {
			err = fmt.Errorf("file paths are not same %s: %v", execpath, cfg.Exec)
			goto elevated_pointer
		}

		if elevated {
			exists, _ := taskExists(TaskName)
			if exists {
				TaskName = ""
			}
			err = nil
			goto elevated_pointer
		}

		var wg sync.WaitGroup
		randstr, _ := RandString(12)

		stdout_pipe := `\\.\pipe\iblis_task_stdout_` + randstr
		stderr_pipe := `\\.\pipe\iblis_task_stderr_` + randstr

		if err := startPipeListener(stdout_pipe, os.Stdout, &wg, defaultTimeout); err != nil {
			return err
		}
		if err := startPipeListener(stderr_pipe, os.Stderr, &wg, defaultTimeout); err != nil {
			return err
		}

		var pid int
		pid = os.Getpid()

		other_args := []string{"core"}
		other_args = append(other_args, os.Args[1:]...)
		other_args = append(other_args, "-redirect-output", stdout_pipe, "-redirect-error", stderr_pipe, "-waitpid", strconv.Itoa(pid), "-ruleset-cache-directory", internal.GetRulesetCachedir())
		payloadBytes, marshalErr := json.Marshal(other_args)
		if marshalErr != nil {
			return marshalErr
		}
		err = askRun(string(payloadBytes), cfg.Stdin, TaskName)
		if err == nil {
			wg.Wait()
			os.Exit(0)
		} else {
			return err
		}

	}

elevated_pointer:
	if elevated {
		log.Printf("Defer Task Scheduler")
		if TaskName != "" {
			err = unregisterTask(TaskName)
			os.Remove(path)
		}
		if save {
			randstr, _ := RandString(12)
			input_pipe := `\\.\pipe\iblis_task_input_` + randstr
			TaskName = "\\Iblis_" + randstr + "_UAC"
			executable, _ := os.Executable()

			var cfg taskScheduleConfig
			cfg.Exec = executable
			cfg.Stdin = input_pipe
			cfg.Task = TaskName
			data, err := json.MarshalIndent(cfg, "", "  ")
			if err != nil {
				return (err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				return (err)
			}
			err = registerTask(TaskName, executable, input_pipe)
		}
	}
	return err
}

func dialPipeWithRetry(ctx context.Context, pipe string) (net.Conn, error) {
	for {
		conn, err := winio.DialPipeContext(ctx, pipe)
		if err == nil {
			return conn, nil
		}

		log.Printf("%v", err)

		// Stop if context expired
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		time.Sleep(200 * time.Millisecond)
	}
}

func askRun(args, pipePath, taskname string) error {
	service, err := taskmaster.Connect()
	if err != nil {
		return err
	}
	defer service.Disconnect()
	task, err := service.GetRegisteredTask(taskname)
	if err != nil {
		return err
	}

	// Listen on the named pipe BEFORE starting the task to avoid a pipe TOCTOU race.
	ln, err := winio.ListenPipe(pipePath, restrictedPipeConfig())
	if err != nil {
		return fmt.Errorf("Error listening on pipe %s: %v\n", pipePath, err)
	}
	defer ln.Close()

	_, err = task.Run()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()

	var conn net.Conn
	// Accept a client connection
	conn, err = AcceptWithContext(ctx, ln) // local temps

	if err != nil || conn == nil {
		return fmt.Errorf("Accept error on %s: %v\n", pipePath, err)
	}
	defer conn.Close()

	_, err = conn.Write([]byte(args))

	fmt.Println("Windows Task " + taskname + " started")

	return err
}

func runShellExec(command, arguments string, wait bool) (int, error) {
	verbPtr, _ := syscall.UTF16PtrFromString("runas") // Elevate
	filePtr, _ := syscall.UTF16PtrFromString(command)
	paramsPtr, _ := syscall.UTF16PtrFromString(arguments)

	sei := &ShellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(ShellExecuteInfo{})),
		fMask:        SEE_MASK_NOCLOSEPROCESS,
		hwnd:         0,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramsPtr,
		nShow:        SW_HIDE,
	}

	err := shellExecuteEx(sei)
	if err != nil {
		return 1, fmt.Errorf("Failed to start elevated process: %s", err.Error())
	}
	if sei.hProcess != 0 {
		defer windows.CloseHandle(windows.Handle(sei.hProcess))
	}

	if wait {
		// Wait for the process to finish
		syscall.WaitForSingleObject(sei.hProcess, syscall.INFINITE)
	}

	// Get exit code
	exitCode, err := getExitCode(sei.hProcess)
	if err != nil {
		return 1, fmt.Errorf("Failed to get exit code: %s", err.Error())
	}

	return int(exitCode), nil
}

func validateCorePipeArgs(raw string) ([]string, error) {
	var args []string
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil, fmt.Errorf("failed to parse pipe args JSON: %w", err)
	}
	if len(args) < 1 || args[0] != "core" {
		return nil, fmt.Errorf("invalid core command prefix")
	}
	valueFlags := map[string]bool{
		"-address":                 true,
		"-port":                    true,
		"-socket":                  true,
		"-argv0":                   true,
		"-ruleset-cache-directory": true,
		"-waitpid":                 true,
		"-redirect-output":         true,
		"-redirect-error":          true,
	}
	boolFlags := map[string]bool{
		"-debug": true,
		"-admin": true,
		"-save":  true,
	}
	portVal := 0
	hasPort := false
	addrVal := ""
	hasAddr := false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		name := arg
		hasEq := false
		eqVal := ""
		if idx := strings.IndexByte(arg, '='); idx != -1 {
			name = arg[:idx]
			eqVal = arg[idx+1:]
			hasEq = true
		}
		if strings.HasPrefix(name, "--") {
			name = name[1:]
		}
		if boolFlags[name] {
			if hasEq && eqVal != "true" && eqVal != "false" {
				return nil, fmt.Errorf("invalid boolean value for flag %s", name)
			}
			continue
		}
		if valueFlags[name] {
			val := eqVal
			if !hasEq {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("missing value for flag %s", name)
				}
				i++
				val = args[i]
			}
			switch name {
			case "-redirect-output", "-redirect-error":
				if !isTrustedWindowsRedirectPipe(val) {
					return nil, fmt.Errorf("invalid redirect pipe target for %s", name)
				}
			case "-address":
				addrVal = val
				hasAddr = true
			case "-port":
				p, convErr := strconv.Atoi(val)
				if convErr != nil {
					return nil, fmt.Errorf("invalid integer for %s: %w", name, convErr)
				}
				portVal = p
				hasPort = true
			case "-waitpid":
				if _, convErr := strconv.Atoi(val); convErr != nil {
					return nil, fmt.Errorf("invalid integer for %s: %w", name, convErr)
				}
			}
			continue
		}
		return nil, fmt.Errorf("disallowed argument %q", arg)
	}
	if hasAddr && addrVal != "" {
		if hasPort && portVal < 0 {
			cleanAddr := filepath.Clean(addrVal)
			cleanTmp := filepath.Clean(os.TempDir())
			rel, relErr := filepath.Rel(cleanTmp, cleanAddr)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) || !strings.HasSuffix(strings.ToLower(cleanAddr), ".sock") {
				return nil, fmt.Errorf("disallowed UDS socket path %q", addrVal)
			}
		} else if addrVal != "127.0.0.1" && addrVal != "::1" && addrVal != "localhost" {
			return nil, fmt.Errorf("disallowed non-loopback address %q", addrVal)
		}
	}
	return args, nil
}

func doRun(pipePath string) error {
	if !strings.HasPrefix(pipePath, `\\.\pipe\iblis_task_input_`) {
		return fmt.Errorf("invalid input pipe path: %s", pipePath)
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	conn, err := dialPipeWithRetry(ctx, pipePath)
	if err != nil || conn == nil {
		return fmt.Errorf("error dialing pipe %s: %v", pipePath, err)
	}
	defer conn.Close()

	var buf bytes.Buffer
	_, err = io.Copy(&buf, io.LimitReader(conn, 64*1024))
	if err != nil {
		return fmt.Errorf("error copying from %s: %v", pipePath, err)
	}

	args, err := validateCorePipeArgs(buf.String())
	if err != nil {
		return fmt.Errorf("rejected pipe args: %w", err)
	}
	executablePath, err := os.Executable()
	if err != nil {
		return err
	}
	safeArgs := cmdescape.QuoteCommand(args)
	fmt.Printf("\nProcess Started with Elevated Rights\n")
	fmt.Printf("%s %s\n", executablePath, safeArgs)
	_, err = runShellExec(executablePath, safeArgs, false)
	return err
}

const letters = "abcdefghijklmnopqrstuvwxyz"

func RandString(n int) (string, error) {
	result := make([]byte, n)
	for i := 0; i < n; i++ {
		num, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			return "", err
		}
		result[i] = letters[num.Int64()]
	}
	return string(result), nil
}

func (s *server) SetSystemDNS(ctx context.Context, in *gen.SetSystemDNSRequest) (*gen.EmptyResp, error) {
	err := boxdns.DnsManagerInstance.SetSystemDNS(nil, in.Clear)
	out := new(gen.EmptyResp)
	if err != nil {
		return out, err
	}

	return out, nil
}

func runAdmin() (int, error) {
	executablePath, err := os.Executable()
	if err != nil {
		log.Fatalf("Failed to get executable path: %v", err)
	}

	randstr, _ := RandString(12)

	stdout_pipe := `\\.\pipe\iblis_core_stdout_` + randstr
	stderr_pipe := `\\.\pipe\iblis_core_stderr_` + randstr

	var pid int
	pid = os.Getpid()
	other_args := []string{"core"}
	other_args = append(other_args, os.Args[1:]...)
	other_args = append(other_args, "-redirect-output", stdout_pipe, "-redirect-error", stderr_pipe, "-waitpid", strconv.Itoa(pid), "-ruleset-cache-directory", internal.GetRulesetCachedir())
	formattedString := cmdescape.QuoteCommand(other_args)

	var wg sync.WaitGroup

	if err := startPipeListener(stdout_pipe, os.Stdout, &wg, durableTimeout); err != nil {
		return 1, err
	}
	if err := startPipeListener(stderr_pipe, os.Stderr, &wg, durableTimeout); err != nil {
		return 1, err
	}

	type execRes struct {
		ret int
		err error
	}

	pipesDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(pipesDone)
	}()

	cmdDone := make(chan execRes, 1)
	go func() {
		r, e := runShellExec(executablePath, formattedString, true)
		cmdDone <- execRes{ret: r, err: e}
	}()

	select {
	case res := <-cmdDone:
		return res.ret, res.err
	case <-pipesDone:
		return 0, nil
	}
}

func isElevated() (bool, error) {
	var token windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token)
	if err != nil {
		return false, err
	}
	defer token.Close()

	var elevation uint32
	var outLen uint32
	err = windows.GetTokenInformation(
		token,
		windows.TokenElevation,
		(*byte)(unsafe.Pointer(&elevation)),
		uint32(unsafe.Sizeof(elevation)),
		&outLen,
	)
	if err != nil {
		return false, err
	}

	return elevation != 0, nil
}

// WaitForProcessExit waits for a Windows process (by PID) to exit.
func WaitForProcessExit(pid int) error {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("failed to open process with PID %d: %w", pid, err)
	}
	defer windows.CloseHandle(handle)

	status, err := windows.WaitForSingleObject(handle, windows.INFINITE)
	if err != nil {
		return fmt.Errorf("wait failed: %w", err)
	}

	if status != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("unexpected wait status: %d", status)
	}

	return nil
}

func (s *server) IsPrivileged(ctx context.Context, in *gen.EmptyReq) (*gen.IsPrivilegedResponse, error) {
	elevated, err := isElevated()
	out := new(gen.IsPrivilegedResponse)
	if err != nil {
		out.HasPrivilege = (false)
		return out, err
	}
	out.HasPrivilege = (elevated)
	return out, nil
}

func restartAsAdmin(save bool) {
}

func getProcessPath(pid uint32) (string, error) {
	h, err := windows.OpenProcess(
		windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false,
		pid,
	)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))

	err = windows.QueryFullProcessImageName(
		h,
		0,
		&buf[0],
		&size,
	)
	if err != nil {
		return "", err
	}

	return windows.UTF16ToString(buf[:size]), nil
}

func KillPid(pid uint32) {
	p, err := os.FindProcess(int(pid))
	if err != nil {
		fmt.Printf("Killing %d process error: %s\n", pid, err.Error())
		return
	}
	err = p.Kill()
	if err != nil {
		fmt.Printf("Killing %d process error: %s\n", pid, err.Error())
		return
	}

	fmt.Printf("Killing %d process success\n", pid)
}

func KillProcesses(prefix string, tags map[uint32]bool) {
	prefix = strings.ToLower(filepath.Clean(prefix))
	if !strings.HasSuffix(prefix, `\`) {
		prefix += `\`
	}

	var pids []uint32
	var bytesReturned uint32
	for size := 4096; size <= 65536; size *= 2 {
		pids = make([]uint32, size)
		if err := windows.EnumProcesses(pids, &bytesReturned); err != nil {
			log.Printf("EnumProcesses failed: %v", err)
			return
		}
		if int(bytesReturned) < len(pids)*4 {
			break
		}
	}

	count := bytesReturned / 4

	for i := uint32(0); i < count; i++ {
		pid := pids[i]
		if pid == 0 {
			continue
		}

		path, err := getProcessPath(pid)
		if err != nil || path == "" {
			continue
		}

		path = strings.ToLower(filepath.Clean(path))

		if !tags[pid] && strings.HasPrefix(path, prefix) {
			fmt.Printf("Process %s => %d \n", path, pid)
			KillPid(pid)
		}
	}
}

var (
	DownloadDirNames []string = []string{"downloads", "download"}
)

func getDownloadDir() string {
	var downloadDir string = ""

	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}

	for _, ddn := range DownloadDirNames {
		var dir = filepath.Join(homeDir, ddn)

		if _, err := os.Stat(dir); os.IsNotExist(err) {
		} else {
			downloadDir = dir
			break
		}
	}
	return downloadDir
}

func DownloadWithProgress(url, outPath string) error {

	fmt.Printf("\nDownload from url %s to file %s\n", url, outPath)
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}

	out, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	if err != nil {
		return err
	}

	fmt.Println("\nDownload complete")
	return nil
}

func wsainit() {
	var data windows.WSAData

	err := windows.WSAStartup(uint32(0x202), &data)
	defer windows.WSACleanup()
	if err != nil {
		panic(err)
	}
}

func InstallVcRedist() {
	var download string = getDownloadDir()
	var VCRedistDownload string = ""
	var VCRedistFile string = ""
	if download == "" {
	} else {
		if runtime.GOARCH == "amd64" {
			VCRedistDownload = "https://aka.ms/vc14/vc_redist.x64.exe"
			VCRedistFile = "vc14_redist.x64.exe"
		} else if runtime.GOARCH == "arm64" {
			VCRedistDownload = "https://aka.ms/vc14/vc_redist.arm64.exe"
			VCRedistFile = "vc14_redist.arm64.exe"
		} else if runtime.GOARCH == "386" {
			VCRedistDownload = "https://aka.ms/vc14/vc_redist.x86.exe"
			VCRedistFile = "vc14_redist.x86.exe"
		}
		VCRedistFile = filepath.Join(getDownloadDir(), VCRedistFile)
		if !fileExists(VCRedistFile) {
			var err error = DownloadWithProgress(VCRedistDownload, VCRedistFile)
			if err != nil {
				fmt.Printf("Download failed: %s", err.Error())
				os.Exit(1)
			}
		}
		cmd := exec.Command(VCRedistFile)
		cmd.Run()
	}
}

func mustAtoi(s string) uint32 {
	i, err := strconv.Atoi(s)
	if err != nil {
		return 0 // or panic / log
	}
	return uint32(i)
}

func InstallerMode() {

	kill_processes := flag.String("kill-processes", "", "Kill processes from directory")
	install_vcpkg := flag.Bool("vcredist-install", false, "Install VcRedist")

	var tags []uint32

	flag.Func("ignore-pid", "", func(value string) error {
		tags = append(tags, mustAtoi(value))
		return nil
	})

	flag.CommandLine.Parse(os.Args[2:])

	tagmap := make(map[uint32]bool)

	var curpid uint32 = uint32(os.Getpid())
	//var ppid uint32 = uint32(os.Getppid())

	fmt.Printf("Current PID %d\n", curpid)
	//	fmt.Printf("Parent PID %d\n", ppid)

	for _, i := range tags {
		tagmap[i] = true
		fmt.Printf("Ignore PID %d\n", i)
	}

	tagmap[curpid] = true
	//	tagmap[ppid] = true

	if *install_vcpkg {
		InstallVcRedist()
	}

	if *kill_processes != "" {
		KillProcesses(*kill_processes, tagmap)
	}

	os.Exit(0)
}

func restoreSystemDNSOnShutdown() {
	if boxdns.DnsManagerInstance != nil {
		_ = boxdns.DnsManagerInstance.SetSystemDNS(nil, true)
	}
}

func CheckResolvectl() {

}
