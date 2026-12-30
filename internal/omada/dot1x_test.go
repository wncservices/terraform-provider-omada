// Copyright (c) wncservices
// SPDX-License-Identifier: MPL-2.0

package omada

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// dot1xController holds a dot1x document; candidates is the raw answer of the
// candidates list.
func dot1xController(t *testing.T, candidates string) (*Client, func() map[string]any) {
	t.Helper()
	var mu sync.Mutex
	doc := map[string]any{"enable": false, "nasId": "old"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/info"):
			_, _ = w.Write([]byte(`{"errorCode":0,"result":{"omadacId":"abc123"}}`))
		case strings.HasSuffix(r.URL.Path, "/dot1x/candidates"):
			_, _ = w.Write([]byte(candidates))
		case strings.HasSuffix(r.URL.Path, "/setting/dot1x"):
			mu.Lock()
			defer mu.Unlock()
			if r.Method == http.MethodPatch {
				doc = map[string]any{}
				_ = json.NewDecoder(r.Body).Decode(&doc)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": 0, "result": doc})
		default:
			_, _ = w.Write([]byte(`{"errorCode":0,"result":{"token":"t"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewClientWithConfig(context.Background(), Config{URL: srv.URL, Username: "u", Password: "example-password"})
	if err != nil {
		t.Fatal(err)
	}
	return c, func() map[string]any { mu.Lock(); defer mu.Unlock(); return doc }
}

func TestDot1XUpdateWithoutCandidatesList(t *testing.T) {
	c, doc := dot1xController(t, `{"errorCode":-1600,"msg":"Unsupported request path."}`)
	if err := c.UpdateSetting(context.Background(), "s", Dot1XSetting, map[string]any{"nasId": "new"}); err != nil {
		t.Fatal(err)
	}
	if doc()["nasId"] != "new" {
		t.Errorf("document = %v, want the update applied", doc())
	}

	c, doc = dot1xController(t, `{"errorCode":-1,"msg":"General error."}`)
	if err := c.UpdateSetting(context.Background(), "s", Dot1XSetting, map[string]any{"nasId": "new"}); err == nil {
		t.Error("an unreadable selection must stop the update, which would clear it")
	}
	if doc()["nasId"] != "old" {
		t.Errorf("document = %v, want it untouched", doc())
	}
}

// Two resources write the dot1x document, and Terraform applies them at once.
func TestUpdateSettingSerialisesReadModifyWrite(t *testing.T) {
	c, doc := dot1xController(t, `{"errorCode":0,"result":[]}`)
	slow := Dot1XSetting
	slow.Complete = func(context.Context, *Client, string, map[string]any) error {
		time.Sleep(20 * time.Millisecond) // widen the window between read and write
		return nil
	}
	var wg sync.WaitGroup
	for _, fields := range []map[string]any{{"enable": true}, {"nasId": "new"}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.UpdateSetting(context.Background(), "s", slow, fields); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if d := doc(); d["enable"] != true || d["nasId"] != "new" {
		t.Errorf("document = %v, want both updates", d)
	}
}
