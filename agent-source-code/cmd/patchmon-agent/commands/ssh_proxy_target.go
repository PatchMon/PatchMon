package commands

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
)

// capabilitySSHProxyOwnAddress tells the server this agent only opens SSH proxy connections to its own machine.
const capabilitySSHProxyOwnAddress = "ssh-proxy-own-address"

const sshProxyDialTimeout = 20 * time.Second

// kube-proxy in IPVS mode puts every cluster service address on this interface, so an address on it is not this machine.
const ipvsInterface = "kube-ipvs0"

var errNotOwnAddress = errors.New("the target is not this machine: use localhost, or an address on one of its network interfaces")

func ownAddresses() (map[netip.Addr]bool, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	own := map[netip.Addr]bool{}
	for _, i := range ifaces {
		if i.Name == ipvsInterface {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok {
					own[ip.Unmap()] = true
				}
			}
		}
	}
	return own, nil
}

// ownTargets resolves host and keeps the addresses that belong to this machine.
func ownTargets(ctx context.Context, host string, lookup func(context.Context, string, string) ([]netip.Addr, error)) ([]netip.Addr, error) {
	addrs, err := lookup(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	own, err := ownAddresses()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		if a.IsLoopback() || own[a] {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, errNotOwnAddress
	}
	return out, nil
}

// dialOwnSSH connects to an SSH server on this machine. It dials the addresses it checked, not the name.
func dialOwnSSH(host string, port int, config *ssh.ClientConfig) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sshProxyDialTimeout)
	defer cancel()
	targets, err := ownTargets(ctx, host, net.DefaultResolver.LookupNetIP)
	if err != nil {
		return nil, err
	}
	var conn net.Conn
	for _, t := range targets {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(t.String(), strconv.Itoa(port)))
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, net.JoinHostPort(host, strconv.Itoa(port)), config)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return ssh.NewClient(c, chans, reqs), nil
}
