//go:build !darwin

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"nekobox_core/gen"
	main_sing "nekobox_core/gen/main_sing"
	"nekobox_core/internal"
	"nekobox_core/internal/boxdns"
	"nekobox_core/internal/boxmain"
	_ "nekobox_core/internal/distro/all"
	"net"
	"os"
	"os/signal"
	"runtime"
	runtimeDebug "runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/apache/thrift/lib/go/thrift"
	C "github.com/sagernet/sing-box/constant"
)

var shutdownOnce sync.Once

func shutdownCore(srv *thrift.TSimpleServer) {
	shutdownOnce.Do(func() {
		_ = internal.ResetSystemProxy()
		restoreSystemDNSOnShutdown()
		if srv != nil {
			_ = srv.Stop()
		}

		internal.InstanceMu.Lock()
		inst := internal.BoxInstance
		cancel := internal.InstanceCancel
		extra := internal.ExtraProcess
		internal.BoxInstance = nil
		internal.InstanceCancel = nil
		internal.ExtraProcess = nil
		internal.InstanceMu.Unlock()

		if inst != nil {
			closeCtx, closed := context.WithCancel(context.Background())
			go boxmain.CloseMonitor(closeCtx)
			if cancel != nil {
				cancel()
			}
			_ = inst.Close()
			closed()
		}
		if extra != nil {
			extra.Stop()
		}
	})
}

