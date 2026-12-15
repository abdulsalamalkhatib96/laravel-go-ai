package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPI(t *testing.T) {
	app, e := application(demo(), "fixture", "offline")
	if e != nil {
		t.Fatal(e)
	}
	defer app.Close()
	for _, v := range []struct {
		auth, accept, body string
		status             int
		contains           string
	}{
		{"", "", "{}", 401, ""}, {"offline", "", "{}", 400, ""}, {"offline", "", `{"prompt":"x"}`, 200, "hello"}, {"offline", "text/event-stream", `{"prompt":"x"}`, 200, "finish"}, {"offline", "", "{}", 400, ""}, {"offline", "", "{}", 400, ""}, {"offline", "", "{}", 429, ""},
	} {
		req := httptest.NewRequestWithContext(t.Context(), "POST", "http://localhost/api/ask", strings.NewReader(v.body))
		req.Header.Set("Authorization", "Bearer "+v.auth)
		req.Header.Set("Accept", v.accept)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != v.status || !strings.Contains(w.Body.String(), v.contains) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
