package fyrebubbletea

import (
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// ReachabilityProbe probes current network connectivity (injectable for tests).
type ReachabilityProbe func(ctx context.Context) fyrebridge.ReachabilityState

// ReachabilityMonitor tracks live terminal network reachability using either
// an injected probe or a lightweight env/TCP probe, forwarding changes to an
// attached Engine and optionally auto-reloading disconnected tabs on reconnect.
type ReachabilityMonitor struct {
	mu                    sync.RWMutex
	probe                 ReachabilityProbe
	targetAddr            string
	current               fyrebridge.ReachabilityState
	autoReloadOnReconnect bool
	engine                *Engine
	listeners             []func(fyrebridge.ReachabilityState)

	cancelMu sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
}

// NewReachabilityMonitor creates a ReachabilityMonitor. If probe is nil, the
// default env (`FYRE_OFFLINE`) + optional TCP dial probe is used.
func NewReachabilityMonitor(engine *Engine, probe ReachabilityProbe) *ReachabilityMonitor {
	m := &ReachabilityMonitor{
		engine: engine,
		current: fyrebridge.ReachabilityState{
			IsConnected:   true,
			InterfaceKind: "ethernet",
		},
		autoReloadOnReconnect: true,
	}
	if probe != nil {
		m.probe = probe
	} else {
		m.probe = m.defaultProbe
	}
	return m
}

// SetTargetAddr configures an optional host:port for the default TCP dial probe.
func (m *ReachabilityMonitor) SetTargetAddr(addr string) {
	m.mu.Lock()
	m.targetAddr = strings.TrimSpace(addr)
	m.mu.Unlock()
}

// SetAutoReloadOnReconnect toggles automatic reload of disconnected tabs when
// reachability transitions from offline to online.
func (m *ReachabilityMonitor) SetAutoReloadOnReconnect(enabled bool) {
	m.mu.Lock()
	m.autoReloadOnReconnect = enabled
	m.mu.Unlock()
}

// AutoReloadOnReconnect reports whether auto-reload on reconnect is enabled.
func (m *ReachabilityMonitor) AutoReloadOnReconnect() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.autoReloadOnReconnect
}

// OnChange subscribes fn to reachability transitions.
func (m *ReachabilityMonitor) OnChange(fn func(fyrebridge.ReachabilityState)) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	m.listeners = append(m.listeners, fn)
	m.mu.Unlock()
}

// Current returns the latest observed ReachabilityState.
func (m *ReachabilityMonitor) Current() fyrebridge.ReachabilityState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current
}

// CheckNow runs the probe once, updates the host if changed, and triggers
// AutoReloadOnReconnect when recovering from offline to online.
func (m *ReachabilityMonitor) CheckNow(ctx context.Context) fyrebridge.ReachabilityState {
	m.mu.RLock()
	probe := m.probe
	m.mu.RUnlock()
	if probe == nil {
		return m.Current()
	}
	next := probe(ctx)
	m.applyState(next)
	return next
}

// SetState manually injects a ReachabilityState (useful for deterministic tests or CLI toggles).
func (m *ReachabilityMonitor) SetState(state fyrebridge.ReachabilityState) {
	m.applyState(state)
}

func (m *ReachabilityMonitor) applyState(next fyrebridge.ReachabilityState) {
	m.mu.Lock()
	prev := m.current
	changed := prev != next
	m.current = next
	eng := m.engine
	autoReload := m.autoReloadOnReconnect
	listeners := make([]func(fyrebridge.ReachabilityState), len(m.listeners))
	copy(listeners, m.listeners)
	m.mu.Unlock()

	if eng != nil && eng.Host != nil {
		_ = eng.Host.SetNetworkReachability(next)
	}
	if changed {
		for _, fn := range listeners {
			fn(next)
		}
		if !prev.IsConnected && next.IsConnected && autoReload && eng != nil {
			eng.reloadDisconnectedTabs()
		}
	}
}

// Start begins periodic background reachability polling until Stop or ctx cancellation.
func (m *ReachabilityMonitor) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	m.Stop()

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	m.cancelMu.Lock()
	m.cancel = cancel
	m.done = done
	m.cancelMu.Unlock()

	go func() {
		defer close(done)
		m.CheckNow(runCtx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				m.CheckNow(runCtx)
			}
		}
	}()
}

// Stop stops background polling cleanly and waits for the goroutine to exit.
func (m *ReachabilityMonitor) Stop() {
	m.cancelMu.Lock()
	cancel := m.cancel
	done := m.done
	m.cancel = nil
	m.done = nil
	m.cancelMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (m *ReachabilityMonitor) detach() {
	m.mu.Lock()
	m.engine = nil
	m.listeners = nil
	m.mu.Unlock()
}

func (m *ReachabilityMonitor) defaultProbe(ctx context.Context) fyrebridge.ReachabilityState {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("FYRE_OFFLINE"))); v == "1" || v == "true" {
		return fyrebridge.ReachabilityState{
			IsConnected:   false,
			InterfaceKind: "none",
		}
	}
	m.mu.RLock()
	addr := m.targetAddr
	m.mu.RUnlock()
	if addr != "" {
		dialer := net.Dialer{Timeout: 500 * time.Millisecond}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return fyrebridge.ReachabilityState{
				IsConnected:   false,
				InterfaceKind: "none",
			}
		}
		_ = conn.Close()
		return fyrebridge.ReachabilityState{
			IsConnected:   true,
			InterfaceKind: "tcp",
		}
	}
	return fyrebridge.ReachabilityState{
		IsConnected:   true,
		InterfaceKind: "local",
	}
}
