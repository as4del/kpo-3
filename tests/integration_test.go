package tests

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"kpo-3/internal/analysis"
	"kpo-3/internal/gateway"
	"kpo-3/internal/model"
	"kpo-3/internal/store"
)

type system struct {
	url     string
	store   *httptest.Server
	offline atomic.Bool
	restart func()
}

func setup(t *testing.T) *system {
	t.Helper()
	root := t.TempDir()
	st, err := store.New(filepath.Join(root, "store"))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.RWMutex
	sh := st.Handler()
	s := &system{store: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		h := sh
		mu.RUnlock()
		h.ServeHTTP(w, r)
	}))}
	t.Cleanup(s.store.Close)
	a, err := analysis.New(filepath.Join(root, "analysis"), s.store.URL)
	if err != nil {
		t.Fatal(err)
	}
	ah := a.Handler()
	as := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.offline.Load() {
			http.Error(w, "offline", 503)
			return
		}
		mu.RLock()
		h := ah
		mu.RUnlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(as.Close)
	g, err := gateway.New(filepath.Join(root, "gateway"), s.store.URL, as.URL)
	if err != nil {
		t.Fatal(err)
	}
	gh := g.Handler()
	gs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mu.RLock(); h := gh; mu.RUnlock(); h.ServeHTTP(w, r) }))
	t.Cleanup(gs.Close)
	s.url = gs.URL
	s.restart = func() {
		t.Helper()
		a, err := analysis.New(filepath.Join(root, "analysis"), s.store.URL)
		if err != nil {
			t.Fatal(err)
		}
		g, err := gateway.New(filepath.Join(root, "gateway"), s.store.URL, as.URL)
		if err != nil {
			t.Fatal(err)
		}
		st, err := store.New(filepath.Join(root, "store"))
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		sh = st.Handler()
		ah = a.Handler()
		gh = g.Handler()
		mu.Unlock()
	}
	return s
}

func upload(t *testing.T, s *system, name, contents, student, assignment string) (int, model.Result) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("student", student)
	w.WriteField("assignment_id", assignment)
	f, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, contents)
	w.Close()
	resp, err := http.Post(s.url+"/submissions", w.FormDataContentType(), &b)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var result model.Result
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, result
}

func getJSON(t *testing.T, url string, dst any) int {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		t.Fatal(err)
	}
	return r.StatusCode
}

func TestEndToEndAndPersistence(t *testing.T) {
	s := setup(t)
	status, result := upload(t, s, "main.go", "package main\nfunc main(){}", "Георгий", "ДЗ-3")
	if status != 201 || result.Report == nil || !result.Report.Success {
		t.Fatalf("%d %+v", status, result)
	}
	status, bad := upload(t, s, "README.md", "only readme", "Другой студент", "ДЗ-3")
	if status != 201 || bad.Report == nil || bad.Report.Success {
		t.Fatalf("%d %+v", status, bad)
	}
	_, other := upload(t, s, "main.go", "package main\nfunc main(){}", "Другой студент", "ДЗ-4")
	if other.Report == nil {
		t.Fatal(other)
	}
	for i := 0; i < 2; i++ {
		var summary model.AssignmentReports
		if status := getJSON(t, s.url+"/assignments/"+"ДЗ-3"+"/reports", &summary); status != 200 {
			t.Fatal(status)
		}
		if summary.Total != 2 || summary.Passed != 1 || summary.Failed != 1 || summary.Pending != 0 {
			t.Fatalf("%+v", summary)
		}
		var report model.Report
		if getJSON(t, s.url+"/reports/"+result.Report.ID, &report) != 200 || report.ID != result.Report.ID {
			t.Fatal(report)
		}
		var artifact model.Artifact
		if getJSON(t, s.url+"/artifacts/"+result.Submission.ArtifactID, &artifact) != 200 || artifact.Filename != "main.go" {
			t.Fatal(artifact)
		}
		r, err := http.Get(s.url + "/artifacts/" + artifact.ID + "/content")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if string(data) != "package main\nfunc main(){}" {
			t.Fatal(string(data))
		}
		s.restart()
	}
}

func TestAnalysisFailureAndRetry(t *testing.T) {
	s := setup(t)
	s.offline.Store(true)
	status, result := upload(t, s, "main.go", "package main\nfunc main(){}", "Student", "hw")
	if status != 502 || result.Submission.ID == "" || result.Error == nil {
		t.Fatalf("%d %+v", status, result)
	}
	var unavailable model.Result
	if getJSON(t, s.url+"/submissions/"+result.Submission.ID, &unavailable) != 502 || unavailable.Submission.ID != result.Submission.ID {
		t.Fatal(unavailable)
	}
	s.offline.Store(false)
	var summary model.AssignmentReports
	getJSON(t, s.url+"/assignments/hw/reports", &summary)
	if summary.Pending != 1 {
		t.Fatal(summary)
	}
	var id string
	for i := 0; i < 2; i++ {
		r, err := http.Post(s.url+"/submissions/"+result.Submission.ID+"/analyze", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		var retried model.Result
		json.NewDecoder(r.Body).Decode(&retried)
		r.Body.Close()
		if r.StatusCode != 200 || retried.Report == nil || !retried.Report.Success {
			t.Fatalf("%d %+v", r.StatusCode, retried)
		}
		if i == 0 {
			id = retried.Report.ID
		} else if id != retried.Report.ID {
			t.Fatal("retry produced a new report")
		}
	}
	getJSON(t, s.url+"/assignments/hw/reports", &summary)
	if summary.Total != 1 || summary.Passed != 1 || summary.Pending != 0 {
		t.Fatal(summary)
	}
}

func TestStoreFailureAndValidation(t *testing.T) {
	s := setup(t)
	status, result := upload(t, s, "main.go", "package main", " ", "hw")
	if status != 400 || result.Error == nil {
		t.Fatalf("%d %+v", status, result)
	}
	status, _ = upload(t, s, "main.go", string(make([]byte, model.MaxFileSize+1)), "Student", "hw")
	if status != 413 {
		t.Fatal(status)
	}
	var missing any
	if getJSON(t, s.url+"/submissions/does-not-exist", &missing) != 404 {
		t.Fatal(missing)
	}
	s.store.Close()
	status, result = upload(t, s, "main.go", "package main", "Student", "hw")
	if status != 502 || result.Error == nil || result.Submission.ID != "" {
		t.Fatalf("%d %+v", status, result)
	}
}

func TestConcurrentUploads(t *testing.T) {
	s := setup(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, result := upload(t, s, "main.go", "package main\nfunc main(){}", "Student", "hw")
			if status != 201 || result.Report == nil {
				t.Errorf("%d %+v", status, result)
			}
		}()
	}
	wg.Wait()
	var summary model.AssignmentReports
	getJSON(t, s.url+"/assignments/hw/reports", &summary)
	if summary.Total != 8 || summary.Passed != 8 {
		t.Fatal(summary)
	}
}
