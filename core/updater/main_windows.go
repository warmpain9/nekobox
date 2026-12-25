package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func LaunchCmd(cmd *exec.Cmd) error {
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func Launch(Path string, Args ...string) error {
	log.Println(Path, Args)
	cmd := exec.Command(Path, Args...)
	return LaunchCmd(cmd)
}

func main() {
	// update & launcher
	exe, err := os.Executable()
	if err != nil {
		panic(err.Error())
	}
	log.Println(os.Args)

	version := flag.String("version", "", "version")
	chocolatey_source := flag.String("chocolatey_source", "", "install with chocolatey from source")
	winget_install := flag.Bool("winget_install", false, "install with winget")
	verbose := flag.Bool("verbose", false, "verbose mode")
	name := flag.String("name", "nekobox", "software name")

	flag.Parse()

	// Get the positional arguments
	args := flag.Args()
	if len(args) < 2 {
		log.Fatalf("usage: updater <package> <install_dir> [args...]")
	}
	wd := args[1]
	box := args[0]
	exe = filepath.Base(os.Args[0])
	log.Println("exe:", exe, "exe dir:", wd, "box: ", box)

	time.Sleep(1 * time.Second)
	// 1. update files
	LaunchInstaller(box, wd, *version, *chocolatey_source, *winget_install, *verbose, *name)
	// 2. start
	if err := os.Chdir(wd); err != nil {
		log.Printf("failed to chdir to %s: %v", wd, err)
	} else {
		exec.Command("./nekobox.exe", args[2:]...).Start()
	}
}

func LaunchInstaller(updatePackagePath string, installPath string, version string, chocolatey_source string, winget_install bool, verbose bool, name string) {
	fmt.Printf("package %s install %s version %s name %s", updatePackagePath, installPath, version, name)

	if winget_install {
		winget_install = version != "" && updatePackagePath != "" && installPath != ""
	}
	if chocolatey_source != "" {
		log.Println("chocolatey auto-install is disabled in this fork")
	}
	if winget_install {
		if strings.ContainsAny(updatePackagePath, " \t\r\n\"") || strings.HasPrefix(updatePackagePath, "-") {
			log.Fatalf("invalid winget package identifier: %q", updatePackagePath)
		}
		for _, ch := range version {
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '.' || ch == '_' || ch == '-') {
				log.Fatalf("invalid winget version: %q", version)
			}
		}
		if err := Launch("winget", "install", "--version", version, updatePackagePath, "--override", "/S /WINGET=1 /UNPACK=1 /D="+filepath.Clean(installPath)); err != nil {
			log.Printf("winget install failed: %v", err)
		}
	} else {
		if updatePackagePath != "" && installPath != "" {
			if err := Launch(updatePackagePath, "/S", "/UNPACK=1", "/CHOCOLATEY=0", "/D="+filepath.Clean(installPath)); err != nil {
				log.Printf("installer launch failed: %v", err)
			}
		}
	}
}