func RunCore(addr net.Addr, _debug *bool) {
	wsainit()

	internal.Debug = *_debug

	log.Printf("Ruleset dir is %s", internal.GetRulesetCachedir())

	boxmain.DisableColor()
	// RPC
	go func() {
		wsainit()
		network := addr.Network()
		address := addr.String()
		for {
			time.Sleep(100 * time.Millisecond)
			conn, err := net.Dial(network, address)
			if err == nil {
				conn.Close()
				fmt.Printf("Core listening at %v\n", address)
				if network == "unix" {
					_ = os.Chmod(address, 0660)
				}
				return
			}
		}
	}()
	{
		transportFactory := thrift.NewTBufferedTransportFactory(8192)
		config := &thrift.TConfiguration{
			ConnectTimeout: time.Second * 2,  // 2 second connection timeout
			SocketTimeout:  time.Second * 10, // 10 second socket read/write timeout
			MaxMessageSize: 1024 * 1024 * 50, // 50 MB maximum message size
		}

		// 2. Create the TBinaryProtocolFactory using the configuration
		protocolFactory := thrift.NewTBinaryProtocolFactoryConf(config)
		wsainit()

		transport := thrift.NewTServerSocketFromAddrTimeout(addr, 0)
		handler := &server{}
		processor := gen.NewLibcoreServiceProcessor(handler)
		srv := thrift.NewTSimpleServer4(processor, transport, transportFactory, protocolFactory)

		osSignals := make(chan os.Signal, 1)
		signal.Notify(osSignals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		go func() {
			if _, ok := <-osSignals; ok {
				signal.Stop(osSignals)
				shutdownCore(srv)
				os.Exit(0)
			}
		}()

		if err := srv.Serve(); err != nil {
			log.Printf("Thrift server stopped: %v", err)
		}
		shutdownCore(srv)
	}
}

func isTrustedWindowsRedirectPipe(p string) bool {
	var suffix string
	switch {
	case strings.HasPrefix(p, `\\.\pipe\iblis_task_stdout_`):
		suffix = strings.TrimPrefix(p, `\\.\pipe\iblis_task_stdout_`)
	case strings.HasPrefix(p, `\\.\pipe\iblis_task_stderr_`):
		suffix = strings.TrimPrefix(p, `\\.\pipe\iblis_task_stderr_`)
	case strings.HasPrefix(p, `\\.\pipe\iblis_core_stdout_`):
		suffix = strings.TrimPrefix(p, `\\.\pipe\iblis_core_stdout_`)
	case strings.HasPrefix(p, `\\.\pipe\iblis_core_stderr_`):
		suffix = strings.TrimPrefix(p, `\\.\pipe\iblis_core_stderr_`)
	default:
		return false
	}
	if len(suffix) == 0 {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		c := suffix[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func main() {
	skip_environment_lookup := false
	{
		len_os_args := len(os.Args)
		if len_os_args > 1 {
			first_arg := os.Args[1]
			switch first_arg {
			case "sing-box":
				os.Args = os.Args[1:]
				main_sing.MainFunc()
				return
			case "core":
				skip_environment_lookup = true
			}
			switch runtime.GOOS {
			case "windows":
				switch first_arg {
				case "launch-server-mode":
					if len_os_args > 2 {
						fmt.Printf("nekobox_core launcher mode")
						if err := doRun(os.Args[2]); err != nil {
							fmt.Fprintf(os.Stderr, "doRun failed: %v\n", err)
							os.Exit(1)
						}
						return
					}
				case "-installer-mode":
					fmt.Println("nekobox_core installer mode")
					InstallerMode()
					return
				}
			}
		}
	}
	if !skip_environment_lookup {
		v, ok := os.LookupEnv("InTheNameOf")
		if ok {
			ok = (v == "Iblis")
		}
		if !ok {
			main_sing.MainFunc()
			return
		}
	} else {
		var args []string
		args = append(args, os.Args[0])
		args = append(args, os.Args[2:]...)
		os.Args = args
	}

	var _admin *bool
	var _save *bool
	var _waitpid *int

	_port := flag.Int("port", 19810, "Port")
	_addr := flag.String("address", "127.0.0.1", "Address")
	_sock := flag.String("socket", "", "Unix Domain Socket")
	_debug := flag.Bool("debug", false, "Debug mode")
	_arg0 := flag.String("argv0", os.Args[0], "Replace first argument")
	_ruleset_cachedir := flag.String("ruleset-cache-directory", "", "Set ruleset cache directory")

	var comment string
	if runtime.GOOS == "windows" {
		comment = "Register windows elevated task for executable"
	} else {
		CheckResolvectl()
		comment = "Set admin capabilities to executable"
	}
	_save = flag.Bool("save", false, comment)

	_admin = flag.Bool("admin", false, "Run in admin mode")

	_waitpid = flag.Int("waitpid", 0, "After pid finished, force quit")

	redirectOutput := flag.String("redirect-output", "", "Path to redirect stdout (e.g. named pipe or file)")
	redirectError := flag.String("redirect-error", "", "Path to redirect stderr (e.g. named pipe or file)")

	flag.CommandLine.Parse(os.Args[1:])

	var cachedir string
	cachedir = os.Getenv("NEKOBOX_RULESET_CACHE_DIRECTORY")

	if cachedir == "" {
		cachedir = *_ruleset_cachedir
	}

	internal.SetRulesetCachedir(cachedir)

	os.Args[0] = *_arg0

	if *_admin {
		// works on linux only
		restartAsAdmin(*_save)
	}

	elevated, _ := isElevated()
	if elevated && (*redirectError != "" || *redirectOutput != "") {
		if runtime.GOOS == "windows" {
			if *redirectError != "" && !isTrustedWindowsRedirectPipe(*redirectError) {
				fmt.Fprintf(os.Stderr, "Refusing untrusted elevated error redirect target\n")
				os.Exit(1)
			}
			if *redirectOutput != "" && !isTrustedWindowsRedirectPipe(*redirectOutput) {
				fmt.Fprintf(os.Stderr, "Refusing untrusted elevated output redirect target\n")
				os.Exit(1)
			}
		} else {
			fmt.Fprintf(os.Stderr, "Refusing elevated file redirect on Unix\n")
			os.Exit(1)
		}
	}

	// Redirect stderr and logs if flag is provided
	if *redirectError != "" {
		errFile, err := os.OpenFile(*redirectError, os.O_WRONLY, 0)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to open error redirect target: %v\n", err)
			os.Exit(1)
		}
		defer errFile.Close()
		os.Stderr = errFile
		log.SetOutput(errFile)
	}

	// Redirect stdout if flag is provided
	if *redirectOutput != "" {
		outFile, err := os.OpenFile(*redirectOutput, os.O_WRONLY, 0)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to open output redirect target: %v\n", err)
			os.Exit(1)
		}
		defer outFile.Close()
		os.Stdout = outFile
	}

	pid := *_waitpid
	if pid != 0 {
		go func() {
			err := WaitForProcessExit(pid)
			if err != nil {
				fmt.Println("Error waiting for process:", err)
			} else {
				fmt.Println("Process exited.")
			}
			shutdownCore(nil)
			os.Exit(1) // Exit the whole program when done
		}()
	}

	runtimeDebug.SetMemoryLimit(2 * 1024 * 1024 * 1024) // 2GB
	go func() {
		samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		const maxHeapBytes = uint64(1536 * 1024 * 1024)
		for {
			time.Sleep(2 * time.Second)
			metrics.Read(samples)
			if samples[0].Value.Kind() == metrics.KindUint64 && samples[0].Value.Uint64() > maxHeapBytes {
				log.Println("Memory has reached 1.5 GiB, shutting down cleanly")
				shutdownCore(nil)
				os.Exit(1)
			}
		}
	}()

	if runtime.GOOS == "windows" {
		err := checkTaskScheduler(*_save)
		if err != nil {
			if *_debug {
				log.Printf("%v", err)
			}
		}

		if *_admin {
			elevated, _ := isElevated()
			if !elevated {
				code, err := runAdmin()
				if err != nil {
					fmt.Fprintf(os.Stderr, "Failed to run as admin: %v\n", err)
				}
				os.Exit(code)
			}
		}
	}

	fmt.Println("sing-box:", C.Version)
	fmt.Println()

	testCtx, cancelTests = context.WithCancel(context.Background())
	var addr net.Addr
	var err error
	socket := *_sock
	if socket != "" {
		goto unix_resolve
	} else {
		if *_port < 0 {
			socket = *_addr
			goto unix_resolve
		}
		listenAddr := *_addr + ":" + strconv.Itoa(*_port)
		addr, err = net.ResolveTCPAddr("tcp", listenAddr)
	}

	goto unix_unresolve
unix_resolve:
	{
		addr, err = net.ResolveUnixAddr("unix", socket)
	}
unix_unresolve:

	if err != nil {
		log.Fatalf("error resolving thrift server address: %v", err)
	}
	boxdns.Init()
	RunCore(addr, _debug)
}
