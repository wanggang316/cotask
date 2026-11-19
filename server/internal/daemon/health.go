package daemon

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// HealthAddr is the loopback address of the daemon's health/control server.
// COTASK_DAEMON_ADDR overrides it, so that a second daemon (a test, another
// workspace) can run next to the usual one.
var HealthAddr = envOr("COTASK_DAEMON_ADDR", "127.0.0.1:19514")

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// HealthInfo is the payload returned by GET /health.
type HealthInfo struct {
	Status   string   `json:"status"`
	PID      int      `json:"pid"`
	DaemonID string   `json:"daemonId"`
	Agents   []string `json:"agents"`
	Uptime   string   `json:"uptime"`
}

// health is the loopback control server. GET /health reports liveness and POST
// /shutdown cancels the daemon's run context for a graceful stop.
type health struct {
	started time.Time
	cancel  context.CancelFunc
	srv     *http.Server
	ln      net.Listener

	mu       sync.Mutex
	daemonID string
	agents   []string
}

// startHealth binds the loopback port (singleton lock) and serves the control
// endpoints. A bind failure means another daemon already owns the port.
func startHealth(cancel context.CancelFunc) (*health, error) {
	ln, err := net.Listen("tcp", HealthAddr)
	if err != nil {
		return nil, err
	}
	h := &health{
		started: time.Now(),
		cancel:  cancel,
		ln:      ln,
		agents:  []string{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", h.handleHealth)
	mux.HandleFunc("/shutdown", h.handleShutdown)
	h.srv = &http.Server{Handler: mux}
	go func() { _ = h.srv.Serve(ln) }()
	return h, nil
}

// setInfo records the daemon identity and managed agents reported by /health.
func (h *health) setInfo(daemonID string, agents []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.daemonID = daemonID
	if agents == nil {
		agents = []string{}
	}
	h.agents = agents
}

func (h *health) info() HealthInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	agents := h.agents
	if agents == nil {
		agents = []string{}
	}
	return HealthInfo{
		Status:   "ok",
		PID:      os.Getpid(),
		DaemonID: h.daemonID,
		Agents:   agents,
		Uptime:   time.Since(h.started).Round(time.Second).String(),
	}
}

func (h *health) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.info())
}

func (h *health) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "stopping"})
	go h.cancel()
}

func (h *health) shutdown(ctx context.Context) error {
	return h.srv.Shutdown(ctx)
}

// QueryHealth GETs the loopback /health endpoint. An error means no daemon is
// currently listening.
func QueryHealth(ctx context.Context) (*HealthInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+HealthAddr+"/health", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var info HealthInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, err
	}
	return &info, nil
}

// RequestShutdown POSTs the loopback /shutdown endpoint to gracefully stop a
// running daemon.
func RequestShutdown(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+HealthAddr+"/shutdown", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}
