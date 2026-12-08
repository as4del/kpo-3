package gateway

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"kpo-3/internal/httpx"
	"kpo-3/internal/model"
	"kpo-3/internal/persistence"
	"kpo-3/internal/remote"
)

//go:embed web/index.html
var web embed.FS

type Service struct {
	repo    *persistence.Repository[model.Submission]
	store   remote.Client
	analyze remote.Client
}

func New(dir, storeURL, analysisURL string) (*Service, error) {
	repo, err := persistence.New[model.Submission](dir)
	if err != nil {
		return nil, err
	}
	return &Service{repo, remote.New(storeURL, "Store"), remote.New(analysisURL, "Analyze")}, nil
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	httpx.Health(mux)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		data, _ := web.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})
	mux.HandleFunc("POST /submissions", s.upload)
	mux.HandleFunc("GET /submissions/{id}", s.get)
	mux.HandleFunc("POST /submissions/{id}/analyze", s.retry)
	mux.HandleFunc("GET /reports/{id}", func(w http.ResponseWriter, r *http.Request) {
		var report model.Report
		if _, err := s.analyze.Do(r.Context(), "GET", "/reports/"+url.PathEscape(r.PathValue("id")), "", nil, &report); err != nil {
			remote.Respond(w, err)
			return
		}
		httpx.JSON(w, 200, report)
	})
	mux.HandleFunc("GET /assignments/{assignment_id}/reports", s.list)
	mux.HandleFunc("GET /artifacts/{id}", s.artifactMetadata)
	mux.HandleFunc("GET /artifacts/{id}/content", s.artifactContent)
	return mux
}

func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, model.MaxFileSize+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			httpx.Error(w, 413, "file_too_large", "Максимальный размер файла — 10 МиБ")
		} else {
			httpx.Error(w, 400, "invalid_form", "Ожидается multipart/form-data с student, assignment_id, file")
		}
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
		return
	}
	defer r.MultipartForm.RemoveAll()
	student, assignment := strings.TrimSpace(r.FormValue("student")), strings.TrimSpace(r.FormValue("assignment_id"))
	if student == "" || assignment == "" || len(student) > 200 || len(assignment) > 100 || strings.ContainsAny(assignment, "/\\\x00\r\n") {
		httpx.Error(w, 400, "invalid_metadata", "Нужны student (до 200 байт) и assignment_id (до 100 байт, без слешей)")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil || len(r.MultipartForm.File["file"]) != 1 || len(r.MultipartForm.File) != 1 {
		if file != nil {
			file.Close()
		}
		httpx.Error(w, 400, "invalid_file", "Приложите ровно один файл в поле file")
		return
	}
	defer file.Close()
	if header.Size > model.MaxFileSize {
		httpx.Error(w, 413, "file_too_large", "Максимальный размер файла — 10 МиБ")
		return
	}
	if strings.ContainsAny(header.Filename, "\\\r\n\x00") || len(header.Filename) > 255 {
		httpx.Error(w, 400, "invalid_filename", "Некорректное имя файла")
		return
	}
	var artifact model.Artifact
	if _, err := s.store.Do(r.Context(), "POST", "/artifacts?filename="+url.QueryEscape(header.Filename), "application/octet-stream", file, &artifact); err != nil {
		remote.Respond(w, err)
		return
	}
	sub := model.Submission{ID: persistence.NewID(), Student: student, AssignmentID: assignment, ArtifactID: artifact.ID, CreatedAt: time.Now().UTC()}
	if err := s.repo.Put(sub.ID, sub); err != nil {
		httpx.Error(w, 500, "submission_storage_error", "Файл сохранён, но не удалось записать сдачу")
		return
	}
	s.run(w, r, sub, 201)
}

