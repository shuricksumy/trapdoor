package web

import (
	"fmt"

	"github.com/shuricksumy/trapdoor/internal/api"
)

// Amounts and speeds in messages.

func formatGB(mb int64) string {
	if mb < 1000 {
		return fmt.Sprintf("%d MB", mb)
	}
	if mb%1000 == 0 {
		return fmt.Sprintf("%d GB", mb/1000)
	}
	return fmt.Sprintf("%.1f GB", float64(mb)/1000)
}

func formatBytes(b int64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	}
	return fmt.Sprintf("%d kB", b/1000)
}

func formatSpeed(sp api.Speed) string {
	one := func(k int64) string {
		switch {
		case k == 0:
			return "unlimited"
		case k%1000 == 0:
			return fmt.Sprintf("%d Mbit/s", k/1000)
		case k > 1000:
			return fmt.Sprintf("%.1f Mbit/s", float64(k)/1000)
		}
		return fmt.Sprintf("%d kbit/s", k)
	}
	if sp.Down == sp.Up {
		return one(sp.Down)
	}
	return one(sp.Down) + " down / " + one(sp.Up) + " up"
}
