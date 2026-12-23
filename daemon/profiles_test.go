package daemon

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"nox/core"
)

func TestRemoveProfile(t *testing.T) {
	dir := t.TempDir()
	d := New(dir, "test", "")
	d.eng = &core.Engine{}
	d.activeProfile = "one"
	handler := d.Handler()
	for _, name := range []string{"one", "two"} {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		method, name string
		code         int
	}{
		{"POST", "import", 404}, {"DELETE", "one", 409}, {"DELETE", "two", 200}, {"DELETE", "two", 404},
	} {
		req := httptest.NewRequest(tc.method, "/v1/profiles/"+tc.name, nil)
		req.Header.Set("Authorization", "Bearer test")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if tc.method == "POST" && res.Code == 405 {
			continue
		}
		if res.Code != tc.code {
			t.Fatalf("%s %s: %v", tc.method, tc.name, res.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "one.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "two.json")); !os.IsNotExist(err) {
		t.Fatal("file still exists")
	}
}
