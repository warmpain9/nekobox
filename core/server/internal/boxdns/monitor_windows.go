//go:build windows
package boxdns

import (
	"fmt"
	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	logger2 "github.com/sagernet/sing/common/logger"
	"sync"
)

var initOnce sync.Once

func Init() {
	initOnce.Do(func() {
		logger := logger2.NOP()
		updMonitor, err := tun.NewNetworkUpdateMonitor(logger)
		if err != nil {
			fmt.Println("Could not create NetworkUpdateMonitor")
			return
		}
		monitor, err := tun.NewDefaultInterfaceMonitor(updMonitor, logger, tun.DefaultInterfaceMonitorOptions{
			InterfaceFinder: control.NewDefaultInterfaceFinder(),
		})
		if err != nil {
			_ = updMonitor.Close()
			fmt.Println("Could not create DefaultInterfaceMonitor")
			return
		}
		DnsManagerInstance = &DnsManager{Monitor: monitor}
		monitor.RegisterCallback(DnsManagerInstance.HandleSystemDNS)
		if err = updMonitor.Start(); err != nil {
			fmt.Println("Could not start updMonitor")
			return
		}
		if err = monitor.Start(); err != nil {
			_ = updMonitor.Close()
			fmt.Println("Could not start monitor")
			return
		}
	})
}

var DnsManagerInstance *DnsManager

type DnsManager struct {
	mu      sync.Mutex
	Monitor tun.DefaultInterfaceMonitor
	lastIfc *control.Interface
}
