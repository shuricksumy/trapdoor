package vpnd

import (
	"context"
	"strings"
)

// jump sends packets from a built-in chain to one of trapdoor's.
type jump struct {
	table string // "" = filter
	from  string
	iface string // -i match; "" = every packet
	to    string
}

func (j jump) args(op string, pos ...string) []string {
	var a []string
	if j.table != "" {
		a = append(a, "-t", j.table)
	}
	a = append(append(a, op, j.from), pos...)
	if j.iface != "" {
		a = append(a, "-i", j.iface)
	}
	return append(a, "-j", j.to)
}

// addJump puts a jump first in its chain, unless it is there.
func addJump(ctx context.Context, sys System, j jump) (string, error) {
	if _, err := sys.Run(ctx, "iptables", j.args("-C")...); err == nil {
		return "", nil
	}
	return sys.Run(ctx, "iptables", j.args("-I", "1")...)
}

// dropJump takes a jump out. Best effort: it may not be there, or twice.
func dropJump(ctx context.Context, sys System, j jump) {
	for range 8 {
		if _, err := sys.Run(ctx, "iptables", j.args("-D")...); err != nil {
			return
		}
	}
}

// dropChain takes out a jump and the chain it goes to.
func dropChain(ctx context.Context, sys System, j jump) {
	dropJump(ctx, sys, j)
	var table []string
	if j.table != "" {
		table = []string{"-t", j.table}
	}
	_, _ = sys.Run(ctx, "iptables", append(table, "-F", j.to)...)
	_, _ = sys.Run(ctx, "iptables", append(table, "-X", j.to)...)
}

// defaultIface is the device of the default route, "" without one.
func defaultIface(ctx context.Context, sys System) string {
	out, _ := sys.Run(ctx, "ip", "route", "show", "default")
	f := strings.Fields(out)
	for i := 1; i < len(f); i++ {
		if f[i-1] == "dev" {
			return f[i]
		}
	}
	return ""
}