func (s *Service) load(w http.ResponseWriter, r *http.Request) (model.Submission, bool) {
	sub, err := s.repo.Get(r.PathValue("id"))
	if errors.Is(err, os.ErrNotExist) {
		httpx.Error(w, 404, "submission_not_found", "Сдача не найдена")
		return sub, false
	}
	if err != nil {
		httpx.Error(w, 500, "submission_storage_error", "Не удалось прочитать сдачу")
		return sub, false
	}
	return sub, true
}

func (s *Service) run(w http.ResponseWriter, r *http.Request, sub model.Submission, status int) {
	b, _ := json.Marshal(sub)
	var report model.Report
	if _, err := s.analyze.Do(r.Context(), "POST", "/reports", "application/json", bytes.NewReader(b), &report); err != nil {
		e := remote.Describe(err)
		httpx.JSON(w, e.Status, model.Result{Submission: sub, Error: &model.APIError{Code: e.Code, Message: e.Message + ". Сдача сохранена; повторите POST /submissions/" + sub.ID + "/analyze"}})
		return
	}
	httpx.JSON(w, status, model.Result{Submission: sub, Report: &report})
}

func (s *Service) retry(w http.ResponseWriter, r *http.Request) {
	if sub, ok := s.load(w, r); ok {
		s.run(w, r, sub, 200)
	}
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.load(w, r)
	if !ok {
		return
	}
	var report model.Report
	if _, err := s.analyze.Do(r.Context(), "GET", "/reports/"+sub.ID, "", nil, &report); err != nil {
		if remote.Describe(err).Status == 404 {
			httpx.JSON(w, 200, model.Result{Submission: sub})
			return
		}
		e := remote.Describe(err)
		httpx.JSON(w, e.Status, model.Result{Submission: sub, Error: &model.APIError{Code: e.Code, Message: e.Message}})
		return
	}
	httpx.JSON(w, 200, model.Result{Submission: sub, Report: &report})
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("assignment_id")
	var reports []model.Report
	if _, err := s.analyze.Do(r.Context(), "GET", "/assignments/"+url.PathEscape(id)+"/reports", "", nil, &reports); err != nil {
		remote.Respond(w, err)
		return
	}
	all, err := s.repo.All()
	if err != nil {
		httpx.Error(w, 500, "submission_storage_error", "Не удалось прочитать сдачи")
		return
	}
	byID := map[string]model.Report{}
	for _, report := range reports {
		byID[report.Submission.ID] = report
	}
	sort.Slice(all, func(i, j int) bool { return all[i].CreatedAt.Before(all[j].CreatedAt) })
	result := model.AssignmentReports{AssignmentID: id, Submissions: make([]model.Result, 0)}
	for _, sub := range all {
		if sub.AssignmentID != id {
			continue
		}
		row := model.Result{Submission: sub}
		result.Total++
		if report, ok := byID[sub.ID]; ok {
			row.Report = &report
			if report.Success {
				result.Passed++
			} else {
				result.Failed++
			}
		} else {
			result.Pending++
		}
		result.Submissions = append(result.Submissions, row)
	}
	httpx.JSON(w, 200, result)
}

func (s *Service) artifactMetadata(w http.ResponseWriter, r *http.Request) {
	var artifact model.Artifact
	if _, err := s.store.Do(r.Context(), "GET", "/artifacts/"+url.PathEscape(r.PathValue("id")), "", nil, &artifact); err != nil {
		remote.Respond(w, err)
		return
	}
	httpx.JSON(w, 200, artifact)
}

func (s *Service) artifactContent(w http.ResponseWriter, r *http.Request) {
	id := url.PathEscape(r.PathValue("id"))
	var artifact model.Artifact
	if _, err := s.store.Do(r.Context(), "GET", "/artifacts/"+id, "", nil, &artifact); err != nil {
		remote.Respond(w, err)
		return
	}
	data, err := s.store.Do(r.Context(), "GET", "/artifacts/"+id+"/content", "", nil, nil)
	if err != nil {
		remote.Respond(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": artifact.Filename}))
	io.Copy(w, bytes.NewReader(data))
}
