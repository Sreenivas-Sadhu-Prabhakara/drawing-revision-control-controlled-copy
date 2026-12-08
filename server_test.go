package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	data := filepath.Join(t.TempDir(), "shop-data.json")
	store, err := OpenStore(data)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	return NewServer(store, ui), data
}

func do(t *testing.T, srv http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func ok(t *testing.T, rec *httptest.ResponseRecorder, into any) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if into != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			t.Fatalf("decoding %s: %v", rec.Body.String(), err)
		}
	}
}

func upload(t *testing.T, srv http.Handler, query, name string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(content)
	mw.Close()
	req := httptest.NewRequest("POST", "/api/revision/file?"+query, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

const who = "Ravi"

func TestWholeChangeOverHTTP(t *testing.T) {
	srv, data := newTestServer(t)

	var d struct{ ID int }
	ok(t, do(t, srv, "POST", "/api/drawing", map[string]any{"customer": "Acme Pumps", "number": "AP-2201", "title": "Impeller housing", "by": who, "on": "2026-03-01"}), &d)
	ok(t, do(t, srv, "POST", "/api/revision", map[string]any{"drawingId": d.ID, "rev": "B", "receivedOn": "2026-03-02", "by": who, "on": "2026-03-02"}), nil)

	pdf := []byte("%PDF-1.4 rev B")
	var ref struct {
		SHA256 string
		Size   int64
	}
	ok(t, upload(t, srv, "drawingId=1&rev=B&by=Ravi&on=2026-03-02", "AP-2201-B.pdf", pdf), &ref)
	want := sha256.Sum256(pdf)
	if ref.SHA256 != hex.EncodeToString(want[:]) || ref.Size != int64(len(pdf)) {
		t.Fatalf("ref = %+v", ref)
	}

	ok(t, do(t, srv, "POST", "/api/release", map[string]any{"drawingId": d.ID, "rev": "B", "by": "QA Head", "on": "2026-03-03"}), nil)
	var c struct{ No int }
	ok(t, do(t, srv, "POST", "/api/copy", map[string]any{"drawingId": d.ID, "issuedTo": "VMC-2", "by": who, "on": "2026-03-03"}), &c)
	ok(t, do(t, srv, "POST", "/api/job", map[string]any{"job": "J-501", "drawingId": d.ID, "qty": 200, "by": who, "on": "2026-03-04"}), nil)

	// The released file is frozen: a second upload is refused and leaves no file behind.
	rec := upload(t, srv, "drawingId=1&rev=B&by=Ravi", "other.pdf", []byte("changed"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("upload to a released revision: %d %s", rec.Code, rec.Body.String())
	}
	entries, _ := os.ReadDir(strings.TrimSuffix(data, ".json") + "-files")
	if len(entries) != 1 {
		t.Fatalf("%d files stored, want only the released one", len(entries))
	}

	ok(t, do(t, srv, "POST", "/api/revision", map[string]any{"drawingId": d.ID, "rev": "C", "receivedOn": "2026-04-10", "change": "bore 42 to 42.5", "by": who}), nil)
	var ch struct {
		Superseded []string
		Recall     []struct{ No int }
		Rebind     []struct{ Number string }
	}
	ok(t, do(t, srv, "POST", "/api/release", map[string]any{"drawingId": d.ID, "rev": "C", "by": "QA Head", "on": "2026-04-11"}), &ch)
	if len(ch.Superseded) != 1 || len(ch.Recall) != 1 || ch.Recall[0].No != c.No || len(ch.Rebind) != 1 {
		t.Fatalf("release change = %+v", ch)
	}

	var st struct {
		Summary  struct{ Stop, Watch int }
		Findings []struct{ Kind string }
	}
	ok(t, do(t, srv, "GET", "/api/state?asOf=2026-04-15", nil), &st)
	if st.Summary.Stop != 2 || st.Summary.Watch != 1 {
		t.Fatalf("state summary = %+v findings %+v", st.Summary, st.Findings)
	}

	var v struct {
		Verdict string
		Proceed bool
		Current string
	}
	ok(t, do(t, srv, "GET", "/api/verify?number=AP-2201&rev=B", nil), &v)
	if v.Verdict != "superseded" || v.Proceed || v.Current != "C" {
		t.Fatalf("verify B = %+v", v)
	}
	ok(t, do(t, srv, "GET", "/api/verify?copy=CC-0001", nil), &v)
	if v.Verdict != "superseded" {
		t.Fatalf("verify copy = %+v", v)
	}
	if rec := do(t, srv, "GET", "/api/verify?copy=abc", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad copy label: %d", rec.Code)
	}

	ok(t, do(t, srv, "POST", "/api/copy/close", map[string]any{"no": c.No, "status": "destroyed", "by": who, "on": "2026-04-15"}), nil)
	ok(t, do(t, srv, "POST", "/api/job/rebind", map[string]any{"job": "J-501", "by": who, "on": "2026-04-15"}), nil)
	ok(t, do(t, srv, "GET", "/api/state?asOf=2026-04-15", nil), &st)
	if st.Summary.Stop != 0 {
		t.Fatalf("stops after recall and rebind = %d", st.Summary.Stop)
	}

	// Everything survives a restart.
	store2, err := OpenStore(data)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := NewServer(store2, fstest.MapFS{})
	ok(t, do(t, srv2, "GET", "/api/verify?customer=acme+pumps&number=AP-2201&rev=C", nil), &v)
	if v.Verdict != "current" || !v.Proceed {
		t.Fatalf("after restart = %+v", v)
	}
	info, _ := os.Stat(data)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("data file mode %v, want 0600", info.Mode().Perm())
	}
}

func TestFileDownloadIsAnAttachment(t *testing.T) {
	srv, _ := newTestServer(t)
	ok(t, do(t, srv, "POST", "/api/drawing", map[string]any{"customer": "Acme", "number": "D1", "by": who}), nil)
	ok(t, do(t, srv, "POST", "/api/revision", map[string]any{"drawingId": 1, "rev": "A", "by": who}), nil)
	content := []byte("<script>alert(1)</script>")
	var ref struct{ SHA256 string }
	ok(t, upload(t, srv, "drawingId=1&rev=A&by=Ravi", "evil.html", content), &ref)

	rec := do(t, srv, "GET", "/api/file?sha="+ref.SHA256, nil)
	if rec.Code != 200 || rec.Body.String() != string(content) {
		t.Fatalf("download: %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("content type %q: an uploaded file must never be rendered", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "Acme_D1_rev-A.html") {
		t.Fatalf("content disposition %q", cd)
	}
	for _, bad := range []string{"../../etc/passwd", strings.Repeat("0", 64), ""} {
		if rec := do(t, srv, "GET", "/api/file?sha="+bad, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("sha %q: %d", bad, rec.Code)
		}
	}

	// Replacing a pending revision's file removes the old one from disk.
	var ref2 struct{ SHA256 string }
	ok(t, upload(t, srv, "drawingId=1&rev=A&by=Ravi", "D1-A.pdf", []byte("%PDF real")), &ref2)
	if rec := do(t, srv, "GET", "/api/file?sha="+ref.SHA256, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("replaced file still served: %d", rec.Code)
	}
	if rec := upload(t, srv, "drawingId=1&rev=A&by=Ravi", "empty.pdf", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty upload: %d", rec.Code)
	}
	if rec := upload(t, srv, "drawingId=1&rev=A", "x.pdf", []byte("x")); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsigned upload: %d", rec.Code)
	}
}

func TestCrossOriginWritesRefused(t *testing.T) {
	srv, _ := newTestServer(t)
	req := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/drawing", strings.NewReader(`{"customer":"X","number":"1","by":"a"}`))
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin write: %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "http://127.0.0.1:8080/api/drawing", strings.NewReader(`{"customer":"X","number":"1","by":"a"}`))
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin write: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBadRequests(t *testing.T) {
	srv, _ := newTestServer(t)
	cases := []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/drawing", map[string]any{"customer": "X", "number": "1", "by": who, "surprise": 1}},
		{"POST", "/api/drawing", map[string]any{"customer": "X", "number": "1"}},
		{"POST", "/api/release", map[string]any{"drawingId": 9, "rev": "A", "by": who}},
		{"POST", "/api/copy/close", map[string]any{"no": 1, "status": "lost", "by": who}},
		{"PUT", "/api/settings", map[string]any{"shop": strings.Repeat("x", 201), "by": who}},
		{"GET", "/api/state?asOf=yesterday", nil},
	}
	for _, c := range cases {
		if rec := do(t, srv, c.method, c.path, c.body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s %v: %d %s", c.method, c.path, c.body, rec.Code, rec.Body.String())
		}
	}
}

func TestExportsAndSettings(t *testing.T) {
	srv, _ := newTestServer(t)
	ok(t, do(t, srv, "PUT", "/api/settings", map[string]any{"shop": "Sri Precision Works", "by": who}), nil)
	ok(t, do(t, srv, "POST", "/api/drawing", map[string]any{"customer": "Acme", "number": "D1", "by": who, "on": "2026-01-02"}), nil)
	var st struct{ Shop string }
	ok(t, do(t, srv, "GET", "/api/state", nil), &st)
	if st.Shop != "Sri Precision Works" {
		t.Fatalf("shop = %q", st.Shop)
	}
	for path, head := range map[string]string{
		"/api/revisions.csv": "customer,drawing,title",
		"/api/copies.csv":    "copy,customer",
		"/api/jobs.csv":      "job,customer",
		"/api/history.csv":   "on,event,by",
	} {
		rec := do(t, srv, "GET", path, nil)
		if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), head) || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	rec := do(t, srv, "GET", "/api/history.csv", nil)
	if !strings.Contains(rec.Body.String(), "2026-01-02,drawing-added,Ravi,Acme,D1") {
		t.Fatalf("history:\n%s", rec.Body.String())
	}
}
