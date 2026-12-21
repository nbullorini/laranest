package cli

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbullorini/laranest/internal/config"
)

func TestDaemonUpdatePHP(t *testing.T) {
	t.Setenv("LARANEST_HOME", t.TempDir())
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/php/8.4/update", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"restarted":["shop"]}`))
	})
	mux.HandleFunc("POST /api/php/8.3/update", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"error":"PHP 8.3 is not installed"}`))
	})
	mux.HandleFunc("POST /api/php/8.2/update", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusBadGateway) // not JSON
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg := config.Config{PanelAddr: strings.TrimPrefix(srv.URL, "http://")}

	if restarted, err := daemonUpdatePHP(cfg, "8.4"); err != nil || len(restarted) != 1 {
		t.Errorf("8.4: got %v, %v", restarted, err)
	}
	if _, err := daemonUpdatePHP(cfg, "8.3"); err == nil || errors.Is(err, errDaemonDown) || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("8.3: want the API's error, got %v", err)
	}
	if _, err := daemonUpdatePHP(cfg, "8.1"); err == nil || errors.Is(err, errDaemonDown) { // 404, not JSON
		t.Errorf("8.1: want an error, got %v", err)
	}
	if _, err := daemonUpdatePHP(cfg, "8.2"); err == nil || errors.Is(err, errDaemonDown) {
		t.Errorf("8.2: want an error, got %v", err)
	}

	// Nothing listening: the caller updates locally.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	if _, err := daemonUpdatePHP(config.Config{PanelAddr: addr}, "8.4"); !errors.Is(err, errDaemonDown) {
		t.Errorf("no daemon: want errDaemonDown, got %v", err)
	}
}
