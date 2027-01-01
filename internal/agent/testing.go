package agent

import "time"

// FastConnectForTest shortens the waits of Connect during a test of another
// package.
func FastConnectForTest(t interface{ Cleanup(func()) }) {
	a, b, c := connectRetryMin, connectRetryMax, connectRefused
	connectRetryMin, connectRetryMax, connectRefused = 10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { connectRetryMin, connectRetryMax, connectRefused = a, b, c })
}

// CutForTest drops the connection as a broken network would.
func (t *Tunnel) CutForTest() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.link != nil {
		_ = t.link.conn.Conn.Close()
	}
}
