package analysis

import (
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"kpo-3/internal/httpx"
	"kpo-3/internal/model"
	"kpo-3/internal/persistence"
	"kpo-3/internal/remote"
)

type Service struct {
	repo  *persistence.Repository[model.Report]
	store remote.Client
	mu    sync.Mutex
}

func New(dir, storeURL string) (*Service, error) {
	repo, err := persistence.New[model.Report](dir)
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, store: remote.New(storeURL, "Store")}, nil
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	httpx.Health(mux)
	mux.HandleFunc("POST /reports", s.create)
	mux.HandleFunc("GET /reports/{id}", s.get)
	mux.HandleFunc("GET /assignments/{assignment_id}/reports", s.list)
	return mux
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	var submission model.Submission
	if !httpx.Decode(w, r, &submission) {
		return
	}
	if !persistence.ValidID(submission.ID) || !persistence.ValidID(submission.ArtifactID) || strings.TrimSpace(submission.Student) == "" || strings.TrimSpace(submission.AssignmentID) == "" || len(submission.Student) > 200 || len(submission.AssignmentID) > 100 || submission.CreatedAt.IsZero() {
		httpx.Error(w, 400, "invalid_submission", "Некорректные данные сдачи")
		return
	}
	// Serialize creation so retrying the same submission cannot create conflicting reports.
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, err := s.repo.Get(submission.ID); err == nil {
		if existing.Submission != submission {
			httpx.Error(w, 409, "submission_conflict", "Идентификатор уже связан с другой сдачей")
			return
		}
		httpx.JSON(w, 200, existing)
		return
	} else if !errors.Is(err, os.ErrNotExist) {
		httpx.Error(w, 500, "report_storage_error", "Не удалось прочитать отчёт")
		return
	}
	var artifact model.Artifact
	if _, err := s.store.Do(r.Context(), "GET", "/artifacts/"+submission.ArtifactID, "", nil, &artifact); err != nil {
		remote.Respond(w, err)
		return
	}
	data, err := s.store.Do(r.Context(), "GET", "/artifacts/"+submission.ArtifactID+"/content", "", nil, nil)
	if err != nil {
		remote.Respond(w, err)
		return
	}
	checks := Check(artifact.Filename, data)
	success := true
	for _, c := range checks {
		success = success && c.Passed
	}
	status := "failed"
	if success {
		status = "passed"
	}
	report := model.Report{ID: submission.ID, Submission: submission, Status: status, Success: success, Checks: checks, CreatedAt: time.Now().UTC()}
	if err := s.repo.Put(report.ID, report); err != nil {
		httpx.Error(w, 500, "report_storage_error", "Не удалось сохранить отчёт")
		return
	}
	httpx.JSON(w, 201, report)
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	report, err := s.repo.Get(r.PathValue("id"))
	if errors.Is(err, os.ErrNotExist) {
		httpx.Error(w, 404, "report_not_found", "Отчёт ещё не создан или сдача не существует")
		return
	}
	if err != nil {
		httpx.Error(w, 500, "report_storage_error", "Не удалось прочитать отчёт")
		return
	}
	httpx.JSON(w, 200, report)
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	all, err := s.repo.All()
	if err != nil {
		httpx.Error(w, 500, "report_storage_error", "Не удалось прочитать отчёты")
		return
	}
	reports := make([]model.Report, 0)
	for _, v := range all {
		if v.Submission.AssignmentID == r.PathValue("assignment_id") {
			reports = append(reports, v)
		}
	}
	sort.Slice(reports, func(i, j int) bool { return reports[i].CreatedAt.Before(reports[j].CreatedAt) })
	httpx.JSON(w, 200, reports)
}
