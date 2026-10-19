package main

import (
	"bytes"
	"net/http"
	"testing"
)

func TestControlRejectsForeignOrigin(t *testing.T) {
	a := newTestApp(t)
	c, e := NewControl(a)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	req, _ := http.NewRequest("GET", c.origin+"/api/state", nil)
	req.Header.Set("X-LPS-Token", c.token)
	req.Header.Set("Origin", "https://foreign.example")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("foreign origin was accepted")
	}
	req.Header.Del("Origin")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal("authorized state failed")
	}
}

func TestControlMutationRequiresSameOriginAndSingleBoundedJSON(t *testing.T) {
	a := newTestApp(t)
	c, err := NewControl(a)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, tc := range []struct {
		name   string
		origin string
		body   string
		want   int
	}{
		{name: "missing origin", body: `{"action":"cancel"}`, want: http.StatusForbidden},
		{name: "trailing json", origin: c.origin, body: `{"action":"cancel"} {}`, want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, c.origin+"/api/action", bytes.NewBufferString(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-LPS-Token", c.token)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != tc.want {
				t.Fatalf("status=%d want=%d", res.StatusCode, tc.want)
			}
		})
	}
}
