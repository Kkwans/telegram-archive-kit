//go:build windows

package main

import (
	"net"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProxyInterfaceDTO describes a Windows network adapter selectable as the
// physical egress interface for TAK's embedded Mihomo sidecar.
type ProxyInterfaceDTO struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Index       uint32 `json:"index"`
	IPv4        string `json:"ipv4,omitempty"`
	HasGateway  bool   `json:"hasGateway"`
	Physical    bool   `json:"physical"`
	Preferred   bool   `json:"preferred"`
}

type netAdapterCandidate struct {
	Name        string
	Description string
	Index       uint32
	IfType      uint32
	IPv4        string
	HasGateway  bool
	OperUp      bool
}

const (
	ifTypeEthernetCsmacd   = 6
	ifTypeSoftwareLoopback = 24
	ifTypePropVirtual      = 53
	ifTypeIEEE80211        = 71
	ifTypeTunnel           = 131
)

var virtualAdapterKeywords = []string{
	"wintun", "meta tunnel", "flclash", "clash", "mihomo", "sing-box",
	"tailscale", "wireguard", "tap-windows", "tap-win", "openvpn",
	"vmware", "vmnet", "hyper-v", "vethernet", "virtualbox", "vbox",
	"zerotier", "radmin", "utun", "loopback", "teredo", "isatap",
	"km-test", "nodebabylink", "nordlynx", "tun ", "tunnel", "virtual",
}

func isVirtualAdapter(name, description string, ifType uint32) bool {
	if ifType == ifTypeSoftwareLoopback || ifType == ifTypeTunnel || ifType == ifTypePropVirtual {
		return true
	}
	combined := strings.ToLower(strings.TrimSpace(name) + " " + strings.TrimSpace(description))
	for _, kw := range virtualAdapterKeywords {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

// selectPhysicalInterface filters UP adapters and ranks real physical NICs
// (Ethernet/Wi-Fi with an active IPv4 default gateway) ahead of virtual TUNs.
func selectPhysicalInterface(candidates []netAdapterCandidate) ([]ProxyInterfaceDTO, string) {
	out := make([]ProxyInterfaceDTO, 0, len(candidates))
	bestIdx := -1
	bestScore := -1
	for _, c := range candidates {
		if !c.OperUp || strings.TrimSpace(c.Name) == "" {
			continue
		}
		if c.IfType == ifTypeSoftwareLoopback {
			continue
		}
		physical := !isVirtualAdapter(c.Name, c.Description, c.IfType)
		dto := ProxyInterfaceDTO{
			Name:        c.Name,
			Description: c.Description,
			Index:       c.Index,
			IPv4:        c.IPv4,
			HasGateway:  c.HasGateway,
			Physical:    physical,
		}
		score := 0
		if physical {
			score += 100
		}
		if c.HasGateway {
			score += 50
		}
		if c.IPv4 != "" {
			score += 20
		}
		if c.IfType == ifTypeEthernetCsmacd {
			score += 12
		} else if c.IfType == ifTypeIEEE80211 {
			score += 10
		}
		if physical && c.HasGateway && score > bestScore {
			bestScore = score
			bestIdx = len(out)
		}
		out = append(out, dto)
	}
	preferred := ""
	if bestIdx >= 0 {
		out[bestIdx].Preferred = true
		preferred = out[bestIdx].Name
	}
	return out, preferred
}

func listWindowsNetworkInterfaces() ([]ProxyInterfaceDTO, string) {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS | windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(32 * 1024)
	var buf []byte
	for i := 0; i < 4; i++ {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil, ""
		}
	}
	var candidates []netAdapterCandidate
	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		name := windows.UTF16PtrToString(aa.FriendlyName)
		desc := windows.UTF16PtrToString(aa.Description)
		ipv4 := ""
		for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
			if ua.Address.Sockaddr == nil {
				continue
			}
			sa, err := ua.Address.Sockaddr.Sockaddr()
			if err != nil {
				continue
			}
			if sa4, ok := sa.(*syscall.SockaddrInet4); ok {
				ip := net.IP(sa4.Addr[:])
				if !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
					ipv4 = ip.String()
					break
				}
			}
		}
		hasGw := false
		for gw := aa.FirstGatewayAddress; gw != nil; gw = gw.Next {
			if gw.Address.Sockaddr == nil {
				continue
			}
			if sa, err := gw.Address.Sockaddr.Sockaddr(); err == nil {
				if sa4, ok := sa.(*syscall.SockaddrInet4); ok && !net.IP(sa4.Addr[:]).IsUnspecified() {
					hasGw = true
					break
				}
			}
		}
		candidates = append(candidates, netAdapterCandidate{
			Name:        name,
			Description: desc,
			Index:       aa.IfIndex,
			IfType:      aa.IfType,
			IPv4:        ipv4,
			HasGateway:  hasGw,
			OperUp:      aa.OperStatus == windows.IfOperStatusUp,
		})
	}
	return selectPhysicalInterface(candidates)
}
