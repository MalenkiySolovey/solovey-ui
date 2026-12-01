//go:build !minimal

package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MalenkiySolovey/solovey-host/operationref"
	"github.com/MalenkiySolovey/solovey-ui/componenthost"
	"github.com/MalenkiySolovey/solovey-ui/componenthost/enabledstate"
	"github.com/MalenkiySolovey/solovey-ui/componenthost/installstate"
	"github.com/MalenkiySolovey/solovey-ui/componenthost/registry"
	"github.com/MalenkiySolovey/solovey-ui/componenthost/supervisor"
	coreruntime "github.com/MalenkiySolovey/solovey-ui/core/runtime"
	"github.com/MalenkiySolovey/solovey-ui/internal/components/manifest"
	"github.com/MalenkiySolovey/solovey-ui/service"
	_ "github.com/MalenkiySolovey/solovey-ui/testsupport/blockcheckfixture"
)

type suiteFrame struct {
	Kind         string
	Job          operationref.Job
	Progress     struct{ GroupsDone, ProbesDone int }
	HistorySaved *bool
}

func TestBlockCheckProductionStreamPreservesDeadlineAndExactCancellation(t *testing.T) {
	owner, registered := registry.ComponentByID("blockcheck")
	if !registered {
		t.Fatal("BlockCheck fixture was not registered")
	}
	const (
		catalogKey        = "blockcheckGroupsV1"
		historyKey        = "blockcheckHistoryV1"
		historyRunTable   = "blockcheck_history_run_v3"
		historyGroupTable = "blockcheck_history_group_v3"
	)
	storage := owner.Manifest.Database
	if !slices.Contains(storage.Settings, catalogKey) || !slices.Contains(storage.Settings, historyKey) ||
		!slices.Contains(storage.Tables, historyRunTable) || !slices.Contains(storage.Tables, historyGroupTable) || storage.SchemaVersion != "3" {
		t.Fatalf("unexpected BlockCheck storage ownership: %+v", storage)
	}
	for _, useHTTP2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("http2=%t", useHTTP2), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "installed.json")
			t.Setenv(installstate.InstalledFileEnv, path)
			if _, err := installstate.SetInstalled(path, []manifest.Manifest{owner.Manifest}, owner.Manifest.ID, true); err != nil {
				t.Fatal(err)
			}
			db := initWebRouterTestDB(t)
			const base = "/qualification+v1/"
			setWebRouterSetting(t, db, "webPath", base)
			setWebRouterSetting(t, db, enabledstate.SettingKey(owner.Manifest.ID), "true")
			setWebRouterSetting(t, db, catalogKey, `{"schema":"solovey.blockcheck.groups/v1","groups":[
				{"id":"first","name":"Local fixture","targets":[{"name":"No DNS for literal","host":"9.9.9.9","probes":["dns"]}]},
				{"id":"second","name":"Closing fixture","targets":[{"name":"Synthetic CONNECT target","host":"9.9.9.9","probes":["http"]}]}
			]}`)
			connected := make(chan (<-chan error), 1)
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// This loopback sink never forwards CONNECT or opens a destination socket.
				if r.Method != http.MethodConnect || r.Host != "9.9.9.9:80" {
					t.Error("the selected proxy did not receive the admitted literal")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				conn, rw, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error("fixture cannot accept CONNECT", err)
					return
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(7 * time.Second))
				_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
				if err := rw.Flush(); err != nil {
					return
				}
				if head, err := http.ReadRequest(rw.Reader); err != nil || head.Method != http.MethodHead || head.Host != "9.9.9.9" {
					t.Error("fixture did not receive the HTTP probe", err)
					return
				}
				closed := make(chan error, 1)
				connected <- closed
				_, err = rw.ReadByte() // Return only after cancellation or the fixture deadline.
				closed <- err
			}))
			t.Cleanup(proxy.Close)
			core := coreruntime.NewCore()
			if err := core.Start(fmt.Appendf(nil, `{"outbounds":[{"type":"http","tag":"fixture","server":"127.0.0.1","server_port":%d}]}`, proxy.Listener.Addr().(*net.TCPAddr).Port)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = core.Stop() })
			runtime := service.NewRuntime(core)
			previous := service.DefaultRuntime()
			service.SetDefaultRuntime(runtime)
			t.Cleanup(func() { service.SetDefaultRuntime(previous) })
			t.Cleanup(func() { stopWebRouterTestWriters(t, runtime) })
			lifecycle := supervisor.New(componenthost.Deps{})
			if err := lifecycle.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := lifecycle.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = lifecycle.Stop(context.Background()) })
			password := rand.Text()
			users := service.UserService{Runtime: runtime}
			if err := users.UpdateFirstUser("admin", password); err != nil {
				t.Fatal(err)
			}
			if err := db.Table("users").Where("id = ?", 1).Update("force_password_reset", false).Error; err != nil {
				t.Fatal(err)
			}
			panel, err := NewServer(WithRuntime(runtime), WithComponents(productComponentFixture(runtime)))
			if err != nil {
				t.Fatal(err)
			}
			router, err := panel.initRouter()
			if err != nil {
				t.Fatal(err)
			}
			streamReturned := make(chan struct{}, 3)
			server := httptest.NewUnstartedServer(nil)
			// Each fixture represents a separate client for the process-wide rate limit.
			peer := fmt.Sprintf("[2001:db8::%x]:12345", server.Listener.Addr().(*net.TCPAddr).Port)
			server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.RemoteAddr = peer
				if r.URL.Path == base+"api/components/blockcheck/run/stream" {
					defer func() { streamReturned <- struct{}{} }()
				}
				router.ServeHTTP(w, r)
			})
			server.Config.WriteTimeout = time.Second
			if useHTTP2 {
				server.EnableHTTP2 = true
				server.StartTLS()
			} else {
				server.Start()
			}
			t.Cleanup(server.Close)
			authServer := httptest.NewServer(server.Config.Handler)
			t.Cleanup(authServer.Close)
			loginRuntimeTransportFixtureAtBase(t, authServer.Client(), authServer.URL, password, base)
			server.Client().Jar = authServer.Client().Jar
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			endpoint := server.URL + base + "api/"
			csrf, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"csrf", nil)
			get, err := server.Client().Do(csrf)
			if err != nil {
				t.Fatal(err)
			}
			var token struct{ Obj struct{ Token string } }
			decodeErr := json.NewDecoder(io.LimitReader(get.Body, 16384)).Decode(&token)
			_ = get.Body.Close()
			if decodeErr != nil || token.Obj.Token == "" {
				t.Fatal("missing session CSRF token", decodeErr)
			}
			post := func(route string, body any) *http.Response {
				t.Helper()
				data, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"components/blockcheck/run/"+route, bytes.NewReader(data))
				req.Header.Set("Origin", server.URL)
				req.Header.Set("X-CSRF-Token", token.Obj.Token)
				req.Header.Set("Content-Type", "application/json")
				if route == "stream" {
					req.Header.Set("Accept-Encoding", "gzip")
				}
				response, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				return response
			}
			groups, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"components/blockcheck/groups", nil)
			catalogResponse, err := server.Client().Do(groups)
			if err != nil {
				t.Fatal(err)
			}
			var catalog struct{ Obj struct{ Revision string } }
			decodeErr = json.NewDecoder(io.LimitReader(catalogResponse.Body, 16384)).Decode(&catalog)
			_ = catalogResponse.Body.Close()
			if decodeErr != nil || catalogResponse.StatusCode != http.StatusOK || catalog.Obj.Revision == "" {
				t.Fatal("catalog fixture was not admitted", decodeErr)
			}
			request := map[string]any{"all": true, "catalogRevision": catalog.Obj.Revision, "family": "ipv4",
				"path": map[string]string{"mode": "OUTBOUND", "ref": "fixture"}}
			readStarted := func(stream *http.Response) (*json.Decoder, suiteFrame) {
				t.Helper()
				if stream.StatusCode != http.StatusOK || stream.Header.Get("Content-Encoding") != "" ||
					stream.Header.Get("Cache-Control") != "no-store" || stream.Header.Get("X-Accel-Buffering") != "no" ||
					!strings.HasPrefix(stream.Header.Get("Content-Type"), "application/x-ndjson") || useHTTP2 && stream.ProtoMajor != 2 {
					t.Fatalf("wrong stream transport: %d %s %v", stream.StatusCode, stream.Proto, stream.Header)
				}
				decoder := json.NewDecoder(io.LimitReader(stream.Body, 64<<10))
				var started suiteFrame
				if err := decoder.Decode(&started); err != nil || started.Kind != "started" || !started.Job.CancelSupported {
					t.Fatalf("missing cancellable operation: %+v %v", started, err)
				}
				return decoder, started
			}
			waitForProxy := func() <-chan error {
				t.Helper()
				select {
				case closed := <-connected:
					return closed
				case <-ctx.Done():
					t.Fatal("the suite never reached the controlled loopback proxy")
					return nil
				}
			}
			waitForHandler := func() {
				t.Helper()
				select {
				case <-streamReturned:
				case <-ctx.Done():
					t.Fatal("the streaming handler did not return")
				}
			}
			firstStream := post("stream", request)
			defer firstStream.Body.Close()
			decoder, started := readStarted(firstStream)
			waitForProxy()
			cancelJob := func(id string, success bool) {
				t.Helper()
				res := post("cancel", map[string]string{"operationId": id})
				defer res.Body.Close()
				var body struct{ Success bool }
				if err := json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&body); err != nil || res.StatusCode != http.StatusOK || body.Success != success {
					t.Fatalf("wrong cancellation disposition: %d %v %v", res.StatusCode, body.Success, err)
				}
			}
			cancelJob("nolonger-current", false)
			// Cross the listener's deadline while no new stream frames are being sent.
			time.Sleep(1200 * time.Millisecond)
			cancelJob(started.Job.OperationID, true)
			readTerminal := func(decoder *json.Decoder) suiteFrame {
				t.Helper()
				var last suiteFrame
				for {
					var event suiteFrame
					if err := decoder.Decode(&event); err != nil {
						if err != io.EOF {
							t.Fatal("stream lost clean EOF", err)
						}
						return last
					}
					last = event
				}
			}
			last := readTerminal(decoder)
			waitForHandler()
			if last.Kind != "finished" || last.Job.Phase != "CANCELED" || last.Progress.GroupsDone != 1 || last.Progress.ProbesDone != 1 ||
				last.HistorySaved == nil || !*last.HistorySaved {
				t.Fatalf("cancellation discarded prior work or lost the terminal frame: %+v", last)
			}
			type historyRun struct {
				ID, Phase string
				Groups    []struct{ Report struct{ GroupID string } }
			}
			readHistory := func() []historyRun {
				t.Helper()
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"components/blockcheck/history?groupId=first", nil)
				saved, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer saved.Body.Close()
				var history struct{ Obj struct{ Runs []historyRun } }
				if err := json.NewDecoder(io.LimitReader(saved.Body, 64<<10)).Decode(&history); err != nil || saved.StatusCode != http.StatusOK {
					t.Fatalf("could not read BlockCheck history: %d %v", saved.StatusCode, err)
				}
				return history.Obj.Runs
			}
			if runs := readHistory(); len(runs) != 1 || runs[0].ID != started.Job.OperationID || runs[0].Phase != "CANCELED" ||
				len(runs[0].Groups) != 1 || runs[0].Groups[0].Report.GroupID != "first" {
				t.Fatalf("canceled run missing scoped durable evidence: %+v", runs)
			}

			stream := post("stream", request)
			defer stream.Body.Close()
			_, disconnected := readStarted(stream)
			closed := waitForProxy()
			if err := stream.Body.Close(); err != nil {
				t.Fatal("could not close the client stream", err)
			}
			select {
			case err := <-closed:
				var netErr net.Error
				if err == nil || errors.As(err, &netErr) && netErr.Timeout() {
					t.Fatal("closing the stream did not release the in-flight probe", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("the in-flight probe is still open after stream disconnect")
			}
			waitForHandler()
			cancelJob(disconnected.Job.OperationID, false)
			if runs := readHistory(); len(runs) != 1 || runs[0].ID != started.Job.OperationID {
				t.Fatalf("disconnected run became visible or damaged existing history: %+v", runs)
			}
			nextStream := post("stream", map[string]any{"groupId": "first", "catalogRevision": catalog.Obj.Revision,
				"family": "ipv4", "path": request["path"]})
			defer nextStream.Body.Close()
			decoder, next := readStarted(nextStream)
			if last := readTerminal(decoder); last.Kind != "finished" || last.Job.Phase != "COMPLETED" ||
				last.HistorySaved == nil || !*last.HistorySaved {
				t.Fatalf("could not complete a new run after stream disconnect: %+v", last)
			}
			if runs := readHistory(); len(runs) != 2 || runs[0].ID != next.Job.OperationID || runs[1].ID != started.Job.OperationID {
				t.Fatalf("unexpected durable history after the next run: %+v", runs)
			}
			var remaining int64
			if err := db.Table(historyRunTable).Where("id = ?", disconnected.Job.OperationID).Count(&remaining).Error; err != nil || remaining != 0 {
				t.Fatalf("interrupted history run was not pruned: %d %v", remaining, err)
			}
			if err := db.Table(historyGroupTable).Where("run_id = ?", disconnected.Job.OperationID).Count(&remaining).Error; err != nil || remaining != 0 {
				t.Fatalf("interrupted history group was not pruned: %d %v", remaining, err)
			}
		})
	}
}
