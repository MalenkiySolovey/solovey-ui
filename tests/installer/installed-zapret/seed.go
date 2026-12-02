package main

import (
	"database/sql"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

const (
	off = `{"zapret":{"outboundRef":"proof-a","enabled":false,"strategyRef":"proof-strategy"}}`
	on  = `{"zapret":{"outboundRef":"proof-a","enabled":true,"strategyRef":"proof-strategy"}}`
)

func main() {
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(action, path string) error {
	if action == "off-flow" || action == "on-denied" {
		return checkTraffic(action == "off-flow")
	}
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=rw")
	if err != nil {
		return err
	}
	defer db.Close()
	if action == "db-ready" {
		var tables int
		if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name IN ('outbounds', 'inbounds', 'settings')`).Scan(&tables); err != nil {
			return err
		}
		if tables != 3 {
			return fmt.Errorf("waiting for Panel's installed database bootstrap: %d/3 fixture tables", tables)
		}
		return nil
	}
	if action == "check-intent" {
		var options string
		if err := db.QueryRow(`SELECT options FROM outbounds WHERE tag = 'proof-a'`).Scan(&options); err != nil {
			return err
		}
		if options != on {
			return fmt.Errorf("enabled binding did not survive cold start")
		}
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch action {
	case "seed":
		for i, tag := range []string{"proof-a", "proof-b"} {
			options := `{}`
			if i == 0 {
				options = off
			}
			if _, err := tx.Exec(`INSERT INTO outbounds (type, tag, options) VALUES ('direct', ?, ?)`, tag, []byte(options)); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO inbounds (type, tag, tls_id, options) VALUES ('mixed', ?, 0, ?)`, tag+"-in",
				[]byte(fmt.Sprintf(`{"listen":"127.0.0.1","listen_port":%d}`, 18180+i))); err != nil {
				return err
			}
		}
		const route = `{"log":{"level":"info"},"route":{"rules":[{"inbound":["proof-a-in"],"action":"route","outbound":"proof-a"},{"inbound":["proof-b-in"],"action":"route","outbound":"proof-b"}],"final":"proof-b"}}`
		for key, value := range map[string]string{"config": route, "webPort": "15443", "coreMaintenance": "false", "zapret.enabled": "false"} {
			if err := setting(tx, key, value); err != nil {
				return err
			}
		}
	case "on", "off":
		binding, enabled := off, "false"
		if action == "on" {
			binding, enabled = on, "true"
		}
		if _, err := tx.Exec(`UPDATE outbounds SET options = ? WHERE tag = 'proof-a'`, []byte(binding)); err != nil {
			return err
		}
		if err := setting(tx, "zapret.enabled", enabled); err != nil {
			return err
		}
	default:
		return fmt.Errorf("invalid fixture action %q", action)
	}
	return tx.Commit()
}

func setting(tx *sql.Tx, key, val string) error {
	if _, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, key); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)`, key, val)
	return err
}

func checkTraffic(allow bool) error {
	panelClient := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	panel, err := panelClient.Get("http://127.0.0.1:15443/")
	if err != nil {
		return fmt.Errorf("Panel HTTP not ready: %w", err)
	}
	panel.Body.Close()
	if panel.StatusCode >= 500 {
		return fmt.Errorf("Panel returned HTTP %d", panel.StatusCode)
	}
	if !allow {
		for _, port := range []string{"18180", "18181"} {
			conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+port, time.Second)
			if err == nil {
				conn.Close()
				return fmt.Errorf("Core started with unqualified A")
			}
		}
		return nil
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	const payload = "solovey-off-control"
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, payload)
	})}
	go server.Serve(listener)
	defer server.Close()
	for _, port := range []string{"18180", "18181"} {
		proxy := &url.URL{Scheme: "http", Host: "127.0.0.1:" + port}
		transport := &http.Transport{Proxy: http.ProxyURL(proxy)}
		client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
		resp, err := client.Get("http://" + listener.Addr().String() + "/")
		if err != nil {
			return fmt.Errorf("inbound %s: %w", port, err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
		resp.Body.Close()
		transport.CloseIdleConnections()
		if err != nil || resp.StatusCode != 200 || string(body) != payload {
			return fmt.Errorf("inbound %s did not return the control payload (status=%d)", port, resp.StatusCode)
		}
	}
	return nil
}
