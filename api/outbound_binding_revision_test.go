package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	dbsqlite "github.com/MalenkiySolovey/solovey-backend/storage/sqlite"
)

func TestOutboundStaleZapretEditLeavesNewerBinding(t *testing.T) {
	router, csrf, session := authedSaveRouter(t)
	const tag = "outbound-stale-fixture"
	const revisionField = "zapretBindingRevision"
	var reply struct {
		Success bool   `json:"success"`
		Msg     string `json:"msg"`
		Obj     struct {
			Outbounds []map[string]json.RawMessage `json:"outbounds"`
		} `json:"obj"`
	}
	request := func(method, path string, form url.Values) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://example.com")
		r.Header.Set(csrfHeader, csrf)
		for _, cookie := range session {
			r.AddCookie(cookie)
		}
		router.ServeHTTP(w, r)
		reply.Success, reply.Msg, reply.Obj.Outbounds = false, "", nil
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
			t.Fatalf("%s %s: status %d, body %s", method, path, w.Code, w.Body.String())
		}
	}
	save := func(action string, data map[string]json.RawMessage) {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		request(http.MethodPost, "/api/save", url.Values{"object": {"outbounds"}, "action": {action}, "data": {string(raw)}})
	}
	get := func() map[string]json.RawMessage {
		t.Helper()
		request(http.MethodGet, "/api/outbounds", nil)
		if !reply.Success {
			t.Fatal(reply.Msg)
		}
		for _, row := range reply.Obj.Outbounds {
			if string(row["tag"]) == `"`+tag+`"` {
				return row
			}
		}
		t.Fatal("fixture outbound missing")
		return nil
	}
	first := json.RawMessage(`{"outboundRef":"outbound-stale-fixture","enabled":false,"strategyRef":"preferred-a"}`)
	latest := json.RawMessage(`{"outboundRef":"outbound-stale-fixture","enabled":false,"strategyRef":"preferred-b"}`)
	save("new", map[string]json.RawMessage{"type": json.RawMessage(`"direct"`), "tag": json.RawMessage(`"` + tag + `"`), "zapret": first})
	if !reply.Success {
		t.Fatalf("create fixture: %s", reply.Msg)
	}
	olderForm, otherForm := get(), get()
	expected := string(olderForm[revisionField])
	if len(expected) != 66 || expected != string(otherForm[revisionField]) {
		t.Fatal("the two editors did not receive the same initial binding revision")
	}
	otherForm["zapret"] = latest
	save("edit", otherForm)
	if !reply.Success {
		t.Fatalf("fresh form: %s", reply.Msg)
	}
	olderForm["connect_timeout"] = json.RawMessage(`"3s"`)
	save("edit", olderForm)
	if reply.Success || !strings.Contains(reply.Msg, "ZAPRET_BINDING_REVISION_CONFLICT") {
		t.Fatalf("stale edit did not return a binding conflict: %t %s", reply.Success, reply.Msg)
	}
	stored := get()
	if !strings.Contains(string(stored["zapret"]), `"preferred-b"`) || len(stored["connect_timeout"]) != 0 || string(stored[revisionField]) == expected {
		t.Fatal("stale edit changed a stored option or the new binding was lost")
	}
	delete(stored, revisionField) // Older clients can still make an ordinary edit.
	stored["connect_timeout"] = json.RawMessage(`"4s"`)
	save("edit", stored)
	if !reply.Success {
		t.Fatalf("legacy ordinary edit: %s", reply.Msg)
	}
	var saved model.Outbound
	if err := dbsqlite.DB().Where("tag = ?", tag).Take(&saved).Error; err != nil {
		t.Fatal(err)
	}
	var options map[string]json.RawMessage
	if err := json.Unmarshal(saved.Options, &options); err != nil {
		t.Fatal(err)
	}
	if _, present := options[revisionField]; present || string(options["connect_timeout"]) != `"4s"` || !strings.Contains(string(options["zapret"]), `"preferred-b"`) {
		t.Fatal("ordinary edit did not preserve the newer binding or the precondition leaked into stored options")
	}
}
